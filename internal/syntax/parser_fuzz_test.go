package syntax

import "testing"

func FuzzParseObject(f *testing.F) {
	for _, seed := range [][]byte{
		[]byte("null"),
		[]byte("[1 true /Name (text)]"),
		[]byte("<< /A 1 /B [2 3] >>"),
		[]byte("12 0 R"),
		[]byte("<< /Length 4 >>"),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = ParseObject(data, ParserOptions{
			MaxDepth: 64, MaxArrayElements: 4096, MaxDictEntries: 4096,
			Lexer: LexerOptions{MaxTokenBytes: 1 << 16},
		})
	})
}
