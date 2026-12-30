package syntax

import (
	"bytes"
	"compress/zlib"
	"errors"
	"strconv"
	"strings"
	"testing"
)

// FuzzParseObjectStreamPDFObject exercises object-stream metadata and member
// headers through the real indirect-object parser before bounded member parsing.
func FuzzParseObjectStreamPDFObject(f *testing.F) {
	f.Add([]byte("5 0 42"), []byte("1"), []byte("4"))
	f.Add([]byte("5 0 6 4 null true"), []byte("2"), []byte("8"))
	f.Add([]byte("5 0 5 4 42 null"), []byte("2"), []byte("8"))
	f.Add([]byte("5 0 6 0 42 null"), []byte("2"), []byte("8"))
	f.Add([]byte("5 0 42"), []byte("1.00000000000000001"), []byte("4"))
	f.Add([]byte("5 0 42"), []byte("-1"), []byte("4"))
	f.Add([]byte("5 0 42"), []byte("1e0"), []byte("4"))
	f.Add([]byte("5 0 42"), []byte("4294967296"), []byte("4"))
	f.Add([]byte("5 0 42"), []byte("1"), []byte("4.00000000000000001"))
	f.Add([]byte("5 0 42"), []byte("1"), []byte("-1"))
	f.Add([]byte("5 0 42"), []byte("1"), []byte("1e2"))
	f.Add([]byte("5   "), []byte("1"), []byte("4"))
	f.Add([]byte("4294967296 0 42"), []byte("1"), []byte("13"))
	f.Add([]byte("5 4294967296 42"), []byte("1"), []byte("12"))
	f.Add([]byte("5 0 6 4 7 8 null true"), []byte("2"), []byte("12"))

	f.Fuzz(func(t *testing.T, data, nToken, firstToken []byte) {
		const (
			maxPayload = 64 << 10
			maxToken   = 32
		)
		if len(data) > maxPayload || len(nToken) == 0 || len(nToken) > maxToken ||
			len(firstToken) == 0 || len(firstToken) > maxToken {
			t.Skip()
		}

		_, _ = parseObjectStreamPDFObjectFixture(data, nToken, firstToken, maxPayload)
	})
}

// TestParseObjectStreamPDFObjectFuzzSeeds locks the intended success and
// rejection paths represented by the fuzz corpus into deterministic checks.
func TestParseObjectStreamPDFObjectFuzzSeeds(t *testing.T) {
	tests := []struct {
		name       string
		data       []byte
		nToken     []byte
		firstToken []byte
		wantValue  Object
		wantError  string
	}{
		{name: "valid single member", data: []byte("5 0 42"), nToken: []byte("1"), firstToken: []byte("4"), wantValue: Number(42)},
		{name: "valid multiple members", data: []byte("5 0 6 4 null true"), nToken: []byte("2"), firstToken: []byte("8"), wantValue: Null{}},
		{name: "duplicate object number", data: []byte("5 0 5 4 42 null"), nToken: []byte("2"), firstToken: []byte("8"), wantError: "duplicate object number"},
		{name: "non-increasing member offset", data: []byte("5 0 6 0 42 null"), nToken: []byte("2"), firstToken: []byte("8"), wantError: "offsets are not strictly increasing"},
		{name: "fractional N rounded to integer", data: []byte("5 0 42"), nToken: []byte("1.00000000000000001"), firstToken: []byte("4"), wantError: "invalid object stream /N"},
		{name: "negative N", data: []byte("5 0 42"), nToken: []byte("-1"), firstToken: []byte("4"), wantError: "invalid object stream /N"},
		{name: "exponent N", data: []byte("5 0 42"), nToken: []byte("1e0"), firstToken: []byte("4"), wantError: "reject"},
		{name: "N exceeds uint32", data: []byte("5 0 42"), nToken: []byte("4294967296"), firstToken: []byte("4"), wantError: "invalid object stream /N"},
		{name: "fractional First rounded to integer", data: []byte("5 0 42"), nToken: []byte("1"), firstToken: []byte("4.00000000000000001"), wantError: "invalid object stream /First"},
		{name: "negative First", data: []byte("5 0 42"), nToken: []byte("1"), firstToken: []byte("-1"), wantError: "invalid object stream /First"},
		{name: "exponent First", data: []byte("5 0 42"), nToken: []byte("1"), firstToken: []byte("1e2"), wantError: "reject"},
		{name: "missing member offset", data: []byte("5   "), nToken: []byte("1"), firstToken: []byte("4"), wantError: "invalid object stream member offset at index 0"},
		{name: "oversized member number", data: []byte("4294967296 0 42"), nToken: []byte("1"), firstToken: []byte("13"), wantError: "invalid object stream member number"},
		{name: "oversized member offset", data: []byte("5 4294967296 42"), nToken: []byte("1"), firstToken: []byte("12"), wantError: "invalid object stream member offset"},
		{name: "extra header pair", data: []byte("5 0 6 4 7 8 null true"), nToken: []byte("2"), firstToken: []byte("12"), wantError: "more than /N pairs"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseObjectStreamPDFObjectFixture(tc.data, tc.nToken, tc.firstToken, 64<<10)
			if tc.wantError != "" {
				if err == nil || (tc.wantError != "reject" && !strings.Contains(err.Error(), tc.wantError)) {
					t.Fatalf("parse error = %v, want error containing %q", err, tc.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("parse valid seed: %v", err)
			}
			if got != tc.wantValue {
				t.Fatalf("parsed member = %#v, want %#v", got, tc.wantValue)
			}
		})
	}
}

func parseObjectStreamPDFObjectFixture(data, nToken, firstToken []byte, maxPayload int) (Object, error) {
	if len(data) > maxPayload || len(nToken) == 0 || len(nToken) > 32 ||
		len(firstToken) == 0 || len(firstToken) > 32 {
		return nil, ErrResourceLimit
	}

	src := make([]byte, 0, len(data)+len(nToken)+len(firstToken)+96)
	src = append(src, []byte("1 0 obj << /Type /ObjStm /N ")...)
	src = append(src, nToken...)
	src = append(src, []byte(" /First ")...)
	src = append(src, firstToken...)
	src = append(src, []byte(" /Length ")...)
	src = append(src, []byte(strconv.Itoa(len(data)))...)
	src = append(src, []byte(" >>\nstream\n")...)
	src = append(src, data...)
	src = append(src, []byte("\nendstream\nendobj")...)

	object, err := ParseIndirectObject(src, ParserOptions{})
	if err != nil {
		return nil, err
	}
	stream, ok := object.Value.(Stream)
	if !ok {
		return nil, nil
	}
	return parseObjectStreamDecoded(stream, stream.Data, 5, 0, ObjectStreamOptions{
		MaxObjects:      16,
		MaxDecodedBytes: int64(maxPayload),
	})
}

// FuzzParseObjectStreamPDFStream exercises the complete raw PDF stream path,
// including /Filter and /DecodeParms parsing before bounded decompression.
func FuzzParseObjectStreamPDFStream(f *testing.F) {
	plain := []byte("5 0 42")
	compressed := compressObjectStreamFuzzSeed(f, plain)
	f.Add(plain, uint8(0))
	f.Add(compressed, uint8(1))
	f.Add(plain, uint8(2))
	f.Add(compressed, uint8(3))
	f.Add(compressed, uint8(4))
	f.Add(compressed, uint8(5))
	f.Add(compressed, uint8(6))
	f.Add(compressed, uint8(7))
	f.Add(compressed, uint8(8))
	f.Add(compressed, uint8(9))
	f.Add(plain, uint8(10))
	f.Add(compressed, uint8(11))
	exactBudget := append([]byte("5 0 42"), bytes.Repeat([]byte(" "), (64<<10)-len("5 0 42"))...)
	overBudget := append(append([]byte(nil), exactBudget...), ' ')
	exactCompressed := compressObjectStreamFuzzSeed(f, exactBudget)
	overCompressed := compressObjectStreamFuzzSeed(f, overBudget)
	corruptChecksum := append([]byte(nil), compressed...)
	corruptChecksum[len(corruptChecksum)-1] ^= 0xff
	truncated := append([]byte(nil), compressed[:len(compressed)-2]...)
	withTrailing := append(append([]byte(nil), compressed...), []byte("TAIL")...)
	f.Add(exactCompressed, uint8(12))
	f.Add(overCompressed, uint8(13))
	f.Add(corruptChecksum, uint8(14))
	f.Add(truncated, uint8(15))
	f.Add(withTrailing, uint8(16))

	f.Fuzz(func(t *testing.T, encoded []byte, mode uint8) {
		if len(encoded) > 64<<10 {
			t.Skip()
		}
		_, _ = parseObjectStreamPDFStreamFixture(encoded, mode%17, 64<<10)
	})
}

func TestParseObjectStreamPDFStreamFuzzSeeds(t *testing.T) {
	plain := []byte("5 0 42")
	compressed := compressObjectStreamFuzzSeed(t, plain)

	tests := []struct {
		name              string
		encoded           []byte
		mode              uint8
		wantError         string
		wantResourceLimit bool
	}{
		{name: "unfiltered stream", encoded: plain, mode: 0},
		{name: "FlateDecode stream", encoded: compressed, mode: 1},
		{name: "unsupported filter", encoded: plain, mode: 2, wantError: "single /FlateDecode filter"},
		{name: "incompatible DecodeParms", encoded: compressed, mode: 3, wantError: "EarlyChange requires LZWDecode"},
		{name: "single-entry Filter array", encoded: compressed, mode: 4},
		{name: "multi-entry Filter array", encoded: compressed, mode: 5, wantError: "single /FlateDecode filter"},
		{name: "null DecodeParms array entry", encoded: compressed, mode: 6},
		{name: "Predictor one in DecodeParms array", encoded: compressed, mode: 7},
		{name: "unsupported Predictor", encoded: compressed, mode: 8, wantError: "predictors other than 1 are unsupported"},
		{name: "fractional Predictor rounded to one", encoded: compressed, mode: 9, wantError: "must be the exact integer 1"},
		{name: "DecodeParms without Filter", encoded: plain, mode: 10, wantError: "requires a /Filter"},
		{name: "multi-entry DecodeParms array", encoded: compressed, mode: 11, wantError: "array must contain one entry"},
		{name: "decoded output exactly at budget", encoded: compressObjectStreamFuzzSeed(t, append([]byte("5 0 42"), bytes.Repeat([]byte(" "), (64<<10)-len("5 0 42"))...)), mode: 12},
		{name: "decoded output exceeds budget", encoded: compressObjectStreamFuzzSeed(t, append(append([]byte("5 0 42"), bytes.Repeat([]byte(" "), (64<<10)-len("5 0 42"))...), ' ')), mode: 13, wantError: "decoded object stream exceeds", wantResourceLimit: true},
		{name: "corrupt Flate checksum", encoded: corruptObjectStreamFuzzChecksum(t, compressed), mode: 14, wantError: "decode object stream"},
		{name: "truncated Flate stream", encoded: compressed[:len(compressed)-2], mode: 15, wantError: "decode object stream"},
		{name: "trailing bytes after Flate stream", encoded: append(append([]byte(nil), compressed...), []byte("TAIL")...), mode: 16, wantError: "trailing bytes after FlateDecode"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseObjectStreamPDFStreamFixture(tc.encoded, tc.mode, 64<<10)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("parse object stream error = %v, want %q", err, tc.wantError)
				}
				if tc.wantResourceLimit && !errors.Is(err, ErrResourceLimit) {
					t.Fatalf("parse object stream error = %v, want ErrResourceLimit", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("parse object stream: %v", err)
			}
			if got != Number(42) {
				t.Fatalf("parsed member = %#v, want 42", got)
			}
		})
	}
}

func corruptObjectStreamFuzzChecksum(tb testing.TB, encoded []byte) []byte {
	tb.Helper()
	if len(encoded) < 4 {
		tb.Fatal("zlib seed is too short to contain a checksum")
	}
	corrupt := append([]byte(nil), encoded...)
	corrupt[len(corrupt)-1] ^= 0xff
	return corrupt
}

func compressObjectStreamFuzzSeed(tb testing.TB, data []byte) []byte {
	tb.Helper()
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write(data); err != nil {
		tb.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		tb.Fatal(err)
	}
	return encoded.Bytes()
}

func parseObjectStreamPDFStreamFixture(encoded []byte, mode uint8, maxBytes int64) (Object, error) {
	return parseObjectStreamPDFStreamFixtureWithLength(encoded, mode, []byte(strconv.Itoa(len(encoded))), maxBytes)
}

func parseObjectStreamPDFStreamFixtureWithLength(encoded []byte, mode uint8, lengthToken []byte, maxBytes int64) (Object, error) {
	if len(encoded) > int(maxBytes) || len(lengthToken) == 0 || len(lengthToken) > 32 {
		return nil, ErrResourceLimit
	}
	dictionary := []byte("/Type /ObjStm /N 1 /First 4")
	switch mode {
	case 1:
		dictionary = append(dictionary, []byte(" /Filter /FlateDecode")...)
	case 2:
		dictionary = append(dictionary, []byte(" /Filter /UnsupportedFilter")...)
	case 3:
		dictionary = append(dictionary, []byte(" /Filter /FlateDecode /DecodeParms << /EarlyChange 1 >>")...)
	case 4:
		dictionary = append(dictionary, []byte(" /Filter [/FlateDecode]")...)
	case 5:
		dictionary = append(dictionary, []byte(" /Filter [/FlateDecode /FlateDecode]")...)
	case 6:
		dictionary = append(dictionary, []byte(" /Filter /FlateDecode /DecodeParms [null]")...)
	case 7:
		dictionary = append(dictionary, []byte(" /Filter /FlateDecode /DecodeParms [<< /Predictor 1 >>]")...)
	case 8:
		dictionary = append(dictionary, []byte(" /Filter /FlateDecode /DecodeParms << /Predictor 2 >>")...)
	case 9:
		dictionary = append(dictionary, []byte(" /Filter /FlateDecode /DecodeParms << /Predictor 1.00000000000000001 >>")...)
	case 10:
		dictionary = append(dictionary, []byte(" /DecodeParms null")...)
	case 11:
		dictionary = append(dictionary, []byte(" /Filter /FlateDecode /DecodeParms [null null]")...)
	case 12, 13, 14, 15, 16:
		dictionary = append(dictionary, []byte(" /Filter /FlateDecode")...)
	}
	src := make([]byte, 0, len(encoded)+len(dictionary)+len(lengthToken)+80)
	src = append(src, []byte("1 0 obj << ")...)
	src = append(src, dictionary...)
	src = append(src, []byte(" /Length ")...)
	src = append(src, lengthToken...)
	src = append(src, []byte(" >>\nstream\n")...)
	src = append(src, encoded...)
	src = append(src, []byte("\nendstream\nendobj")...)

	object, err := ParseIndirectObject(src, ParserOptions{})
	if err != nil {
		return nil, err
	}
	stream, ok := object.Value.(Stream)
	if !ok {
		return nil, nil
	}
	return parseObjectStream(stream, 5, 0, ObjectStreamOptions{
		MaxObjects:      16,
		MaxDecodedBytes: maxBytes,
	})
}

// FuzzParseObjectStreamPDFStreamLength varies the original PDF /Length token
// independently from the stream bytes. This reaches exact integer validation
// and stream-boundary checks before object-stream filter decoding.
func FuzzParseObjectStreamPDFStreamLength(f *testing.F) {
	plain := []byte("5 0 42")
	for _, token := range [][]byte{
		[]byte("6"),
		[]byte("+6"),
		[]byte("-6"),
		[]byte("6.00000000000000001"),
		[]byte("9223372036854775808"),
		[]byte("6e0"),
		[]byte("5"),
		[]byte("8"),
	} {
		f.Add(plain, token)
	}
	f.Fuzz(func(t *testing.T, encoded, lengthToken []byte) {
		if len(encoded) > 64<<10 || len(lengthToken) == 0 || len(lengthToken) > 32 {
			t.Skip()
		}
		_, _ = parseObjectStreamPDFStreamFixtureWithLength(encoded, 0, lengthToken, 64<<10)
	})
}

// TestParseObjectStreamPDFStreamLengthFuzzSeeds locks valid signed integer
// spelling, lexical rejection, and declared-length boundary behavior.
func TestParseObjectStreamPDFStreamLengthFuzzSeeds(t *testing.T) {
	plain := []byte("5 0 42")
	tests := []struct {
		name      string
		length    []byte
		wantError string
	}{
		{name: "exact length", length: []byte("6")},
		{name: "explicit positive sign", length: []byte("+6")},
		{name: "negative length", length: []byte("-6"), wantError: "stream /Length must be an exact non-negative integer"},
		{name: "fractional length rounded to integer", length: []byte("6.00000000000000001"), wantError: "stream /Length must be an exact non-negative integer"},
		{name: "uint64-sized length exceeds int64", length: []byte("9223372036854775808"), wantError: "stream /Length must be an exact non-negative integer"},
		{name: "exponent spelling", length: []byte("6e0"), wantError: "unexpected keyword"},
		{name: "declared length too short", length: []byte("5"), wantError: "expected endstream"},
		{name: "declared length too long", length: []byte("8"), wantError: "expected endstream"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseObjectStreamPDFStreamFixtureWithLength(plain, 0, tc.length, 64<<10)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("parse object stream error = %v, want %q", err, tc.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("parse object stream: %v", err)
			}
			if got != Number(42) {
				t.Fatalf("parsed member = %#v, want 42", got)
			}
		})
	}
}
