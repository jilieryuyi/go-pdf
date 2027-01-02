package syntax

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

func TestObjectResolverCloseDuringCacheReservationCallbackReleasesUnpublishedLease(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reservationEntered := make(chan struct{})
	allowReservation := make(chan struct{})
	releaseCalls := 0

	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			close(reservationEntered)
			<-allowReservation
			return func() { releaseCalls++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		release func()
		err     error
	}
	done := make(chan result, 1)
	go func() {
		_, release, resolveErr := resolver.ResolveWithLease(Reference{ObjectNumber: 1})
		done <- result{release: release, err: resolveErr}
	}()

	select {
	case <-reservationEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("cache reservation callback was not entered")
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close while cache reservation callback is blocked: %v", err)
	}
	if releaseCalls != 0 {
		t.Fatalf("cache reservation released before callback returned: calls=%d, want 0", releaseCalls)
	}
	close(allowReservation)

	var got result
	select {
	case got = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("ResolveWithLease did not finish after cache reservation callback returned")
	}
	if got.err != nil {
		t.Fatalf("ResolveWithLease after concurrent Close: %v", got.err)
	}
	if got.release == nil {
		t.Fatal("successful ResolveWithLease returned a nil caller release")
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after reservation publication raced with Close = (%d objects, %d bytes), want empty",
			resolver.CachedObjects(), resolver.CachedBytes())
	}
	if releaseCalls != 1 {
		t.Fatalf("unpublished cache reservation release calls = %d, want exactly one", releaseCalls)
	}

	got.release()
	got.release()
	if releaseCalls != 1 {
		t.Fatalf("caller lease release changed cache reservation calls to %d, want 1", releaseCalls)
	}
	resolver.mu.Lock()
	inflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("in-flight resolutions after concurrent Close = %d, want 0", inflight)
	}
}

func TestObjectResolverCacheReservationErrorReleasesPartialLease(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reservationErr := errors.New("parent cache budget rejected reservation")
	releaseCalls := 0

	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			return func() { releaseCalls++ }, reservationErr
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, release, resolveErr := resolver.ResolveWithLease(Reference{ObjectNumber: 1})
	if resolveErr != nil {
		t.Fatalf("cache-budget rejection should leave object resolution successful: %v", resolveErr)
	}
	if release == nil {
		t.Fatal("successful ResolveWithLease returned a nil caller release")
	}
	if releaseCalls != 1 {
		t.Fatalf("partial cache reservation release calls = %d, want exactly one", releaseCalls)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after rejected reservation = (%d objects, %d bytes), want empty",
			resolver.CachedObjects(), resolver.CachedBytes())
	}
	resolver.mu.Lock()
	inflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("in-flight resolutions after rejected cache reservation = %d, want 0", inflight)
	}

	release()
	release()
	if releaseCalls != 1 {
		t.Fatalf("caller lease release changed cache reservation calls to %d, want 1", releaseCalls)
	}
}
