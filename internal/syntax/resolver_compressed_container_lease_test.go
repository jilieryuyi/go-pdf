package syntax

import (
	"bytes"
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
	data := []byte("10 0 obj\\n<< /Type /ObjStm /N 1 /First 4 /Length 8 >>\\nstream\\n5 0 /Foo\\nendstream\\nendobj")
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
