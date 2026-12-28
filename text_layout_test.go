package pdf

import (
	"bytes"
	"fmt"
	"math"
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


func TestTracePageTextSupportsSimpleFontTextShowing(t *testing.T) {
	data := rebuildSimpleFontPDFWithText()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	events, err := doc.TracePageText(0, PageTextOptions{})
	if err != nil { t.Fatal(err) }
	if len(events) != 2 { t.Fatalf("got %d glyphs, want 2", len(events)) }
	if !events[0].HasSimpleGlyph || events[0].SimpleGlyph.Code != 'A' || events[0].SimpleGlyph.Unicode != "A" || events[0].SimpleGlyph.Width != 610 {
		t.Fatalf("first simple glyph = %+v", events[0])
	}
	if events[0].Origin != (geometry.Point{X:20,Y:30}) || events[0].Advance != (geometry.Point{X:6.1}) {
		t.Fatalf("first glyph placement = origin %+v advance %+v", events[0].Origin, events[0].Advance)
	}
	if events[1].Origin != (geometry.Point{X:26.1,Y:30}) || events[1].Advance != (geometry.Point{X:6.2}) {
		t.Fatalf("second glyph placement = origin %+v advance %+v", events[1].Origin, events[1].Advance)
	}
}

func rebuildSimpleFontPDFWithText() []byte {
	objects := []struct{ number int; body []byte }{
		{1, []byte("<< /Type /Catalog /Pages 2 0 R >>")},
		{2, []byte("<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 300] /Resources << /Font << /FSimple 4 0 R >> >> >>")},
		{3, []byte("<< /Type /Page /Parent 2 0 R /Contents 7 0 R >>")},
		{4, []byte("<< /Type /Font /Subtype /Type1 /BaseFont /ExampleSans /FirstChar 65 /LastChar 66 /Widths [610 620] /FontDescriptor 5 0 R >>")},
		{5, []byte("<< /Type /FontDescriptor /MissingWidth 500 >>")},
		{7, []byte("<< /Length 45 >>\nstream\nBT /FSimple 10 Tf 1 0 0 1 20 30 Tm (AB) Tj ET\nendstream")},
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offsets := make([]int, 8)
	for _, object := range objects {
		offsets[object.number] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", object.number)
		out.Write(object.body)
		out.WriteString("\nendobj\n")
	}
	xref := out.Len()
	out.WriteString("xref\n0 8\n0000000000 65535 f \n")
	for i := 1; i < len(offsets); i++ {
		if offsets[i] == 0 { out.WriteString("0000000000 00000 f \n") } else { fmt.Fprintf(&out, "%010d 00000 n \n", offsets[i]) }
	}
	out.WriteString("trailer\n<< /Size 8 /Root 1 0 R >>\n")
	fmt.Fprintf(&out, "startxref\n%d\n%%%%EOF\n", xref)
	return out.Bytes()
}


func TestTraceFormTextUsesFormFontScopeAndCallerTransform(t *testing.T) {
	fontObject := []byte("6 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /FormSans /FirstChar 65 /LastChar 65 /Widths [625] >>\nendobj\n")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 20 20] /Resources << /Font << /FForm 6 0 R >> >>",
		[]byte("q 2 w 1 J 2 j 4 M [2 3] 1 d BT /FForm 10 Tf 1 0 0 1 3 4 Tm (A) Tj ET Q BT /FForm 10 Tf 1 0 0 1 5 6 Tm (A) Tj ET"),
		fontObject,
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	form, err := doc.ParsePageFormXObject(0, "Fm1", ContentParseOptions{})
	if err != nil { t.Fatal(err) }

	caller := geometry.Matrix{A: 2, D: 3, E: 10, F: 20}
	events, err := doc.TraceFormText(form, caller, PageTextOptions{})
	if err != nil { t.Fatal(err) }
	if len(events) != 2 { t.Fatalf("Form glyph count = %d, want 2", len(events)) }
	got := events[0]
	if !got.HasSimpleGlyph || got.FontResource != "FForm" || got.SimpleGlyph.Code != 'A' ||
		got.SimpleGlyph.Width != 625 {
		t.Fatalf("Form glyph/font resource = %+v", got)
	}
	if got.Origin != (geometry.Point{X: 3, Y: 4}) {
		t.Fatalf("Form-local text origin = %#v, want (3,4)", got.Origin)
	}
	if got.CTM != caller || got.DeviceOrigin != (geometry.Point{X: 16, Y: 32}) {
		t.Fatalf("Form glyph transform = CTM %#v device origin %#v", got.CTM, got.DeviceOrigin)
	}
	if got.StrokeWidth != 2 || got.LineCap != 1 || got.LineJoin != 2 || got.MiterLimit != 4 ||
		got.DashPhase != 1 || len(got.DashPattern) != 2 || got.DashPattern[0] != 2 || got.DashPattern[1] != 3 {
		t.Fatalf("Form glyph graphics state = width %v cap %d join %d miter %v dash %v/%v", got.StrokeWidth, got.LineCap, got.LineJoin, got.MiterLimit, got.DashPattern, got.DashPhase)
	}
	restored := events[1]
	if restored.StrokeWidth != 1 || restored.LineCap != 0 || restored.LineJoin != 0 || restored.MiterLimit != 10 ||
		len(restored.DashPattern) != 0 || restored.DashPhase != 0 {
		t.Fatalf("Form glyph state after Q = width %v cap %d join %d miter %v dash %v/%v", restored.StrokeWidth, restored.LineCap, restored.LineJoin, restored.MiterLimit, restored.DashPattern, restored.DashPhase)
	}
}

func TestTraceFormTextRejectsForeignFormAndNonFiniteTransform(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] >>", []byte("q Q"))
	first, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer first.Close()
	form, err := first.ParsePageFormXObject(0, "Fm1", ContentParseOptions{})
	if err != nil { t.Fatal(err) }
	second, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer second.Close()
	if _, err := second.TraceFormText(form, geometry.Identity(), PageTextOptions{}); err == nil {
		t.Fatal("expected foreign Form to be rejected")
	}
	invalid := geometry.Matrix{A: math.NaN(), D: 1}
	if _, err := first.TraceFormText(form, invalid, PageTextOptions{}); err == nil {
		t.Fatal("expected non-finite caller transform to be rejected")
	}
}


func TestTextAndGraphicsTraceAPIsRejectNilDocument(t *testing.T) {
	var doc *Document
	tests := []struct {
		name string
		trace func() error
	}{
		{"page text", func() error { _, err := doc.TracePageText(0, PageTextOptions{}); return err }},
		{"Form text", func() error { _, err := doc.TraceFormText(&FormXObject{}, geometry.Identity(), PageTextOptions{}); return err }},
		{"page graphics state", func() error { _, err := doc.TracePageGraphicsState(0, ContentParseOptions{}); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.trace(); !IsCode(err, ErrInvalidInput) {
				t.Fatalf("error = %v, want ErrInvalidInput", err)
			}
		})
	}
}

func TestTraceFormTextNilDocumentPreservesNilFormValidation(t *testing.T) {
	var doc *Document
	if _, err := doc.TraceFormText(nil, geometry.Identity(), PageTextOptions{}); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("nil Form error = %v, want ErrInvalidInput", err)
	}
}


func TestFormSnapshotTracingAndDocumentBoundTextTracingAfterClose(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] >>", []byte("q /Im1 Do Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	form, err := doc.ParsePageFormXObject(0, "Fm1", ContentParseOptions{})
	if err != nil { t.Fatal(err) }
	if err := doc.Close(); err != nil { t.Fatal(err) }

	invocations, err := form.TraceInvocations(geometry.Identity(), 0)
	if err != nil { t.Fatalf("detached Form snapshot tracing after Close: %v", err) }
	if len(invocations) != 1 || invocations[0].ResourceName != "Im1" {
		t.Fatalf("snapshot invocations = %+v, want one /Im1 invocation", invocations)
	}
	if _, err := doc.TraceFormText(form, geometry.Identity(), PageTextOptions{}); !IsCode(err, ErrClosed) {
		t.Fatalf("TraceFormText after Close error = %v, want ErrClosed", err)
	}
	if _, err := doc.FormSimpleFont(form, "F1", PageSimpleFontOptions{}); !IsCode(err, ErrClosed) {
		t.Fatalf("FormSimpleFont after Close error = %v, want ErrClosed", err)
	}
}
