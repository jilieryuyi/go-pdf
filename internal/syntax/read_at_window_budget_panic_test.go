package syntax

import (
	"bytes"
	"context"
	"testing"
	"time"
)

type panicDoneReadWindowContext struct {
	context.Context
	doneCalls     int
	doneRequested chan struct{}
	allowPanic    chan struct{}
}

func (c *panicDoneReadWindowContext) Done() <-chan struct{} {
	c.doneCalls++
	if c.doneCalls == 1 {
		// readAtWindowContext first consults Done while acquiring its read
		// slot. Let that select proceed; the second call is made by the
		// budget admission after its waiter has been queued.
		return nil
	}
	close(c.doneRequested)
	<-c.allowPanic
	panic("object-stream header parser panic")
}

func TestReadAtWindowReleasesSlotWhenBudgetContextDonePanics(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("data")), 4, XRefTable{}, ResolverOptions{
		InitialReadBytes:       4,
		MaxObjectBytes:         4,
		MaxConcurrentReadBytes: 4,
		MaxConcurrentReads:     2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := resolver.readBudget.acquire(context.Background(), 4); err != nil {
		t.Fatal(err)
	}
	held := true
	t.Cleanup(func() {
		if held {
			resolver.readBudget.release(4)
		}
	})

	ctx := &panicDoneReadWindowContext{
		Context:       context.Background(),
		doneRequested: make(chan struct{}),
		allowPanic:    make(chan struct{}),
	}
	result := make(chan any, 1)
	go func() {
		defer func() { result <- recover() }()
		_, _, _, _ = resolver.readAtWindowContext(ctx, 4, 0, true)
	}()

	waitForSourceReadBudgetWaiters(t, resolver.readBudget, 1)
	select {
	case <-ctx.doneRequested:
	case <-time.After(time.Second):
		t.Fatal("read-window budget admission did not enter Context.Done")
	}
	close(ctx.allowPanic)

	select {
	case recovered := <-result:
		if recovered != "object-stream header parser panic" {
			t.Fatalf("read-window panic = %v, want injected Context.Done panic", recovered)
		}
	case <-time.After(time.Second):
		t.Fatal("read-window admission did not return after Context.Done panic")
	}

	resolver.readBudget.mu.Lock()
	used, waiters := resolver.readBudget.used, len(resolver.readBudget.waiters)
	resolver.readBudget.mu.Unlock()
	if used != 4 || waiters != 0 {
		t.Fatalf("budget after Context.Done panic = (%d bytes, %d waiters), want (4, 0)", used, waiters)
	}
	if got := len(resolver.readSlots); got != 0 {
		t.Fatalf("read slots after budget Context.Done panic = %d, want 0", got)
	}

	resolver.readBudget.release(4)
	held = false
	_, n, readErr, release := resolver.readAtWindowContext(context.Background(), 4, 0, true)
	if readErr != nil || n != 4 {
		t.Fatalf("follow-up read = (%d, %v), want (4, nil)", n, readErr)
	}
	release()
	resolver.readBudget.mu.Lock()
	used, waiters = resolver.readBudget.used, len(resolver.readBudget.waiters)
	resolver.readBudget.mu.Unlock()
	if used != 0 || waiters != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("resources after follow-up read = (%d bytes, %d waiters, %d slots), want (0, 0, 0)", used, waiters, len(resolver.readSlots))
	}
}
