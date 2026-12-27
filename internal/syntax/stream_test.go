package syntax

import (
	"fmt"
	"testing"
)

func TestParseIndirectStreamUsesDeclaredLength(t *testing.T) {
	payload := []byte{'A', 0, 'B', ' ', 'e', 'n', 'd', 's', 't', 'r', 'e', 'a', 'm', 0xff}
	src := []byte(fmt.Sprintf("7 0 obj\n<< /Length %d >>\nstream\r\n", len(payload)))
	src = append(src, payload...)
	src = append(src, []byte("\r\nendstream\nendobj")...)
	got, err := ParseIndirectObject(src, ParserOptions{})
	if err != nil {
		t.Fatal(err)
	}
	stream, ok := got.Value.(Stream)
	if !ok {
		t.Fatalf("value type = %T", got.Value)
	}
	if string(stream.Data) != string(payload) {
		t.Fatalf("stream bytes = %v, want %v", stream.Data, payload)
	}
	if string(stream.Data[4:13]) != "endstream" {
		t.Fatalf("test payload did not retain embedded endstream marker: %q", stream.Data)
	}
	if stream.DataOffset <= got.Offset || got.End <= stream.DataOffset {
		t.Fatalf("invalid source offsets: %#v", got)
	}
}

func TestParseStreamLengthAndBoundaryFailures(t *testing.T) {
	cases := []string{
		"1 0 obj << /Length 3 >> stream\nabc\nendstream endobj",
		"1 0 obj << /Length 4 >>\nstream\nabc\nendstream endobj",
		"1 0 obj << /Length -1 >>\nstream\nabc\nendstream endobj",
		"1 0 obj << /Length 3 0 R >>\nstream\nabc\nendstream endobj",
		"1 0 obj << /Length 999 >>\nstream\nabc\nendstream endobj",
		"1 0 obj << /Length 3 >>\nstream\nabc\nendstreamX endobj",
	}
	for _, src := range cases {
		if _, err := ParseIndirectObject([]byte(src), ParserOptions{MaxStreamBytes: 32}); err == nil {
			t.Errorf("expected stream error for %q", src)
		}
	}
}

func TestParseStreamEnforcesConfiguredLimit(t *testing.T) {
	src := []byte("1 0 obj << /Length 4 >>\nstream\ndata\nendstream endobj")
	if _, err := ParseIndirectObject(src, ParserOptions{MaxStreamBytes: 3}); err == nil {
		t.Fatal("expected stream byte budget error")
	}
}
