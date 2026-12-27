package font

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func TestSimpleFontResourceDecodeCodesUsesEncodingWidthsAndToUnicode(t *testing.T) {
	resource, err := ParseSimpleFontDictionary(syntax.Dictionary{
		"Type": syntax.Name("Font"),
		"Subtype": syntax.Name("Type1"),
		"BaseFont": syntax.Name("Example"),
		"Encoding": syntax.Name("WinAnsiEncoding"),
		"FirstChar": syntax.Number(65),
		"LastChar": syntax.Number(66),
		"Widths": syntax.Array{syntax.Number(610), syntax.Number(620)},
	}, Standard)
	if err != nil {
		t.Fatal(err)
	}
	toUnicode, err := ParseCMap([]byte(`/CIDInit /ProcSet findresource begin
12 dict begin
begincmap
1 begincodespacerange
<00> <ff>
endcodespacerange
1 beginbfchar
<41> <0058>
endbfchar
endcmap
end`), CMapOptions{})
	if err != nil {
		t.Fatal(err)
	}

	got := resource.DecodeCodes([]byte{65, 66, 0}, toUnicode)
	if len(got) != 3 {
		t.Fatalf("got %d glyphs, want 3", len(got))
	}
	if got[0].Offset != 0 || got[0].Code != 65 || got[0].GlyphName != "A" ||
		!got[0].HasGlyphName || !got[0].HasUnicode || got[0].Unicode != "X" || got[0].Width != 610 {
		t.Fatalf("first glyph did not honor ToUnicode precedence: %+v", got[0])
	}
	if got[1].Offset != 1 || got[1].GlyphName != "B" || got[1].Unicode != "B" ||
		!got[1].HasGlyphName || !got[1].HasUnicode || got[1].Width != 620 {
		t.Fatalf("second glyph did not use glyph-name fallback: %+v", got[1])
	}
	if got[2].Offset != 2 || got[2].Code != 0 || got[2].HasGlyphName ||
		got[2].HasUnicode || got[2].Width != 0 {
		t.Fatalf("undefined code should remain explicitly unmapped: %+v", got[2])
	}
}

func TestSimpleFontResourceDecodeCodesHandlesMissingOptionalTables(t *testing.T) {
	resource := &SimpleFontResource{}
	got := resource.DecodeCodes([]byte{1, 2}, nil)
	if len(got) != 2 {
		t.Fatalf("got %d glyphs, want 2", len(got))
	}
	for i, glyph := range got {
		if glyph.Offset != i || glyph.Code != byte(i+1) || glyph.HasGlyphName ||
			glyph.HasUnicode || glyph.Width != 0 {
			t.Fatalf("glyph %d = %+v; want unmapped zero-width glyph", i, glyph)
		}
	}
	if got := (*SimpleFontResource)(nil).DecodeCodes([]byte{1}, nil); got != nil {
		t.Fatalf("nil resource returned %#v, want nil", got)
	}
	if got := resource.DecodeCodes(nil, nil); got != nil {
		t.Fatalf("empty input returned %#v, want nil", got)
	}
}


func TestSimpleFontDecodeCodesResolvesTrueTypeGlyphID(t *testing.T) {
	resource,err:=ParseSimpleFontDictionary(syntax.Dictionary{
		"Type":syntax.Name("Font"),"Subtype":syntax.Name("TrueType"),"BaseFont":syntax.Name("Example"),
		"Encoding":syntax.Name("WinAnsiEncoding"),"FirstChar":syntax.Number(65),"LastChar":syntax.Number(65),"Widths":syntax.Array{syntax.Number(500)},
	},WinAnsi)
	if err!=nil {t.Fatal(err)}
	resource.TrueTypeProgram=&TrueTypeFontProgram{CMap:&TrueTypeCMap{format4:[]trueTypeCMap4Segment{{start:65,end:65,delta:-64}}}}
	got:=resource.DecodeCodes([]byte{'A'},nil)
	if len(got)!=1||!got[0].HasGlyphID||got[0].GlyphID!=1 {t.Fatalf("decoded TrueType glyph = %+v; want GID 1",got)}
}

func TestSimpleFontDecodeCodesUsesRetainedToUnicodeByDefault(t *testing.T) {
	resource, err := ParseSimpleFontDictionary(syntax.Dictionary{
		"Type": syntax.Name("Font"),
		"Subtype": syntax.Name("Type1"),
		"BaseFont": syntax.Name("Example"),
		"Encoding": syntax.Name("WinAnsiEncoding"),
	}, Standard)
	if err != nil {
		t.Fatal(err)
	}
	resource.ToUnicode, err = ParseCMap([]byte(`1 begincodespacerange <00> <ff> endcodespacerange
1 beginbfchar <41> <03a9> endbfchar`), CMapOptions{})
	if err != nil {
		t.Fatal(err)
	}

	got := resource.DecodeCodes([]byte{'A'}, nil)
	if len(got) != 1 || !got[0].HasUnicode || got[0].Unicode != "Ω" {
		t.Fatalf("DecodeCodes did not use the resource's retained ToUnicode map: %+v", got)
	}

	// An explicitly supplied map remains an override for callers that need
	// to decode the same font bytes under a different mapping context.
	override, err := ParseCMap([]byte(`1 begincodespacerange <00> <ff> endcodespacerange
1 beginbfchar <41> <0058> endbfchar`), CMapOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got = resource.DecodeCodes([]byte{'A'}, override)
	if len(got) != 1 || !got[0].HasUnicode || got[0].Unicode != "X" {
		t.Fatalf("explicit ToUnicode argument did not override retained map: %+v", got)
	}
}
