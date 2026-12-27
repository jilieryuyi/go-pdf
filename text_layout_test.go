package pdf

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/font"
)

func textFixtureFont(t *testing.T, cmapName string) *font.Type0Font {
	t.Helper()
	predefined, err := font.ParsePredefinedCMap(cmapName)
	if err != nil { t.Fatal(err) }
	characters, err := font.NewCIDFontCMap(predefined.CMap, nil)
	if err != nil { t.Fatal(err) }
	assembled, err := font.NewType0Font(characters, font.NewCIDFontMetrics(nil, nil), nil)
	if err != nil { t.Fatal(err) }
	return assembled
}

func TestAppendPageTextGlyphsHorizontalTextState(t *testing.T) {
	state := pageTextState{
		fontName: "F0", font: textFixtureFont(t, "Identity-H"), fontSize: 12,
		charSpace: 1, horizontalScale: 0.5,
		ctm: geometry.Matrix{A: 2, D: 3},
		textMatrix: geometry.Matrix{A: 0, B: 1, C: -1, D: 0, E: 100, F: 200},
	}
	var events []TextGlyphEvent
	err := appendPageTextGlyphs(&events, &state, ContentOperation{Name: "Tj", Offset: 17}, []byte{0, 32}, 4)
	if err != nil { t.Fatal(err) }
	if len(events) != 1 { t.Fatalf("event count = %d, want 1", len(events)) }
	got := events[0]
	if got.Origin != (geometry.Point{X: 100, Y: 200}) || got.GlyphOrigin != got.Origin {
		t.Fatalf("horizontal glyph origin = %#v / %#v", got.Origin, got.GlyphOrigin)
	}
	if got.Advance != (geometry.Point{X: 0, Y: 6.5}) {
		t.Fatalf("text-space advance = %#v, want {0,6.5}", got.Advance)
	}
	if got.DeviceAdvance != (geometry.Point{X: 0, Y: 19.5}) {
		t.Fatalf("device advance = %#v, want {0,19.5}", got.DeviceAdvance)
	}
	if got.WritingMode != 0 || got.Offset != 17 {
		t.Fatalf("event metadata = writing mode %d, offset %d", got.WritingMode, got.Offset)
	}
	if state.textMatrix.Transform(geometry.Point{}) != (geometry.Point{X: 100, Y: 206.5}) {
		t.Fatalf("advanced text matrix origin = %#v", state.textMatrix.Transform(geometry.Point{}))
	}
}

func TestAppendPageTextGlyphsVerticalTextState(t *testing.T) {
	state := pageTextState{
		fontName: "FV", font: textFixtureFont(t, "Identity-V"), fontSize: 10,
		charSpace: 1, horizontalScale: 0.5, rise: 2,
		ctm: geometry.Identity(), textMatrix: geometry.Identity(),
	}
	var events []TextGlyphEvent
	if err := appendPageTextGlyphs(&events, &state, ContentOperation{Name: "Tj"}, []byte{0, 32}, 2); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 { t.Fatalf("event count = %d", len(events)) }
	got := events[0]
	if got.WritingMode != 1 { t.Fatalf("writing mode = %d, want vertical", got.WritingMode) }
	if got.Advance != (geometry.Point{Y: -9}) {
		t.Fatalf("vertical advance = %#v, want {0,-9}", got.Advance)
	}
	if got.GlyphOrigin != (geometry.Point{Y: 10.8}) {
		t.Fatalf("vertical glyph origin = %#v, want {0,10.8}", got.GlyphOrigin)
	}
	if got.DeviceAdvance != got.Advance {
		t.Fatalf("identity CTM changed advance: %#v", got.DeviceAdvance)
	}
}

func TestAppendPageTextGlyphsEnforcesEventBudget(t *testing.T) {
	state := pageTextState{font: textFixtureFont(t, "Identity-H"), fontSize: 10, horizontalScale: 1, textMatrix: geometry.Identity(), ctm: geometry.Identity()}
	var events []TextGlyphEvent
	err := appendPageTextGlyphs(&events, &state, ContentOperation{Name: "Tj", Offset: 3}, []byte{0, 1, 0, 2}, 1)
	if err == nil { t.Fatal("expected glyph event budget error") }
	if len(events) != 1 { t.Fatalf("retained events = %d, want one before budget failure", len(events)) }
}

func TestAppendPageTextGlyphsRejectsIncompleteCharacterCode(t *testing.T) {
	state := pageTextState{font: textFixtureFont(t, "Identity-H"), fontSize: 10, horizontalScale: 1, textMatrix: geometry.Identity(), ctm: geometry.Identity()}
	var events []TextGlyphEvent
	if err := appendPageTextGlyphs(&events, &state, ContentOperation{Name: "Tj", Offset: 9}, []byte{0}, 2); err == nil {
		t.Fatal("expected truncated two-byte Identity-H character code to fail")
	}
	if len(events) != 0 { t.Fatalf("events = %d after malformed input", len(events)) }
}

func FuzzAppendPageTextGlyphsIdentityH(f *testing.F) {
	f.Add([]byte{0, 1, 0, 2})
	f.Add([]byte{0})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		state := pageTextState{font: textFixtureFont(t, "Identity-H"), fontSize: 10, horizontalScale: 1, textMatrix: geometry.Identity(), ctm: geometry.Identity()}
		var events []TextGlyphEvent
		_ = appendPageTextGlyphs(&events, &state, ContentOperation{Name: "Tj"}, data, 64)
		if len(events) > 64 { t.Fatalf("events = %d, exceeds limit", len(events)) }
		for _, event := range events {
			if event.Glyph.CID > 0xffff { t.Fatalf("CID out of Identity-H range: %d", event.Glyph.CID) }
		}
	})
}
