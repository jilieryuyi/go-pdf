package syntax

import (
	"bytes"
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type decodedProducerWaiterSignalContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (c *decodedProducerWaiterSignalContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestDecodedObjectStreamProducerPanicPublishesFailureAndReleasesWaiters(t *testing.T) {
	reservationEntered := make(chan struct{})
	allowReservationPanic := make(chan struct{})
	var reserveCalls atomic.Int32
	resolver, err := NewObjectResolver(
		bytes.NewReader([]byte("x")),
		1,
		XRefTable{},
		ResolverOptions{
			MaxDecodedObjectStreamBytes:           64,
			MaxConcurrentDecodedObjectStreamBytes: 64,
			ReserveDecodedBytes: func(int64) (func(), error) {
				reserveCalls.Add(1)
				close(reservationEntered)
				<-allowReservationPanic
				panic("decoded reservation callback panic")
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	key := Reference{ObjectNumber: 42}
	stream := Stream{Data: []byte("5 0 42")}
	producerDone := make(chan any, 1)
	go func() {
		defer func() { producerDone <- recover() }()
		_, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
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
	waiterCtx := &decodedProducerWaiterSignalContext{
		Context: context.Background(),
		waiting: make(chan struct{}),
	}
	waiterDone := make(chan error, 1)
	go func() {
		_, _, release, acquireErr := resolver.acquireDecodedObjectStream(waiterCtx, key, stream)
		if release != nil {
			release()
		}
		waiterDone <- acquireErr
	}()

	select {
	case <-waiterCtx.waiting:
	case <-time.After(2 * time.Second):
		close(allowReservationPanic)
		t.Fatal("waiter did not join the in-flight decoded-stream call")
	}

	resolver.mu.Lock()
	call := resolver.decodedObjectStreams[key]
	refs := 0
	if call != nil {
		refs = call.refs
	}
	resolver.mu.Unlock()
	if call == nil || refs != 2 {
		close(allowReservationPanic)
		t.Fatalf("in-flight call = %p with %d references, want a shared call with producer and waiter leases", call, refs)
	}

	close(allowReservationPanic)
	select {
	case recovered := <-producerDone:
		if recovered != "decoded reservation callback panic" {
			t.Fatalf("producer panic = %v, want original reservation callback panic", recovered)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not finish panic cleanup")
	}
	select {
	case waiterErr := <-waiterDone:
		if waiterErr == nil || waiterErr.Error() != "object stream 42 decode panicked: decoded reservation callback panic" {
			t.Fatalf("waiter error = %v, want the published producer-panic error", waiterErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not wake after producer panic publication")
	}

	resolver.mu.Lock()
	remainingCall := resolver.decodedObjectStreams[key]
	remainingRefs := call.refs
	payloadRetained := call.data != nil
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used, waiters := resolver.decodedObjectStreamBudget.used, len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingCall != nil || remainingRefs != 0 || payloadRetained || used != 0 || waiters != 0 {
		t.Fatalf("state after producer panic = (mapped %t, refs %d, payload %t, budget %d/%d), want (false, 0, false, 0/0)",
			remainingCall != nil, remainingRefs, payloadRetained, used, waiters)
	}
	select {
	case <-call.released:
	default:
		t.Fatal("producer panic cleanup did not close the shared-call released channel")
	}
	if calls := reserveCalls.Load(); calls != 1 {
		t.Fatalf("external decoded-byte reservation calls = %d, want exactly one", calls)
	}
}
