package syntax

import "testing"

func TestLiteralStringNormalizesUnescapedLineEndings(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  string
	}{
		{"(a\rb)", "a\nb"},
		{"(a\nb)", "a\nb"},
		{"(a\r\nb)", "a\nb"},
	} {
		lexer := NewLexer([]byte(tc.input), LexerOptions{})
		token, err := lexer.Next()
		if err != nil {
			t.Fatalf("input %q: %v", tc.input, err)
		}
		if got := string(token.Bytes); got != tc.want {
			t.Errorf("input %q: got %q, want %q", tc.input, got, tc.want)
		}
	}
}
