package pdf

import (
	"bytes"
	"context"
	"fmt"
	"testing"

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
