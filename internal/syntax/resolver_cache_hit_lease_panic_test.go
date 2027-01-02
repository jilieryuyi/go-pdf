package syntax

import (
	"bytes"
	"context"
	"sync"
	"testing"
	"time"
)

type cacheHitLeasePanicContext struct {
	context.Context
	resolver *ObjectResolver
	entered  chan struct{}
	release  chan struct{}
	checks   int
}

func (c *cacheHitLeasePanicContext) Err() error {
	c.checks++
	if c.checks == 3 {
		if err := c.resolver.Close(); err != nil {
			panic(err)
		}
		close(c.entered)
		<-c.release
		panic("cache-hit context panic")
	}
	return nil
}

func TestObjectResolverCacheHitLeaseCleanupPreservesContextPanic(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	var mu sync.Mutex
	var admitted, released uint64
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{1: {Kind: XRefInUse, Offset: 0}},
	}, ResolverOptions{
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			mu.Lock()
			admitted += units
			mu.Unlock()
			return func() {
				mu.Lock()
				released += units
				releaseCalls++
				mu.Unlock()
				panic("parser allocation release panic")
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("initial Resolve: %v", err)
	}

	ctx := &cacheHitLeasePanicContext{
		Context: context.Background(),
		resolver: resolver,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	type result struct {
		panicValue any
	}
	done := make(chan result, 1)
	go func() {
		var got result
		defer func() {
			got.panicValue = recover()
			done <- got
		}()
		_, _, _ = resolver.ResolveContextWithLease(ctx, Reference{ObjectNumber: 1})
	}()

	select {
	case <-ctx.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("cache-hit context checkpoint was not reached")
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after context-triggered Close = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	close(ctx.release)

	select {
	case got := <-done:
		if got.panicValue != "cache-hit context panic" {
			t.Fatalf("ResolveContextWithLease panic = %v, want cache-hit context panic", got.panicValue)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cache-hit lease cleanup did not finish")
	}

	mu.Lock()
	defer mu.Unlock()
	if admitted == 0 || admitted != released {
		t.Fatalf("parser allocation accounting after panicking cache-hit cleanup = admitted %d, released %d; want balanced nonzero accounting", admitted, released)
	}
	if releaseCalls == 0 {
		t.Fatal("cache-hit lease cleanup did not invoke parser allocation release callbacks")
	}
}
