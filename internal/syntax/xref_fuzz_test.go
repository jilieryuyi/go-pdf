package syntax

import "testing"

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
