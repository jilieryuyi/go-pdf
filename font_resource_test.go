package pdf

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"math"
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func type0ResourcePDF(contentStreams ...string) []byte {
	return buildType0ResourcePDF(false, contentStreams...)
}

func buildType0ResourcePDF(vertical bool, contentStreams ...string) []byte {
	toUnicode := []byte(`1 begincodespacerange <0000> <ffff> endcodespacerange
1 beginbfchar <0001> <0041> endbfchar`)
	encodedToUnicode := []byte(hex.EncodeToString(toUnicode) + ">")
	gids := []byte{0, 0, 0, 5}
	content := "BT /FType0 12 Tf 1 0 0 1 10 20 Tm <0001> Tj ET"
	if len(contentStreams) > 0 { content = contentStreams[0] }
	objects := []struct{ number int; body []byte }{
		{1, []byte("<< /Type /Catalog /Pages 2 0 R >>")},
		{2, []byte("<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 300] /Resources << /Font << /FType0 4 0 R >> >> >>")},
		{3, []byte("<< /Type /Page /Parent 2 0 R /Contents 8 0 R >>")},
		{4, []byte("<< /Type /Font /Subtype /Type0 /BaseFont /Example /Encoding /Identity-H /ToUnicode 6 0 R /DescendantFonts [5 0 R] >>")},
		{5, func() []byte {
			dict := "<< /Type /Font /Subtype /CIDFontType2 /BaseFont /ExampleCID /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /W [1 [500]]"
			if vertical {
				dict += " /W2 [1 [-900 250 700]]"
			}
			dict += " /CIDToGIDMap 7 0 R >>"
			return []byte(dict)
		}()},
		{6, append(append([]byte(fmt.Sprintf("<< /Length %d /Filter /ASCIIHexDecode >>\nstream\n", len(encodedToUnicode))), encodedToUnicode...), []byte("\nendstream")...)},
		{7, append(append([]byte(fmt.Sprintf("<< /Length %d >>\nstream\n", len(gids))), gids...), []byte("\nendstream")...)},
		{8, func() []byte { contentBytes := []byte(content); return append(append([]byte(fmt.Sprintf("<< /Length %d >>\nstream\n", len(contentBytes))), contentBytes...), []byte("\nendstream")...) }()},
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offsets := make([]int, 9)
	for _, object := range objects {
		offsets[object.number] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", object.number)
		out.Write(object.body)
		out.WriteString("\nendobj\n")
	}
	xrefOffset := out.Len()
	out.WriteString("xref\n0 9\n0000000000 65535 f \n")
	for i := 1; i < len(offsets); i++ {
		fmt.Fprintf(&out, "%010d 00000 n \n", offsets[i])
	}
	out.WriteString("trailer\n<< /Size 9 /Root 1 0 R >>\n")
	fmt.Fprintf(&out, "startxref\n%d\n%%%%EOF\n", xrefOffset)
	return out.Bytes()
}

func TestDocumentPageType0FontResolvesPageResourceGraph(t *testing.T) {
	data := type0ResourcePDF()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	resource, err := doc.PageType0Font(0, "FType0", PageType0FontOptions{})
	if err != nil { t.Fatal(err) }
	if resource.BaseFont != "Example" || resource.DescendantSubtype != "CIDFontType2" {
		t.Fatalf("unexpected resource metadata: %+v", resource)
	}
	glyph, consumed, ok := resource.Font.ReadGlyph([]byte{0, 1})
	if !ok || consumed != 2 || glyph.CID != 1 || glyph.Width != 500 ||
		!glyph.HasUnicode || glyph.Unicode != "A" || !glyph.HasGID || glyph.GID != 5 {
		t.Fatalf("unexpected glyph: %+v consumed=%d ok=%v", glyph, consumed, ok)
	}
}

func TestDocumentPageType0FontRejectsMissingAndNonType0Resources(t *testing.T) {
	data := type0ResourcePDF()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	if _, err := doc.PageType0Font(0, "Missing", PageType0FontOptions{}); err == nil {
		t.Fatal("expected missing resource error")
	}
	if _, err := doc.PageType0Font(1, "FType0", PageType0FontOptions{}); err == nil {
		t.Fatal("expected page index error")
	}
}

func TestDocumentPageType0FontContextCancellation(t *testing.T) {
	data := type0ResourcePDF()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := doc.PageType0FontContext(ctx, 0, "FType0", PageType0FontOptions{}); err != context.Canceled {
		t.Fatalf("PageType0FontContext error = %v, want context.Canceled", err)
	}
}

func TestDocumentTracePageTextType0GlyphPositionAndAdvance(t *testing.T) {
	data := type0ResourcePDF()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	events, err := doc.TracePageText(0, PageTextOptions{})
	if err != nil { t.Fatal(err) }
	if len(events) != 1 { t.Fatalf("got %d glyph events, want 1", len(events)) }
	event := events[0]
	if event.Glyph.Unicode != "A" || !event.Glyph.HasGID || event.Glyph.GID != 5 {
		t.Fatalf("unexpected decoded glyph: %+v", event.Glyph)
	}
	if event.Origin != (geometry.Point{X:10, Y:20}) {
		t.Fatalf("glyph origin = %+v, want (10,20)", event.Origin)
	}
	if math.Abs(event.Advance.X-6) > 1e-9 || math.Abs(event.Advance.Y) > 1e-9 {
		t.Fatalf("glyph advance = %+v, want (6,0)", event.Advance)
	}
}

func TestDocumentTracePageTextTJAdjustsTextMatrix(t *testing.T) {
	data := type0ResourcePDF("BT /FType0 12 Tf 1 0 0 1 10 20 Tm [<0001> -100 <0001>] TJ ET")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	events, err := doc.TracePageText(0, PageTextOptions{})
	if err != nil { t.Fatal(err) }
	if len(events) != 2 { t.Fatalf("got %d glyph events, want 2", len(events)) }
	if math.Abs(events[0].Origin.X-10) > 1e-9 || math.Abs(events[1].Origin.X-17.2) > 1e-9 {
		t.Fatalf("TJ glyph origins = %+v, %+v; want x=10 and x=17.2", events[0].Origin, events[1].Origin)
	}
}

func TestDocumentTracePageTextEnforcesGlyphLimit(t *testing.T) {
	data := type0ResourcePDF("BT /FType0 12 Tf <00010001> Tj ET")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	if _, err := doc.TracePageText(0, PageTextOptions{MaxGlyphs:1}); err == nil {
		t.Fatal("expected glyph event limit error")
	}
}

func verticalType0ResourcePDF(content string) []byte {
	data := buildType0ResourcePDF(true, content)
	return bytes.ReplaceAll(data, []byte("/Identity-H"), []byte("/Identity-V"))
}

func TestDocumentTracePageTextVerticalOriginAdvanceAndSpacing(t *testing.T) {
	data := verticalType0ResourcePDF("BT /FType0 12 Tf 0 1 -1 0 10 20 Tm 1 Tc 2 Tw 2 Tr <0001> Tj ET")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	events, err := doc.TracePageText(0, PageTextOptions{})
	if err != nil { t.Fatal(err) }
	if len(events) != 1 { t.Fatalf("got %d glyph events, want 1", len(events)) }
	event := events[0]
	if event.WritingMode != 1 || event.RenderingMode != 2 {
		t.Fatalf("writing/rendering modes = %d/%d, want 1/2", event.WritingMode, event.RenderingMode)
	}
	if math.Abs(event.Origin.X-10) > 1e-9 || math.Abs(event.Origin.Y-20) > 1e-9 {
		t.Fatalf("text origin = %+v, want (10,20)", event.Origin)
	}
	if math.Abs(event.GlyphOrigin.X-1.6) > 1e-9 || math.Abs(event.GlyphOrigin.Y-23) > 1e-9 {
		t.Fatalf("vertical glyph origin = %+v, want (1.6,23)", event.GlyphOrigin)
	}
	if math.Abs(event.Advance.X-9.8) > 1e-9 || math.Abs(event.Advance.Y) > 1e-9 {
		t.Fatalf("vertical advance = %+v, want (9.8,0)", event.Advance)
	}
}

func TestDocumentTracePageTextHorizontalSpacingAndRenderingMode(t *testing.T) {
	data := type0ResourcePDF("BT /FType0 12 Tf 1 Tc 80 Tz 2 Tr 1 0 0 1 0 0 Tm <0001> Tj ET")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	events, err := doc.TracePageText(0, PageTextOptions{})
	if err != nil { t.Fatal(err) }
	if len(events) != 1 { t.Fatalf("got %d glyph events, want 1", len(events)) }
	if math.Abs(events[0].Advance.X-5.6) > 1e-9 || events[0].RenderingMode != 2 {
		t.Fatalf("advance/rendering mode = %+v/%d, want x=5.6/mode=2", events[0].Advance, events[0].RenderingMode)
	}
}

func TestDocumentTracePageTextGraphicsStateRestoresTextParameters(t *testing.T) {
	data := type0ResourcePDF("BT /FType0 12 Tf 1 Tc q 5 Tc <0001> Tj Q <0001> Tj ET")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	events, err := doc.TracePageText(0, PageTextOptions{})
	if err != nil { t.Fatal(err) }
	if len(events) != 2 { t.Fatalf("got %d glyph events, want 2", len(events)) }
	if math.Abs(events[0].Advance.X-11) > 1e-9 || math.Abs(events[1].Advance.X-7) > 1e-9 {
		t.Fatalf("advances = %+v, %+v; want 11 and 7", events[0].Advance, events[1].Advance)
	}
	if math.Abs(events[1].Origin.X-11) > 1e-9 {
		t.Fatalf("second text origin = %+v, want x=11; q/Q must not restore text matrix", events[1].Origin)
	}
}

func TestDocumentTracePageTextGraphicsStateStackValidation(t *testing.T) {
	for _, content := range []string{
		"Q",
		"q",
		"q q Q Q",
	} {
		data := type0ResourcePDF(content)
		doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
		if err != nil { t.Fatal(err) }
		_, traceErr := doc.TracePageText(0, PageTextOptions{Content:ContentParseOptions{MaxGraphicsStateDepth:1}})
		doc.Close()
		if traceErr == nil { t.Errorf("TracePageText(%q) succeeded, want stack validation error", content) }
	}
}

func TestDocumentTracePageTextCombinesCTMAndTextMatrix(t *testing.T) {
	data := type0ResourcePDF("2 0 0 3 100 200 cm BT /FType0 12 Tf 1 0 0 1 10 20 Tm <0001> Tj ET")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	events, err := doc.TracePageText(0, PageTextOptions{})
	if err != nil { t.Fatal(err) }
	if len(events) != 1 { t.Fatalf("got %d glyph events, want 1", len(events)) }
	event := events[0]
	if event.Origin != (geometry.Point{X:10,Y:20}) { t.Fatalf("user-space origin = %+v", event.Origin) }
	if event.DeviceOrigin != (geometry.Point{X:120,Y:260}) { t.Fatalf("CTM-transformed origin = %+v, want (120,260)", event.DeviceOrigin) }
	if math.Abs(event.Advance.X-6) > 1e-9 || math.Abs(event.DeviceAdvance.X-12) > 1e-9 {
		t.Fatalf("user/device advances = %+v/%+v, want 6/12", event.Advance, event.DeviceAdvance)
	}
}

func TestDocumentTracePageTextQRestoresCTM(t *testing.T) {
	data := type0ResourcePDF("q 2 0 0 2 10 20 cm BT /FType0 12 Tf 1 0 0 1 1 1 Tm <0001> Tj ET Q BT /FType0 12 Tf 1 0 0 1 1 1 Tm <0001> Tj ET")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	events, err := doc.TracePageText(0, PageTextOptions{})
	if err != nil { t.Fatal(err) }
	if len(events) != 2 { t.Fatalf("got %d glyph events, want 2", len(events)) }
	if events[0].DeviceOrigin != (geometry.Point{X:12,Y:22}) { t.Fatalf("saved CTM origin = %+v", events[0].DeviceOrigin) }
	if events[1].DeviceOrigin != (geometry.Point{X:1,Y:1}) { t.Fatalf("restored CTM origin = %+v", events[1].DeviceOrigin) }
}


func TestDocumentFormType0FontResolvesFormResourceGraph(t *testing.T) {
	fontObject := []byte("6 0 obj\n<< /Type /Font /Subtype /Type0 /BaseFont /FormExample /Encoding /Identity-H /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /FormExampleCID /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /W [1 [500]] /CIDToGIDMap /Identity >>] >>\nendobj\n")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /Font << /FForm 6 0 R >> >>",
		[]byte("BT /FForm 12 Tf 1 0 0 1 3 4 Tm <0001> Tj ET"),
		fontObject,
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	form, err := doc.ParsePageFormXObject(0, "Fm1", ContentParseOptions{})
	if err != nil { t.Fatal(err) }
	resource, err := doc.FormType0Font(form, "FForm", PageType0FontOptions{})
	if err != nil { t.Fatal(err) }
	if resource.BaseFont != "FormExample" || resource.DescendantSubtype != "CIDFontType2" {
		t.Fatalf("Form Type 0 font metadata = %+v", resource)
	}
	glyph, consumed, ok := resource.Font.ReadGlyph([]byte{0, 1})
	if !ok || consumed != 2 || glyph.CID != 1 || glyph.GID != 1 || glyph.Width != 500 {
		t.Fatalf("Form Type 0 glyph = %+v consumed=%d ok=%v", glyph, consumed, ok)
	}
}


func TestPageAndFormType0FontRejectNilDocument(t *testing.T) {
	var doc *Document
	if _, err := doc.PageType0Font(0, "F1", PageType0FontOptions{}); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("PageType0Font error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.PageType0FontContext(context.Background(), 0, "F1", PageType0FontOptions{}); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("PageType0FontContext error = %v, want ErrInvalidInput", err)
	}
	form := &FormXObject{}
	if _, err := doc.FormType0Font(form, "F1", PageType0FontOptions{}); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("FormType0Font error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.FormType0FontContext(context.Background(), form, "F1", PageType0FontOptions{}); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("FormType0FontContext error = %v, want ErrInvalidInput", err)
	}
}
