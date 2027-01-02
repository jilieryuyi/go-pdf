package syntax

import (
	"bytes"
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type resolverPublicationReleasePanicReader struct {
	data    []byte
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (r *resolverPublicationReleasePanicReader) ReadAt(p []byte, off int64) (int, error) {
	r.once.Do(func() {
		close(r.entered)
		<-r.release
	})
	return bytes.NewReader(r.data).ReadAt(p, off)
}

func TestObjectResolverPublishedWaiterLeaseSurvivesProducerCacheReleasePanic(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	source := &resolverPublicationReleasePanicReader{
		data:    data,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	var admittedUnits atomic.Int64
	var releasedUnits atomic.Int64
	var cacheReservationCount atomic.Int32
	var cacheReleaseCalls atomic.Int32
	resolver, err := NewObjectResolver(source, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admittedUnits.Add(int64(units))
			return func() {
				releasedUnits.Add(int64(units))
			}, nil
		},
		ReserveCachedBytes: func(int64) (func(), error) {
			return func() {
				cacheReleaseCalls.Add(1)
				panic("published cache reservation release panic")
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	type producerResult struct {
		panicValue any
	}
	producerDone := make(chan producerResult, 1)
	go func() {
		var result producerResult
		defer func() {
			result.panicValue = recover()
			producerDone <- result
		}()
		_, _, _ = resolver.ResolveContextWithLease(context.Background(), Reference{ObjectNumber: 7})
	}()

	select {
	case <-source.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter the source read")
	}

	waiterContext := &resolverWaiterContext{
		Context:   context.Background(),
		secondErr: make(chan struct{}),
	}
	type waiterResult struct {
		object  IndirectObject
		release func()
		err     error
	}
	waiterDone := make(chan waiterResult, 1)
	go func() {
		object, release, err := resolver.ResolveContextWithLease(waiterContext, Reference{ObjectNumber: 7})
		waiterDone <- waiterResult{object: object, release: release, err: err}
	}()

	select {
	case <-waiterContext.secondErr:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not reach in-flight admission")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.inflight[Reference{ObjectNumber: 7}]
		waiters := 0
		if call != nil {
			waiters = call.waiters
		}
		resolver.mu.Unlock()
		if waiters == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("in-flight waiter count = %d, want 1", waiters)
		}
		time.Sleep(time.Millisecond)
	}

	close(source.release)
	select {
	case result := <-producerDone:
		if result.panicValue != "published cache reservation release panic" {
			t.Fatalf("producer panic = %v, want cache reservation release panic", result.panicValue)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not finish after publication cleanup panic")
	}

	var waiter waiterResult
	select {
	case waiter = <-waiterDone:
	case <-time.After(2 * time.Second):
		t.Fatal("published waiter did not receive its independent result lease")
	}
	if waiter.err != nil {
		t.Fatalf("waiter resolve: %v", waiter.err)
	}
	if waiter.release == nil {
		t.Fatal("waiter received a nil parser lease")
	}
	if _, ok := waiter.object.Value.(Null); !ok {
		t.Fatalf("waiter object value = %T, want Null", waiter.object.Value)
	}
	if got := cacheReleaseCalls.Load(); got != 1 {
		t.Fatalf("cache reservation release calls = %d, want exactly 1", got)
	}

	if err := resolver.Close(); err != nil {
		t.Fatalf("Close while waiter owns parser lease: %v", err)
	}
	if outstanding := admittedUnits.Load() - releasedUnits.Load(); outstanding <= 0 {
		t.Fatalf("parser allocation units after Close = %d, want caller lease to retain allocations", outstanding)
	}

	waiter.release()
	if outstanding := admittedUnits.Load() - releasedUnits.Load(); outstanding != 0 {
		t.Fatalf("parser allocation units after waiter release = %d, want 0", outstanding)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
	if got := cacheReleaseCalls.Load(); got != 1 {
		t.Fatalf("cache reservation release calls after repeated Close = %d, want exactly 1", got)
	}
}
