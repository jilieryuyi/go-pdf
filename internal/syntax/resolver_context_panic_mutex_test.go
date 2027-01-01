package syntax

import (
	"bytes"
	"context"
	"testing"
	"time"
)

type panicOnResolverErrContext struct {
	context.Context
	panicAt int
	checks  int
	message string
}

func (c *panicOnResolverErrContext) Err() error {
	c.checks++
	if c.checks == c.panicAt {
		panic(c.message)
	}
	return nil
}

type panicAfterCacheReservationContext struct {
	context.Context
	reserved bool
}

func (c *panicAfterCacheReservationContext) Err() error {
	if c.reserved {
		panic("resolver publication context panic under mutex")
	}
	return nil
}

func TestResolveContextUnlocksResolverWhenContextErrPanicsDuringAdmission(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := &panicOnResolverErrContext{Context: context.Background(), panicAt: 2, message: "resolver admission context panic"}

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _ = resolver.ResolveContext(ctx, Reference{ObjectNumber: 7})
	}()
	if recovered != "resolver context panic under mutex" {
		t.Fatalf("ResolveContext panic = %v, want injected admission panic", recovered)
	}

	done := make(chan error, 1)
	go func() {
		_, err := resolver.Resolve(Reference{ObjectNumber: 7})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Resolve after context panic: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("resolver mutex remained locked after Context.Err panic during admission")
	}
}

func TestResolveContextUnlocksResolverWhenContextErrPanicsDuringPublication(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	ctx := &panicAfterCacheReservationContext{Context: context.Background()}
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			ctx.reserved = true
			return func() {}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		_, _ = resolver.ResolveContext(ctx, Reference{ObjectNumber: 7})
	}()
	select {
	case recovered := <-done:
		if recovered != "resolver publication context panic under mutex" {
			t.Fatalf("ResolveContext panic = %v, want injected publication panic", recovered)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("resolver deadlocked while recovering publication Context.Err panic")
	}

	resolveDone := make(chan error, 1)
	go func() {
		_, err := resolver.Resolve(Reference{ObjectNumber: 7})
		resolveDone <- err
	}()
	select {
	case err := <-resolveDone:
		if err != nil {
			t.Fatalf("Resolve after publication Context.Err panic: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("resolver admission mutex remained locked after publication Context.Err panic")
	}

	closeDone := make(chan struct{})
	go func() {
		_ = resolver.Close()
		close(closeDone)
	}()
	select {
	case <-closeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("resolver mutex remained locked after publication Context.Err panic")
	}
}


func TestResolveContextUnlocksResolverWhenContextErrPanicsDuringCacheHit(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ref := Reference{ObjectNumber: 7}
	if _, err := resolver.Resolve(ref); err != nil {
		t.Fatal(err)
	}
	ctx := &panicOnResolverErrContext{Context: context.Background(), panicAt: 3, message: "resolver cache-hit context panic"}

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _ = resolver.ResolveContext(ctx, ref)
	}()
	if recovered != "resolver cache-hit context panic" {
		t.Fatalf("ResolveContext cache-hit panic = %v, want injected cache-hit panic", recovered)
	}

	done := make(chan struct{})
	go func() {
		_ = resolver.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("resolver mutex remained locked after cache-hit Context.Err panic")
	}
}
