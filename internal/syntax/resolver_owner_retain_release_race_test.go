package syntax

import (
	"sync"
	"testing"
	"time"
)

func TestParserAllocationOwnerRejectsRetainDuringFinalReleasePanic(t *testing.T) {
	releaseEntered := make(chan struct{})
	allowRelease := make(chan struct{})
	var releaseMu sync.Mutex
	releaseCalls := 0
	owner := newParserAllocationOwner(func() {
		releaseMu.Lock()
		releaseCalls++
		releaseMu.Unlock()
		close(releaseEntered)
		<-allowRelease
		panic("final parser allocation release panic")
	})

	releaseDone := make(chan any, 1)
	go func() {
		defer func() {
			releaseDone <- recover()
		}()
		owner.releaseReference()
	}()

	select {
	case <-releaseEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("final release callback did not start")
	}

	const retainers = 32
	var wg sync.WaitGroup
	retainResults := make(chan bool, retainers)
	for i := 0; i < retainers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			retainResults <- owner.retain()
		}()
	}
	wg.Wait()
	close(retainResults)
	for retained := range retainResults {
		if retained {
			t.Fatal("retain succeeded while final release callback was in progress")
		}
	}

	close(allowRelease)
	select {
	case recovered := <-releaseDone:
		if recovered != "final parser allocation release panic" {
			t.Fatalf("final release panic = %v, want final parser allocation release panic", recovered)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("final release did not finish after callback was unblocked")
	}

	if owner.retain() {
		t.Fatal("retain succeeded after final release callback panicked")
	}
	releaseMu.Lock()
	defer releaseMu.Unlock()
	if releaseCalls != 1 {
		t.Fatalf("final release callback calls = %d, want 1", releaseCalls)
	}
}
