package syntax

import (
	"bytes"
	"testing"
)

func TestParseIndirectObject(t *testing.T) {
	got, err := ParseIndirectObject([]byte("  12 3 obj\n<< /Type /Example /Value 7 >>\nendobj"), ParserOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.ObjectNumber != 12 || got.Generation != 3 {
		t.Fatalf("identity = %d %d", got.ObjectNumber, got.Generation)
	}
	if got.Offset != 2 || got.End <= got.Offset {
		t.Fatalf("invalid source range: %#v", got)
	}
	if _, ok := got.Value.(Dictionary); !ok {
		t.Fatalf("value type = %T", got.Value)
	}
}

func TestParseIndirectObjectDetachesRetainedTokenSpellings(t *testing.T) {
	t.Run("value token", func(t *testing.T) {
		src := []byte("1 0 obj 123456789 endobj")
		got, err := ParseIndirectObject(src, ParserOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if string(got.ValueToken.Raw) != "123456789" {
			t.Fatalf("ValueToken.Raw = %q", got.ValueToken.Raw)
		}
		valueOffset := bytes.Index(src, []byte("123456789"))
		if valueOffset < 0 {
			t.Fatal("test value token not found in source")
		}
		if &got.ValueToken.Raw[0] == &src[valueOffset] {
			t.Fatal("ValueToken.Raw still aliases parser input")
		}
		src[valueOffset] = '9'
		if string(got.ValueToken.Raw) != "123456789" {
			t.Fatalf("detached ValueToken.Raw changed with input: %q", got.ValueToken.Raw)
		}
	})

	t.Run("stream dictionary tokens", func(t *testing.T) {
		src := []byte("1 0 obj\n<< /Length 3 /Index [0 1] /DecodeParms << /Predictor 1 >> >>\nstream\nabc\nendstream\nendobj")
		got, err := ParseIndirectObject(src, ParserOptions{})
		if err != nil {
			t.Fatal(err)
		}
		stream, ok := got.Value.(Stream)
		if !ok {
			t.Fatalf("Value = %T, want Stream", got.Value)
		}
		lengthToken := stream.IntegerTokens["Length"]
		if string(lengthToken.Raw) != "3" {
			t.Fatalf("Length token = %q", lengthToken.Raw)
		}
		lengthOffset := bytes.Index(src, []byte("/Length 3")) + len("/Length ")
		if &lengthToken.Raw[0] == &src[lengthOffset] {
			t.Fatal("stream Length token still aliases parser input")
		}
		src[lengthOffset] = '9'
		if string(lengthToken.Raw) != "3" {
			t.Fatalf("detached stream Length token changed with input: %q", lengthToken.Raw)
		}

		indexTokens := stream.ArrayIntegerTokens["Index"]
		if len(indexTokens) != 2 || string(indexTokens[0].Raw) != "0" {
			t.Fatalf("Index tokens = %#v", indexTokens)
		}
		indexMarker := bytes.Index(src, []byte("/Index [0"))
		if indexMarker < 0 {
			t.Fatal("test Index token not found in source")
		}
		indexOffset := indexMarker + len("/Index [")
		if &indexTokens[0].Raw[0] == &src[indexOffset] {
			t.Fatal("stream Index token still aliases parser input")
		}
		src[indexOffset] = '9'
		if string(indexTokens[0].Raw) != "0" {
			t.Fatalf("detached stream Index token changed with input: %q", indexTokens[0].Raw)
		}

		predictorToken := stream.NestedIntegerTokens["DecodeParms.Predictor"]
		if string(predictorToken.Raw) != "1" {
			t.Fatalf("Predictor token = %q", predictorToken.Raw)
		}
		predictorMarker := bytes.Index(src, []byte("/Predictor 1"))
		if predictorMarker < 0 {
			t.Fatal("test Predictor token not found in source")
		}
		predictorOffset := predictorMarker + len("/Predictor ")
		if &predictorToken.Raw[0] == &src[predictorOffset] {
			t.Fatal("nested Predictor token still aliases parser input")
		}
		src[predictorOffset] = '9'
		if string(predictorToken.Raw) != "1" {
			t.Fatalf("detached Predictor token changed with input: %q", predictorToken.Raw)
		}

		if string(stream.Data) != "abc" {
			t.Fatalf("stream Data = %q, want original encoded bytes", stream.Data)
		}
	})
}

func TestParseIndirectObjectRejectsMalformedWrappers(t *testing.T) {
	for _, src := range []string{
		"0 0 obj null endobj",
		"1 65536 obj null endobj",
		"1 0 obj null",
		"1 0 obj << /Length 3 >> stream abc endstream endobj",
	} {
		if _, err := ParseIndirectObject([]byte(src), ParserOptions{}); err == nil {
			t.Errorf("expected error for %q", src)
		}
	}
}
