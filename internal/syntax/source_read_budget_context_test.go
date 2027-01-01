package syntax

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestSourceReadBudgetRejectsNilContext(t *testing.T) {
	tests := []struct {
		name string
		call func(*sourceReadBudget) error
	}{
		{
			name: "tryAcquire",
			call: func(budget *sourceReadBudget) error {
				return budget.tryAcquire(nil, 1)
			},
		},
		{
			name: "acquire",
			call: func(budget *sourceReadBudget) error {
				return budget.acquire(nil, 1)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			budget := newSourceReadBudget(4)
			if err := tt.call(budget); err == nil {
				t.Fatal("nil context returned no error")
			}
			budget.mu.Lock()
			used := budget.used
			queued := len(budget.waiters)
			queueNil := budget.waiters == nil
			budget.mu.Unlock()
			if used != 0 || queued != 0 || !queueNil {
				t.Fatalf("budget state after nil-context rejection = (%d bytes, %d waiters, queue nil %t), want (0, 0, true)", used, queued, queueNil)
			}
		})
	}
}

func TestObjectResolverReadAtWindowRejectsNilContext(t *testing.T) {
	for _, waitForBudget := range []bool{false, true} {
		name := "nonblocking"
		if waitForBudget {
			name = "queued"
		}
		t.Run(name, func(t *testing.T) {
			resolver, err := NewObjectResolver(bytes.NewReader([]byte("data")), 4, XRefTable{}, ResolverOptions{})
			if err != nil {
				t.Fatalf("NewObjectResolver() error = %v", err)
			}
			data, n, readErr, release := resolver.readAtWindowContext(nil, 4, 0, waitForBudget)
			if readErr == nil || !strings.Contains(readErr.Error(), "nil context") {
				t.Fatalf("nil-context read error = %v, want nil-context error", readErr)
			}
			if data != nil || n != 0 {
				t.Fatalf("nil-context read result = (%v, %d), want (nil, 0)", data, n)
			}
			if release == nil {
				t.Fatal("nil-context read returned a nil release callback")
			}
			release()

			resolver.readBudget.mu.Lock()
			used := resolver.readBudget.used
			queued := len(resolver.readBudget.waiters)
			queueNil := resolver.readBudget.waiters == nil
			resolver.readBudget.mu.Unlock()
			if used != 0 || queued != 0 || !queueNil || len(resolver.readSlots) != 0 {
				t.Fatalf("resources after nil-context rejection = (%d bytes, %d waiters, queue nil %t, %d slots), want (0, 0, true, 0)", used, queued, queueNil, len(resolver.readSlots))
			}
		})
	}
}

type deadlineAfterErrSourceReadContext struct {
	context.Context
	checks     int
	deadlineAt int
	done       chan struct{}
	deadline   bool
}

func (c *deadlineAfterErrSourceReadContext) Err() error {
	c.checks++
	if c.checks == c.deadlineAt && !c.deadline {
		c.deadline = true
		close(c.done)
	}
	if c.deadline {
		return context.DeadlineExceeded
	}
	return nil
}

func (c *deadlineAfterErrSourceReadContext) Done() <-chan struct{} {
	return c.done
}

func TestSourceReadBudgetDeadlineAfterGrantReleasesReservation(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}

	ctx := &deadlineAfterErrSourceReadContext{
		Context:    context.Background(),
		deadlineAt: 3, // Initial check, locked admission check, then post-grant check.
		done:       make(chan struct{}),
	}
	done := make(chan error, 1)
	go func() {
		done <- budget.acquire(ctx, 8)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 1)

	// Grant the queued request before its post-grant context check. The
	// deadline becomes observable at that check, so acquire must return the
	// granted reservation instead of leaking the aggregate byte budget.
	budget.release(8)
	select {
	case err := <-done:
		if err != context.DeadlineExceeded {
			t.Fatalf("post-grant acquire error = %v, want context.DeadlineExceeded", err)
		}
	case <-time.After(time.Second):
		t.Fatal("deadline-expired post-grant waiter did not return")
	}

	budget.mu.Lock()
	used := budget.used
	queued := len(budget.waiters)
	queueNil := budget.waiters == nil
	budget.mu.Unlock()
	if used != 0 || queued != 0 || !queueNil {
		t.Fatalf("budget after post-grant deadline = (%d bytes, %d waiters, queue nil %t), want (0, 0, true)", used, queued, queueNil)
	}
}

type simultaneousDeadlineSourceReadContext struct {
	context.Context
	done          chan struct{}
	doneRequested chan struct{}
	allowDone     chan struct{}
	checks        int
}

func (c *simultaneousDeadlineSourceReadContext) Err() error {
	c.checks++
	if c.checks <= 2 {
		return nil
	}
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func (c *simultaneousDeadlineSourceReadContext) Done() <-chan struct{} {
	close(c.doneRequested)
	<-c.allowDone
	return c.done
}

func TestSourceReadBudgetDeadlineRacingWithGrantReleasesReservationOnce(t *testing.T) {
	for i := 0; i < 32; i++ {
		t.Run(fmt.Sprintf("iteration_%02d", i), func(t *testing.T) {
			budget := newSourceReadBudget(8)
			if err := budget.acquire(context.Background(), 8); err != nil {
				t.Fatal(err)
			}

			ctx := &simultaneousDeadlineSourceReadContext{
				Context:       context.Background(),
				done:          make(chan struct{}),
				doneRequested: make(chan struct{}),
				allowDone:     make(chan struct{}),
			}
			result := make(chan error, 1)
			go func() {
				result <- budget.acquire(ctx, 8)
			}()
			waitForSourceReadBudgetWaiters(t, budget, 1)
			<-ctx.doneRequested

			// Make the reservation grant and deadline observable before the
			// acquire select proceeds. Either ready case may win; both paths
			// must return the granted reservation exactly once.
			budget.release(8)
			close(ctx.done)
			close(ctx.allowDone)
			select {
			case err := <-result:
				if err != context.DeadlineExceeded {
					t.Fatalf("racing acquire error = %v, want context.DeadlineExceeded", err)
				}
			case <-time.After(time.Second):
				t.Fatal("deadline/grant race did not return")
			}

			budget.mu.Lock()
			used := budget.used
			queued := len(budget.waiters)
			queueNil := budget.waiters == nil
			budget.mu.Unlock()
			if used != 0 || queued != 0 || !queueNil {
				t.Fatalf("budget after deadline/grant race = (%d bytes, %d waiters, queue nil %t), want (0, 0, true)", used, queued, queueNil)
			}
		})
	}
}


func TestSourceReadBudgetCancellationOverridesAdmissionErrors(t *testing.T) {
	tests := []struct {
		name string
		run  func(*sourceReadBudget, *cancelAfterErrChecksContext) error
	}{
		{
			name: "tryAcquire invalid size",
			run: func(budget *sourceReadBudget, ctx *cancelAfterErrChecksContext) error {
				return budget.tryAcquire(ctx, 9)
			},
		},
		{
			name: "acquire invalid size",
			run: func(budget *sourceReadBudget, ctx *cancelAfterErrChecksContext) error {
				return budget.acquire(ctx, 9)
			},
		},
		{
			name: "tryAcquire exhausted budget",
			run: func(budget *sourceReadBudget, ctx *cancelAfterErrChecksContext) error {
				if err := budget.acquire(context.Background(), 8); err != nil {
					return err
				}
				ctx.cancelAfter = 2 // Initial and locked checks precede the budget error.
				return budget.tryAcquire(ctx, 1)
			},
		},
		{
			name: "acquire full waiter queue",
			run: func(budget *sourceReadBudget, ctx *cancelAfterErrChecksContext) error {
				budget.mu.Lock()
				budget.used = budget.limit
				budget.waiters = make([]*sourceReadBudgetWaiter, maxSourceReadBudgetWaiters)
				budget.mu.Unlock()
				ctx.cancelAfter = 2 // Initial and locked checks precede the queue-limit error.
				return budget.acquire(ctx, 1)
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			budget := newSourceReadBudget(8)
			ctx := &cancelAfterErrChecksContext{Context: context.Background(), cancelAfter: 1}
			err := tc.run(budget, ctx)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("budget admission error = %v, want context.Canceled", err)
			}
			if ctx.checks != ctx.cancelAfter+1 {
				t.Fatalf("context Err() checks = %d, want %d", ctx.checks, ctx.cancelAfter+1)
			}
		})
	}
}

func TestSourceReadBudgetCanceledHeadWaiterUnblocksFollowingWaiter(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}

	headContext, cancelHead := context.WithCancel(context.Background())
	defer cancelHead()
	headResult := make(chan error, 1)
	go func() {
		headResult <- budget.acquire(headContext, 8)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 1)

	nextResult := make(chan error, 1)
	go func() {
		nextResult <- budget.acquire(context.Background(), 4)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 2)

	// The head request cannot fit while the initial reservation is held.
	// Canceling it must remove it from the FIFO queue so the smaller request
	// behind it can be granted when the held reservation is released.
	cancelHead()
	select {
	case err := <-headResult:
		if err != context.Canceled {
			t.Fatalf("canceled head waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled head waiter did not leave the queue")
	}

	budget.release(8)
	select {
	case err := <-nextResult:
		if err != nil {
			t.Fatalf("following waiter acquire error = %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("following waiter remained blocked after the canceled head was removed")
	}

	budget.mu.Lock()
	used, queued, queueNil := budget.used, len(budget.waiters), budget.waiters == nil
	budget.mu.Unlock()
	if used != 4 || queued != 0 || !queueNil {
		t.Fatalf("budget after following waiter grant = (%d bytes, %d waiters, queue nil %t), want (4, 0, true)", used, queued, queueNil)
	}

	budget.release(4)
	budget.mu.Lock()
	used, queued, queueNil = budget.used, len(budget.waiters), budget.waiters == nil
	budget.mu.Unlock()
	if used != 0 || queued != 0 || !queueNil {
		t.Fatalf("budget after final release = (%d bytes, %d waiters, queue nil %t), want (0, 0, true)", used, queued, queueNil)
	}
}

