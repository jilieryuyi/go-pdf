package syntax

import (
	"bytes"
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type resolverWaiterReleasePanicReader struct {
	data    []byte
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (r *resolverWaiterReleasePanicReader) ReadAt(p []byte, off int64) (int, error) {
	r.once.Do(func() {
		close(r.entered)
		<-r.release
	})
	return bytes.NewReader(r.data).ReadAt(p, off)
}

type resolverWaiterReleasePanicContext struct {
	context.Context
	registered chan struct{}
	entered    chan struct{}
	proceed    chan struct{}
	checks     int
}

func (c *resolverWaiterReleasePanicContext) Done() <-chan struct{} {
	select {
	case <-c.registered:
	default:
		close(c.registered)
	}
	return nil
}

func (c *resolverWaiterReleasePanicContext) Err() error {
	c.checks++
	if c.checks == 3 {
		close(c.entered)
		<-c.proceed
		panic("waiter context panic")
	}
	return nil
}

func TestObjectResolverWaiterContextPanicSurvivesFinalParserLeaseReleasePanic(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	source := &resolverWaiterReleasePanicReader{
		data:    data,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	var releaseCalls atomic.Int32
	resolver, err := NewObjectResolver(source, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveParserAllocationUnits: func(uint64) (func(), error) {
			return func() {
				releaseCalls.Add(1)
				panic("parser allocation release panic")
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	type resolveResult struct {
		release func()
		err     error
	}
	producerDone := make(chan resolveResult, 1)
	go func() {
		_, release, err := resolver.ResolveContextWithLease(context.Background(), Reference{ObjectNumber: 7})
		producerDone <- resolveResult{release: release, err: err}
	}()
	select {
	case <-source.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter the source read")
	}

	ctx := &resolverWaiterReleasePanicContext{
		Context:    context.Background(),
		registered: make(chan struct{}),
		entered:    make(chan struct{}),
		proceed:    make(chan struct{}),
	}
	waiterDone := make(chan any, 1)
	go func() {
		defer func() { waiterDone <- recover() }()
		_, _, _ = resolver.ResolveContextWithLease(ctx, Reference{ObjectNumber: 7})
	}()
	select {
	case <-ctx.registered:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not register its in-flight claim")
	}

	close(source.release)
	var producer resolveResult
	select {
	case producer = <-producerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not publish its result")
	}
	if producer.err != nil {
		t.Fatalf("producer resolve: %v", producer.err)
	}
	if producer.release == nil {
		t.Fatal("producer returned a nil parser lease")
	}
	select {
	case <-ctx.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not reach its post-publication Context.Err checkpoint")
	}

	if err := resolver.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	producer.release()
	close(ctx.proceed)

	select {
	case recovered := <-waiterDone:
		if recovered != "waiter context panic" {
			t.Fatalf("waiter panic = %v, want original Context panic", recovered)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter cleanup did not finish")
	}
	if calls := releaseCalls.Load(); calls == 0 {
		t.Fatal("final waiter lease did not invoke parser allocation release callbacks")
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
}
