package pdf

import (
	"context"
	"fmt"
	"sync"
)

// Limits bounds work and memory-related resources for untrusted documents.
// Zero values are replaced by conservative defaults by DefaultLimits.
type Limits struct {
	MaxFileBytes       int64
	MaxReadBytes       int64
	MaxObjects         int64
	MaxDecodedBytes    int64
	MaxCachedBytes     int64
	MaxImagePixels     int64
	MaxRecursionDepth  int
	MaxTempBytes       int64
	MaxConcurrentTasks int
}

func DefaultLimits() Limits {
	return Limits{
		MaxFileBytes: 1 << 30, MaxReadBytes: 64 << 20, MaxObjects: 2_000_000,
		MaxDecodedBytes: 512 << 20, MaxCachedBytes: 128 << 20,
		MaxImagePixels: 100_000_000, MaxRecursionDepth: 128,
		MaxTempBytes: 4 << 30, MaxConcurrentTasks: 4,
	}
}

func (l Limits) normalized() Limits {
	d := DefaultLimits()
	if l.MaxFileBytes <= 0 { l.MaxFileBytes = d.MaxFileBytes }
	if l.MaxReadBytes <= 0 { l.MaxReadBytes = d.MaxReadBytes }
	if l.MaxObjects <= 0 { l.MaxObjects = d.MaxObjects }
	if l.MaxDecodedBytes <= 0 { l.MaxDecodedBytes = d.MaxDecodedBytes }
	if l.MaxCachedBytes <= 0 { l.MaxCachedBytes = d.MaxCachedBytes }
	if l.MaxImagePixels <= 0 { l.MaxImagePixels = d.MaxImagePixels }
	if l.MaxRecursionDepth <= 0 { l.MaxRecursionDepth = d.MaxRecursionDepth }
	if l.MaxTempBytes <= 0 { l.MaxTempBytes = d.MaxTempBytes }
	if l.MaxConcurrentTasks <= 0 { l.MaxConcurrentTasks = d.MaxConcurrentTasks }
	return l
}

// Budget tracks cumulative and currently-held resources safely across goroutines.
// maxQueuedTasks bounds goroutines waiting for a document-scoped task slot.
const maxQueuedTasks = 1024

type taskWaiter struct {
	ready   chan struct{}
	granted bool
}

type Budget struct {
	limits       Limits
	mu           sync.Mutex
	used         map[string]int64
	reserved     map[string]int64
	leased       map[string]int64
	taskMu       sync.Mutex
	activeTasks  int
	taskWaiters  int
	taskQueueHead int
	taskQueue    []*taskWaiter
}

func NewBudget(limits Limits) *Budget {
	normalized := limits.normalized()
	return &Budget{
		limits:      normalized,
		used:        make(map[string]int64),
		reserved:    make(map[string]int64),
		leased:      make(map[string]int64),
	}
}

// AcquireTask acquires one document-scoped concurrent-work slot.
// The returned release function is safe to call more than once. Waiting honors
// ctx cancellation; callers should defer the release function after success.
// At most maxQueuedTasks callers may wait for a slot at once.
func (b *Budget) AcquireTask(ctx context.Context) (func(), error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "budget", "AcquireTask", fmt.Errorf("nil context"))
	}

	var waiter *taskWaiter
	for {
		if err := ctx.Err(); err != nil {
			if waiter != nil {
				b.taskMu.Lock()
				granted := waiter.granted
				if !granted {
					b.removeTaskWaiterLocked(waiter)
				}
				b.taskMu.Unlock()
				if granted {
					b.releaseTask()
				}
			}
			return nil, err
		}

		b.taskMu.Lock()
		if waiter == nil && b.activeTasks < b.limits.MaxConcurrentTasks && b.taskWaiters == 0 {
			b.activeTasks++
			b.taskMu.Unlock()
			// Do not hand out a slot if cancellation raced with admission.
			// Context is caller-provided code and may panic; return the slot
			// before allowing that panic to escape.
			var postAdmissionErr error
			func() {
				defer func() {
					if recovered := recover(); recovered != nil {
						b.releaseTask()
						panic(recovered)
					}
				}()
				postAdmissionErr = ctx.Err()
			}()
			if postAdmissionErr != nil {
				b.releaseTask()
				return nil, postAdmissionErr
			}
			return taskReleaseFunc(b.releaseTask), nil
		}
		if waiter == nil {
			if b.taskWaiters >= maxQueuedTasks {
				// Never call caller-provided Context methods while holding taskMu:
				// they may panic or re-enter the budget.
				b.taskMu.Unlock()
				// Prefer cancellation over a queue-limit error if cancellation
				// raced with the initial context check.
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return nil, &Error{
					Code: ErrResourceLimit, Stage: "budget", Op: "AcquireTask",
					Offset: -1, Object: -1, Page: -1,
					Err: fmt.Errorf("queued task limit exceeded: limit %d", maxQueuedTasks),
				}
			}
			waiter = &taskWaiter{ready: make(chan struct{})}
			if b.taskQueueHead > 0 && len(b.taskQueue) == cap(b.taskQueue) {
				b.compactTaskQueueLocked()
			}
			b.taskQueue = append(b.taskQueue, waiter)
			b.taskWaiters++
		}
		b.taskMu.Unlock()

		// Caller-provided Context methods may panic after the waiter has
		// become visible. Roll back either its queued position or a grant
		// racing with that callback before propagating the panic.
		cleanupWaiter := func() {
			b.taskMu.Lock()
			granted := waiter.granted
			if !granted {
				b.removeTaskWaiterLocked(waiter)
			}
			b.taskMu.Unlock()
			if granted {
				b.releaseTask()
			}
		}
		var done <-chan struct{}
		func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					cleanupWaiter()
					panic(recovered)
				}
			}()
			done = ctx.Done()
		}()

		select {
		case <-done:
			cleanupWaiter()
			return nil, ctx.Err()
		case <-waiter.ready:
			err := func() (err error) {
				defer func() {
					if recovered := recover(); recovered != nil {
						b.releaseTask()
						panic(recovered)
					}
				}()
				if err := ctx.Err(); err != nil {
					b.releaseTask()
					return err
				}
				return nil
			}()
			if err != nil {
				return nil, err
			}
			return taskReleaseFunc(b.releaseTask), nil
		}
	}
}

func taskReleaseFunc(release func()) func() {
	var once sync.Once
	return func() {
		once.Do(release)
	}
}

// removeTaskWaiterLocked removes a waiter that has not yet received a slot.
func (b *Budget) removeTaskWaiterLocked(target *taskWaiter) {
	for i := b.taskQueueHead; i < len(b.taskQueue); i++ {
		if b.taskQueue[i] != target {
			continue
		}
		copy(b.taskQueue[i:], b.taskQueue[i+1:])
		b.taskQueue[len(b.taskQueue)-1] = nil
		b.taskQueue = b.taskQueue[:len(b.taskQueue)-1]
		b.taskWaiters--
		if b.taskWaiters == 0 {
			b.taskQueue = nil
			b.taskQueueHead = 0
		} else if b.taskQueueHead >= 64 && b.taskQueueHead*2 >= len(b.taskQueue) {
			b.compactTaskQueueLocked()
		}
		return
	}
}

func (b *Budget) compactTaskQueueLocked() {
	if b.taskQueueHead == 0 {
		return
	}
	remaining := copy(b.taskQueue, b.taskQueue[b.taskQueueHead:])
	for i := remaining; i < len(b.taskQueue); i++ {
		b.taskQueue[i] = nil
	}
	b.taskQueue = b.taskQueue[:remaining]
	b.taskQueueHead = 0
}

func (b *Budget) releaseTask() {
	b.taskMu.Lock()
	if b.taskWaiters != 0 {
		waiter := b.taskQueue[b.taskQueueHead]
		b.taskQueue[b.taskQueueHead] = nil
		b.taskQueueHead++
		b.taskWaiters--
		if b.taskWaiters == 0 {
			b.taskQueue = nil
			b.taskQueueHead = 0
		} else if b.taskQueueHead >= 64 && b.taskQueueHead*2 >= len(b.taskQueue) {
			b.compactTaskQueueLocked()
		}
		waiter.granted = true
		close(waiter.ready)
	} else {
		b.activeTasks--
	}
	b.taskMu.Unlock()
}

// ActiveTasks reports the number of currently acquired document task slots.
func (b *Budget) ActiveTasks() int {
	b.taskMu.Lock()
	defer b.taskMu.Unlock()
	return b.activeTasks
}

func (b *Budget) limit(kind string) int64 {
	switch kind {
	case "file_bytes": return b.limits.MaxFileBytes
	case "read_bytes": return b.limits.MaxReadBytes
	case "objects": return b.limits.MaxObjects
	case "decoded_bytes": return b.limits.MaxDecodedBytes
	case "cache_bytes": return b.limits.MaxCachedBytes
	case "image_pixels": return b.limits.MaxImagePixels
	case "temp_bytes": return b.limits.MaxTempBytes
	default: return 0
	}
}

// Reserve atomically accounts for n units. Call Release when a held resource is freed.
// Cumulative counters (for example objects) should not be released; use ReserveLease
// for operation-scoped resources such as read, decoded, cached, and temporary bytes.
func (b *Budget) Reserve(kind string, n int64) error {
	return b.reserve(kind, n, false)
}

func (b *Budget) reserve(kind string, n int64, lease bool) error {
	if n < 0 {
		return wrapError(ErrInvalidInput, "budget", "reserve", fmt.Errorf("negative reservation"))
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	limit := b.limit(kind)
	if limit == 0 {
		return wrapError(ErrInvalidInput, "budget", "reserve", fmt.Errorf("unknown resource %q", kind))
	}
	if n > limit-b.used[kind] {
		return &Error{
			Code: ErrResourceLimit, Stage: "budget", Op: "reserve",
			Offset: -1, Object: -1, Page: -1,
			Err: fmt.Errorf("%s budget exceeded: requested %d, used %d, limit %d", kind, n, b.used[kind], limit),
		}
	}
	b.used[kind] += n
	if lease {
		b.leased[kind] += n
	} else {
		b.reserved[kind] += n
	}
	return nil
}

// ReserveLease reserves n units of a resource and returns an idempotent
// release function. It is intended for resources whose lifetime is scoped to
// an operation, such as temporary buffers or retained cache entries.
// Its release function owns this reservation; Release only releases units
// acquired through Reserve. Cumulative counters should use Reserve without a lease.
func (b *Budget) ReserveLease(kind string, n int64) (func(), error) {
	if err := b.reserve(kind, n, true); err != nil {
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			b.releaseLease(kind, n)
		})
	}, nil
}

func (b *Budget) releaseLease(kind string, n int64) {
	if n <= 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if n >= b.leased[kind] {
		b.used[kind] -= b.leased[kind]
		b.leased[kind] = 0
	} else {
		b.used[kind] -= n
		b.leased[kind] -= n
	}
}

// Release releases units reserved through Reserve. Lease reservations must
// be released through the callback returned by ReserveLease.
func (b *Budget) Release(kind string, n int64) {
	if n <= 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if n >= b.reserved[kind] {
		b.used[kind] -= b.reserved[kind]
		b.reserved[kind] = 0
	} else {
		b.used[kind] -= n
		b.reserved[kind] -= n
	}
}

func (b *Budget) Used(kind string) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used[kind]
}

func (b *Budget) Limits() Limits { return b.limits }
