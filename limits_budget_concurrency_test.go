package pdf

import (
	"sync"
	"testing"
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
