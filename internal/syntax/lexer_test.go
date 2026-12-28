package syntax

import (
	"reflect"
	"testing"

	"bytes")

func TestLexerPDFTokens(t *testing.T) {
	src:=[]byte("% comment\r\n1 -2.5 /A#20B [ true null << /K (a\\n(b)\\053) >> ]")
	l:=NewLexer(src,LexerOptions{})
	var got []Token
	for { tok,err:=l.Next(); if err!=nil{t.Fatal(err)}; got=append(got,tok); if tok.Kind==TokenEOF{break} }
	if got[0].Kind!=TokenNumber || got[0].Number!=1 { t.Fatalf("first token: %#v",got[0]) }
	if got[1].Kind!=TokenNumber || got[1].Number!=-2.5 { t.Fatalf("second token: %#v",got[1]) }
	if got[2].Kind!=TokenName || string(got[2].Bytes)!="A B" { t.Fatalf("name: %#v",got[2]) }
	var str Token
	for _,tok:=range got { if tok.Kind==TokenLiteralString { str=tok } }
	if !reflect.DeepEqual(str.Bytes,[]byte("a\n(b)+")) { t.Fatalf("literal string = %q",str.Bytes) }
	for _,kind:=range []TokenKind{TokenArrayStart,TokenKeyword,TokenKeyword,TokenDictStart,TokenName,TokenLiteralString,TokenDictEnd,TokenArrayEnd,TokenEOF} {
		found:=false; for _,tok:=range got { if tok.Kind==kind {found=true;break} }; if !found {t.Errorf("missing token kind %d",kind)}
	}
}

func TestLexerHexAndNameEscapes(t *testing.T) {
	l:=NewLexer([]byte("/A#2fB <4 1F a>"),LexerOptions{})
	n,err:=l.Next(); if err!=nil{t.Fatal(err)}
	if string(n.Bytes)!="A/B" {t.Fatalf("name=%q",n.Bytes)}
	h,err:=l.Next(); if err!=nil{t.Fatal(err)}
	if !reflect.DeepEqual(h.Bytes,[]byte{0x41,0xfa}) {t.Fatalf("hex=%x",h.Bytes)}
}

func TestLexerRejectsMalformedStrings(t *testing.T) {
	for _,src:=range []string{"(unterminated","<0G>","<12","/bad#x"} {
		l:=NewLexer([]byte(src),LexerOptions{})
		if _,err:=l.Next(); err==nil {t.Errorf("expected error for %q",src)}
	}
}

func TestLexerNumberGrammar(t *testing.T) {
	for _,tc:=range []struct{s string;ok bool}{{"+1",true},{"-.5",true},{".",false},{"1.",true},{"1e3",false},{"--1",false}} {
		if isPDFNumber([]byte(tc.s))!=tc.ok {t.Errorf("isPDFNumber(%q)",tc.s)}
	}
}

func TestLexerHexStringCountsWhitespaceAgainstTokenLimit(t *testing.T) {
	input := []byte("<" + string(bytes.Repeat([]byte{' '}, 32)) + ">")
	lexer := NewLexer(input, LexerOptions{MaxTokenBytes: 8})
	if _, err := lexer.Next(); err == nil {
		t.Fatal("expected oversized whitespace-only hex string to exceed token limit")
	}
}

func TestLexerHexStringDecodesOddNibbleWithoutIntermediateNibbles(t *testing.T) {
	lexer := NewLexer([]byte("<ABC>"), LexerOptions{})
	token, err := lexer.Next()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(token.Bytes, []byte{0xAB, 0xC0}) {
		t.Fatalf("decoded hex bytes = %x, want abc0", token.Bytes)
	}
}
