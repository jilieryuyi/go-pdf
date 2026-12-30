package syntax

import (
	"bytes"
	"testing"
)

// FuzzLocateStartXRef concentrates mutations on bounded tail scanning,
// marker boundaries, and strict startxref offset parsing.
func FuzzLocateStartXRef(f *testing.F) {
	for _, seed := range [][]byte{
		[]byte("startxref\n0\n%%EOF"),
		[]byte("%PDF-1.7\nstartxref\n12\n%%EOF\n"),
		[]byte("% comment mentions startxref\n0\n%%EOF\n"),
		[]byte("startxref\n+12\n%%EOF"),
		[]byte("startxref\n-1\n%%EOF"),
		[]byte("startxref\n18446744073709551616\n%%EOF"),
		[]byte("xstartxref\n0\n%%EOF\n"),
		[]byte("startxref0\n%%EOF\n"),
		[]byte("startxref\n0\n%%EOFjunk"),
		[]byte("startxref\n0\n%%EOF\nstartxref\n1\n%%EOF\n"),
		[]byte("    startxref\n0\n%%EOF\n"),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			t.Skip()
		}
		_, _ = LocateStartXRef(bytes.NewReader(data), int64(len(data)), 64<<10)
	})
}

func FuzzParseXRefChain(f *testing.F) {
	f.Add([]byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\nstartxref\n0\n%%EOF"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			t.Skip()
		}
		_, _ = ParseXRefChain(bytes.NewReader(data), int64(len(data)), 0, xrefFileFuzzOptions())
	})
}
