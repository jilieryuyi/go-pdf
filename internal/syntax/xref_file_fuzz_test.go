package syntax

import (
	"bytes"
	"testing"
)

func FuzzLocateStartXRef(f *testing.F) {
	f.Add([]byte("startxref\n0\n%%EOF"))
	f.Add([]byte("%PDF-1.7\nstartxref\n12\n%%EOF\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 { t.Skip() }
		_, _ = LocateStartXRef(bytes.NewReader(data), int64(len(data)), 1<<20)
	})
}

func FuzzParseXRefChain(f *testing.F) {
	f.Add([]byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\nstartxref\n0\n%%EOF"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 { t.Skip() }
		_, _ = ParseXRefChain(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{
			MaxTailBytes: 1 << 20, MaxSectionBytes: 1 << 16, MaxRevisions: 8,
			Table: XRefOptions{MaxEntries: 4096},
		})
	})
}
