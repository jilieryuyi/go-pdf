package syntax

import (
	"bytes"
	"context"
	"testing"
)

type completedReadAt struct {
	*bytes.Reader
	completed bool
}

func (r *completedReadAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.Reader.ReadAt(p, off)
	r.completed = true
	return n, err
}

type panicErrAfterReadWindowContext struct {
	context.Context
	source         *completedReadAt
	postReadChecks int
}

func (c *panicErrAfterReadWindowContext) Err() error {
	if c.source.completed {
		c.postReadChecks++
		if c.postReadChecks == 2 {
			panic("post-read resolver context panic")
		}
	}
	return nil
}

func (c *panicErrAfterReadWindowContext) Done() <-chan struct{} {
	return nil
}

func TestReadObjectReleasesWindowWhenPostReadContextErrPanics(t *testing.T) {
	source := &completedReadAt{Reader: bytes.NewReader([]byte("data"))}
	resolver, err := NewObjectResolver(source, 4, XRefTable{}, ResolverOptions{
		InitialReadBytes:       4,
		MaxObjectBytes:         4,
		MaxConcurrentReadBytes: 4,
		MaxConcurrentReads:     1,
	})
	if err != nil {
		t.Fatal(err)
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
		_, _, _ = resolver.readObject(ctx, Reference{ObjectNumber: 1}, 0)
	}()
	if recovered != "post-read resolver context panic" {
		t.Fatalf("readObject panic = %v, want injected post-read Context.Err panic", recovered)
	}
	if ctx.postReadChecks != 2 {
		t.Fatalf("post-read Context.Err calls = %d, want 2", ctx.postReadChecks)
	}
	resolver.readBudget.mu.Lock()
	used, waiters := resolver.readBudget.used, len(resolver.readBudget.waiters)
	resolver.readBudget.mu.Unlock()
	if used != 0 || waiters != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("resources after post-read Context.Err panic = (%d bytes, %d waiters, %d slots), want (0, 0, 0)", used, waiters, len(resolver.readSlots))
	}
}
