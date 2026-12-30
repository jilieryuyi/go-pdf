package font

import "testing"

func TestCIDFontMetricsUnifiesHorizontalAndVerticalDefaults(t *testing.T) {
	metrics := NewCIDFontMetrics(nil, nil)
	if got := metrics.HorizontalWidth(42); got != 1000 {
		t.Fatalf("HorizontalWidth = %v, want 1000", got)
	}
	want := CIDVerticalMetric{AdvanceY: -1000, OriginY: 880}
	if got := metrics.VerticalMetric(42); got != want {
		t.Fatalf("VerticalMetric = %+v, want %+v", got, want)
	}
}

func TestType0FontReadGlyphCombinesMappingsAndMetrics(t *testing.T) {
	encoding, err := ParsePredefinedCMap("Identity-V")
	if err != nil {
		t.Fatal(err)
	}
	toUnicode, err := ParseCMap([]byte(`1 begincodespacerange <0000> <ffff> endcodespacerange
1 beginbfchar <0001> <0041> endbfchar`), CMapOptions{})
	if err != nil {
		t.Fatal(err)
	}
	characters, err := NewCIDFontCMap(encoding.CMap, toUnicode)
	if err != nil {
		t.Fatal(err)
	}
	widths, err := ParseCIDFontWidths(nil, nil, CIDFontWidthOptions{})
	if err != nil {
		t.Fatal(err)
	}
	vertical, err := ParseCIDFontVerticalMetrics(
		nil, nil, CIDFontVerticalMetricsOptions{},
	)
	if err != nil {
		t.Fatal(err)
	}
	metrics := NewCIDFontMetrics(widths, vertical)
	gidMap := IdentityCIDToGIDMap()
	font, err := NewType0Font(characters, metrics, gidMap)
	if err != nil {
		t.Fatal(err)
	}
	glyph, consumed, ok := font.ReadGlyph([]byte{0x00, 0x01})
	if !ok || consumed != 2 {
		t.Fatalf("ReadGlyph failed: glyph=%+v consumed=%d ok=%v", glyph, consumed, ok)
	}
	if !font.IsVertical() || !glyph.HasGID || glyph.GID != 1 {
		t.Fatalf("writing mode/GID mismatch: font vertical=%v glyph=%+v", font.IsVertical(), glyph)
	}
	if !glyph.HasUnicode || glyph.Unicode != "A" || glyph.CID != 1 {
		t.Fatalf("character mapping mismatch: %+v", glyph)
	}
	if glyph.Width != 1000 || glyph.Vertical != (CIDVerticalMetric{AdvanceY: -1000, OriginY: 880}) {
		t.Fatalf("metric mismatch: %+v", glyph)
	}
}

func TestType0FontAllowsMissingGIDMap(t *testing.T) {
	encoding, err := ParsePredefinedCMap("Identity-H")
	if err != nil {
		t.Fatal(err)
	}
	characters, err := NewCIDFontCMap(encoding.CMap, nil)
	if err != nil {
		t.Fatal(err)
	}
	font, err := NewType0Font(characters, NewCIDFontMetrics(nil, nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	glyph, _, ok := font.ReadGlyph([]byte{0, 7})
	if !ok || glyph.HasGID || glyph.CID != 7 {
		t.Fatalf("missing GID map should not block CID decoding: %+v", glyph)
	}
}

func TestNewType0FontRejectsMissingRequiredComponents(t *testing.T) {
	if _, err := NewType0Font(nil, NewCIDFontMetrics(nil, nil), nil); err == nil {
		t.Fatal("expected nil character map rejection")
	}
	encoding, _ := ParsePredefinedCMap("Identity-H")
	characters, _ := NewCIDFontCMap(encoding.CMap, nil)
	if _, err := NewType0Font(characters, nil, nil); err == nil {
		t.Fatal("expected nil metrics rejection")
	}
}
