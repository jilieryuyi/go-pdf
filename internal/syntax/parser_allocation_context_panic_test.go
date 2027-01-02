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
