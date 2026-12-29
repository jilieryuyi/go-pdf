package syntax

import (
	"bytes"
	"fmt"
	"testing"
)

func FuzzParseXRefTable(f *testing.F) {
	f.Add([]byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>"))
	f.Add([]byte("xref\n0 2\n0000000000 65535 f\n0000000017 00000 n\ntrailer << /Size 2 >>"))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = ParseXRefTable(data, XRefOptions{MaxEntries: 4096, Parser: ParserOptions{
			MaxDepth: 32, MaxObjects: 8192, MaxArrayElements: 4096, MaxDictEntries: 4096,
			Lexer: LexerOptions{MaxTokenBytes: 1 << 16},
		}})
	})
}

// FuzzParseXRefFile exercises the complete file-level XRef path, including
// startxref discovery, classic tables, XRef streams, hybrid supplements and
// incremental /Prev traversal. All parser budgets remain deliberately small
// so malformed inputs cannot turn the fuzz target into an unbounded workload.
func FuzzParseXRefFile(f *testing.F) {
	classic := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\nstartxref\n0\n%%EOF")
	f.Add(classic)

	xrefStream := []byte("1 0 obj\n<< /Type /XRef /Size 1 /W [1 0 2] /Length 3 >>\nstream\n")
	xrefStream = append(xrefStream, 0, 0xff, 0xff)
	xrefStream = append(xrefStream, []byte("\nendstream\nendobj\nstartxref\n0\n%%EOF")...)
	f.Add(xrefStream)

	oldRevision := "xref\\n0 1\\n0000000000 65535 f\\ntrailer << /Size 1 >>\\n"
	newOffset := len(oldRevision)
	incremental := oldRevision + fmt.Sprintf("xref\\n0 1\\n0000000000 65535 f\\ntrailer << /Size 1 /Prev 0 >>\\nstartxref\\n%d\\n%%%%EOF", newOffset)
	f.Add([]byte(incremental))

	classic := "xref\\n0 1\\n0000000000 65535 f\\n"
	placeholder := fmt.Sprintf("trailer << /Size 2 /XRefStm %010d >>\\n", 0)
	supplementOffset := len(classic) + len(placeholder)
	trailer := fmt.Sprintf("trailer << /Size 2 /XRefStm %010d >>\\n", supplementOffset)
	records := []byte{1, byte(supplementOffset >> 24), byte(supplementOffset >> 16), byte(supplementOffset >> 8), byte(supplementOffset), 0, 0}
	supplement := fmt.Sprintf("1 0 obj\\n<< /Type /XRef /Size 2 /W [1 4 2] /Index [1 1] /Length %d >>\\nstream\\n", len(records))
	hybrid := []byte(classic + trailer + supplement)
	hybrid = append(hybrid, records...)
	hybrid = append(hybrid, []byte("\\nendstream\\nendobj\\nstartxref\\n0\\n%%EOF")...)
	f.Add(hybrid)

	f.Add([]byte("startxref\n0\n%%EOF"))
	f.Add([]byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev 0 >>\nstartxref\n0\n%%EOF"))

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			t.Skip()
		}
		opts := XRefFileOptions{
			MaxTailBytes:    64 << 10,
			MaxSectionBytes: 64 << 10,
			MaxRevisions:    16,
			MaxTotalEntries: 4096,
			Table: XRefOptions{
				MaxEntries: 4096,
				Parser: ParserOptions{
					MaxDepth:         32,
					MaxObjects:       8192,
					MaxArrayElements: 4096,
					MaxDictEntries:   4096,
					Lexer: LexerOptions{
						MaxTokenBytes: 1 << 16,
					},
				},
			},
		}
		_, _ = ParseXRefFile(bytes.NewReader(data), int64(len(data)), opts)
	})
}
