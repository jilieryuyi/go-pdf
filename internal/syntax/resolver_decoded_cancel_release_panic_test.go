package syntax

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestCanceledDecodedProducerReleasePanicStillAllowsSurvivingWaiterRetry(t *testing.T) {
	reservationEntered := make(chan struct{})
	allowReservationReturn := make(chan struct{})
	var reservationCalls atomic.Int32
	var releaseCalls atomic.Int32

	resolver, err := NewObjectResolver(
		bytes.NewReader([]byte("x")),
		1,
		XRefTable{},
		ResolverOptions{
			MaxDecodedObjectStreamBytes:           64,
			MaxConcurrentDecodedObjectStreamBytes: 64,
			ReserveDecodedBytes: func(int64) (func(), error) {
				if reservationCalls.Add(1) == 1 {
					close(reservationEntered)
					<-allowReservationReturn
					return func() {
						releaseCalls.Add(1)
						panic("canceled producer external release panic")
					}, nil
				}
				return func() { releaseCalls.Add(1) }, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	key := Reference{ObjectNumber: 71}
	stream := Stream{Data: []byte("5 0 42")}
	producerCtx, cancelProducer := context.WithCancel(context.Background())
	defer cancelProducer()

	type acquireResult struct {
		data    []byte
		call    *decodedObjectStreamCall
		release func()
		err     error
		panic   any
	}
	producerDone := make(chan acquireResult, 1)
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				producerDone <- acquireResult{panic: recovered}
			}
		}()
		data, call, release, acquireErr := resolver.acquireDecodedObjectStream(producerCtx, key, stream)
		producerDone <- acquireResult{data: data, call: call, release: release, err: acquireErr}
	}()

	select {
	case <-reservationEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter the external decoded-byte reservation callback")
	}

	resolver.mu.Lock()
	oldCall := resolver.decodedObjectStreams[key]
	resolver.mu.Unlock()
	if oldCall == nil {
		t.Fatal("canceled producer did not publish its in-flight call")
	}

	waiterDone := make(chan acquireResult, 2)
	for i := 0; i < 2; i++ {
		go func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					waiterDone <- acquireResult{panic: recovered}
				}
			}()
			data, call, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
			waiterDone <- acquireResult{data: data, call: call, release: release, err: acquireErr}
		}()
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		resolver.mu.Lock()
		refs := oldCall.refs
		resolver.mu.Unlock()
		if refs == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("old decoded call references = %d, want producer plus two waiters", refs)
		}
		time.Sleep(time.Millisecond)
	}

	cancelProducer()
	close(allowReservationReturn)
	select {
	case result := <-producerDone:
		if result.panic != nil {
			t.Fatalf("producer unexpectedly panicked: %v", result.panic)
		}
		if !errors.Is(result.err, context.Canceled) {
			t.Fatalf("canceled producer error = %v, want context.Canceled", result.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled producer did not publish its cancellation")
	}

	var successfulRetry *acquireResult
	var waiterPanics int
	for i := 0; i < 2; i++ {
		select {
		case result := <-waiterDone:
			if result.panic != nil {
				if result.panic != "canceled producer external release panic" {
					t.Fatalf("waiter panic = %v, want final external release panic", result.panic)
				}
				waiterPanics++
				continue
			}
			if result.err != nil {
				t.Fatalf("surviving waiter retry error = %v", result.err)
			}
			if result.call == oldCall || result.release == nil || string(result.data) != string(stream.Data) {
				t.Fatalf("retry result = (call %p, release nil %t, payload %q), want replacement call and decoded payload", result.call, result.release == nil, result.data)
			}
			if successfulRetry != nil {
				result.release()
				t.Fatal("more than one waiter unexpectedly retried after the old call release panic")
			}
			successfulRetry = &result
		case <-time.After(3 * time.Second):
			t.Fatal("waiters did not settle after canceled producer release")
		}
	}
	if waiterPanics != 1 || successfulRetry == nil {
		t.Fatalf("waiter outcomes = %d release panics and successful retry %t, want one of each", waiterPanics, successfulRetry != nil)
	}

	resolver.mu.Lock()
	oldRefs, oldData := oldCall.refs, oldCall.data
	currentCall := resolver.decodedObjectStreams[key]
	resolver.mu.Unlock()
	if oldRefs != 0 || oldData != nil || currentCall != successfulRetry.call {
		successfulRetry.release()
		t.Fatalf("old/replacement calls = (old refs %d, old data %v, current %p), want (0, nil, %p)", oldRefs, oldData, currentCall, successfulRetry.call)
	}
	if calls := reservationCalls.Load(); calls != 2 {
		successfulRetry.release()
		t.Fatalf("external reservation calls = %d, want canceled producer plus one retry", calls)
	}
	if calls := releaseCalls.Load(); calls != 1 {
		successfulRetry.release()
		t.Fatalf("external release calls before retry release = %d, want exactly the canceled producer's final release", calls)
	}

	successfulRetry.release()
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used, waiters := resolver.decodedObjectStreamBudget.used, len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingCalls != 0 || used != 0 || waiters != 0 {
		t.Fatalf("resources after retry release = (%d calls, %d budget bytes, %d waiters), want all zero", remainingCalls, used, waiters)
	}
	if calls := releaseCalls.Load(); calls != 2 {
		t.Fatalf("external release calls after retry release = %d, want exactly two", calls)
	}
}
