package pdf

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestBudgetAcquireTaskEnforcesConcurrentLimit(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 2})
	release1, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release1()
	release2, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release2()

	if got := budget.ActiveTasks(); got != 2 {
		t.Fatalf("active tasks = %d, want 2", got)
	}

	acquired := make(chan func(), 1)
	errs := make(chan error, 1)
	go func() {
		release, err := budget.AcquireTask(context.Background())
		if err != nil {
			errs <- err
			return
		}
		acquired <- release
	}()

	select {
	case release := <-acquired:
		release()
		t.Fatal("third task acquired a slot before one was released")
	case err := <-errs:
		t.Fatalf("third task failed unexpectedly: %v", err)
	case <-time.After(25 * time.Millisecond):
	}

	release1()
	var release3 func()
	select {
	case release3 = <-acquired:
	case err := <-errs:
		t.Fatalf("waiting task failed: %v", err)
	case <-time.After(time.Second):
		t.Fatal("waiting task did not acquire the released slot")
	}
	release3()
	if got := budget.ActiveTasks(); got != 1 {
		t.Fatalf("active tasks after releasing acquired slots = %d, want 1", got)
	}
}

func TestBudgetAcquireTaskCancellation(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	release, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := budget.AcquireTask(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled acquire error = %v, want context.Canceled", err)
	}

	waitCtx, stop := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, err := budget.AcquireTask(waitCtx)
		result <- err
	}()
	stop()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("waiting acquire error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled waiter did not return")
	}
	if got := budget.ActiveTasks(); got != 1 {
		t.Fatalf("active tasks after canceled waiter = %d, want 1", got)
	}
}

func TestBudgetAcquireTaskReleaseIsIdempotent(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	release, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release()
	release()
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after repeated release = %d, want 0", got)
	}
}

func TestBudgetAcquireTaskRejectsNilContext(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	if _, err := budget.AcquireTask(nil); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("nil context error = %v, want ErrInvalidInput", err)
	}
}
