package syntax

import (
	"bytes"
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type decodedProducerPanicAfterReservationContext struct {
	context.Context
	reservationReturned atomic.Bool
	postReservationErrs atomic.Int32
}

func (c *decodedProducerPanicAfterReservationContext) Err() error {
	if c.reservationReturned.Load() && c.postReservationErrs.Add(1) == 1 {
		panic("decoded producer context panic")
	}
	return c.Context.Err()
}

func TestDecodedObjectStreamProducerContextPanicSurvivesFinalWaiterReleasePanic(t *testing.T) {
	reservationEntered := make(chan struct{})
	allowReservationReturn := make(chan struct{})
	releaseEntered := make(chan struct{})
	var releaseCalls atomic.Int32
	ctx := &decodedProducerPanicAfterReservationContext{Context: context.Background()}
	resolver, err := NewObjectResolver(
		bytes.NewReader([]byte("x")),
		1,
		XRefTable{},
		ResolverOptions{
			MaxDecodedObjectStreamBytes:           64,
			MaxConcurrentDecodedObjectStreamBytes: 64,
			ReserveDecodedBytes: func(int64) (func(), error) {
				close(reservationEntered)
				<-allowReservationReturn
				ctx.reservationReturned.Store(true)
				return func() {
					releaseCalls.Add(1)
					close(releaseEntered)
					panic("decoded external release callback panic")
				}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	key := Reference{ObjectNumber: 43}
	stream := Stream{Data: []byte("5 0 42")}
	producerPanic := make(chan any, 1)
	go func() {
		defer func() { producerPanic <- recover() }()
		_, _, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
		if acquireErr != nil {
			panic(acquireErr)
		}
		if release != nil {
			release()
		}
	}()

	select {
	case <-reservationEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter the external decoded-byte reservation callback")
	}

	waiterPanic := make(chan any, 1)
	go func() {
		defer func() { waiterPanic <- recover() }()
		_, _, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
		if acquireErr != nil {
			panic(acquireErr)
		}
		if release != nil {
			release()
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[key]
		refs := 0
		if call != nil {
			refs = call.refs
		}
		resolver.mu.Unlock()
		if call != nil && refs == 2 {
			break
		}
		if time.Now().After(deadline) {
			close(allowReservationReturn)
			t.Fatalf("producer/waiter leases = %d, want 2", refs)
		}
		time.Sleep(time.Millisecond)
	}

	close(allowReservationReturn)
	select {
	case recovered := <-producerPanic:
		if recovered != "decoded producer context panic" {
			t.Fatalf("producer panic = %v, want original Context panic", recovered)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not finish panic cleanup")
	}

	select {
	case recovered := <-waiterPanic:
		if recovered != "decoded external release callback panic" {
			t.Fatalf("waiter cleanup panic = %v, want external release callback panic", recovered)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not finish final lease cleanup")
	}
	select {
	case <-releaseEntered:
	default:
		t.Fatal("final waiter release did not invoke the external reservation callback")
	}

	resolver.mu.Lock()
	remainingCall := resolver.decodedObjectStreams[key]
	remainingRefs := 0
	var payload []byte
	if remainingCall != nil {
		remainingRefs = remainingCall.refs
		payload = remainingCall.data
	}
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used, waiters := resolver.decodedObjectStreamBudget.used, len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingCall != nil || remainingRefs != 0 || payload != nil || used != 0 || waiters != 0 {
		t.Fatalf("state after producer/waiter panics = (call %p, refs %d, payload %q, budget %d/%d), want (nil, 0, nil, 0/0)",
			remainingCall, remainingRefs, payload, used, waiters)
	}
	if calls := releaseCalls.Load(); calls != 1 {
		t.Fatalf("external decoded reservation release calls = %d, want exactly one", calls)
	}
}
