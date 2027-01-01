package syntax

import (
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
