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
	if recovered != "resolver admission context panic" {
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


type countingResolverErrContext struct {
	context.Context
	checks int
}

func (c *countingResolverErrContext) Err() error {
	c.checks++
	return nil
}

func TestAcquireDecodedObjectStreamDoesNotCallContextUnderResolverMutex(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:          64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := &panicOnResolverErrContext{
		Context: context.Background(),
		panicAt: 7, // inject at the final checkpoint after waiting for the publication mutex
		message: "decoded object-stream publication context panic",
	}
	key := Reference{ObjectNumber: 10}
	stream := Stream{Data: []byte("5 0 42")}
	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		_, _, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
		if acquireErr != nil {
			panic(acquireErr)
		}
		release()
	}()
	select {
	case recovered := <-done:
		if recovered != "decoded object-stream publication context panic" {
			t.Fatalf("decoded object-stream acquisition panic = %v, want injected publication Context.Err panic", recovered)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("decoded object-stream publication deadlocked while recovering caller Context.Err panic")
	}
	if ctx.checks != 7 {
		t.Fatalf("Context.Err checks = %d, want 7 checks outside resolver publication lock", ctx.checks)
	}
	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("decoded object-stream calls retained after release = %d, want 0", remaining)
	}
}

func TestAcquireObjectStreamHeaderContextPanicDoesNotDeadlockPublicationCleanup(t *testing.T) {
	stream := Stream{Dictionary: Dictionary{
		"Type":  Name("ObjStm"),
		"N":     Number(1),
		"First": Number(4),
	}, Data: []byte("5 0 42")}
	decoded := []byte("5 0 42")
	opts := ObjectStreamOptions{MaxObjects: 1, MaxDecodedBytes: 64}

	baselineResolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxConcurrentObjectStreamHeaderBytes: objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	baseline := &countingResolverErrContext{Context: context.Background()}
	baselineCall := &decodedObjectStreamCall{}
	if _, err := baselineResolver.acquireObjectStreamHeader(baseline, baselineCall, stream, decoded, opts); err != nil {
		t.Fatalf("baseline header acquisition: %v", err)
	}
	baselineCall.headerMu.Lock()
	baselineReservation := baselineCall.headerReservation
	baselineCall.headerReservation = 0
	baselineCall.header = nil
	baselineCall.headerMu.Unlock()
	if baselineReservation > 0 {
		baselineResolver.objectStreamHeaderBudget.release(baselineReservation)
	}

	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxConcurrentObjectStreamHeaderBytes: objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := &panicOnResolverErrContext{
		Context: context.Background(),
		panicAt: baseline.checks,
		message: "object-stream header publication context panic",
	}
	call := &decodedObjectStreamCall{}
	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		_, _ = resolver.acquireObjectStreamHeader(ctx, call, stream, decoded, opts)
	}()
	select {
	case recovered := <-done:
		if recovered != ctx.message {
			t.Fatalf("header publication panic = %v, want %q", recovered, ctx.message)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("object-stream header cleanup deadlocked after Context.Err panic")
	}
	call.headerMu.Lock()
	building := call.headerBuilding
	call.headerMu.Unlock()
	if building != nil {
		t.Fatal("object-stream header builder remained published after panic")
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	remaining := resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("header budget retained %d bytes after panic cleanup, want 0", remaining)
	}
}
