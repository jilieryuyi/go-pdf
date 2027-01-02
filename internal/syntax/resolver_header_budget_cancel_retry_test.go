package syntax

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestObjectStreamHeaderBudgetCancellationCanRetryAfterCompetingLeaseRelease(t *testing.T) {
	const decodedLimit = int64(4096)
	headerLimit := objectStreamHeaderReservationSize(1)
	makeStream := func(objectNumber int) Stream {
		data := []byte("1 0 null")
		return Stream{
			Dictionary: Dictionary{
				"Type": Name("ObjStm"),
				"N": Number(1),
				"First": Number(4),
			},
			Data: data,
		}
	}

	var externalReserves atomic.Int32
	var externalReleases atomic.Int32
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes: decodedLimit,
		MaxConcurrentDecodedObjectStreamBytes: decodedLimit * 2,
		MaxConcurrentObjectStreamHeaderBytes: headerLimit,
		ReserveDecodedBytes: func(int64) (func(), error) {
			externalReserves.Add(1)
			return func() { externalReleases.Add(1) }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	keyA := Reference{ObjectNumber: 101}
	keyB := Reference{ObjectNumber: 102}
	decodedA, callA, releaseA, err := resolver.acquireDecodedObjectStream(context.Background(), keyA, makeStream(1))
	if err != nil {
		t.Fatalf("acquire first decoded stream: %v", err)
	}
	decodedB, callB, releaseB, err := resolver.acquireDecodedObjectStream(context.Background(), keyB, makeStream(2))
	if err != nil {
		releaseA()
		t.Fatalf("acquire competing decoded stream: %v", err)
	}
	defer releaseA()
	defer releaseB()

	headerA, err := resolver.acquireObjectStreamHeader(context.Background(), callA, makeStream(1), decodedA, resolver.objectStreamOptions())
	if err != nil {
		t.Fatalf("build first header: %v", err)
	}
	if headerA == nil {
		t.Fatal("first header is nil")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type headerResult struct {
		header *objectStreamHeader
		err error
	}
	result := make(chan headerResult, 1)
	go func() {
		header, acquireErr := resolver.acquireObjectStreamHeader(ctx, callB, makeStream(2), decodedB, resolver.objectStreamOptions())
		result <- headerResult{header: header, err: acquireErr}
	}()

	deadline := time.Now().Add(3 * time.Second)
	queued := false
	for time.Now().Before(deadline) {
		resolver.objectStreamHeaderBudget.mu.Lock()
		queued = len(resolver.objectStreamHeaderBudget.waiters) == 1
		resolver.objectStreamHeaderBudget.mu.Unlock()
		if queued {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !queued {
		cancel()
		<-result
		t.Fatal("second header reservation did not queue behind the first stream")
	}

	cancel()
	select {
	case got := <-result:
		if got.header != nil || !errors.Is(got.err, context.Canceled) {
			t.Fatalf("canceled header acquire = (%p, %v), want nil and context.Canceled", got.header, got.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceled header reservation did not return")
	}

	callB.headerMu.Lock()
	cachedHeader := callB.header
	cachedErr := callB.headerErr
	building := callB.headerBuilding
	callB.headerMu.Unlock()
	if cachedHeader != nil || cachedErr != nil || building != nil {
		t.Fatalf("canceled header state = header %p, error %v, building %p; want all empty", cachedHeader, cachedErr, building)
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	waiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != headerLimit || waiters != 0 {
		t.Fatalf("header budget after cancellation = used %d, waiters %d; want %d, 0", used, waiters, headerLimit)
	}

	releaseA()
	headerB, err := resolver.acquireObjectStreamHeader(context.Background(), callB, makeStream(2), decodedB, resolver.objectStreamOptions())
	if err != nil {
		t.Fatalf("retry header after competing lease release: %v", err)
	}
	if headerB == nil || len(headerB.numbers) != 1 || headerB.numbers[0] != 1 {
		t.Fatalf("retried header = %#v, want one indexed member 1", headerB)
	}

	releaseB()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if decodedUsed != 0 || headerUsed != 0 || externalReserves.Load() != 2 || externalReleases.Load() != 2 {
		t.Fatalf("final budgets/reservations = decoded %d, header %d, external %d/%d; want 0, 0, 2/2",
			decodedUsed, headerUsed, externalReserves.Load(), externalReleases.Load())
	}
}
