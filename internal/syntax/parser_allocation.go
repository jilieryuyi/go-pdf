package syntax

import (
	"context"
	"fmt"
	"sync"
)

// parserAllocationUnits is a deterministic weighted accounting unit. It is
// deliberately not a measurement of Go heap bytes.
type parserAllocationUnits uint64

const (
	parserPAUByte       parserAllocationUnits = 1
	parserPAUTokenSlot  parserAllocationUnits = 64
	parserPAUArraySlot  parserAllocationUnits = 32
	parserPAUObjectNode parserAllocationUnits = 32
	parserPAUMapHeader  parserAllocationUnits = 64
	parserPAUMapEntry   parserAllocationUnits = 96
)

// parserAllocationAdmission must perform a non-blocking reservation. Resolver
// invokes it while source-window or decoded-payload leases may be held.
type parserAllocationAdmission func(parserAllocationUnits) (release func(), err error)

// parserAllocationLease owns all incremental reservations for one parse
// and, after a successful Resolver parse, the retained object's cache lifetime.
type parserAllocationLease struct {
	admit parserAllocationAdmission

	mu       sync.Mutex
	releases []func()
	released bool
	firstPanic any
	once     sync.Once
}

func newParserAllocationLease(admit parserAllocationAdmission) *parserAllocationLease {
	return &parserAllocationLease{admit: admit}
}

// acquire reserves units before the corresponding allocation. If admission
// fails or panics, all earlier reservations owned by this lease are rolled
// back. A callback returning both a release function and an error is rolled
// back immediately.
func (l *parserAllocationLease) acquire(ctx context.Context, units parserAllocationUnits) error {
	_, err := l.acquireTemporary(ctx, units)
	return err
}

// acquireTemporary admits one reservation and returns an idempotent release
// handle. The lease also owns that handle, so Release remains a safe fallback;
// callers may release temporary capacity early after replacing its allocation.
func (l *parserAllocationLease) acquireTemporary(ctx context.Context, units parserAllocationUnits) (release func(), err error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	if units == 0 {
		return func() {}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if l == nil || l.admit == nil {
		return func() {}, nil
	}

	l.mu.Lock()
	if l.released {
		l.mu.Unlock()
		return nil, fmt.Errorf("parser allocation lease already released")
	}
	l.mu.Unlock()

	var pendingRelease func()
	defer func() {
		if recovered := recover(); recovered != nil {
			// Admission has succeeded before the reservation is appended to
			// the lease. If a caller Context panics in that interval, return
			// this pending reservation as well as all earlier lease entries.
			if pendingRelease != nil {
				func() {
					defer func() { _ = recover() }()
					pendingRelease()
				}()
			}
			// Preserve the original failure while still attempting every
			// previously acquired release callback.
			func() {
				defer func() { _ = recover() }()
				l.Release()
			}()
			panic(recovered)
		}
	}()

	admittedRelease, err := l.admit(units)
	if err != nil {
		if admittedRelease != nil {
			if recovered := invokeParserAllocationRelease(admittedRelease); recovered != nil {
				// The partially admitted reservation's rollback panic is the
				// primary failure. Still settle earlier lease reservations, but
				// do not let one of their cleanup panics replace it.
				func() {
					defer func() { _ = recover() }()
					l.Release()
				}()
				panic(recovered)
			}
		}
		l.Release()
		return nil, err
	}
	if admittedRelease == nil {
		l.Release()
		return nil, fmt.Errorf("parser allocation admission returned no release function")
	}

	var once sync.Once
	release = func() {
		once.Do(func() {
			// Temporary capacity may be returned while a higher-level resource
			// (for example a decoded object-stream payload) is still in use.
			// Record a release callback panic here and report it from the owning
			// lease's final Release, after all enclosing cleanup scopes have had
			// a chance to release their resources.
			defer func() {
				if recovered := recover(); recovered != nil {
					l.mu.Lock()
					if l.firstPanic == nil {
						l.firstPanic = recovered
					}
					l.mu.Unlock()
				}
			}()
			admittedRelease()
		})
	}
	pendingRelease = release
	if err := ctx.Err(); err != nil {
		defer l.Release()
		release()
		return nil, err
	}

	l.mu.Lock()
	if l.released {
		l.mu.Unlock()
		// The owning lease has already completed its final Release, so this
		// reservation was never registered with it. Return it directly rather
		// than through the temporary handle, which defers callback panics to a
		// finalizer that has already run.
		pendingRelease = nil
		admittedRelease()
		return nil, fmt.Errorf("parser allocation lease released during admission")
	}
	l.releases = append(l.releases, release)
	l.mu.Unlock()
	pendingRelease = nil
	return release, nil
}

// Release returns all acquired reservations exactly once. It is safe to call
// from multiple cleanup paths.
func (l *parserAllocationLease) Release() {
	if l == nil {
		return
	}
	l.once.Do(func() {
		l.mu.Lock()
		l.released = true
		releases := l.releases
		l.releases = nil
		l.mu.Unlock()
		for i := len(releases) - 1; i >= 0; i-- {
			if recovered := invokeParserAllocationRelease(releases[i]); recovered != nil {
				l.mu.Lock()
				if l.firstPanic == nil {
					l.firstPanic = recovered
				}
				l.mu.Unlock()
			}
		}
		l.mu.Lock()
		firstPanic := l.firstPanic
		l.mu.Unlock()
		if firstPanic != nil {
			panic(firstPanic)
		}
	})
}

// invokeParserAllocationRelease isolates one callback so a panic cannot
// prevent the remaining reservations from being returned.
func invokeParserAllocationRelease(release func()) (recovered any) {
	defer func() {
		recovered = recover()
	}()
	release()
	return nil
}

func addParserAllocationUnits(a, b parserAllocationUnits) (parserAllocationUnits, error) {
	if uint64(a) > ^uint64(0)-uint64(b) {
		return 0, ErrResourceLimit
	}
	return a + b, nil
}

func multiplyParserAllocationUnits(count, weight parserAllocationUnits) (parserAllocationUnits, error) {
	if count != 0 && uint64(weight) > ^uint64(0)/uint64(count) {
		return 0, ErrResourceLimit
	}
	return count * weight, nil
}

// nextParserAllocationCapacity plans a bounded geometric slice growth without
// allocating. The caller must reserve the returned capacity before make/copy
// and keep the old capacity charged until the replacement is installed.
func nextParserAllocationCapacity(current, required, maximum int) (int, error) {
	if current < 0 || required < 0 || maximum < 0 || current > maximum || required > maximum {
		return 0, ErrResourceLimit
	}
	if required <= current {
		return current, nil
	}
	next := current
	if next == 0 {
		next = 1
	}
	for next < required {
		if next > maximum/2 {
			next = maximum
		} else {
			next *= 2
		}
		if next == 0 {
			return 0, ErrResourceLimit
		}
	}
	return next, nil
}

// parserAllocationGrowthPeakUnits charges both backing stores while a
// replacement is allocated and populated. The old charge can be released only
// after the caller has installed the replacement and dropped the old slice.
func parserAllocationGrowthPeakUnits(oldCapacity, newCapacity int, weight parserAllocationUnits) (parserAllocationUnits, error) {
	if oldCapacity < 0 || newCapacity < oldCapacity {
		return 0, ErrResourceLimit
	}
	oldUnits, err := parserAllocationUnitsForCapacity(oldCapacity, weight)
	if err != nil {
		return 0, err
	}
	newUnits, err := parserAllocationUnitsForCapacity(newCapacity, weight)
	if err != nil {
		return 0, err
	}
	return addParserAllocationUnits(oldUnits, newUnits)
}

func parserAllocationUnitsForCapacity(capacity int, weight parserAllocationUnits) (parserAllocationUnits, error) {
	if capacity < 0 {
		return 0, ErrResourceLimit
	}
	return multiplyParserAllocationUnits(parserAllocationUnits(capacity), weight)
}
