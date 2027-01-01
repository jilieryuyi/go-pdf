package content

import (
	"bytes"
	"context"
	"compress/lzw"
	"compress/zlib"
	"encoding/ascii85"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)



type panicErrContext struct {
	context.Context
	calls int
	panicAt int
}

func (ctx *panicErrContext) Err() error {
	ctx.calls++
	if ctx.calls == ctx.panicAt { panic("content Context.Err panic") }
	return ctx.Context.Err()
}

type countErrContext struct {
	context.Context
	calls int
}

func (ctx *countErrContext) Err() error {
	ctx.calls++
	return ctx.Context.Err()
}

func TestDecodeWithBudgetLeaseReleasesPredictorBufferWhenContextPanics(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte{10, 10, 10}); err != nil { t.Fatal(err) }
	if err := writer.Close(); err != nil { t.Fatal(err) }

	ctx := &panicErrContext{Context: context.Background()}
	var used int64
	reservations := 0
	reserve := func(size int64) (func(), error) {
		reservations++
		used += size
		if reservations == 2 {
			// The next Context.Err call occurs after the predictor lease is acquired.
			ctx.panicAt = ctx.calls + 1
		}
		return func() { used -= size }, nil
	}

	func() {
		defer func() {
			if got := recover(); got != "content Context.Err panic" {
				t.Fatalf("panic = %v, want content Context.Err panic", got)
			}
		}()
		_, _, _ = DecodeWithBudgetLeaseContext(ctx, encoded.Bytes(), []Filter{{
			Name: "FlateDecode", Predictor: 11, Colors: 1, Columns: 3, BitsPerComponent: 8,
		}}, 64, reserve)
	}()
	if reservations != 2 { t.Fatalf("reservations = %d, want filter and predictor buffers", reservations) }
	if used != 0 { t.Fatalf("decoded-byte usage after Context.Err panic = %d, want 0", used) }
}

func TestDecodeWithBudgetLeaseReleasesRunLengthBufferWhenContextPanics(t *testing.T) {
	ctx := &panicErrContext{Context: context.Background()}
	var used int64
	reserve := func(size int64) (func(), error) {
		used += size
		ctx.panicAt = ctx.calls + 1
		return func() { used -= size }, nil
	}
	func() {
		defer func() {
			if got := recover(); got != "content Context.Err panic" {
				t.Fatalf("panic = %v, want content Context.Err panic", got)
			}
		}()
		_, _, _ = DecodeWithBudgetLeaseContext(ctx, []byte{2, 'A', 'B', 'C', 128}, []Filter{{Name: "RunLengthDecode"}}, 16, reserve)
	}()
	if used != 0 { t.Fatalf("decoded-byte usage after Context.Err panic = %d, want 0", used) }
}

func TestDecodeWithBudgetLeaseReleasesFlateBufferWhenContextPanics(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write(bytes.Repeat([]byte("flate"), 1024)); err != nil { t.Fatal(err) }
	if err := writer.Close(); err != nil { t.Fatal(err) }

	ctx := &panicErrContext{Context: context.Background()}
	var used int64
	reserve := func(size int64) (func(), error) {
		used += size
		ctx.panicAt = ctx.calls + 1
		return func() { used -= size }, nil
	}
	func() {
		defer func() {
			if got := recover(); got != "content Context.Err panic" {
				t.Fatalf("panic = %v, want content Context.Err panic", got)
			}
		}()
		_, _, _ = DecodeWithBudgetLeaseContext(ctx, encoded.Bytes(), []Filter{{Name: "FlateDecode"}}, 16*1024, reserve)
	}()
	if used != 0 { t.Fatalf("decoded-byte usage after Context.Err panic = %d, want 0", used) }
}

func TestDecodeWithBudgetLeaseContextReleasesUnfilteredBufferOnContextPanic(t *testing.T) {
	used := int64(0)
	reserve := func(size int64) (func(), error) {
		used += size
		return func() { used -= size }, nil
	}
	ctx := &panicErrContext{Context: context.Background(), panicAt: 2}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _, _ = DecodeWithBudgetLeaseContext(ctx, bytes.Repeat([]byte{'x'}, 64*1024), nil, 64*1024, reserve)
	}()
	if recovered != "content Context.Err panic" {
		t.Fatalf("DecodeWithBudgetLeaseContext panic = %v, want injected Context.Err panic", recovered)
	}
	if used != 0 {
		t.Fatalf("unfiltered decoded-byte lease after Context.Err panic = %d, want 0", used)
	}
}

type cancelAfterChecksContext struct {
	context.Context
	remaining int
}

func (ctx *cancelAfterChecksContext) Err() error {
	if ctx.remaining <= 0 { return context.Canceled }
	ctx.remaining--
	return nil
}


func TestASCIIHexOutputCapacityContextObservesCancellation(t *testing.T) {
	input := bytes.Repeat([]byte{'1'}, 40*1024)
	ctx := &cancelAfterChecksContext{Context: context.Background(), remaining: 1}
	if _, err := asciiHexOutputCapacityContext(ctx, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("asciiHexOutputCapacityContext error = %v, want context.Canceled", err)
	}
}

func TestASCII85OutputCapacityContextObservesCancellation(t *testing.T) {
	input := bytes.Repeat([]byte{'!'}, 40*1024)
	ctx := &cancelAfterChecksContext{Context: context.Background(), remaining: 1}
	if _, err := ascii85OutputCapacityContext(ctx, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("ascii85OutputCapacityContext error = %v, want context.Canceled", err)
	}
}

func TestASCII85TerminatorContextObservesCancellationDuringPayloadSearch(t *testing.T) {
	input := bytes.Repeat([]byte{'!'}, 40*1024)
	ctx := &cancelAfterChecksContext{Context: context.Background(), remaining: 1}
	if _, _, err := ascii85TerminatorContext(ctx, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("ascii85TerminatorContext payload search error = %v, want context.Canceled", err)
	}
}

func TestASCII85TerminatorContextObservesCancellationDuringWhitespaceSearch(t *testing.T) {
	input := append([]byte{'~'}, bytes.Repeat([]byte{' '}, 40*1024)...)
	input = append(input, '>')
	ctx := &cancelAfterChecksContext{Context: context.Background(), remaining: 1}
	if _, _, err := ascii85TerminatorContext(ctx, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("ascii85TerminatorContext whitespace search error = %v, want context.Canceled", err)
	}
}

func TestFilterOutputReservationContextObservesCancellationBeforeReservation(t *testing.T) {
	for _, tt := range []struct {
		name string
		filter Filter
		input []byte
	}{
		{name: "ASCIIHex", filter: Filter{Name: "ASCIIHexDecode"}, input: bytes.Repeat([]byte{'1'}, 40*1024)},
		{name: "ASCII85", filter: Filter{Name: "ASCII85Decode"}, input: bytes.Repeat([]byte{'!'}, 40*1024)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := &cancelAfterChecksContext{Context: context.Background(), remaining: 1}
			_, err := filterOutputReservationContext(ctx, tt.filter, tt.input, 1<<20)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("filterOutputReservationContext error = %v, want context.Canceled", err)
			}
			decodeCtx := &cancelAfterChecksContext{Context: context.Background(), remaining: 3}
			reserved := false
			reserve := func(int64) (func(), error) { reserved = true; return func(){}, nil }
			_, _, decodeErr := DecodeWithBudgetLeaseContext(decodeCtx, tt.input, []Filter{tt.filter}, 1<<20, reserve)
			if !errors.Is(decodeErr, context.Canceled) {
				t.Fatalf("DecodeWithBudgetLeaseContext error = %v, want context.Canceled", decodeErr)
			}
			if reserved {
				t.Fatal("decoder reserved output bytes after preflight cancellation")
			}
		})
	}
}

func TestDecodeWithBudgetLeaseContextReleasesRunLengthBufferOnCancellation(t *testing.T) {
	ctx := &cancelAfterChecksContext{Context: context.Background(), remaining: 4}
	used := int64(0)
	reserve := func(size int64) (func(), error) {
		used += size
		return func() { used -= size }, nil
	}
	_, release, err := DecodeWithBudgetLeaseContext(ctx, []byte{254, 'A', 128}, []Filter{{Name: "RunLengthDecode"}}, 16, reserve)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("DecodeWithBudgetLeaseContext error = %v, want context.Canceled", err)
	}
	if release != nil {
		t.Fatal("canceled decode returned a final-buffer lease")
	}
	if used != 0 {
		t.Fatalf("decoded-byte lease leaked after cancellation: used=%d, want 0", used)
	}
}

func TestDecodeWithBudgetLeaseCopiesUnfilteredInputWithExactCapacity(t *testing.T) {
	input := []byte{10, 20, 30}
	var reserved int64
	reserve := func(size int64) (func(), error) {
		reserved += size
		return func() { reserved -= size }, nil
	}

	decoded, release, err := DecodeWithBudgetLease(input, nil, 3, reserve)
	if err != nil {
		t.Fatalf("DecodeWithBudgetLease returned error: %v", err)
	}
	if release == nil {
		t.Fatal("unfiltered decoded buffer has no lease release function")
	}
	if len(decoded) != len(input) || cap(decoded) != len(decoded) {
		t.Fatalf("decoded length/capacity = %d/%d, want %d/%d", len(decoded), len(decoded), len(input), len(input))
	}
	if reserved != int64(len(decoded)) {
		t.Fatalf("reserved bytes = %d, want %d", reserved, len(decoded))
	}
	input[0] = 99
	if decoded[0] != 10 {
		t.Fatal("unfiltered output aliases caller input")
	}
	release()
	if reserved != 0 {
		t.Fatalf("reserved bytes after release = %d, want 0", reserved)
	}
}

func TestDecodeASCIIHex(t *testing.T) {
	got, err := Decode([]byte("61 62 6>"), []Filter{{Name:"ASCIIHexDecode"}}, 16)
	if err != nil { t.Fatal(err) }
	if string(got) != "ab`" { t.Fatalf("decoded = %q", got) }
}

func TestDecodeASCIIHexReservationIgnoresPDFWhitespace(t *testing.T) {
	for _, input := range []string{"6 1 >", "\x006\n1\t>"} {
		t.Run(fmt.Sprintf("% x", []byte(input)), func(t *testing.T) {
			reserved := int64(0)
			reserve := func(size int64) (func(), error) {
				if size > 1 {
					return nil, fmt.Errorf("reservation %d exceeds available one-byte budget", size)
				}
				reserved += size
				return func() { reserved -= size }, nil
			}
			got, err := DecodeWithBudget([]byte(input), []Filter{{Name: "ASCIIHexDecode"}}, 1, reserve)
			if err != nil {
				t.Fatalf("DecodeWithBudget rejected valid whitespace-separated hex: %v", err)
			}
			if !bytes.Equal(got, []byte{'a'}) {
				t.Fatalf("decoded = %v, want byte 0x61", got)
			}
			if cap(got) != 1 {
				t.Fatalf("decoded capacity = %d, want exact one-byte allocation", cap(got))
			}
			if reserved != 0 {
				t.Fatalf("reserved bytes after decode = %d, want 0", reserved)
			}
		})
	}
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

func TestDecodeASCII85ZeroShorthandExpandsWithinBudget(t *testing.T) {
	input := []byte("z z~>")
	var used, peak int64
	reserve := func(size int64) (func(), error) {
		used += size
		if used > peak { peak = used }
		return func() { used -= size }, nil
	}
	got, err := DecodeWithBudget(input, []Filter{{Name: "ASCII85Decode"}}, 8, reserve)
	if err != nil { t.Fatalf("DecodeWithBudget returned error: %v", err) }
	if !bytes.Equal(got, make([]byte, 8)) {
		t.Fatalf("decoded = %v, want eight zero bytes", got)
	}
	if peak != 8 {
		t.Fatalf("peak reserved = %d, want exact eight-byte output capacity", peak)
	}
	if used != 0 {
		t.Fatalf("reserved after decode = %d, want 0", used)
	}
}

func TestDecodeASCII85PartialTuplesWithinExactBudget(t *testing.T) {
	tests := []struct {
		input string
		want  []byte
	}{
		{"!!~>", []byte{0}},
		{"!!!~>", []byte{0, 0}},
		{"!!!!~>", []byte{0, 0, 0}},
		{"!!!!!!!~>", []byte{0, 0, 0, 0, 0}},
		{"!!!!!!!!~>", []byte{0, 0, 0, 0, 0, 0}},
		{"z!!~>", []byte{0, 0, 0, 0, 0}},
		{"!!!!!z!!~>", []byte{0, 0, 0, 0, 0, 0, 0, 0, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, err := Decode([]byte(tt.input), []Filter{{Name: "ASCII85Decode"}}, int64(len(tt.want)))
			if err != nil { t.Fatalf("Decode returned error: %v", err) }
			if !bytes.Equal(got, tt.want) { t.Fatalf("decoded = %v, want %v", got, tt.want) }
		})
	}
}

func TestDecodeASCII85RejectsNonWhitespaceControlBytes(t *testing.T) {
	for _, input := range []string{"\x01!!!!~>", "!!!!~>\x01"} {
		t.Run(fmt.Sprintf("% x", []byte(input)), func(t *testing.T) {
			if _, err := Decode([]byte(input), []Filter{{Name: "ASCII85Decode"}}, 16); err == nil {
				t.Fatalf("Decode accepted non-whitespace control byte in %q", input)
			}
		})
	}
}

func TestDecodeASCII85ReservationIgnoresWhitespaceInEODMarker(t *testing.T) {
	input := []byte("!!!!~ \n>")
	reserved := int64(0)
	reserve := func(size int64) (func(), error) {
		if size > 3 {
			return nil, fmt.Errorf("reservation %d exceeds available 3-byte budget", size)
		}
		reserved += size
		return func() { reserved -= size }, nil
	}
	got, err := DecodeWithBudget(input, []Filter{{Name: "ASCII85Decode"}}, 4, reserve)
	if err != nil {
		t.Fatalf("DecodeWithBudget rejected valid whitespace-separated EOD: %v", err)
	}
	if !bytes.Equal(got, []byte{0, 0, 0}) {
		t.Fatalf("decoded = %v, want three zero bytes", got)
	}
	if reserved != 0 {
		t.Fatalf("reserved bytes after decode = %d, want 0", reserved)
	}
}

func TestDecodeASCII85AcceptsPDFNullWhitespace(t *testing.T) {
	for _, input := range []string{
		"\x00!!!!~>",
		"!!\x00!!~>",
		"!!!!\x00~>",
		"!!!!~\x00>",
		"!!!!~>\x00",
	} {
		t.Run(fmt.Sprintf("% x", []byte(input)), func(t *testing.T) {
			got, err := Decode([]byte(input), []Filter{{Name: "ASCII85Decode"}}, 4)
			if err != nil {
				t.Fatalf("Decode rejected PDF NUL whitespace: %v", err)
			}
			if !bytes.Equal(got, []byte{0, 0, 0}) {
				t.Fatalf("decoded = %v, want three zero bytes", got)
			}
		})
	}
}

func TestDecodeASCII85AcceptsDefinedWhitespace(t *testing.T) {
	input := []byte("\t!!\n!!\f~>\r ")
	got, err := Decode(input, []Filter{{Name: "ASCII85Decode"}}, 4)
	if err != nil { t.Fatalf("Decode rejected ASCII85 whitespace: %v", err) }
	if !bytes.Equal(got, []byte{0, 0, 0}) {
		t.Fatalf("decoded = %v, want three zero bytes", got)
	}
}

func TestDecodeASCII85RejectsOutputBeyondExactBudget(t *testing.T) {
	_, err := Decode([]byte("!!!!!!!~>"), []Filter{{Name: "ASCII85Decode"}}, 4)
	if !errors.Is(err, ErrDecodedByteLimit) {
		t.Fatalf("decode error = %v, want ErrDecodedByteLimit", err)
	}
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

func TestDecodeTIFFPredictorObservesCancellationDuringBufferCopy(t *testing.T) {
	// One 32 KiB row has fewer than 16,384 samples, so the later sample loop
	// has no periodic checkpoint. Cancellation must be observed between copies.
	input := make([]byte, 16*1024*2)
	ctx := &cancelAfterChecksContext{Context: context.Background(), remaining: 1}
	_, err := decodeTIFFPredictorContext(ctx, input, 1, 16*1024, 16)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("decodeTIFFPredictorContext error = %v, want context.Canceled", err)
	}
}

func TestPredictorsObserveCancellationBeforeOutputAllocation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	input := make([]byte, 1<<20)
	tests := []struct {
		name   string
		filter Filter
	}{
		{name: "PNG", filter: Filter{Predictor: 11, Colors: 1, Columns: len(input), BitsPerComponent: 8}},
		{name: "TIFF", filter: Filter{Predictor: 2, Colors: 1, Columns: len(input), BitsPerComponent: 8}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			allocations := testing.AllocsPerRun(5, func() {
				decoded, err := applyPredictorContext(ctx, input, test.filter)
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("applyPredictorContext() error = %v, want context.Canceled", err)
				}
				if decoded != nil {
					t.Fatalf("applyPredictorContext() returned %d bytes after cancellation", len(decoded))
				}
			})
			if allocations != 0 {
				t.Fatalf("allocations before observing cancellation = %v, want 0", allocations)
			}
		})
	}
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

func packPDFLZWCodes(codes []int, earlyChange int) []byte {
	var output []byte
	bitOffset := 0
	width, nextCode := 9, 258
	previous := false
	for _, code := range codes {
		for bit := width - 1; bit >= 0; bit-- {
			if bitOffset%8 == 0 { output = append(output, 0) }
			if (code>>bit)&1 != 0 { output[len(output)-1] |= 1 << (7 - uint(bitOffset%8)) }
			bitOffset++
		}
		if code == 256 {
			width, nextCode, previous = 9, 258, false
			continue
		}
		if code == 257 { break }
		if previous && nextCode < 4096 {
			nextCode++
			if width < 12 && nextCode == (1<<width)-earlyChange { width++ }
		}
		previous = true
	}
	return output
}

func TestDecodeLZWObservesCancellationWhileSkippingClearCodes(t *testing.T) {
	// Repeated clear codes produce no output, so the bounded output reader
	// cannot reach its next read checkpoint until the LZW reader returns.
	codes := make([]int, 20_000)
	for i := range codes {
		codes[i] = 256
	}
	codes = append(codes, 257)
	input := packPDFLZWCodes(codes, 1)

	// Permit one LZW code, then cancel inside nextPhrase.
	ctx := &cancelAfterChecksContext{Context: context.Background(), remaining: 4}
	_, _, err := DecodeWithBudgetLeaseContext(ctx, input, []Filter{{Name: "LZWDecode"}}, 64, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("LZW decode error = %v, want context.Canceled", err)
	}
}

func TestDecodeLZWMatchesStandardLibraryForEarlyChangeZero(t *testing.T) {
	want := bytes.Repeat([]byte("independent LZW oracle "), 300)
	var encoded bytes.Buffer
	writer := lzw.NewWriter(&encoded, lzw.MSB, 8)
	if _, err := writer.Write(want); err != nil { t.Fatal(err) }
	if err := writer.Close(); err != nil { t.Fatal(err) }
	earlyChange := 0
	got, err := Decode(encoded.Bytes(), []Filter{{Name: "LZWDecode", EarlyChange: &earlyChange}}, int64(len(want)))
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(got, want) { t.Fatal("PDF LZW output differs from standard-library EarlyChange=0 stream") }
}

func TestDecodeLZWHonorsEarlyChange(t *testing.T) {
	for _, earlyChange := range []int{0, 1} {
		t.Run(fmt.Sprintf("EarlyChange=%d", earlyChange), func(t *testing.T) {
			codes := []int{256}
			want := make([]byte, 5000)
			for i := range want {
				want[i] = byte(i % 251)
				codes = append(codes, int(want[i]))
			}
			codes = append(codes, 257)
			value := earlyChange
			got, err := Decode(packPDFLZWCodes(codes, earlyChange), []Filter{{Name: "LZWDecode", EarlyChange: &value}}, int64(len(want)))
			if err != nil { t.Fatal(err) }
			if !bytes.Equal(got, want) { t.Fatalf("decoded %d bytes, want %d", len(got), len(want)) }
		})
	}
}

func TestDecodeLZWKwKwKAndClearCode(t *testing.T) {
	// Code 258 is the next dictionary entry and exercises the KwKwK case.
	kwkwk := packPDFLZWCodes([]int{256, 'A', 258, 257}, 1)
	got, err := Decode(kwkwk, []Filter{{Name: "LZWDecode"}}, 8)
	if err != nil { t.Fatal(err) }
	if string(got) != "AAA" { t.Fatalf("KwKwK output = %q, want AAA", got) }

	cleared := packPDFLZWCodes([]int{256, 'A', 'B', 256, 'C', 257}, 1)
	got, err = Decode(cleared, []Filter{{Name: "LZWDecode"}}, 8)
	if err != nil { t.Fatal(err) }
	if string(got) != "ABC" { t.Fatalf("output after clear = %q, want ABC", got) }
}

func TestDecodeLZWDefaultEarlyChangeAndPredictor(t *testing.T) {
	// PDF defaults EarlyChange to 1. The predictor is applied after LZW output.
	encoded := packPDFLZWCodes([]int{256, 10, 10, 10, 257}, 1)
	got, err := Decode(encoded, []Filter{{Name: "LZWDecode", Predictor: 11, Colors: 1, Columns: 3, BitsPerComponent: 8}}, 16)
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(got, []byte{10, 20, 30}) { t.Fatalf("predicted output = %v", got) }
}

func TestDecodeRejectsInvalidPredictorValues(t *testing.T) {
	encoded := packPDFLZWCodes([]int{256, 'A', 257}, 1)
	for _, predictor := range []int{-1, 3, 9, 16, 99} {
		t.Run(fmt.Sprintf("Predictor=%d", predictor), func(t *testing.T) {
			_, err := Decode(encoded, []Filter{{Name: "LZWDecode", Predictor: predictor}}, 16)
			if err == nil {
				t.Fatalf("Decode accepted unsupported Predictor %d", predictor)
			}
		})
	}
}

func TestDecodeAcceptsDefaultAndNoPredictorValues(t *testing.T) {
	encoded := packPDFLZWCodes([]int{256, 'A', 257}, 1)
	for _, predictor := range []int{0, 1} {
		t.Run(fmt.Sprintf("Predictor=%d", predictor), func(t *testing.T) {
			got, err := Decode(encoded, []Filter{{Name: "LZWDecode", Predictor: predictor}}, 16)
			if err != nil { t.Fatalf("Decode rejected Predictor %d: %v", predictor, err) }
			if string(got) != "A" { t.Fatalf("decoded = %q, want A", got) }
		})
	}
}

func TestDecodeLZWRejectsInvalidParametersAndStreams(t *testing.T) {
	invalidEarlyChange := 2
	tests := []struct {
		name string
		input []byte
		filter Filter
		limit int64
	}{
		{"invalid EarlyChange", packPDFLZWCodes([]int{256, 65, 257}, 1), Filter{Name: "LZWDecode", EarlyChange: &invalidEarlyChange}, 16},
		{"missing initial clear", packPDFLZWCodes([]int{65, 257}, 1), Filter{Name: "LZWDecode"}, 16},
		{"missing EOD", packPDFLZWCodes([]int{256, 65}, 1), Filter{Name: "LZWDecode"}, 16},
		{"truncated code", []byte{0xff}, Filter{Name: "LZWDecode"}, 16},
		{"output budget", packPDFLZWCodes([]int{256, 65, 66, 67, 257}, 1), Filter{Name: "LZWDecode"}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Decode(tt.input, []Filter{tt.filter}, tt.limit); err == nil { t.Fatal("expected LZW decoding error") }
		})
	}
}

func TestDecodeLZWReleasesBudgetReservations(t *testing.T) {
	codes := []int{256}
	for i := 0; i < 5000; i++ { codes = append(codes, i%251) }
	codes = append(codes, 257)
	input := packPDFLZWCodes(codes, 1)
	var used int64
	reserve := func(size int64) (func(), error) {
		used += size
		return func() { used -= size }, nil
	}
	got, err := DecodeWithBudget(input, []Filter{{Name: "LZWDecode"}}, 5000, reserve)
	if err != nil { t.Fatal(err) }
	if len(got) != 5000 { t.Fatalf("decoded length = %d, want 5000", len(got)) }
	if used != 0 { t.Fatalf("budget leaked %d bytes", used) }
}

func TestDecodeRejectsMalformedAndUnsupportedFilters(t *testing.T) {
	if _, err := Decode([]byte("61"), []Filter{{Name:"ASCIIHexDecode"}}, 16); err == nil { t.Fatal("expected missing ASCIIHex terminator") }
	if _, err := Decode([]byte("61>junk"), []Filter{{Name:"ASCIIHexDecode"}}, 16); err == nil { t.Fatal("expected trailing ASCIIHex data rejection") }
	if _, err := Decode([]byte("61>junk"), []Filter{{Name:"ASCII85Decode"}}, 16); err == nil { t.Fatal("expected missing ASCII85 terminator rejection") }
	if _, err := Decode([]byte("data"), []Filter{{Name:"CCITTFaxDecode"}}, 16); err == nil { t.Fatal("expected unsupported filter") }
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

func TestDecodeWithoutFiltersClassifiesDecodedByteBudget(t *testing.T) {
	_, err := DecodeWithBudget([]byte("q Q"), nil, 1, nil)
	if !errors.Is(err, ErrDecodedByteLimit) {
		t.Fatalf("decoded-byte budget error = %v, want ErrDecodedByteLimit", err)
	}
}

func TestDecodeWithBudgetLeaseRetainsFinalBufferUntilCallerRelease(t *testing.T) {
	input := []byte{2, 'A', 'B', 'C', 254, 'x', 128}
	var reserved int64
	reserve := func(size int64) (func(), error) {
		reserved += size
		return func() { reserved -= size }, nil
	}
	got, release, err := DecodeWithBudgetLease(input, []Filter{{Name: "RunLengthDecode"}}, 16, reserve)
	if err != nil { t.Fatal(err) }
	if string(got) != "ABCxxx" { t.Fatalf("decoded = %q", got) }
	if reserved != int64(len(got)) { t.Fatalf("reserved = %d, want final buffer size %d", reserved, len(got)) }
	if release == nil { t.Fatal("expected caller-owned final-buffer release") }
	release()
	if reserved != 0 { t.Fatalf("reserved after release = %d, want 0", reserved) }
}

func TestDecodeWithBudgetLeaseRetainsUnfilteredCopyUntilCallerRelease(t *testing.T) {
	input := []byte("sample")
	var reserved int64
	got, release, err := DecodeWithBudgetLease(input, nil, 16, func(size int64) (func(), error) {
		reserved += size
		return func() { reserved -= size }, nil
	})
	if err != nil { t.Fatal(err) }
	if string(got) != string(input) { t.Fatalf("decoded = %q", got) }
	if reserved != int64(len(input)) { t.Fatalf("reserved = %d, want %d", reserved, len(input)) }
	release()
	if reserved != 0 { t.Fatalf("reserved after release = %d, want 0", reserved) }
}


func TestDecodeWithBudgetLeaseRetainsPredictedBufferUntilCallerRelease(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte{10, 10, 10}); err != nil { t.Fatal(err) }
	if err := writer.Close(); err != nil { t.Fatal(err) }
	used, peak := int64(0), int64(0)
	reserve := func(size int64) (func(), error) {
		used += size
		if used > peak { peak = used }
		return func() { used -= size }, nil
	}
	got, release, err := DecodeWithBudgetLease(encoded.Bytes(), []Filter{{
		Name: "FlateDecode", Predictor: 11, Colors: 1, Columns: 3, BitsPerComponent: 8,
	}}, 64, reserve)
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(got, []byte{10, 20, 30}) { t.Fatalf("decoded = %v", got) }
	if used != int64(len(got)) { t.Fatalf("reserved after decode = %d, want final predictor buffer size %d", used, len(got)) }
	if peak < int64(len(got))*2 { t.Fatalf("peak reserved = %d, want overlapping filter and predictor buffers", peak) }
	if release == nil { t.Fatal("expected caller-owned predictor buffer release") }
	release()
	if used != 0 { t.Fatalf("reserved after release = %d, want 0", used) }
}

func TestDecodeWithBudgetLeaseReleasesFilterBufferWhenPredictorReservationFails(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte{10, 10, 10}); err != nil { t.Fatal(err) }
	if err := writer.Close(); err != nil { t.Fatal(err) }
	used, calls := int64(0), 0
	wantErr := errors.New("predictor budget exhausted")
	reserve := func(size int64) (func(), error) {
		calls++
		if calls == 2 { return nil, wantErr }
		used += size
		return func() { used -= size }, nil
	}
	_, release, err := DecodeWithBudgetLease(encoded.Bytes(), []Filter{{
		Name: "FlateDecode", Predictor: 11, Colors: 1, Columns: 3, BitsPerComponent: 8,
	}}, 64, reserve)
	if !errors.Is(err, wantErr) { t.Fatalf("decode error = %v, want predictor reservation error", err) }
	if release != nil { t.Fatal("unexpected final-buffer release on error") }
	if calls != 2 { t.Fatalf("reservation calls = %d, want 2", calls) }
	if used != 0 { t.Fatalf("reserved after predictor reservation failure = %d, want 0", used) }
}


func TestDecodeRejectsPredictorOnUnsupportedFiltersBeforeDecoding(t *testing.T) {
	filters := []string{
		"ASCIIHexDecode", "AHx",
		"ASCII85Decode", "A85",
		"RunLengthDecode", "RL",
	}
	for _, name := range filters {
		t.Run(name, func(t *testing.T) {
			reservations := 0
			reserve := func(size int64) (func(), error) {
				reservations++
				return func() {}, nil
			}
			_, err := DecodeWithBudget([]byte("malformed input"), []Filter{{
				Name: name, Predictor: 2,
			}}, 64, reserve)
			if err == nil || !strings.Contains(err.Error(), "only supported with FlateDecode or LZWDecode") {
				t.Fatalf("DecodeWithBudget error = %v, want predictor/filter compatibility error", err)
			}
			if reservations != 0 {
				t.Fatalf("decoded-buffer reservations = %d, want 0 before rejecting filter parameters", reservations)
			}
		})
	}
}


func TestDecodeRejectsEarlyChangeOnNonLZWFiltersBeforeDecoding(t *testing.T) {
	value := 1
	for _, name := range []string{"FlateDecode", "Fl", "ASCIIHexDecode", "AHx", "ASCII85Decode", "A85", "RunLengthDecode", "RL"} {
		t.Run(name, func(t *testing.T) {
			reservations := 0
			reserve := func(size int64) (func(), error) {
				reservations++
				return func() {}, nil
			}
			_, err := DecodeWithBudget([]byte("malformed input"), []Filter{{
				Name: name, EarlyChange: &value,
			}}, 64, reserve)
			if err == nil || !strings.Contains(err.Error(), "EarlyChange is only supported with LZWDecode") {
				t.Fatalf("DecodeWithBudget error = %v, want EarlyChange/filter compatibility error", err)
			}
			if reservations != 0 {
				t.Fatalf("decoded-buffer reservations = %d, want 0 before rejecting filter parameters", reservations)
			}
		})
	}
}

func TestDecodeRejectsInvalidEarlyChangeBeforeDecoding(t *testing.T) {
	for _, value := range []int{-1, 2, 255} {
		t.Run(fmt.Sprintf("EarlyChange=%d", value), func(t *testing.T) {
			reservations := 0
			reserve := func(size int64) (func(), error) {
				reservations++
				return func() {}, nil
			}
			_, err := DecodeWithBudget([]byte{0xff}, []Filter{{
				Name: "LZWDecode", EarlyChange: &value,
			}}, 64, reserve)
			if err == nil || !strings.Contains(err.Error(), "LZW EarlyChange must be 0 or 1") {
				t.Fatalf("DecodeWithBudget error = %v, want EarlyChange validation error", err)
			}
			if reservations != 0 {
				t.Fatalf("decoded-buffer reservations = %d, want 0 before rejecting EarlyChange", reservations)
			}
		})
	}
}

func TestDecodeWithBudgetLeaseReleasesPreviousStageOnLaterFilterFailure(t *testing.T) {
	// ASCIIHex succeeds and allocates an intermediate buffer; the following
	// Flate stage must release that buffer when its input is not a zlib stream.
	used, calls := int64(0), 0
	reserve := func(size int64) (func(), error) {
		calls++
		used += size
		return func() { used -= size }, nil
	}
	_, release, err := DecodeWithBudgetLease([]byte("6e6f742d7a6c6962>"), []Filter{
		{Name: "ASCIIHexDecode"},
		{Name: "FlateDecode"},
	}, 128, reserve)
	if err == nil {
		t.Fatal("expected the second filter to reject invalid Flate input")
	}
	if release != nil {
		t.Fatal("unexpected final-buffer lease on filter-chain failure")
	}
	if calls != 1 {
		t.Fatalf("reservation calls = %d, want only the successful first-stage reservation", calls)
	}
	if used != 0 {
		t.Fatalf("reserved bytes after second-stage failure = %d, want 0", used)
	}
}

func TestDecodeWithBudgetLeaseReleasesBothBuffersOnPredictorFailure(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte{5, 10, 20, 30}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	used, peak, calls := int64(0), int64(0), 0
	reserve := func(size int64) (func(), error) {
		calls++
		used += size
		if used > peak {
			peak = used
		}
		return func() { used -= size }, nil
	}
	_, release, err := DecodeWithBudgetLease(encoded.Bytes(), []Filter{{
		Name: "FlateDecode", Predictor: 15, Colors: 1, Columns: 3, BitsPerComponent: 8,
	}}, 64, reserve)
	if err == nil {
		t.Fatal("expected PNG predictor to reject an invalid row filter after allocating output")
	}
	if release != nil {
		t.Fatal("unexpected final-buffer lease on predictor failure")
	}
	if calls != 2 {
		t.Fatalf("reservation calls = %d, want filter and predictor buffers", calls)
	}
	if peak < 6 {
		t.Fatalf("peak reserved bytes = %d, want both simultaneously-live three-byte buffers", peak)
	}
	if used != 0 {
		t.Fatalf("reserved bytes after predictor failure = %d, want 0", used)
	}
}



func TestDecodeWithBudgetLeaseContextPreservesCancellationAfterFlateClose(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte("flate checksum cancellation")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	corrupted := append([]byte(nil), encoded.Bytes()...)
	corrupted[len(corrupted)-1] ^= 0xff

	baseline := &countErrContext{Context: context.Background()}
	_, _, baselineErr := DecodeWithBudgetLeaseContext(baseline, corrupted, []Filter{{Name: "FlateDecode"}}, 128, nil)
	if baselineErr == nil {
		t.Fatal("expected corrupted Flate checksum to fail")
	}

	// The baseline includes the post-close Err call itself. Leave one fewer
	// successful check so cancellation is observed at that final checkpoint.
	if baseline.calls < 2 {
		t.Fatalf("baseline Context.Err calls = %d, want at least 2", baseline.calls)
	}
	ctx := &cancelAfterChecksContext{Context: context.Background(), remaining: baseline.calls - 1}
	_, _, err := DecodeWithBudgetLeaseContext(ctx, corrupted, []Filter{{Name: "FlateDecode"}}, 128, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("decode error = %v, want context.Canceled to take precedence over the Flate read error", err)
	}
}

func TestDecodeWithBudgetLeaseContextReleasesFlateBufferWhenCloseCheckpointPanics(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write(bytes.Repeat([]byte("flate-close-panic"), 128)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	baseline := &countErrContext{Context: context.Background()}
	_, _, err := DecodeWithBudgetLeaseContext(baseline, encoded.Bytes(), []Filter{{Name: "FlateDecode"}}, 16*1024, nil)
	if err != nil {
		t.Fatalf("baseline decode error = %v", err)
	}
	if baseline.calls < 3 {
		t.Fatalf("baseline Context.Err calls = %d, want at least 3", baseline.calls)
	}

	ctx := &panicErrContext{Context: context.Background(), panicAt: baseline.calls}
	var used int64
	releases := 0
	reserve := func(size int64) (func(), error) {
		used += size
		return func() {
			releases++
			used -= size
		}, nil
	}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _, _ = DecodeWithBudgetLeaseContext(ctx, encoded.Bytes(), []Filter{{Name: "FlateDecode"}}, 16*1024, reserve)
	}()
	if recovered != "content Context.Err panic" {
		t.Fatalf("panic = %v, want injected Context.Err panic", recovered)
	}
	if used != 0 {
		t.Fatalf("decoded-byte usage after close-check panic = %d, want 0", used)
	}
	if releases != 1 {
		t.Fatalf("decoded-buffer release calls = %d, want exactly 1", releases)
	}
}


func TestDecodeWithBudgetLeaseContextReleasesASCIIStageLeaseWhenContextPanics(t *testing.T) {
	ascii85Encoded := make([]byte, ascii85.MaxEncodedLen(3))
	n := ascii85.Encode(ascii85Encoded, []byte("ABC"))
	ascii85Encoded = append(ascii85Encoded[:n], '~', '>')

	for _, test := range []struct {
		name string
		input []byte
		filter string
	}{
		{name: "ASCIIHex", input: []byte("414243>"), filter: "ASCIIHexDecode"},
		{name: "ASCII85", input: ascii85Encoded, filter: "ASCII85Decode"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := &panicErrContext{Context: context.Background()}
			var used int64
			releases := 0
			reserve := func(size int64) (func(), error) {
				used += size
				ctx.panicAt = ctx.calls + 1
				return func() {
					releases++
					used -= size
				}, nil
			}
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				_, _, _ = DecodeWithBudgetLeaseContext(ctx, test.input, []Filter{{Name: test.filter}}, 64, reserve)
			}()
			if recovered != "content Context.Err panic" {
				t.Fatalf("panic = %v, want injected Context.Err panic", recovered)
			}
			if used != 0 {
				t.Fatalf("decoded-byte usage after %s Context.Err panic = %d, want 0", test.name, used)
			}
			if releases != 1 {
				t.Fatalf("decoded-buffer release calls = %d, want exactly 1", releases)
			}
		})
	}
}


func TestDecodeWithBudgetLeaseContextReleasesFinalFilterLeaseOnceOnCancellation(t *testing.T) {
	input := []byte("414243>")
	baseline := &countErrContext{Context: context.Background()}
	_, _, baselineErr := DecodeWithBudgetLeaseContext(baseline, input, []Filter{{Name: "ASCIIHexDecode"}}, 64, nil)
	if baselineErr != nil { t.Fatalf("baseline decode error = %v", baselineErr) }
	if baseline.calls < 2 { t.Fatalf("baseline Context.Err calls = %d, want at least 2", baseline.calls) }

	ctx := &cancelAfterChecksContext{Context: context.Background(), remaining: baseline.calls - 1}
	var used int64
	releases := 0
	reserve := func(size int64) (func(), error) {
		used += size
		return func() { releases++; used -= size }, nil
	}
	decoded, release, err := DecodeWithBudgetLeaseContext(ctx, input, []Filter{{Name: "ASCIIHexDecode"}}, 64, reserve)
	if !errors.Is(err, context.Canceled) { t.Fatalf("decode error = %v, want context.Canceled", err) }
	if decoded != nil || release != nil { t.Fatal("canceled decode returned decoded bytes or a final lease") }
	if used != 0 { t.Fatalf("decoded-byte usage after final cancellation = %d, want 0", used) }
	if releases != 1 { t.Fatalf("final filter lease release calls = %d, want exactly 1", releases) }
}


func TestReserveDecodedBufferReleasesLeaseReturnedWithError(t *testing.T) {
	wantErr := errors.New("reservation failed after partial acquisition")
	t.Run("filter stage", func(t *testing.T) {
		used, calls := int64(0), 0
		reserve := func(size int64) (func(), error) {
			calls++
			used += size
			return func() { used -= size }, wantErr
		}
		_, release, err := DecodeWithBudgetLeaseContext(context.Background(), []byte("4142>"), []Filter{{Name: "ASCIIHexDecode"}}, 16, reserve)
		if !errors.Is(err, wantErr) { t.Fatalf("decode error = %v, want reservation error", err) }
		if release != nil { t.Fatal("unexpected final-buffer release") }
		if calls != 1 { t.Fatalf("reservation calls = %d, want 1", calls) }
		if used != 0 { t.Fatalf("reserved bytes after partial acquisition failure = %d, want 0", used) }
	})
	t.Run("predictor stage", func(t *testing.T) {
		var encoded bytes.Buffer
		writer := zlib.NewWriter(&encoded)
		if _, err := writer.Write([]byte{10, 10, 10}); err != nil { t.Fatal(err) }
		if err := writer.Close(); err != nil { t.Fatal(err) }
		used, calls := int64(0), 0
		reserve := func(size int64) (func(), error) {
			calls++
			used += size
			if calls == 2 { return func() { used -= size }, wantErr }
			return func() { used -= size }, nil
		}
		_, release, err := DecodeWithBudgetLeaseContext(context.Background(), encoded.Bytes(), []Filter{{
			Name: "FlateDecode", Predictor: 11, Colors: 1, Columns: 3, BitsPerComponent: 8,
		}}, 64, reserve)
		if !errors.Is(err, wantErr) { t.Fatalf("decode error = %v, want predictor reservation error", err) }
		if release != nil { t.Fatal("unexpected final-buffer release") }
		if calls != 2 { t.Fatalf("reservation calls = %d, want filter and predictor reservations", calls) }
		if used != 0 { t.Fatalf("reserved bytes after partial predictor acquisition failure = %d, want 0", used) }
	})
}


func TestDecodeTIFFPredictorRejectsRowsWithUnrepresentableBitOffsets(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	if int64(maxInt) == int64(^uint64(0)>>1) {
		t.Skip("platform int has the same range as int64")
	}
	_, err := decodeTIFFPredictorContext(context.Background(), nil, maxInt/4, 8, 1)
	if err == nil {
		t.Fatal("expected TIFF predictor row bit offsets beyond platform int to be rejected")
	}
	if !strings.Contains(err.Error(), "platform limits") {
		t.Fatalf("decode error = %v, want platform-int limit error", err)
	}
}

func TestDecodeTIFFPredictorRejectsOverflowingDimensions(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	if _, err := decodeTIFFPredictorContext(context.Background(), nil, maxInt, 2, 16); err == nil {
		t.Fatal("expected oversized TIFF predictor dimensions to be rejected")
	}
	if _, err := decodeTIFFPredictorContext(context.Background(), nil, 1, 1, 3); err == nil {
		t.Fatal("expected unsupported TIFF predictor bit depth to be rejected")
	}
	if _, err := decodeTIFFPredictorContext(context.Background(), nil, 0, 1, 8); err == nil {
		t.Fatal("expected non-positive TIFF predictor colors to be rejected")
	}
}
