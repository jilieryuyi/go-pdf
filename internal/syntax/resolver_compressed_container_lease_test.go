package syntax

import (
	"bytes"
	"context"
	"sync"
	"testing"
)

func TestObjectResolverCompressedMemberRetainsContainerParserLeaseDuringEviction(t *testing.T) {
	data := []byte("10 0 obj\n<< /Type /ObjStm /N 1 /First 4 /Length 8 >>\nstream\n5 0 /Foo\nendstream\nendobj\n20 0 obj (evictor) endobj")
	evictorOffset := bytes.Index(data, []byte("20 0 obj"))
	if evictorOffset < 0 {
		t.Fatal("evictor object fixture is missing")
	}

	var mu sync.Mutex
	var nextReservation uint64
	reservations := make(map[uint64]bool)
	decodeEntered := make(chan struct{})
	allowDecode := make(chan struct{})
	var allowDecodeOnce sync.Once
	unblockDecode := func() { allowDecodeOnce.Do(func() { close(allowDecode) }) }
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		10: {Kind: XRefInUse, Offset: 0, Generation: 0},
		20: {Kind: XRefInUse, Offset: uint64(evictorOffset), Generation: 0},
		5:  {Kind: XRefCompressed, ObjectStream: 10, ObjectStreamIndex: 0},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			mu.Lock()
			nextReservation++
			id := nextReservation
			reservations[id] = false
			mu.Unlock()
			return func() {
				mu.Lock()
				reservations[id] = true
				mu.Unlock()
			}, nil
		},
		ReserveDecodedBytes: func(int64) (func(), error) {
			close(decodeEntered)
			<-allowDecode
			return func() {}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer resolver.Close()
	defer unblockDecode()

	type result struct {
		object IndirectObject
		err    error
	}
	resolved := make(chan result, 1)
	go func() {
		object, err := resolver.Resolve(Reference{ObjectNumber: 5})
		resolved <- result{object: object, err: err}
	}()

	<-decodeEntered
	mu.Lock()
	containerReservations := make([]uint64, 0, len(reservations))
	for id, released := range reservations {
		if !released {
			containerReservations = append(containerReservations, id)
		}
	}
	mu.Unlock()
	if len(containerReservations) == 0 {
		t.Fatal("container parsing left no retained parser-allocation reservations")
	}

	if _, err := resolver.Resolve(Reference{ObjectNumber: 20}); err != nil {
		t.Fatalf("resolve cache-evicting object: %v", err)
	}
	mu.Lock()
	for _, id := range containerReservations {
		if reservations[id] {
			mu.Unlock()
			t.Fatalf("container parser reservation %d was released by cache eviction while compressed member was still using it", id)
		}
	}
	mu.Unlock()

	unblockDecode()
	got := <-resolved
	if got.err != nil {
		t.Fatalf("resolve compressed member: %v", got.err)
	}
	name, ok := got.object.Value.(Name)
	if !ok || string(name) != "Foo" {
		t.Fatalf("compressed member value = %#v, want Name(Foo)", got.object.Value)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, id := range containerReservations {
		if !reservations[id] {
			t.Errorf("container parser reservation %d was not released after compressed-member parsing completed", id)
		}
	}
}


func TestObjectResolverCompressedMemberReleasePanicsPreservePrimaryPanicAndSettleLeases(t *testing.T) {
	data := []byte("10 0 obj\n<< /Type /ObjStm /N 1 /First 4 /Length 8 >>\nstream\n5 0 /Foo\nendstream\nendobj")
	var mu sync.Mutex
	var admitted, released uint64
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		10: {Kind: XRefInUse, Offset: 0, Generation: 0},
		5:  {Kind: XRefCompressed, ObjectStream: 10, ObjectStreamIndex: 0},
	}}, ResolverOptions{
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			mu.Lock()
			admitted += units
			mu.Unlock()
			return func() {
				mu.Lock()
				released += units
				mu.Unlock()
				panic("parser allocation release panic")
			}, nil
		},
		ReserveDecodedBytes: func(int64) (func(), error) {
			return func() { panic("decoded payload release panic") }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	func() {
		defer func() {
			if recovered := recover(); recovered != "decoded payload release panic" {
				t.Fatalf("Resolve panic = %v, want decoded payload release panic", recovered)
			}
		}()
		_, _ = resolver.Resolve(Reference{ObjectNumber: 5})
	}()

	// The container remains cache-owned after the compressed operation. Close
	// must settle that final reference even though every external parser
	// reservation callback panics after recording its exactly-once release.
	func() {
		defer func() { _ = recover() }()
		_ = resolver.Close()
	}()

	mu.Lock()
	defer mu.Unlock()
	if admitted == 0 {
		t.Fatal("compressed member parsing did not acquire parser allocation reservations")
	}
	if released != admitted {
		t.Fatalf("parser allocation reservations released = %d, admitted = %d; cleanup was interrupted by a release panic", released, admitted)
	}
}

func TestObjectResolverCompressedMemberAdmissionPanicSurvivesNestedReleasePanics(t *testing.T) {
	compressedRef := Reference{ObjectNumber: 2, Generation: 0}
	containerRef := Reference{ObjectNumber: 1, Generation: 0}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("2 0 [ /Foo /Bar ]"),
	}
	const admissionPanic = "compressed member admission panic"
	const parserReleasePanic = "member parser release panic"
	const decodedReleasePanic = "decoded payload release panic"
	const containerReleasePanic = "container parser release panic"
	admissions := 0
	parserReleases := 0
	decodedReleases := 0
	containerReleases := 0
	containerOwner := newParserAllocationOwner(func() {
		containerReleases++
		panic(containerReleasePanic)
	})
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{
		Entries: map[uint32]XRefEntry{
			1: {Kind: XRefInUse, Generation: 0},
			2: {Kind: XRefCompressed, Generation: 0, ObjectStream: 1, ObjectStreamIndex: 0},
		},
	}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
		ReserveParserAllocationUnits: func(uint64) (func(), error) {
			admissions++
			if admissions == 2 {
				panic(admissionPanic)
			}
			return func() {
				parserReleases++
				panic(parserReleasePanic)
			}, nil
		},
		ReserveDecodedBytes: func(int64) (func(), error) {
			return func() {
				decodedReleases++
				panic(decodedReleasePanic)
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	resolver.mu.Lock()
	resolver.cache[containerRef] = resolver.lru.PushFront(cachedObject{
		ref: containerRef,
		object: IndirectObject{
			ObjectNumber: 1, Generation: 0, Value: stream,
		},
		size: 1,
		owner: containerOwner,
	})
	resolver.mu.Unlock()

	func() {
		defer func() {
			if recovered := recover(); recovered != admissionPanic {
				t.Fatalf("compressed-member panic = %v, want original admission panic %q", recovered, admissionPanic)
			}
		}()
		_, _, _ = resolver.readCompressedObject(context.Background(), compressedRef, XRefEntry{
			Kind: XRefCompressed, ObjectStream: 1, ObjectStreamIndex: 0,
		})
	}()
	if admissions != 2 || parserReleases != 1 || decodedReleases != 1 {
		t.Fatalf("admission/parser-release/decoded-release callbacks = (%d, %d, %d), want (2, 1, 1)", admissions, parserReleases, decodedReleases)
	}

	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.mu.Lock()
	decodedCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if decodedUsed != 0 || decodedWaiters != 0 || headerUsed != 0 || headerWaiters != 0 || decodedCalls != 0 {
		t.Fatalf("resources after nested release panics = (decoded %d/%d, header %d/%d, calls %d), want all zero", decodedUsed, decodedWaiters, headerUsed, headerWaiters, decodedCalls)
	}

	containerOwner.mu.Lock()
	containerRefs := containerOwner.refs
	containerReleased := containerOwner.released
	containerOwner.mu.Unlock()
	if containerRefs != 1 || containerReleased {
		t.Fatalf("container parser owner after member unwind = (refs %d, released %v), want cache's sole reference", containerRefs, containerReleased)
	}
	func() {
		defer func() {
			if recovered := recover(); recovered != containerReleasePanic {
				t.Fatalf("Close panic = %v, want %q", recovered, containerReleasePanic)
			}
		}()
		_ = resolver.Close()
	}()
	if containerReleases != 1 {
		t.Fatalf("container parser release callbacks = %d, want exactly 1", containerReleases)
	}
}



func TestObjectResolverCloseAggregatesParserAndCacheReleasePanicsAcrossEntries(t *testing.T) {
	const (
		firstParserPanic = "first parser release panic"
		firstCachePanic  = "first cache release panic"
		secondParserPanic = "second parser release panic"
		secondCachePanic  = "second cache release panic"
	)
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	var callbacks []string
	makeOwner := func(label, panicValue string) *parserAllocationOwner {
		return newParserAllocationOwner(func() {
			callbacks = append(callbacks, label)
			panic(panicValue)
		})
	}
	makeCacheRelease := func(label, panicValue string) func() {
		return func() {
			callbacks = append(callbacks, label)
			panic(panicValue)
		}
	}

	firstRef := Reference{ObjectNumber: 1}
	secondRef := Reference{ObjectNumber: 2}
	resolver.mu.Lock()
	resolver.cache[firstRef] = resolver.lru.PushFront(cachedObject{
		ref: firstRef, size: 1, owner: makeOwner("first parser", firstParserPanic),
		cacheRelease: makeCacheRelease("first cache", firstCachePanic),
	})
	resolver.cacheBytes++
	resolver.cache[secondRef] = resolver.lru.PushFront(cachedObject{
		ref: secondRef, size: 1, owner: makeOwner("second parser", secondParserPanic),
		cacheRelease: makeCacheRelease("second cache", secondCachePanic),
	})
	resolver.cacheBytes++
	resolver.mu.Unlock()

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_ = resolver.Close()
	}()
	if recovered != firstParserPanic {
		t.Fatalf("Close panic = %v, want first detached parser-release panic %q", recovered, firstParserPanic)
	}
	wantCallbacks := []string{"first parser", "first cache", "second parser", "second cache"}
	if len(callbacks) != len(wantCallbacks) {
		t.Fatalf("release callbacks = %v, want %v", callbacks, wantCallbacks)
	}
	for i := range wantCallbacks {
		if callbacks[i] != wantCallbacks[i] {
			t.Fatalf("release callback order = %v, want %v", callbacks, wantCallbacks)
		}
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after panicking Close = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close after aggregated release panics: %v", err)
	}
	if len(callbacks) != len(wantCallbacks) {
		t.Fatalf("repeated Close reran release callbacks: %v", callbacks)
	}
}
