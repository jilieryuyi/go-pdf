package pdf

import (
	"context"
	"errors"
	"sync"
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

func TestBudgetReserveLeaseReleasesOnlyItsOwnReservationOnce(t *testing.T) {
	budget := NewBudget(Limits{MaxCachedBytes: 10})
	releaseFirst, err := budget.ReserveLease("cache_bytes", 4)
	if err != nil {
		t.Fatal(err)
	}
	releaseSecond, err := budget.ReserveLease("cache_bytes", 3)
	if err != nil {
		t.Fatal(err)
	}
	if got := budget.Used("cache_bytes"); got != 7 {
		t.Fatalf("reserved cache bytes = %d, want 7", got)
	}

	releaseFirst()
	releaseFirst()
	if got := budget.Used("cache_bytes"); got != 3 {
		t.Fatalf("cache bytes after repeated first release = %d, want 3", got)
	}
	if err := budget.Reserve("cache_bytes", 7); err != nil {
		t.Fatalf("reservation after releasing first lease: %v", err)
	}
	releaseSecond()
	if got := budget.Used("cache_bytes"); got != 7 {
		t.Fatalf("cache bytes after second release = %d, want 7", got)
	}
}

func TestBudgetReserveLeaseRejectsInvalidAndOverBudgetReservations(t *testing.T) {
	budget := NewBudget(Limits{MaxTempBytes: 5})
	if _, err := budget.ReserveLease("temp_bytes", -1); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("negative lease error = %v, want ErrInvalidInput", err)
	}
	if _, err := budget.ReserveLease("unknown", 1); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("unknown resource lease error = %v, want ErrInvalidInput", err)
	}
	if _, err := budget.ReserveLease("temp_bytes", 6); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("over-budget lease error = %v, want ErrResourceLimit", err)
	}
	if got := budget.Used("temp_bytes"); got != 0 {
		t.Fatalf("temporary bytes after rejected leases = %d, want 0", got)
	}
}

func TestLimitsDefaultAndValidateDocumentReadBudget(t *testing.T) {
	if got := DefaultLimits().MaxReadBytes; got != 64<<20 {
		t.Fatalf("default MaxReadBytes = %d, want %d", got, int64(64<<20))
	}
	budget := NewBudget(Limits{MaxReadBytes: 4})
	if err := budget.Reserve("read_bytes", 5); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("over-budget read reservation error = %v, want ErrResourceLimit", err)
	}
	release, err := budget.ReserveLease("read_bytes", 4)
	if err != nil {
		t.Fatal(err)
	}
	if got := budget.Used("read_bytes"); got != 4 {
		t.Fatalf("used read bytes = %d, want 4", got)
	}
	release()
	if got := budget.Used("read_bytes"); got != 0 {
		t.Fatalf("used read bytes after release = %d, want 0", got)
	}
}


func TestBudgetAcquireTaskConcurrentReleaseIsIdempotent(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	release, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	const callers = 32
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(callers)
	for i := 0; i < callers; i++ {
		go func() {
			defer wg.Done()
			<-start
			release()
		}()
	}
	close(start)
	wg.Wait()

	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after concurrent release = %d, want 0", got)
	}

	nextRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("acquire after concurrent release: %v", err)
	}
	nextRelease()
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after reacquire and release = %d, want 0", got)
	}
}


func TestBudgetReserveLeaseConcurrentReleaseIsIdempotent(t *testing.T) {
	budget := NewBudget(Limits{MaxCachedBytes: 64})
	release, err := budget.ReserveLease("cache_bytes", 32)
	if err != nil {
		t.Fatal(err)
	}

	const callers = 32
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(callers)
	for i := 0; i < callers; i++ {
		go func() {
			defer wg.Done()
			<-start
			release()
		}()
	}
	close(start)
	wg.Wait()

	if got := budget.Used("cache_bytes"); got != 0 {
		t.Fatalf("cached bytes after concurrent lease release = %d, want 0", got)
	}

	nextRelease, err := budget.ReserveLease("cache_bytes", 64)
	if err != nil {
		t.Fatalf("reserve after concurrent lease release: %v", err)
	}
	nextRelease()
	if got := budget.Used("cache_bytes"); got != 0 {
		t.Fatalf("cached bytes after reacquire and release = %d, want 0", got)
	}
}


func TestBudgetAcquireTaskWakesMultipleWaitersWithoutExceedingLimit(t *testing.T) {
	const (
		limit   = 3
		waiters = 24
	)
	budget := NewBudget(Limits{MaxConcurrentTasks: limit})
	start := make(chan struct{})
	ready := make(chan struct{}, waiters)
	acquired := make(chan func(), waiters)
	var wg sync.WaitGroup
	wg.Add(waiters)

	for i := 0; i < waiters; i++ {
		go func() {
			defer wg.Done()
			ready <- struct{}{}
			<-start
			release, err := budget.AcquireTask(context.Background())
			if err != nil {
				t.Errorf("acquire task: %v", err)
				return
			}
			acquired <- release
		}()
	}

	for i := 0; i < waiters; i++ {
		<-ready
	}
	close(start)

	for i := 0; i < waiters; i++ {
		select {
		case release := <-acquired:
			if got := budget.ActiveTasks(); got > limit {
				t.Fatalf("active tasks = %d, limit = %d", got, limit)
			}
			release()
		case <-time.After(2 * time.Second):
			t.Fatalf("only %d of %d waiters acquired a task slot", i, waiters)
		}
	}

	wg.Wait()
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after all waiters completed = %d, want 0", got)
	}
}


func TestBudgetAcquireTaskRepeatedFIFOQueueChurn(t *testing.T) {
	const (
		cycles  = 16
		waiters = 12
	)
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})

	type result struct {
		index   int
		release func()
		err     error
	}

	for cycle := 0; cycle < cycles; cycle++ {
		heldRelease, err := budget.AcquireTask(context.Background())
		if err != nil {
			t.Fatalf("cycle %d acquire held slot: %v", cycle, err)
		}

		contexts := make([]context.Context, waiters)
		cancels := make([]context.CancelFunc, waiters)
		results := make(chan result, waiters)
		for i := 0; i < waiters; i++ {
			contexts[i], cancels[i] = context.WithCancel(context.Background())
			index := i
			go func(ctx context.Context) {
				release, err := budget.AcquireTask(ctx)
				results <- result{index: index, release: release, err: err}
			}(contexts[i])

			deadline := time.After(2 * time.Second)
			for {
				budget.taskMu.Lock()
				queued := budget.taskWaiters
				queueLen := len(budget.taskQueue)-budget.taskQueueHead
				budget.taskMu.Unlock()
				if queued == i+1 && queueLen == i+1 {
					break
				}
				select {
				case <-deadline:
					for _, cancel := range cancels {
						cancel()
					}
					heldRelease()
					t.Fatalf("cycle %d waiter %d did not queue: count=%d len=%d", cycle, i, queued, queueLen)
				case <-time.After(time.Millisecond):
				}
			}
		}

		for i, cancel := range cancels {
			if i%2 == 1 {
				cancel()
			}
		}
		canceledResults := make(map[int]error, waiters/2)
		for i := 0; i < waiters/2; i++ {
			select {
			case got := <-results:
				canceledResults[got.index] = got.err
			case <-time.After(2 * time.Second):
				heldRelease()
				t.Fatalf("cycle %d: only %d canceled waiters returned", cycle, i)
			}
		}
		for i := 1; i < waiters; i += 2 {
			if err := canceledResults[i]; !errors.Is(err, context.Canceled) {
				heldRelease()
				t.Fatalf("cycle %d canceled waiter %d error = %v, want context.Canceled", cycle, i, err)
			}
		}

		heldRelease()
		for i := 0; i < waiters; i += 2 {
			select {
			case got := <-results:
				if got.index != i || got.err != nil || got.release == nil {
					if got.release != nil {
						got.release()
					}
					t.Fatalf("cycle %d admitted waiter = {index:%d err:%v}, want waiter %d", cycle, got.index, got.err, i)
				}
				got.release()
			case <-time.After(2 * time.Second):
				t.Fatalf("cycle %d waiter %d was not admitted", cycle, i)
			}
		}

		for _, cancel := range cancels {
			cancel()
		}
		budget.taskMu.Lock()
		queued := budget.taskWaiters
		queueLen := len(budget.taskQueue)-budget.taskQueueHead
		active := budget.activeTasks
		budget.taskMu.Unlock()
		queueCap := cap(budget.taskQueue)
		if queued != 0 || queueLen != 0 || queueCap != 0 || active != 0 {
			t.Fatalf("cycle %d leaked state: queued=%d len=%d cap=%d active=%d", cycle, queued, queueLen, queueCap, active)
		}
	}
}

func TestBudgetAcquireTaskFIFOHeadIndexCompactsWithoutReordering(t *testing.T) {
	const waiters = 256
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("acquire held slot: %v", err)
	}

	type result struct {
		index   int
		release func()
		err     error
	}
	results := make(chan result, waiters)
	for i := 0; i < waiters; i++ {
		index := i
		go func() {
			release, err := budget.AcquireTask(context.Background())
			results <- result{index: index, release: release, err: err}
		}()
		deadline := time.After(2 * time.Second)
		for {
			budget.taskMu.Lock()
			queued := budget.taskWaiters
			queueLen := len(budget.taskQueue) - budget.taskQueueHead
			budget.taskMu.Unlock()
			if queued == i+1 && queueLen == i+1 {
				break
			}
			select {
			case <-deadline:
				heldRelease()
				t.Fatalf("waiter %d did not queue: count=%d len=%d", i, queued, queueLen)
			case <-time.After(time.Millisecond):
			}
		}
	}

	heldRelease()
	compacted := false
	for i := 0; i < waiters; i++ {
		select {
		case got := <-results:
			if got.index != i || got.err != nil || got.release == nil {
				if got.release != nil {
					got.release()
				}
				t.Fatalf("admitted waiter = {index:%d err:%v}, want waiter %d", got.index, got.err, i)
			}
			got.release()
			budget.taskMu.Lock()
			if i >= 64 && i < waiters-1 && budget.taskQueueHead == 0 {
				compacted = true
			}
			budget.taskMu.Unlock()
		case <-time.After(2 * time.Second):
			t.Fatalf("waiter %d was not admitted", i)
		}
	}
	if !compacted {
		t.Fatal("queue head never compacted while draining a large FIFO")
	}

	budget.taskMu.Lock()
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	queueCap := cap(budget.taskQueue)
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if queued != 0 || queueLen != 0 || queueCap != 0 || active != 0 {
		t.Fatalf("queue did not fully drain: queued=%d len=%d cap=%d active=%d", queued, queueLen, queueCap, active)
	}
}

func TestBudgetAcquireTaskFIFOHeadIndexCompactsBeforeFullQueueAppend(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("acquire held slot: %v", err)
	}

	const waiters = maxQueuedTasks
	contexts := make([]context.Context, waiters+1)
	cancels := make([]context.CancelFunc, waiters+1)
	results := make(chan struct {
		release func()
		err     error
	}, waiters+1)
	startWaiter := func(index int) {
		contexts[index], cancels[index] = context.WithCancel(context.Background())
		ctx := contexts[index]
		go func() {
			release, err := budget.AcquireTask(ctx)
			results <- struct {
				release func()
				err     error
			}{release: release, err: err}
		}()
	}
	waitForQueue := func(want int) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			budget.taskMu.Lock()
			queued := budget.taskWaiters
			budget.taskMu.Unlock()
			if queued == want {
				return
			}
			select {
			case <-deadline:
				t.Fatalf("queued waiters = %d, want %d", queued, want)
			case <-time.After(time.Millisecond):
			}
		}
	}
	for i := 0; i < waiters; i++ {
		startWaiter(i)
		waitForQueue(i + 1)
	}

	// Slice growth may leave spare capacity beyond the waiter limit. Clip the
	// test queue to its current length so the next append deterministically
	// exercises compaction rather than depending on the runtime growth policy.
	budget.taskMu.Lock()
	if got := len(budget.taskQueue); got != waiters {
		budget.taskMu.Unlock()
		t.Fatalf("queue length before capacity clamp = %d, want %d", got, waiters)
	}
	budget.taskQueue = budget.taskQueue[:len(budget.taskQueue):len(budget.taskQueue)]
	budget.taskMu.Unlock()

	heldRelease()
	var first struct {
		release func()
		err     error
	}
	select {
	case first = <-results:
	case <-time.After(2 * time.Second):
		t.Fatal("first waiter was not granted")
	}
	if first.err != nil || first.release == nil {
		t.Fatalf("first waiter acquire error: %v", first.err)
	}

	startWaiter(waiters)
	waitForQueue(waiters)
	budget.taskMu.Lock()
	head := budget.taskQueueHead
	queueLen := len(budget.taskQueue)
	capacity := cap(budget.taskQueue)
	budget.taskMu.Unlock()
	if head != 0 || queueLen != waiters || capacity != waiters {
		t.Fatalf("queue after full-capacity refill = head:%d len:%d cap:%d, want head:0 len:%d cap:%d", head, queueLen, capacity, waiters, waiters)
	}

	for _, cancel := range cancels {
		if cancel != nil {
			cancel()
		}
	}
	first.release()
	for i := 0; i < waiters; i++ {
		select {
		case got := <-results:
			if got.err == nil {
				if got.release == nil {
					t.Fatal("granted waiter returned nil release")
				}
				got.release()
			} else if !errors.Is(got.err, context.Canceled) {
				t.Fatalf("waiter returned unexpected error: %v", got.err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("waiter did not return after cancellation")
		}
	}
	budget.taskMu.Lock()
	queued := budget.taskWaiters
	queueLen = len(budget.taskQueue) - budget.taskQueueHead
	capacity = cap(budget.taskQueue)
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if queued != 0 || queueLen != 0 || capacity != 0 || active != 0 {
		t.Fatalf("queue did not drain: waiters=%d len=%d cap=%d active=%d", queued, queueLen, capacity, active)
	}
}

func TestBudgetAcquireTaskFIFOHeadIndexCancelAndRefill(t *testing.T) {
	const initialWaiters = 8
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("acquire held slot: %v", err)
	}

	type result struct {
		index   int
		release func()
		err     error
	}
	results := make(chan result, initialWaiters+1)
	contexts := make([]context.Context, initialWaiters+1)
	cancels := make([]context.CancelFunc, initialWaiters+1)
	startWaiter := func(index, expectedQueued int) {
		contexts[index], cancels[index] = context.WithCancel(context.Background())
		go func(ctx context.Context) {
			release, err := budget.AcquireTask(ctx)
			results <- result{index: index, release: release, err: err}
		}(contexts[index])
		deadline := time.After(2 * time.Second)
		for {
			budget.taskMu.Lock()
			queued := budget.taskWaiters
			queueLen := len(budget.taskQueue) - budget.taskQueueHead
			budget.taskMu.Unlock()
			if queued == expectedQueued && queueLen == expectedQueued {
				break
			}
			select {
			case <-deadline:
				t.Fatalf("waiter %d did not queue: count=%d len=%d", index, queued, queueLen)
			case <-time.After(time.Millisecond):
			}
		}
	}
	for i := 0; i < initialWaiters; i++ {
		startWaiter(i, i+1)
	}

	heldRelease()
	var first result
	select {
	case first = <-results:
	case <-time.After(2 * time.Second):
		t.Fatal("first waiter was not granted")
	}
	if first.index != 0 || first.err != nil || first.release == nil {
		t.Fatalf("first grant = {index:%d err:%v}, want waiter 0", first.index, first.err)
	}

	cancels[3]()
	select {
	case canceled := <-results:
		if canceled.index != 3 || !errors.Is(canceled.err, context.Canceled) {
			t.Fatalf("canceled waiter = {index:%d err:%v}, want waiter 3 canceled", canceled.index, canceled.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled waiter 3 did not return")
	}

	startWaiter(initialWaiters, initialWaiters-1)
	first.release()
	want := []int{1, 2, 4, 5, 6, 7, 8}
	for _, expected := range want {
		select {
		case got := <-results:
			if got.index != expected || got.err != nil || got.release == nil {
				if got.release != nil {
					got.release()
				}
				t.Fatalf("admitted waiter = {index:%d err:%v}, want waiter %d", got.index, got.err, expected)
			}
			got.release()
		case <-time.After(2 * time.Second):
			t.Fatalf("waiter %d was not admitted", expected)
		}
	}

	for _, cancel := range cancels {
		if cancel != nil {
			cancel()
		}
	}
	budget.taskMu.Lock()
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	queueCap := cap(budget.taskQueue)
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if queued != 0 || queueLen != 0 || queueCap != 0 || active != 0 {
		t.Fatalf("queue did not drain after cancel/refill: queued=%d len=%d cap=%d active=%d", queued, queueLen, queueCap, active)
	}
}

func TestBudgetAcquireTaskQueuedCancellationRacesWithReleaseDrainQueue(t *testing.T) {
	const waiters = 24
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	contexts := make([]context.Context, waiters)
	cancels := make([]context.CancelFunc, waiters)
	results := make(chan error, waiters)
	for i := 0; i < waiters; i++ {
		contexts[i], cancels[i] = context.WithCancel(context.Background())
		ctx := contexts[i]
		go func() {
			release, err := budget.AcquireTask(ctx)
			if err == nil {
				release()
			}
			results <- err
		}()
	}

	deadline := time.After(5 * time.Second)
	for {
		budget.taskMu.Lock()
		queued := budget.taskWaiters
		queueLen := len(budget.taskQueue)-budget.taskQueueHead
		budget.taskMu.Unlock()
		if queued == waiters && queueLen == waiters {
			break
		}
		select {
		case <-deadline:
			for _, cancel := range cancels {
				cancel()
			}
			heldRelease()
			t.Fatalf("waiters did not all queue: count=%d len=%d want=%d", queued, queueLen, waiters)
		case <-time.After(time.Millisecond):
		}
	}

	var raceWG sync.WaitGroup
	raceWG.Add(2)
	go func() {
		defer raceWG.Done()
		for _, cancel := range cancels {
			cancel()
		}
	}()
	go func() {
		defer raceWG.Done()
		heldRelease()
	}()
	raceWG.Wait()

	for i := 0; i < waiters; i++ {
		select {
		case err := <-results:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Fatalf("waiter returned unexpected error: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d of %d queued waiters returned", i, waiters)
		}
	}

	budget.taskMu.Lock()
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue)-budget.taskQueueHead
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if queued != 0 || queueLen != 0 {
		t.Fatalf("queue after cancellation/release race = %d/%d, want 0/0", queued, queueLen)
	}
	if active != 0 {
		t.Fatalf("active tasks after cancellation/release race = %d, want 0", active)
	}
}

func TestBudgetAcquireTaskCancellationRacesWithRelease(t *testing.T) {
	const waiters = 24
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	contexts := make([]context.Context, waiters)
	cancels := make([]context.CancelFunc, waiters)
	ready := make(chan struct{}, waiters)
	results := make(chan error, waiters)
	start := make(chan struct{})
	var waitersWG sync.WaitGroup
	waitersWG.Add(waiters)

	for i := 0; i < waiters; i++ {
		contexts[i], cancels[i] = context.WithCancel(context.Background())
		go func(ctx context.Context) {
			defer waitersWG.Done()
			ready <- struct{}{}
			<-start
			release, err := budget.AcquireTask(ctx)
			if err == nil {
				release()
			}
			results <- err
		}(contexts[i])
	}

	for i := 0; i < waiters; i++ {
		<-ready
	}
	close(start)

	var raceWG sync.WaitGroup
	raceWG.Add(2)
	go func() {
		defer raceWG.Done()
		for _, cancel := range cancels {
			cancel()
		}
	}()
	go func() {
		defer raceWG.Done()
		heldRelease()
	}()
	raceWG.Wait()

	for i := 0; i < waiters; i++ {
		select {
		case err := <-results:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Fatalf("waiter returned unexpected error: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("only %d of %d waiters returned", i, waiters)
		}
	}
	waitersWG.Wait()
	for _, cancel := range cancels {
		cancel()
	}
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after cancellation/release race = %d, want 0", got)
	}
}


func TestBudgetReserveLeaseConcurrentAdmissionAndIndependentRelease(t *testing.T) {
	const (
		limit      = int64(64)
		reservation = int64(2)
		callers    = 64
	)
	budget := NewBudget(Limits{MaxCachedBytes: limit})
	start := make(chan struct{})
	releases := make(chan func(), callers)
	errs := make(chan error, callers)
	var wg sync.WaitGroup
	wg.Add(callers)

	for i := 0; i < callers; i++ {
		go func() {
			defer wg.Done()
			<-start
			release, err := budget.ReserveLease("cache_bytes", reservation)
			if err != nil {
				errs <- err
				return
			}
			releases <- release
		}()
	}
	close(start)
	wg.Wait()
	close(releases)
	close(errs)

	var acquired int
	var releaseFns []func()
	for release := range releases {
		acquired++
		releaseFns = append(releaseFns, release)
	}
	var rejected int
	for err := range errs {
		if !IsCode(err, ErrResourceLimit) {
			t.Fatalf("reservation returned unexpected error: %v", err)
		}
		rejected++
	}
	if acquired != int(limit/reservation) {
		t.Fatalf("successful reservations = %d, want %d", acquired, limit/reservation)
	}
	if rejected != callers-acquired {
		t.Fatalf("rejected reservations = %d, want %d", rejected, callers-acquired)
	}
	if got := budget.Used("cache_bytes"); got != limit {
		t.Fatalf("used cache bytes = %d, want %d", got, limit)
	}

	var releaseWG sync.WaitGroup
	releaseWG.Add(len(releaseFns))
	for _, release := range releaseFns {
		go func(release func()) {
			defer releaseWG.Done()
			release()
		}(release)
	}
	releaseWG.Wait()
	if got := budget.Used("cache_bytes"); got != 0 {
		t.Fatalf("used cache bytes after independent releases = %d, want 0", got)
	}

	releaseAll, err := budget.ReserveLease("cache_bytes", limit)
	if err != nil {
		t.Fatalf("reserve full budget after releases: %v", err)
	}
	releaseAll()
}


func TestBudgetReserveLeaseConcurrentChurnReturnsToZero(t *testing.T) {
	const (
		limit      = int64(17)
		workers    = 32
		iterations = 100
	)
	budget := NewBudget(Limits{MaxTempBytes: limit})
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)

	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < iterations; j++ {
				release, err := budget.ReserveLease("temp_bytes", 1)
				if err != nil {
					if IsCode(err, ErrResourceLimit) {
						continue
					}
					errs <- err
					return
				}
				if got := budget.Used("temp_bytes"); got < 1 || got > limit {
					errs <- errors.New("observed temp byte usage outside configured budget")
					release()
					return
				}
				release()
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if got := budget.Used("temp_bytes"); got != 0 {
		t.Fatalf("used temp bytes after concurrent churn = %d, want 0", got)
	}
	releaseAll, err := budget.ReserveLease("temp_bytes", limit)
	if err != nil {
		t.Fatalf("reserve full temp budget after churn: %v", err)
	}
	releaseAll()
}


func TestBudgetReserveLeaseSeparatesResourceKinds(t *testing.T) {
	budget := NewBudget(Limits{
		MaxCachedBytes: 8,
		MaxTempBytes:   5,
	})

	releaseCache, err := budget.ReserveLease("cache_bytes", 8)
	if err != nil {
		t.Fatalf("reserve full cache budget: %v", err)
	}
	releaseTemp, err := budget.ReserveLease("temp_bytes", 5)
	if err != nil {
		t.Fatalf("reserve full temp budget independently: %v", err)
	}

	if got := budget.Used("cache_bytes"); got != 8 {
		t.Fatalf("used cache bytes = %d, want 8", got)
	}
	if got := budget.Used("temp_bytes"); got != 5 {
		t.Fatalf("used temp bytes = %d, want 5", got)
	}
	if _, err := budget.ReserveLease("cache_bytes", 1); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("cache over-budget reservation error = %v, want ErrResourceLimit", err)
	}
	if _, err := budget.ReserveLease("temp_bytes", 1); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("temp over-budget reservation error = %v, want ErrResourceLimit", err)
	}

	releaseCache()
	if got := budget.Used("cache_bytes"); got != 0 {
		t.Fatalf("cache bytes after cache lease release = %d, want 0", got)
	}
	if got := budget.Used("temp_bytes"); got != 5 {
		t.Fatalf("temp bytes after cache lease release = %d, want 5", got)
	}

	reacquireCache, err := budget.ReserveLease("cache_bytes", 8)
	if err != nil {
		t.Fatalf("reserve cache budget while temp lease is held: %v", err)
	}
	releaseTemp()
	if got := budget.Used("temp_bytes"); got != 0 {
		t.Fatalf("temp bytes after temp lease release = %d, want 0", got)
	}
	if got := budget.Used("cache_bytes"); got != 8 {
		t.Fatalf("cache bytes after temp lease release = %d, want 8", got)
	}

	reacquireTemp, err := budget.ReserveLease("temp_bytes", 5)
	if err != nil {
		t.Fatalf("reserve temp budget while cache lease is held: %v", err)
	}
	reacquireCache()
	reacquireTemp()
	if got := budget.Used("cache_bytes"); got != 0 {
		t.Fatalf("cache bytes after final releases = %d, want 0", got)
	}
	if got := budget.Used("temp_bytes"); got != 0 {
		t.Fatalf("temp bytes after final releases = %d, want 0", got)
	}
}


func TestBudgetReserveLeaseReleasesTransientReadAndDecodeBytes(t *testing.T) {
	budget := NewBudget(Limits{
		MaxReadBytes:    11,
		MaxDecodedBytes: 13,
		MaxObjects:      17,
	})

	if err := budget.Reserve("objects", 3); err != nil {
		t.Fatalf("reserve cumulative object count: %v", err)
	}
	releaseRead, err := budget.ReserveLease("read_bytes", 11)
	if err != nil {
		t.Fatalf("reserve full read-byte lease: %v", err)
	}
	releaseDecoded, err := budget.ReserveLease("decoded_bytes", 13)
	if err != nil {
		t.Fatalf("reserve full decoded-byte lease independently: %v", err)
	}

	releaseRead()
	if got := budget.Used("read_bytes"); got != 0 {
		t.Fatalf("read bytes after lease release = %d, want 0", got)
	}
	if got := budget.Used("decoded_bytes"); got != 13 {
		t.Fatalf("decoded bytes after read lease release = %d, want 13", got)
	}
	if got := budget.Used("objects"); got != 3 {
		t.Fatalf("cumulative object count after read lease release = %d, want 3", got)
	}

	releaseDecoded()
	if got := budget.Used("decoded_bytes"); got != 0 {
		t.Fatalf("decoded bytes after lease release = %d, want 0", got)
	}
	if got := budget.Used("objects"); got != 3 {
		t.Fatalf("cumulative object count after decoded lease release = %d, want 3", got)
	}

	reacquireRead, err := budget.ReserveLease("read_bytes", 11)
	if err != nil {
		t.Fatalf("reacquire full read-byte budget: %v", err)
	}
	reacquireDecoded, err := budget.ReserveLease("decoded_bytes", 13)
	if err != nil {
		t.Fatalf("reacquire full decoded-byte budget: %v", err)
	}
	reacquireRead()
	reacquireDecoded()
}



func TestBudgetAcquireTaskCancellationReleasesQueueSlot(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, err := budget.AcquireTask(ctx)
		result <- err
	}()

	deadline := time.After(time.Second)
	for {
		budget.taskMu.Lock()
		queued := budget.taskWaiters
		budget.taskMu.Unlock()
		if queued == 1 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("task did not enter the bounded waiter queue")
		case <-time.After(time.Millisecond):
		}
	}

	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled queued task error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled queued task did not return")
	}

	budget.taskMu.Lock()
	queued := budget.taskWaiters
	budget.taskMu.Unlock()
	if queued != 0 {
		t.Fatalf("queued task count after cancellation = %d, want 0", queued)
	}

	nextCtx, cancelNext := context.WithCancel(context.Background())
	nextResult := make(chan error, 1)
	go func() {
		release, err := budget.AcquireTask(nextCtx)
		if err == nil {
			release()
		}
		nextResult <- err
	}()

	deadline = time.After(time.Second)
	for {
		budget.taskMu.Lock()
		queued = budget.taskWaiters
		budget.taskMu.Unlock()
		if queued == 1 {
			break
		}
		select {
		case <-deadline:
			cancelNext()
			heldRelease()
			t.Fatal("replacement task did not reuse the released queue slot")
		case <-time.After(time.Millisecond):
		}
	}

	cancelNext()
	select {
	case err := <-nextResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("replacement queued task error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("replacement queued task did not return")
	}
	heldRelease()
}

func TestBudgetAcquireTaskRejectsQueueBeyondHardLimit(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	contexts := make([]context.Context, maxQueuedTasks)
	cancels := make([]context.CancelFunc, maxQueuedTasks)
	results := make(chan error, maxQueuedTasks)
	for i := range contexts {
		contexts[i], cancels[i] = context.WithCancel(context.Background())
		ctx := contexts[i]
		go func() {
			_, err := budget.AcquireTask(ctx)
			results <- err
		}()
	}

	deadline := time.After(10 * time.Second)
	for {
		budget.taskMu.Lock()
		queued := budget.taskWaiters
		queueLen := len(budget.taskQueue)-budget.taskQueueHead
		budget.taskMu.Unlock()
		if queued == maxQueuedTasks && queueLen == maxQueuedTasks {
			break
		}
		select {
		case <-deadline:
			for _, cancel := range cancels {
				cancel()
			}
			heldRelease()
			t.Fatalf("waiters did not fill bounded queue: count=%d len=%d want=%d", queued, queueLen, maxQueuedTasks)
		case <-time.After(time.Millisecond):
		}
	}

	if _, err := budget.AcquireTask(context.Background()); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("acquire beyond queued-task limit error = %v, want ErrResourceLimit", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := budget.AcquireTask(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled acquire at full queue error = %v, want context.Canceled", err)
	}

	budget.taskMu.Lock()
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue)-budget.taskQueueHead
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if queued != maxQueuedTasks || queueLen != maxQueuedTasks {
		t.Fatalf("queue after rejected admission = %d/%d, want %d/%d", queued, queueLen, maxQueuedTasks, maxQueuedTasks)
	}
	if active != 1 {
		t.Fatalf("active task count after rejected admission = %d, want 1", active)
	}

	for _, cancel := range cancels {
		cancel()
	}
	for range contexts {
		select {
		case err := <-results:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("queued waiter cancellation error = %v, want context.Canceled", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("queued waiter did not return after cancellation")
		}
	}
	budget.taskMu.Lock()
	queued = budget.taskWaiters
	queueLen = len(budget.taskQueue)-budget.taskQueueHead
	budget.taskMu.Unlock()
	if queued != 0 || queueLen != 0 {
		t.Fatalf("queue after canceling all waiters = %d/%d, want 0/0", queued, queueLen)
	}
	heldRelease()
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after queue-cap test = %d, want 0", got)
	}
}

func TestBudgetAcquireTaskAdmissionReleasesQueueSlot(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	acquired := make(chan func(), 1)
	go func() {
		release, err := budget.AcquireTask(context.Background())
		if err != nil {
			acquired <- nil
			return
		}
		acquired <- release
	}()

	deadline := time.After(time.Second)
	for {
		budget.taskMu.Lock()
		queued := budget.taskWaiters
		budget.taskMu.Unlock()
		if queued == 1 {
			break
		}
		select {
		case <-deadline:
			heldRelease()
			t.Fatal("task did not enter the waiter queue")
		case <-time.After(time.Millisecond):
		}
	}

	heldRelease()
	var release func()
	select {
	case release = <-acquired:
		if release == nil {
			t.Fatal("queued task admission failed")
		}
	case <-time.After(time.Second):
		t.Fatal("queued task did not acquire the released slot")
	}

	budget.taskMu.Lock()
	queued := budget.taskWaiters
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if queued != 0 {
		t.Fatalf("queued task count after admission = %d, want 0", queued)
	}
	if active != 1 {
		t.Fatalf("active task count after admission = %d, want 1", active)
	}
	release()
}


func TestBudgetAcquireTaskCanceledMiddleWaiterPreservesFIFO(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		index   int
		release func()
		err     error
	}
	results := make(chan result, 3)
	contexts := make([]context.Context, 3)
	cancels := make([]context.CancelFunc, 3)
	for i := range contexts {
		contexts[i], cancels[i] = context.WithCancel(context.Background())
		index := i
		go func(ctx context.Context) {
			release, err := budget.AcquireTask(ctx)
			results <- result{index: index, release: release, err: err}
		}(contexts[i])

		deadline := time.After(time.Second)
		for {
			budget.taskMu.Lock()
			queued := budget.taskWaiters
			budget.taskMu.Unlock()
			if queued == i+1 {
				break
			}
			select {
			case <-deadline:
				cancels[0]()
				heldRelease()
				t.Fatalf("waiter %d did not enter queue; queued = %d", i, queued)
			case <-time.After(time.Millisecond):
			}
		}
	}

	cancels[1]()
	select {
	case got := <-results:
		if got.index != 1 || !errors.Is(got.err, context.Canceled) {
			if got.release != nil {
				got.release()
			}
			heldRelease()
			t.Fatalf("canceled middle waiter result = {index:%d err:%v}, want canceled waiter 1", got.index, got.err)
		}
	case <-time.After(time.Second):
		heldRelease()
		t.Fatal("canceled middle waiter did not return")
	}

	heldRelease()
	for _, want := range []int{0, 2} {
		select {
		case got := <-results:
			if got.err != nil || got.release == nil {
				t.Fatalf("waiter %d admission failed: %v", want, got.err)
			}
			if got.index != want {
				got.release()
				t.Fatalf("admitted waiter = %d, want %d", got.index, want)
			}
			got.release()
		case <-time.After(time.Second):
			t.Fatalf("waiter %d was not admitted", want)
		}
	}
	for _, cancel := range cancels {
		cancel()
	}
	budget.taskMu.Lock()
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue)-budget.taskQueueHead
	budget.taskMu.Unlock()
	if queued != 0 || queueLen != 0 {
		t.Fatalf("wait queue after canceled-middle FIFO drain = %d/%d, want 0/0", queued, queueLen)
	}
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after canceled-middle FIFO drain = %d, want 0", got)
	}
}

func TestBudgetAcquireTaskWaitersAreAdmittedFIFO(t *testing.T) {
	const waiters = 8
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	type acquiredTask struct {
		index   int
		release func()
	}
	acquired := make(chan acquiredTask, waiters)
	for i := 0; i < waiters; i++ {
		index := i
		go func() {
			release, err := budget.AcquireTask(context.Background())
			if err != nil {
				t.Errorf("waiter %d acquire: %v", index, err)
				return
			}
			acquired <- acquiredTask{index: index, release: release}
		}()
		deadline := time.After(time.Second)
		for {
			budget.taskMu.Lock()
			queued := budget.taskWaiters
			budget.taskMu.Unlock()
			if queued == i+1 {
				break
			}
			select {
			case <-deadline:
				heldRelease()
				t.Fatalf("waiter %d did not enter queue; queued = %d", i, queued)
			case <-time.After(time.Millisecond):
			}
		}
	}

	heldRelease()
	for want := 0; want < waiters; want++ {
		select {
		case got := <-acquired:
			if got.index != want {
				got.release()
				t.Fatalf("admitted waiter = %d, want FIFO waiter %d", got.index, want)
			}
			got.release()
		case <-time.After(time.Second):
			t.Fatalf("waiter %d was not admitted", want)
		}
	}
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after FIFO admissions = %d, want 0", got)
	}
}

type gatedTaskContext struct {
	context.Context
	doneCalled chan struct{}
	allowDone  chan struct{}
	doneOnce   sync.Once
}

func (c *gatedTaskContext) Done() <-chan struct{} {
	c.doneOnce.Do(func() { close(c.doneCalled) })
	<-c.allowDone
	return c.Context.Done()
}

func TestBudgetAcquireTaskCancellationRacingWithGrantReleasesSlot(t *testing.T) {
	const iterations = 32
	for i := 0; i < iterations; i++ {
		func() {
			budget := NewBudget(Limits{MaxConcurrentTasks: 1})
			heldRelease, err := budget.AcquireTask(context.Background())
			if err != nil {
				t.Fatalf("iteration %d acquire held slot: %v", i, err)
			}

			baseCtx, cancel := context.WithCancel(context.Background())
			ctx := &gatedTaskContext{
				Context:    baseCtx,
				doneCalled: make(chan struct{}),
				allowDone:  make(chan struct{}),
			}
			var allowDoneOnce sync.Once
			defer func() {
				cancel()
				allowDoneOnce.Do(func() { close(ctx.allowDone) })
				heldRelease()
			}()

			result := make(chan error, 1)
			go func() {
				_, err := budget.AcquireTask(ctx)
				result <- err
			}()

			deadline := time.After(time.Second)
			for {
				budget.taskMu.Lock()
				queued := budget.taskWaiters
				budget.taskMu.Unlock()
				if queued == 1 {
					break
				}
				select {
				case <-deadline:
					t.Fatalf("iteration %d waiter did not enter queue", i)
				case <-time.After(time.Millisecond):
				}
			}

			select {
			case <-ctx.doneCalled:
			case <-time.After(time.Second):
				t.Fatalf("iteration %d acquire did not reach select setup", i)
			}

			// Hold Done during select setup, then make both the grant and
			// cancellation channels ready before allowing select to proceed.
			heldRelease()
			cancel()
			allowDoneOnce.Do(func() { close(ctx.allowDone) })

			select {
			case err := <-result:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("iteration %d acquire error = %v, want context.Canceled", i, err)
				}
			case <-time.After(time.Second):
				t.Fatalf("iteration %d canceled granted waiter did not return", i)
			}

			budget.taskMu.Lock()
			queued := budget.taskWaiters
			queueLen := len(budget.taskQueue) - budget.taskQueueHead
			capacity := cap(budget.taskQueue)
			active := budget.activeTasks
			budget.taskMu.Unlock()
			if queued != 0 || queueLen != 0 || capacity != 0 || active != 0 {
				t.Fatalf("iteration %d leaked task state: waiters=%d len=%d cap=%d active=%d", i, queued, queueLen, capacity, active)
			}

			release, err := budget.AcquireTask(context.Background())
			if err != nil {
				t.Fatalf("iteration %d reacquire after cancellation: %v", i, err)
			}
			release()
		}()
	}
}

func TestBudgetAcquireTaskCanceledGrantedWaiterTransfersSlotFIFO(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	firstBase, cancelFirst := context.WithCancel(context.Background())
	firstCtx := &gatedTaskContext{
		Context:    firstBase,
		doneCalled: make(chan struct{}),
		allowDone:  make(chan struct{}),
	}
	var allowFirstDone sync.Once
	defer func() {
		cancelFirst()
		allowFirstDone.Do(func() { close(firstCtx.allowDone) })
		heldRelease()
	}()

	firstResult := make(chan error, 1)
	go func() {
		_, err := budget.AcquireTask(firstCtx)
		firstResult <- err
	}()

	waitForQueue := func(want int) {
		t.Helper()
		deadline := time.After(time.Second)
		for {
			budget.taskMu.Lock()
			got := budget.taskWaiters
			budget.taskMu.Unlock()
			if got == want {
				return
			}
			select {
			case <-deadline:
				t.Fatalf("queued task waiters = %d, want %d", got, want)
			case <-time.After(time.Millisecond):
			}
		}
	}
	waitForQueue(1)
	select {
	case <-firstCtx.doneCalled:
	case <-time.After(time.Second):
		t.Fatal("first waiter did not reach select setup")
	}

	secondCtx, cancelSecond := context.WithCancel(context.Background())
	defer cancelSecond()
	secondAcquired := make(chan func(), 1)
	secondErr := make(chan error, 1)
	go func() {
		release, err := budget.AcquireTask(secondCtx)
		if err != nil {
			secondErr <- err
			return
		}
		secondAcquired <- release
	}()
	waitForQueue(2)

	// Grant the first waiter while its Done method is gated, then cancel it
	// before select can choose between the grant and cancellation channels.
	heldRelease()
	cancelFirst()
	allowFirstDone.Do(func() { close(firstCtx.allowDone) })

	select {
	case err := <-firstResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("first waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled granted first waiter did not return")
	}

	var secondRelease func()
	select {
	case secondRelease = <-secondAcquired:
	case err := <-secondErr:
		t.Fatalf("second FIFO waiter failed: %v", err)
	case <-time.After(time.Second):
		t.Fatal("second waiter did not receive the slot released by the canceled grant")
	}
	budget.taskMu.Lock()
	active := budget.activeTasks
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	budget.taskMu.Unlock()
	if active != 1 || queued != 0 || queueLen != 0 {
		t.Fatalf("state while second waiter owns transferred slot: active=%d waiters=%d queueLen=%d, want 1/0/0", active, queued, queueLen)
	}
	secondRelease()

	budget.taskMu.Lock()
	active = budget.activeTasks
	capacity := cap(budget.taskQueue)
	budget.taskMu.Unlock()
	if active != 0 || capacity != 0 {
		t.Fatalf("state after transferred slot release: active=%d queue capacity=%d, want 0/0", active, capacity)
	}
}

func TestBudgetAcquireTaskCanceledGrantedWaiterTransfersSlotThroughFIFOChain(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	firstBase, cancelFirst := context.WithCancel(context.Background())
	firstCtx := &gatedTaskContext{
		Context:    firstBase,
		doneCalled: make(chan struct{}),
		allowDone:  make(chan struct{}),
	}
	var allowFirstDone sync.Once
	defer func() {
		cancelFirst()
		allowFirstDone.Do(func() { close(firstCtx.allowDone) })
		heldRelease()
	}()

	firstResult := make(chan error, 1)
	go func() {
		_, err := budget.AcquireTask(firstCtx)
		firstResult <- err
	}()
	waitForQueue := func(want int) {
		t.Helper()
		deadline := time.After(time.Second)
		for {
			budget.taskMu.Lock()
			got := budget.taskWaiters
			budget.taskMu.Unlock()
			if got == want {
				return
			}
			select {
			case <-deadline:
				t.Fatalf("queued task waiters = %d, want %d", got, want)
			case <-time.After(time.Millisecond):
			}
		}
	}
	waitForQueue(1)
	select {
	case <-firstCtx.doneCalled:
	case <-time.After(time.Second):
		t.Fatal("first waiter did not reach select setup")
	}

	secondAcquired := make(chan func(), 1)
	thirdAcquired := make(chan func(), 1)
	startWaiter := func(result chan<- func()) {
		go func() {
			release, err := budget.AcquireTask(context.Background())
			if err != nil {
				t.Errorf("acquire queued task: %v", err)
				return
			}
			result <- release
		}()
	}
	startWaiter(secondAcquired)
	waitForQueue(2)
	startWaiter(thirdAcquired)
	waitForQueue(3)

	// The first waiter is granted while Done is gated. Its cancellation must
	// pass the slot to waiter two, leaving waiter three queued behind it.
	heldRelease()
	cancelFirst()
	allowFirstDone.Do(func() { close(firstCtx.allowDone) })
	select {
	case err := <-firstResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("first waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled first waiter did not return")
	}

	var secondRelease func()
	select {
	case secondRelease = <-secondAcquired:
	case <-thirdAcquired:
		t.Fatal("third waiter bypassed the second FIFO waiter")
	case <-time.After(time.Second):
		t.Fatal("second waiter did not receive the transferred slot")
	}

	budget.taskMu.Lock()
	active := budget.activeTasks
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	budget.taskMu.Unlock()
	if active != 1 || queued != 1 || queueLen != 1 {
		t.Fatalf("state while second waiter owns slot: active=%d waiters=%d queueLen=%d, want 1/1/1", active, queued, queueLen)
	}

	secondRelease()
	var thirdRelease func()
	select {
	case thirdRelease = <-thirdAcquired:
	case <-time.After(time.Second):
		t.Fatal("third waiter did not acquire after second waiter released")
	}
	thirdRelease()

	budget.taskMu.Lock()
	active = budget.activeTasks
	queued = budget.taskWaiters
	queueLen = len(budget.taskQueue) - budget.taskQueueHead
	capacity := cap(budget.taskQueue)
	budget.taskMu.Unlock()
	if active != 0 || queued != 0 || queueLen != 0 || capacity != 0 {
		t.Fatalf("state after FIFO transfer chain: active=%d waiters=%d queueLen=%d capacity=%d, want 0/0/0/0", active, queued, queueLen, capacity)
	}
}

func TestBudgetAcquireTaskConsecutiveCanceledGrantsTransferSlotFIFO(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	newGatedContext := func() (*gatedTaskContext, context.CancelFunc, *sync.Once) {
		base, cancel := context.WithCancel(context.Background())
		ctx := &gatedTaskContext{
			Context:    base,
			doneCalled: make(chan struct{}),
			allowDone:  make(chan struct{}),
		}
		var allow sync.Once
		return ctx, cancel, &allow
	}
	firstCtx, cancelFirst, allowFirst := newGatedContext()
	secondCtx, cancelSecond, allowSecond := newGatedContext()
	defer func() {
		cancelFirst()
		cancelSecond()
		allowFirst.Do(func() { close(firstCtx.allowDone) })
		allowSecond.Do(func() { close(secondCtx.allowDone) })
		heldRelease()
	}()

	waitForQueue := func(want int) {
		t.Helper()
		deadline := time.After(time.Second)
		for {
			budget.taskMu.Lock()
			got := budget.taskWaiters
			budget.taskMu.Unlock()
			if got == want {
				return
			}
			select {
			case <-deadline:
				t.Fatalf("queued task waiters = %d, want %d", got, want)
			case <-time.After(time.Millisecond):
			}
		}
	}
	firstResult := make(chan error, 1)
	go func() {
		_, err := budget.AcquireTask(firstCtx)
		firstResult <- err
	}()
	waitForQueue(1)
	select {
	case <-firstCtx.doneCalled:
	case <-time.After(time.Second):
		t.Fatal("first waiter did not reach select setup")
	}

	secondResult := make(chan error, 1)
	go func() {
		_, err := budget.AcquireTask(secondCtx)
		secondResult <- err
	}()
	waitForQueue(2)
	select {
	case <-secondCtx.doneCalled:
	case <-time.After(time.Second):
		t.Fatal("second waiter did not reach select setup")
	}

	thirdAcquired := make(chan func(), 1)
	go func() {
		release, err := budget.AcquireTask(context.Background())
		if err != nil {
			t.Errorf("third waiter acquire: %v", err)
			return
		}
		thirdAcquired <- release
	}()
	waitForQueue(3)

	// Each canceled granted waiter must pass the same single slot to its
	// immediate FIFO successor, without allowing the third waiter to bypass.
	heldRelease()
	cancelFirst()
	allowFirst.Do(func() { close(firstCtx.allowDone) })
	select {
	case err := <-firstResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("first waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("first canceled granted waiter did not return")
	}

	cancelSecond()
	allowSecond.Do(func() { close(secondCtx.allowDone) })
	select {
	case err := <-secondResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("second waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("second canceled granted waiter did not return")
	}

	var thirdRelease func()
	select {
	case thirdRelease = <-thirdAcquired:
	case <-time.After(time.Second):
		t.Fatal("third FIFO waiter did not receive the twice-transferred slot")
	}
	budget.taskMu.Lock()
	active := budget.activeTasks
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	budget.taskMu.Unlock()
	if active != 1 || queued != 0 || queueLen != 0 {
		t.Fatalf("state while third waiter owns slot: active=%d waiters=%d queueLen=%d, want 1/0/0", active, queued, queueLen)
	}
	thirdRelease()

	budget.taskMu.Lock()
	active = budget.activeTasks
	capacity := cap(budget.taskQueue)
	budget.taskMu.Unlock()
	if active != 0 || capacity != 0 {
		t.Fatalf("state after consecutive canceled grants: active=%d queue capacity=%d, want 0/0", active, capacity)
	}
}

func TestBudgetAcquireTaskFullQueueMiddleCancellationRefillsFIFO(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		index   int
		release func()
		err     error
	}
	const replacementIndex = maxQueuedTasks
	contexts := make([]context.Context, maxQueuedTasks)
	cancels := make([]context.CancelFunc, maxQueuedTasks)
	results := make(chan result, maxQueuedTasks+1)
	startWaiter := func(index int, ctx context.Context) {
		go func() {
			release, err := budget.AcquireTask(ctx)
			results <- result{index: index, release: release, err: err}
		}()
	}
	waitForQueue := func(want int) {
		t.Helper()
		deadline := time.After(10 * time.Second)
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
				t.Fatalf("task queue state = %d/%d, want %d/%d", queued, queueLen, want, want)
			case <-time.After(time.Millisecond):
			}
		}
	}
	for i := 0; i < maxQueuedTasks; i++ {
		contexts[i], cancels[i] = context.WithCancel(context.Background())
		startWaiter(i, contexts[i])
		// Wait for each insertion before starting the next goroutine so the
		// test's waiter indexes are the actual queue order, not launch order.
		waitForQueue(i + 1)
	}

	const canceledIndex = maxQueuedTasks / 2
	cancels[canceledIndex]()
	select {
	case got := <-results:
		if got.index != canceledIndex || !errors.Is(got.err, context.Canceled) || got.release != nil {
			t.Fatalf("canceled waiter result = {index:%d err:%v release:%t}, want canceled waiter %d", got.index, got.err, got.release != nil, canceledIndex)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled middle waiter did not leave the full queue")
	}
	waitForQueue(maxQueuedTasks - 1)

	startWaiter(replacementIndex, context.Background())
	waitForQueue(maxQueuedTasks)

	heldRelease()
	for want := 0; want < maxQueuedTasks; want++ {
		wantIndex := want
		if wantIndex >= canceledIndex {
			wantIndex++
		}
		if want == maxQueuedTasks-1 {
			wantIndex = replacementIndex
		}
		select {
		case got := <-results:
			if got.err != nil || got.release == nil || got.index != wantIndex {
				if got.release != nil {
					got.release()
				}
				t.Fatalf("admitted waiter = {index:%d err:%v release:%t}, want index %d", got.index, got.err, got.release != nil, wantIndex)
			}
			got.release()
		case <-time.After(10 * time.Second):
			t.Fatalf("waiter %d was not admitted in FIFO order", wantIndex)
		}
	}
	for _, cancel := range cancels {
		cancel()
	}
	budget.taskMu.Lock()
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	capacity := cap(budget.taskQueue)
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if queued != 0 || queueLen != 0 || capacity != 0 || active != 0 {
		t.Fatalf("state after full-queue refill/drain: waiters=%d len=%d cap=%d active=%d, want 0/0/0/0", queued, queueLen, capacity, active)
	}
}

func TestBudgetAcquireTaskFullQueueMultipleCancellationRefillsFIFO(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		index   int
		release func()
		err     error
	}
	const replacementCount = 3
	const firstReplacement = maxQueuedTasks
	contexts := make([]context.Context, maxQueuedTasks)
	cancels := make([]context.CancelFunc, maxQueuedTasks)
	results := make(chan result, maxQueuedTasks+replacementCount)
	startWaiter := func(index int, ctx context.Context) {
		go func() {
			release, err := budget.AcquireTask(ctx)
			results <- result{index: index, release: release, err: err}
		}()
	}
	waitForQueue := func(want int) {
		t.Helper()
		deadline := time.After(10 * time.Second)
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
				t.Fatalf("task queue state = %d/%d, want %d/%d", queued, queueLen, want, want)
			case <-time.After(time.Millisecond):
			}
		}
	}
	for i := 0; i < maxQueuedTasks; i++ {
		contexts[i], cancels[i] = context.WithCancel(context.Background())
		startWaiter(i, contexts[i])
		waitForQueue(i + 1)
	}

	canceledIndexes := []int{maxQueuedTasks - 1, maxQueuedTasks / 2, 0}
	for offset, index := range canceledIndexes {
		cancels[index]()
		select {
		case got := <-results:
			if got.index != index || !errors.Is(got.err, context.Canceled) || got.release != nil {
				t.Fatalf("canceled waiter result = {index:%d err:%v release:%t}, want canceled waiter %d", got.index, got.err, got.release != nil, index)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("canceled waiter %d did not leave the full queue", index)
		}
		waitForQueue(maxQueuedTasks - offset - 1)
	}

	for i := 0; i < replacementCount; i++ {
		startWaiter(firstReplacement+i, context.Background())
		waitForQueue(maxQueuedTasks - replacementCount + i + 1)
	}

	heldRelease()
	for want := 1; want < maxQueuedTasks-1; want++ {
		if want == maxQueuedTasks/2 {
			continue
		}
		select {
		case got := <-results:
			if got.index != want || got.err != nil || got.release == nil {
				if got.release != nil {
					got.release()
				}
				t.Fatalf("admitted waiter = {index:%d err:%v release:%t}, want index %d", got.index, got.err, got.release != nil, want)
			}
			got.release()
		case <-time.After(10 * time.Second):
			t.Fatalf("waiter %d was not admitted in FIFO order", want)
		}
	}
	for i := 0; i < replacementCount; i++ {
		want := firstReplacement + i
		select {
		case got := <-results:
			if got.index != want || got.err != nil || got.release == nil {
				if got.release != nil {
					got.release()
				}
				t.Fatalf("replacement waiter = {index:%d err:%v release:%t}, want index %d", got.index, got.err, got.release != nil, want)
			}
			got.release()
		case <-time.After(10 * time.Second):
			t.Fatalf("replacement waiter %d was not admitted last", want)
		}
	}

	for _, cancel := range cancels {
		cancel()
	}
	budget.taskMu.Lock()
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	capacity := cap(budget.taskQueue)
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if queued != 0 || queueLen != 0 || capacity != 0 || active != 0 {
		t.Fatalf("state after multiple full-queue cancellations/refills: waiters=%d len=%d cap=%d active=%d, want 0/0/0/0", queued, queueLen, capacity, active)
	}
}

func TestBudgetAcquireTaskHeadOffsetCancellationCompactsAndRefillsFIFO(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		index   int
		release func()
		err     error
	}
	const initialWaiters = 256
	const firstReplacement = initialWaiters
	const replacementCount = 96
	contexts := make([]context.Context, initialWaiters)
	cancels := make([]context.CancelFunc, initialWaiters)
	results := make(chan result, initialWaiters+replacementCount)
	startWaiter := func(index int, ctx context.Context) {
		go func() {
			release, err := budget.AcquireTask(ctx)
			results <- result{index: index, release: release, err: err}
		}()
	}
	waitForQueue := func(want int) {
		t.Helper()
		deadline := time.After(10 * time.Second)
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
				t.Fatalf("task queue state = %d/%d, want %d/%d", queued, queueLen, want, want)
			case <-time.After(time.Millisecond):
			}
		}
	}
	for i := 0; i < initialWaiters; i++ {
		contexts[i], cancels[i] = context.WithCancel(context.Background())
		startWaiter(i, contexts[i])
		waitForQueue(i + 1)
	}

	heldRelease()
	for want := 0; want < 80; want++ {
		select {
		case got := <-results:
			if got.index != want || got.err != nil || got.release == nil {
				if got.release != nil {
					got.release()
				}
				t.Fatalf("initial grant = {index:%d err:%v}, want index %d", got.index, got.err, want)
			}
			got.release()
		case <-time.After(10 * time.Second):
			t.Fatalf("waiter %d was not admitted", want)
		}
	}
	var current result
	select {
	case current = <-results:
	case <-time.After(10 * time.Second):
		t.Fatal("waiter 80 did not receive the retained slot")
	}
	if current.index != 80 || current.err != nil || current.release == nil {
		t.Fatalf("retained grant = {index:%d err:%v}, want index 80", current.index, current.err)
	}

	for index := initialWaiters - 1; index >= 160; index-- {
		cancels[index]()
		select {
		case got := <-results:
			if got.index != index || !errors.Is(got.err, context.Canceled) || got.release != nil {
				t.Fatalf("canceled waiter = {index:%d err:%v release:%t}, want canceled index %d", got.index, got.err, got.release != nil, index)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("canceled waiter %d did not leave queue", index)
		}
	}
	budget.taskMu.Lock()
	head := budget.taskQueueHead
	queueLen := len(budget.taskQueue)
	queued := budget.taskWaiters
	budget.taskMu.Unlock()
	if head != 0 || queueLen != 79 || queued != 79 {
		t.Fatalf("queue after head-offset cancellation compaction = head:%d len:%d waiters:%d, want 0/79/79", head, queueLen, queued)
	}

	for i := 0; i < replacementCount; i++ {
		index := firstReplacement + i
		startWaiter(index, context.Background())
		waitForQueue(79 + i + 1)
	}
	current.release()
	for want := 81; want < 160; want++ {
		select {
		case got := <-results:
			if got.index != want || got.err != nil || got.release == nil {
				if got.release != nil {
					got.release()
				}
				t.Fatalf("surviving waiter = {index:%d err:%v}, want index %d", got.index, got.err, want)
			}
			got.release()
		case <-time.After(10 * time.Second):
			t.Fatalf("surviving waiter %d was not admitted", want)
		}
	}
	for i := 0; i < replacementCount; i++ {
		want := firstReplacement + i
		select {
		case got := <-results:
			if got.index != want || got.err != nil || got.release == nil {
				if got.release != nil {
					got.release()
				}
				t.Fatalf("replacement waiter = {index:%d err:%v}, want index %d", got.index, got.err, want)
			}
			got.release()
		case <-time.After(10 * time.Second):
			t.Fatalf("replacement waiter %d was not admitted", want)
		}
	}

	for _, cancel := range cancels {
		cancel()
	}
	budget.taskMu.Lock()
	queued = budget.taskWaiters
	queueLen = len(budget.taskQueue) - budget.taskQueueHead
	capacity := cap(budget.taskQueue)
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if queued != 0 || queueLen != 0 || capacity != 0 || active != 0 {
		t.Fatalf("state after head-offset cancellation/refill: waiters=%d len=%d cap=%d active=%d, want 0/0/0/0", queued, queueLen, capacity, active)
	}
}

type cancelOnSecondErrTaskContext struct {
	context.Context
	calls int
}

func (c *cancelOnSecondErrTaskContext) Err() error {
	c.calls++
	if c.calls >= 2 {
		return context.Canceled
	}
	return nil
}

func TestBudgetAcquireTaskFullQueueCancellationWinsAdmissionLimitRace(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer heldRelease()

	results := make(chan error, maxQueuedTasks)
	for i := 0; i < maxQueuedTasks; i++ {
		go func() {
			release, err := budget.AcquireTask(context.Background())
			if err == nil {
				release()
			}
			results <- err
		}()
		deadline := time.After(10 * time.Second)
		for {
			budget.taskMu.Lock()
			queued := budget.taskWaiters
			budget.taskMu.Unlock()
			if queued == i+1 {
				break
			}
			select {
			case <-deadline:
				t.Fatalf("waiter %d did not queue: queued=%d", i, queued)
			case <-time.After(time.Millisecond):
			}
		}
	}

	ctx := &cancelOnSecondErrTaskContext{Context: context.Background()}
	if _, err := budget.AcquireTask(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("full-queue admission race error = %v, want context.Canceled instead of ErrResourceLimit", err)
	}
	if ctx.calls != 2 {
		t.Fatalf("context Err calls = %d, want 2 to exercise cancellation after initial check", ctx.calls)
	}

	budget.taskMu.Lock()
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if queued != maxQueuedTasks || queueLen != maxQueuedTasks {
		t.Fatalf("queue after canceled full-queue admission = %d/%d, want %d/%d", queued, queueLen, maxQueuedTasks, maxQueuedTasks)
	}
	if active != 1 {
		t.Fatalf("active tasks after canceled full-queue admission = %d, want 1", active)
	}

	heldRelease()
	for i := 0; i < maxQueuedTasks; i++ {
		select {
		case err := <-results:
			if err != nil {
				t.Fatalf("background waiter unexpectedly returned: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("only %d of %d background waiters returned", i, maxQueuedTasks)
		}
	}
}


func TestBudgetReleaseDoesNotConsumeLeaseReservations(t *testing.T) {
	budget := NewBudget(Limits{MaxCachedBytes: 4})
	releaseLease, err := budget.ReserveLease("cache_bytes", 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := budget.Reserve("cache_bytes", 1); err != nil {
		t.Fatalf("reserve non-lease cache byte: %v", err)
	}

	// Release applies only to Reserve calls. It must not invalidate a lease
	// callback that may run later and accidentally release a newer reservation.
	budget.Release("cache_bytes", 1)
	if got := budget.Used("cache_bytes"); got != 3 {
		t.Fatalf("used cache bytes after releasing non-lease reservation = %d, want 3", got)
	}
	if err := budget.Reserve("cache_bytes", 2); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("reservation of two bytes while lease holds three of four bytes = %v, want ErrResourceLimit", err)
	}
	if err := budget.Reserve("cache_bytes", 1); err != nil {
		t.Fatalf("reserve replacement non-lease byte: %v", err)
	}

	releaseLease()
	if got := budget.Used("cache_bytes"); got != 1 {
		t.Fatalf("used cache bytes after releasing lease while replacement reservation remains = %d, want 1", got)
	}
	budget.Release("cache_bytes", 1)
	if got := budget.Used("cache_bytes"); got != 0 {
		t.Fatalf("used cache bytes after releasing replacement reservation = %d, want 0", got)
	}
	if err := budget.Reserve("cache_bytes", 4); err != nil {
		t.Fatalf("reserve full budget after all releases: %v", err)
	}
	budget.Release("cache_bytes", 4)
	if got := budget.Used("cache_bytes"); got != 0 {
		t.Fatalf("used cache bytes after releasing final reservation = %d, want 0", got)
	}
}


func TestBudgetConcurrentManualAndLeaseReleasesRemainIsolated(t *testing.T) {
	const reservations = 128
	budget := NewBudget(Limits{MaxCachedBytes: reservations * 2})

	releases := make([]func(), reservations)
	for i := range releases {
		release, err := budget.ReserveLease("cache_bytes", 1)
		if err != nil {
			t.Fatalf("reserve lease %d: %v", i, err)
		}
		releases[i] = release
	}
	if err := budget.Reserve("cache_bytes", reservations); err != nil {
		t.Fatalf("reserve manual cache bytes: %v", err)
	}
	if got := budget.Used("cache_bytes"); got != reservations*2 {
		t.Fatalf("used cache bytes before concurrent release = %d, want %d", got, reservations*2)
	}

	var workers sync.WaitGroup
	workers.Add(reservations + 1)
	for _, release := range releases {
		release := release
		go func() {
			defer workers.Done()
			release()
			release()
		}()
	}
	go func() {
		defer workers.Done()
		budget.Release("cache_bytes", reservations)
	}()
	workers.Wait()

	if got := budget.Used("cache_bytes"); got != 0 {
		t.Fatalf("used cache bytes after concurrent manual and lease releases = %d, want 0", got)
	}
	if got := budget.reserved["cache_bytes"]; got != 0 {
		t.Fatalf("manually reserved cache bytes after release = %d, want 0", got)
	}
	if got := budget.leased["cache_bytes"]; got != 0 {
		t.Fatalf("leased cache bytes after release = %d, want 0", got)
	}
}


func TestBudgetReservationAccountingAtMaxInt64Boundary(t *testing.T) {
	budget := NewBudget(Limits{MaxCachedBytes: int64(^uint64(0) >> 1)})

	releaseLease, err := budget.ReserveLease("cache_bytes", int64(^uint64(0)>>1))
	if err != nil {
		t.Fatalf("reserve maximum int64 lease: %v", err)
	}
	if err := budget.Reserve("cache_bytes", 1); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("reserve beyond maximum int64 lease = %v, want ErrResourceLimit", err)
	}
	if got := budget.Used("cache_bytes"); got != int64(^uint64(0)>>1) {
		t.Fatalf("used cache bytes at maximum lease boundary = %d, want MaxInt64", got)
	}

	releaseLease()
	if got := budget.Used("cache_bytes"); got != 0 {
		t.Fatalf("used cache bytes after maximum lease release = %d, want 0", got)
	}
	if err := budget.Reserve("cache_bytes", int64(^uint64(0)>>1)); err != nil {
		t.Fatalf("reserve maximum int64 manually: %v", err)
	}
	if err := budget.Reserve("cache_bytes", 1); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("reserve beyond maximum int64 manual reservation = %v, want ErrResourceLimit", err)
	}
	budget.Release("cache_bytes", int64(^uint64(0)>>1))
	if got := budget.Used("cache_bytes"); got != 0 {
		t.Fatalf("used cache bytes after maximum manual release = %d, want 0", got)
	}
}


func TestBudgetOverReleaseCannotConsumeLeaseOrUnderflow(t *testing.T) {
	budget := NewBudget(Limits{MaxCachedBytes: 10})
	releaseLease, err := budget.ReserveLease("cache_bytes", 7)
	if err != nil {
		t.Fatalf("reserve seven lease bytes: %v", err)
	}
	if err := budget.Reserve("cache_bytes", 3); err != nil {
		t.Fatalf("reserve three manual bytes: %v", err)
	}

	budget.Release("cache_bytes", 10)
	if got := budget.Used("cache_bytes"); got != 7 {
		t.Fatalf("used cache bytes after over-release = %d, want 7 lease bytes", got)
	}
	if got := budget.leased["cache_bytes"]; got != 7 {
		t.Fatalf("leased cache bytes after over-release = %d, want 7", got)
	}
	if got := budget.reserved["cache_bytes"]; got != 0 {
		t.Fatalf("manual cache bytes after over-release = %d, want 0", got)
	}

	budget.Release("cache_bytes", 1)
	budget.Release("cache_bytes", -1)
	if got := budget.Used("cache_bytes"); got != 7 {
		t.Fatalf("used cache bytes after repeated and negative release = %d, want 7", got)
	}

	releaseLease()
	releaseLease()
	if got := budget.Used("cache_bytes"); got != 0 {
		t.Fatalf("used cache bytes after lease release = %d, want 0", got)
	}
	budget.Release("cache_bytes", 10)
	if got := budget.Used("cache_bytes"); got != 0 {
		t.Fatalf("used cache bytes after empty over-release = %d, want 0", got)
	}
}


type taskCallbackPanicContext struct {
	context.Context
	done func() <-chan struct{}
	err  func() error
}

func (c *taskCallbackPanicContext) Done() <-chan struct{} { return c.done() }
func (c *taskCallbackPanicContext) Err() error            { return c.err() }

func TestBudgetAcquireTaskDonePanicRemovesQueuedWaiter(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer heldRelease()

	wantPanic := "task context Done panic"
	ctx := &taskCallbackPanicContext{
		Context: context.Background(),
		done: func() <-chan struct{} {
			panic(wantPanic)
		},
		err: func() error { return nil },
	}
	func() {
		defer func() {
			if got := recover(); got != wantPanic {
				t.Fatalf("AcquireTask panic = %v, want %q", got, wantPanic)
			}
		}()
		_, _ = budget.AcquireTask(ctx)
	}()

	budget.taskMu.Lock()
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	capacity := cap(budget.taskQueue)
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if queued != 0 || queueLen != 0 || capacity != 0 || active != 1 {
		t.Fatalf("state after Done panic: waiters=%d len=%d cap=%d active=%d, want 0/0/0/1",
			queued, queueLen, capacity, active)
	}

	heldRelease()
	release, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("acquire after Done panic cleanup: %v", err)
	}
	release()
}

func TestBudgetAcquireTaskDonePanicAfterGrantTransfersSlot(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	doneCalled := make(chan struct{})
	allowPanic := make(chan struct{})
	const wantPanic = "task context Done panic after grant"
	ctx := &taskCallbackPanicContext{
		Context: context.Background(),
		done: func() <-chan struct{} {
			close(doneCalled)
			<-allowPanic
			panic(wantPanic)
		},
		err: func() error { return nil },
	}
	result := make(chan any, 1)
	go func() {
		defer func() { result <- recover() }()
		_, _ = budget.AcquireTask(ctx)
	}()

	select {
	case <-doneCalled:
	case <-time.After(time.Second):
		heldRelease()
		t.Fatal("AcquireTask did not call Context.Done")
	}
	heldRelease()

	deadline := time.After(time.Second)
	for {
		budget.taskMu.Lock()
		queued := budget.taskWaiters
		active := budget.activeTasks
		budget.taskMu.Unlock()
		if queued == 0 && active == 1 {
			break
		}
		select {
		case <-deadline:
			close(allowPanic)
			t.Fatalf("grant did not transfer slot before Done panic: waiters=%d active=%d", queued, active)
		case <-time.After(time.Millisecond):
		}
	}
	close(allowPanic)

	select {
	case got := <-result:
		if got != wantPanic {
			t.Fatalf("AcquireTask panic = %v, want %q", got, wantPanic)
		}
	case <-time.After(time.Second):
		t.Fatal("AcquireTask did not return after Done panic")
	}

	budget.taskMu.Lock()
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	capacity := cap(budget.taskQueue)
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if queued != 0 || queueLen != 0 || capacity != 0 || active != 0 {
		t.Fatalf("state after granted Done panic: waiters=%d len=%d cap=%d active=%d, want 0/0/0/0",
			queued, queueLen, capacity, active)
	}
	release, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("acquire after granted Done panic: %v", err)
	}
	release()
}

func TestBudgetAcquireTaskErrPanicAfterGrantReleasesSlot(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	errCalls := 0
	const wantPanic = "task context Err panic after grant"
	ctx := &taskCallbackPanicContext{
		Context: context.Background(),
		done:    func() <-chan struct{} { return nil },
		err: func() error {
			errCalls++
			if errCalls == 2 {
				panic(wantPanic)
			}
			return nil
		},
	}
	result := make(chan any, 1)
	go func() {
		defer func() { result <- recover() }()
		_, _ = budget.AcquireTask(ctx)
	}()

	deadline := time.After(time.Second)
	for {
		budget.taskMu.Lock()
		queued := budget.taskWaiters
		budget.taskMu.Unlock()
		if queued == 1 {
			break
		}
		select {
		case <-deadline:
			heldRelease()
			t.Fatal("waiter did not enter task queue")
		case <-time.After(time.Millisecond):
		}
	}
	heldRelease()

	select {
	case got := <-result:
		if got != wantPanic {
			t.Fatalf("AcquireTask panic = %v, want %q", got, wantPanic)
		}
	case <-time.After(time.Second):
		t.Fatal("AcquireTask did not return after Err panic")
	}
	if errCalls != 2 {
		t.Fatalf("Context.Err calls = %d, want 2", errCalls)
	}

	budget.taskMu.Lock()
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	capacity := cap(budget.taskQueue)
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if queued != 0 || queueLen != 0 || capacity != 0 || active != 0 {
		t.Fatalf("state after granted Err panic: waiters=%d len=%d cap=%d active=%d, want 0/0/0/0",
			queued, queueLen, capacity, active)
	}
	release, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("acquire after granted Err panic: %v", err)
	}
	release()
}

func TestBudgetAcquireTaskErrPanicAfterImmediateAdmissionReleasesSlot(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	errCalls := 0
	const wantPanic = "task context Err panic after admission"
	ctx := &taskCallbackPanicContext{
		Context: context.Background(),
		done:    func() <-chan struct{} { return nil },
		err: func() error {
			errCalls++
			if errCalls == 2 {
				panic(wantPanic)
			}
			return nil
		},
	}

	func() {
		defer func() {
			if got := recover(); got != wantPanic {
				t.Fatalf("AcquireTask panic = %v, want %q", got, wantPanic)
			}
		}()
		_, _ = budget.AcquireTask(ctx)
	}()
	if errCalls != 2 {
		t.Fatalf("Context.Err calls = %d, want 2", errCalls)
	}
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after admission Err panic = %d, want 0", got)
	}
	release, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("acquire after admission Err panic: %v", err)
	}
	release()
}


func TestBudgetAcquireTaskErrPanicAfterCancellationCleanupRemovesWaiter(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer heldRelease()

	errCalls := 0
	const wantPanic = "task context Err panic after cancellation cleanup"
	done := make(chan struct{})
	close(done)
	ctx := &taskCallbackPanicContext{
		Context: context.Background(),
		done:    func() <-chan struct{} { return done },
		err: func() error {
			errCalls++
			if errCalls == 2 {
				panic(wantPanic)
			}
			return nil
		},
	}

	func() {
		defer func() {
			if got := recover(); got != wantPanic {
				t.Fatalf("AcquireTask panic = %v, want %q", got, wantPanic)
			}
		}()
		_, _ = budget.AcquireTask(ctx)
	}()
	if errCalls != 2 {
		t.Fatalf("Context.Err calls = %d, want 2", errCalls)
	}

	budget.taskMu.Lock()
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	capacity := cap(budget.taskQueue)
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if queued != 0 || queueLen != 0 || capacity != 0 || active != 1 {
		t.Fatalf("state after cancellation cleanup Err panic: waiters=%d len=%d cap=%d active=%d, want 0/0/0/1",
			queued, queueLen, capacity, active)
	}

	heldRelease()
	release, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("acquire after cancellation cleanup Err panic: %v", err)
	}
	release()
}


func TestBudgetAcquireTaskContextErrCanReleaseTaskReentrantly(t *testing.T) {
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
	defer heldFirst()
	defer heldSecond()

	errCalls := 0
	ctx := &taskCallbackPanicContext{
		Context: context.Background(),
		done:    func() <-chan struct{} { return nil },
		err: func() error {
			errCalls++
			if errCalls == 2 {
				// The first waiter owns a granted slot while the second waiter
				// remains queued. Releasing the other held slot must transfer
				// that slot to the second waiter without corrupting ownership.
				heldSecond()
				if got := budget.ActiveTasks(); got != 2 {
					t.Errorf("active tasks after reentrant Context.Err release = %d, want 2", got)
				}
			}
			return nil
		},
	}

	type acquireResult struct {
		release func()
		err     error
	}
	firstResult := make(chan acquireResult, 1)
	secondResult := make(chan acquireResult, 1)
	go func() {
		release, acquireErr := budget.AcquireTask(ctx)
		firstResult <- acquireResult{release: release, err: acquireErr}
	}()

	waitForQueued := func(want int) {
		t.Helper()
		deadline := time.After(time.Second)
		for {
			budget.taskMu.Lock()
			queued := budget.taskWaiters
			budget.taskMu.Unlock()
			if queued == want {
				return
			}
			select {
			case <-deadline:
				t.Fatalf("queued waiters = %d, want %d", queued, want)
			case <-time.After(time.Millisecond):
			}
		}
	}
	waitForQueued(1)

	go func() {
		release, acquireErr := budget.AcquireTask(context.Background())
		secondResult <- acquireResult{release: release, err: acquireErr}
	}()
	waitForQueued(2)

	heldFirst()
	select {
	case got := <-firstResult:
		if got.err != nil || got.release == nil {
			t.Fatalf("first waiter result = (release:%t, err:%v), want release and nil error",
				got.release != nil, got.err)
		}
		got.release()
	case <-time.After(time.Second):
		t.Fatal("first waiter did not finish after reentrant Context.Err release")
	}

	select {
	case got := <-secondResult:
		if got.err != nil || got.release == nil {
			t.Fatalf("second waiter result = (release:%t, err:%v), want release and nil error",
				got.release != nil, got.err)
		}
		got.release()
	case <-time.After(time.Second):
		t.Fatal("second waiter did not receive the slot released reentrantly by Context.Err")
	}

	if errCalls != 2 {
		t.Fatalf("Context.Err calls = %d, want 2", errCalls)
	}
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after both reentrant grants and releases = %d, want 0", got)
	}
	budget.taskMu.Lock()
	waiters := budget.taskWaiters
	queueLength := len(budget.taskQueue) - budget.taskQueueHead
	budget.taskMu.Unlock()
	if waiters != 0 || queueLength != 0 {
		t.Fatalf("queue after reentrant grants = waiters:%d len:%d, want 0/0", waiters, queueLength)
	}
}

func TestBudgetAcquireTaskContextDoneCanReleaseTaskReentrantly(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("initial AcquireTask: %v", err)
	}
	defer heldRelease()

	doneCalls := 0
	errCalls := 0
	ctx := &taskCallbackPanicContext{
		Context: context.Background(),
		done: func() <-chan struct{} {
			doneCalls++
			// Done runs after the waiter is queued. Releasing the current owner
			// must be safe even though it grants this waiter synchronously.
			heldRelease()
			if got := budget.ActiveTasks(); got != 1 {
				t.Errorf("active tasks from reentrant Context.Done = %d, want 1", got)
			}
			return nil
		},
		err: func() error {
			errCalls++
			if got := budget.ActiveTasks(); got != 1 {
				t.Errorf("active tasks from Context.Err call %d = %d, want 1", errCalls, got)
			}
			return nil
		},
	}

	type acquireResult struct {
		release func()
		err     error
	}
	result := make(chan acquireResult, 1)
	go func() {
		release, acquireErr := budget.AcquireTask(ctx)
		result <- acquireResult{release: release, err: acquireErr}
	}()

	select {
	case got := <-result:
		if got.err != nil {
			t.Fatalf("AcquireTask with reentrant release callback: %v", got.err)
		}
		if got.release == nil {
			t.Fatal("AcquireTask returned a nil release function")
		}
		got.release()
	case <-time.After(time.Second):
		t.Fatal("AcquireTask deadlocked while Context.Done re-entered Budget.releaseTask")
	}

	if doneCalls != 1 || errCalls != 2 {
		t.Fatalf("callback calls = Done:%d Err:%d, want 1/2", doneCalls, errCalls)
	}
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after reentrant grant and release = %d, want 0", got)
	}
	budget.taskMu.Lock()
	waiters := budget.taskWaiters
	queueLength := len(budget.taskQueue) - budget.taskQueueHead
	budget.taskMu.Unlock()
	if waiters != 0 || queueLength != 0 {
		t.Fatalf("queue after reentrant grant = waiters:%d len:%d, want 0/0", waiters, queueLength)
	}
}

func TestBudgetAcquireTaskContextCallbacksCanReenterBudget(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	errCalls := 0
	doneCalls := 0
	ctx := &taskCallbackPanicContext{
		Context: context.Background(),
		done: func() <-chan struct{} {
			doneCalls++
			if got := budget.ActiveTasks(); got != 1 {
				t.Errorf("active tasks from Context.Done = %d, want 1", got)
			}
			return nil
		},
		err: func() error {
			errCalls++
			if got := budget.ActiveTasks(); got != 1 {
				t.Errorf("active tasks from Context.Err call %d = %d, want 1", errCalls, got)
			}
			return nil
		},
	}

	type acquireResult struct {
		release func()
		err     error
	}
	result := make(chan acquireResult, 1)
	go func() {
		release, err := budget.AcquireTask(ctx)
		result <- acquireResult{release: release, err: err}
	}()

	deadline := time.After(time.Second)
	for {
		budget.taskMu.Lock()
		queued := budget.taskWaiters
		budget.taskMu.Unlock()
		if queued == 1 {
			break
		}
		select {
		case <-deadline:
			heldRelease()
			t.Fatal("Context callbacks did not complete and enqueue the waiter")
		case <-time.After(time.Millisecond):
		}
	}
	heldRelease()
	select {
	case got := <-result:
		if got.err != nil {
			t.Fatalf("AcquireTask with reentrant Context callbacks: %v", got.err)
		}
		if got.release == nil {
			t.Fatal("AcquireTask returned a nil release function")
		}
		got.release()
	case <-time.After(time.Second):
		t.Fatal("AcquireTask did not finish after the reentrant callbacks and slot grant")
	}
	if doneCalls != 1 || errCalls != 2 {
		t.Fatalf("callback calls after grant: Done=%d Err=%d, want 1/2", doneCalls, errCalls)
	}
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after release = %d, want 0", got)
	}
}

func TestBudgetAcquireTaskErrReentrantReleaseThenCancellationPreservesFIFO(t *testing.T) {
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
	defer heldFirst()
	defer heldSecond()

	errCalls := 0
	var secondWaiter, thirdWaiter *taskWaiter
	ctx := &taskCallbackPanicContext{
		Context: context.Background(),
		done:    func() <-chan struct{} { return nil },
		err: func() error {
			errCalls++
			if errCalls == 2 {
				// Transfer the other held slot to waiter two, then report that
				// waiter one was canceled so its own grant must pass to waiter three.
				heldSecond()
				budget.taskMu.Lock()
				secondGranted := secondWaiter.granted
				thirdGranted := thirdWaiter.granted
				queueHead := budget.taskQueue[budget.taskQueueHead]
				active := budget.activeTasks
				budget.taskMu.Unlock()
				if !secondGranted || thirdGranted || queueHead != thirdWaiter || active != 2 {
					t.Errorf("state after reentrant release: secondGranted=%t thirdGranted=%t headIsThird=%t active=%d, want true/false/true/2",
						secondGranted, thirdGranted, queueHead == thirdWaiter, active)
				}
				return context.Canceled
			}
			return nil
		},
	}

	type acquireResult struct {
		release func()
		err     error
	}
	firstResult := make(chan acquireResult, 1)
	secondResult := make(chan acquireResult, 1)
	thirdResult := make(chan acquireResult, 1)
	go func() {
		release, acquireErr := budget.AcquireTask(ctx)
		firstResult <- acquireResult{release: release, err: acquireErr}
	}()

	waitForQueued := func(want int) {
		t.Helper()
		deadline := time.After(time.Second)
		for {
			budget.taskMu.Lock()
			queued := budget.taskWaiters
			budget.taskMu.Unlock()
			if queued == want {
				return
			}
			select {
			case <-deadline:
				t.Fatalf("queued waiters = %d, want %d", queued, want)
			case <-time.After(time.Millisecond):
			}
		}
	}
	waitForQueued(1)

	go func() {
		release, acquireErr := budget.AcquireTask(context.Background())
		secondResult <- acquireResult{release: release, err: acquireErr}
	}()
	waitForQueued(2)

	go func() {
		release, acquireErr := budget.AcquireTask(context.Background())
		thirdResult <- acquireResult{release: release, err: acquireErr}
	}()
	waitForQueued(3)
	budget.taskMu.Lock()
	secondWaiter = budget.taskQueue[budget.taskQueueHead+1]
	thirdWaiter = budget.taskQueue[budget.taskQueueHead+2]
	budget.taskMu.Unlock()

	heldFirst()
	select {
	case got := <-firstResult:
		if got.release != nil || !errors.Is(got.err, context.Canceled) {
			t.Fatalf("first waiter result = (release:%t, err:%v), want nil release and context.Canceled",
				got.release != nil, got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("first waiter did not return after reentrant release and cancellation")
	}
	budget.taskMu.Lock()
	secondGranted := secondWaiter.granted
	thirdGranted := thirdWaiter.granted
	activeAfterCancellation := budget.activeTasks
	budget.taskMu.Unlock()
	if !secondGranted || !thirdGranted || activeAfterCancellation != 2 {
		t.Fatalf("grants after first waiter cancellation: second=%t third=%t active=%d, want true/true/2",
			secondGranted, thirdGranted, activeAfterCancellation)
	}

	for name, result := range map[string]<-chan acquireResult{
		"second": secondResult,
		"third":  thirdResult,
	} {
		select {
		case got := <-result:
			if got.err != nil || got.release == nil {
				t.Fatalf("%s waiter result = (release:%t, err:%v), want release and nil error",
					name, got.release != nil, got.err)
			}
			got.release()
		case <-time.After(time.Second):
			t.Fatalf("%s waiter did not receive its FIFO slot", name)
		}
	}

	if errCalls != 2 {
		t.Fatalf("Context.Err calls = %d, want 2", errCalls)
	}
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after reentrant cancellation transfers = %d, want 0", got)
	}
	budget.taskMu.Lock()
	waiters := budget.taskWaiters
	queueLength := len(budget.taskQueue) - budget.taskQueueHead
	budget.taskMu.Unlock()
	if waiters != 0 || queueLength != 0 {
		t.Fatalf("queue after reentrant cancellation transfers = waiters:%d len:%d, want 0/0",
			waiters, queueLength)
	}
}

func TestBudgetAcquireTaskReentrantDoneReleaseWithCancellationDoesNotLeakGrant(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("acquire held slot: %v", err)
	}
	defer heldRelease()

	done := make(chan struct{})
	close(done)
	doneCalls := 0
	errCalls := 0
	ctx := &taskCallbackPanicContext{
		Context: context.Background(),
		done: func() <-chan struct{} {
			doneCalls++
			// The waiter is already published. Releasing here makes ready
			// and the already-closed Done channel simultaneously selectable.
			heldRelease()
			return done
		},
		err: func() error {
			errCalls++
			if errCalls == 1 {
				return nil
			}
			return context.Canceled
		},
	}

	type acquireResult struct {
		release func()
		err     error
	}
	result := make(chan acquireResult, 1)
	go func() {
		release, acquireErr := budget.AcquireTask(ctx)
		result <- acquireResult{release: release, err: acquireErr}
	}()

	select {
	case got := <-result:
		if got.release != nil || !errors.Is(got.err, context.Canceled) {
			t.Fatalf("AcquireTask result = (release:%t, err:%v), want nil release and context.Canceled",
				got.release != nil, got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("AcquireTask did not resolve when Done and ready became simultaneously selectable")
	}

	if doneCalls != 1 || errCalls != 2 {
		t.Fatalf("Context callback calls = Done:%d Err:%d, want 1/2", doneCalls, errCalls)
	}
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after simultaneous cancellation and grant = %d, want 0", got)
	}
	budget.taskMu.Lock()
	waiters := budget.taskWaiters
	queueLength := len(budget.taskQueue) - budget.taskQueueHead
	budget.taskMu.Unlock()
	if waiters != 0 || queueLength != 0 {
		t.Fatalf("queue after simultaneous cancellation and grant = waiters:%d len:%d, want 0/0",
			waiters, queueLength)
	}

	release, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("acquire after simultaneous cancellation and grant: %v", err)
	}
	release()
}

func TestBudgetAcquireTaskReentrantDoneCancellationTransfersGrantFIFO(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("acquire held slot: %v", err)
	}

	done := make(chan struct{})
	close(done)
	doneEntered := make(chan struct{})
	allowDone := make(chan struct{})
	var allowOnce sync.Once
	defer func() {
		allowOnce.Do(func() { close(allowDone) })
		heldRelease()
	}()

	errCalls := 0
	ctx := &taskCallbackPanicContext{
		Context: context.Background(),
		done: func() <-chan struct{} {
			close(doneEntered)
			<-allowDone
			// The head waiter is already queued with a FIFO follower behind
			// it. This reentrant release grants the head immediately before
			// returning an already-closed cancellation channel.
			heldRelease()
			return done
		},
		err: func() error {
			errCalls++
			if errCalls == 1 {
				return nil
			}
			return context.Canceled
		},
	}

	type acquireResult struct {
		release func()
		err     error
	}
	firstResult := make(chan acquireResult, 1)
	go func() {
		release, acquireErr := budget.AcquireTask(ctx)
		firstResult <- acquireResult{release: release, err: acquireErr}
	}()

	select {
	case <-doneEntered:
	case <-time.After(time.Second):
		t.Fatal("head waiter did not enter Context.Done")
	}

	followerResult := make(chan acquireResult, 1)
	go func() {
		release, acquireErr := budget.AcquireTask(context.Background())
		followerResult <- acquireResult{release: release, err: acquireErr}
	}()

	deadline := time.After(time.Second)
	for {
		budget.taskMu.Lock()
		queued := budget.taskWaiters
		budget.taskMu.Unlock()
		if queued == 2 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("queued waiters = %d, want head and follower", queued)
		case <-time.After(time.Millisecond):
		}
	}

	allowOnce.Do(func() { close(allowDone) })
	select {
	case got := <-firstResult:
		if got.release != nil || !errors.Is(got.err, context.Canceled) {
			t.Fatalf("head waiter result = (release:%t, err:%v), want nil release and context.Canceled",
				got.release != nil, got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled head waiter did not return")
	}

	var followerRelease func()
	select {
	case got := <-followerResult:
		if got.err != nil || got.release == nil {
			t.Fatalf("FIFO follower result = (release:%t, err:%v), want release and nil error",
				got.release != nil, got.err)
		}
		followerRelease = got.release
	case <-time.After(time.Second):
		t.Fatal("FIFO follower did not receive the reentrantly granted slot")
	}

	if errCalls != 2 {
		t.Fatalf("Context.Err calls = %d, want 2", errCalls)
	}
	budget.taskMu.Lock()
	active := budget.activeTasks
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	budget.taskMu.Unlock()
	if active != 1 || queued != 0 || queueLen != 0 {
		t.Fatalf("state while follower owns transferred slot: active=%d waiters=%d queueLen=%d, want 1/0/0",
			active, queued, queueLen)
	}

	followerRelease()
	budget.taskMu.Lock()
	active = budget.activeTasks
	capacity := cap(budget.taskQueue)
	budget.taskMu.Unlock()
	if active != 0 || capacity != 0 {
		t.Fatalf("state after follower release: active=%d queue capacity=%d, want 0/0", active, capacity)
	}
}

func TestBudgetAcquireTaskReentrantDonePanicTransfersGrantFIFO(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("acquire held slot: %v", err)
	}
	defer heldRelease()

	doneEntered := make(chan struct{})
	allowPanic := make(chan struct{})
	const wantPanic = "task context Done panic after reentrant grant"
	ctx := &taskCallbackPanicContext{
		Context: context.Background(),
		done: func() <-chan struct{} {
			close(doneEntered)
			<-allowPanic
			// Reentrantly grant the queued head, then panic. AcquireTask's
			// panic cleanup must return that grant to the FIFO follower.
			heldRelease()
			panic(wantPanic)
		},
		err: func() error { return nil },
	}
	type acquireResult struct {
		release func()
		err     error
	}
	firstResult := make(chan any, 1)
	go func() {
		defer func() { firstResult <- recover() }()
		_, _ = budget.AcquireTask(ctx)
	}()

	select {
	case <-doneEntered:
	case <-time.After(time.Second):
		heldRelease()
		t.Fatal("head waiter did not enter Context.Done")
	}

	followerResult := make(chan acquireResult, 1)
	go func() {
		release, acquireErr := budget.AcquireTask(context.Background())
		followerResult <- acquireResult{release: release, err: acquireErr}
	}()

	deadline := time.After(time.Second)
	for {
		budget.taskMu.Lock()
		queued := budget.taskWaiters
		budget.taskMu.Unlock()
		if queued == 2 {
			break
		}
		select {
		case <-deadline:
			close(allowPanic)
			t.Fatalf("queued waiters = %d, want head and follower", queued)
		case <-time.After(time.Millisecond):
		}
	}

	close(allowPanic)
	select {
	case got := <-firstResult:
		if got != wantPanic {
			t.Fatalf("AcquireTask panic = %v, want %q", got, wantPanic)
		}
	case <-time.After(time.Second):
		t.Fatal("head waiter did not propagate the Done panic")
	}

	var followerRelease func()
	select {
	case got := <-followerResult:
		if got.err != nil || got.release == nil {
			t.Fatalf("FIFO follower result = (release:%t, err:%v), want release and nil error",
				got.release != nil, got.err)
		}
		followerRelease = got.release
	case <-time.After(time.Second):
		t.Fatal("FIFO follower did not receive the grant returned by panic cleanup")
	}

	budget.taskMu.Lock()
	active := budget.activeTasks
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	budget.taskMu.Unlock()
	if active != 1 || queued != 0 || queueLen != 0 {
		t.Fatalf("state while follower owns transferred slot: active=%d waiters=%d queueLen=%d, want 1/0/0",
			active, queued, queueLen)
	}

	followerRelease()
	budget.taskMu.Lock()
	active = budget.activeTasks
	capacity := cap(budget.taskQueue)
	budget.taskMu.Unlock()
	if active != 0 || capacity != 0 {
		t.Fatalf("state after follower release: active=%d queue capacity=%d, want 0/0", active, capacity)
	}
}

// TestBudgetAcquireTaskReentrantErrPanicTransfersGrantFIFO verifies that a
// reentrant release from the post-grant Context.Err callback remains balanced
// when that callback panics, while an already-queued follower owns the other slot.
func TestBudgetAcquireTaskReentrantErrPanicTransfersGrantFIFO(t *testing.T) {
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
	defer heldFirst()
	defer heldSecond()

	errEntered := make(chan struct{})
	allowPanic := make(chan struct{})
	const wantPanic = "task context Err panic after reentrant FIFO grant"
	errCalls := 0
	ctx := &taskCallbackPanicContext{
		Context: context.Background(),
		done:    func() <-chan struct{} { return nil },
		err: func() error {
			errCalls++
			if errCalls == 2 {
				close(errEntered)
				<-allowPanic
				// Reentrantly release the second held slot. This grants the
				// follower before the head's panic cleanup returns its own slot.
				heldSecond()
				panic(wantPanic)
			}
			return nil
		},
	}

	type acquireResult struct {
		release func()
		err     error
	}
	headResult := make(chan any, 1)
	go func() {
		defer func() { headResult <- recover() }()
		_, _ = budget.AcquireTask(ctx)
	}()

	waitForQueued := func(want int) {
		t.Helper()
		deadline := time.After(time.Second)
		for {
			budget.taskMu.Lock()
			queued := budget.taskWaiters
			budget.taskMu.Unlock()
			if queued == want {
				return
			}
			select {
			case <-deadline:
				close(allowPanic)
				t.Fatalf("queued waiters = %d, want %d", queued, want)
			case <-time.After(time.Millisecond):
			}
		}
	}
	waitForQueued(1)

	followerResult := make(chan acquireResult, 1)
	go func() {
		release, acquireErr := budget.AcquireTask(context.Background())
		followerResult <- acquireResult{release: release, err: acquireErr}
	}()
	waitForQueued(2)

	heldFirst()
	select {
	case <-errEntered:
	case <-time.After(time.Second):
		close(allowPanic)
		t.Fatal("granted head waiter did not enter Context.Err")
	}

	budget.taskMu.Lock()
	active := budget.activeTasks
	queued := budget.taskWaiters
	budget.taskMu.Unlock()
	if active != 2 || queued != 1 {
		close(allowPanic)
		t.Fatalf("state before Err panic: active=%d waiters=%d, want 2/1", active, queued)
	}
	close(allowPanic)

	select {
	case got := <-headResult:
		if got != wantPanic {
			t.Fatalf("head waiter panic = %v, want %q", got, wantPanic)
		}
	case <-time.After(time.Second):
		t.Fatal("head waiter did not propagate the reentrant Err panic")
	}

	var followerRelease func()
	select {
	case got := <-followerResult:
		if got.err != nil || got.release == nil {
			t.Fatalf("FIFO follower result = (release:%t, err:%v), want release and nil error",
				got.release != nil, got.err)
		}
		followerRelease = got.release
	case <-time.After(time.Second):
		t.Fatal("FIFO follower did not retain its reentrantly granted slot")
	}

	budget.taskMu.Lock()
	active = budget.activeTasks
	queued = budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	budget.taskMu.Unlock()
	if active != 1 || queued != 0 || queueLen != 0 {
		followerRelease()
		t.Fatalf("state while follower owns slot: active=%d waiters=%d queueLen=%d, want 1/0/0",
			active, queued, queueLen)
	}
	followerRelease()
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after follower release = %d, want 0", got)
	}
	if errCalls != 2 {
		t.Fatalf("Context.Err calls = %d, want 2", errCalls)
	}
}

// TestBudgetAcquireTaskErrPanicAfterGrantTransfersSlotFIFO verifies that a
// panic from the post-grant Context.Err callback returns the granted slot to
// the next waiter rather than dropping the FIFO handoff.
func TestBudgetAcquireTaskErrPanicAfterGrantTransfersSlotFIFO(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	heldRelease, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("acquire held slot: %v", err)
	}
	defer heldRelease()

	errEntered := make(chan struct{})
	allowPanic := make(chan struct{})
	const wantPanic = "task context Err panic after grant with FIFO follower"
	errCalls := 0
	ctx := &taskCallbackPanicContext{
		Context: context.Background(),
		done:    func() <-chan struct{} { return nil },
		err: func() error {
			errCalls++
			if errCalls == 2 {
				close(errEntered)
				<-allowPanic
				panic(wantPanic)
			}
			return nil
		},
	}
	type acquireResult struct {
		release func()
		err     error
	}
	firstResult := make(chan any, 1)
	go func() {
		defer func() { firstResult <- recover() }()
		_, _ = budget.AcquireTask(ctx)
	}()

	deadline := time.After(time.Second)
	for {
		budget.taskMu.Lock()
		queued := budget.taskWaiters
		budget.taskMu.Unlock()
		if queued == 1 {
			break
		}
		select {
		case <-deadline:
			heldRelease()
			t.Fatal("head waiter did not enter task queue")
		case <-time.After(time.Millisecond):
		}
	}

	followerResult := make(chan acquireResult, 1)
	go func() {
		release, acquireErr := budget.AcquireTask(context.Background())
		followerResult <- acquireResult{release: release, err: acquireErr}
	}()
	deadline = time.After(time.Second)
	for {
		budget.taskMu.Lock()
		queued := budget.taskWaiters
		budget.taskMu.Unlock()
		if queued == 2 {
			break
		}
		select {
		case <-deadline:
			heldRelease()
			close(allowPanic)
			t.Fatalf("queued waiters = %d, want head and FIFO follower", queued)
		case <-time.After(time.Millisecond):
		}
	}

	heldRelease()
	select {
	case <-errEntered:
	case <-time.After(time.Second):
		close(allowPanic)
		t.Fatal("granted head waiter did not enter Context.Err")
	}

	budget.taskMu.Lock()
	active := budget.activeTasks
	queued := budget.taskWaiters
	budget.taskMu.Unlock()
	if active != 1 || queued != 1 {
		close(allowPanic)
		t.Fatalf("state before Err panic: active=%d waiters=%d, want 1/1", active, queued)
	}
	close(allowPanic)

	select {
	case got := <-firstResult:
		if got != wantPanic {
			t.Fatalf("head waiter panic = %v, want %q", got, wantPanic)
		}
	case <-time.After(time.Second):
		t.Fatal("head waiter did not propagate the Err panic")
	}

	var followerRelease func()
	select {
	case got := <-followerResult:
		if got.err != nil || got.release == nil {
			t.Fatalf("FIFO follower result = (release:%t, err:%v), want release and nil error",
				got.release != nil, got.err)
		}
		followerRelease = got.release
	case <-time.After(time.Second):
		t.Fatal("FIFO follower did not receive the slot returned by Err panic cleanup")
	}

	budget.taskMu.Lock()
	active = budget.activeTasks
	queued = budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	budget.taskMu.Unlock()
	if active != 1 || queued != 0 || queueLen != 0 {
		followerRelease()
		t.Fatalf("state while follower owns transferred slot: active=%d waiters=%d queueLen=%d, want 1/0/0",
			active, queued, queueLen)
	}
	followerRelease()
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after follower release = %d, want 0", got)
	}
	if errCalls != 2 {
		t.Fatalf("Context.Err calls = %d, want 2", errCalls)
	}
}

// TestBudgetAcquireTaskErrPanicAfterImmediateAdmissionPreservesReentrantGrant
// verifies that a nested acquisition made by the post-admission Err callback
// retains its own slot when the outer callback panics.
func TestBudgetAcquireTaskErrPanicAfterImmediateAdmissionPreservesReentrantGrant(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 2})
	const wantPanic = "task context Err panic after nested immediate admission"
	errCalls := 0
	nestedReleaseResult := make(chan func(), 1)
	ctx := &taskCallbackPanicContext{
		Context: context.Background(),
		done:    func() <-chan struct{} { return nil },
		err: func() error {
			errCalls++
			if errCalls == 2 {
				release, err := budget.AcquireTask(context.Background())
				if err != nil {
					panic(err)
				}
				nestedReleaseResult <- release
				panic(wantPanic)
			}
			return nil
		},
	}

	outerResult := make(chan any, 1)
	go func() {
		defer func() { outerResult <- recover() }()
		_, _ = budget.AcquireTask(ctx)
	}()

	var nestedRelease func()
	select {
	case nestedRelease = <-nestedReleaseResult:
	case <-time.After(time.Second):
		t.Fatal("nested acquisition was not completed by the post-admission Err callback")
	}
	if nestedRelease == nil {
		t.Fatal("nested acquisition returned a nil release function")
	}

	select {
	case got := <-outerResult:
		if got != wantPanic {
			nestedRelease()
			t.Fatalf("outer acquisition panic = %v, want %q", got, wantPanic)
		}
	case <-time.After(time.Second):
		nestedRelease()
		t.Fatal("outer acquisition did not propagate the Err callback panic")
	}

	if got := budget.ActiveTasks(); got != 1 {
		nestedRelease()
		t.Fatalf("active tasks after outer panic cleanup = %d, want nested slot 1", got)
	}
	nestedRelease()
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after nested release = %d, want 0", got)
	}
	if errCalls != 2 {
		t.Fatalf("Context.Err calls = %d, want 2", errCalls)
	}
}


// TestBudgetAcquireTaskErrCancellationAfterImmediateAdmissionPreservesReentrantGrant verifies that a nested acquisition made by the post-admission
// Context.Err callback keeps its own slot when the outer callback reports
// cancellation instead of panicking.
func TestBudgetAcquireTaskErrCancellationAfterImmediateAdmissionPreservesReentrantGrant(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 2})
	errCalls := 0
	var nestedRelease func()
	ctx := &taskCallbackPanicContext{
		Context: context.Background(),
		done:    func() <-chan struct{} { return nil },
		err: func() error {
			errCalls++
			if errCalls == 2 {
				var err error
				nestedRelease, err = budget.AcquireTask(context.Background())
				if err != nil {
					return err
				}
				return context.Canceled
			}
			return nil
		},
	}

	outerRelease, err := budget.AcquireTask(ctx)
	if outerRelease != nil {
		outerRelease()
		t.Fatal("outer acquisition returned a release function after cancellation")
	}
	if !errors.Is(err, context.Canceled) {
		if nestedRelease != nil {
			nestedRelease()
		}
		t.Fatalf("outer acquisition error = %v, want context.Canceled", err)
	}
	if nestedRelease == nil {
		t.Fatal("nested acquisition did not retain its release function")
	}
	if got := budget.ActiveTasks(); got != 1 {
		nestedRelease()
		t.Fatalf("active tasks after outer cancellation cleanup = %d, want nested slot 1", got)
	}

	nestedRelease()
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after nested release = %d, want 0", got)
	}
	if errCalls != 2 {
		t.Fatalf("Context.Err calls = %d, want 2", errCalls)
	}
}
