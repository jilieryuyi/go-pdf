package pdf

import (
	"bytes"
	"encoding/binary"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jilieryuyi/go-pdf/internal/font"
)

func simpleFontPagePDF(subtype, encoding string) []byte {
	fontDict := "<< /Type /Font /Subtype /" + subtype + " /BaseFont /ExampleSans /FirstChar 65 /LastChar 66 /Widths [610 620] /FontDescriptor 5 0 R"
	if encoding != "" {
		fontDict += " /Encoding " + encoding
	}
	fontDict += " >>"
	objects := []struct {
		number int
		body   []byte
	}{
		{1, []byte("<< /Type /Catalog /Pages 2 0 R >>")},
		{2, []byte("<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 300] /Resources << /Font << /FSimple 4 0 R >> >> >>")},
		{3, []byte("<< /Type /Page /Parent 2 0 R >>")},
		{4, []byte(fontDict)},
		{5, []byte("<< /Type /FontDescriptor /MissingWidth 500 >>")},
		{6, []byte("<< /BaseEncoding /WinAnsiEncoding /Differences [65 /Aacute] >>")},
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offsets := make([]int, 7)
	for _, object := range objects {
		offsets[object.number] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", object.number)
		out.Write(object.body)
		out.WriteString("\nendobj\n")
	}
	xrefOffset := out.Len()
	out.WriteString("xref\n0 7\n0000000000 65535 f \n")
	for i := 1; i < len(offsets); i++ {
		fmt.Fprintf(&out, "%010d 00000 n \n", offsets[i])
	}
	out.WriteString("trailer\n<< /Size 7 /Root 1 0 R >>\n")
	fmt.Fprintf(&out, "startxref\n%d\n%%%%EOF\n", xrefOffset)
	return out.Bytes()
}

func TestDocumentPageSimpleFontResolvesInheritedResourcesAndReferences(t *testing.T) {
	data := simpleFontPagePDF("Type1", "6 0 R")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	resource, err := doc.PageSimpleFont(0, "FSimple", PageSimpleFontOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if resource.BaseFont != "ExampleSans" || resource.Subtype != "Type1" {
		t.Fatalf("unexpected font metadata: %+v", resource)
	}
	if got, ok := resource.Encoding.GlyphName(65); !ok || got != "Aacute" {
		t.Fatalf("encoding code 65 = %q,%v; want Aacute,true", got, ok)
	}
	if got := resource.Widths.Width(65); got != 610 {
		t.Fatalf("width 65 = %v; want 610", got)
	}
	if got := resource.Widths.Width(64); got != 500 {
		t.Fatalf("MissingWidth fallback = %v; want 500", got)
	}
}

func TestDocumentPageSimpleFontSelectsSubtypeDefaultEncoding(t *testing.T) {
	tests := []struct {
		name string
		subtype string
		code byte
		want string
	}{
		{"Type1 Standard", "Type1", 'A', "A"},
		{"TrueType WinAnsi", "TrueType", 128, "Euro"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data := simpleFontPagePDF(test.subtype, "")
			doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer doc.Close()
			resource, err := doc.PageSimpleFont(0, "FSimple", PageSimpleFontOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got, ok := resource.Encoding.GlyphName(test.code); !ok || got != test.want {
				t.Fatalf("default encoding code %d = %q,%v; want %q,true", test.code, got, ok, test.want)
			}
		})
	}
}

func TestDocumentPageSimpleFontDefaultEncodingOverride(t *testing.T) {
	data := simpleFontPagePDF("Type1", "")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	resource, err := doc.PageSimpleFont(0, "FSimple", PageSimpleFontOptions{DefaultEncoding: font.WinAnsi})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := resource.Encoding.GlyphName(128); !ok || got != "Euro" {
		t.Fatalf("override encoding code 128 = %q,%v; want Euro,true", got, ok)
	}
}

func TestDocumentPageSimpleFontRejectsMissingAndMalformedResources(t *testing.T) {
	data := simpleFontPagePDF("Type1", "")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	if _, err := doc.PageSimpleFont(0, "Missing", PageSimpleFontOptions{}); err == nil {
		t.Fatal("expected missing font resource error")
	}
	if _, err := doc.PageSimpleFont(1, "FSimple", PageSimpleFontOptions{}); err == nil {
		t.Fatal("expected page index error")
	}
	if _, err := doc.PageSimpleFont(-1, "FSimple", PageSimpleFontOptions{}); err == nil {
		t.Fatal("expected negative page index error")
	}
}

func TestDocumentPageSimpleFontContextCancellation(t *testing.T) {
	data := simpleFontPagePDF("Type1", "")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := doc.PageSimpleFontContext(ctx, 0, "FSimple", PageSimpleFontOptions{}); err != context.Canceled {
		t.Fatalf("PageSimpleFontContext error = %v, want context.Canceled", err)
	}
}


func TestDocumentPageSimpleFontParsesToUnicodeStream(t *testing.T) {
	cmapData := []byte(`/CIDInit /ProcSet findresource begin
12 dict begin
begincmap
1 begincodespacerange
<00> <ff>
endcodespacerange
1 beginbfchar
<41> <0058>
endbfchar
endcmap
end`)
	fontDict := []byte("<< /Type /Font /Subtype /Type1 /BaseFont /ExampleSans /FirstChar 65 /LastChar 65 /Widths [610] /ToUnicode 7 0 R >>")
	objects := []struct{ number int; body []byte }{
		{1, []byte("<< /Type /Catalog /Pages 2 0 R >>")},
		{2, []byte("<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 300] /Resources << /Font << /FSimple 4 0 R >> >> >>")},
		{3, []byte("<< /Type /Page /Parent 2 0 R >>")},
		{4, fontDict},
		{7, append(append([]byte(fmt.Sprintf("<< /Length %d >>\nstream\n", len(cmapData))), cmapData...), []byte("\nendstream")...)},
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offsets := make([]int, 8)
	for _, object := range objects {
		offsets[object.number] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", object.number)
		out.Write(object.body); out.WriteString("\nendobj\n")
	}
	xref := out.Len()
	out.WriteString("xref\n0 8\n0000000000 65535 f \n")
	for i:=1;i<len(offsets);i++ { if offsets[i]==0 { out.WriteString("0000000000 00000 f \n") } else { fmt.Fprintf(&out,"%010d 00000 n \n",offsets[i]) } }
	out.WriteString("trailer\n<< /Size 8 /Root 1 0 R >>\n")
	fmt.Fprintf(&out,"startxref\n%d\n%%%%EOF\n",xref)
	doc, err := OpenPDF(bytes.NewReader(out.Bytes()), int64(out.Len()), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	resource, err := doc.PageSimpleFont(0, "FSimple", PageSimpleFontOptions{})
	if err != nil { t.Fatal(err) }
	if got, ok := resource.ToUnicode.LookupUnicode([]byte{65}); !ok || got != "X" {
		t.Fatalf("ToUnicode(65) = %q,%v; want X,true", got, ok)
	}
	glyph := resource.DecodeCodes([]byte{65}, resource.ToUnicode)
	if len(glyph)!=1 || !glyph[0].HasUnicode || glyph[0].Unicode!="X" {
		t.Fatalf("decoded glyph = %+v; want ToUnicode mapping X",glyph)
	}
}


func minimalSimpleFontTrueTypeProgram() []byte {
	// Construct a minimal two-glyph TrueType SFNT. GID 0 is .notdef;
	// Unicode U+0041 maps to GID 1, which has a two-point contour.
	tables := map[string][]byte{}
	head := make([]byte, 54)
	binary.BigEndian.PutUint32(head[12:16], 0x5F0F3CF5)
	binary.BigEndian.PutUint16(head[18:20], 1000)
	// The font-wide bounds must contain GID 1's [0,0,100,100] box.
	binary.BigEndian.PutUint16(head[40:42], 100)
	binary.BigEndian.PutUint16(head[42:44], 100)
	tables["head"] = head
	maxp := make([]byte, 32)
	binary.BigEndian.PutUint32(maxp[0:4], 0x00010000)
	binary.BigEndian.PutUint16(maxp[4:6], 2)
	// Supply a valid maxp 1.0 profile for the simple two-point glyph below.
	binary.BigEndian.PutUint16(maxp[6:8], 2)   // maxPoints
	binary.BigEndian.PutUint16(maxp[8:10], 1)  // maxContours
	binary.BigEndian.PutUint16(maxp[14:16], 2) // maxZones
	binary.BigEndian.PutUint16(maxp[26:28], 32) // maxSizeOfInstructions
	tables["maxp"] = maxp
	hhea := make([]byte, 36)
	binary.BigEndian.PutUint32(hhea[0:4], 0x00010000)
	binary.BigEndian.PutUint16(hhea[34:36], 2)
	tables["hhea"] = hhea
	hmtx := make([]byte, 8)
	binary.BigEndian.PutUint16(hmtx[0:2], 500)
	binary.BigEndian.PutUint16(hmtx[4:6], 500)
	tables["hmtx"] = hmtx
	tables["loca"] = []byte{0, 0, 0, 0, 0, 10}
	glyph := make([]byte, 20)
	binary.BigEndian.PutUint16(glyph[0:2], 1)
	binary.BigEndian.PutUint16(glyph[6:8], 100)
	binary.BigEndian.PutUint16(glyph[8:10], 100)
	binary.BigEndian.PutUint16(glyph[10:12], 1)
	glyph[14], glyph[15] = 0x31, 0x37
	glyph[16] = 100 // Second point's X delta.
	glyph[17] = 100 // Second point's Y delta.
	// The logical glyph payload ends at byte 18. The final two bytes are
	// zero-valued alignment padding included by the short loca boundary.
	glyph[18], glyph[19] = 0, 0
	tables["glyf"] = glyph
	cmap := make([]byte, 44)
	binary.BigEndian.PutUint16(cmap[2:4], 1)
	binary.BigEndian.PutUint16(cmap[4:6], 3)
	binary.BigEndian.PutUint16(cmap[6:8], 1)
	binary.BigEndian.PutUint32(cmap[8:12], 12)
	sub := cmap[12:]
	binary.BigEndian.PutUint16(sub[0:2], 4)
	binary.BigEndian.PutUint16(sub[2:4], 32)
	binary.BigEndian.PutUint16(sub[6:8], 4)
	binary.BigEndian.PutUint16(sub[14:16], 65)
	binary.BigEndian.PutUint16(sub[16:18], 0xffff)
	binary.BigEndian.PutUint16(sub[20:22], 65)
	binary.BigEndian.PutUint16(sub[22:24], 0xffff)
	binary.BigEndian.PutUint16(sub[24:26], 0xffc0)
	binary.BigEndian.PutUint16(sub[26:28], 1)
	tables["cmap"] = cmap
	// Reassert the mandatory maxZones field on the final table map entry,
	// so the serialized SFNT fixture cannot accidentally retain its zero value.
	binary.BigEndian.PutUint16(tables["maxp"][14:16], 2)
	tags := []string{"cmap", "glyf", "head", "hhea", "hmtx", "loca", "maxp"}
	const directorySize = 12 + 16*7
	offsets := make([]uint32, len(tags))
	totalSize := uint32(directorySize)
	for i, tag := range tags {
		totalSize = (totalSize + 3) &^ 3
		offsets[i] = totalSize
		totalSize += uint32(len(tables[tag]))
	}
	// Allocate the complete SFNT once. Appending table payloads while writing
	// directory records made this fixture unnecessarily sensitive to slice
	// reallocation and obscured whether directory offsets matched table bytes.
	out := make([]byte, totalSize)
	binary.BigEndian.PutUint32(out[0:4], 0x00010000)
	binary.BigEndian.PutUint16(out[4:6], uint16(len(tags)))
	for i, tag := range tags {
		entry := out[12+i*16 : 12+(i+1)*16]
		copy(entry[:4], tag)
		binary.BigEndian.PutUint32(entry[8:12], offsets[i])
		binary.BigEndian.PutUint32(entry[12:16], uint32(len(tables[tag])))
		copy(out[offsets[i]:], tables[tag])
	}
	// Verify the serialized directory resolves maxp to the bytes just written.
	for i, tag := range tags {
		if tag != "maxp" {
			continue
		}
		start := offsets[i]
		if binary.BigEndian.Uint16(out[start+14:start+16]) != 2 {
			panic("minimal TrueType fixture serialized maxp maxZones incorrectly")
		}
	}
	return out
}

func simpleFontProgramPDF(program []byte, subtype string) []byte {
	fontDict := []byte("<< /Type /Font /Subtype /" + subtype + " /BaseFont /ExampleSans /FirstChar 65 /LastChar 65 /Widths [500] /FontDescriptor 5 0 R >>")
	descriptor := []byte("<< /Type /FontDescriptor /MissingWidth 500 /FontFile2 7 0 R >>")
	stream := append([]byte(fmt.Sprintf("<< /Length %d >>\nstream\n", len(program))), program...)
	stream = append(stream, []byte("\nendstream")...)
	objects := []struct { number int; body []byte }{
		{1, []byte("<< /Type /Catalog /Pages 2 0 R >>")},
		{2, []byte("<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 300] /Resources << /Font << /FSimple 4 0 R >> >> >>")},
		{3, []byte("<< /Type /Page /Parent 2 0 R /Contents 8 0 R >>")},
		{4, fontDict}, {5, descriptor}, {7, stream},
		{8, []byte("<< /Length 27 >>\nstream\nBT /FSimple 12 Tf (A) Tj ET\nendstream")},
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offsets := make([]int, 9)
	for _, object := range objects {
		offsets[object.number] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", object.number)
		out.Write(object.body); out.WriteString("\nendobj\n")
	}
	xref := out.Len()
	out.WriteString("xref\n0 9\n0000000000 65535 f \n")
	for i := 1; i < len(offsets); i++ {
		if offsets[i] == 0 { out.WriteString("0000000000 00000 f \n") } else { fmt.Fprintf(&out, "%010d 00000 n \n", offsets[i]) }
	}
	out.WriteString("trailer\n<< /Size 9 /Root 1 0 R >>\n")
	fmt.Fprintf(&out, "startxref\n%d\n%%%%EOF\n", xref)
	return out.Bytes()
}

func TestDocumentPageSimpleFontLoadsEmbeddedTrueTypeProgram(t *testing.T) {
	data := simpleFontProgramPDF(minimalSimpleFontTrueTypeProgram(), "TrueType")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	resource, err := doc.PageSimpleFont(0, "FSimple", PageSimpleFontOptions{})
	if err != nil { t.Fatal(err) }
	if resource.TrueTypeProgram == nil { t.Fatal("expected embedded TrueType program") }
	if resource.TrueTypeProgram.SFNT.Flavor() != 0x00010000 || resource.TrueTypeProgram.Metrics.Maxp.NumGlyphs != 2 || resource.TrueTypeProgram.Loca.GlyphCount() != 2 {
		t.Fatalf("unexpected embedded TrueType indexes: %+v", resource.TrueTypeProgram)
	}
	if resource.TrueTypeProgram.Metrics.Maxp.MaxZones != 2 {
		t.Fatalf("embedded TrueType maxp maxZones = %d, want 2", resource.TrueTypeProgram.Metrics.Maxp.MaxZones)
	}
}

func TestDocumentPageSimpleFontRejectsInvalidEmbeddedTrueTypeProgram(t *testing.T) {
	data := simpleFontProgramPDF([]byte("not an SFNT"), "TrueType")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	if _, err := doc.PageSimpleFont(0, "FSimple", PageSimpleFontOptions{}); err == nil {
		t.Fatal("expected malformed embedded TrueType program rejection")
	}
}

func TestDocumentPageSimpleFontRejectsFontFile2ForNonTrueType(t *testing.T) {
	data := simpleFontProgramPDF(minimalSimpleFontTrueTypeProgram(), "Type1")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	if _, err := doc.PageSimpleFont(0, "FSimple", PageSimpleFontOptions{}); err == nil {
		t.Fatal("expected FontFile2 subtype validation error")
	}
}


func TestDocumentFormSimpleFontUsesFormResourceScope(t *testing.T) {
	fontObject := []byte("6 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /FormSans /FirstChar 65 /LastChar 65 /Widths [625] >>\nendobj\n")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /Font << /FForm 6 0 R >> >>",
		[]byte("BT /FForm 12 Tf (A) Tj ET"),
		fontObject,
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	form, err := doc.ParsePageFormXObject(0, "Fm1", ContentParseOptions{})
	if err != nil { t.Fatal(err) }
	resource, err := doc.FormSimpleFont(form, "FForm", PageSimpleFontOptions{})
	if err != nil { t.Fatal(err) }
	if resource.BaseFont != "FormSans" || resource.Subtype != "Type1" {
		t.Fatalf("Form font metadata = %+v", resource)
	}
	if got := resource.Widths.Width(65); got != 625 {
		t.Fatalf("Form font width for code 65 = %v, want 625", got)
	}
	if _, err := doc.FormSimpleFont(form, "Missing", PageSimpleFontOptions{}); err == nil {
		t.Fatal("expected missing Form font resource to fail")
	}
}

func TestDocumentFormSimpleFontRejectsForeignFormAndHonorsCancellation(t *testing.T) {
	fontObject := []byte("6 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /FormSans >>\nendobj\n")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /Font << /FForm 6 0 R >> >>",
		[]byte("q Q"),
		fontObject,
	)
	first, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer first.Close()
	form, err := first.ParsePageFormXObject(0, "Fm1", ContentParseOptions{})
	if err != nil { t.Fatal(err) }

	second, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer second.Close()
	if _, err := second.FormSimpleFont(form, "FForm", PageSimpleFontOptions{}); err == nil {
		t.Fatal("expected a Form parsed by another document to be rejected")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := first.FormSimpleFontContext(ctx, form, "FForm", PageSimpleFontOptions{}); err != context.Canceled {
		t.Fatalf("FormSimpleFontContext error = %v, want context.Canceled", err)
	}
}


func TestDocumentFormSimpleFontInheritsCallerResourcesWhenResourcesOmitted(t *testing.T) {
	formPayload := []byte("BT /FPage 12 Tf (A) Tj ET")
	pageContent := []byte("/Fm1 Do")
	fontObject := []byte("<< /Type /Font /Subtype /Type1 /BaseFont /InheritedSans /FirstChar 65 /LastChar 65 /Widths [640] >>")
	objects := [][]byte{
		[]byte("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n"),
		[]byte("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 10 10] /Resources << /Font << /FPage 6 0 R >> /XObject << /Fm1 4 0 R >> >> >>\nendobj\n"),
		[]byte("3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 5 0 R >>\nendobj\n"),
	}
	form := bytes.NewBuffer(nil)
	fmt.Fprintf(form, "4 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Length %d >>\nstream\n", len(formPayload))
	form.Write(formPayload)
	form.WriteString("\nendstream\nendobj\n")
	content := bytes.NewBuffer(nil)
	fmt.Fprintf(content, "5 0 obj\n<< /Length %d >>\nstream\n", len(pageContent))
	content.Write(pageContent)
	content.WriteString("\nendstream\nendobj\n")
	objects = append(objects, form.Bytes(), content.Bytes(), append(append([]byte("6 0 obj\n"), fontObject...), []byte("\nendobj\n")...))

	var data bytes.Buffer
	data.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objects)+1)
	for i, object := range objects { offsets[i+1] = data.Len(); data.Write(object) }
	xrefOffset := data.Len()
	fmt.Fprintf(&data, "xref\n0 %d\n", len(offsets))
	data.WriteString("0000000000 65535 f \n")
	for i := 1; i < len(offsets); i++ { fmt.Fprintf(&data, "%010d 00000 n \n", offsets[i]) }
	fmt.Fprintf(&data, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xrefOffset)

	doc, err := OpenPDF(bytes.NewReader(data.Bytes()), int64(data.Len()), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	formObject, err := doc.ParsePageFormXObject(0, "Fm1", ContentParseOptions{})
	if err != nil { t.Fatal(err) }
	resource, err := doc.FormSimpleFont(formObject, "FPage", PageSimpleFontOptions{})
	if err != nil { t.Fatal(err) }
	if resource.BaseFont != "InheritedSans" || resource.Widths.Width(65) != 640 {
		t.Fatalf("inherited Form font = %+v, want InheritedSans width 640", resource)
	}
}


func TestSimpleFontAPIsRejectNilDocument(t *testing.T) {
	var doc *Document
	form := &FormXObject{}
	if _, err := doc.PageSimpleFont(0, "F1", PageSimpleFontOptions{}); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("PageSimpleFont error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.PageSimpleFontContext(context.Background(), 0, "F1", PageSimpleFontOptions{}); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("PageSimpleFontContext error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.FormSimpleFont(form, "F1", PageSimpleFontOptions{}); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("FormSimpleFont error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.FormSimpleFontContext(context.Background(), form, "F1", PageSimpleFontOptions{}); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("FormSimpleFontContext error = %v, want ErrInvalidInput", err)
	}
}


func TestDocumentCloseRejectsQueuedSimpleFontResolution(t *testing.T) {
	data := simpleFontPagePDF("TrueType", "")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{
		Limits: Limits{MaxConcurrentTasks: 1},
	})
	if err != nil { t.Fatal(err) }

	release, err := doc.Budget().AcquireTask(context.Background())
	if err != nil { t.Fatal(err) }
	fontDone := make(chan error, 1)
	go func() {
		_, resolveErr := doc.PageSimpleFontContext(context.Background(), 0, "FSimple", PageSimpleFontOptions{})
		fontDone <- resolveErr
	}()
	time.Sleep(20 * time.Millisecond)

	closeDone := make(chan error, 1)
	go func() { closeDone <- doc.Close() }()
	select {
	case closeErr := <-closeDone:
		if closeErr != nil { t.Fatalf("Document.Close: %v", closeErr) }
	case <-time.After(time.Second):
		release()
		t.Fatal("Document.Close blocked behind a simple-font task waiting for admission")
	}
	release()
	select {
	case resolveErr := <-fontDone:
		if !IsCode(resolveErr, ErrClosed) {
			t.Fatalf("queued PageSimpleFontContext error = %v, want ErrClosed", resolveErr)
		}
	case <-time.After(time.Second):
		t.Fatal("queued simple-font resolution did not finish after task slot release")
	}
	if got := doc.Budget().ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after close and queued font resolution = %d, want 0", got)
	}
}
