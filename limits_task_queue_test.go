package pdf

import (
	"context"
	"testing"
	"time"
)

func TestBudgetAcquireTaskFIFOWithMultipleConcurrentSlots(t *testing.T) {
	const waiters = 4

	budget := NewBudget(Limits{MaxConcurrentTasks: 2})
	heldFirst, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("acquire first held slot: %v", err)
	}
	heldSecond, err := budget.AcquireTask(context.Background())
	if err != nil {
		heldFirst()
		t.Fatalf("acquire second held slot: %v", err)
	}

	contexts := make([]context.Context, waiters)
	cancels := make([]context.CancelFunc, waiters)
	type result struct {
		release func()
		err     error
	}
	results := make([]chan result, waiters)
	releases := make([]func(), waiters)

	defer func() {
		for _, cancel := range cancels {
			if cancel != nil {
				cancel()
			}
		}
		for _, release := range releases {
			if release != nil {
				release()
			}
		}
		heldFirst()
		heldSecond()
	}()

	waitForQueue := func(want int) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			budget.taskMu.Lock()
			queued := budget.taskWaiters
			queueLen := len(budget.taskQueue) - budget.taskQueueHead
			budget.taskMu.Unlock()
			if queued == want && queueLen == want {
				return
			}
			select {
			case <-deadline:
				t.Fatalf("queued waiters = %d (queue length %d), want %d", queued, queueLen, want)
			case <-time.After(time.Millisecond):
			}
		}
	}

	for i := 0; i < waiters; i++ {
		contexts[i], cancels[i] = context.WithCancel(context.Background())
		results[i] = make(chan result, 1)
		index := i
		go func(ctx context.Context) {
			release, err := budget.AcquireTask(ctx)
			results[index] <- result{release: release, err: err}
		}(contexts[i])
		waitForQueue(i + 1)
	}

	waitForResult := func(index int) {
		t.Helper()
		select {
		case got := <-results[index]:
			if got.err != nil {
				t.Fatalf("waiter %d acquire error: %v", index, got.err)
			}
			if got.release == nil {
				t.Fatalf("waiter %d returned a nil release function", index)
			}
			releases[index] = got.release
		case <-time.After(2 * time.Second):
			t.Fatalf("waiter %d was not granted a slot", index)
		}
	}

	heldFirst()
	waitForResult(0)
	heldSecond()
	waitForResult(1)

	budget.taskMu.Lock()
	queued := budget.taskWaiters
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if queued != 2 || active != 2 {
		t.Fatalf("state after granting first two waiters = queued:%d active:%d, want queued:2 active:2", queued, active)
	}
	select {
	case got := <-results[2]:
		if got.release != nil {
			got.release()
		}
		t.Fatal("third waiter bypassed the two already granted slots")
	case got := <-results[3]:
		if got.release != nil {
			got.release()
		}
		t.Fatal("fourth waiter bypassed the two already granted slots")
	default:
	}

	releases[0]()
	waitForResult(2)
	select {
	case got := <-results[3]:
		if got.release != nil {
			got.release()
		}
		t.Fatal("fourth waiter bypassed the third waiter")
	default:
	}

	releases[1]()
	waitForResult(3)
	releases[2]()
	releases[3]()

	budget.taskMu.Lock()
	queued = budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	queueCap := cap(budget.taskQueue)
	active = budget.activeTasks
	budget.taskMu.Unlock()
	if queued != 0 || queueLen != 0 || queueCap != 0 || active != 0 {
		t.Fatalf("queue did not drain: queued=%d len=%d cap=%d active=%d", queued, queueLen, queueCap, active)
	}
}
