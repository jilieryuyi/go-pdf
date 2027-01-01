package syntax

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
)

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
		valid, err := isPDFNumberContext(context.Background(), []byte(tc.s))
		if err != nil {
			t.Fatalf("isPDFNumberContext(%q) returned error: %v", tc.s, err)
		}
		if valid != tc.ok {
			t.Errorf("isPDFNumberContext(%q) = %t, want %t", tc.s, valid, tc.ok)
		}
	}
}


func TestLexerTokenBudgetErrorDoesNotAdvanceOrAllowSuffixRetry(t *testing.T) {
	lexer := NewLexer([]byte("abcdef "), LexerOptions{MaxTokenBytes: 3})

	for attempt := 1; attempt <= 2; attempt++ {
		if token, err := lexer.Next(); err == nil {
			t.Fatalf("Next() attempt %d accepted oversized token suffix: %#v", attempt, token)
		}
		if got := lexer.Offset(); got != 0 {
			t.Fatalf("lexer offset after failed attempt %d = %d, want 0", attempt, got)
		}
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

func TestLexerLiteralStringCountsCompleteSourceTokenAgainstLimit(t *testing.T) {
	for _, tc := range []struct {
		name string
		input string
		max int
		wantErr bool
	}{
		{name: "empty string closing delimiter", input: "()", max: 1, wantErr: true},
		{name: "empty string exact limit", input: "()", max: 2},
		{name: "ordinary string closing delimiter", input: "(a)", max: 2, wantErr: true},
		{name: "line continuation source bytes", input: "(\\\\\\n)", max: 3, wantErr: true},
		{name: "octal escape source bytes", input: "(\\\\123)", max: 5, wantErr: true},
		{name: "ordinary string exact limit", input: "(a)", max: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lexer := NewLexer([]byte(tc.input), LexerOptions{MaxTokenBytes: tc.max})
			token, err := lexer.Next()
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Next() accepted %q with MaxTokenBytes=%d", tc.input, tc.max)
				}
				return
			}
			if err != nil {
				t.Fatalf("Next() rejected exact-limit token %q: %v", tc.input, err)
			}
			if token.Kind != TokenLiteralString || token.End-token.Offset != len(tc.input) {
				t.Fatalf("token = %#v, want complete literal string spanning %d source bytes", token, len(tc.input))
			}
		})
	}
}

func TestLexerRejectsPDFNumbersOutsideFloat64Range(t *testing.T) {
	for _, input := range []string{
		"1" + strings.Repeat("0", 309),
		"0." + strings.Repeat("0", 400) + "1",
		"-0." + strings.Repeat("0", 400) + "1",
	} {
		lexer := NewLexer([]byte(input), LexerOptions{})
		if token, err := lexer.Next(); err == nil {
			t.Errorf("Next() accepted out-of-range number %q as %#v", input, token)
		}
	}

	// The largest finite float64 is still a valid representable result.
	maxFinite := "17976931348623157" + strings.Repeat("0", 292)
	lexer := NewLexer([]byte(maxFinite), LexerOptions{})
	token, err := lexer.Next()
	if err != nil {
		t.Fatalf("Next() rejected largest finite float64 decimal: %v", err)
	}
	if token.Kind != TokenNumber || token.Number != math.MaxFloat64 {
		t.Fatalf("largest finite token = %#v, want TokenNumber(math.MaxFloat64)", token)
	}

	// A literal zero remains valid; only non-zero values rounded down to zero
	// are rejected.
	lexer = NewLexer([]byte("-0.000"), LexerOptions{})
	token, err = lexer.Next()
	if err != nil || token.Kind != TokenNumber || token.Number != 0 {
		t.Fatalf("zero token = %#v, err = %v", token, err)
	}
}


type cancelAfterChecksContext struct {
	context.Context
	checks      int
	cancelAfter int
	cancelErr   error
}

func (c *cancelAfterChecksContext) Err() error {
	c.checks++
	if c.checks >= c.cancelAfter {
		if c.cancelErr != nil {
			return c.cancelErr
		}
		return context.Canceled
	}
	return nil
}

func TestLexerNextContextCancelsDuringLongComment(t *testing.T) {
	input := append([]byte("%"), bytes.Repeat([]byte{'x'}, 1<<20)...)
	input = append(input, '\n', '1')
	lexer := NewLexer(input, LexerOptions{})
	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 3}
	if token, err := lexer.NextContext(ctx); err != context.Canceled {
		t.Fatalf("NextContext() = (%#v, %v), want context.Canceled", token, err)
	}
}


func TestLexerNextContextCancelsDuringLongScans(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
	}{
		{name: "whitespace", input: append(bytes.Repeat([]byte{' '}, 1<<20), '1')},
		{name: "comment", input: append(append([]byte{'%'}, bytes.Repeat([]byte{'x'}, 1<<20)...), '\n', '1')},
		{name: "generic token", input: bytes.Repeat([]byte{'x'}, 1<<20)},
		{name: "name", input: append([]byte{'/'}, bytes.Repeat([]byte{'x'}, 1<<20)...)},
		{name: "literal string", input: append(append([]byte{'('}, bytes.Repeat([]byte{'x'}, 1<<20)...), ')')},
		{name: "hex string", input: append(append([]byte{'<'}, bytes.Repeat([]byte{'A'}, 1<<20)...), '>')},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			lexer := NewLexer(test.input, LexerOptions{})
			ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 3}
			if token, err := lexer.NextContext(ctx); err != context.Canceled {
				t.Fatalf("NextContext() = (%#v, %v), want context.Canceled", token, err)
			}
		})
	}
}



func TestLexerNextContextCancelsDuringNameDecodingAndCanBeRetried(t *testing.T) {
	input := append([]byte{'/'}, bytes.Repeat([]byte{'x'}, 1<<20)...)
	lexer := NewLexer(input, LexerOptions{})

	// NextContext and whitespace skipping make two checks; scanning the name
	// makes 1,024 more. Cancel on the third periodic check in decodeNameContext
	// to exercise cancellation after the source scan has completed.
	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 1029}
	if token, err := lexer.NextContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("NextContext() = (%#v, %v), want an error wrapping context.Canceled", token, err)
	}
	if got := lexer.Offset(); got != 0 {
		t.Fatalf("lexer offset after decode cancellation = %d, want 0", got)
	}

	token, err := lexer.Next()
	if err != nil {
		t.Fatalf("retry Next() failed: %v", err)
	}
	if !bytes.Equal(token.Raw, input) {
		t.Fatalf("retry token raw length = %d, want %d", len(token.Raw), len(input))
	}
	if !bytes.Equal(token.Bytes, input[1:]) {
		t.Fatalf("retry decoded name length = %d, want %d", len(token.Bytes), len(input)-1)
	}
}

func TestLexerNextContextDeadlineExceededCanBeRetried(t *testing.T) {
	input := append([]byte{'/'}, bytes.Repeat([]byte{'x'}, 1<<20)...)
	lexer := NewLexer(input, LexerOptions{})
	ctx := &cancelAfterChecksContext{
		Context: context.Background(), cancelAfter: 3, cancelErr: context.DeadlineExceeded,
	}

	if token, err := lexer.NextContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("NextContext() = (%#v, %v), want an error wrapping context.DeadlineExceeded", token, err)
	}
	if got := lexer.Offset(); got != 0 {
		t.Fatalf("lexer offset after deadline cancellation = %d, want 0", got)
	}

	token, err := lexer.Next()
	if err != nil {
		t.Fatalf("retry Next() failed: %v", err)
	}
	if !bytes.Equal(token.Raw, input) {
		t.Fatalf("retry token raw length = %d, want %d", len(token.Raw), len(input))
	}
	if !bytes.Equal(token.Bytes, input[1:]) {
		t.Fatalf("retry decoded name length = %d, want %d", len(token.Bytes), len(input)-1)
	}
}

func TestLexerNextContextDeadlineExceededCanBeRetriedAcrossScans(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
		want  []byte
	}{
		{name: "whitespace", input: append(bytes.Repeat([]byte{' '}, 1<<20), '4', '2'), want: []byte("42")},
		{name: "comment", input: append(append([]byte{'%'}, bytes.Repeat([]byte{'x'}, 1<<20)...), '\n', '4', '2'), want: []byte("42")},
		{name: "generic token", input: bytes.Repeat([]byte{'x'}, 1<<20), want: bytes.Repeat([]byte{'x'}, 1<<20)},
		{name: "name", input: append([]byte{'/'}, bytes.Repeat([]byte{'x'}, 1<<20)...), want: append([]byte{'/'}, bytes.Repeat([]byte{'x'}, 1<<20)...)},
		{name: "literal string", input: append(append([]byte{'('}, bytes.Repeat([]byte{'x'}, 1<<20)...), ')'), want: append(append([]byte{'('}, bytes.Repeat([]byte{'x'}, 1<<20)...), ')')},
		{name: "hex string", input: append(append([]byte{'<'}, bytes.Repeat([]byte{'A'}, 1<<20)...), '>'), want: append(append([]byte{'<'}, bytes.Repeat([]byte{'A'}, 1<<20)...), '>')},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			lexer := NewLexer(test.input, LexerOptions{})
			ctx := &cancelAfterChecksContext{
				Context: context.Background(), cancelAfter: 3, cancelErr: context.DeadlineExceeded,
			}
			if token, err := lexer.NextContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("NextContext() = (%#v, %v), want context.DeadlineExceeded", token, err)
			}
			if got := lexer.Offset(); got != 0 {
				t.Fatalf("lexer offset after deadline expiration = %d, want 0", got)
			}
			token, err := lexer.Next()
			if err != nil {
				t.Fatalf("retry Next() failed: %v", err)
			}
			if !bytes.Equal(token.Raw, test.want) {
				t.Fatalf("retry token raw length = %d, want %d", len(token.Raw), len(test.want))
			}
		})
	}
}

func TestLexerNextContextCancellationCanBeRetried(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
		want  string
	}{
		{name: "whitespace", input: append(bytes.Repeat([]byte{' '}, 1<<20), '4', '2'), want: "42"},
		{name: "comment", input: append(append([]byte{'%'}, bytes.Repeat([]byte{'x'}, 1<<20)...), '\n', '4', '2'), want: "42"},
		{name: "generic token", input: bytes.Repeat([]byte{'x'}, 1<<20), want: strings.Repeat("x", 1<<20)},
		{name: "name", input: append([]byte{'/'}, bytes.Repeat([]byte{'x'}, 1<<20)...), want: "/" + strings.Repeat("x", 1<<20)},
		{name: "literal string", input: append(append([]byte{'('}, bytes.Repeat([]byte{'x'}, 1<<20)...), ')'), want: "(" + strings.Repeat("x", 1<<20) + ")"},
		{name: "hex string", input: append(append([]byte{'<'}, bytes.Repeat([]byte{'A'}, 1<<20)...), '>'), want: "<" + strings.Repeat("A", 1<<20) + ">"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			lexer := NewLexer(test.input, LexerOptions{})
			ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 3}
			if token, err := lexer.NextContext(ctx); err != context.Canceled {
				t.Fatalf("NextContext() = (%#v, %v), want context.Canceled", token, err)
			}
			if got := lexer.Offset(); got != 0 {
				t.Fatalf("lexer offset after cancellation = %d, want 0", got)
			}
			token, err := lexer.Next()
			if err != nil {
				t.Fatalf("retry Next() failed: %v", err)
			}
			if string(token.Raw) != test.want {
				t.Fatalf("retry token raw length=%d, want length=%d", len(token.Raw), len(test.want))
			}
		})
	}
}


func TestLexerDictionaryDelimitersRespectTokenByteLimit(t *testing.T) {
	for _, tc := range []struct {
		name string
		input string
		wantKind TokenKind
	}{
		{name: "dictionary start", input: "<<", wantKind: TokenDictStart},
		{name: "dictionary end", input: ">>", wantKind: TokenDictEnd},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tooSmall := NewLexer([]byte(tc.input), LexerOptions{MaxTokenBytes: 1})
			if token, err := tooSmall.Next(); err == nil {
				t.Fatalf("Next() accepted %q with MaxTokenBytes=1: %#v", tc.input, token)
			}

			exact := NewLexer([]byte(tc.input), LexerOptions{MaxTokenBytes: 2})
			token, err := exact.Next()
			if err != nil {
				t.Fatalf("Next() rejected exact two-byte token %q: %v", tc.input, err)
			}
			if token.Kind != tc.wantKind || token.End-token.Offset != 2 {
				t.Fatalf("token = %#v, want kind %v spanning two bytes", token, tc.wantKind)
			}
		})
	}
}


func TestLexerNextInlineImageIDRespectsTokenByteLimit(t *testing.T) {
	for _, tc := range []struct {
		name string
		maxTokenBytes int
		wantErr bool
	}{
		{name: "below token length", maxTokenBytes: 1, wantErr: true},
		{name: "exact token length", maxTokenBytes: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The parser calls this fast path after consuming BI and all dictionary
			// entries, so the lexer is positioned directly at the ID operator.
			lexer := NewLexer([]byte("ID\nEI"), LexerOptions{MaxTokenBytes: tc.maxTokenBytes})
			token, ok, err := lexer.NextInlineImageID(false)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NextInlineImageID() = (%#v, %v, %v), want token-byte limit error", token, ok, err)
				}
				if ok {
					t.Fatalf("NextInlineImageID() reported a token despite limit error: %#v", token)
				}
				if got := lexer.Offset(); got != 0 {
					t.Fatalf("lexer offset after ID token budget error = %d, want original offset 0", got)
				}
				return
			}
			if err != nil || !ok {
				t.Fatalf("NextInlineImageID() = (%#v, %v, %v), want ID token", token, ok, err)
			}
			if token.Kind != TokenKeyword || string(token.Raw) != "ID" || token.End-token.Offset != 2 {
				t.Fatalf("ID token = %#v, want exact two-byte keyword", token)
			}
		})
	}
}


func TestLexerNextInlineImageIDRequiresSeparatorUnlessAllowed(t *testing.T) {
	tests := []struct {
		name                  string
		input                 string
		allowMissingSeparator bool
		wantOK                bool
	}{
		{name: "EOF without separator", input: "ID", wantOK: false},
		{name: "whitespace separator", input: "ID\n", wantOK: true},
		{name: "EOF with explicitly allowed missing separator", input: "ID", allowMissingSeparator: true, wantOK: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			lexer := NewLexer([]byte(test.input), LexerOptions{})
			token, ok, err := lexer.NextInlineImageID(test.allowMissingSeparator)
			if err != nil {
				t.Fatalf("NextInlineImageID() error = %v, want nil", err)
			}
			if ok != test.wantOK {
				t.Fatalf("NextInlineImageID() ok = %v, want %v", ok, test.wantOK)
			}
			if test.wantOK {
				if token.Kind != TokenKeyword || string(token.Raw) != "ID" {
					t.Fatalf("NextInlineImageID() token = %#v, want ID keyword", token)
				}
			} else {
				if token.Kind != 0 || len(token.Raw) != 0 {
					t.Fatalf("NextInlineImageID() returned token for missing separator: %#v", token)
				}
				if got := lexer.Offset(); got != 0 {
					t.Fatalf("offset after missing-separator rejection = %d, want 0", got)
				}
			}
		})
	}
}

func TestLexerNextInlineImageIDContextCancelsBeforeReturningToken(t *testing.T) {
	lexer := NewLexer([]byte("ID\n"), LexerOptions{})
	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 2}

	token, ok, err := lexer.NextInlineImageIDContext(ctx, false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("NextInlineImageIDContext() error = %v, want context.Canceled", err)
	}
	if ok {
		t.Fatalf("NextInlineImageIDContext() ok = true, want false on cancellation")
	}
	if token.Kind != 0 || len(token.Raw) != 0 || token.Offset != 0 || token.End != 0 {
		t.Fatalf("NextInlineImageIDContext() returned partial token on cancellation: %#v", token)
	}
	if got := lexer.Offset(); got != 0 {
		t.Fatalf("offset after cancellation = %d, want original offset 0", got)
	}

	token, ok, err = lexer.NextInlineImageID(false)
	if err != nil || !ok || string(token.Raw) != "ID" {
		t.Fatalf("retry NextInlineImageID() = (%#v, %v, %v), want ID token", token, ok, err)
	}
}

func TestLexerInlineImageExactBudgetWithIDLineEnding(t *testing.T) {
	lineEndings := []struct {
		name  string
		bytes string
	}{
		{name: "LF", bytes: "\n"},
		{name: "CR", bytes: "\r"},
		{name: "CRLF", bytes: "\r\n"},
	}
	for _, idSeparator := range lineEndings {
		for _, eiSeparator := range lineEndings {
			t.Run(idSeparator.name+"/"+eiSeparator.name, func(t *testing.T) {
				input := []byte("ID" + idSeparator.bytes + "xy" + eiSeparator.bytes + "EI")
				lexer := NewLexer(input, LexerOptions{})
				token, ok, err := lexer.NextInlineImageID(false)
				if err != nil || !ok {
					t.Fatalf("NextInlineImageID() = (%#v, %v, %v)", token, ok, err)
				}
				data, err := lexer.ReadInlineImageDataAfterID(token, 2, false)
				if err != nil {
					t.Fatalf("ReadInlineImageDataAfterID() rejected exact payload budget: %v", err)
				}
				if !bytes.Equal(data, []byte("xy")) {
					t.Fatalf("image data = %q, want xy", data)
				}
			})
		}
	}
}
func TestLexerInlineImageRejectsTerminatorBeyondScanBudget(t *testing.T) {
	// A CRLF immediately before EI is the largest separator allowance.
	// Moving EI one byte farther must exceed the bounded search window,
	// even though the payload itself is still only two bytes.
	input := []byte("ID\nxy\r\n EI")
	lexer := NewLexer(input, LexerOptions{})
	token, ok, err := lexer.NextInlineImageID(false)
	if err != nil || !ok {
		t.Fatalf("NextInlineImageID() = (%#v, %v, %v)", token, ok, err)
	}
	if _, err := lexer.ReadInlineImageDataAfterID(token, 2, false); err == nil {
		t.Fatal("ReadInlineImageDataAfterID() accepted an EI terminator beyond the scan budget")
	}
	if got := lexer.Offset(); got != token.End {
		t.Fatalf("lexer offset after scan-budget failure = %d, want post-ID offset %d", got, token.End)
	}
}
func TestLexerInlineImageLeadingWhitespaceCountsAgainstScanBudget(t *testing.T) {
	lexer := NewLexer([]byte("     x EI"), LexerOptions{})
	if _, err := lexer.readInlineImageData(2, true); err == nil {
		t.Fatal("readInlineImageData() accepted leading whitespace beyond its bounded scan budget")
	}
}


func TestLexerInlineImageScansObserveCancellationAndCanBeRetried(t *testing.T) {
	t.Run("ID whitespace and comments", func(t *testing.T) {
		input := append([]byte("%"), bytes.Repeat([]byte{'x'}, 1<<20)...)
		input = append(input, '\n', 'I', 'D', '\n', 'E', 'I')
		lexer := NewLexer(input, LexerOptions{})
		ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 3}
		if _, _, err := lexer.NextInlineImageIDContext(ctx, false); !errors.Is(err, context.Canceled) {
			t.Fatalf("NextInlineImageIDContext() error = %v, want context.Canceled", err)
		}
		if got := lexer.Offset(); got != 0 {
			t.Fatalf("offset after cancellation = %d, want 0", got)
		}
		token, ok, err := lexer.NextInlineImageID(false)
		if err != nil || !ok || string(token.Raw) != "ID" {
			t.Fatalf("retry NextInlineImageID() = (%#v, %v, %v)", token, ok, err)
		}
	})

	t.Run("inline image data", func(t *testing.T) {
		input := append([]byte("ID\n"), bytes.Repeat([]byte{'x'}, 1<<20)...)
		input = append(input, ' ', 'E', 'I')
		lexer := NewLexer(input, LexerOptions{})
		token, ok, err := lexer.NextInlineImageID(false)
		if err != nil || !ok {
			t.Fatalf("NextInlineImageID() = (%#v, %v, %v)", token, ok, err)
		}
		ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 3}
		if _, err := lexer.ReadInlineImageDataAfterIDContext(ctx, token, 2<<20, false); !errors.Is(err, context.Canceled) {
			t.Fatalf("ReadInlineImageDataAfterIDContext() error = %v, want context.Canceled", err)
		}
		if got := lexer.Offset(); got != token.End {
			t.Fatalf("offset after cancellation = %d, want ID end %d", got, token.End)
		}
		data, err := lexer.ReadInlineImageDataAfterID(token, 2<<20, false)
		if err != nil || len(data) != 1<<20 {
			t.Fatalf("retry ReadInlineImageDataAfterID() length=%d err=%v", len(data), err)
		}
	})
}


func TestLexerInlineImageDataCopyObservesCancellation(t *testing.T) {
	input := append([]byte("ID\n"), bytes.Repeat([]byte{'x'}, 4096)...)
	input = append(input, ' ', 'E', 'I')
	lexer := NewLexer(input, LexerOptions{})
	token, ok, err := lexer.NextInlineImageID(false)
	if err != nil || !ok {
		t.Fatalf("NextInlineImageID() = (%#v, %v, %v)", token, ok, err)
	}
	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 6}
	if _, err := lexer.ReadInlineImageDataAfterIDContext(ctx, token, 8192, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("ReadInlineImageDataAfterIDContext() error = %v, want context.Canceled", err)
	}
	if got := lexer.Offset(); got != token.End {
		t.Fatalf("offset after canceled copy = %d, want ID end %d", got, token.End)
	}
	data, err := lexer.ReadInlineImageDataAfterID(token, 8192, false)
	if err != nil || len(data) != 4096 {
		t.Fatalf("retry ReadInlineImageDataAfterID() length=%d err=%v", len(data), err)
	}
}


func TestLexerReadInlineImageDataAfterIDRejectsStaleAndMismatchedTokens(t *testing.T) {
	lexer := NewLexer([]byte("ID\nx EI ID\ny EI"), LexerOptions{})
	first, ok, err := lexer.NextInlineImageID(false)
	if err != nil || !ok {
		t.Fatalf("first NextInlineImageID() = (%#v, %v, %v)", first, ok, err)
	}
	firstData, err := lexer.ReadInlineImageDataAfterID(first, 16, false)
	if err != nil || string(firstData) != "x" {
		t.Fatalf("first image data = %q, err = %v", firstData, err)
	}

	second, ok, err := lexer.NextInlineImageID(false)
	if err != nil || !ok {
		t.Fatalf("second NextInlineImageID() = (%#v, %v, %v)", second, ok, err)
	}
	before := lexer.Offset()

	if _, err := lexer.ReadInlineImageDataAfterID(first, 16, false); err == nil {
		t.Fatal("ReadInlineImageDataAfterID() accepted a stale token from an earlier inline image")
	}
	if got := lexer.Offset(); got != before {
		t.Fatalf("offset after stale-token rejection = %d, want %d", got, before)
	}

	mismatched := second
	mismatched.End++
	if _, err := lexer.ReadInlineImageDataAfterID(mismatched, 16, false); err == nil {
		t.Fatal("ReadInlineImageDataAfterID() accepted a token with an inconsistent end offset")
	}
	if got := lexer.Offset(); got != before {
		t.Fatalf("offset after mismatched-token rejection = %d, want %d", got, before)
	}

	negativeEnd := second
	negativeEnd.End = negativeEnd.Offset - 1
	if _, err := lexer.ReadInlineImageDataAfterID(negativeEnd, 16, false); err == nil {
		t.Fatal("ReadInlineImageDataAfterID() accepted a token whose end precedes its offset")
	}
	if got := lexer.Offset(); got != before {
		t.Fatalf("offset after negative-end rejection = %d, want %d", got, before)
	}

	secondData, err := lexer.ReadInlineImageDataAfterID(second, 16, false)
	if err != nil || string(secondData) != "y" {
		t.Fatalf("second image data = %q, err = %v", secondData, err)
	}
}

func TestLexerInlineImageTerminatorDelimiterBoundaries(t *testing.T) {
	for _, delimiter := range []byte{0, ' ', '\t', '\n', '\r', '\f', '(', ')', '<', '>', '[', ']', '{', '}', '/', '%'} {
		t.Run(fmt.Sprintf("after_%02x", delimiter), func(t *testing.T) {
			input := append([]byte("ID\npayload EI"), delimiter)
			input = append(input, []byte("tail")...)
			lexer := NewLexer(input, LexerOptions{})
			token, ok, err := lexer.NextInlineImageID(false)
			if err != nil || !ok {
				t.Fatalf("NextInlineImageID() = (%#v, %v, %v)", token, ok, err)
			}
			data, err := lexer.ReadInlineImageDataAfterID(token, 7, false)
			if err != nil {
				t.Fatalf("ReadInlineImageDataAfterID() rejected delimiter 0x%02x: %v", delimiter, err)
			}
			if string(data) != "payload" {
				t.Fatalf("image data = %q, want payload", data)
			}
			if got := lexer.Offset(); got != len("ID\npayload EI") {
				t.Fatalf("lexer offset = %d, want %d (immediately after EI)", got, len("ID\npayload EI"))
			}
			if lexer.Offset() >= len(input) || input[lexer.Offset()] != delimiter {
				t.Fatalf("byte after EI is missing or offset is invalid; offset=%d, want delimiter 0x%02x", lexer.Offset(), delimiter)
			}
		})
	}
}

func TestLexerInlineImageRejectsNonDelimiterEIContinuation(t *testing.T) {
	for _, tc := range []struct {
		name string
		payload string
	}{
		{name: "keyword continuation", payload: "payload EIq tail"},
		{name: "digit continuation", payload: "payload EI7 tail"},
		{name: "underscore continuation", payload: "payload EI_tail"},
		{name: "missing preceding whitespace", payload: "payloadEI tail"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := []byte("ID\n" + tc.payload + " EI")
			lexer := NewLexer(input, LexerOptions{})
			token, ok, err := lexer.NextInlineImageID(false)
			if err != nil || !ok {
				t.Fatalf("NextInlineImageID() = (%#v, %v, %v)", token, ok, err)
			}
			data, err := lexer.ReadInlineImageDataAfterID(token, len(tc.payload), false)
			if err != nil {
				t.Fatalf("ReadInlineImageDataAfterID() = %q, %v", data, err)
			}
			if string(data) != tc.payload {
				t.Fatalf("image data = %q, want %q", data, tc.payload)
			}
		})
	}
}


func TestLexerInlineImageTerminatorLeadingWhitespaceBoundaries(t *testing.T) {
	tests := []struct {
		name      string
		separator string
	}{
		{name: "NUL", separator: "\x00"},
		{name: "tab", separator: "\t"},
		{name: "LF", separator: "\n"},
		{name: "CR", separator: "\r"},
		{name: "FF", separator: "\f"},
		{name: "space", separator: " "},
		{name: "CRLF", separator: "\r\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input := []byte("ID\npayload" + tc.separator + "EI ")
			lexer := NewLexer(input, LexerOptions{})
			token, ok, err := lexer.NextInlineImageID(false)
			if err != nil || !ok {
				t.Fatalf("NextInlineImageID() = (%#v, %v, %v)", token, ok, err)
			}
			data, err := lexer.ReadInlineImageDataAfterID(token, len("payload"), false)
			if err != nil {
				t.Fatalf("ReadInlineImageDataAfterID() rejected exact payload budget: %v", err)
			}
			if !bytes.Equal(data, []byte("payload")) {
				t.Fatalf("image data = %q, want payload", data)
			}
			if got, want := lexer.Offset(), len("ID\npayload"+tc.separator+"EI"); got != want {
				t.Fatalf("lexer offset = %d, want %d immediately after EI", got, want)
			}
		})
	}

	t.Run("preserve whitespace before the terminator separator", func(t *testing.T) {
		input := []byte("ID\npayload \tEI ")
		lexer := NewLexer(input, LexerOptions{})
		token, ok, err := lexer.NextInlineImageID(false)
		if err != nil || !ok {
			t.Fatalf("NextInlineImageID() = (%#v, %v, %v)", token, ok, err)
		}
		data, err := lexer.ReadInlineImageDataAfterID(token, len("payload ")+1, false)
		if err != nil {
			t.Fatalf("ReadInlineImageDataAfterID() failed: %v", err)
		}
		if !bytes.Equal(data, []byte("payload ")) {
			t.Fatalf("image data = %q, want %q", data, "payload ")
		}
	})
}


func TestLexerReadInlineImageDataContextCancelsBeforePayloadAllocation(t *testing.T) {
	input := []byte("\npayload EI")
	lexer := NewLexer(input, LexerOptions{})

	// The first Err call is the scanner entry check. With this short input,
	// no periodic scan check runs; the second call is immediately before
	// allocating the payload buffer.
	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 2}
	data, err := lexer.ReadInlineImageDataContext(ctx, len("payload"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ReadInlineImageDataContext() = (%q, %v), want context.Canceled", data, err)
	}
	if data != nil {
		t.Fatalf("canceled read returned %d payload bytes", len(data))
	}
	if got := lexer.Offset(); got != 0 {
		t.Fatalf("lexer offset after pre-allocation cancellation = %d, want 0", got)
	}

	data, err = lexer.ReadInlineImageData(len("payload"))
	if err != nil {
		t.Fatalf("retry ReadInlineImageData() failed: %v", err)
	}
	if !bytes.Equal(data, []byte("payload")) {
		t.Fatalf("retry image data = %q, want payload", data)
	}
}
func TestLexerReadInlineImageDataContextCancelsDuringCopyAndCanBeRetried(t *testing.T) {
	payload := bytes.Repeat([]byte{'x'}, 64<<10)
	input := append([]byte{'\n'}, payload...)
	input = append(input, []byte(" EI")...)
	lexer := NewLexer(input, LexerOptions{})

	// The initial check plus the periodic scan checks complete before copying.
	// Cancel at the second 32 KiB copy-chunk check to exercise partial-copy
	// cancellation without allowing the lexer offset to advance.
	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 67}
	data, err := lexer.ReadInlineImageDataContext(ctx, len(payload))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ReadInlineImageDataContext() = (%d bytes, %v), want context.Canceled", len(data), err)
	}
	if data != nil {
		t.Fatalf("canceled ReadInlineImageDataContext() returned %d partial bytes", len(data))
	}
	if got := lexer.Offset(); got != 0 {
		t.Fatalf("lexer offset after canceled inline-image copy = %d, want 0", got)
	}

	data, err = lexer.ReadInlineImageData(len(payload))
	if err != nil {
		t.Fatalf("retry ReadInlineImageData() failed: %v", err)
	}
	if !bytes.Equal(data, payload) {
		t.Fatalf("retry inline-image data length = %d, want %d", len(data), len(payload))
	}
	if got := lexer.Offset(); got != len(input) {
		t.Fatalf("lexer offset after successful retry = %d, want %d", got, len(input))
	}
}

func TestLexerReadInlineImageDataAfterIDContextCancelsDuringCopyAndCanBeRetried(t *testing.T) {
	payload := bytes.Repeat([]byte{'x'}, 64<<10)
	input := append([]byte("ID\n"), payload...)
	input = append(input, []byte(" EI")...)
	lexer := NewLexer(input, LexerOptions{})

	token, ok, err := lexer.NextInlineImageID(false)
	if err != nil || !ok {
		t.Fatalf("NextInlineImageID() = (%#v, %v, %v)", token, ok, err)
	}

	// Two entry checks and 64 periodic scan checks precede the copy. Cancel
	// before the second 32 KiB chunk to exercise AfterID offset rollback.
	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 68}
	data, err := lexer.ReadInlineImageDataAfterIDContext(ctx, token, len(payload), false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ReadInlineImageDataAfterIDContext() = (%d bytes, %v), want context.Canceled", len(data), err)
	}
	if data != nil {
		t.Fatalf("canceled ReadInlineImageDataAfterIDContext() returned %d partial bytes", len(data))
	}
	if got := lexer.Offset(); got != token.End {
		t.Fatalf("lexer offset after canceled inline-image copy = %d, want ID end %d", got, token.End)
	}

	data, err = lexer.ReadInlineImageDataAfterID(token, len(payload), false)
	if err != nil {
		t.Fatalf("retry ReadInlineImageDataAfterID() failed: %v", err)
	}
	if !bytes.Equal(data, payload) {
		t.Fatalf("retry inline-image data length = %d, want %d", len(data), len(payload))
	}
	if got := lexer.Offset(); got != len(input) {
		t.Fatalf("lexer offset after successful retry = %d, want %d", got, len(input))
	}
}

func TestLexerReadInlineImageDataAfterIDContextCancelsWhileSkippingLeadingWhitespaceAndCanBeRetried(t *testing.T) {
	input := append([]byte("ID"), bytes.Repeat([]byte{' '}, 4096)...)
	input = append(input, []byte("payload EI")...)
	lexer := NewLexer(input, LexerOptions{})

	token, ok, err := lexer.NextInlineImageID(true)
	if err != nil || !ok {
		t.Fatalf("NextInlineImageID(true) = (%#v, %v, %v)", token, ok, err)
	}

	// The wrapper and scanner entry checks run first. The third context check
	// occurs after the first 1 KiB of optional leading whitespace is consumed.
	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 3}
	data, err := lexer.ReadInlineImageDataAfterIDContext(ctx, token, 8192, true)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ReadInlineImageDataAfterIDContext() = (%d bytes, %v), want context.Canceled", len(data), err)
	}
	if data != nil {
		t.Fatalf("canceled ReadInlineImageDataAfterIDContext() returned %d partial bytes", len(data))
	}
	if got := lexer.Offset(); got != token.End {
		t.Fatalf("lexer offset after canceled leading-whitespace scan = %d, want ID end %d", got, token.End)
	}

	data, err = lexer.ReadInlineImageDataAfterID(token, 8192, true)
	if err != nil {
		t.Fatalf("retry ReadInlineImageDataAfterID() failed: %v", err)
	}
	if !bytes.Equal(data, []byte("payload")) {
		t.Fatalf("retry inline-image data = %q, want payload", data)
	}
	if got := lexer.Offset(); got != len(input) {
		t.Fatalf("lexer offset after successful retry = %d, want %d", got, len(input))
	}
}

func TestLexerReadInlineImageDataAfterIDContextCancelsWhenIDTokenContainsPayloadAndCanBeRetried(t *testing.T) {
	payload := bytes.Repeat([]byte{'x'}, 4096)
	input := append([]byte("ID"), payload...)
	input = append(input, []byte(" EI")...)
	lexer := NewLexer(input, LexerOptions{})

	// Ordinary tokenization absorbs an unseparated ASCII payload into the
	// keyword token. The AfterID API must rewind to the ID bytes to scan it.
	token, err := lexer.Next()
	if err != nil {
		t.Fatalf("Next() failed: %v", err)
	}
	if token.Kind != TokenKeyword || !bytes.Equal(token.Raw, append([]byte("ID"), payload...)) {
		t.Fatalf("Next() token = (%v, %q), want keyword containing ID and payload", token.Kind, token.Raw)
	}

	// The wrapper and scanner entry checks run first. The third check occurs
	// during the payload scan after the token has already consumed those bytes.
	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 3}
	data, err := lexer.ReadInlineImageDataAfterIDContext(ctx, token, len(payload)+16, true)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ReadInlineImageDataAfterIDContext() = (%d bytes, %v), want context.Canceled", len(data), err)
	}
	if data != nil {
		t.Fatalf("canceled ReadInlineImageDataAfterIDContext() returned %d partial bytes", len(data))
	}
	if got := lexer.Offset(); got != token.End {
		t.Fatalf("lexer offset after canceled payload scan = %d, want consumed token end %d", got, token.End)
	}

	data, err = lexer.ReadInlineImageDataAfterID(token, len(payload)+16, true)
	if err != nil {
		t.Fatalf("retry ReadInlineImageDataAfterID() failed: %v", err)
	}
	if !bytes.Equal(data, payload) {
		t.Fatalf("retry inline-image data length = %d, want %d", len(data), len(payload))
	}
	if got := lexer.Offset(); got != len(input) {
		t.Fatalf("lexer offset after successful retry = %d, want %d", got, len(input))
	}
}


func TestLexerReadInlineImageDataRestoresOffsetOnInvalidPayload(t *testing.T) {
	input := []byte("\npayload ")
	lexer := NewLexer(input, LexerOptions{})

	if _, err := lexer.ReadInlineImageData(64); err == nil {
		t.Fatal("ReadInlineImageData() accepted payload without a valid EI terminator")
	}
	if got := lexer.Offset(); got != 0 {
		t.Fatalf("lexer offset after invalid inline image data = %d, want original offset 0", got)
	}
}

func TestLexerReadInlineImageDataAfterIDRestoresOffsetOnInvalidPayload(t *testing.T) {
	lexer := NewLexer([]byte("ID\npayload "), LexerOptions{})
	token, ok, err := lexer.NextInlineImageID(false)
	if err != nil || !ok {
		t.Fatalf("NextInlineImageID() = (%#v, %v, %v), want ID token", token, ok, err)
	}

	if _, err := lexer.ReadInlineImageDataAfterID(token, 64, false); err == nil {
		t.Fatal("ReadInlineImageDataAfterID() accepted payload without a valid EI terminator")
	}
	if got := lexer.Offset(); got != token.End {
		t.Fatalf("lexer offset after invalid inline image data = %d, want ID end %d", got, token.End)
	}
}

func TestLexerReadInlineImageDataAfterIDRestoresOffsetWhenAbsorbedPayloadIsInvalid(t *testing.T) {
	input := []byte("IDpayload ")
	lexer := NewLexer(input, LexerOptions{})
	token, err := lexer.Next()
	if err != nil {
		t.Fatalf("Next() failed: %v", err)
	}
	if token.Kind != TokenKeyword || string(token.Raw) != "IDpayload" {
		t.Fatalf("Next() token = (%v, %q), want keyword IDpayload", token.Kind, token.Raw)
	}

	if _, err := lexer.ReadInlineImageDataAfterID(token, 64, true); err == nil {
		t.Fatal("ReadInlineImageDataAfterID() accepted payload without a valid EI terminator")
	}
	if got := lexer.Offset(); got != token.End {
		t.Fatalf("lexer offset after invalid absorbed payload = %d, want consumed token end %d", got, token.End)
	}
}

func TestLexerDecodedBuffersRespectTokenByteBudget(t *testing.T) {
	tests := []struct {
		name            string
		input           string
		maxTokenBytes   int
		want            []byte
		maxDecodedBytes int
	}{
		{name: "empty literal", input: "()", maxTokenBytes: 2, want: []byte{}, maxDecodedBytes: 0},
		{name: "small literal", input: "(a)", maxTokenBytes: 3, want: []byte("a"), maxDecodedBytes: 1},
		{name: "escaped literal", input: "(\\n)", maxTokenBytes: 4, want: []byte("\n"), maxDecodedBytes: 2},
		{name: "empty hex", input: "<>", maxTokenBytes: 2, want: []byte{}, maxDecodedBytes: 0},
		{name: "odd-nibble hex", input: "<ABC>", maxTokenBytes: 5, want: []byte{0xAB, 0xC0}, maxDecodedBytes: 2},
		{name: "empty name", input: "/", maxTokenBytes: 1, want: []byte{}, maxDecodedBytes: 0},
		{name: "escaped name", input: "/A#20B", maxTokenBytes: 6, want: []byte("A B"), maxDecodedBytes: 5},
		{name: "literal growth capped", input: "(" + strings.Repeat("x", 38) + ")", maxTokenBytes: 40, want: []byte(strings.Repeat("x", 38)), maxDecodedBytes: 38},
		{name: "hex growth capped", input: "<" + strings.Repeat("A", 78) + ">", maxTokenBytes: 80, want: bytes.Repeat([]byte{0xAA}, 39), maxDecodedBytes: 39},
		{name: "name growth capped", input: "/" + strings.Repeat("x", 39), maxTokenBytes: 40, want: []byte(strings.Repeat("x", 39)), maxDecodedBytes: 39},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			lexer := NewLexer([]byte(test.input), LexerOptions{MaxTokenBytes: test.maxTokenBytes})
			token, err := lexer.Next()
			if err != nil {
				t.Fatalf("Next() failed: %v", err)
			}
			if !bytes.Equal(token.Bytes, test.want) {
				t.Fatalf("decoded bytes = %x, want %x", token.Bytes, test.want)
			}
			if cap(token.Bytes) > test.maxDecodedBytes {
				t.Fatalf("decoded buffer capacity = %d, exceeds token-budget maximum %d", cap(token.Bytes), test.maxDecodedBytes)
			}
		})
	}
}

func TestLexerNextContextCancelsDuringDecodedBufferGrowth(t *testing.T) {
	tests := []struct {
		name        string
		input       []byte
		wantBytes   []byte
		cancelAfter int
	}{
		{name: "literal string", input: []byte("(" + strings.Repeat("x", 80) + ")"), wantBytes: []byte(strings.Repeat("x", 80)), cancelAfter: 4},
		{name: "hex string", input: []byte("<" + strings.Repeat("A", 160) + ">"), wantBytes: bytes.Repeat([]byte{0xaa}, 80), cancelAfter: 4},
		{name: "name", input: []byte("/" + strings.Repeat("x", 80)), wantBytes: []byte(strings.Repeat("x", 80)), cancelAfter: 5},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			lexer := NewLexer(test.input, LexerOptions{})
			// Cancel specifically at the post-copy check. Name decoding also has
			// its initial periodic scan check before the growth helper.
			ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: test.cancelAfter}
			if token, err := lexer.NextContext(ctx); !errors.Is(err, context.Canceled) {
				t.Fatalf("NextContext() = (%#v, %v), want context.Canceled", token, err)
			}
			if got := lexer.Offset(); got != 0 {
				t.Fatalf("lexer offset after canceled buffer growth = %d, want 0", got)
			}

			// A canceled growth must leave the lexer retryable, not merely restore
			// its byte offset. Verify that decoding the same token succeeds intact.
			token, err := lexer.Next()
			if err != nil {
				t.Fatalf("retry Next() after canceled growth failed: %v", err)
			}
			if !bytes.Equal(token.Bytes, test.wantBytes) {
				t.Fatalf("retry decoded bytes = %x, want %x", token.Bytes, test.wantBytes)
			}
		})
	}
}


func TestPDFNumberScansObserveCancellation(t *testing.T) {
	t.Run("number classification", func(t *testing.T) {
		raw := bytes.Repeat([]byte{'7'}, 4096)
		ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 2}
		if valid, err := isPDFNumberContext(ctx, raw); !errors.Is(err, context.Canceled) || valid {
			t.Fatalf("isPDFNumberContext() = (%t, %v), want (false, context.Canceled)", valid, err)
		}
		if ctx.checks != 2 {
			t.Fatalf("context checks = %d, want cancellation at the second checkpoint", ctx.checks)
		}
	})
	t.Run("underflow non-zero scan", func(t *testing.T) {
		raw := bytes.Repeat([]byte{'0'}, 4096)
		raw[len(raw)-1] = '1'
		ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 2}
		if nonZero, err := hasNonZeroDigitContext(ctx, raw); !errors.Is(err, context.Canceled) || nonZero {
			t.Fatalf("hasNonZeroDigitContext() = (%t, %v), want (false, context.Canceled)", nonZero, err)
		}
		if ctx.checks != 2 {
			t.Fatalf("context checks = %d, want cancellation at the second checkpoint", ctx.checks)
		}
	})
}

func TestAppendLexerByteContextCancelsDuringGrowthCopy(t *testing.T) {
	original := bytes.Repeat([]byte{'x'}, 32<<10)
	dst := original[:len(original):len(original)]
	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 2}

	err := appendLexerByteContext(ctx, &dst, 'y', 64<<10)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("appendLexerByteContext() error = %v, want context.Canceled", err)
	}
	if len(dst) != len(original) || cap(dst) != len(original) {
		t.Fatalf("destination shape after canceled growth = len %d cap %d, want len/cap %d", len(dst), cap(dst), len(original))
	}
	if !bytes.Equal(dst, original) {
		t.Fatal("destination contents changed after canceled growth")
	}
	if ctx.checks != 2 {
		t.Fatalf("context checks = %d, want cancellation at second chunk checkpoint", ctx.checks)
	}
}


func TestReadInlineImageAfterIDTokenComparisonObservesCancellation(t *testing.T) {
	input := append([]byte("ID"), bytes.Repeat([]byte{' '}, 32<<10)...)
	input = append(input, 'x', ' ', 'E', 'I')
	tokenEnd := 2 + (32 << 10)
	token := Token{
		Kind:   TokenKeyword,
		Raw:    input[:tokenEnd],
		Offset: 0,
		End:    tokenEnd,
	}
	lexer := NewLexer(input, LexerOptions{})
	lexer.pos = tokenEnd

	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 3}
	if _, err := lexer.ReadInlineImageDataAfterIDContext(ctx, token, 32<<10, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("ReadInlineImageDataAfterIDContext() error = %v, want context.Canceled", err)
	}
	if got := lexer.Offset(); got != tokenEnd {
		t.Fatalf("lexer offset after canceled token comparison = %d, want %d", got, tokenEnd)
	}
	if ctx.checks != 3 {
		t.Fatalf("context checks = %d, want cancellation during second comparison chunk", ctx.checks)
	}

	data, err := lexer.ReadInlineImageDataAfterID(token, 32<<10, true)
	if err != nil {
		t.Fatalf("retry ReadInlineImageDataAfterID() failed: %v", err)
	}
	if !bytes.Equal(data, []byte{'x'}) {
		t.Fatalf("retry image data = %q, want x", data)
	}
}


func TestParseFloatContextObservesCancellationDuringCopy(t *testing.T) {
	raw := bytes.Repeat([]byte{'0'}, 64<<10)
	raw[len(raw)-1] = '1'

	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 2}
	if _, err := parseFloatContext(ctx, raw); !errors.Is(err, context.Canceled) {
		t.Fatalf("parseFloatContext() error = %v, want context.Canceled", err)
	}
	if ctx.checks != 2 {
		t.Fatalf("context checks = %d, want cancellation during byte-to-string copy", ctx.checks)
	}

	value, err := parseFloatContext(context.Background(), []byte("123.5"))
	if err != nil || value != 123.5 {
		t.Fatalf("parseFloatContext() = (%v, %v), want (123.5, nil)", value, err)
	}
}
