package syntax

import (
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
