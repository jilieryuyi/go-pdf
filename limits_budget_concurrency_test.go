package pdf

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestBudgetReserveLeaseConcurrentReservationsRespectLimit(t *testing.T) {
	const (
		limit      = 10
		contenders = 64
	)

	budget := NewBudget(Limits{MaxCachedBytes: limit})
	start := make(chan struct{})
	type result struct {
		release func()
		err     error
	}
	results := make(chan result, contenders)

	var workers sync.WaitGroup
	workers.Add(contenders)
	for i := 0; i < contenders; i++ {
		go func() {
			defer workers.Done()
			<-start
			release, err := budget.ReserveLease("cache_bytes", 1)
			results <- result{release: release, err: err}
		}()
	}
	close(start)
	workers.Wait()
	close(results)

	var releases []func()
	var rejected int
	for got := range results {
		if got.err != nil {
			if !IsCode(got.err, ErrResourceLimit) {
				t.Fatalf("reservation error = %v, want ErrResourceLimit", got.err)
			}
			rejected++
			continue
		}
		if got.release == nil {
			t.Fatal("successful reservation returned a nil release function")
		}
		releases = append(releases, got.release)
	}

	if len(releases) != limit {
		t.Fatalf("successful reservations = %d, want %d", len(releases), limit)
	}
	if rejected != contenders-limit {
		t.Fatalf("rejected reservations = %d, want %d", rejected, contenders-limit)
	}
	if got := budget.Used("cache_bytes"); got != limit {
		t.Fatalf("used cache bytes while leases are held = %d, want %d", got, limit)
	}

	for _, release := range releases {
		release()
	}
	if got := budget.Used("cache_bytes"); got != 0 {
		t.Fatalf("used cache bytes after releasing all leases = %d, want 0", got)
	}
}

type panicAfterTaskAdmissionContext struct {
	context.Context
	checks int
}

func (c *panicAfterTaskAdmissionContext) Err() error {
	c.checks++
	if c.checks == 2 {
		panic("task budget post-admission Context.Err panic")
	}
	return nil
}

func TestBudgetAcquireTaskReleasesSlotWhenPostAdmissionContextPanics(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	ctx := &panicAfterTaskAdmissionContext{Context: context.Background()}

	func() {
		defer func() {
			if recovered := recover(); recovered != "task budget post-admission Context.Err panic" {
				t.Fatalf("AcquireTask panic = %v, want injected Context.Err panic", recovered)
			}
		}()
		_, _ = budget.AcquireTask(ctx)
	}()

	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active task slots after Context.Err panic = %d, want 0", got)
	}
	release, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("follow-up AcquireTask() error = %v, want nil", err)
	}
	if got := budget.ActiveTasks(); got != 1 {
		t.Fatalf("active task slots after follow-up acquire = %d, want 1", got)
	}
	release()
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active task slots after follow-up release = %d, want 0", got)
	}
}

type panicTaskDoneContext struct {
	context.Context
}

func (panicTaskDoneContext) Done() <-chan struct{} {
	panic("task budget queued Context.Done panic")
}

func TestBudgetAcquireTaskContextDonePanicRemovesWaiterAndUnblocksFollower(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	held, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("initial AcquireTask() error = %v", err)
	}

	func() {
		defer func() {
			if recovered := recover(); recovered != "task budget queued Context.Done panic" {
				t.Fatalf("queued AcquireTask panic = %v, want injected Done panic", recovered)
			}
		}()
		_, _ = budget.AcquireTask(panicTaskDoneContext{Context: context.Background()})
	}()

	budget.taskMu.Lock()
	if budget.taskWaiters != 0 || len(budget.taskQueue) != 0 || budget.taskQueueHead != 0 {
		waiters, head, queued := budget.taskWaiters, budget.taskQueueHead, len(budget.taskQueue)
		budget.taskMu.Unlock()
		t.Fatalf("task queue after Done panic = waiters:%d head:%d queue:%d, want empty", waiters, head, queued)
	}
	budget.taskMu.Unlock()

	followerResult := make(chan error, 1)
	followerRelease := make(chan func(), 1)
	go func() {
		release, acquireErr := budget.AcquireTask(context.Background())
		followerResult <- acquireErr
		if acquireErr == nil {
			followerRelease <- release
		}
	}()

	// Wait until the follower is enqueued before returning the held slot.
	deadline := time.Now().Add(5 * time.Second)
	for {
		budget.taskMu.Lock()
		queued := budget.taskWaiters
		budget.taskMu.Unlock()
		if queued == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("follower did not enter the task queue")
		}
		runtime.Gosched()
	}
	held()
	if err := <-followerResult; err != nil {
		t.Fatalf("follower AcquireTask() error = %v", err)
	}
	(<-followerRelease)()
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active task slots after follower release = %d, want 0", got)
	}
}

type panicOnSecondTaskErrContext struct {
	context.Context
	checks int
}

func (c *panicOnSecondTaskErrContext) Err() error {
	c.checks++
	if c.checks == 2 {
		panic("task budget queue-limit Context.Err panic")
	}
	return nil
}

func TestBudgetAcquireTaskQueueLimitContextErrPanicDoesNotLockTaskMutex(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	budget.taskMu.Lock()
	budget.activeTasks = 1
	budget.taskWaiters = maxQueuedTasks
	budget.taskQueue = make([]*taskWaiter, maxQueuedTasks)
	for i := range budget.taskQueue {
		budget.taskQueue[i] = &taskWaiter{ready: make(chan struct{})}
	}
	budget.taskMu.Unlock()

	ctx := &panicOnSecondTaskErrContext{Context: context.Background()}
	func() {
		defer func() {
			if recovered := recover(); recovered != "task budget queue-limit Context.Err panic" {
				t.Fatalf("AcquireTask panic = %v, want injected queue-limit Context.Err panic", recovered)
			}
		}()
		_, _ = budget.AcquireTask(ctx)
	}()
	if ctx.checks != 2 {
		t.Fatalf("Context.Err calls = %d, want 2", ctx.checks)
	}

	// ActiveTasks must be able to acquire taskMu after the caller Context panics.
	// Run it separately so a leaked mutex is reported as a bounded test failure.
	activeResult := make(chan int, 1)
	go func() {
		activeResult <- budget.ActiveTasks()
	}()
	select {
	case active := <-activeResult:
		if active != 1 {
			t.Fatalf("active task slots after queue-limit panic = %d, want 1", active)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("taskMu remained locked after queue-limit Context.Err panic")
	}

	budget.taskMu.Lock()
	waiters := budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if waiters != maxQueuedTasks || queueLen != maxQueuedTasks || active != 1 {
		t.Fatalf("budget state after queue-limit panic = waiters:%d queue:%d active:%d, want waiters:%d queue:%d active:1",
			waiters, queueLen, active, maxQueuedTasks, maxQueuedTasks)
	}
}

type panicOnDoneAfterTaskGrantContext struct {
	context.Context
	doneRequested chan struct{}
	allowPanic    chan struct{}
}

func (c *panicOnDoneAfterTaskGrantContext) Err() error { return nil }

func (c *panicOnDoneAfterTaskGrantContext) Done() <-chan struct{} {
	close(c.doneRequested)
	<-c.allowPanic
	panic("task budget granted Context.Done panic")
}

func TestBudgetAcquireTaskDonePanicAfterGrantReleasesSlot(t *testing.T) {
	for i := 0; i < 32; i++ {
		t.Run(fmt.Sprintf("iteration_%02d", i), func(t *testing.T) {
			budget := NewBudget(Limits{MaxConcurrentTasks: 1})
			held, err := budget.AcquireTask(context.Background())
			if err != nil {
				t.Fatalf("initial AcquireTask() error = %v", err)
			}

			ctx := &panicOnDoneAfterTaskGrantContext{Context: context.Background(), doneRequested: make(chan struct{}), allowPanic: make(chan struct{})}
			result := make(chan any, 1)
			go func() {
				defer func() { result <- recover() }()
				_, _ = budget.AcquireTask(ctx)
			}()

			deadline := time.Now().Add(2 * time.Second)
			for {
				budget.taskMu.Lock()
				queued := budget.taskWaiters
				budget.taskMu.Unlock()
				if queued == 1 {
					break
				}
				if time.Now().After(deadline) {
					close(ctx.allowPanic)
					held()
					t.Fatal("waiter did not enter the task queue")
				}
				runtime.Gosched()
			}
			select {
			case <-ctx.doneRequested:
			case <-time.After(2 * time.Second):
				close(ctx.allowPanic)
				held()
				t.Fatal("AcquireTask did not call Context.Done")
			}

			// Grant the queued waiter while its caller-provided Done callback is blocked.
			held()
			close(ctx.allowPanic)
			select {
			case recovered := <-result:
				if recovered != "task budget granted Context.Done panic" {
					t.Fatalf("AcquireTask panic = %v, want injected Context.Done panic", recovered)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("AcquireTask did not return after Context.Done panic")
			}

			if got := budget.ActiveTasks(); got != 0 {
				t.Fatalf("active task slots after granted Done panic = %d, want 0", got)
			}
			budget.taskMu.Lock()
			waiters := budget.taskWaiters
			queueLen := len(budget.taskQueue) - budget.taskQueueHead
			budget.taskMu.Unlock()
			if waiters != 0 || queueLen != 0 {
				t.Fatalf("task queue after granted Done panic = waiters:%d queue:%d, want 0,0", waiters, queueLen)
			}

			release, err := budget.AcquireTask(context.Background())
			if err != nil {
				t.Fatalf("follow-up AcquireTask() error = %v", err)
			}
			release()
		})
	}
}

type panicAfterTaskGrantContext struct {
	context.Context
	checks        int
	done          chan struct{}
	doneRequested chan struct{}
	allowDone     chan struct{}
}

func (c *panicAfterTaskGrantContext) Err() error {
	c.checks++
	if c.checks == 2 {
		panic("task budget granted cancellation Context.Err panic")
	}
	return nil
}

func (c *panicAfterTaskGrantContext) Done() <-chan struct{} {
	close(c.doneRequested)
	<-c.allowDone
	return c.done
}

// Cancellation and grant can become ready together. Whichever select arm wins
// must relinquish the already-granted slot before a final Context.Err panic.
func TestBudgetAcquireTaskGrantedCancellationErrPanicReleasesSlot(t *testing.T) {
	for i := 0; i < 64; i++ {
		t.Run(fmt.Sprintf("iteration_%02d", i), func(t *testing.T) {
			budget := NewBudget(Limits{MaxConcurrentTasks: 1})
			held, err := budget.AcquireTask(context.Background())
			if err != nil {
				t.Fatalf("initial AcquireTask() error = %v", err)
			}

			ctx := &panicAfterTaskGrantContext{
				Context:       context.Background(),
				done:          make(chan struct{}),
				doneRequested: make(chan struct{}),
				allowDone:     make(chan struct{}),
			}
			result := make(chan any, 1)
			go func() {
				defer func() { result <- recover() }()
				_, _ = budget.AcquireTask(ctx)
			}()

			deadline := time.Now().Add(2 * time.Second)
			for {
				budget.taskMu.Lock()
				queued := budget.taskWaiters
				budget.taskMu.Unlock()
				if queued == 1 {
					break
				}
				if time.Now().After(deadline) {
					held()
					t.Fatal("waiter did not enter the task queue")
				}
				runtime.Gosched()
			}
			select {
			case <-ctx.doneRequested:
			case <-time.After(2 * time.Second):
				held()
				t.Fatal("AcquireTask did not call Context.Done")
			}

			// Transfer the held slot to the waiter, then make cancellation
			// observable before allowing the select to choose an arm.
			held()
			close(ctx.done)
			close(ctx.allowDone)

			select {
			case recovered := <-result:
				if recovered != "task budget granted cancellation Context.Err panic" {
					t.Fatalf("AcquireTask panic = %v, want injected Context.Err panic", recovered)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("AcquireTask did not return after the final Context.Err panic")
			}

			if got := budget.ActiveTasks(); got != 0 {
				t.Fatalf("active task slots after granted cancellation panic = %d, want 0", got)
			}
			budget.taskMu.Lock()
			waiters := budget.taskWaiters
			queueLen := len(budget.taskQueue) - budget.taskQueueHead
			budget.taskMu.Unlock()
			if waiters != 0 || queueLen != 0 {
				t.Fatalf("task queue after granted cancellation panic = waiters:%d queue:%d, want 0,0", waiters, queueLen)
			}

			release, err := budget.AcquireTask(context.Background())
			if err != nil {
				t.Fatalf("follow-up AcquireTask() error = %v", err)
			}
			release()
		})
	}
}

type panicOnCanceledTaskErrContext struct {
	context.Context
	done   chan struct{}
	checks int
}

func newPanicOnCanceledTaskErrContext() *panicOnCanceledTaskErrContext {
	done := make(chan struct{})
	close(done)
	return &panicOnCanceledTaskErrContext{Context: context.Background(), done: done}
}

func (c *panicOnCanceledTaskErrContext) Done() <-chan struct{} {
	return c.done
}

func (c *panicOnCanceledTaskErrContext) Err() error {
	c.checks++
	if c.checks == 2 {
		panic("task budget cancellation Context.Err panic")
	}
	return nil
}

func TestBudgetAcquireTaskCancellationErrPanicRemovesWaiterAndUnblocksFollower(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	held, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("initial AcquireTask() error = %v", err)
	}
	ctx := newPanicOnCanceledTaskErrContext()
	func() {
		defer func() {
			if recovered := recover(); recovered != "task budget cancellation Context.Err panic" {
				t.Fatalf("canceled AcquireTask panic = %v, want injected Context.Err panic", recovered)
			}
		}()
		_, _ = budget.AcquireTask(ctx)
	}()
	if ctx.checks != 2 {
		t.Fatalf("Context.Err calls = %d, want 2", ctx.checks)
	}

	budget.taskMu.Lock()
	waiters := budget.taskWaiters
	queueLen := len(budget.taskQueue) - budget.taskQueueHead
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if waiters != 0 || queueLen != 0 || active != 1 {
		t.Fatalf("state after cancellation Context.Err panic = waiters:%d queue:%d active:%d, want 0,0,1",
			waiters, queueLen, active)
	}

	followerResult := make(chan error, 1)
	followerRelease := make(chan func(), 1)
	go func() {
		release, acquireErr := budget.AcquireTask(context.Background())
		followerResult <- acquireErr
		if acquireErr == nil {
			followerRelease <- release
		}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		budget.taskMu.Lock()
		queued := budget.taskWaiters
		budget.taskMu.Unlock()
		if queued == 1 {
			break
		}
		if time.Now().After(deadline) {
			held()
			t.Fatal("follower did not enter the task queue")
		}
		runtime.Gosched()
	}
	held()
	select {
	case acquireErr := <-followerResult:
		if acquireErr != nil {
			t.Fatalf("follower AcquireTask() error = %v", acquireErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("follower remained blocked after held task release")
	}
	select {
	case release := <-followerRelease:
		release()
	case <-time.After(5 * time.Second):
		t.Fatal("follower did not return its task release function")
	}
	if got := budget.ActiveTasks(); got != 0 {
		t.Fatalf("active task slots after follower release = %d, want 0", got)
	}
}

// A Done panic after grant must pass the slot to the next FIFO waiter.
func TestBudgetAcquireTaskDonePanicAfterGrantUnblocksFollower(t *testing.T) {
	for i := 0; i < 32; i++ {
		t.Run(fmt.Sprintf("iteration_%02d", i), func(t *testing.T) {
			budget := NewBudget(Limits{MaxConcurrentTasks: 1})
			held, err := budget.AcquireTask(context.Background())
			if err != nil {
				t.Fatalf("initial AcquireTask() error = %v", err)
			}

			ctx := &panicOnDoneAfterTaskGrantContext{
				Context:       context.Background(),
				doneRequested: make(chan struct{}),
				allowPanic:    make(chan struct{}),
			}
			firstResult := make(chan any, 1)
			go func() {
				defer func() { firstResult <- recover() }()
				_, _ = budget.AcquireTask(ctx)
			}()

			waitForWaiters := func(want int) {
				t.Helper()
				deadline := time.Now().Add(2 * time.Second)
				for {
					budget.taskMu.Lock()
					queued := budget.taskWaiters
					budget.taskMu.Unlock()
					if queued == want {
						return
					}
					if time.Now().After(deadline) {
						t.Fatalf("queued waiters = %d, want %d", queued, want)
					}
					runtime.Gosched()
				}
			}
			waitForWaiters(1)
			select {
			case <-ctx.doneRequested:
			case <-time.After(2 * time.Second):
				close(ctx.allowPanic)
				held()
				t.Fatal("first waiter did not enter Context.Done")
			}

			type acquireResult struct {
				release func()
				err     error
			}
			followerResult := make(chan acquireResult, 1)
			go func() {
				release, acquireErr := budget.AcquireTask(context.Background())
				followerResult <- acquireResult{release: release, err: acquireErr}
			}()
			waitForWaiters(2)

			// The first waiter owns the grant while its Done callback remains blocked.
			held()
			close(ctx.allowPanic)
			select {
			case recovered := <-firstResult:
				if recovered != "task budget granted Context.Done panic" {
					t.Fatalf("first waiter panic = %v, want injected Done panic", recovered)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("first waiter did not finish panic cleanup")
			}

			select {
			case got := <-followerResult:
				if got.err != nil {
					t.Fatalf("follower AcquireTask() error = %v", got.err)
				}
				if got.release == nil {
					t.Fatal("follower returned a nil release function")
				}
				if active := budget.ActiveTasks(); active != 1 {
					t.Fatalf("active task slots while follower owns transferred grant = %d, want 1", active)
				}
				got.release()
			case <-time.After(2 * time.Second):
				t.Fatal("follower did not receive the transferred task slot")
			}

			if active := budget.ActiveTasks(); active != 0 {
				t.Fatalf("active task slots after follower release = %d, want 0", active)
			}
			budget.taskMu.Lock()
			waiters := budget.taskWaiters
			queueLen := len(budget.taskQueue) - budget.taskQueueHead
			budget.taskMu.Unlock()
			if waiters != 0 || queueLen != 0 {
				t.Fatalf("task queue after follower release = waiters:%d queue:%d, want 0,0", waiters, queueLen)
			}
		})
	}
}

type cancelAfterTaskGrantContext struct {
	context.Context
	doneRequested chan struct{}
	allowDone     chan struct{}
	done          chan struct{}
}

func (c *cancelAfterTaskGrantContext) Err() error {
	select {
	case <-c.done:
		return context.Canceled
	default:
		return nil
	}
}

func (c *cancelAfterTaskGrantContext) Done() <-chan struct{} {
	close(c.doneRequested)
	<-c.allowDone
	return c.done
}

// A canceled waiter that already owns a grant must transfer it to its FIFO follower.
func TestBudgetAcquireTaskCanceledGrantTransfersSlotToFollower(t *testing.T) {
	for i := 0; i < 64; i++ {
		t.Run(fmt.Sprintf("iteration_%02d", i), func(t *testing.T) {
			budget := NewBudget(Limits{MaxConcurrentTasks: 1})
			held, err := budget.AcquireTask(context.Background())
			if err != nil {
				t.Fatalf("initial AcquireTask() error = %v", err)
			}

			ctx := &cancelAfterTaskGrantContext{
				Context:       context.Background(),
				doneRequested: make(chan struct{}),
				allowDone:     make(chan struct{}),
				done:          make(chan struct{}),
			}
			firstResult := make(chan error, 1)
			go func() {
				_, acquireErr := budget.AcquireTask(ctx)
				firstResult <- acquireErr
			}()

			waitForWaiters := func(want int) {
				t.Helper()
				deadline := time.Now().Add(2 * time.Second)
				for {
					budget.taskMu.Lock()
					queued := budget.taskWaiters
					budget.taskMu.Unlock()
					if queued == want {
						return
					}
					if time.Now().After(deadline) {
						t.Fatalf("queued waiters = %d, want %d", queued, want)
					}
					runtime.Gosched()
				}
			}
			waitForWaiters(1)
			select {
			case <-ctx.doneRequested:
			case <-time.After(2 * time.Second):
				close(ctx.allowDone)
				held()
				t.Fatal("first waiter did not enter Context.Done")
			}

			type acquireResult struct {
				release func()
				err     error
			}
			followerResult := make(chan acquireResult, 1)
			go func() {
				release, acquireErr := budget.AcquireTask(context.Background())
				followerResult <- acquireResult{release: release, err: acquireErr}
			}()
			waitForWaiters(2)

			// Grant the first waiter, then make cancellation ready before Done returns.
			held()
			close(ctx.done)
			close(ctx.allowDone)

			select {
			case acquireErr := <-firstResult:
				if !errors.Is(acquireErr, context.Canceled) {
					t.Fatalf("first waiter error = %v, want context.Canceled", acquireErr)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("canceled first waiter did not return")
			}

			select {
			case got := <-followerResult:
				if got.err != nil {
					t.Fatalf("follower AcquireTask() error = %v", got.err)
				}
				if got.release == nil {
					t.Fatal("follower returned a nil release function")
				}
				if active := budget.ActiveTasks(); active != 1 {
					t.Fatalf("active task slots while follower owns transferred grant = %d, want 1", active)
				}
				got.release()
			case <-time.After(2 * time.Second):
				t.Fatal("follower did not receive the transferred task slot")
			}

			if active := budget.ActiveTasks(); active != 0 {
				t.Fatalf("active task slots after follower release = %d, want 0", active)
			}
			budget.taskMu.Lock()
			waiters := budget.taskWaiters
			queueLen := len(budget.taskQueue) - budget.taskQueueHead
			budget.taskMu.Unlock()
			if waiters != 0 || queueLen != 0 {
				t.Fatalf("task queue after cancellation handoff = waiters:%d queue:%d, want 0,0", waiters, queueLen)
			}
		})
	}
}

// A final Err panic after cancellation must not strand a grant ahead of a FIFO follower.
func TestBudgetAcquireTaskGrantedCancellationErrPanicTransfersSlotToFollower(t *testing.T) {
	for i := 0; i < 64; i++ {
		t.Run(fmt.Sprintf("iteration_%02d", i), func(t *testing.T) {
			budget := NewBudget(Limits{MaxConcurrentTasks: 1})
			held, err := budget.AcquireTask(context.Background())
			if err != nil {
				t.Fatalf("initial AcquireTask() error = %v", err)
			}

			ctx := &panicAfterTaskGrantContext{
				Context:       context.Background(),
				done:          make(chan struct{}),
				doneRequested: make(chan struct{}),
				allowDone:     make(chan struct{}),
			}
			firstResult := make(chan any, 1)
			go func() {
				defer func() { firstResult <- recover() }()
				_, _ = budget.AcquireTask(ctx)
			}()

			waitForWaiters := func(want int) {
				t.Helper()
				deadline := time.Now().Add(2 * time.Second)
				for {
					budget.taskMu.Lock()
					queued := budget.taskWaiters
					budget.taskMu.Unlock()
					if queued == want {
						return
					}
					if time.Now().After(deadline) {
						t.Fatalf("queued waiters = %d, want %d", queued, want)
					}
					runtime.Gosched()
				}
			}
			waitForWaiters(1)
			select {
			case <-ctx.doneRequested:
			case <-time.After(2 * time.Second):
				close(ctx.allowDone)
				held()
				t.Fatal("first waiter did not enter Context.Done")
			}

			type acquireResult struct {
				release func()
				err     error
			}
			followerResult := make(chan acquireResult, 1)
			go func() {
				release, acquireErr := budget.AcquireTask(context.Background())
				followerResult <- acquireResult{release: release, err: acquireErr}
			}()
			waitForWaiters(2)

			// Make the first waiter's grant and cancellation observable together.
			held()
			close(ctx.done)
			close(ctx.allowDone)

			select {
			case recovered := <-firstResult:
				if recovered != "task budget granted cancellation Context.Err panic" {
					t.Fatalf("first waiter panic = %v, want injected Context.Err panic", recovered)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("first waiter did not return after final Context.Err panic")
			}

			select {
			case got := <-followerResult:
				if got.err != nil {
					t.Fatalf("follower AcquireTask() error = %v", got.err)
				}
				if got.release == nil {
					t.Fatal("follower returned a nil release function")
				}
				if active := budget.ActiveTasks(); active != 1 {
					t.Fatalf("active task slots while follower owns transferred grant = %d, want 1", active)
				}
				got.release()
			case <-time.After(2 * time.Second):
				t.Fatal("follower did not receive the slot after cancellation Err panic")
			}

			if active := budget.ActiveTasks(); active != 0 {
				t.Fatalf("active task slots after follower release = %d, want 0", active)
			}
			budget.taskMu.Lock()
			waiters := budget.taskWaiters
			queueLen := len(budget.taskQueue) - budget.taskQueueHead
			budget.taskMu.Unlock()
			if waiters != 0 || queueLen != 0 {
				t.Fatalf("task queue after cancellation Err panic handoff = waiters:%d queue:%d, want 0,0", waiters, queueLen)
			}
		})
	}
}

// A canceled ungranted head waiter must leave its already-queued FIFO follower intact
// even when the final Context.Err callback panics after cancellation cleanup.
func TestBudgetAcquireTaskCancellationErrPanicPreservesQueuedFollower(t *testing.T) {
	for i := 0; i < 64; i++ {
		t.Run(fmt.Sprintf("iteration_%02d", i), func(t *testing.T) {
			budget := NewBudget(Limits{MaxConcurrentTasks: 1})
			held, err := budget.AcquireTask(context.Background())
			if err != nil {
				t.Fatalf("initial AcquireTask() error = %v", err)
			}

			ctx := &panicAfterTaskGrantContext{
				Context:       context.Background(),
				done:          make(chan struct{}),
				doneRequested: make(chan struct{}),
				allowDone:     make(chan struct{}),
			}
			firstResult := make(chan any, 1)
			go func() {
				defer func() { firstResult <- recover() }()
				_, _ = budget.AcquireTask(ctx)
			}()

			waitForWaiters := func(want int) {
				t.Helper()
				deadline := time.Now().Add(2 * time.Second)
				for {
					budget.taskMu.Lock()
					queued := budget.taskWaiters
					budget.taskMu.Unlock()
					if queued == want {
						return
					}
					if time.Now().After(deadline) {
						t.Fatalf("queued waiters = %d, want %d", queued, want)
					}
					runtime.Gosched()
				}
			}
			waitForWaiters(1)
			select {
			case <-ctx.doneRequested:
			case <-time.After(2 * time.Second):
				close(ctx.allowDone)
				held()
				t.Fatal("first waiter did not enter Context.Done")
			}

			type acquireResult struct {
				release func()
				err     error
			}
			followerResult := make(chan acquireResult, 1)
			go func() {
				release, acquireErr := budget.AcquireTask(context.Background())
				followerResult <- acquireResult{release: release, err: acquireErr}
			}()
			waitForWaiters(2)

			// Cancellation wins without granting the held slot to the first waiter.
			close(ctx.done)
			close(ctx.allowDone)
			select {
			case recovered := <-firstResult:
				if recovered != "task budget granted cancellation Context.Err panic" {
					t.Fatalf("first waiter panic = %v, want injected Context.Err panic", recovered)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("canceled first waiter did not return after final Context.Err panic")
			}

			if active := budget.ActiveTasks(); active != 1 {
				t.Fatalf("active task slots while original holder remains = %d, want 1", active)
			}
			budget.taskMu.Lock()
			waiters := budget.taskWaiters
			budget.taskMu.Unlock()
			if waiters != 1 {
				t.Fatalf("queued followers after canceled head cleanup = %d, want 1", waiters)
			}

			held()
			select {
			case got := <-followerResult:
				if got.err != nil {
					t.Fatalf("follower AcquireTask() error = %v", got.err)
				}
				if got.release == nil {
					t.Fatal("follower returned a nil release function")
				}
				if active := budget.ActiveTasks(); active != 1 {
					t.Fatalf("active task slots while follower owns released slot = %d, want 1", active)
				}
				got.release()
			case <-time.After(2 * time.Second):
				t.Fatal("queued follower did not receive the slot after cancellation Err panic")
			}

			if active := budget.ActiveTasks(); active != 0 {
				t.Fatalf("active task slots after follower release = %d, want 0", active)
			}
			budget.taskMu.Lock()
			waiters = budget.taskWaiters
			queueLen := len(budget.taskQueue) - budget.taskQueueHead
			budget.taskMu.Unlock()
			if waiters != 0 || queueLen != 0 {
				t.Fatalf("task queue after cancellation Err panic = waiters:%d queue:%d, want 0,0", waiters, queueLen)
			}
		})
	}
}

type gatedPanicOnCanceledTaskErrContext struct {
	*panicOnCanceledTaskErrContext
	doneRequested chan struct{}
	allowDone     chan struct{}
}

func (c *gatedPanicOnCanceledTaskErrContext) Done() <-chan struct{} {
	close(c.doneRequested)
	<-c.allowDone
	return c.done
}

// Removing a canceled middle waiter must preserve FIFO order after the task
// queue head has advanced while an earlier waiter owns the active slot.
func TestBudgetAcquireTaskCancellationErrPanicPreservesFIFOAfterQueueAdvance(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	held, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("initial AcquireTask() error = %v", err)
	}

	type acquireResult struct {
		release func()
		err     error
	}
	waitForWaiters := func(want int) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			budget.taskMu.Lock()
			queued := budget.taskWaiters
			budget.taskMu.Unlock()
			if queued == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("queued waiters = %d, want %d", queued, want)
			}
			runtime.Gosched()
		}
	}

	firstResult := make(chan acquireResult, 1)
	go func() {
		release, acquireErr := budget.AcquireTask(context.Background())
		firstResult <- acquireResult{release: release, err: acquireErr}
	}()
	waitForWaiters(1)
	secondResult := make(chan acquireResult, 1)
	go func() {
		release, acquireErr := budget.AcquireTask(context.Background())
		secondResult <- acquireResult{release: release, err: acquireErr}
	}()
	waitForWaiters(2)

	ctx := &gatedPanicOnCanceledTaskErrContext{
		panicOnCanceledTaskErrContext: newPanicOnCanceledTaskErrContext(),
		doneRequested:                 make(chan struct{}),
		allowDone:                     make(chan struct{}),
	}
	canceledResult := make(chan any, 1)
	go func() {
		defer func() { canceledResult <- recover() }()
		_, _ = budget.AcquireTask(ctx)
	}()
	select {
	case <-ctx.doneRequested:
	case <-time.After(2 * time.Second):
		close(ctx.allowDone)
		held()
		t.Fatal("canceled middle waiter did not enter Context.Done")
	}
	waitForWaiters(3)

	followerResult := make(chan acquireResult, 1)
	go func() {
		release, acquireErr := budget.AcquireTask(context.Background())
		followerResult <- acquireResult{release: release, err: acquireErr}
	}()
	waitForWaiters(4)

	// The first waiter receives the held slot while three waiters remain queued.
	// This advances the queue head but leaves enough capacity to avoid compaction.
	budget.taskMu.Lock()
	secondWaiter := budget.taskQueue[1]
	followerWaiter := budget.taskQueue[3]
	budget.taskMu.Unlock()
	held()

	var first acquireResult
	select {
	case first = <-firstResult:
		if first.err != nil || first.release == nil {
			t.Fatalf("first queued AcquireTask() = (release:%t, err:%v), want release and nil error", first.release != nil, first.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first queued waiter did not receive the held slot")
	}
	budget.taskMu.Lock()
	if budget.taskQueueHead == 0 || budget.taskWaiters != 3 {
		head, waiters := budget.taskQueueHead, budget.taskWaiters
		budget.taskMu.Unlock()
		t.Fatalf("queue after first grant = head:%d waiters:%d, want advanced head and three waiters", head, waiters)
	}
	budget.taskMu.Unlock()

	close(ctx.allowDone)
	select {
	case recovered := <-canceledResult:
		if recovered != "task budget cancellation Context.Err panic" {
			t.Fatalf("canceled middle waiter panic = %v, want injected Context.Err panic", recovered)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled middle waiter did not return after Context.Err panic")
	}

	budget.taskMu.Lock()
	head := budget.taskQueueHead
	waiters := budget.taskWaiters
	queueLen := len(budget.taskQueue) - head
	orderPreserved := queueLen == 2 &&
		budget.taskQueue[head] == secondWaiter &&
		budget.taskQueue[head+1] == followerWaiter
	budget.taskMu.Unlock()
	if waiters != 2 || !orderPreserved {
		t.Fatalf("queue after middle cancellation = waiters:%d orderPreserved:%t, want 2,true", waiters, orderPreserved)
	}

	first.release()
	select {
	case got := <-secondResult:
		if got.err != nil || got.release == nil {
			t.Fatalf("second waiter AcquireTask() = (release:%t, err:%v), want release and nil error", got.release != nil, got.err)
		}
		got.release()
	case <-time.After(2 * time.Second):
		t.Fatal("first remaining FIFO waiter did not receive the released slot")
	}

	select {
	case got := <-followerResult:
		if got.err != nil || got.release == nil {
			t.Fatalf("follower AcquireTask() = (release:%t, err:%v), want release and nil error", got.release != nil, got.err)
		}
		got.release()
	case <-time.After(2 * time.Second):
		t.Fatal("later FIFO follower did not receive the slot after the second waiter")
	}

	budget.taskMu.Lock()
	waiters = budget.taskWaiters
	queueLen = len(budget.taskQueue) - budget.taskQueueHead
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if waiters != 0 || queueLen != 0 || active != 0 {
		t.Fatalf("final task state = waiters:%d queue:%d active:%d, want 0,0,0", waiters, queueLen, active)
	}
}

func TestBudgetAcquireTaskQueueCompactsAfterRepeatedFIFOGrants(t *testing.T) {
	const waiters = 130

	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	held, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("initial AcquireTask() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer held()

	acquired := make(chan func(), waiters)
	for i := 0; i < waiters; i++ {
		go func() {
			release, acquireErr := budget.AcquireTask(ctx)
			if acquireErr == nil {
				acquired <- release
			}
		}()

		deadline := time.Now().Add(5 * time.Second)
		for {
			budget.taskMu.Lock()
			queued := budget.taskWaiters
			budget.taskMu.Unlock()
			if queued == i+1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("queued waiters after enqueue %d = %d, want %d", i+1, queued, i+1)
			}
			runtime.Gosched()
		}
	}

	held()
	// Each release advances the queue head. At head 65, the consumed prefix
	// reaches half the backing slice and releaseTask must compact the queue.
	for i := 0; i < 64; i++ {
		select {
		case release := <-acquired:
			if release == nil {
				t.Fatal("granted waiter returned a nil release function")
			}
			release()
		case <-time.After(5 * time.Second):
			t.Fatalf("FIFO waiter %d did not receive its slot", i+1)
		}
	}

	budget.taskMu.Lock()
	head := budget.taskQueueHead
	queued := budget.taskWaiters
	queueLen := len(budget.taskQueue)
	backingTailCleared := true
	for _, waiter := range budget.taskQueue[:cap(budget.taskQueue)][queueLen:] {
		if waiter != nil {
			backingTailCleared = false
			break
		}
	}
	budget.taskMu.Unlock()
	if head != 0 || queued != waiters-65 || queueLen != waiters-65 || !backingTailCleared {
		t.Fatalf("queue after compaction = head:%d waiters:%d len:%d backingTailCleared:%t, want 0,%d,%d,true",
			head, queued, queueLen, backingTailCleared, waiters-65, waiters-65)
	}

	for i := 64; i < waiters; i++ {
		select {
		case release := <-acquired:
			if release == nil {
				t.Fatalf("FIFO waiter %d returned a nil release function", i+1)
			}
			release()
		case <-time.After(5 * time.Second):
			t.Fatalf("FIFO waiter %d did not receive its slot", i+1)
		}
	}

	budget.taskMu.Lock()
	head = budget.taskQueueHead
	queued = budget.taskWaiters
	queueLen = len(budget.taskQueue)
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if head != 0 || queued != 0 || queueLen != 0 || active != 0 {
		t.Fatalf("final task state = head:%d waiters:%d queue:%d active:%d, want 0,0,0,0",
			head, queued, queueLen, active)
	}
}

// Cancellation after queue compaction must remove head and middle waiters
// without disturbing the FIFO order of the remaining entries.
func TestBudgetAcquireTaskCancellationAfterQueueCompactionPreservesFIFO(t *testing.T) {
	const waiterCount = 130

	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	held, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("initial AcquireTask() error = %v", err)
	}
	defer held()

	contexts := make([]context.Context, waiterCount)
	cancels := make([]context.CancelFunc, waiterCount)
	acquired := make(chan func(), waiterCount)
	canceled := make(chan int, waiterCount)
	failed := make(chan error, waiterCount)

	for i := 0; i < waiterCount; i++ {
		contexts[i], cancels[i] = context.WithCancel(context.Background())
		go func(index int, ctx context.Context) {
			release, acquireErr := budget.AcquireTask(ctx)
			switch {
			case acquireErr == nil:
				acquired <- release
			case errors.Is(acquireErr, context.Canceled):
				canceled <- index
			default:
				failed <- fmt.Errorf("waiter %d AcquireTask() error = %w", index, acquireErr)
			}
		}(i, contexts[i])

		deadline := time.Now().Add(5 * time.Second)
		for {
			budget.taskMu.Lock()
			queued := budget.taskWaiters
			budget.taskMu.Unlock()
			if queued == i+1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("queued waiters after enqueue %d = %d, want %d", i+1, queued, i+1)
			}
			runtime.Gosched()
		}
	}
	defer func() {
		for _, cancel := range cancels {
			cancel()
		}
	}()

	budget.taskMu.Lock()
	originalOrder := append([]*taskWaiter(nil), budget.taskQueue...)
	budget.taskMu.Unlock()

	held()
	for i := 0; i < 64; i++ {
		select {
		case release := <-acquired:
			release()
		case err := <-failed:
			t.Fatal(err)
		case <-time.After(5 * time.Second):
			t.Fatalf("FIFO waiter %d did not receive its slot", i+1)
		}
	}

	budget.taskMu.Lock()
	head, queued, queueLen := budget.taskQueueHead, budget.taskWaiters, len(budget.taskQueue)
	compacted := head == 0 && queued == 65 && queueLen == 65
	budget.taskMu.Unlock()
	if !compacted {
		t.Fatalf("queue before cancellation = head:%d waiters:%d len:%d, want 0,65,65", head, queued, queueLen)
	}

	// Cancel the first remaining waiter and a later middle waiter.
	for _, index := range []int{65, 80} {
		cancels[index]()
		select {
		case got := <-canceled:
			if got != index {
				t.Fatalf("canceled waiter index = %d, want %d", got, index)
			}
		case err := <-failed:
			t.Fatal(err)
		case <-time.After(5 * time.Second):
			t.Fatalf("canceled waiter %d did not leave the queue", index)
		}
	}

	budget.taskMu.Lock()
	head = budget.taskQueueHead
	queued = budget.taskWaiters
	queueLen = len(budget.taskQueue)
	orderPreserved := head == 0 && queueLen == 63
	if orderPreserved {
		position := 0
		for index := 66; index < waiterCount; index++ {
			if index == 80 {
				continue
			}
			if budget.taskQueue[position] != originalOrder[index] {
				orderPreserved = false
				break
			}
			position++
		}
	}
	budget.taskMu.Unlock()
	if queued != 63 || !orderPreserved {
		t.Fatalf("queue after post-compaction cancellations = head:%d waiters:%d len:%d orderPreserved:%t, want 0,63,63,true",
			head, queued, queueLen, orderPreserved)
	}

	// The currently granted waiter owns the slot; releasing it must hand off
	// to every remaining waiter in their original FIFO order.
	select {
	case release := <-acquired:
		release()
	case err := <-failed:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("waiter holding the slot after compaction did not acquire")
	}
	for i := 0; i < 63; i++ {
		select {
		case release := <-acquired:
			release()
		case err := <-failed:
			t.Fatal(err)
		case <-time.After(5 * time.Second):
			t.Fatalf("remaining FIFO waiter %d did not receive its slot", i+1)
		}
	}

	budget.taskMu.Lock()
	head = budget.taskQueueHead
	queued = budget.taskWaiters
	queueLen = len(budget.taskQueue)
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if head != 0 || queued != 0 || queueLen != 0 || active != 0 {
		t.Fatalf("final task state = head:%d waiters:%d queue:%d active:%d, want 0,0,0,0",
			head, queued, queueLen, active)
	}
}

// Appending to a full queue with a consumed prefix must compact before growth.
func TestBudgetAcquireTaskQueueCompactsBeforeEnqueueAtCapacity(t *testing.T) {
	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	held, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("initial AcquireTask() error = %v", err)
	}
	defer held()

	type acquireResult struct {
		release func()
		err     error
	}
	results := make(chan acquireResult, 3)
	startWaiter := func() {
		go func() {
			release, acquireErr := budget.AcquireTask(context.Background())
			results <- acquireResult{release: release, err: acquireErr}
		}()
	}
	waitForWaiters := func(want int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			budget.taskMu.Lock()
			queued := budget.taskWaiters
			budget.taskMu.Unlock()
			if queued == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("queued waiters = %d, want %d", queued, want)
			}
			runtime.Gosched()
		}
	}

	startWaiter()
	waitForWaiters(1)
	startWaiter()
	waitForWaiters(2)

	budget.taskMu.Lock()
	if len(budget.taskQueue) != cap(budget.taskQueue) || cap(budget.taskQueue) != 2 {
		length, capacity := len(budget.taskQueue), cap(budget.taskQueue)
		budget.taskMu.Unlock()
		t.Fatalf("initial queue len/cap = %d/%d, want 2/2", length, capacity)
	}
	secondWaiter := budget.taskQueue[1]
	budget.taskMu.Unlock()

	held()
	var first acquireResult
	select {
	case first = <-results:
		if first.err != nil || first.release == nil {
			t.Fatalf("first waiter AcquireTask() = (release:%t, err:%v), want release and nil error", first.release != nil, first.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first waiter did not receive the released slot")
	}

	budget.taskMu.Lock()
	head := budget.taskQueueHead
	length, capacity := len(budget.taskQueue), cap(budget.taskQueue)
	budget.taskMu.Unlock()
	if head != 1 || length != 2 || length != capacity {
		t.Fatalf("queue before enqueue = head:%d len:%d cap:%d, want 1,2,2", head, length, capacity)
	}

	startWaiter()
	waitForWaiters(2)

	budget.taskMu.Lock()
	head = budget.taskQueueHead
	length, capacity = len(budget.taskQueue), cap(budget.taskQueue)
	orderPreserved := length == 2 &&
		budget.taskQueue[0] == secondWaiter &&
		budget.taskQueue[1] != nil
	backingTailCleared := true
	for _, waiter := range budget.taskQueue[:capacity][length:] {
		if waiter != nil {
			backingTailCleared = false
			break
		}
	}
	budget.taskMu.Unlock()
	if head != 0 || length != 2 || capacity != 2 || !orderPreserved || !backingTailCleared {
		t.Fatalf("queue after enqueue compaction = head:%d len:%d cap:%d orderPreserved:%t backingTailCleared:%t, want 0,2,2,true,true",
			head, length, capacity, orderPreserved, backingTailCleared)
	}

	first.release()
	for i := 0; i < 2; i++ {
		select {
		case got := <-results:
			if got.err != nil || got.release == nil {
				t.Fatalf("remaining waiter %d AcquireTask() = (release:%t, err:%v), want release and nil error",
					i+1, got.release != nil, got.err)
			}
			got.release()
		case <-time.After(5 * time.Second):
			t.Fatalf("remaining waiter %d did not receive its slot", i+1)
		}
	}

	budget.taskMu.Lock()
	head = budget.taskQueueHead
	waiters := budget.taskWaiters
	length = len(budget.taskQueue)
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if head != 0 || waiters != 0 || length != 0 || active != 0 {
		t.Fatalf("final task state = head:%d waiters:%d len:%d active:%d, want 0,0,0,0",
			head, waiters, length, active)
	}
}

// Removing a queued waiter can cross the compaction threshold even when
// the preceding grant did not; the surviving waiters must retain FIFO order.
func TestBudgetAcquireTaskCancellationTriggersQueueCompactionPreservesFIFO(t *testing.T) {
	const waiterCount = 129

	budget := NewBudget(Limits{MaxConcurrentTasks: 1})
	held, err := budget.AcquireTask(context.Background())
	if err != nil {
		t.Fatalf("initial AcquireTask() error = %v", err)
	}
	defer held()

	contexts := make([]context.Context, waiterCount)
	cancels := make([]context.CancelFunc, waiterCount)
	type acquiredTask struct {
		index   int
		release func()
	}
	acquired := make(chan acquiredTask, waiterCount)
	canceled := make(chan int, waiterCount)
	failed := make(chan error, waiterCount)

	for i := 0; i < waiterCount; i++ {
		contexts[i], cancels[i] = context.WithCancel(context.Background())
		go func(index int, ctx context.Context) {
			release, acquireErr := budget.AcquireTask(ctx)
			switch {
			case acquireErr == nil:
				acquired <- acquiredTask{index: index, release: release}
			case errors.Is(acquireErr, context.Canceled):
				canceled <- index
			default:
				failed <- fmt.Errorf("waiter %d AcquireTask() error = %w", index, acquireErr)
			}
		}(i, contexts[i])

		deadline := time.Now().Add(5 * time.Second)
		for {
			budget.taskMu.Lock()
			queued := budget.taskWaiters
			budget.taskMu.Unlock()
			if queued == i+1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("queued waiters after enqueue %d = %d, want %d", i+1, queued, i+1)
			}
			runtime.Gosched()
		}
	}
	defer func() {
		for _, cancel := range cancels {
			cancel()
		}
	}()

	budget.taskMu.Lock()
	originalOrder := append([]*taskWaiter(nil), budget.taskQueue...)
	originalCapacity := cap(budget.taskQueue)
	budget.taskMu.Unlock()

	held()
	for i := 0; i < 63; i++ {
		select {
		case got := <-acquired:
			if got.index != i {
				t.Fatalf("granted waiter index = %d, want FIFO index %d", got.index, i)
			}
			got.release()
		case err := <-failed:
			t.Fatal(err)
		case <-time.After(5 * time.Second):
			t.Fatalf("FIFO waiter %d did not receive its slot", i+1)
		}
	}

	budget.taskMu.Lock()
	head, queued, queueLen := budget.taskQueueHead, budget.taskWaiters, len(budget.taskQueue)
	capacity := cap(budget.taskQueue)
	budget.taskMu.Unlock()
	if head != 64 || queued != 65 || queueLen != 129 || capacity != originalCapacity {
		t.Fatalf("queue before cancellation = head:%d waiters:%d len:%d cap:%d, want 64,65,129,%d",
			head, queued, queueLen, capacity, originalCapacity)
	}

	// Removing one entry reduces the backing slice length to 128, making
	// head*2 >= len true; removeTaskWaiterLocked must compact immediately.
	cancels[80]()
	select {
	case got := <-canceled:
		if got != 80 {
			t.Fatalf("canceled waiter index = %d, want 80", got)
		}
	case err := <-failed:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("canceled waiter 80 did not leave the queue")
	}

	budget.taskMu.Lock()
	head, queued, queueLen = budget.taskQueueHead, budget.taskWaiters, len(budget.taskQueue)
	capacity = cap(budget.taskQueue)
	backingTailCleared := true
	for _, waiter := range budget.taskQueue[:capacity][queueLen:] {
		if waiter != nil {
			backingTailCleared = false
			break
		}
	}
	orderPreserved := queueLen == 64
	if orderPreserved {
		position := 0
		for index := 64; index < waiterCount; index++ {
			if index == 80 {
				continue
			}
			if budget.taskQueue[position] != originalOrder[index] {
				orderPreserved = false
				break
			}
			position++
		}
	}
	budget.taskMu.Unlock()
	if head != 0 || queued != 64 || queueLen != 64 || capacity != originalCapacity || !orderPreserved || !backingTailCleared {
		t.Fatalf("queue after cancellation compaction = head:%d waiters:%d len:%d cap:%d orderPreserved:%t backingTailCleared:%t, want 0,64,64,%d,true,true",
			head, queued, queueLen, capacity, orderPreserved, backingTailCleared, originalCapacity)
	}

	// Waiter 63 currently owns the slot; then all remaining waiters must drain
	// in FIFO order without leaking the active slot or queue entries.
	for i := 0; i < 65; i++ {
		select {
		case got := <-acquired:
			wantIndex := i + 63
			if wantIndex >= 80 {
				wantIndex++
			}
			if got.index != wantIndex {
				t.Fatalf("granted waiter index = %d, want FIFO index %d", got.index, wantIndex)
			}
			got.release()
		case err := <-failed:
			t.Fatal(err)
		case <-time.After(5 * time.Second):
			t.Fatalf("remaining FIFO waiter %d did not receive its slot", i+1)
		}
	}

	budget.taskMu.Lock()
	head, queued, queueLen = budget.taskQueueHead, budget.taskWaiters, len(budget.taskQueue)
	active := budget.activeTasks
	budget.taskMu.Unlock()
	if head != 0 || queued != 0 || queueLen != 0 || active != 0 {
		t.Fatalf("final task state = head:%d waiters:%d queue:%d active:%d, want 0,0,0,0",
			head, queued, queueLen, active)
	}
}
