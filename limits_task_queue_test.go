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


// Exercise FIFO grants, cancellation, and queue compaction while multiple
// task slots remain continuously occupied.
func TestBudgetAcquireTaskMultiSlotCancellationAfterQueueCompactionPreservesFIFO(t *testing.T) {
	const waiterCount = 130
	const canceledIndex = 80

	budget := NewBudget(Limits{MaxConcurrentTasks: 2})
	held := make([]func(), 2)
	for i := range held {
		release, err := budget.AcquireTask(context.Background())
		if err != nil {
			for _, prior := range held {
				if prior != nil {
					prior()
				}
			}
			t.Fatalf("acquire held slot %d: %v", i, err)
		}
		held[i] = release
	}

	contexts := make([]context.Context, waiterCount)
	cancels := make([]context.CancelFunc, waiterCount)
	type acquireResult struct {
		release func()
		err     error
	}
	results := make([]chan acquireResult, waiterCount)
	releases := make([]func(), waiterCount)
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
		for _, release := range held {
			if release != nil {
				release()
			}
		}
	}()

	waitForQueue := func(want int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			budget.taskMu.Lock()
			queued := budget.taskWaiters
			liveLength := len(budget.taskQueue) - budget.taskQueueHead
			budget.taskMu.Unlock()
			if queued == want && liveLength == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("queued waiters = %d (live queue length %d), want %d", queued, liveLength, want)
			}
			time.Sleep(time.Millisecond)
		}
	}

	for i := 0; i < waiterCount; i++ {
		contexts[i], cancels[i] = context.WithCancel(context.Background())
		results[i] = make(chan acquireResult, 1)
		go func(index int, ctx context.Context) {
			release, err := budget.AcquireTask(ctx)
			results[index] <- acquireResult{release: release, err: err}
		}(i, contexts[i])
		waitForQueue(i + 1)
	}

	waitForResult := func(index int) {
		t.Helper()
		select {
		case got := <-results[index]:
			if got.err != nil || got.release == nil {
				t.Fatalf("waiter %d AcquireTask() = (release:%t, err:%v), want release and nil error",
					index, got.release != nil, got.err)
			}
			releases[index] = got.release
		case <-time.After(5 * time.Second):
			t.Fatalf("waiter %d did not receive a task slot", index)
		}
	}

	budget.taskMu.Lock()
	originalOrder := append([]*taskWaiter(nil), budget.taskQueue...)
	budget.taskMu.Unlock()

	owners := make([]func(), 2)
	for i := range held {
		held[i]()
		held[i] = nil
		waitForResult(i)
		owners[i] = releases[i]
	}

	// Advance the queue head to 65 using alternating occupied slots. The
	// releaseTask threshold must compact the 65 remaining waiters in place.
	for i := 2; i <= 64; i++ {
		slot := i % 2
		owners[slot]()
		waitForResult(i)
		owners[slot] = releases[i]
	}

	budget.taskMu.Lock()
	head, queued, queueLength := budget.taskQueueHead, budget.taskWaiters, len(budget.taskQueue)
	capacity := cap(budget.taskQueue)
	active := budget.activeTasks
	compactedOrder := head == 0 && queued == 65 && queueLength == 65 && active == 2
	if compactedOrder {
		for i := 0; i < 65; i++ {
			if budget.taskQueue[i] != originalOrder[i+65] {
				compactedOrder = false
				break
			}
		}
	}
	backingTailCleared := true
	for _, waiter := range budget.taskQueue[:capacity][queueLength:] {
		if waiter != nil {
			backingTailCleared = false
			break
		}
	}
	budget.taskMu.Unlock()
	if !compactedOrder || !backingTailCleared {
		t.Fatalf("queue after multi-slot grants = head:%d waiters:%d len:%d cap:%d active:%d orderPreserved:%t backingTailCleared:%t, want 0,65,65,%d,2,true,true",
			head, queued, queueLength, capacity, active, compactedOrder, backingTailCleared, capacity)
	}

	cancels[canceledIndex]()
	select {
	case got := <-results[canceledIndex]:
		if got.release != nil || got.err != context.Canceled {
			t.Fatalf("canceled waiter %d result = (release:%t, err:%v), want nil, context.Canceled",
				canceledIndex, got.release != nil, got.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("waiter %d did not observe cancellation", canceledIndex)
	}

	budget.taskMu.Lock()
	head, queued, queueLength = budget.taskQueueHead, budget.taskWaiters, len(budget.taskQueue)
	capacity = cap(budget.taskQueue)
	active = budget.activeTasks
	orderPreserved := head == 0 && queued == 64 && queueLength == 64 && active == 2
	if orderPreserved {
		position := 0
		for index := 65; index < waiterCount; index++ {
			if index == canceledIndex {
				continue
			}
			if budget.taskQueue[position] != originalOrder[index] {
				orderPreserved = false
				break
			}
			position++
		}
	}
	backingTailCleared = true
	for _, waiter := range budget.taskQueue[:capacity][queueLength:] {
		if waiter != nil {
			backingTailCleared = false
			break
		}
	}
	budget.taskMu.Unlock()
	if !orderPreserved || !backingTailCleared {
		t.Fatalf("queue after cancellation = head:%d waiters:%d len:%d cap:%d active:%d orderPreserved:%t backingTailCleared:%t, want 0,64,64,%d,2,true,true",
			head, queued, queueLength, capacity, active, orderPreserved, backingTailCleared, capacity)
	}

	// Drain the remaining FIFO queue while both slots continue to be used.
	for i := 65; i < waiterCount; i++ {
		if i == canceledIndex {
			continue
		}
		slot := i % 2
		owners[slot]()
		waitForResult(i)
		owners[slot] = releases[i]
	}
	for _, release := range owners {
		release()
	}

	budget.taskMu.Lock()
	head, queued, queueLength = budget.taskQueueHead, budget.taskWaiters, len(budget.taskQueue)
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if head != 0 || queued != 0 || queueLength != 0 || active != 0 {
		t.Fatalf("final task state = head:%d waiters:%d len:%d active:%d, want 0,0,0,0",
			head, queued, queueLength, active)
	}
}
