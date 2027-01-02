package syntax

import (
	"bytes"
	"testing"
)

func captureResolverCleanupPanic(release func()) (recovered any) {
	defer func() {
		recovered = recover()
	}()
	release()
	return nil
}

func TestObjectResolverCloseAttemptsAllCacheReleasesAfterOwnerPanic(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	var calls []string
	for _, objectNumber := range []uint32{1, 2} {
		number := objectNumber
		owner := newParserAllocationOwner(func() {
			calls = append(calls, "owner")
			panic("owner release panic")
		})
		resolver.mu.Lock()
		releases := resolver.cacheObjectLocked(
			Reference{ObjectNumber: number},
			IndirectObject{Value: Null{}},
			owner,
			func() { calls = append(calls, "cache") },
		)
		resolver.mu.Unlock()
		if len(releases) != 0 {
			t.Fatalf("unexpected eviction releases while seeding object %d: %d", number, len(releases))
		}
		owner.releaseReference()
	}

	recovered := captureResolverCleanupPanic(func() {
		_ = resolver.Close()
	})
	if recovered != "owner release panic" {
		t.Fatalf("Close panic = %v, want first owner release panic", recovered)
	}
	if len(calls) != 4 {
		t.Fatalf("release callbacks invoked = %v, want owner/cache for both entries", calls)
	}
	if calls[0] != "owner" || calls[1] != "cache" || calls[2] != "owner" || calls[3] != "cache" {
		t.Fatalf("release callback order = %v, want owner/cache for each detached entry", calls)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after panicking Close = (%d objects, %d bytes), want empty",
			resolver.CachedObjects(), resolver.CachedBytes())
	}

	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close after release panic: %v", err)
	}
	if len(calls) != 4 {
		t.Fatalf("repeated Close reran detached callbacks: %v", calls)
	}
}

func TestObjectResolverEvictionAttemptsCacheReleaseAfterOwnerPanic(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
		MaxCachedObjects: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	var calls []string
	owner := newParserAllocationOwner(func() {
		calls = append(calls, "owner")
		panic("evicted owner release panic")
	})
	resolver.mu.Lock()
	firstReleases := resolver.cacheObjectLocked(
		Reference{ObjectNumber: 1},
		IndirectObject{Value: Null{}},
		owner,
		func() { calls = append(calls, "cache") },
	)
	resolver.mu.Unlock()
	if len(firstReleases) != 0 {
		t.Fatalf("unexpected initial insertion releases: %d", len(firstReleases))
	}
	owner.releaseReference()

	resolver.mu.Lock()
	evictionReleases := resolver.cacheObjectLocked(
		Reference{ObjectNumber: 2},
		IndirectObject{Value: Null{}},
		nil,
		nil,
	)
	resolver.mu.Unlock()
	if len(evictionReleases) != 2 {
		t.Fatalf("eviction release callbacks = %d, want owner and cache callbacks", len(evictionReleases))
	}

	recovered := captureResolverCleanupPanic(func() {
		runCacheReservationReleases(evictionReleases)
	})
	if recovered != "evicted owner release panic" {
		t.Fatalf("eviction panic = %v, want first owner release panic", recovered)
	}
	if len(calls) != 2 || calls[0] != "owner" || calls[1] != "cache" {
		t.Fatalf("eviction callbacks invoked = %v, want owner then cache", calls)
	}
	if resolver.CachedObjects() != 1 {
		t.Fatalf("cached objects after eviction cleanup panic = %d, want the replacement entry", resolver.CachedObjects())
	}
	if _, ok := resolver.cache[Reference{ObjectNumber: 1}]; ok {
		t.Fatal("evicted entry remained in cache after cleanup panic")
	}
	if _, ok := resolver.cache[Reference{ObjectNumber: 2}]; !ok {
		t.Fatal("replacement entry missing after cleanup panic")
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close replacement cache entry: %v", err)
	}
}
