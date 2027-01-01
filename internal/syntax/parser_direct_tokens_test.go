package syntax

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestParserDirectTokenCaptureReservesGrowthBeforeReplacement(t *testing.T) {
	var admitted []parserAllocationUnits
	var released []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() { released = append(released, units) }, nil
	})
	p := newParserWithAllocationLease(nil, ParserOptions{}, lease)

	var tokens []Token
	capacity := 0
	var reservation func()
	for i := 0; i < 3; i++ {
		var err error
		tokens, capacity, err = p.appendParserDirectToken(tokens, capacity, &reservation, Token{Offset: i})
		if err != nil {
			t.Fatalf("append direct token %d: %v", i, err)
		}
	}
	if want := []parserAllocationUnits{
		parserPAUTokenSlot,
		2 * parserPAUTokenSlot,
		4 * parserPAUTokenSlot,
	}; !reflect.DeepEqual(admitted, want) {
		t.Fatalf("admitted capacities = %v, want %v", admitted, want)
	}
	if want := []parserAllocationUnits{parserPAUTokenSlot, 2 * parserPAUTokenSlot}; !reflect.DeepEqual(released, want) {
		t.Fatalf("released old capacities = %v, want %v", released, want)
	}
	if len(tokens) != 3 || capacity != 4 {
		t.Fatalf("capture length/capacity = %d/%d, want 3/4", len(tokens), capacity)
	}
	for i := range tokens {
		if tokens[i].Offset != i {
			t.Fatalf("tokens[%d].Offset = %d, want %d", i, tokens[i].Offset, i)
		}
	}

	lease.Release()
	if want := []parserAllocationUnits{
		parserPAUTokenSlot,
		2 * parserPAUTokenSlot,
		4 * parserPAUTokenSlot,
	}; !reflect.DeepEqual(released, want) {
		t.Fatalf("all released capacities = %v, want %v", released, want)
	}
}

func TestParserDirectTokenCaptureRejectsGrowthWithoutReplacingOldSlice(t *testing.T) {
	calls := 0
	var releases int
	wantErr := errors.New("direct-token budget rejected")
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		calls++
		if calls == 2 {
			return nil, wantErr
		}
		return func() { releases++ }, nil
	})
	p := newParserWithAllocationLease(nil, ParserOptions{}, lease)

	var tokens []Token
	capacity := 0
	var reservation func()
	var err error
	tokens, capacity, err = p.appendParserDirectToken(tokens, capacity, &reservation, Token{Offset: 7})
	if err != nil {
		t.Fatal(err)
	}
	oldBacking := &tokens[0]
	gotTokens, gotCapacity, err := p.appendParserDirectToken(tokens, capacity, &reservation, Token{Offset: 8})
	if !errors.Is(err, wantErr) {
		t.Fatalf("second append error = %v, want %v", err, wantErr)
	}
	if len(gotTokens) != 1 || gotCapacity != 1 || &gotTokens[0] != oldBacking || gotTokens[0].Offset != 7 {
		t.Fatalf("failed growth changed capture: len=%d cap=%d tokens=%#v", len(gotTokens), gotCapacity, gotTokens)
	}
	if releases != 1 {
		t.Fatalf("released reservations after rejection = %d, want 1", releases)
	}
	lease.Release()
	if releases != 1 {
		t.Fatalf("reservation released more than once: %d", releases)
	}
}

func TestParserRetainsBudgetedDirectTokensForTopLevelArray(t *testing.T) {
	var admitted []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() {}, nil
	})
	p := newParserWithAllocationLease([]byte("<< /Kids [1 2 3] >>"), ParserOptions{}, lease)

	value, err := p.parse(0)
	if err != nil {
		t.Fatalf("parse top-level dictionary: %v", err)
	}
	if _, ok := value.(Dictionary); !ok {
		t.Fatalf("parsed value type = %T, want Dictionary", value)
	}
	got := p.topLevelArrayTokens["Kids"]
	if len(got) != 3 {
		t.Fatalf("captured direct-token count = %d, want 3", len(got))
	}
	for i, want := range []string{"1", "2", "3"} {
		if string(got[i].Raw) != want {
			t.Errorf("captured token %d = %q, want %q", i, got[i].Raw, want)
		}
	}
	if len(admitted) == 0 {
		t.Fatal("parser did not request any allocation reservations")
	}

	p.releaseLookaheadReservation()
	p.releaseDictionaryPathReservation()
	lease.Release()
}

func TestParserDirectTokenCaptureRetainsSliceWhenGrowthIsCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	calls := 0
	var releases int
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		calls++
		if calls == 2 {
			// Cancel after the replacement reservation is granted. The lease
			// must roll back both the new reservation and prior owned capacity.
			cancel()
		}
		return func() { releases++ }, nil
	})
	p := newParserWithAllocationLease(nil, ParserOptions{}, lease)
	p.ctx = ctx

	var tokens []Token
	capacity := 0
	var reservation func()
	var err error
	tokens, capacity, err = p.appendParserDirectToken(tokens, capacity, &reservation, Token{Offset: 11})
	if err != nil {
		t.Fatal(err)
	}
	oldBacking := &tokens[0]

	gotTokens, gotCapacity, err := p.appendParserDirectToken(tokens, capacity, &reservation, Token{Offset: 12})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled growth error = %v, want %v", err, context.Canceled)
	}
	if len(gotTokens) != 1 || gotCapacity != 1 || &gotTokens[0] != oldBacking || gotTokens[0].Offset != 11 {
		t.Fatalf("canceled growth changed capture: len=%d cap=%d tokens=%#v", len(gotTokens), cap(gotTokens), gotTokens)
	}
	if calls != 2 {
		t.Fatalf("admission calls = %d, want 2", calls)
	}
	if releases != 2 {
		t.Fatalf("rolled-back and prior reservations released = %d, want 2", releases)
	}
	lease.Release()
	if releases != 2 {
		t.Fatalf("reservations released more than once: %d", releases)
	}
}
