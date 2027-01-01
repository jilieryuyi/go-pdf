package font

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func TestParseSimpleFontDictionaryCombinesEncodingAndWidths(t *testing.T) {
	resource, err := ParseSimpleFontDictionary(syntax.Dictionary{
		"Type": syntax.Name("Font"),
		"Subtype": syntax.Name("Type1"),
		"BaseFont": syntax.Name("ExampleSans"),
		"Encoding": syntax.Dictionary{
			"BaseEncoding": syntax.Name("WinAnsiEncoding"),
			"Differences": syntax.Array{syntax.Number(65), syntax.Name("Aacute")},
		},
		"FirstChar": syntax.Number(65),
		"LastChar": syntax.Number(66),
		"Widths": syntax.Array{syntax.Number(610), syntax.Number(620)},
		"FontDescriptor": syntax.Dictionary{"MissingWidth": syntax.Number(500)},
	}, Standard)
	if err != nil {
		t.Fatal(err)
	}
	if resource.BaseFont != "ExampleSans" || resource.Subtype != "Type1" {
		t.Fatalf("font metadata = %+v", resource)
	}
	if got, ok := resource.Encoding.GlyphName(65); !ok || got != "Aacute" {
		t.Fatalf("encoding glyph 65 = %q,%v; want Aacute,true", got, ok)
	}
	if got := resource.Widths.Width(65); got != 610 {
		t.Fatalf("width 65 = %v; want 610", got)
	}
	if got := resource.Widths.Width(64); got != 500 {
		t.Fatalf("fallback width 64 = %v; want MissingWidth 500", got)
	}
	if !resource.Widths.HasWidth(66) || resource.Widths.HasWidth(64) {
		t.Fatal("explicit width presence was not preserved")
	}
}

func TestParseSimpleFontDictionaryUsesCallerDefaultEncoding(t *testing.T) {
	resource, err := ParseSimpleFontDictionary(syntax.Dictionary{
		"Type": syntax.Name("Font"),
		"Subtype": syntax.Name("TrueType"),
		"BaseFont": syntax.Name("Example"),
	}, WinAnsi)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := resource.Encoding.GlyphName(128); !ok || got != "Euro" {
		t.Fatalf("default encoding glyph 128 = %q,%v; want Euro,true", got, ok)
	}
	if resource.Widths.Width(128) != 0 || resource.Widths.HasWidth(128) {
		t.Fatal("missing widths should default to zero and remain implicit")
	}
}

func TestParseSimpleFontDictionaryRejectsMalformedMetadata(t *testing.T) {
	tests := []struct {
		name string
		dict syntax.Dictionary
	}{
		{"nil", nil},
		{"wrong type", syntax.Dictionary{"Type": syntax.Name("Page"), "Subtype": syntax.Name("Type1"), "BaseFont": syntax.Name("A")}},
		{"missing type", syntax.Dictionary{"Subtype": syntax.Name("Type1"), "BaseFont": syntax.Name("A")}},
		{"missing subtype", syntax.Dictionary{"BaseFont": syntax.Name("A")}},
		{"non-name subtype", syntax.Dictionary{"Subtype": syntax.String("Type1"), "BaseFont": syntax.Name("A")}},
		{"unsupported subtype", syntax.Dictionary{"Subtype": syntax.Name("Type0"), "BaseFont": syntax.Name("A")}},
		{"missing base font", syntax.Dictionary{"Subtype": syntax.Name("Type1")}},
		{"empty base font", syntax.Dictionary{"Subtype": syntax.Name("Type1"), "BaseFont": syntax.Name("")}},
		{"bad descriptor", syntax.Dictionary{"Subtype": syntax.Name("Type1"), "BaseFont": syntax.Name("A"), "FontDescriptor": syntax.Number(1)}},
		{"bad encoding", syntax.Dictionary{"Subtype": syntax.Name("Type1"), "BaseFont": syntax.Name("A"), "Encoding": syntax.Number(1)}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := ParseSimpleFontDictionary(test.dict, Standard); err == nil {
				t.Fatal("expected malformed font dictionary to fail")
			}
		})
	}
}

func TestParseSimpleFontDictionaryRejectsIncompleteWidthMetadata(t *testing.T) {
	_, err := ParseSimpleFontDictionary(syntax.Dictionary{
		"Subtype": syntax.Name("Type1"),
		"BaseFont": syntax.Name("A"),
		"FirstChar": syntax.Number(32),
	}, Standard)
	if err == nil {
		t.Fatal("expected FirstChar without Widths to fail")
	}
}
