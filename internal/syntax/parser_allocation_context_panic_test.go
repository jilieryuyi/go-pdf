package syntax

import (
	"context"
	"testing"
)

type panicAfterAllocationAdmissionContext struct {
	context.Context
	calls int
}

func (c *panicAfterAllocationAdmissionContext) Err() error {
	c.calls++
	if c.calls == 2 {
		panic("context panic after parser allocation admission")
	}
	return nil
}

func TestParserAllocationLeaseReleasesAdmissionWhenContextErrPanics(t *testing.T) {
	releases := 0
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		return func() { releases++ }, nil
	})
	if err := lease.acquire(context.Background(), 1); err != nil {
		t.Fatalf("seed parser allocation reservation: %v", err)
	}

	ctx := &panicAfterAllocationAdmissionContext{Context: context.Background()}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _ = lease.acquireTemporary(ctx, 2)
	}()
	if recovered != "context panic after parser allocation admission" {
		t.Fatalf("admission panic = %v, want injected Context.Err panic", recovered)
	}
	if releases != 2 {
		t.Fatalf("released reservations after Context.Err panic = %d, want both prior and pending reservations", releases)
	}

	lease.Release()
	if releases != 2 {
		t.Fatalf("release count after repeated cleanup = %d, want 2", releases)
	}
}

// TestParserAllocationLeaseContextPanicSettlesEveryReservationAfterReleasePanics
// verifies that both the pending reservation and all previously registered
// reservations are attempted when their callbacks panic during Context cleanup.
func TestParserAllocationLeaseContextPanicSettlesEveryReservationAfterReleasePanics(t *testing.T) {
	var admissions int
	var released []int
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		admissions++
		id := admissions
		return func() {
			released = append(released, id)
			if id == 2 {
				panic("registered reservation release panic")
			}
			if id == 3 {
				panic("pending reservation release panic")
			}
		}, nil
	})

	if err := lease.acquire(context.Background(), 1); err != nil {
		t.Fatalf("first parser allocation reservation: %v", err)
	}
	if err := lease.acquire(context.Background(), 1); err != nil {
		t.Fatalf("second parser allocation reservation: %v", err)
	}

	ctx := &panicAfterAllocationAdmissionContext{Context: context.Background()}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_ = lease.acquire(ctx, 1)
	}()
	if recovered != "context panic after parser allocation admission" {
		t.Fatalf("admission panic = %v, want injected Context.Err panic", recovered)
	}
	if len(released) != 3 || released[0] != 3 || released[1] != 2 || released[2] != 1 {
		t.Fatalf("reservation release order = %v, want [3 2 1] despite callback panics", released)
	}

	lease.Release()
	if len(released) != 3 || released[0] != 3 || released[1] != 2 || released[2] != 1 {
		t.Fatalf("reservation releases after repeated cleanup = %v, want [3 2 1]", released)
	}
}
