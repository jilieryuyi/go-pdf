package font

import (
	"math"
	"testing"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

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

func type0Fixture(t *testing.T, width float64, vertical bool, gidMap *CIDToGIDMap) *Type0Font {
	t.Helper()
	name := "Identity-H"
	if vertical { name = "Identity-V" }
	encoding, err := ParsePredefinedCMap(name)
	if err != nil { t.Fatal(err) }
	characters, err := NewCIDFontCMap(encoding.CMap, nil)
	if err != nil { t.Fatal(err) }
	widths, err := ParseCIDFontWidths(nil, syntax.Number(width), CIDFontWidthOptions{})
	if err != nil { t.Fatal(err) }
	verticalMetrics, err := ParseCIDFontVerticalMetrics(nil, nil, CIDFontVerticalMetricsOptions{})
	if err != nil { t.Fatal(err) }
	font, err := NewType0Font(characters, NewCIDFontMetrics(widths, verticalMetrics), gidMap)
	if err != nil { t.Fatal(err) }
	return font
}

func TestType0FontResolveTrueTypeGlyphUsesPDFWidthAndPreciseOutline(t *testing.T) {
	font := type0Fixture(t, 750, false, IdentityCIDToGIDMap())
	sfnt, loca := makeExpansionFixture(t, simpleGlyphFixture(), nil, nil)
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil { t.Fatal(err) }
	got, consumed, err := font.ResolveTrueTypeGlyph(
		[]byte{0, 0}, sfnt, loca, metrics, 12,
		TrueTypePathPoint{X: 20, Y: 30}, TrueTypeGlyphExpansionOptions{},
	)
	if err != nil { t.Fatal(err) }
	if consumed != 2 || !got.Glyph.HasGID || got.Glyph.GID != 0 {
		t.Fatalf("resolved source character = %+v, consumed %d", got.Glyph, consumed)
	}
	if math.Abs(got.AdvanceX-9) > 1e-12 || got.AdvanceY != 0 {
		t.Fatalf("horizontal PDF text displacement = (%v,%v); want (9,0)", got.AdvanceX, got.AdvanceY)
	}
	if got.Outline.AdvanceWidth != got.AdvanceX {
		t.Fatalf("outline advance %v differs from authoritative PDF width %v", got.Outline.AdvanceWidth, got.AdvanceX)
	}
	if math.Abs(got.Outline.Path.Segments[0].End.X-20) > 1e-12 ||
		math.Abs(got.Outline.Path.Segments[0].End.Y-30) > 1e-12 {
		t.Fatalf("outline baseline origin = %+v", got.Outline.Path.Segments[0].End)
	}
	if got.Outline.LeftSideBearing != 0 {
		t.Fatalf("TrueType left side bearing = %v; want fixture value 0", got.Outline.LeftSideBearing)
	}
}

func TestType0FontResolveTrueTypeGlyphConvertsVerticalOrigin(t *testing.T) {
	font := type0Fixture(t, 1000, true, IdentityCIDToGIDMap())
	sfnt, loca := makeExpansionFixture(t, simpleGlyphFixture(), nil, nil)
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil { t.Fatal(err) }
	got, _, err := font.ResolveTrueTypeGlyph(
		[]byte{0, 1}, sfnt, loca, metrics, 10,
		TrueTypePathPoint{}, TrueTypeGlyphExpansionOptions{},
	)
	if err != nil { t.Fatal(err) }
	if !font.IsVertical() { t.Fatal("fixture must use vertical writing mode") }
	if got.AdvanceX != 0 || got.AdvanceY != -10 || got.VerticalOriginX != 0 || got.VerticalOriginY != 8.8 {
		t.Fatalf("vertical metrics = advance (%v,%v) origin (%v,%v)", got.AdvanceX, got.AdvanceY, got.VerticalOriginX, got.VerticalOriginY)
	}
}

func TestType0FontResolveTrueTypeGlyphRejectsMissingGIDAndInvalidInputs(t *testing.T) {
	sfnt, loca := makeExpansionFixture(t, simpleGlyphFixture(), nil, nil)
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil { t.Fatal(err) }
	withoutGID := type0Fixture(t, 1000, false, nil)
	if _, consumed, err := withoutGID.ResolveTrueTypeGlyph([]byte{0, 0}, sfnt, loca, metrics, 12, TrueTypePathPoint{}, TrueTypeGlyphExpansionOptions{}); err == nil || consumed != 2 {
		t.Fatalf("missing GID result consumed=%d err=%v; want consumed prefix and error", consumed, err)
	}
	font := type0Fixture(t, 1000, false, IdentityCIDToGIDMap())
	if _, _, err := font.ResolveTrueTypeGlyph([]byte{0, 0}, sfnt, loca, metrics, math.NaN(), TrueTypePathPoint{}, TrueTypeGlyphExpansionOptions{}); err == nil {
		t.Fatal("expected non-finite font size rejection")
	}
	if _, _, err := font.ResolveTrueTypeGlyph([]byte{0, 0}, nil, loca, metrics, 12, TrueTypePathPoint{}, TrueTypeGlyphExpansionOptions{}); err == nil {
		t.Fatal("expected nil SFNT rejection")
	}
}
