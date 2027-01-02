package syntax

import (
	"context"
	"testing"
	"time"
)

type panicDoneAfterGrantResolverContext struct {
	context.Context
	doneRequested chan struct{}
	allowPanic    chan struct{}
}

func (c *panicDoneAfterGrantResolverContext) Done() <-chan struct{} {
	close(c.doneRequested)
	<-c.allowPanic
	panic("object-stream header parser panic")
}

func TestSourceReadBudgetAcquireDonePanicAfterGrantReleasesReservation(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}

	ctx := &panicDoneAfterGrantResolverContext{
		Context:       context.Background(),
		doneRequested: make(chan struct{}),
		allowPanic:    make(chan struct{}),
	}
	result := make(chan any, 1)
	go func() {
		defer func() { result <- recover() }()
		_ = budget.acquire(ctx, 4)
	}()

	waitForSourceReadBudgetWaiters(t, budget, 1)
	select {
	case <-ctx.doneRequested:
	case <-time.After(time.Second):
		t.Fatal("acquire did not enter Context.Done")
	}

	// Grant the queued reservation while Context.Done is blocked. When Done
	// panics, acquire must release this already-granted reservation rather
	// than trying to remove a waiter that is no longer in the queue.
	budget.release(8)
	close(ctx.allowPanic)

	select {
	case recovered := <-result:
		if recovered != "object-stream header parser panic" {
			t.Fatalf("acquire panic = %v, want injected Done panic", recovered)
		}
	case <-time.After(time.Second):
		t.Fatal("Done panic after grant did not return")
	}

	budget.mu.Lock()
	used, waiters := budget.used, len(budget.waiters)
	budget.mu.Unlock()
	if used != 0 || waiters != 0 {
		t.Fatalf("budget after Done panic racing with grant = (%d bytes, %d waiters), want (0, 0)", used, waiters)
	}

	if err := budget.acquire(context.Background(), 4); err != nil {
		t.Fatalf("follow-up acquire after Done panic = %v, want nil", err)
	}
	budget.release(4)
}

type panicErrAfterQueuedGrantContext struct {
	context.Context
	checks        int
	doneRequested chan struct{}
	allowDone     chan struct{}
}

func (c *panicErrAfterQueuedGrantContext) Err() error {
	c.checks++
	if c.checks == 3 {
		panic("source-read budget queued post-grant Context.Err panic")
	}
	return nil
}

func (c *panicErrAfterQueuedGrantContext) Done() <-chan struct{} {
	close(c.doneRequested)
	<-c.allowDone
	return nil
}

func TestSourceReadBudgetAcquireQueuedGrantErrPanicReleasesReservation(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}

	ctx := &panicErrAfterQueuedGrantContext{
		Context:       context.Background(),
		doneRequested: make(chan struct{}),
		allowDone:     make(chan struct{}),
	}
	result := make(chan any, 1)
	go func() {
		defer func() { result <- recover() }()
		_ = budget.acquire(ctx, 8)
	}()

	waitForSourceReadBudgetWaiters(t, budget, 1)
	select {
	case <-ctx.doneRequested:
	case <-time.After(time.Second):
		t.Fatal("queued acquire did not enter Context.Done")
	}

	// Grant the queued reservation before allowing Done to return. The ready
	// branch's final Err checkpoint then panics and must return that grant.
	budget.release(8)
	close(ctx.allowDone)

	select {
	case recovered := <-result:
		if recovered != "source-read budget queued post-grant Context.Err panic" {
			t.Fatalf("queued post-grant Context.Err panic = %v, want injected panic", recovered)
		}
	case <-time.After(time.Second):
		t.Fatal("queued acquire did not return after post-grant Context.Err panic")
	}

	budget.mu.Lock()
	used, waiters, queueNil := budget.used, len(budget.waiters), budget.waiters == nil
	budget.mu.Unlock()
	if used != 0 || waiters != 0 || !queueNil {
		t.Fatalf("budget after queued post-grant Context.Err panic = (%d bytes, %d waiters, queue nil %t), want (0, 0, true)", used, waiters, queueNil)
	}

	if err := budget.acquire(context.Background(), 4); err != nil {
		t.Fatalf("follow-up acquire after queued post-grant panic = %v, want nil", err)
	}
	budget.release(4)
}
