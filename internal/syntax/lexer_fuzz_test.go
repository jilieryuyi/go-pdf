package syntax

import "testing"

func FuzzLexerNeverPanicsOrStalls(f *testing.F) {
	for _,seed:=range [][]byte{
		[]byte("<< /Type /Catalog >>"),
		[]byte("(nested (literal) string)"),
		[]byte("<4142ff>"),
		[]byte("% comment\n1 0 R"),
		[]byte("/Name#20With#23Escapes"),
	} { f.Add(seed) }
	f.Fuzz(func(t *testing.T,data []byte) {
		l:=NewLexer(data,LexerOptions{MaxTokenBytes:1<<20})
		for i:=0;i<=len(data)+1;i++ {
			tok,err:=l.Next()
			if err!=nil || tok.Kind==TokenEOF { return }
			if l.Offset()<=tok.Offset { t.Fatalf("lexer did not advance: %#v",tok) }
		}
		t.Fatal("lexer exceeded token bound")
	})
}
