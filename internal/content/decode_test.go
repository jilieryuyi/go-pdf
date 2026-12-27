package content

import (
	"bytes"
	"compress/zlib"
	"encoding/ascii85"
	"encoding/hex"
	"errors"
	"testing"
	"sync"
)

func TestDecodeASCIIHex(t *testing.T) {
	got, err := Decode([]byte("61 62 6>"), []Filter{{Name:"ASCIIHexDecode"}}, 16)
	if err != nil { t.Fatal(err) }
	if string(got) != "ab`" { t.Fatalf("decoded = %q", got) }
}

func TestDecodeASCII85(t *testing.T) {
	input := []byte("Hello world!")
	encoded := make([]byte, ascii85.MaxEncodedLen(len(input)))
	n := ascii85.Encode(encoded, input)
	encoded = append(encoded[:n], '~', '>')
	got, err := Decode(encoded, []Filter{{Name:"ASCII85Decode"}}, 64)
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(got, input) { t.Fatalf("decoded = %q", got) }
}

func TestDecodeFlateAndBudget(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	_, _ = writer.Write([]byte("bounded payload"))
	if err := writer.Close(); err != nil { t.Fatal(err) }
	got, err := Decode(encoded.Bytes(), []Filter{{Name:"FlateDecode"}}, 64)
	if err != nil { t.Fatal(err) }
	if string(got) != "bounded payload" { t.Fatalf("decoded = %q", got) }
	if _, err := Decode(encoded.Bytes(), []Filter{{Name:"FlateDecode"}}, 4); err == nil { t.Fatal("expected decoded-byte budget error") }
}

func TestDecodePredictors(t *testing.T) {
	tests := []struct {
		name string
		input []byte
		filter Filter
		want []byte
	}{
		{"TIFF", []byte{1,1,1}, Filter{Predictor:2,Colors:1,Columns:3,BitsPerComponent:8}, []byte{1,2,3}},
		{"PNG fixed Sub", []byte{10,10,10}, Filter{Predictor:11,Colors:1,Columns:3,BitsPerComponent:8}, []byte{10,20,30}},
		{"PNG optimum Sub", []byte{1,10,10,10}, Filter{Predictor:15,Colors:1,Columns:3,BitsPerComponent:8}, []byte{10,20,30}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := applyPredictor(test.input, test.filter)
			if err != nil { t.Fatal(err) }
			if !bytes.Equal(got, test.want) { t.Fatalf("decoded %v, want %v", got, test.want) }
		})
	}
}

func TestDecodeRunLength(t *testing.T) {
	// Literal run "ABC", repeated run "xxx", then the required EOD marker.
	input := []byte{2, 'A', 'B', 'C', 254, 'x', 128}
	got, err := Decode(input, []Filter{{Name: "RunLengthDecode"}}, 16)
	if err != nil { t.Fatal(err) }
	if string(got) != "ABCxxx" { t.Fatalf("decoded = %q, want ABCxxx", got) }

	got, err = Decode([]byte{0, 'z', 128}, []Filter{{Name: "RL"}}, 1)
	if err != nil { t.Fatal(err) }
	if string(got) != "z" { t.Fatalf("decoded = %q, want z", got) }
}

func TestDecodeRunLengthRejectsMalformedAndOversizedStreams(t *testing.T) {
	tests := []struct {
		name string
		input []byte
		limit int64
	}{
		{"missing EOD", []byte{0, 'a'}, 8},
		{"truncated literal", []byte{2, 'a'}, 8},
		{"truncated repeat", []byte{129}, 8},
		{"decoded-byte budget", []byte{2, 'a', 'b', 'c', 128}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Decode(tt.input, []Filter{{Name: "RunLengthDecode"}}, tt.limit); err == nil {
				t.Fatal("expected decoding error")
			}
		})
	}
}

func TestDecodeRunLengthReservesExactOutputBeforeAllocation(t *testing.T) {
	input := []byte{2, 'A', 'B', 'C', 254, 'x', 128}
	var reserved int64
	calls := 0
	reserve := func(size int64) (func(), error) {
		calls++
		reserved += size
		return func() { reserved -= size }, nil
	}
	got, err := DecodeWithBudget(input, []Filter{{Name: "RunLengthDecode"}}, 16, reserve)
	if err != nil { t.Fatal(err) }
	if string(got) != "ABCxxx" { t.Fatalf("decoded = %q", got) }
	if calls != 1 { t.Fatalf("reservation calls = %d, want 1", calls) }
	if reserved != 0 { t.Fatalf("budget leaked %d bytes", reserved) }
}

func TestDecodeRejectsMalformedAndUnsupportedFilters(t *testing.T) {
	if _, err := Decode([]byte("61"), []Filter{{Name:"ASCIIHexDecode"}}, 16); err == nil { t.Fatal("expected missing ASCIIHex terminator") }
	if _, err := Decode([]byte("61>junk"), []Filter{{Name:"ASCIIHexDecode"}}, 16); err == nil { t.Fatal("expected trailing ASCIIHex data rejection") }
	if _, err := Decode([]byte("61>junk"), []Filter{{Name:"ASCII85Decode"}}, 16); err == nil { t.Fatal("expected missing ASCII85 terminator rejection") }
	if _, err := Decode([]byte("data"), []Filter{{Name:"LZWDecode"}}, 16); err == nil { t.Fatal("expected unsupported filter") }
	if _, err := Decode([]byte("data"), nil, 0); err == nil { t.Fatal("expected invalid budget") }
}


func TestDecodeWithBudgetTracksIntermediateFilterBuffers(t *testing.T) {
	payload := []byte("multi-filter payload")
	ascii85Encoded := make([]byte, ascii85.MaxEncodedLen(len(payload)))
	n := ascii85.Encode(ascii85Encoded, payload)
	ascii85Encoded = append(ascii85Encoded[:n], '~', '>')
	hexEncoded := make([]byte, hex.EncodedLen(len(ascii85Encoded)))
	hex.Encode(hexEncoded, ascii85Encoded)
	hexEncoded = append(hexEncoded, '>')

	used, peak, reservations := int64(0), int64(0), 0
	reserve := func(n int64) (func(), error) {
		used += n
		reservations++
		if used > peak { peak = used }
		var released bool
		return func() { if !released { used -= n; released = true } }, nil
	}
	got, err := DecodeWithBudget(hexEncoded, []Filter{{Name:"ASCIIHexDecode"},{Name:"ASCII85Decode"}}, 128, reserve)
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(got, payload) { t.Fatalf("decoded = %q, want %q", got, payload) }
	if reservations != 2 { t.Fatalf("reservations = %d, want 2", reservations) }
	if peak <= int64(len(payload)) { t.Fatalf("peak accounting = %d, expected overlapping filter buffers", peak) }
	if used != 0 { t.Fatalf("budget leaked %d bytes", used) }
}

func TestDecodeWithBudgetTracksPredictorOverlap(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte{10, 10, 10}); err != nil { t.Fatal(err) }
	if err := writer.Close(); err != nil { t.Fatal(err) }
	used, peak := int64(0), int64(0)
	reserve := func(n int64) (func(), error) {
		used += n
		if used > peak { peak = used }
		return func() { used -= n }, nil
	}
	got, err := DecodeWithBudget(encoded.Bytes(), []Filter{{Name:"FlateDecode", Predictor:11, Colors:1, Columns:3, BitsPerComponent:8}}, 64, reserve)
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(got, []byte{10,20,30}) { t.Fatalf("decoded = %v", got) }
	if peak < 6 { t.Fatalf("peak reserved bytes = %d, want both predictor buffers", peak) }
	if used != 0 { t.Fatalf("budget leaked %d bytes", used) }
}

func TestDecodeWithBudgetReleasesOnReservationFailure(t *testing.T) {
	payload := []byte("failure cleanup")
	ascii85Encoded := make([]byte, ascii85.MaxEncodedLen(len(payload)))
	n := ascii85.Encode(ascii85Encoded, payload)
	ascii85Encoded = append(ascii85Encoded[:n], '~', '>')
	encoded := make([]byte, hex.EncodedLen(len(ascii85Encoded)))
	hex.Encode(encoded, ascii85Encoded)
	encoded = append(encoded, '>')
	used, calls := int64(0), 0
	reserve := func(n int64) (func(), error) {
		calls++
		if calls == 2 { return nil, errors.New("budget exhausted") }
		used += n
		return func() { used -= n }, nil
	}
	if _, err := DecodeWithBudget(encoded, []Filter{{Name:"ASCIIHexDecode"},{Name:"ASCII85Decode"}}, 128, reserve); err == nil {
		t.Fatal("expected intermediate-buffer reservation failure")
	}
	if used != 0 { t.Fatalf("budget leaked %d bytes", used) }
}


func TestDecodeWithBudgetReservesBeforeFlateAllocation(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte("not decoded when reservation fails")); err != nil { t.Fatal(err) }
	if err := writer.Close(); err != nil { t.Fatal(err) }
	calls := 0
	wantErr := errors.New("document decoded-byte budget exhausted")
	reserve := func(n int64) (func(), error) {
		calls++
		if n <= 0 || n > 65 { t.Fatalf("reserved bytes = %d, want a positive initial capacity no greater than limit plus one (65)", n) }
		return nil, wantErr
	}
	if _, err := DecodeWithBudget(encoded.Bytes(), []Filter{{Name:"FlateDecode"}}, 64, reserve); !errors.Is(err, wantErr) {
		t.Fatalf("DecodeWithBudget error = %v, want reservation error", err)
	}
	if calls != 1 { t.Fatalf("reservation calls = %d, want 1", calls) }
}


func TestDecodeWithBudgetTracksFlateBufferGrowth(t *testing.T) {
	payload := bytes.Repeat([]byte("flate-growth-"), 12000)
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write(payload); err != nil { t.Fatal(err) }
	if err := writer.Close(); err != nil { t.Fatal(err) }

	used, peak, reservations := int64(0), int64(0), 0
	reserve := func(n int64) (func(), error) {
		used += n
		reservations++
		if used > peak { peak = used }
		var once sync.Once
		return func() { once.Do(func() { used -= n }) }, nil
	}
	got, err := DecodeWithBudget(encoded.Bytes(), []Filter{{Name:"FlateDecode"}}, int64(len(payload)+1), reserve)
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(got, payload) { t.Fatal("Flate output differs from source payload") }
	if reservations < 2 { t.Fatalf("reservations = %d, want multiple buffer growth reservations", reservations) }
	if peak <= int64(len(payload)) { t.Fatalf("peak reservation = %d, want old/new backing-array overlap", peak) }
	if used != 0 { t.Fatalf("budget leaked %d bytes", used) }
}
