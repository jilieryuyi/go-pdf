package syntax

import "testing"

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
