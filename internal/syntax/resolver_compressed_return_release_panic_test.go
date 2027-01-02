package syntax

import (
	"bytes"
	"context"
	"testing"
)

func TestObjectResolverCompressedMemberReturnReleasePanicReleasesTransferredParserLease(t *testing.T) {
	compressedRef := Reference{ObjectNumber: 2, Generation: 0}
	containerRef := Reference{ObjectNumber: 1, Generation: 0}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("2 0 /Foo"),
	}
	const releasePanic = "decoded object-stream release panic after member parse"
	var admittedUnits, releasedUnits uint64
	var decodedReleaseCalls int
	var containerReleaseCalls int
	containerOwner := newParserAllocationOwner(func() { containerReleaseCalls++ })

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
				decodedReleaseCalls++
				panic(releasePanic)
			}, nil
		},
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admittedUnits += units
			return func() { releasedUnits += units }, nil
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
			if recovered := recover(); recovered != releasePanic {
				t.Fatalf("compressed-member return panic = %v, want decoded release panic %q", recovered, releasePanic)
			}
		}()
		_, _, _ = resolver.readCompressedObject(context.Background(), compressedRef, XRefEntry{
			Kind: XRefCompressed, ObjectStream: 1, ObjectStreamIndex: 0,
		})
	}()

	if admittedUnits == 0 {
		t.Fatal("compressed member parser did not acquire a parser allocation lease")
	}
	if releasedUnits != admittedUnits {
		t.Fatalf("parser allocation units after interrupted return = admitted %d, released %d; want complete release", admittedUnits, releasedUnits)
	}
	if decodedReleaseCalls != 1 {
		t.Fatalf("decoded external release callback calls = %d, want exactly one", decodedReleaseCalls)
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
		t.Fatalf("object-stream resources after interrupted return = (decoded %d/%d, header %d/%d, calls %d), want all zero",
			decodedUsed, decodedWaiters, headerUsed, headerWaiters, decodedCalls)
	}

	containerOwner.mu.Lock()
	containerRefs, containerReleased := containerOwner.refs, containerOwner.released
	containerOwner.mu.Unlock()
	if containerRefs != 1 || containerReleased {
		t.Fatalf("container parser owner after interrupted return = (refs %d, released %v), want cache's sole reference", containerRefs, containerReleased)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close after interrupted compressed-member return: %v", err)
	}
	if containerReleaseCalls != 1 {
		t.Fatalf("container parser owner release calls after Close = %d, want exactly one", containerReleaseCalls)
	}
}
