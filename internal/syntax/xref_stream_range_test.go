package syntax

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseXRefStreamRejectsObjectStreamNumberOutsideSize(t *testing.T) {
	// Object 1 is compressed, but its container number equals /Size and is
	// therefore outside the object-number namespace declared by the stream.
	raw := []byte{2, 0, 0, 0, 2, 0, 0}
	src := []byte(fmt.Sprintf("4 0 obj << /Type /XRef /Size 2 /Index [1 1] /W [1 4 2] /Length %d >> stream\n", len(raw)))
	src = append(src, raw...)
	src = append(src, []byte("\nendstream endobj")...)
	_, err := ParseXRefStream(src, XRefOptions{})
	if err == nil || !strings.Contains(err.Error(), "object-stream number 2 exceeds xref stream /Size 2") {
		t.Fatalf("parse error = %v, want out-of-range object-stream number error", err)
	}
}

func TestParseXRefStreamAcceptsObjectStreamNumberWithinSize(t *testing.T) {
	raw := []byte{2, 0, 0, 0, 1, 0, 0}
	src := []byte(fmt.Sprintf("4 0 obj << /Type /XRef /Size 2 /Index [1 1] /W [1 4 2] /Length %d >> stream\n", len(raw)))
	src = append(src, raw...)
	src = append(src, []byte("\nendstream endobj")...)
	got, err := ParseXRefStream(src, XRefOptions{})
	if err != nil {
		t.Fatalf("valid in-range object-stream number rejected: %v", err)
	}
	if entry := got.Entries[1]; entry.Kind != XRefCompressed || entry.ObjectStream != 1 {
		t.Fatalf("compressed entry = %#v, want object stream 1", entry)
	}
}

func TestParseXRefStreamRejectsRoundedFractionalArrayIntegers(t *testing.T) {
	tests := []struct { name, dictionary, want string }{
		{name: "W", dictionary: "/W [1.00000000000000001 4 2]", want: "invalid xref stream /W[0]"},
		{name: "Index", dictionary: "/W [1 0 0] /Index [0 1.00000000000000001]", want: "invalid xref stream /Index[1]"},
	}
	for _, tt := range tests { t.Run(tt.name, func(t *testing.T) {
		src := []byte(fmt.Sprintf("4 0 obj << /Type /XRef /Size 2 %s /Length 0 >> stream\n\nendstream endobj", tt.dictionary))
		_, err := ParseXRefStream(src, XRefOptions{})
		if err == nil || !strings.Contains(err.Error(), tt.want) { t.Fatalf("parse error = %v, want %q", err, tt.want) }
	}) }
}

func TestParseXRefStreamRejectsRoundedFractionalSize(t *testing.T) {
	src := []byte("4 0 obj << /Type /XRef /Size 1.00000000000000001 /W [1 0 0] /Length 0 >> stream\n\nendstream endobj")
	_, err := ParseXRefStream(src, XRefOptions{})
	if err == nil || !strings.Contains(err.Error(), "invalid xref stream /Size") {
		t.Fatalf("parse error = %v, want invalid /Size", err)
	}
}
