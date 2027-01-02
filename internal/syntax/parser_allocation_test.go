package syntax

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
)

func TestLexerTokenDecodedBuffersUseAllocationLease(t *testing.T) {
	for _, input := range []string{
		"/abcdefghijklmnopqrstuvwxyz0123456789",
		"(abcdefghijklmnopqrstuvwxyz0123456789)",
		"<6162636465666768696a6b6c6d6e6f707172737475767778797a3031323334353637>",
	} {
		t.Run(input[:1], func(t *testing.T) {
			var admitted []parserAllocationUnits
			var released int
			lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
				admitted = append(admitted, units)
				return func() { released++ }, nil
			})
			lexer := newLexerWithAllocationLease([]byte(input), LexerOptions{}, lease)
			token, err := lexer.NextContext(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(token.Bytes) == 0 {
				t.Fatal("decoded token bytes are empty")
			}
			if len(admitted) == 0 {
				t.Fatal("decoded buffer was not admitted")
			}
			if released != len(admitted)-1 {
				t.Fatalf("early releases = %d, admissions = %d", released, len(admitted))
			}
			lease.Release()
			if released != len(admitted) {
				t.Fatalf("final releases = %d, admissions = %d", released, len(admitted))
			}
		})
	}
}

func TestLexerDecodedBufferReservesInitialCapacityAndGrowth(t *testing.T) {
	var admitted []parserAllocationUnits
	var released []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() { released = append(released, units) }, nil
	})
	got, err := decodeNameWithLeaseContext(context.Background(), []byte("abcdefghijklmnopqrstuvwxyz0123456789"), 64, lease)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "abcdefghijklmnopqrstuvwxyz0123456789" {
		t.Fatalf("decoded = %q", got)
	}
	if want := []parserAllocationUnits{32, 64}; !reflect.DeepEqual(admitted, want) {
		t.Fatalf("admitted capacities = %v, want %v", admitted, want)
	}
	if want := []parserAllocationUnits{32}; !reflect.DeepEqual(released, want) {
		t.Fatalf("released after growth = %v, want %v", released, want)
	}
	lease.Release()
	if want := []parserAllocationUnits{32, 64}; !reflect.DeepEqual(released, want) {
		t.Fatalf("released after lease cleanup = %v, want %v", released, want)
	}
}

func TestLexerDecodedBufferAdmissionFailureDoesNotAllocateGrowth(t *testing.T) {
	wantErr := errors.New("budget exhausted")
	calls := 0
	var released int
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		calls++
		if calls == 2 {
			return nil, wantErr
		}
		return func() { released++ }, nil
	})
	out, reservation, err := newLexerDecodedBuffer(context.Background(), lease, 64)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < cap(out); i++ {
		out = append(out, 'x')
	}
	if err := appendLexerByteWithLeaseContext(context.Background(), &out, &reservation, lease, 'y', 64); !errors.Is(err, wantErr) {
		t.Fatalf("growth error = %v, want %v", err, wantErr)
	}
	if cap(out) != 32 {
		t.Fatalf("capacity after rejected growth = %d, want 32", cap(out))
	}
	lease.Release()
	if released != 1 {
		t.Fatalf("released reservations = %d, want 1", released)
	}
}

func TestParserMetadataMapEntriesReserveHeaderAndEntryUnits(t *testing.T) {
	var admitted []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() {}, nil
	})
	p := newParserWithAllocationLease(nil, ParserOptions{}, lease)
	if err := p.reserveParserMetadataMapEntry(&p.topLevelIntegerMapReserved); err != nil { t.Fatal(err) }
	if err := p.reserveParserMetadataMapEntry(&p.topLevelIntegerMapReserved); err != nil { t.Fatal(err) }
	if err := p.reserveParserMetadataMapEntry(&p.nestedIntegerMapReserved); err != nil { t.Fatal(err) }
	want := []parserAllocationUnits{parserPAUMapHeader, parserPAUMapEntry, parserPAUMapEntry, parserPAUMapHeader, parserPAUMapEntry}
	if !reflect.DeepEqual(admitted, want) {
		t.Fatalf("metadata map reservations = %v, want %v", admitted, want)
	}
	lease.Release()
}

func TestParserDictionaryPathReservesGrowthBeforeReplacingBuffer(t *testing.T) {
	var admitted []uint64
	var released []uint64
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, uint64(units))
		return func() { released = append(released, uint64(units)) }, nil
	})
	p := newParserWithAllocationLease(nil, ParserOptions{}, lease)
	if err := p.appendDictionaryPath("Root"); err != nil {
		t.Fatal(err)
	}
	if len(admitted) != 1 || admitted[0] != uint64(parserPAUArraySlot) {
		t.Fatalf("initial admission = %v, want [%d]", admitted, parserPAUArraySlot)
	}
	if err := p.appendDictionaryPath("Child"); err != nil {
		t.Fatal(err)
	}
	if len(admitted) != 2 || admitted[1] != uint64(2*parserPAUArraySlot) {
		t.Fatalf("growth admission = %v, want second reservation %d", admitted, 2*parserPAUArraySlot)
	}
	if len(released) != 1 || released[0] != uint64(parserPAUArraySlot) {
		t.Fatalf("old path reservation releases = %v, want old capacity released after replacement", released)
	}
	p.releaseDictionaryPathReservation()
	if len(released) != 2 || released[1] != uint64(2*parserPAUArraySlot) {
		t.Fatalf("final path reservation releases = %v", released)
	}
	lease.Release()
}

func TestParserDictionaryPathAdmissionFailureDoesNotGrow(t *testing.T) {
	calls := 0
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		calls++
		if calls == 2 {
			return nil, ErrResourceLimit
		}
		return func() {}, nil
	})
	p := newParserWithAllocationLease(nil, ParserOptions{}, lease)
	if err := p.appendDictionaryPath("Root"); err != nil {
		t.Fatal(err)
	}
	if err := p.appendDictionaryPath("Child"); !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("second append error = %v, want ErrResourceLimit", err)
	}
	if len(p.dictionaryPath) != 1 || p.dictionaryPathCapacity != 1 {
		t.Fatalf("path after rejected growth = %v capacity %d", p.dictionaryPath, p.dictionaryPathCapacity)
	}
	p.releaseDictionaryPathReservation()
	lease.Release()
}

func TestParserLookaheadReservesGrowthBeforeReplacingBuffer(t *testing.T) {
	var admitted []parserAllocationUnits
	var released []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() { released = append(released, units) }, nil
	})
	p := newParserWithAllocationLease([]byte("true false"), ParserOptions{}, lease)
	p.ctx = context.Background()

	if _, err := p.peek(0); err != nil {
		t.Fatal(err)
	}
	if _, err := p.peek(1); err != nil {
		t.Fatal(err)
	}
	if want := []parserAllocationUnits{parserPAUTokenSlot, 2 * parserPAUTokenSlot}; !reflect.DeepEqual(admitted, want) {
		t.Fatalf("admitted capacities = %v, want %v", admitted, want)
	}
	if want := []parserAllocationUnits{parserPAUTokenSlot}; !reflect.DeepEqual(released, want) {
		t.Fatalf("released during growth = %v, want %v", released, want)
	}

	p.releaseLookaheadReservation()
	if want := []parserAllocationUnits{parserPAUTokenSlot, 2 * parserPAUTokenSlot}; !reflect.DeepEqual(released, want) {
		t.Fatalf("released after parse cleanup = %v, want %v", released, want)
	}
	lease.Release()
	if want := []parserAllocationUnits{parserPAUTokenSlot, 2 * parserPAUTokenSlot}; !reflect.DeepEqual(released, want) {
		t.Fatalf("lease fallback repeated releases: %v", released)
	}
}

func TestParserLookaheadRejectsOutOfRangeRequests(t *testing.T) {
	p := NewParser([]byte("1 2 3"), ParserOptions{})
	if _, err := p.peek(maxParserLookaheadTokens); !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("peek error = %v, want ErrResourceLimit", err)
	}
}

func TestParserAllocationUnitArithmetic(t *testing.T) {
	if got, err := addParserAllocationUnits(7, 9); err != nil || got != 16 {
		t.Fatalf("addParserAllocationUnits() = (%d, %v), want (16, nil)", got, err)
	}
	if _, err := addParserAllocationUnits(parserAllocationUnits(^uint64(0)), 1); !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("overflowing addition error = %v, want ErrResourceLimit", err)
	}
	if got, err := multiplyParserAllocationUnits(7, 9); err != nil || got != 63 {
		t.Fatalf("multiplyParserAllocationUnits() = (%d, %v), want (63, nil)", got, err)
	}
	if _, err := multiplyParserAllocationUnits(parserAllocationUnits(^uint64(0)), 2); !errors.Is(err, ErrResourceLimit) {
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

func TestParserAllocationLeaseContinuesReleasingAfterPanic(t *testing.T) {
	var got []int
	admitted := 0
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		admitted++
		n := admitted
		return func() {
			got = append(got, n)
			if n == 2 {
				panic("release panic")
			}
		}, nil
	})
	if err := lease.acquire(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if err := lease.acquire(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if err := lease.acquire(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if recovered := recover(); recovered != "release panic" {
				t.Fatalf("panic = %v, want release panic", recovered)
			}
		}()
		lease.Release()
	}()
	if want := []int{3, 2, 1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("release callbacks attempted = %v, want %v", got, want)
	}
	lease.Release()
	if !reflect.DeepEqual(got, []int{3, 2, 1}) {
		t.Fatalf("callbacks repeated after panic: %v", got)
	}
}

func TestParserAllocationLeaseReleaseDuringAdmission(t *testing.T) {
	entered := make(chan struct{})
	resume := make(chan struct{})
	var releases atomic.Int32

	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		close(entered)
		<-resume
		return func() {
			releases.Add(1)
		}, nil
	})

	acquired := make(chan error, 1)
	var start sync.WaitGroup
	start.Add(1)
	go func() {
		start.Done()
		acquired <- lease.acquire(context.Background(), 1)
	}()
	start.Wait()
	<-entered

	// Release may race an admission callback that has not returned its
	// reservation yet. The late reservation must be returned by acquire.
	lease.Release()
	close(resume)

	if err := <-acquired; err == nil {
		t.Fatal("acquire unexpectedly succeeded after concurrent release")
	}
	if got := releases.Load(); got != 1 {
		t.Fatalf("late admission release count = %d, want 1", got)
	}

	lease.Release()
	if got := releases.Load(); got != 1 {
		t.Fatalf("release count after repeated cleanup = %d, want 1", got)
	}
}

func TestParserAllocationCapacityPlanning(t *testing.T) {
	for _, test := range []struct {
		name                       string
		current, required, maximum int
		want                       int
		wantErr                    bool
	}{
		{name: "initial", current: 0, required: 1, maximum: 64, want: 1},
		{name: "geometric", current: 1, required: 17, maximum: 64, want: 32},
		{name: "clamp to maximum", current: 32, required: 33, maximum: 48, want: 48},
		{name: "already sufficient", current: 32, required: 16, maximum: 48, want: 32},
		{name: "over maximum", current: 32, required: 49, maximum: 48, wantErr: true},
		{name: "negative current", current: -1, required: 1, maximum: 48, wantErr: true},
		{name: "negative required", current: 0, required: -1, maximum: 48, wantErr: true},
		{name: "negative maximum", current: 0, required: 1, maximum: -1, wantErr: true},
		{name: "current exceeds maximum", current: 49, required: 49, maximum: 48, wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := nextParserAllocationCapacity(test.current, test.required, test.maximum)
			if test.wantErr {
				if !errors.Is(err, ErrResourceLimit) {
					t.Fatalf("capacity plan error = %v, want ErrResourceLimit", err)
				}
				return
			}
			if err != nil || got != test.want {
				t.Fatalf("capacity plan = (%d, %v), want (%d, nil)", got, err, test.want)
			}
		})
	}
}

func TestParserAllocationGrowthPeakIncludesBothBackingStores(t *testing.T) {
	got, err := parserAllocationGrowthPeakUnits(32, 64, parserPAUTokenSlot)
	if err != nil || got != 96*parserPAUTokenSlot {
		t.Fatalf("growth peak = (%d, %v), want (%d, nil)", got, err, 96*parserPAUTokenSlot)
	}
	if _, err := parserAllocationGrowthPeakUnits(64, 32, parserPAUTokenSlot); !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("shrinking growth error = %v, want ErrResourceLimit", err)
	}
	if _, err := parserAllocationGrowthPeakUnits(int(^uint(0)>>1), int(^uint(0)>>1), parserPAUTokenSlot); !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("overflowing growth peak error = %v, want ErrResourceLimit", err)
	}
}

func TestParserAllocationTemporaryReservationCanReleaseEarly(t *testing.T) {
	var releases atomic.Int32
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		return func() { releases.Add(1) }, nil
	})
	first, err := lease.acquireTemporary(context.Background(), 10)
	if err != nil {
		t.Fatal(err)
	}
	second, err := lease.acquireTemporary(context.Background(), 20)
	if err != nil {
		t.Fatal(err)
	}
	first()
	first()
	if got := releases.Load(); got != 1 {
		t.Fatalf("early release count = %d, want 1", got)
	}
	lease.Release()
	second()
	if got := releases.Load(); got != 2 {
		t.Fatalf("final release count = %d, want 2", got)
	}
}


func TestParserAllocationTemporaryReleaseDefersPanicUntilLeaseCleanup(t *testing.T) {
	var releases []int
	nextID := 0
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		nextID++
		id := nextID
		return func() {
			releases = append(releases, id)
			if id == 2 {
				panic("temporary release panic")
			}
		}, nil
	})
	first, err := lease.acquireTemporary(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := lease.acquireTemporary(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	// Returning temporary capacity must not interrupt a higher-level cleanup
	// scope. The owning lease reports the callback panic at final release.
	first()
	second()
	if len(releases) != 2 {
		t.Fatalf("early releases = %v, want both callbacks attempted", releases)
	}
	func() {
		defer func() {
			if recovered := recover(); recovered != "temporary release panic" {
				t.Fatalf("lease cleanup panic = %v, want temporary release panic", recovered)
			}
		}()
		lease.Release()
	}()
	if !reflect.DeepEqual(releases, []int{1, 2}) {
		t.Fatalf("release callbacks = %v, want each callback exactly once", releases)
	}
}

func TestParserAllocationTemporaryAdmissionReleaseRacePreservesReleasePanic(t *testing.T) {
	entered := make(chan struct{})
	resume := make(chan struct{})
	var releases atomic.Int32
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		close(entered)
		<-resume
		return func() {
			releases.Add(1)
			panic("late reservation release panic")
		}, nil
	})

	result := make(chan any, 1)
	go func() {
		defer func() { result <- recover() }()
		_, _ = lease.acquireTemporary(context.Background(), 1)
	}()

	<-entered
	// Complete the lease while the admission callback is still in flight.
	lease.Release()
	close(resume)

	if recovered := <-result; recovered != "late reservation release panic" {
		t.Fatalf("late release panic = %v, want late reservation release panic", recovered)
	}
	if got := releases.Load(); got != 1 {
		t.Fatalf("late reservation release count = %d, want 1", got)
	}
}

func TestParserAllocationPartialAdmissionReleasePanicPreservesPrimaryPanic(t *testing.T) {
	var earlierReleases, partialReleases atomic.Int32
	calls := 0
	wantErr := errors.New("partial admission failed")
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		calls++
		if calls == 1 {
			return func() {
				earlierReleases.Add(1)
				panic("earlier reservation release panic")
			}, nil
		}
		return func() {
			partialReleases.Add(1)
			panic("partial reservation release panic")
		}, wantErr
	})
	if err := lease.acquire(context.Background(), 1); err != nil {
		t.Fatal(err)
	}

	func() {
		defer func() {
			if recovered := recover(); recovered != "partial reservation release panic" {
				t.Fatalf("rollback panic = %v, want partial reservation release panic", recovered)
			}
		}()
		_, _ = lease.acquireTemporary(context.Background(), 2)
	}()

	if got := partialReleases.Load(); got != 1 {
		t.Fatalf("partial reservation release count = %d, want 1", got)
	}
	if got := earlierReleases.Load(); got != 1 {
		t.Fatalf("earlier reservation release count = %d, want 1", got)
	}
	lease.Release()
	if got := partialReleases.Load(); got != 1 {
		t.Fatalf("partial reservation repeated release count = %d, want 1", got)
	}
	if got := earlierReleases.Load(); got != 1 {
		t.Fatalf("earlier reservation repeated release count = %d, want 1", got)
	}
}

func TestParserAllocationTemporaryReservationRollbackAfterReleasePanic(t *testing.T) {
	var releases atomic.Int32
	calls := 0
	wantErr := errors.New("admission failed after reservation")
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		calls++
		if calls == 1 {
			return func() { releases.Add(1) }, nil
		}
		return func() { panic("partial reservation release panic") }, wantErr
	})
	if _, err := lease.acquireTemporary(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if recovered := recover(); recovered != "partial reservation release panic" {
				t.Fatalf("panic = %v, want partial reservation release panic", recovered)
			}
		}()
		_, _ = lease.acquireTemporary(context.Background(), 2)
	}()
	if got := releases.Load(); got != 1 {
		t.Fatalf("earlier reservation rollback count = %d, want 1", got)
	}
	lease.Release()
	if got := releases.Load(); got != 1 {
		t.Fatalf("release count after repeated cleanup = %d, want 1", got)
	}
}

func TestParserAllocationTemporaryReservationObservesCancellationDuringAdmission(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	entered := make(chan struct{})
	resume := make(chan struct{})
	var releases atomic.Int32
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		close(entered)
		<-resume
		return func() { releases.Add(1) }, nil
	})

	type result struct {
		release func()
		err     error
	}
	acquired := make(chan result, 1)
	go func() {
		release, err := lease.acquireTemporary(ctx, 1)
		acquired <- result{release: release, err: err}
	}()
	<-entered
	cancel()
	close(resume)

	got := <-acquired
	if !errors.Is(got.err, context.Canceled) {
		t.Fatalf("acquire error = %v, want context.Canceled", got.err)
	}
	if got.release != nil {
		t.Fatal("canceled admission returned a release handle")
	}
	if count := releases.Load(); count != 1 {
		t.Fatalf("reservation rollback count = %d, want 1", count)
	}

	lease.Release()
	if count := releases.Load(); count != 1 {
		t.Fatalf("release count after lease cleanup = %d, want 1", count)
	}
}

func TestParserAllocationTemporaryReservationReleaseRacesLeaseCleanup(t *testing.T) {
	entered := make(chan struct{})
	resume := make(chan struct{})
	var releases atomic.Int32
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		return func() {
			if releases.Add(1) == 1 {
				close(entered)
				<-resume
			}
		}, nil
	})
	release, err := lease.acquireTemporary(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}

	earlyDone := make(chan struct{})
	go func() {
		defer close(earlyDone)
		release()
	}()
	<-entered

	leaseDone := make(chan struct{})
	go func() {
		defer close(leaseDone)
		lease.Release()
	}()
	close(resume)
	<-earlyDone
	<-leaseDone

	if got := releases.Load(); got != 1 {
		t.Fatalf("reservation release count = %d, want 1", got)
	}
	release()
	lease.Release()
	if got := releases.Load(); got != 1 {
		t.Fatalf("reservation release count after repeated cleanup = %d, want 1", got)
	}
}

func TestLexerNumberConversionScratchUsesTemporaryAllocationLease(t *testing.T) {
	input := []byte("123456789.25")
	var admitted []parserAllocationUnits
	var released []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() { released = append(released, units) }, nil
	})
	lexer := newLexerWithAllocationLease(input, LexerOptions{}, lease)
	token, err := lexer.NextContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if token.Kind != TokenNumber || token.Number != 123456789.25 {
		t.Fatalf("token = %#v, want numeric value 123456789.25", token)
	}
	want := []parserAllocationUnits{parserAllocationUnits(len(input))}
	if !reflect.DeepEqual(admitted, want) {
		t.Fatalf("admitted scratch units = %v, want %v", admitted, want)
	}
	if !reflect.DeepEqual(released, want) {
		t.Fatalf("scratch releases after ParseFloat = %v, want %v", released, want)
	}
	lease.Release()
	if !reflect.DeepEqual(released, want) {
		t.Fatalf("lease cleanup repeated temporary release: %v", released)
	}
}

func TestLexerNumberConversionScratchAdmissionFailureRestoresOffset(t *testing.T) {
	wantErr := errors.New("numeric scratch budget exhausted")
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		return nil, wantErr
	})
	lexer := newLexerWithAllocationLease([]byte("123.45"), LexerOptions{}, lease)
	if _, err := lexer.NextContext(context.Background()); !errors.Is(err, wantErr) {
		t.Fatalf("NextContext error = %v, want %v", err, wantErr)
	}
	if lexer.Offset() != 0 {
		t.Fatalf("lexer offset after rejected scratch admission = %d, want 0", lexer.Offset())
	}
	lease.Release()
}

func TestLexerInlineImagePayloadUsesAllocationLease(t *testing.T) {
	var admitted, released parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted += units
		return func() { released += units }, nil
	})
	lexer := newLexerWithAllocationLease([]byte("ID\nabc\nEI "), LexerOptions{}, lease)
	id, err := lexer.NextContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	payload, err := lexer.ReadInlineImageDataAfterIDContext(context.Background(), id, 16, false)
	if err != nil {
		t.Fatal(err)
	}
	if string(payload) != "abc" {
		t.Fatalf("inline image payload = %q, want abc", payload)
	}
	if admitted != 3 || released != 0 {
		t.Fatalf("payload accounting before lease release = admitted %d released %d, want 3 and 0", admitted, released)
	}
	lease.Release()
	if released != 3 {
		t.Fatalf("payload accounting after lease release = %d, want 3", released)
	}
}

func TestLexerInlineImagePayloadAdmissionFailureRestoresOffset(t *testing.T) {
	wantErr := errors.New("inline image payload budget exhausted")
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		return nil, wantErr
	})
	lexer := newLexerWithAllocationLease([]byte("ID\nabc\nEI "), LexerOptions{}, lease)
	id, err := lexer.NextContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lexer.ReadInlineImageDataAfterIDContext(context.Background(), id, 16, false); !errors.Is(err, wantErr) {
		t.Fatalf("inline image read error = %v, want %v", err, wantErr)
	}
	if lexer.Offset() != id.End {
		t.Fatalf("lexer offset after rejected payload admission = %d, want %d", lexer.Offset(), id.End)
	}
	lease.Release()
}


func TestIndirectStreamDetachmentReleasesParserTokenCapacity(t *testing.T) {
	var admitted, released []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() { released = append(released, units) }, nil
	})
	data := []byte("1 0 obj << /Kids [1 2] /Length 3 >> stream\nabc\nendstream endobj")
	object, err := parseIndirectObjectWithAllocationLeaseContext(context.Background(), data, ParserOptions{}, false, nil, lease)
	if err != nil {
		t.Fatalf("parse indirect stream: %v", err)
	}
	stream, ok := object.Value.(Stream)
	if !ok {
		t.Fatalf("object value = %T, want Stream", object.Value)
	}
	tokens := stream.ArrayIntegerTokens["Kids"]
	if len(tokens) != 2 || cap(tokens) != 2 {
		t.Fatalf("retained array token slice len/cap = %d/%d, want 2/2", len(tokens), cap(tokens))
	}
	countTokenSlots := func(values []parserAllocationUnits) int {
		count := 0
		for _, units := range values {
			if units == 2*parserPAUTokenSlot {
				count++
			}
		}
		return count
	}
	// Several independent parser allocations can have the same PAU size.
	// Assert the lifecycle delta rather than guessing which two-slot releases
	// correspond to lookahead and direct-token capture.
	releasedBeforeLeaseCleanup := countTokenSlots(released)
	if releasedBeforeLeaseCleanup == 0 {
		t.Fatal("expected parser scratch token reservations to be released before lease cleanup")
	}
	lease.Release()
	releasedAfterLeaseCleanup := countTokenSlots(released)
	if got := releasedAfterLeaseCleanup - releasedBeforeLeaseCleanup; got != 1 {
		t.Fatalf("two-slot reservations released by retained-object lease cleanup = %d, want exactly one retained replacement (1)", got)
	}
	var totalAdmitted, totalReleased parserAllocationUnits
	for _, units := range admitted {
		totalAdmitted += units
	}
	for _, units := range released {
		totalReleased += units
	}
	if totalAdmitted != totalReleased {
		t.Fatalf("PAU after lease cleanup: admitted=%d released=%d", totalAdmitted, totalReleased)
	}
}

func TestNonStreamObjectReleasesParserOnlyTokenCapacity(t *testing.T) {
	var admitted, released []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() { released = append(released, units) }, nil
	})
	data := []byte("1 0 obj << /Kids [1 2] >> endobj")
	object, err := parseIndirectObjectWithAllocationLeaseContext(context.Background(), data, ParserOptions{}, false, nil, lease)
	if err != nil {
		t.Fatalf("parse indirect object: %v", err)
	}
	if _, ok := object.Value.(Dictionary); !ok {
		t.Fatalf("object value = %T, want Dictionary", object.Value)
	}
	countTokenSlots := func() int {
		count := 0
		for _, units := range released {
			if units == 2*parserPAUTokenSlot {
				count++
			}
		}
		return count
	}
	releasedBeforeLeaseCleanup := countTokenSlots()
	if releasedBeforeLeaseCleanup == 0 {
		t.Fatal("expected parser scratch token reservations to be released before lease cleanup")
	}
	lease.Release()
	if got := countTokenSlots(); got != releasedBeforeLeaseCleanup {
		t.Fatalf("two-slot reservations released by non-stream lease cleanup = %d, want 0 because no retained token slice escapes", got-releasedBeforeLeaseCleanup)
	}
	var totalAdmitted, totalReleased parserAllocationUnits
	for _, units := range admitted {
		totalAdmitted += units
	}
	for _, units := range released {
		totalReleased += units
	}
	if totalAdmitted != totalReleased {
		t.Fatalf("PAU after lease cleanup: admitted=%d released=%d", totalAdmitted, totalReleased)
	}
}


func TestParserAllocationLeaseReleaseDuringAdmissionPropagatesLateReleasePanic(t *testing.T) {
	entered := make(chan struct{})
	resume := make(chan struct{})
	var releases atomic.Int32
	wantPanic := "late admission release panic"

	var lease *parserAllocationLease
	lease = newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		close(entered)
		<-resume
		return func() {
			releases.Add(1)
			// The late callback must run without the lease mutex held;
			// reentrant finalization must return rather than deadlock.
			lease.Release()
			panic(wantPanic)
		}, nil
	})

	type acquireResult struct {
		err   error
		panic any
	}
	acquired := make(chan acquireResult, 1)
	go func() {
		result := acquireResult{}
		func() {
			defer func() {
				result.panic = recover()
			}()
			result.err = lease.acquire(context.Background(), 1)
		}()
		acquired <- result
	}()

	<-entered
	// The lease is finalized while admission is still outstanding. The
	// reservation returned afterward must be released directly by acquire,
	// and its panic must not be swallowed or retried by the finalized lease.
	lease.Release()
	close(resume)

	result := <-acquired
	if result.panic != wantPanic {
		t.Fatalf("late admission release panic = %v, want %q", result.panic, wantPanic)
	}
	if result.err != nil {
		t.Fatalf("acquire error = %v, want nil when release callback panics", result.err)
	}
	if got := releases.Load(); got != 1 {
		t.Fatalf("late admission release calls = %d, want 1", got)
	}

	lease.Release()
	if got := releases.Load(); got != 1 {
		t.Fatalf("release calls after repeated cleanup = %d, want 1", got)
	}
}


// parserAllocationPanicOnSecondErrContext makes the post-admission Context
// checkpoint panic after the initial cancellation check succeeds.
type parserAllocationPanicOnSecondErrContext struct {
	context.Context
	calls atomic.Int32
}

func (ctx *parserAllocationPanicOnSecondErrContext) Err() error {
	if ctx.calls.Add(1) == 2 {
		panic("post-admission context panic")
	}
	return nil
}

func TestParserAllocationTemporaryReservationRollsBackWhenPostAdmissionContextPanics(t *testing.T) {
	ctx := &parserAllocationPanicOnSecondErrContext{Context: context.Background()}
	var releases atomic.Int32
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		return func() {
			releases.Add(1)
			panic("pending reservation release panic")
		}, nil
	})

	var release func()
	func() {
		defer func() {
			if recovered := recover(); recovered != "post-admission context panic" {
				t.Fatalf("panic = %v, want post-admission context panic", recovered)
			}
		}()
		var err error
		release, err = lease.acquireTemporary(ctx, 1)
		if err != nil {
			t.Fatalf("acquire error = %v, want nil before Context panic", err)
		}
	}()

	if release != nil {
		t.Fatal("panicking post-admission checkpoint returned a release handle")
	}
	if got := releases.Load(); got != 1 {
		t.Fatalf("pending reservation rollback calls = %d, want 1", got)
	}
	lease.Release()
	if got := releases.Load(); got != 1 {
		t.Fatalf("reservation releases after repeated lease cleanup = %d, want 1", got)
	}
}
