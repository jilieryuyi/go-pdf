package syntax

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func xrefFileWithMalformedRevisionPointer(key, value string) []byte {
	prefix := []byte("%PDF-1.7\n")
	xrefOffset := len(prefix)
	section := fmt.Sprintf(
		"xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /%s %s >>\n",
		key,
		value,
	)
	data := append(append([]byte(nil), prefix...), []byte(section)...)
	return append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", xrefOffset))...)
}

func TestParseXRefFileRejectsMalformedRevisionPointers(t *testing.T) {
	for _, tc := range []struct {
		name        string
		key         string
		value       string
		wantMessage string
	}{
		{name: "negative Prev", key: "Prev", value: "-1", wantMessage: "invalid trailer /Prev offset: must be an unsigned integer"},
		{name: "fractional Prev", key: "Prev", value: "1.5", wantMessage: "invalid trailer /Prev offset: must be an unsigned integer"},
		{name: "overflowing Prev", key: "Prev", value: "18446744073709551616", wantMessage: "invalid trailer /Prev offset: must be an unsigned integer"},
		{name: "negative XRefStm", key: "XRefStm", value: "-1", wantMessage: "invalid trailer /XRefStm offset: must be an unsigned integer"},
		{name: "fractional XRefStm", key: "XRefStm", value: "1.5", wantMessage: "invalid trailer /XRefStm offset: must be an unsigned integer"},
		{name: "overflowing XRefStm", key: "XRefStm", value: "18446744073709551616", wantMessage: "invalid trailer /XRefStm offset: must be an unsigned integer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := xrefFileWithMalformedRevisionPointer(tc.key, tc.value)
			_, err := ParseXRefFile(bytes.NewReader(data), int64(len(data)), XRefFileOptions{})
			if err == nil || !strings.Contains(err.Error(), tc.wantMessage) {
				t.Fatalf("ParseXRefFile() error = %v, want %q", err, tc.wantMessage)
			}
		})
	}
}

func FuzzParseXRefFile(f *testing.F) {
	f.Add([]byte("%PDF-1.7\nxref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\nstartxref\n9\n%%EOF\n"))
	for _, tc := range []struct {
		key   string
		value string
	}{
		{key: "Prev", value: "-1"},
		{key: "Prev", value: "1.5"},
		{key: "Prev", value: "18446744073709551616"},
		{key: "XRefStm", value: "-1"},
		{key: "XRefStm", value: "1.5"},
		{key: "XRefStm", value: "18446744073709551616"},
	} {
		f.Add(xrefFileWithMalformedRevisionPointer(tc.key, tc.value))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			t.Skip()
		}
		_, _ = ParseXRefFile(bytes.NewReader(data), int64(len(data)), xrefFileFuzzOptions())
	})
}
