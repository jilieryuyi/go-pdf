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

type Budget struct {
	limits       Limits
	mu           sync.Mutex
	used         map[string]int64
	taskMu       sync.Mutex
	activeTasks  int
	taskWaiters  int
	taskChanged  chan struct{}
}

func NewBudget(limits Limits) *Budget {
	normalized := limits.normalized()
	return &Budget{
		limits:      normalized,
		used:        make(map[string]int64),
		taskChanged: make(chan struct{}),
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

	queued := false
	for {
		if err := ctx.Err(); err != nil {
			if queued {
				b.taskMu.Lock()
				b.taskWaiters--
				b.taskMu.Unlock()
			}
			return nil, err
		}

		b.taskMu.Lock()
		if err := ctx.Err(); err != nil {
			if queued {
				b.taskWaiters--
			}
			b.taskMu.Unlock()
			return nil, err
		}
		if b.activeTasks < b.limits.MaxConcurrentTasks {
			if queued {
				b.taskWaiters--
			}
			b.activeTasks++
			b.taskMu.Unlock()

			// Do not hand out a slot if cancellation raced with admission.
			if err := ctx.Err(); err != nil {
				b.releaseTask()
				return nil, err
			}
			var once sync.Once
			return func() {
				once.Do(b.releaseTask)
			}, nil
		}
		if !queued {
			if b.taskWaiters >= maxQueuedTasks {
				b.taskMu.Unlock()
				return nil, &Error{
					Code: ErrResourceLimit, Stage: "budget", Op: "AcquireTask",
					Offset: -1, Object: -1, Page: -1,
					Err: fmt.Errorf("queued task limit exceeded: limit %d", maxQueuedTasks),
				}
			}
			b.taskWaiters++
			queued = true
		}
		changed := b.taskChanged
		b.taskMu.Unlock()

		select {
		case <-ctx.Done():
			b.taskMu.Lock()
			b.taskWaiters--
			b.taskMu.Unlock()
			return nil, ctx.Err()
		case <-changed:
		}
	}
}
func (b *Budget) releaseTask() {
	b.taskMu.Lock()
	b.activeTasks--
	close(b.taskChanged)
	b.taskChanged = make(chan struct{})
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
	if n < 0 { return wrapError(ErrInvalidInput, "budget", "reserve", fmt.Errorf("negative reservation")) }
	b.mu.Lock()
	defer b.mu.Unlock()
	limit := b.limit(kind)
	if limit == 0 { return wrapError(ErrInvalidInput, "budget", "reserve", fmt.Errorf("unknown resource %q", kind)) }
	if n > limit-b.used[kind] {
		return &Error{Code: ErrResourceLimit, Stage: "budget", Op: "reserve", Offset: -1, Object: -1, Page: -1, Err: fmt.Errorf("%s budget exceeded: requested %d, used %d, limit %d", kind, n, b.used[kind], limit)}
	}
	b.used[kind] += n
	return nil
}


 
// ReserveLease reserves n units of a resource and returns an idempotent
// release function. It is intended for resources whose lifetime is scoped to
// an operation, such as temporary buffers or retained cache entries.
// Cumulative counters should continue to use Reserve without a lease.
func (b *Budget) ReserveLease(kind string, n int64) (func(), error) {
	if err := b.Reserve(kind, n); err != nil {
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			b.Release(kind, n)
		})
	}, nil
}

func (b *Budget) Release(kind string, n int64) {
	if n <= 0 { return }
	b.mu.Lock()
	defer b.mu.Unlock()
	if n >= b.used[kind] { b.used[kind] = 0 } else { b.used[kind] -= n }
}

func (b *Budget) Used(kind string) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used[kind]
}

func (b *Budget) Limits() Limits { return b.limits }
