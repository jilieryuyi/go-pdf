package syntax

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"
)

func TestParserAllocationUnitArithmetic(t *testing.T) {
	if got, err := addParserAllocationUnits(7, 9); err != nil || got != 16 {
		t.Fatalf("addParserAllocationUnits() = (%d, %v), want (16, nil)", got, err)
	}
	if _, err := addParserAllocationUnits(parserAllocationUnits(math.MaxUint64), 1); !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("overflowing addition error = %v, want ErrResourceLimit", err)
	}
	if got, err := multiplyParserAllocationUnits(7, 9); err != nil || got != 63 {
		t.Fatalf("multiplyParserAllocationUnits() = (%d, %v), want (63, nil)", got, err)
	}
	if _, err := multiplyParserAllocationUnits(parserAllocationUnits(math.MaxUint64), 2); !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("overflowing multiplication error = %v, want ErrResourceLimit", err)
	}
	if got, err := parserAllocationUnitsForCapacity(12, parserPAUTokenSlot); err != nil || got != 12*parserPAUTokenSlot {
		t.Fatalf("capacity charge = (%d, %v)", got, err)
	}
	if _, err := parserAllocationUnitsForCapacity(-1, parserPAUByte); !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("negative capacity error = %v, want ErrResourceLimit", err)
	}
}

func TestParserAllocationLeaseReleasesInReverseOrderOnce(t *testing.T) {
	var got []int
	next := 0
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		next++
		n := next
		return func() { got = append(got, n) }, nil
	})
	if err := lease.acquire(context.Background(), 10); err != nil {
		t.Fatal(err)
	}
	if err := lease.acquire(context.Background(), 20); err != nil {
		t.Fatal(err)
	}
	lease.Release()
	lease.Release()
	if want := []int{2, 1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("release order = %v, want %v", got, want)
	}
	if err := lease.acquire(context.Background(), 1); err == nil {
		t.Fatal("acquire after release unexpectedly succeeded")
	}
}

func TestParserAllocationLeaseRollsBackReleaseAndError(t *testing.T) {
	var releases int
	wantErr := errors.New("admission rejected")
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		return func() { releases++ }, wantErr
	})
	if err := lease.acquire(context.Background(), 1); !errors.Is(err, wantErr) {
		t.Fatalf("acquire error = %v, want %v", err, wantErr)
	}
	lease.Release()
	if releases != 1 {
		t.Fatalf("release count = %d, want 1", releases)
	}
}

func TestParserAllocationLeaseRollsBackEarlierReservationsOnFailure(t *testing.T) {
	var releases int
	calls := 0
	wantErr := errors.New("second admission rejected")
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		calls++
		if calls == 2 {
			return nil, wantErr
		}
		return func() { releases++ }, nil
	})
	if err := lease.acquire(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if err := lease.acquire(context.Background(), 2); !errors.Is(err, wantErr) {
		t.Fatalf("second acquire error = %v, want %v", err, wantErr)
	}
	if releases != 1 {
		t.Fatalf("rollback release count = %d, want 1", releases)
	}
	lease.Release()
	if releases != 1 {
		t.Fatalf("release count after repeated cleanup = %d, want 1", releases)
	}
}

func TestParserAllocationLeaseRollsBackOnAdmissionPanic(t *testing.T) {
	var releases int
	calls := 0
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		calls++
		if calls == 2 {
			panic("admission panic")
		}
		return func() { releases++ }, nil
	})
	if err := lease.acquire(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if recovered := recover(); recovered != "admission panic" {
				t.Fatalf("panic = %v, want admission panic", recovered)
			}
		}()
		_ = lease.acquire(context.Background(), 2)
	}()
	if releases != 1 {
		t.Fatalf("rollback release count after panic = %d, want 1", releases)
	}
	lease.Release()
	if releases != 1 {
		t.Fatalf("release count after repeated cleanup = %d, want 1", releases)
	}
}

func TestParserAllocationLeaseObservesCancellationBeforeAdmission(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		calls++
		return func() {}, nil
	})
	if err := lease.acquire(ctx, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("acquire error = %v, want context.Canceled", err)
	}
	if calls != 0 {
		t.Fatalf("admission calls = %d, want 0", calls)
	}
}
