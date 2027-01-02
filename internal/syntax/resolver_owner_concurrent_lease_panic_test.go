package syntax

import (
	"sync"
	"testing"
)

func TestParserAllocationOwnerConcurrentSameLeaseReleasePanicIsOneShot(t *testing.T) {
	var mu sync.Mutex
	releases := 0
	owner := newParserAllocationOwner(func() {
		mu.Lock()
		releases++
		mu.Unlock()
		panic("shared parser allocation release panic")
	})

	handle, ok := owner.lease()
	if !ok {
		t.Fatal("lease: retain failed")
	}
	owner.releaseReference()

	const callers = 32
	start := make(chan struct{})
	panicResults := make(chan any, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			func() {
				defer func() {
					panicResults <- recover()
				}()
				handle()
			}()
		}()
	}

	close(start)
	wg.Wait()
	close(panicResults)

	panicCount := 0
	for recovered := range panicResults {
		if recovered == nil {
			continue
		}
		panicCount++
		if recovered != "shared parser allocation release panic" {
			t.Errorf("concurrent lease release panic = %v, want shared parser allocation release panic", recovered)
		}
	}
	if panicCount != 1 {
		t.Fatalf("concurrent calls to one lease observed %d panics, want exactly one", panicCount)
	}

	// sync.Once must remain consumed after the panicking callback, including
	// when the same release handle is invoked again after all callers return.
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				t.Errorf("repeated release panic = %v, want nil", recovered)
			}
		}()
		handle()
	}()

	mu.Lock()
	defer mu.Unlock()
	if releases != 1 {
		t.Fatalf("underlying parser release callbacks = %d, want exactly 1", releases)
	}
}
