package syntax

import (
	"errors"
	"testing"
)

func TestParseIndirectObjectStreamLength(t *testing.T) {
	data := []byte("1 0 obj\n<< /Length 3 >>\nstream\nabc\nendstream\nendobj")
	got, err := ParseIndirectObject(data, ParserOptions{})
	if err != nil {
		t.Fatalf("ParseIndirectObject: %v", err)
	}
	stream, ok := got.Value.(Stream)
	if !ok {
		t.Fatalf("indirect object value = %T, want Stream", got.Value)
	}
	if string(stream.Data) != "abc" {
		t.Fatalf("stream data = %q, want %q", stream.Data, "abc")
	}
}

func TestParsePrimitiveAndCompositeObjects(t *testing.T) {
	got, err := ParseObject([]byte("<< /Type /Catalog /Count 2 /Kids [1 0 R 3 2 R] /Flag true /Empty null >>"), ParserOptions{})
	if err != nil {
		t.Fatal(err)
	}
	d, ok := got.(Dictionary)
	if !ok {
		t.Fatalf("got %T", got)
	}
	if string(d["Type"].(Name)) != "Catalog" {
		t.Fatalf("Type=%v", d["Type"])
	}
	if d["Count"] != Number(2) {
		t.Fatalf("Count=%v", d["Count"])
	}
	kids := d["Kids"].(Array)
	want := Array{Reference{ObjectNumber: 1, Generation: 0}, Reference{ObjectNumber: 3, Generation: 2}}
	if len(kids) != len(want) {
		t.Fatalf("Kids length = %d, want %d (Kids=%#v)", len(kids), len(want), kids)
	}
	for i := range want {
		gotRef, ok := kids[i].(Reference)
		if !ok {
			t.Fatalf("Kids[%d] has type %T, want syntax.Reference (Kids=%#v)", i, kids[i], kids)
		}
		if gotRef != want[i].(Reference) {
			t.Fatalf("Kids[%d] = %#v, want %#v", i, gotRef, want[i])
		}
	}
	if d["Flag"] != Boolean(true) {
		t.Fatalf("Flag=%v", d["Flag"])
	}
	if _, ok := d["Empty"].(Null); !ok {
		t.Fatalf("Empty=%T", d["Empty"])
	}
}

func TestParseRejectsTrailingAndDuplicateKeys(t *testing.T) {
	for _, src := range []string{"1 2", "<< /A 1 /A 2 >>", "[1 2", "<< /A >>", "R"} {
		if _, err := ParseObject([]byte(src), ParserOptions{}); err == nil {
			t.Errorf("expected error for %q", src)
		}
	}
}

func TestParseDepthAndCollectionLimits(t *testing.T) {
	if _, err := ParseObject([]byte("[[[0]]]"), ParserOptions{MaxDepth: 2}); err == nil {
		t.Fatal("expected depth error")
	}
	if _, err := ParseObject([]byte("[1 2]"), ParserOptions{MaxArrayElements: 1}); err == nil {
		t.Fatal("expected array limit")
	}
	if _, err := ParseObject([]byte("<< /A 1 /B 2 >>"), ParserOptions{MaxDictEntries: 1}); err == nil {
		t.Fatal("expected dictionary limit")
	}
}

func TestParseRejectsInvalidReferences(t *testing.T) {
	for _, src := range []string{"-1 0 R", "1 65536 R", "4294967296 0 R"} {
		if _, err := ParseObject([]byte(src), ParserOptions{}); err == nil {
			t.Errorf("expected reference error for %q", src)
		}
	}
}


func TestParseResourceLimitClassification(t *testing.T) {
	tests := []struct { name, source string; options ParserOptions }{
		{name: "nesting", source: "[[0]]", options: ParserOptions{MaxDepth: 1}},
		{name: "array elements", source: "[1 2]", options: ParserOptions{MaxArrayElements: 1}},
		{name: "dictionary entries", source: "<< /A 1 /B 2 >>", options: ParserOptions{MaxDictEntries: 1}},
		{name: "object count", source: "[1 2]", options: ParserOptions{MaxObjects: 2}},
	}
	for _, tt := range tests { t.Run(tt.name, func(t *testing.T) {
		_, err := ParseObject([]byte(tt.source), tt.options)
		if !errors.Is(err, ErrResourceLimit) { t.Fatalf("ParseObject error = %v, want ErrResourceLimit", err) }
	}) }
}
