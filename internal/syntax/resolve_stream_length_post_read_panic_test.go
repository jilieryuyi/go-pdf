package syntax

import (
	"bytes"
	"context"
	"testing"
)

func TestResolveStreamLengthReleasesWindowWhenPostReadContextErrPanics(t *testing.T) {
	data := []byte("1 0 obj\n4\nendobj\n")
	source := &completedReadAt{Reader: bytes.NewReader(data)}
	resolver, err := NewObjectResolver(source, int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{
			1: {Kind: XRefInUse, Offset: 0, Generation: 0},
		},
	}, ResolverOptions{
		InitialReadBytes:       int64(len(data)),
		MaxObjectBytes:         int64(len(data)),
		MaxConcurrentReadBytes: int64(len(data)),
		MaxConcurrentReads:     1,
	})
	if err != nil {
		t.Fatal(err)
	}
	externalReleases := 0
	resolver.opts.ReserveReadBytes = func(int64) (func(), error) {
		return func() { externalReleases++ }, nil
	}
	ctx := &panicErrAfterReadWindowContext{
		Context: context.Background(),
		source:  source,
	}

	var recovered any
	func() {
		defer func() {
			recovered = recover()
		}()
		_, _ = resolver.resolveStreamLengthContext(ctx, Reference{ObjectNumber: 1})
	}()
	if recovered != "post-read resolver context panic" {
		t.Fatalf("resolveStreamLengthContext panic = %v, want injected post-read Context.Err panic", recovered)
	}
	if ctx.postReadChecks != 2 {
		t.Fatalf("post-read Context.Err calls = %d, want 2", ctx.postReadChecks)
	}
	if externalReleases != 1 {
		t.Fatalf("external read lease releases = %d, want 1", externalReleases)
	}
	resolver.readBudget.mu.Lock()
	used, waiters := resolver.readBudget.used, len(resolver.readBudget.waiters)
	resolver.readBudget.mu.Unlock()
	if used != 0 || waiters != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("resources after post-read Context.Err panic = (%d bytes, %d waiters, %d slots), want (0, 0, 0)", used, waiters, len(resolver.readSlots))
	}
}
