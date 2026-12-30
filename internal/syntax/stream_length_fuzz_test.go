package syntax

import (
	"bytes"
	"strings"
	"testing"
)

const indirectStreamLengthFixturePrefix = "1 0 obj << /Length 2 0 R >>\nstream\nDATA\nendstream\nendobj\n"

func resolveIndirectStreamLengthFixture(value []byte) (Stream, error) {
	if len(value) > 4096 {
		return Stream{}, ErrResourceLimit
	}
	streamObject := []byte(indirectStreamLengthFixturePrefix)
	data := append([]byte(nil), streamObject...)
	lengthOffset := uint64(len(data))
	data = append(data, []byte("2 0 obj ")...)
	data = append(data, value...)
	data = append(data, []byte(" endobj\n")...)

	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{
			1: {Kind: XRefInUse, Offset: 0},
			2: {Kind: XRefInUse, Offset: lengthOffset},
		},
	}, ResolverOptions{
		InitialReadBytes:       64,
		MaxObjectBytes:         4096,
		MaxCachedBytes:         8192,
		MaxConcurrentReadBytes: 8192,
	})
	if err != nil {
		return Stream{}, err
	}
	object, err := resolver.Resolve(Reference{ObjectNumber: 1})
	if err != nil {
		return Stream{}, err
	}
	stream, ok := object.Value.(Stream)
	if !ok {
		return Stream{}, nil
	}
	return stream, nil
}

// FuzzObjectResolverIndirectStreamLength exercises indirect /Length lookup
// through the complete raw-object parser and XRef-backed resolver path.
func FuzzObjectResolverIndirectStreamLength(f *testing.F) {
	for _, value := range [][]byte{
		[]byte("4"),
		[]byte("+4"),
		[]byte("-4"),
		[]byte("4.00000000000000001"),
		[]byte("9223372036854775808"),
		[]byte("(not a number)"),
		[]byte("3 0 R"),
		[]byte("null"),
	} {
		f.Add(value)
	}
	f.Fuzz(func(t *testing.T, value []byte) {
		if len(value) > 4096 {
			t.Skip()
		}
		_, _ = resolveIndirectStreamLengthFixture(value)
	})
}

// TestObjectResolverIndirectStreamLengthFuzzSeeds locks exact integer
// acceptance and malformed indirect length-object rejection.
func TestObjectResolverIndirectStreamLengthFuzzSeeds(t *testing.T) {
	tests := []struct {
		name      string
		value     []byte
		wantError string
	}{
		{name: "exact integer", value: []byte("4")},
		{name: "explicit positive sign", value: []byte("+4")},
		{name: "negative integer", value: []byte("-4"), wantError: "must resolve to an integer within"},
		{name: "fraction rounded to integer", value: []byte("4.00000000000000001"), wantError: "must resolve to an integer within"},
		{name: "signed 64-bit overflow", value: []byte("9223372036854775808"), wantError: "must resolve to an integer within"},
		{name: "string object", value: []byte("(not a number)"), wantError: "must resolve to an integer within"},
		{name: "nested reference", value: []byte("3 0 R"), wantError: "must resolve to an integer within"},
		{name: "null object", value: []byte("null"), wantError: "must resolve to an integer within"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stream, err := resolveIndirectStreamLengthFixture(tc.value)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("resolve indirect stream length = %v, want error containing %q", err, tc.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolve indirect stream length: %v", err)
			}
			if !bytes.Equal(stream.Data, []byte("DATA")) {
				t.Fatalf("stream data = %q, want DATA", stream.Data)
			}
		})
	}
}
