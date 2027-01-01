package syntax

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestParserObjectGraphReservationsCoverArraysNamesAndStrings(t *testing.T) {
	var admitted []parserAllocationUnits
	var released []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() { released = append(released, units) }, nil
	})

	value, err := parseObjectContextWithAllocationLease(context.Background(), []byte("[(abc) /name 1]"), ParserOptions{}, lease)
	if err != nil {
		t.Fatalf("parse object: %v", err)
	}
	array, ok := value.(Array)
	if !ok || len(array) != 3 {
		t.Fatalf("parsed value = %#v, want three-element Array", value)
	}
	if got, want := array[0].(String), String("abc"); !reflect.DeepEqual(got, want) {
		t.Fatalf("string value = %q, want %q", got, want)
	}
	if got, want := array[1].(Name), Name("name"); !reflect.DeepEqual(got, want) {
		t.Fatalf("name value = %q, want %q", got, want)
	}

	wantAdmissions := []parserAllocationUnits{
		parserPAUObjectNode, // array
		parserPAUObjectNode, parserAllocationUnits(3), // string node and bytes
		parserPAUObjectNode, parserAllocationUnits(4), // name node and bytes
		parserPAUArraySlot, parserPAUObjectNode,
		2 * parserPAUArraySlot, parserPAUObjectNode,
		4 * parserPAUArraySlot,
	}
	if !reflect.DeepEqual(admitted, wantAdmissions) {
		t.Fatalf("admitted units = %v, want %v", admitted, wantAdmissions)
	}
	if got, want := released, []parserAllocationUnits{parserPAUArraySlot, 2 * parserPAUArraySlot}; !reflect.DeepEqual(got, want) {
		t.Fatalf("early array-growth releases = %v, want %v", got, want)
	}
	lease.Release()
	if len(released) != len(admitted) {
		t.Fatalf("total releases = %d, admissions = %d", len(released), len(admitted))
	}
}

func TestParserObjectGraphReservationsCoverDictionaryStorage(t *testing.T) {
	var admitted []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() {}, nil
	})
	value, err := parseObjectContextWithAllocationLease(context.Background(), []byte("<< /A (x) /B [1 2] >>"), ParserOptions{}, lease)
	if err != nil {
		t.Fatalf("parse dictionary: %v", err)
	}
	dict, ok := value.(Dictionary)
	if !ok || len(dict) != 2 {
		t.Fatalf("parsed value = %#v, want two-entry Dictionary", value)
	}
	want := []parserAllocationUnits{
		parserPAUObjectNode, parserPAUMapHeader,
		parserAllocationUnits(1), parserPAUMapEntry,
		parserPAUObjectNode, parserAllocationUnits(1),
		parserAllocationUnits(1), parserPAUMapEntry,
		parserPAUObjectNode, parserPAUObjectNode,
		parserPAUArraySlot, parserPAUObjectNode,
		2 * parserPAUArraySlot, parserPAUObjectNode,
	}
	if !reflect.DeepEqual(admitted, want) {
		t.Fatalf("admitted units = %v, want %v", admitted, want)
	}
	lease.Release()
}

func TestParserObjectGraphAdmissionFailureRollsBack(t *testing.T) {
	wantErr := errors.New("object graph budget exhausted")
	calls := 0
	var releases int
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		calls++
		if calls == 5 {
			return nil, wantErr
		}
		return func() { releases++ }, nil
	})
	_, err := parseObjectContextWithAllocationLease(context.Background(), []byte("[1 2]"), ParserOptions{}, lease)
	if !errors.Is(err, wantErr) {
		t.Fatalf("parse error = %v, want %v", err, wantErr)
	}
	if calls != 5 {
		t.Fatalf("admission calls = %d, want 5", calls)
	}
	if releases != 4 {
		t.Fatalf("rolled-back reservations = %d, want 4", releases)
	}
	lease.Release()
	if releases != 4 {
		t.Fatalf("reservations released more than once: %d", releases)
	}
}

func TestParserDictionaryEntryAdmissionFailureRollsBack(t *testing.T) {
	wantErr := errors.New("dictionary budget exhausted")
	calls := 0
	var releases int
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		calls++
		if calls == 5 {
			return nil, wantErr
		}
		return func() { releases++ }, nil
	})
	_, err := parseObjectContextWithAllocationLease(context.Background(), []byte("<< /A 1 >>"), ParserOptions{}, lease)
	if !errors.Is(err, wantErr) {
		t.Fatalf("parse error = %v, want %v", err, wantErr)
	}
	if calls != 5 || releases != 4 {
		t.Fatalf("admissions/releases = %d/%d, want 5/4", calls, releases)
	}
	lease.Release()
	if releases != 4 {
		t.Fatalf("reservations released more than once: %d", releases)
	}
}
