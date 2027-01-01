package syntax

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestParserArrayGrowthReservesReplacementBeforeRelease(t *testing.T) {
	var admitted, released []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() { released = append(released, units) }, nil
	})
	p := newParserWithAllocationLease(nil, ParserOptions{}, lease)
	p.ctx = context.Background()

	var values Array
	capacity := 0
	var reservation func()
	for i := 0; i < 3; i++ {
		var err error
		values, capacity, err = p.appendParserArrayValue(values, capacity, &reservation, Number(i))
		if err != nil {
			t.Fatalf("append array value %d: %v", i, err)
		}
	}
	if want := []parserAllocationUnits{parserPAUArraySlot, 2 * parserPAUArraySlot, 4 * parserPAUArraySlot}; !reflect.DeepEqual(admitted, want) {
		t.Fatalf("array capacity admissions = %v, want %v", admitted, want)
	}
	if want := []parserAllocationUnits{parserPAUArraySlot, 2 * parserPAUArraySlot}; !reflect.DeepEqual(released, want) {
		t.Fatalf("old array capacity releases = %v, want %v", released, want)
	}
	if len(values) != 3 || capacity != 4 || cap(values) != 4 {
		t.Fatalf("array length/capacity = %d/%d/%d, want 3/4/4", len(values), capacity, cap(values))
	}
	lease.Release()
	if len(released) != 3 {
		t.Fatalf("total array reservations released = %d, want 3", len(released))
	}
}

func TestParserArrayGrowthAdmissionFailurePreservesExistingValues(t *testing.T) {
	wantErr := errors.New("array growth rejected")
	calls := 0
	var releases int
	lease := newParserAllocationLease(func(parserAllocationUnits) (func(), error) {
		calls++
		if calls == 2 {
			return nil, wantErr
		}
		return func() { releases++ }, nil
	})
	p := newParserWithAllocationLease(nil, ParserOptions{}, lease)
	p.ctx = context.Background()

	var values Array
	capacity := 0
	var reservation func()
	var err error
	values, capacity, err = p.appendParserArrayValue(values, capacity, &reservation, Number(7))
	if err != nil {
		t.Fatal(err)
	}
	oldBacking := &values[0]
	got, gotCapacity, err := p.appendParserArrayValue(values, capacity, &reservation, Number(8))
	if !errors.Is(err, wantErr) {
		t.Fatalf("growth error = %v, want %v", err, wantErr)
	}
	if len(got) != 1 || gotCapacity != 1 || &got[0] != oldBacking || got[0] != Number(7) {
		t.Fatalf("failed growth changed array: len=%d cap=%d values=%#v", len(got), cap(got), got)
	}
	if releases != 1 {
		t.Fatalf("rolled-back reservations = %d, want 1", releases)
	}
	lease.Release()
	if releases != 1 {
		t.Fatalf("reservations released more than once: %d", releases)
	}
}

func TestParserRetainedNameAndStringCopiesReserveBytes(t *testing.T) {
	var admitted []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() {}, nil
	})
	name, err := copyBytesWithLeaseContext(context.Background(), []byte("name"), lease)
	if err != nil {
		t.Fatal(err)
	}
	value, err := copyStringWithLeaseContext(context.Background(), []byte("value"), lease)
	if err != nil {
		t.Fatal(err)
	}
	if string(name) != "name" || value != "value" {
		t.Fatalf("copied values = %q/%q", name, value)
	}
	if want := []parserAllocationUnits{4 * parserPAUByte, 5 * parserPAUByte}; !reflect.DeepEqual(admitted, want) {
		t.Fatalf("retained byte reservations = %v, want %v", admitted, want)
	}
	lease.Release()
}

func TestParserObjectGraphParseChargesNodesAndDictionaryEntries(t *testing.T) {
	var admitted []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() {}, nil
	})
	value, err := parseObjectContextWithAllocationLease(context.Background(), []byte("<< /A (x) /B (y) >>"), ParserOptions{}, lease)
	if err != nil {
		t.Fatalf("parse dictionary: %v", err)
	}
	dict, ok := value.(Dictionary)
	if !ok || len(dict) != 2 {
		t.Fatalf("parsed value = %#v, want two-entry Dictionary", value)
	}
	counts := make(map[parserAllocationUnits]int)
	for _, units := range admitted {
		counts[units]++
	}
	if counts[parserPAUMapEntry] != 2 {
		t.Fatalf("dictionary-entry reservations = %d, want 2", counts[parserPAUMapEntry])
	}
	if counts[parserPAUByte] != 4 {
		t.Fatalf("dictionary key/string byte reservations = %d, want 4", counts[parserPAUByte])
	}
	if counts[parserPAUMapHeader] < 1 {
		t.Fatal("dictionary map header was not reserved")
	}
	lease.Release()
}


func TestParserScalarObjectReservesObjectNode(t *testing.T) {
	var admitted []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() {}, nil
	})
	value, err := parseObjectContextWithAllocationLease(context.Background(), []byte("1"), ParserOptions{}, lease)
	if err != nil {
		t.Fatalf("parse scalar: %v", err)
	}
	if value != Number(1) {
		t.Fatalf("parsed value = %#v, want Number(1)", value)
	}
	count := 0
	for _, units := range admitted {
		if units == parserPAUObjectNode {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("object-node reservations = %d, want 1 (all admissions: %v)", count, admitted)
	}
	lease.Release()
}

func TestParserDictionaryEntryAdmissionFailureRollsBack(t *testing.T) {
	wantErr := errors.New("dictionary entry budget exhausted")
	calls := 0
	var releases int
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		calls++
		if units == parserPAUMapEntry {
			return nil, wantErr
		}
		return func() { releases++ }, nil
	})
	_, err := parseObjectContextWithAllocationLease(context.Background(), []byte("<< /A 1 >>"), ParserOptions{}, lease)
	if !errors.Is(err, wantErr) {
		t.Fatalf("parse error = %v, want %v", err, wantErr)
	}
	if calls < 2 || releases != calls-1 {
		t.Fatalf("admissions/releases = %d/%d, want one rejected admission and rollback of all prior reservations", calls, releases)
	}
	lease.Release()
	if releases != calls-1 {
		t.Fatalf("reservations released more than once: calls=%d releases=%d", calls, releases)
	}
}


func TestParserTokenDetachmentReservesRawAndBytesBeforeCopy(t *testing.T) {
	var admitted, released []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() { released = append(released, units) }, nil
	})
	raw := []byte("raw")
	decoded := []byte("value")
	token, err := detachTokenRawWithLeaseContext(context.Background(), Token{Raw: raw, Bytes: decoded}, lease)
	if err != nil {
		t.Fatalf("detach token: %v", err)
	}
	if !reflect.DeepEqual(admitted, []parserAllocationUnits{3, 5}) {
		t.Fatalf("token copy admissions = %v, want [3 5]", admitted)
	}
	raw[0] = 'X'
	decoded[0] = 'X'
	if string(token.Raw) != "raw" || string(token.Bytes) != "value" {
		t.Fatalf("detached token retained source bytes: Raw=%q Bytes=%q", token.Raw, token.Bytes)
	}
	lease.Release()
	wantReleases := []parserAllocationUnits{5, 3}
	if !reflect.DeepEqual(released, wantReleases) {
		t.Fatalf("token copy releases = %v, want reverse-order releases %v", released, wantReleases)
	}
}

func TestParserTokenSliceDetachmentChargesExactReplacementCapacity(t *testing.T) {
	var admitted []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() {}, nil
	})
	values := make([]Token, 1, 3)
	backing := values[:cap(values)]
	backing[0] = Token{Raw: []byte("12"), Bytes: []byte("12")}
	backing[1] = Token{Raw: []byte("tail-raw"), Bytes: []byte("tail-bytes")}
	backing[2] = Token{Raw: []byte("unused"), Bytes: []byte("unused")}
	tokens := map[string][]Token{"Nums": values}
	if err := detachTokenSliceMapRawWithLeaseContext(context.Background(), tokens, lease); err != nil {
		t.Fatalf("detach token slice map: %v", err)
	}
	detached := tokens["Nums"]
	if len(detached) != 1 || cap(detached) != 1 {
		t.Fatalf("detached token slice len/cap = %d/%d, want 1/1", len(detached), cap(detached))
	}
	want := []parserAllocationUnits{parserPAUTokenSlot, 2, 2}
	if !reflect.DeepEqual(admitted, want) {
		t.Fatalf("slice detachment admissions = %v, want %v", admitted, want)
	}
	lease.Release()
}

func TestParserTokenDetachmentAdmissionFailureRollsBack(t *testing.T) {
	wantErr := errors.New("token byte reservation rejected")
	var admitted, released []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		if len(admitted) == 2 {
			return nil, wantErr
		}
		return func() { released = append(released, units) }, nil
	})
	_, err := detachTokenRawWithLeaseContext(context.Background(), Token{
		Raw: []byte("raw"), Bytes: []byte("value"),
	}, lease)
	if !errors.Is(err, wantErr) {
		t.Fatalf("detachment error = %v, want %v", err, wantErr)
	}
	lease.Release()
	if !reflect.DeepEqual(admitted, []parserAllocationUnits{3, 5}) {
		t.Fatalf("token detachment admissions = %v, want [3 5]", admitted)
	}
	if !reflect.DeepEqual(released, []parserAllocationUnits{3}) {
		t.Fatalf("rolled-back reservations = %v, want [3]", released)
	}
}


func TestIndirectObjectTokenDetachmentRejectsBeforeCopyAndRollsBack(t *testing.T) {
	wantErr := errors.New("value token copy rejected")
	var admitted, released []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		if units == 4 {
			return nil, wantErr
		}
		return func() { released = append(released, units) }, nil
	})
	_, err := parseIndirectObjectWithAllocationLeaseContext(
		context.Background(),
		[]byte("7 0 obj null endobj"),
		ParserOptions{},
		true,
		nil,
		lease,
	)
	if !errors.Is(err, wantErr) {
		t.Fatalf("indirect object parse error = %v, want %v", err, wantErr)
	}
	lease.Release()
	if len(admitted) == 0 || admitted[len(admitted)-1] != 4 {
		t.Fatalf("last admission = %v, want value-token copy reservation 4", admitted)
	}
	if len(released) != len(admitted)-1 {
		t.Fatalf("released prior reservations = %d, admissions = %v releases = %v", len(released), admitted, released)
	}
}


func TestParserNestedIntegerMetadataKeyReservesOwnedBytes(t *testing.T) {
	var admitted []parserAllocationUnits
	lease := newParserAllocationLease(func(units parserAllocationUnits) (func(), error) {
		admitted = append(admitted, units)
		return func() {}, nil
	})
	value, err := parseObjectContextWithAllocationLease(
		context.Background(),
		[]byte("<< /Outer << /Inner 12 >> >>"),
		ParserOptions{},
		lease,
	)
	if err != nil {
		t.Fatalf("parse nested dictionary: %v", err)
	}
	dict, ok := value.(Dictionary)
	if !ok {
		t.Fatalf("parsed value = %T, want Dictionary", value)
	}
	_ = dict
	found := false
	for _, units := range admitted {
		if units == parserAllocationUnits(len("Outer.Inner")) {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("nested metadata key bytes were not reserved; admissions=%v", admitted)
	}
	lease.Release()
}
