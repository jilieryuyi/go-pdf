package pdf

import (
	"bytes"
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

func TestAttachTextGlyphGraphicsStateUsesLatestSnapshot(t *testing.T) {
	dash := []float64{4, 2}
	events := []TextGlyphEvent{{Offset: 5}, {Offset: 10}, {Offset: 15}}
	states := []GraphicsStateEvent{
		{Offset: 2, LineWidth: 1, LineCap: 0, LineJoin: 0, MiterLimit: 10},
		{Offset: 8, LineWidth: 3, LineCap: 1, LineJoin: 2, MiterLimit: 6, DashPattern: dash, DashPhase: 1},
		// Represents the restored state after Q.
		{Offset: 13, LineWidth: 1, LineCap: 0, LineJoin: 0, MiterLimit: 10},
	}
	attachTextGlyphGraphicsState(events, states)
	if events[0].StrokeWidth != 1 || events[0].LineCap != 0 || events[0].MiterLimit != 10 {
		t.Fatalf("first glyph state = %#v", events[0])
	}
	if events[1].StrokeWidth != 3 || events[1].LineCap != 1 || events[1].LineJoin != 2 ||
		events[1].MiterLimit != 6 || events[1].DashPhase != 1 {
		t.Fatalf("nested graphics state not captured: %#v", events[1])
	}
	if len(events[1].DashPattern) != 2 || events[1].DashPattern[0] != 4 {
		t.Fatalf("dash pattern = %v", events[1].DashPattern)
	}
	dash[0] = 99
	if events[1].DashPattern[0] != 4 {
		t.Fatal("glyph event aliases mutable graphics-state dash storage")
	}
	if events[2].StrokeWidth != 1 || events[2].LineCap != 0 || events[2].LineJoin != 0 ||
		events[2].MiterLimit != 10 || len(events[2].DashPattern) != 0 {
		t.Fatalf("restored graphics state not captured: %#v", events[2])
	}
}

func TestAttachTextGlyphGraphicsStateUsesPDFDefaults(t *testing.T) {
	events := []TextGlyphEvent{{Offset: 1}}
	attachTextGlyphGraphicsState(events, nil)
	got := events[0]
	if got.StrokeWidth != 1 || got.LineCap != 0 || got.LineJoin != 0 ||
		got.MiterLimit != 10 || got.DashPhase != 0 || len(got.DashPattern) != 0 {
		t.Fatalf("default stroke state = %#v", got)
	}
}

func TestTextGlyphEventsCarryTextObjectAndETBoundary(t *testing.T) {
	state := pageTextState{
		fontName: "F0", font: textFixtureFont(t, "Identity-H"), fontSize: 12,
		horizontalScale: 1, ctm: geometry.Identity(), textMatrix: geometry.Identity(),
		textObjectID: 7,
	}
	var events []TextGlyphEvent
	op := ContentOperation{Name: "Tj", Offset: 15}
	if err := appendPageTextGlyphs(&events, &state, op, []byte{0, 32, 0, 32}, 4); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].TextObjectID != 7 || events[1].TextObjectID != 7 {
		t.Fatalf("text object IDs = %#v", events)
	}
	markTextObjectEnd(events, 0, 29)
	if events[0].TextObjectEndOffset != 29 || events[1].TextObjectEndOffset != 29 {
		t.Fatalf("ET offsets = %d, %d", events[0].TextObjectEndOffset, events[1].TextObjectEndOffset)
	}
	later := []TextGlyphEvent{{TextObjectID: 8}}
	markTextObjectEnd(later, 1, 40)
	if later[0].TextObjectEndOffset != 0 {
		t.Fatalf("marking empty text object changed unrelated event: %#v", later[0])
	}
}

func TestTracePageTextSingleQuoteAdvancesLineBeforeShowingText(t *testing.T) {
	data := type0ResourcePDF("BT /FType0 12 Tf 10 TL 1 0 0 1 10 20 Tm <0001> ' ET")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	events, err := doc.TracePageText(0, PageTextOptions{})
	if err != nil { t.Fatal(err) }
	if len(events) != 1 { t.Fatalf("got %d glyph events, want 1", len(events)) }
	if events[0].Origin != (geometry.Point{X:10, Y:10}) {
		t.Fatalf("single-quote glyph origin = %+v, want (10,10)", events[0].Origin)
	}
	if events[0].Advance != (geometry.Point{X:6}) {
		t.Fatalf("single-quote glyph advance = %+v, want (6,0)", events[0].Advance)
	}
}

func TestTracePageTextDoubleQuoteSetsSpacingAndAdvancesLine(t *testing.T) {
	data := type0ResourcePDF("BT /FType0 12 Tf 10 TL 1 0 0 1 10 20 Tm 3 2 <0001> \" ET")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	events, err := doc.TracePageText(0, PageTextOptions{})
	if err != nil { t.Fatal(err) }
	if len(events) != 1 { t.Fatalf("got %d glyph events, want 1", len(events)) }
	if events[0].Origin != (geometry.Point{X:10, Y:10}) {
		t.Fatalf("double-quote glyph origin = %+v, want (10,10)", events[0].Origin)
	}
	if events[0].Advance != (geometry.Point{X:8}) {
		t.Fatalf("double-quote glyph advance = %+v, want (8,0)", events[0].Advance)
	}
}
