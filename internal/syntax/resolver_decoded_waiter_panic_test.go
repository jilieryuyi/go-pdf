package syntax

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type decodedWaiterReleasePanicContext struct {
	context.Context
	entered chan struct{}
	proceed chan struct{}
	checks  int
}

func (c *decodedWaiterReleasePanicContext) Err() error {
	c.checks++
	if c.checks == 2 {
		close(c.entered)
		<-c.proceed
		panic("decoded waiter context panic")
	}
	return nil
}

func TestWaitDecodedObjectStreamContextPanicSurvivesFinalLeaseReleasePanic(t *testing.T) {
	resolver, err := NewObjectResolver(
		emptyResolverReaderAt{},
		1,
		XRefTable{},
		ResolverOptions{
			MaxDecodedObjectStreamBytes:          64,
			MaxConcurrentDecodedObjectStreamBytes: 64,
			ReserveDecodedBytes: func(int64) (func(), error) {
				return func() {
					panic("decoded payload release panic")
				}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	key := Reference{ObjectNumber: 10}
	stream := Stream{Data: []byte("5 0 42")}
	_, _, producerRelease, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("producer acquire: %v", err)
	}
	if producerRelease == nil {
		t.Fatal("producer returned a nil decoded-payload lease")
	}

	ctx := &decodedWaiterReleasePanicContext{
		Context: context.Background(),
		entered: make(chan struct{}),
		proceed: make(chan struct{}),
	}
	waiterDone := make(chan any, 1)
	go func() {
		defer func() { waiterDone <- recover() }()
		_, _, _, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
		if acquireErr != nil {
			panic(acquireErr)
		}
	}()

	select {
	case <-ctx.entered:
	case <-time.After(2 * time.Second):
		producerRelease()
		t.Fatal("waiter did not reach its post-publication Context.Err checkpoint")
	}

	// Leave the blocked waiter as the sole owner. Its Context panic must remain
	// primary even though releasing this final decoded-payload lease also panics.
	producerRelease()
	close(ctx.proceed)

	select {
	case recovered := <-waiterDone:
		if recovered != "decoded waiter context panic" {
			t.Fatalf("waiter panic = %v, want original Context panic", recovered)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("decoded waiter cleanup did not finish")
	}

	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	waiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 || waiters != 0 {
		t.Fatalf("decoded payload budget after panicking waiter cleanup = %d/%d, want 0/0", used, waiters)
	}
	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("decoded object-stream calls after final lease cleanup = %d, want 0", remaining)
	}
}
