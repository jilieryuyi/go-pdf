package font

import (
	"strings"
	"testing"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func testType0Dictionary(subtype string) syntax.Dictionary {
	descendant := syntax.Dictionary{
		"Type": syntax.Name("Font"),
		"Subtype": syntax.Name(subtype),
		"BaseFont": syntax.Name("ExampleCID"),
		"CIDSystemInfo": syntax.Dictionary{
			"Registry": syntax.String("Adobe"),
			"Ordering": syntax.String("Identity"),
			"Supplement": syntax.Number(0),
		},
	}
	return syntax.Dictionary{
		"Type": syntax.Name("Font"),
		"Subtype": syntax.Name("Type0"),
		"BaseFont": syntax.Name("Example"),
		"Encoding": syntax.Name("Identity-H"),
		"DescendantFonts": syntax.Array{descendant},
	}
}

func TestParseType0FontDictionaryIdentityType2(t *testing.T) {
	resource, err := ParseType0FontDictionary(testType0Dictionary("CIDFontType2"), Type0FontDictionaryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if resource.BaseFont != "Example" || resource.DescendantSubtype != "CIDFontType2" {
		t.Fatalf("unexpected resource metadata: %+v", resource)
	}
	glyph, n, ok := resource.Font.ReadGlyph([]byte{0, 9})
	if !ok || n != 2 || !glyph.HasGID || glyph.GID != 9 || glyph.Width != 1000 {
		t.Fatalf("unexpected decoded glyph: %+v n=%d ok=%v", glyph, n, ok)
	}
	if resource.SystemInfo.Registry != "Adobe" || resource.SystemInfo.Ordering != "Identity" {
		t.Fatalf("unexpected CIDSystemInfo: %+v", resource.SystemInfo)
	}
}

func TestParseType0FontDictionaryStreamsAndMetrics(t *testing.T) {
	dict := testType0Dictionary("CIDFontType2")
	descendant := dict["DescendantFonts"].(syntax.Array)[0].(syntax.Dictionary)
	descendant["W"] = syntax.Array{syntax.Number(3), syntax.Array{syntax.Number(500)}}
	descendant["W2"] = syntax.Array{syntax.Number(3), syntax.Array{syntax.Number(-900), syntax.Number(250), syntax.Number(700)}}
	descendant["CIDToGIDMap"] = syntax.Name("Identity")
	dict["DescendantFonts"] = syntax.Array{descendant}
	dict["Encoding"] = syntax.Stream{Data: []byte("1 begincodespacerange <0000> <ffff> endcodespacerange 1 begincidchar <0003> 3 endcidchar")}
	dict["ToUnicode"] = syntax.Stream{Data: []byte("1 begincodespacerange <0000> <ffff> endcodespacerange 1 beginbfchar <0003> <0042> endbfchar")}
	decode := func(stream syntax.Stream, limit int64) ([]byte, error) {
		return append([]byte(nil), stream.Data...), nil
	}
	resource, err := ParseType0FontDictionary(dict, Type0FontDictionaryOptions{DecodeStream: decode})
	if err != nil {
		t.Fatal(err)
	}
	glyph, n, ok := resource.Font.ReadGlyph([]byte{0, 3})
	if !ok || n != 2 || glyph.CID != 3 || !glyph.HasUnicode || glyph.Unicode != "B" || !glyph.HasGID || glyph.GID != 3 {
		t.Fatalf("unexpected glyph: %+v n=%d ok=%v", glyph, n, ok)
	}
	if glyph.Width != 500 || glyph.Vertical != (CIDVerticalMetric{AdvanceY: -900, OriginX: 250, OriginY: 700}) {
		t.Fatalf("unexpected metrics: %+v", glyph)
	}
}

func TestParseType0FontDictionaryCIDFontType0HasNoGID(t *testing.T) {
	resource, err := ParseType0FontDictionary(testType0Dictionary("CIDFontType0"), Type0FontDictionaryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	glyph, _, ok := resource.Font.ReadGlyph([]byte{0, 2})
	if !ok || glyph.HasGID {
		t.Fatalf("CIDFontType0 must not fabricate GID: %+v", glyph)
	}
}

func TestParseType0FontDictionaryRejectsMalformedAndUnboundedInputs(t *testing.T) {
	cases := []struct {
		name string
		edit func(syntax.Dictionary)
	}{
		{"descendant count", func(d syntax.Dictionary) { d["DescendantFonts"] = syntax.Array{} }},
		{"multiple descendants", func(d syntax.Dictionary) { d["DescendantFonts"] = append(d["DescendantFonts"].(syntax.Array), d["DescendantFonts"].(syntax.Array)[0]) }},
		{"subtype", func(d syntax.Dictionary) { x := d["DescendantFonts"].(syntax.Array)[0].(syntax.Dictionary); x["Subtype"] = syntax.Name("Other") }},
		{"system info", func(d syntax.Dictionary) { x := d["DescendantFonts"].(syntax.Array)[0].(syntax.Dictionary); delete(x, "CIDSystemInfo") }},
		{"descendant type", func(d syntax.Dictionary) { x := d["DescendantFonts"].(syntax.Array)[0].(syntax.Dictionary); x["Type"] = syntax.Name("Other") }},
		{"bad supplement", func(d syntax.Dictionary) { x := d["DescendantFonts"].(syntax.Array)[0].(syntax.Dictionary); si := x["CIDSystemInfo"].(syntax.Dictionary); si["Supplement"] = syntax.Number(-1) }},
		{"bad encoding", func(d syntax.Dictionary) { d["Encoding"] = syntax.Name("Unknown-H") }},
		{"bad gid name", func(d syntax.Dictionary) { x := d["DescendantFonts"].(syntax.Array)[0].(syntax.Dictionary); x["CIDToGIDMap"] = syntax.Name("Other") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := testType0Dictionary("CIDFontType2")
			tc.edit(d)
			if _, err := ParseType0FontDictionary(d, Type0FontDictionaryOptions{}); err == nil {
				t.Fatal("expected malformed dictionary rejection")
			}
		})
	}
	d := testType0Dictionary("CIDFontType2")
	d["Encoding"] = syntax.Stream{Data: []byte("x")}
	if _, err := ParseType0FontDictionary(d, Type0FontDictionaryOptions{}); err == nil || !strings.Contains(err.Error(), "decoder") {
		t.Fatalf("expected explicit decoder requirement, got %v", err)
	}
	decode := func(stream syntax.Stream, limit int64) ([]byte, error) { return make([]byte, limit+1), nil }
	if _, err := ParseType0FontDictionary(d, Type0FontDictionaryOptions{DecodeStream: decode, MaxCMapBytes: 4}); err == nil {
		t.Fatal("expected decoded stream budget enforcement")
	}
}

func TestParseType0FontDictionaryRejectsUnresolvedUseCMap(t *testing.T) {
	d := testType0Dictionary("CIDFontType2")
	d["Encoding"] = syntax.Stream{Data: []byte(`/Base usecmap
1 begincodespacerange <0000> <ffff> endcodespacerange
1 begincidchar <0001> 1 endcidchar`)}
	decode := func(stream syntax.Stream, limit int64) ([]byte, error) { return stream.Data, nil }
	if _, err := ParseType0FontDictionary(d, Type0FontDictionaryOptions{DecodeStream: decode}); err == nil || !strings.Contains(err.Error(), "usecmap base") {
		t.Fatalf("expected unresolved Encoding usecmap rejection, got %v", err)
	}
	d = testType0Dictionary("CIDFontType2")
	d["ToUnicode"] = syntax.Stream{Data: []byte(`/Base usecmap
1 begincodespacerange <0000> <ffff> endcodespacerange`)}
	if _, err := ParseType0FontDictionary(d, Type0FontDictionaryOptions{DecodeStream: decode}); err == nil || !strings.Contains(err.Error(), "usecmap base") {
		t.Fatalf("expected unresolved ToUnicode usecmap rejection, got %v", err)
	}
}

func TestParseType0FontDictionaryCIDToGIDMapUsesCIDAsIndex(t *testing.T) {
	dict := testType0Dictionary("CIDFontType2")
	descendant := dict["DescendantFonts"].(syntax.Array)[0].(syntax.Dictionary)
	descendant["CIDToGIDMap"] = syntax.Stream{Data: []byte{0, 7, 0, 8, 0, 9, 0, 5}}
	dict["DescendantFonts"] = syntax.Array{descendant}
	decode := func(stream syntax.Stream, limit int64) ([]byte, error) {
		return append([]byte(nil), stream.Data...), nil
	}
	resource, err := ParseType0FontDictionary(dict, Type0FontDictionaryOptions{DecodeStream: decode})
	if err != nil { t.Fatal(err) }

	// CID 1 is the second big-endian entry; CID 2 is outside this two-entry table.
	glyph, _, ok := resource.Font.ReadGlyph([]byte{0, 1})
	if !ok || !glyph.HasGID || glyph.GID != 8 {
		t.Fatalf("CID 1 mapping = %+v, ok=%v; want GID 8", glyph, ok)
	}
	glyph, _, ok = resource.Font.ReadGlyph([]byte{0, 3})
	if !ok || !glyph.HasGID || glyph.GID != 5 {
		t.Fatalf("CID 3 mapping = %+v, ok=%v; want GID 5", glyph, ok)
	}
	glyph, _, ok = resource.Font.ReadGlyph([]byte{0, 4})
	if !ok || glyph.HasGID {
		t.Fatalf("out-of-range CID must not fabricate a GID: %+v, ok=%v", glyph, ok)
	}
}

func TestParseType0FontDictionaryLoadsEmbeddedFontFile2(t *testing.T) {
	data, _ := makeLocaFixture(0, []byte{0,0, 0,0, 0,0, 0,0}, 0)
	dict := testType0Dictionary("CIDFontType2")
	descendant := dict["DescendantFonts"].(syntax.Array)[0].(syntax.Dictionary)
	descendant["FontDescriptor"] = syntax.Dictionary{
		"FontFile2": syntax.Stream{Data: data},
	}
	var decodeCalls int
	decode := func(stream syntax.Stream, limit int64) ([]byte, error) {
		decodeCalls++
		if int64(len(stream.Data)) > limit { t.Fatalf("decoder limit %d below fixture size %d", limit, len(stream.Data)) }
		return append([]byte(nil), stream.Data...), nil
	}
	resource, err := ParseType0FontDictionary(dict, Type0FontDictionaryOptions{DecodeStream: decode})
	if err != nil { t.Fatal(err) }
	if resource.TrueType == nil || resource.TrueType.SFNT == nil || resource.TrueType.Loca == nil {
		t.Fatalf("FontFile2 program was not retained: %+v", resource.TrueType)
	}
	if decodeCalls != 1 { t.Fatalf("FontFile2 decoder calls = %d; want 1", decodeCalls) }
	glyph, consumed, err := resource.ResolveTrueTypeGlyph([]byte{0,0}, 12, TrueTypePathPoint{X:3,Y:4}, TrueTypeGlyphExpansionOptions{})
	if err != nil { t.Fatal(err) }
	if consumed != 2 || glyph.Glyph.GID != 0 || glyph.Outline == nil || glyph.Outline.Path == nil {
		t.Fatalf("resource-level glyph resolution = %+v consumed=%d", glyph, consumed)
	}
}

func TestParseType0FontDictionaryFontFile2RequiresDescriptorStreamAndBudget(t *testing.T) {
	cases := []struct {
		name string
		descriptor syntax.Object
		limit int64
	}{
		{"descriptor is not dictionary", syntax.Name("Bad"), 0},
		{"font file is not stream", syntax.Dictionary{"FontFile2":syntax.Name("Bad")}, 0},
		{"decoded program exceeds limit", syntax.Dictionary{"FontFile2":syntax.Stream{Data:[]byte{1,2,3}}}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dict := testType0Dictionary("CIDFontType2")
			descendant := dict["DescendantFonts"].(syntax.Array)[0].(syntax.Dictionary)
			descendant["FontDescriptor"] = tc.descriptor
			decode := func(stream syntax.Stream, limit int64) ([]byte,error) { return stream.Data,nil }
			_, err := ParseType0FontDictionary(dict, Type0FontDictionaryOptions{DecodeStream:decode,MaxFontProgramBytes:tc.limit})
			if err == nil { t.Fatal("expected FontFile2 descriptor/stream/budget rejection") }
		})
	}
}
