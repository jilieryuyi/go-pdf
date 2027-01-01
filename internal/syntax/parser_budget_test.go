package syntax

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestParseObjectNodeBudget(t *testing.T) {
	if _, err := ParseObject([]byte("[1 2 3]"), ParserOptions{MaxObjects: 3}); err == nil {
		t.Fatal("expected total object-node budget error")
	}
	if _, err := ParseObject([]byte("[1 2]"), ParserOptions{MaxObjects: 3}); err != nil {
		t.Fatalf("unexpected error at exact budget: %v", err)
	}
}

func TestIntegerTokenClassificationObservesCancellation(t *testing.T) {
	raw := bytes.Repeat([]byte{'0'}, 4<<10)
	raw[len(raw)-1] = '1'
	token := Token{Kind: TokenNumber, Number: 1, Raw: raw}

	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 2}
	if integer, err := isIntegerTokenContext(ctx, token); !errors.Is(err, context.Canceled) || integer {
		t.Fatalf("isIntegerTokenContext() = (%t, %v), want (false, context.Canceled)", integer, err)
	}
	if ctx.checks != 2 {
		t.Fatalf("context checks = %d, want cancellation during raw-token scan", ctx.checks)
	}

	integer, err := isIntegerTokenContext(context.Background(), token)
	if err != nil || !integer {
		t.Fatalf("isIntegerTokenContext() after cancellation = (%t, %v), want (true, nil)", integer, err)
	}

	decimal := Token{Kind: TokenNumber, Number: 1, Raw: []byte("1.0")}
	integer, err = isIntegerTokenContext(context.Background(), decimal)
	if err != nil || integer {
		t.Fatalf("decimal integer spelling classification = (%t, %v), want (false, nil)", integer, err)
	}
}

func TestParserTokenPayloadCopiesObserveCancellation(t *testing.T) {
	payload := bytes.Repeat([]byte("payload"), 1<<13)
	for _, tokenKind := range []TokenKind{TokenName, TokenLiteralString, TokenHexString} {
		t.Run(map[TokenKind]string{TokenName: "name", TokenLiteralString: "literal-string", TokenHexString: "hex-string"}[tokenKind], func(t *testing.T) {
			ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 4}
			p := NewParser(nil, ParserOptions{})
			p.ctx = ctx
			p.buf = []Token{{Kind: tokenKind, Bytes: payload}}
			if object, err := p.parse(0); !errors.Is(err, context.Canceled) || object != nil {
				t.Fatalf("parse() = (%#v, %v), want (nil, context.Canceled)", object, err)
			}
			if ctx.checks != 4 {
				t.Fatalf("context checks = %d, want cancellation during payload copy", ctx.checks)
			}

			p = NewParser(nil, ParserOptions{})
			p.buf = []Token{{Kind: tokenKind, Bytes: payload}}
			object, err := p.parse(0)
			if err != nil {
				t.Fatalf("parse() retry = (%#v, %v)", object, err)
			}
			var decoded []byte
			switch value := object.(type) {
			case Name:
				decoded = []byte(value)
			case String:
				decoded = []byte(value)
			default:
				t.Fatalf("parse() returned %T, want Name or String", object)
			}
			if !bytes.Equal(decoded, payload) {
				t.Fatal("parsed token payload differs from source bytes")
			}
		})
	}
}


func TestParserDictionaryKeyCopyObservesCancellation(t *testing.T) {
	key := bytes.Repeat([]byte{'k'}, 32<<10)
	tokens := []Token{
		{Kind: TokenDictStart},
		{Kind: TokenName, Bytes: key},
		{Kind: TokenNumber, Number: 1, Raw: []byte("1")},
		{Kind: TokenDictEnd},
	}

	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 6}
	p := NewParser(nil, ParserOptions{})
	p.ctx = ctx
	p.buf = append(p.buf, tokens...)
	if object, err := p.parse(0); !errors.Is(err, context.Canceled) || object != nil {
		t.Fatalf("parse() = (%#v, %v), want (nil, context.Canceled)", object, err)
	}
	if ctx.checks != 6 {
		t.Fatalf("context checks = %d, want cancellation during dictionary-key copy", ctx.checks)
	}

	p = NewParser(nil, ParserOptions{})
	p.buf = append(p.buf, tokens...)
	object, err := p.parse(0)
	if err != nil {
		t.Fatalf("parse() retry = (%#v, %v)", object, err)
	}
	dictionary, ok := object.(Dictionary)
	if !ok {
		t.Fatalf("parse() returned %T, want Dictionary", object)
	}
	if got, ok := dictionary[string(key)]; !ok || got != Number(1) {
		t.Fatalf("dictionary value for long key = (%#v, %t), want (1, true)", got, ok)
	}
}



func TestDetachTokenRawContextObservesCancellationDuringCopy(t *testing.T) {
	raw := bytes.Repeat([]byte{'7'}, 64<<10)
	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 3}

	got, err := detachTokenRawContext(ctx, Token{Kind: TokenNumber, Raw: raw})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("detachTokenRawContext() error = %v, want context.Canceled", err)
	}
	if len(got.Raw) != 0 {
		t.Fatalf("detachTokenRawContext() returned partial raw bytes: %d", len(got.Raw))
	}
	if ctx.checks != 3 {
		t.Fatalf("context checks = %d, want cancellation during chunked copy", ctx.checks)
	}

	got, err = detachTokenRawContext(context.Background(), Token{Kind: TokenNumber, Raw: raw})
	if err != nil {
		t.Fatalf("detachTokenRawContext() retry: %v", err)
	}
	if !bytes.Equal(got.Raw, raw) || &got.Raw[0] == &raw[0] {
		t.Fatal("detached token does not own an identical independent raw spelling")
	}
}

func TestDetachTokenSliceMapRawContextObservesCancellation(t *testing.T) {
	raw := bytes.Repeat([]byte{'1'}, 64<<10)
	tokens := map[string][]Token{"Index": {{Kind: TokenNumber, Raw: raw}}}
	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 3}

	if err := detachTokenSliceMapRawContext(ctx, tokens); !errors.Is(err, context.Canceled) {
		t.Fatalf("detachTokenSliceMapRawContext() error = %v, want context.Canceled", err)
	}
	if ctx.checks != 3 {
		t.Fatalf("context checks = %d, want cancellation during token copy", ctx.checks)
	}

	if err := detachTokenSliceMapRawContext(context.Background(), tokens); err != nil {
		t.Fatalf("detachTokenSliceMapRawContext() retry: %v", err)
	}
	got := tokens["Index"][0].Raw
	if !bytes.Equal(got, raw) || &got[0] == &raw[0] {
		t.Fatal("detached token slice does not own an identical independent spelling")
	}
}

func TestRawKeywordEqualsRejectsOversizedTokenWithoutConversion(t *testing.T) {
	if !rawKeywordEquals([]byte("stream"), "stream") {
		t.Fatal("rawKeywordEquals() rejected an exact keyword")
	}
	if rawKeywordEquals([]byte("streamx"), "stream") {
		t.Fatal("rawKeywordEquals() accepted a keyword with a suffix")
	}

	oversized := bytes.Repeat([]byte{'x'}, 16<<20)
	if rawKeywordEquals(oversized, "stream") {
		t.Fatal("rawKeywordEquals() accepted an oversized token")
	}
	if allocations := testing.AllocsPerRun(100, func() {
		_ = rawKeywordEquals(oversized, "stream")
	}); allocations != 0 {
		t.Fatalf("oversized keyword comparison allocated %v times, want 0", allocations)
	}
}


func TestParserErrorMessagesBoundUntrustedTokenPreviews(t *testing.T) {
	oversized := bytes.Repeat([]byte{'x'}, 1<<20)

	t.Run("keyword", func(t *testing.T) {
		p := NewParser(nil, ParserOptions{})
		p.buf = []Token{{Kind: TokenKeyword, Raw: oversized, Offset: 17}}
		_, err := p.parse(0)
		if err == nil {
			t.Fatal("parse() unexpectedly accepted an unknown keyword")
		}
		if got := len(err.Error()); got > 128 {
			t.Fatalf("keyword error length = %d, want at most 128 bytes: %q", got, err.Error())
		}
	})

	t.Run("duplicate-dictionary-key", func(t *testing.T) {
		p := NewParser(nil, ParserOptions{})
		p.buf = []Token{
			{Kind: TokenDictStart},
			{Kind: TokenName, Bytes: oversized},
			{Kind: TokenNumber, Number: 1, Raw: []byte("1")},
			{Kind: TokenName, Bytes: oversized},
			{Kind: TokenNumber, Number: 2, Raw: []byte("2")},
			{Kind: TokenDictEnd},
		}
		_, err := p.parse(0)
		if err == nil {
			t.Fatal("parse() unexpectedly accepted a duplicate dictionary key")
		}
		if got := len(err.Error()); got > 128 {
			t.Fatalf("duplicate-key error length = %d, want at most 128 bytes: %q", got, err.Error())
		}
	})

	t.Run("indirect-object-endobj", func(t *testing.T) {
		data := append([]byte("1 0 obj null "), oversized...)
		_, err := ParseIndirectObject(data, ParserOptions{})
		if err == nil {
			t.Fatal("ParseIndirectObject() unexpectedly accepted an oversized endobj token")
		}
		if got := len(err.Error()); got > 160 {
			t.Fatalf("endobj error length = %d, want at most 160 bytes: %q", got, err.Error())
		}
	})
}


func TestDetachTokenSliceMapRawContextDropsUnusedBackingCapacity(t *testing.T) {
	visibleRaw := []byte("123")
	retainedTailRaw := bytes.Repeat([]byte{'9'}, 64<<10)
	values := make([]Token, 1, 4)
	values[0] = Token{Kind: TokenNumber, Raw: visibleRaw}
	backing := values[:cap(values)]
	backing[1] = Token{Kind: TokenNumber, Raw: retainedTailRaw}
	backing[2] = Token{Kind: TokenNumber, Raw: retainedTailRaw}
	backing[3] = Token{Kind: TokenNumber, Raw: retainedTailRaw}
	emptyWithCapacity := make([]Token, 0, 4)
	tokens := map[string][]Token{
		"Index": values,
		"Empty": emptyWithCapacity,
		"Nil":   nil,
	}

	if err := detachTokenSliceMapRawContext(context.Background(), tokens); err != nil {
		t.Fatalf("detachTokenSliceMapRawContext() error = %v", err)
	}
	got := tokens["Index"]
	if len(got) != 1 || cap(got) != len(got) {
		t.Fatalf("detached Index slice len/cap = %d/%d, want 1/1", len(got), cap(got))
	}
	if !bytes.Equal(got[0].Raw, visibleRaw) || &got[0].Raw[0] == &visibleRaw[0] {
		t.Fatal("visible token spelling was not detached into independent storage")
	}
	if empty := tokens["Empty"]; empty == nil || len(empty) != 0 || cap(empty) != 0 {
		t.Fatalf("detached Empty slice = %#v (len=%d cap=%d), want non-nil empty exact-capacity slice", empty, len(empty), cap(empty))
	}
	if tokens["Nil"] != nil {
		t.Fatal("detaching a nil token slice changed its nil value")
	}
}

func TestCloneTokenSliceMapContextPreservesNilAndEmptySlices(t *testing.T) {
	emptyWithCapacity := make([]Token, 0, 4)
	source := map[string][]Token{
		"Nil":   nil,
		"Empty": emptyWithCapacity,
		"Value": {{Kind: TokenNumber, Raw: []byte("7")}},
	}

	cloned, err := cloneTokenSliceMapContext(context.Background(), source)
	if err != nil {
		t.Fatalf("cloneTokenSliceMapContext() error = %v", err)
	}
	if cloned["Nil"] != nil {
		t.Fatal("cloning a nil token slice changed its nil value")
	}
	if empty := cloned["Empty"]; empty == nil || len(empty) != 0 || cap(empty) != 0 {
		t.Fatalf("cloned Empty slice = %#v (len=%d cap=%d), want non-nil empty exact-capacity slice", empty, len(empty), cap(empty))
	}
	if value := cloned["Value"]; len(value) != 1 || cap(value) != 1 || string(value[0].Raw) != "7" {
		t.Fatalf("cloned Value slice = %#v, want one independently-owned token", value)
	}
	if &cloned["Value"][0].Raw[0] == &source["Value"][0].Raw[0] {
		t.Fatal("cloned token Raw still aliases the source")
	}
}
