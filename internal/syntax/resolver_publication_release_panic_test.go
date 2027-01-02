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
	data := []byte("1 0 obj null endobj\n7 0 obj null endobj")
	source := &resolverPublicationReleasePanicReader{
		data:    data,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	var admittedUnits atomic.Int64
	var releasedUnits atomic.Int64
	var cacheReservationCount atomic.Int32
	var cacheReleaseCalls atomic.Int32
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(bytes.Index(data, []byte("1 0 obj")))},
		7: {Kind: XRefInUse, Offset: uint64(bytes.Index(data, []byte("7 0 obj")))},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admittedUnits.Add(int64(units))
			return func() {
				releasedUnits.Add(int64(units))
			}, nil
		},
		ReserveCachedBytes: func(int64) (func(), error) {
			reservation := cacheReservationCount.Add(1)
			return func() {
				call := cacheReleaseCalls.Add(1)
				if reservation == 1 && call == 1 {
					panic("published cache reservation release panic")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Seed the one-entry cache. Its external reservation is released only when
	// object 7 is published and evicts this entry.
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("seed cache: %v", err)
	}
	resolver.source = source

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
		t.Fatalf("cache reservation release calls after eviction = %d, want exactly 1", got)
	}

	if err := resolver.Close(); err != nil {
		waiter.release()
		t.Fatalf("Close while waiter owns parser lease: %v", err)
	}
	if outstanding := admittedUnits.Load() - releasedUnits.Load(); outstanding <= 0 {
		waiter.release()
		t.Fatalf("parser allocation units after Close = %d, want caller lease to retain allocations", outstanding)
	}
	if got := cacheReleaseCalls.Load(); got != 2 {
		waiter.release()
		t.Fatalf("cache reservation release calls after Close = %d, want 2", got)
	}

	waiter.release()
	if outstanding := admittedUnits.Load() - releasedUnits.Load(); outstanding != 0 {
		t.Fatalf("parser allocation units after waiter release = %d, want 0", outstanding)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
	if got := cacheReleaseCalls.Load(); got != 2 {
		t.Fatalf("cache reservation release calls after repeated Close = %d, want exactly 2", got)
	}
}

func TestObjectResolverCanceledPublishedWaiterReleasesLeaseAfterProducerCacheReleasePanic(t *testing.T) {
	data := []byte("1 0 obj null endobj\n7 0 obj null endobj")
	source := &resolverPublicationReleasePanicReader{
		data:    data,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	var admittedUnits atomic.Int64
	var releasedUnits atomic.Int64
	var cacheReservationCount atomic.Int32
	var cacheReleaseCalls atomic.Int32
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(bytes.Index(data, []byte("1 0 obj")))},
		7: {Kind: XRefInUse, Offset: uint64(bytes.Index(data, []byte("7 0 obj")))},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admittedUnits.Add(int64(units))
			return func() { releasedUnits.Add(int64(units)) }, nil
		},
		ReserveCachedBytes: func(int64) (func(), error) {
			reservation := cacheReservationCount.Add(1)
			return func() {
				call := cacheReleaseCalls.Add(1)
				if reservation == 1 && call == 1 {
					panic("published cache reservation release panic")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("seed cache: %v", err)
	}
	resolver.source = source

	type producerResult struct{ panicValue any }
	producerDone := make(chan producerResult, 1)
	go func() {
		var result producerResult
		defer func() {
			result.panicValue = recover()
			producerDone <- result
		}()
		_, release, resolveErr := resolver.ResolveContextWithLease(context.Background(), Reference{ObjectNumber: 7})
		if release != nil {
			release()
		}
		if resolveErr != nil {
			panic(resolveErr)
		}
	}()

	select {
	case <-source.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter the source read")
	}

	waiterBase, cancelWaiter := context.WithCancel(context.Background())
	defer cancelWaiter()
	waiterContext := &resolverWaiterDeliveryContext{
		Context:       waiterBase,
		joined:        make(chan struct{}),
		deliver:       make(chan struct{}),
		allowDelivery: make(chan struct{}),
	}
	type waiterResult struct {
		release func()
		err     error
	}
	waiterDone := make(chan waiterResult, 1)
	go func() {
		_, release, resolveErr := resolver.ResolveContextWithLease(waiterContext, Reference{ObjectNumber: 7})
		waiterDone <- waiterResult{release: release, err: resolveErr}
	}()
	select {
	case <-waiterContext.joined:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not join the in-flight resolution")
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
	case <-waiterContext.deliver:
		// The result is published and the waiter owns its independent parser
		// lease, but delivery is paused before the final cancellation check.
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not reach the post-publication delivery checkpoint")
	}
	select {
	case result := <-producerDone:
		if result.panicValue != "published cache reservation release panic" {
			t.Fatalf("producer panic = %v, want cache reservation release panic", result.panicValue)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not finish after publication cleanup panic")
	}

	cancelWaiter()
	close(waiterContext.allowDelivery)
	select {
	case waiter := <-waiterDone:
		if waiter.err != context.Canceled {
			t.Fatalf("waiter error = %v, want context.Canceled", waiter.err)
		}
		if waiter.release != nil {
			waiter.release()
			t.Fatal("canceled waiter received a parser lease")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled published waiter did not release its lease")
	}

	if got := cacheReleaseCalls.Load(); got != 1 {
		t.Fatalf("cache reservation release calls after eviction = %d, want 1", got)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := cacheReleaseCalls.Load(); got != 2 {
		t.Fatalf("cache reservation release calls after Close = %d, want 2", got)
	}
	if outstanding := admittedUnits.Load() - releasedUnits.Load(); outstanding != 0 {
		t.Fatalf("parser allocation units after canceled waiter and Close = %d, want 0", outstanding)
	}
}

type resolverWaiterDeliveryPanicContext struct {
	context.Context
	calls         int
	joined        chan struct{}
	deliver       chan struct{}
	allowDelivery chan struct{}
}

func (c *resolverWaiterDeliveryPanicContext) Err() error {
	c.calls++
	if c.calls == 2 {
		close(c.joined)
	}
	if c.calls == 3 {
		close(c.deliver)
		<-c.allowDelivery
		panic("waiter delivery context panic")
	}
	return c.Context.Err()
}

func TestObjectResolverPublishedWaiterContextPanicAfterCloseReleasesLeaseAfterProducerCacheReleasePanic(t *testing.T) {
	data := []byte("1 0 obj null endobj\n7 0 obj null endobj")
	source := &resolverPublicationReleasePanicReader{
		data:    data,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	var admittedUnits atomic.Int64
	var releasedUnits atomic.Int64
	var cacheReservationCount atomic.Int32
	var cacheReleaseCalls atomic.Int32
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(bytes.Index(data, []byte("1 0 obj")))},
		7: {Kind: XRefInUse, Offset: uint64(bytes.Index(data, []byte("7 0 obj")))},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admittedUnits.Add(int64(units))
			return func() { releasedUnits.Add(int64(units)) }, nil
		},
		ReserveCachedBytes: func(int64) (func(), error) {
			reservation := cacheReservationCount.Add(1)
			return func() {
				call := cacheReleaseCalls.Add(1)
				if reservation == 1 && call == 1 {
					panic("published cache reservation release panic")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("seed cache: %v", err)
	}
	resolver.source = source

	producerDone := make(chan any, 1)
	go func() {
		defer func() { producerDone <- recover() }()
		_, release, resolveErr := resolver.ResolveContextWithLease(context.Background(), Reference{ObjectNumber: 7})
		if release != nil {
			release()
		}
		if resolveErr != nil {
			panic(resolveErr)
		}
	}()
	select {
	case <-source.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter the source read")
	}

	waiterContext := &resolverWaiterDeliveryPanicContext{
		Context:       context.Background(),
		joined:        make(chan struct{}),
		deliver:       make(chan struct{}),
		allowDelivery: make(chan struct{}),
	}
	waiterDone := make(chan any, 1)
	go func() {
		defer func() { waiterDone <- recover() }()
		_, release, resolveErr := resolver.ResolveContextWithLease(waiterContext, Reference{ObjectNumber: 7})
		if release != nil {
			release()
		}
		if resolveErr != nil {
			panic(resolveErr)
		}
	}()
	select {
	case <-waiterContext.joined:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not join the in-flight resolution")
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
	case <-waiterContext.deliver:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not reach the post-publication delivery checkpoint")
	}
	select {
	case recovered := <-producerDone:
		if recovered != "published cache reservation release panic" {
			t.Fatalf("producer panic = %v, want cache reservation release panic", recovered)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not finish after publication cleanup panic")
	}

	if err := resolver.Close(); err != nil {
		t.Fatalf("Close while waiter owns published lease: %v", err)
	}
	if got := cacheReleaseCalls.Load(); got != 2 {
		t.Fatalf("cache reservation release calls after Close = %d, want 2", got)
	}
	if outstanding := admittedUnits.Load() - releasedUnits.Load(); outstanding <= 0 {
		t.Fatalf("parser allocation units after Close = %d, want waiter lease to retain allocations", outstanding)
	}

	close(waiterContext.allowDelivery)
	select {
	case recovered := <-waiterDone:
		if recovered != "waiter delivery context panic" {
			t.Fatalf("waiter panic = %v, want delivery context panic", recovered)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not unwind after delivery context panic")
	}
	if outstanding := admittedUnits.Load() - releasedUnits.Load(); outstanding != 0 {
		t.Fatalf("parser allocation units after waiter panic cleanup = %d, want 0", outstanding)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
	if got := cacheReleaseCalls.Load(); got != 2 {
		t.Fatalf("cache reservation release calls after repeated Close = %d, want 2", got)
	}
}

func TestObjectResolverWaiterContextPanicReleasesOnlyItsPublishedLease(t *testing.T) {
	data := []byte("1 0 obj null endobj\n7 0 obj null endobj")
	source := &resolverPublicationReleasePanicReader{
		data:    data,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	var admittedUnits atomic.Int64
	var releasedUnits atomic.Int64
	var cacheReservationCount atomic.Int32
	var cacheReleaseCalls atomic.Int32
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(bytes.Index(data, []byte("1 0 obj")))},
		7: {Kind: XRefInUse, Offset: uint64(bytes.Index(data, []byte("7 0 obj")))},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admittedUnits.Add(int64(units))
			return func() { releasedUnits.Add(int64(units)) }, nil
		},
		ReserveCachedBytes: func(int64) (func(), error) {
			reservation := cacheReservationCount.Add(1)
			return func() {
				call := cacheReleaseCalls.Add(1)
				if reservation == 1 && call == 1 {
					panic("published cache reservation release panic")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("seed cache: %v", err)
	}
	resolver.source = source

	producerDone := make(chan any, 1)
	go func() {
		defer func() { producerDone <- recover() }()
		_, release, resolveErr := resolver.ResolveContextWithLease(context.Background(), Reference{ObjectNumber: 7})
		if release != nil {
			release()
		}
		if resolveErr != nil {
			panic(resolveErr)
		}
	}()
	select {
	case <-source.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter the source read")
	}

	panickingContext := &resolverWaiterDeliveryPanicContext{
		Context:       context.Background(),
		joined:        make(chan struct{}),
		deliver:       make(chan struct{}),
		allowDelivery: make(chan struct{}),
	}
	type waiterResult struct {
		object  IndirectObject
		release func()
		err     error
	}
	panickingWaiterDone := make(chan any, 1)
	go func() {
		defer func() { panickingWaiterDone <- recover() }()
		_, release, resolveErr := resolver.ResolveContextWithLease(panickingContext, Reference{ObjectNumber: 7})
		if release != nil {
			release()
		}
		if resolveErr != nil {
			panic(resolveErr)
		}
	}()
	select {
	case <-panickingContext.joined:
	case <-time.After(2 * time.Second):
		t.Fatal("panicking waiter did not join the in-flight resolution")
	}

	survivingWaiterDone := make(chan waiterResult, 1)
	go func() {
		object, release, resolveErr := resolver.ResolveContextWithLease(context.Background(), Reference{ObjectNumber: 7})
		survivingWaiterDone <- waiterResult{object: object, release: release, err: resolveErr}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.inflight[Reference{ObjectNumber: 7}]
		waiters := 0
		if call != nil {
			waiters = call.waiters
		}
		resolver.mu.Unlock()
		if waiters == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("in-flight waiter count = %d, want 2", waiters)
		}
		time.Sleep(time.Millisecond)
	}

	close(source.release)
	select {
	case <-panickingContext.deliver:
	case <-time.After(2 * time.Second):
		t.Fatal("panicking waiter did not reach the post-publication delivery checkpoint")
	}
	select {
	case recovered := <-producerDone:
		if recovered != "published cache reservation release panic" {
			t.Fatalf("producer panic = %v, want cache reservation release panic", recovered)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not finish after publication cleanup panic")
	}

	var surviving waiterResult
	select {
	case surviving = <-survivingWaiterDone:
	case <-time.After(2 * time.Second):
		t.Fatal("surviving waiter did not receive its independent lease")
	}
	if surviving.err != nil {
		t.Fatalf("surviving waiter resolve: %v", surviving.err)
	}
	if surviving.release == nil {
		t.Fatal("surviving waiter received a nil parser lease")
	}
	if _, ok := surviving.object.Value.(Null); !ok {
		t.Fatalf("surviving waiter object value = %T, want Null", surviving.object.Value)
	}

	if err := resolver.Close(); err != nil {
		surviving.release()
		t.Fatalf("Close while waiters own published leases: %v", err)
	}
	if got := cacheReleaseCalls.Load(); got != 2 {
		surviving.release()
		t.Fatalf("cache reservation release calls after Close = %d, want 2", got)
	}
	if outstanding := admittedUnits.Load() - releasedUnits.Load(); outstanding <= 0 {
		surviving.release()
		t.Fatalf("parser allocation units after Close = %d, want both waiter leases to retain allocations", outstanding)
	}

	close(panickingContext.allowDelivery)
	select {
	case recovered := <-panickingWaiterDone:
		if recovered != "waiter delivery context panic" {
			surviving.release()
			t.Fatalf("panicking waiter panic = %v, want delivery context panic", recovered)
		}
	case <-time.After(2 * time.Second):
		surviving.release()
		t.Fatal("panicking waiter did not unwind")
	}
	if outstanding := admittedUnits.Load() - releasedUnits.Load(); outstanding <= 0 {
		surviving.release()
		t.Fatalf("parser allocation units after panicking waiter cleanup = %d, want surviving lease to retain allocations", outstanding)
	}

	surviving.release()
	if outstanding := admittedUnits.Load() - releasedUnits.Load(); outstanding != 0 {
		t.Fatalf("parser allocation units after surviving waiter release = %d, want 0", outstanding)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
	if got := cacheReleaseCalls.Load(); got != 2 {
		t.Fatalf("cache reservation release calls after repeated Close = %d, want exactly 2", got)
	}
}

func TestObjectResolverSiblingWaiterLeaseReleasePanicAfterContextPanic(t *testing.T) {
	data := []byte("1 0 obj null endobj\n7 0 obj null endobj")
	source := &resolverPublicationReleasePanicReader{
		data:    data,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	var admittedUnits atomic.Int64
	var releasedUnits atomic.Int64
	var parserReleaseCalls atomic.Int32
	var panicOnParserRelease atomic.Bool
	var cacheReservationCount atomic.Int32
	var cacheReleaseCalls atomic.Int32
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(bytes.Index(data, []byte("1 0 obj")))},
		7: {Kind: XRefInUse, Offset: uint64(bytes.Index(data, []byte("7 0 obj")))},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admittedUnits.Add(int64(units))
			return func() {
				releasedUnits.Add(int64(units))
				if panicOnParserRelease.Load() {
					parserReleaseCalls.Add(1)
					panic("final parser allocation release panic")
				}
			}, nil
		},
		ReserveCachedBytes: func(int64) (func(), error) {
			reservation := cacheReservationCount.Add(1)
			return func() {
				call := cacheReleaseCalls.Add(1)
				if reservation == 1 && call == 1 {
					panic("published cache reservation release panic")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("seed cache: %v", err)
	}
	resolver.source = source

	producerDone := make(chan any, 1)
	go func() {
		defer func() { producerDone <- recover() }()
		_, release, resolveErr := resolver.ResolveContextWithLease(context.Background(), Reference{ObjectNumber: 7})
		if release != nil {
			release()
		}
		if resolveErr != nil {
			panic(resolveErr)
		}
	}()
	select {
	case <-source.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter the source read")
	}

	panickingContext := &resolverWaiterDeliveryPanicContext{
		Context:       context.Background(),
		joined:        make(chan struct{}),
		deliver:       make(chan struct{}),
		allowDelivery: make(chan struct{}),
	}
	panickingWaiterDone := make(chan any, 1)
	go func() {
		defer func() { panickingWaiterDone <- recover() }()
		_, release, resolveErr := resolver.ResolveContextWithLease(panickingContext, Reference{ObjectNumber: 7})
		if release != nil {
			release()
		}
		if resolveErr != nil {
			panic(resolveErr)
		}
	}()
	select {
	case <-panickingContext.joined:
	case <-time.After(2 * time.Second):
		t.Fatal("panicking waiter did not join the in-flight resolution")
	}

	type waiterResult struct {
		release func()
		err     error
	}
	survivingWaiterDone := make(chan waiterResult, 1)
	go func() {
		_, release, resolveErr := resolver.ResolveContextWithLease(context.Background(), Reference{ObjectNumber: 7})
		survivingWaiterDone <- waiterResult{release: release, err: resolveErr}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.inflight[Reference{ObjectNumber: 7}]
		waiters := 0
		if call != nil {
			waiters = call.waiters
		}
		resolver.mu.Unlock()
		if waiters == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("in-flight waiter count = %d, want 2", waiters)
		}
		time.Sleep(time.Millisecond)
	}

	close(source.release)
	select {
	case <-panickingContext.deliver:
	case <-time.After(2 * time.Second):
		t.Fatal("panicking waiter did not reach final delivery checkpoint")
	}
	select {
	case recovered := <-producerDone:
		if recovered != "published cache reservation release panic" {
			t.Fatalf("producer panic = %v, want cache reservation release panic", recovered)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not finish publication cleanup")
	}
	surviving := <-survivingWaiterDone
	if surviving.err != nil || surviving.release == nil {
		t.Fatalf("surviving waiter result = (release nil: %t, err: %v), want a live lease", surviving.release == nil, surviving.err)
	}
	if err := resolver.Close(); err != nil {
		surviving.release()
		t.Fatalf("Close: %v", err)
	}

	close(panickingContext.allowDelivery)
	select {
	case recovered := <-panickingWaiterDone:
		if recovered != "waiter delivery context panic" {
			surviving.release()
			t.Fatalf("panicking waiter panic = %v, want delivery context panic", recovered)
		}
	case <-time.After(2 * time.Second):
		surviving.release()
		t.Fatal("panicking waiter did not unwind")
	}
	if calls := parserReleaseCalls.Load(); calls != 0 {
		surviving.release()
		t.Fatalf("parser release callbacks after one waiter abandoned = %d, want 0 while sibling lease remains", calls)
	}
	if outstanding := admittedUnits.Load() - releasedUnits.Load(); outstanding <= 0 {
		surviving.release()
		t.Fatalf("parser allocation units before final sibling release = %d, want positive", outstanding)
	}

	// The seeded cache entry is also released during the producer's LRU
	// eviction. Keep that earlier cleanup non-panicking; inject the parser
	// release panic only when the surviving waiter drops the final target lease.
	panicOnParserRelease.Store(true)
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		surviving.release()
	}()
	if recovered != "final parser allocation release panic" {
		t.Fatalf("final sibling lease release panic = %v, want parser allocation release panic", recovered)
	}
	if calls := parserReleaseCalls.Load(); calls == 0 {
		t.Fatal("final sibling lease release did not invoke parser allocation callbacks")
	}
	if outstanding := admittedUnits.Load() - releasedUnits.Load(); outstanding != 0 {
		t.Fatalf("parser allocation units after final sibling release = %d, want 0", outstanding)
	}
	surviving.release()
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
	if got := cacheReleaseCalls.Load(); got != 2 {
		t.Fatalf("cache reservation release calls after repeated Close = %d, want exactly 2", got)
	}
}


type resolverWaiterDonePanicContext struct {
	context.Context
	entered chan struct{}
	proceed chan struct{}
}

func (c *resolverWaiterDonePanicContext) Done() <-chan struct{} {
	close(c.entered)
	<-c.proceed
	panic("waiter Done panic")
}

func TestObjectResolverWaiterDonePanicReleasesPublishedLeaseAndPreservesPanic(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	source := &resolverPublicationReleasePanicReader{
		data:    data,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	var admittedUnits atomic.Int64
	var releasedUnits atomic.Int64
	var releaseCalls atomic.Int32
	resolver, err := NewObjectResolver(source, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admittedUnits.Add(int64(units))
			return func() {
				releasedUnits.Add(int64(units))
				releaseCalls.Add(1)
				panic("parser allocation release panic")
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	type producerResult struct {
		release func()
		err     error
	}
	producerDone := make(chan producerResult, 1)
	go func() {
		_, release, resolveErr := resolver.ResolveContextWithLease(context.Background(), Reference{ObjectNumber: 7})
		producerDone <- producerResult{release: release, err: resolveErr}
	}()
	select {
	case <-source.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter the source read")
	}

	waiterContext := &resolverWaiterDonePanicContext{
		Context: context.Background(),
		entered: make(chan struct{}),
		proceed: make(chan struct{}),
	}
	waiterDone := make(chan any, 1)
	go func() {
		defer func() { waiterDone <- recover() }()
		_, _, _ = resolver.ResolveContextWithLease(waiterContext, Reference{ObjectNumber: 7})
	}()
	select {
	case <-waiterContext.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not enter Context.Done while waiting")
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
	var producer producerResult
	select {
	case producer = <-producerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not publish while waiter Context.Done was blocked")
	}
	if producer.err != nil || producer.release == nil {
		t.Fatalf("producer result = (release nil: %t, err: %v), want successful leased result", producer.release == nil, producer.err)
	}
	if err := resolver.Close(); err != nil {
		producer.release()
		t.Fatalf("Close while waiter claim owns its lease: %v", err)
	}
	producer.release()
	if outstanding := admittedUnits.Load() - releasedUnits.Load(); outstanding <= 0 {
		t.Fatalf("parser allocation units before waiter abandonment = %d, want waiter claim to retain allocations", outstanding)
	}

	close(waiterContext.proceed)
	select {
	case recovered := <-waiterDone:
		if recovered != "waiter Done panic" {
			t.Fatalf("waiter panic = %v, want original Context.Done panic", recovered)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not unwind after Context.Done panic")
	}
	if calls := releaseCalls.Load(); calls == 0 {
		t.Fatal("abandoned published waiter did not release parser allocation callbacks")
	}
	if outstanding := admittedUnits.Load() - releasedUnits.Load(); outstanding != 0 {
		t.Fatalf("parser allocation units after Done panic cleanup = %d, want 0", outstanding)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
}
