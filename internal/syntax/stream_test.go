package syntax

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestParseIndirectStreamUsesDeclaredLength(t *testing.T) {
	payload := []byte{'A', 0, 'B', ' ', 'e', 'n', 'd', 's', 't', 'r', 'e', 'a', 'm', 0xff}
	src := []byte(fmt.Sprintf("7 0 obj\n<< /Length %d >>\nstream\r\n", len(payload)))
	src = append(src, payload...)
	src = append(src, []byte("\r\nendstream\nendobj")...)
	got, err := ParseIndirectObject(src, ParserOptions{})
	if err != nil {
		t.Fatal(err)
	}
	stream, ok := got.Value.(Stream)
	if !ok {
		t.Fatalf("value type = %T", got.Value)
	}
	if string(stream.Data) != string(payload) {
		t.Fatalf("stream bytes = %v, want %v", stream.Data, payload)
	}
	if string(stream.Data[4:13]) != "endstream" {
		t.Fatalf("test payload did not retain embedded endstream marker: %q", stream.Data)
	}
	if stream.DataOffset <= got.Offset || got.End <= stream.DataOffset {
		t.Fatalf("invalid source offsets: %#v", got)
	}
}

func TestParseStreamLengthAndBoundaryFailures(t *testing.T) {
	cases := []string{
		"1 0 obj << /Length 3 >> stream\nabcX\nendstream endobj",
		"1 0 obj << /Length -1 >>\nstream\nabc\nendstream endobj",
		"1 0 obj << /Length 3 0 R >>\nstream\nabc\nendstream endobj",
		"1 0 obj << /Length 999 >>\nstream\nabc\nendstream endobj",
		"1 0 obj << /Length 3 >>\nstream\nabc\nendstreamX endobj",
	}
	for _, src := range cases {
		if _, err := ParseIndirectObject([]byte(src), ParserOptions{MaxStreamBytes: 32}); err == nil {
			t.Errorf("expected stream error for %q", src)
		}
	}
}

func TestParseStreamEnforcesConfiguredLimit(t *testing.T) {
	src := []byte("1 0 obj << /Length 4 >>\nstream\ndata\nendstream endobj")
	if _, err := ParseIndirectObject(src, ParserOptions{MaxStreamBytes: 3}); err == nil {
		t.Fatal("expected stream byte budget error")
	}
}

func TestParseStreamLengthRejectsRoundedIntegerBudgetByErrorsIs(t *testing.T) {
	// On 64-bit platforms these values are exactly representable as float64,
	// while converting the configured integer budget to float64 rounds it up.
	const budget int64 = 9007199254740995
	const declared int64 = 9007199254740996
	if int64(^uint(0)>>1) < declared {
		t.Skip("requires an int type wide enough for the test values")
	}
	src := []byte(fmt.Sprintf("1 0 obj << /Length %d >>\nstream\nx", declared))
	_, err := ParseIndirectObject(src, ParserOptions{MaxStreamBytes: int(budget)})
	if !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("parse error = %v, want ErrResourceLimit", err)
	}
}

func TestObjectResolverSupportsIndirectStreamLength(t *testing.T) {
	payload := []byte("stream payload with endstream inside: endstream!")
	lengthObject := fmt.Sprintf("8 0 obj %d endobj\n", len(payload))
	streamObject := fmt.Sprintf("7 0 obj\n<< /Length 8 0 R >>\nstream\n%s\nendstream\nendobj\n", payload)
	data := []byte(lengthObject + streamObject)
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: uint64(len(lengthObject))},
		8: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{})
	if err != nil { t.Fatal(err) }
	got, err := resolver.Resolve(Reference{ObjectNumber: 7})
	if err != nil { t.Fatal(err) }
	stream, ok := got.Value.(Stream)
	if !ok { t.Fatalf("resolved value type = %T", got.Value) }
	if !bytes.Equal(stream.Data, payload) { t.Fatalf("stream data = %q, want %q", stream.Data, payload) }
	if stream.DataOffset != len(lengthObject)+strings.Index(streamObject, string(payload)) { t.Fatalf("stream data offset = %d", stream.DataOffset) }
}

func TestObjectResolverRejectsNonNumericIndirectStreamLength(t *testing.T) {
	lengthObject := "8 0 obj (not a number) endobj\n"
	streamObject := "7 0 obj << /Length 8 0 R >> stream\nabc\nendstream endobj"
	data := []byte(lengthObject + streamObject)
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: uint64(len(lengthObject))},
		8: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{})
	if err != nil { t.Fatal(err) }
	if _, err := resolver.Resolve(Reference{ObjectNumber: 7}); err == nil || !strings.Contains(err.Error(), "must resolve to an integer") { t.Fatalf("resolve error = %v", err) }
}

func TestParseStreamRejectsFractionalLengthRoundedToInteger(t *testing.T) {
	src := []byte("1 0 obj << /Length 1.00000000000000001 >>\nstream\nx\nendstream endobj")
	if _, err := ParseIndirectObject(src, ParserOptions{}); err == nil || !strings.Contains(err.Error(), "exact non-negative integer") {
		t.Fatalf("ParseIndirectObject error = %v, want exact /Length token rejection", err)
	}
}

func TestObjectResolverRejectsFractionalIndirectLengthRoundedToInteger(t *testing.T) {
	lengthObject := "8 0 obj 1.00000000000000001 endobj\n"
	streamObject := "7 0 obj << /Length 8 0 R >> stream\nx\nendstream endobj"
	data := []byte(lengthObject + streamObject)
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: uint64(len(lengthObject))},
		8: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{})
	if err != nil { t.Fatal(err) }
	if _, err := resolver.Resolve(Reference{ObjectNumber: 7}); err == nil || !strings.Contains(err.Error(), "must resolve to an integer") {
		t.Fatalf("Resolve error = %v, want exact indirect /Length token rejection", err)
	}
}

func TestParseStreamLengthRejectsFloat64IntBoundaryBeforeConversion(t *testing.T) {
	// float64(MaxInt) rounds to 2^63 on 64-bit platforms. Converting this
	// declared length directly to int can therefore wrap to a negative value.
	src := []byte("1 0 obj << /Length 9223372036854775808 >>\nstream\nx")
	_, err := ParseIndirectObject(src, ParserOptions{MaxStreamBytes: int(^uint(0) >> 1)})
	if err == nil {
		t.Fatal("expected oversized stream length to be rejected before int conversion")
	}
}


func TestParsedStreamOwnershipSeparatesMetadataFromSourceWindow(t *testing.T) {
	source := []byte("1 0 obj\n<< /Length 4 /Filter /FlateDecode >>\nstream\nDATA\nendstream\nendobj")
	got, err := ParseIndirectObject(source, ParserOptions{})
	if err != nil {
		t.Fatal(err)
	}
	stream, ok := got.Value.(Stream)
	if !ok {
		t.Fatalf("value type = %T", got.Value)
	}

	filterOffset := bytes.Index(source, []byte("FlateDecode"))
	lengthOffset := bytes.Index(source, []byte("4"))
	payloadOffset := bytes.Index(source, []byte("DATA"))
	if filterOffset < 0 || lengthOffset < 0 || payloadOffset < 0 {
		t.Fatal("test source is missing an expected token")
	}

	// Parsed stream data intentionally aliases the caller's input, but decoded
	// dictionary values and retained token spellings must own their bytes.
	source[filterOffset] = 'X'
	source[lengthOffset] = '9'
	source[payloadOffset] = 'X'

	filter, ok := stream.Dictionary["Filter"].(Name)
	if !ok || string(filter) != "FlateDecode" {
		t.Fatalf("Filter = %q (%T), want detached /FlateDecode name", filter, stream.Dictionary["Filter"])
	}
	if token := stream.IntegerTokens["Length"]; string(token.Raw) != "4" {
		t.Fatalf("Length token raw = %q, want detached 4", token.Raw)
	}
	if string(stream.Data) != "XATA" {
		t.Fatalf("stream data = %q, want source-alias observation XATA", stream.Data)
	}
}

func TestObjectResolverStreamDataDoesNotAliasSourceBuffer(t *testing.T) {
	source := []byte("1 0 obj\n<< /Length 4 >>\nstream\nDATA\nendstream\nendobj")
	resolver, err := NewObjectResolver(bytes.NewReader(source), int64(len(source)), XRefTable{
		Entries: map[uint32]XRefEntry{
			1: {Kind: XRefInUse, Offset: 0},
		},
	}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	got, err := resolver.Resolve(Reference{ObjectNumber: 1})
	if err != nil {
		t.Fatal(err)
	}
	stream, ok := got.Value.(Stream)
	if !ok {
		t.Fatalf("value type = %T", got.Value)
	}
	payloadOffset := bytes.Index(source, []byte("DATA"))
	if payloadOffset < 0 {
		t.Fatal("test source is missing stream payload")
	}
	source[payloadOffset] = 'X'
	if string(stream.Data) != "DATA" {
		t.Fatalf("resolved stream data changed with source buffer: %q", stream.Data)
	}
}


func TestObjectResolverStreamDataLeaseSurvivesClose(t *testing.T) {
	source := []byte("1 0 obj\n<< /Length 4 >>\nstream\nDATA\nendstream\nendobj")
	var admitted, released uint64
	resolver, err := NewObjectResolver(bytes.NewReader(source), int64(len(source)), XRefTable{
		Entries: map[uint32]XRefEntry{
			1: {Kind: XRefInUse, Offset: 0},
		},
	}, ResolverOptions{
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted += units
			return func() { released += units }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	got, release, err := resolver.ResolveWithLease(Reference{ObjectNumber: 1})
	if err != nil {
		t.Fatal(err)
	}
	if release == nil {
		t.Fatal("successful stream resolution returned nil lease")
	}
	stream, ok := got.Value.(Stream)
	if !ok {
		release()
		t.Fatalf("value type = %T", got.Value)
	}
	if string(stream.Data) != "DATA" {
		release()
		t.Fatalf("stream data = %q, want DATA", stream.Data)
	}
	if admitted == released {
		release()
		t.Fatal("stream parser allocations were not retained before Close")
	}

	if err := resolver.Close(); err != nil {
		release()
		t.Fatalf("Close resolver: %v", err)
	}
	if admitted == released {
		release()
		t.Fatal("Close released stream parser allocations despite caller lease")
	}
	if string(stream.Data) != "DATA" {
		release()
		t.Fatalf("stream data after Close = %q, want DATA", stream.Data)
	}

	release()
	release()
	if admitted != released {
		t.Fatalf("parser allocation units after idempotent release: admitted=%d released=%d", admitted, released)
	}
}
