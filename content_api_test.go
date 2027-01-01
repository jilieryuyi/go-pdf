package pdf

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func TestPublicContentValueContextHonorsCancellationDuringNestedConversion(t *testing.T) {
	value := syntax.Array{syntax.Number(1), syntax.Number(2)}
	ctx := &cancelAfterErrContext{Context: context.Background(), remaining: 1}
	if _, err := publicContentValueContext(ctx, value); err != context.Canceled {
		t.Fatalf("publicContentValueContext error = %v, want context.Canceled during nested conversion", err)
	}
}

func TestPublicContentValueTransfersOwnedNameAndStringBytes(t *testing.T) {
	name := syntax.Name([]byte("resource-name"))
	convertedName, err := publicContentValue(name)
	if err != nil {
		t.Fatal(err)
	}
	if convertedName.Kind != ContentName || string(convertedName.Bytes) != string(name) {
		t.Fatalf("converted name = %#v", convertedName)
	}
	if len(name) > 0 && &convertedName.Bytes[0] != &name[0] {
		t.Fatal("name bytes were copied instead of transferring parser-owned storage")
	}

	text := syntax.String([]byte("large text operand"))
	convertedText, err := publicContentValue(text)
	if err != nil {
		t.Fatal(err)
	}
	if convertedText.Kind != ContentString || string(convertedText.Bytes) != string(text) {
		t.Fatalf("converted string = %#v", convertedText)
	}
	if len(text) > 0 && &convertedText.Bytes[0] != &text[0] {
		t.Fatal("string bytes were copied instead of transferring parser-owned storage")
	}
}


func contentAPIPDFForTest(payload []byte) []byte {
	objects := [][]byte{
		[]byte("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n"),
		[]byte("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n"),
		[]byte("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R >>\nendobj\n"),
	}
	var stream bytes.Buffer
	fmt.Fprintf(&stream, "4 0 obj\n<< /Length %d >>\nstream\n", len(payload))
	stream.Write(payload)
	stream.WriteString("\nendstream\nendobj\n")
	objects = append(objects, stream.Bytes())

	var data bytes.Buffer
	data.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objects)+1)
	for i, object := range objects {
		offsets[i+1] = data.Len()
		data.Write(object)
	}
	xrefOffset := data.Len()
	fmt.Fprintf(&data, "xref\n0 %d\n", len(offsets))
	data.WriteString("0000000000 65535 f \n")
	for i := 1; i < len(offsets); i++ {
		fmt.Fprintf(&data, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&data, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xrefOffset)
	return data.Bytes()
}

func TestParsePageContentsClassifiesObjectBudgetExhaustion(t *testing.T) {
	payload := []byte("[1 2] Tj")
	data := contentAPIPDFForTest(payload)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	_, err = doc.ParsePageContents(0, ContentParseOptions{MaxObjects: 2})
	if !IsCode(err, ErrResourceLimit) {
		t.Fatalf("page content object budget error = %v, want ErrResourceLimit", err)
	}
}


func TestParsePageContentsClassifiesOperationBudgetExhaustion(t *testing.T) {
	payload := []byte("q Q")
	data := contentAPIPDFForTest(payload)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	_, err = doc.ParsePageContents(0, ContentParseOptions{MaxOperations: 1})
	if !IsCode(err, ErrResourceLimit) {
		t.Fatalf("page content operation budget error = %v, want ErrResourceLimit", err)
	}
}


func TestParsePageContentsInlineImageEIWhitespaceBoundaries(t *testing.T) {
	separators := []struct {
		name string
		bytes []byte
	}{
		{name: "NUL", bytes: []byte{0x00}},
		{name: "tab", bytes: []byte{'\t'}},
		{name: "LF", bytes: []byte{'\n'}},
		{name: "CR", bytes: []byte{'\r'}},
		{name: "form feed", bytes: []byte{0x0c}},
		{name: "space", bytes: []byte{' '}},
		{name: "CRLF", bytes: []byte{'\r', '\n'}},
	}

	for _, separator := range separators {
		t.Run(separator.name, func(t *testing.T) {
			// The payload's final space is image data. Only the separator
			// immediately before EI may be removed from the retained bytes.
			payload := append([]byte("BI /W 2 ID\nx "), separator.bytes...)
			payload = append(payload, []byte("EI Q")...)
			data := contentAPIPDFForTest(payload)
			doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer doc.Close()

			operations, err := doc.ParsePageContents(0, ContentParseOptions{MaxInlineImageBytes: 2})
			if err != nil {
				t.Fatalf("ParsePageContents() rejected exact-budget inline image: %v", err)
			}
			if len(operations) != 2 || operations[0].Name != "BI" || operations[1].Name != "Q" {
				t.Fatalf("operations = %#v, want BI followed by Q", operations)
			}
			if got, want := operations[0].InlineImageData, []byte("x "); !bytes.Equal(got, want) {
				t.Fatalf("inline image bytes = %v, want %v", got, want)
			}
		})
	}
}
