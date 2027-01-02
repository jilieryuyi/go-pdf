package syntax

import (
	"bytes"
	"context"
	"testing"
)

func TestObjectResolverCompressedMemberParserPanicSurvivesDecodedLeaseReleasePanic(t *testing.T) {
	compressedRef := Reference{ObjectNumber: 2, Generation: 0}
	containerRef := Reference{ObjectNumber: 1, Generation: 0}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("2 0 [ /Foo /Bar ]"),
	}
	const parserPanic = "compressed member parser admission panic"
	const releasePanic = "decoded object-stream final release panic"
	admissions := 0
	parserReleases := 0
	decodedReleases := 0
	containerReleases := 0
	containerOwner := newParserAllocationOwner(func() { containerReleases++ })

	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{
		Entries: map[uint32]XRefEntry{
			1: {Kind: XRefInUse, Generation: 0},
			2: {Kind: XRefCompressed, Generation: 0, ObjectStream: 1, ObjectStreamIndex: 0},
		},
	}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
		ReserveDecodedBytes: func(int64) (func(), error) {
			return func() {
				decodedReleases++
				panic(releasePanic)
			}, nil
		},
		ReserveParserAllocationUnits: func(uint64) (func(), error) {
			admissions++
			if admissions == 2 {
				panic(parserPanic)
			}
			return func() { parserReleases++ }, nil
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
			if recovered := recover(); recovered != parserPanic {
				t.Fatalf("compressed-member panic = %v, want original parser admission panic %q", recovered, parserPanic)
			}
		}()
		_, _, _ = resolver.readCompressedObject(context.Background(), compressedRef, XRefEntry{
			Kind: XRefCompressed, ObjectStream: 1, ObjectStreamIndex: 0,
		})
	}()

	if admissions != 2 || parserReleases != 1 {
		t.Fatalf("parser admission/release callbacks = (%d, %d), want (2, 1)", admissions, parserReleases)
	}
	if decodedReleases != 1 {
		t.Fatalf("decoded external release callbacks = %d, want exactly one despite its panic", decodedReleases)
	}

	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed, decodedWaiters := resolver.decodedObjectStreamBudget.used, len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed, headerWaiters := resolver.objectStreamHeaderBudget.used, len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.mu.Lock()
	decodedCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if decodedUsed != 0 || decodedWaiters != 0 || headerUsed != 0 || headerWaiters != 0 || decodedCalls != 0 {
		t.Fatalf("object-stream resources after dual panic = (decoded %d/%d, header %d/%d, calls %d), want all zero",
			decodedUsed, decodedWaiters, headerUsed, headerWaiters, decodedCalls)
	}

	containerOwner.mu.Lock()
	containerRefs, containerReleased := containerOwner.refs, containerOwner.released
	containerOwner.mu.Unlock()
	if containerRefs != 1 || containerReleased {
		t.Fatalf("container parser owner after member panic = (refs %d, released %v), want cache's sole reference", containerRefs, containerReleased)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close after dual panic: %v", err)
	}
	if containerReleases != 1 {
		t.Fatalf("container parser owner releases after Close = %d, want exactly one", containerReleases)
	}
}
