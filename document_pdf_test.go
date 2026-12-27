package pdf

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func minimalPDFForOpenTest() []byte {
	objects := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 612 792] /CropBox [10 20 600 770] /Rotate 90 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R >>\nendobj\n",
	}
	var data bytes.Buffer
	data.WriteString("%PDF-1.7\n")
	offsets := make([]int, 4)
	for i, object := range objects {
		offsets[i+1] = data.Len()
		data.WriteString(object)
	}
	xrefOffset := data.Len()
	data.WriteString("xref\n0 4\n")
	data.WriteString("0000000000 65535 f \n")
	for i := 1; i <= 3; i++ {
		data.WriteString(fmt.Sprintf("%010d 00000 n \n", offsets[i]))
	}
	data.WriteString("trailer\n<< /Size 4 /Root 1 0 R >>\n")
	data.WriteString(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", xrefOffset))
	return data.Bytes()
}

func TestOpenPDFBuildsCatalogAndInheritedPageGeometry(t *testing.T) {
	data := minimalPDFForOpenTest()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	count, err := doc.PageCount()
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("PageCount = %d, want 1", count)
	}
	page, err := doc.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Index != 0 || page.MediaBox != [4]float64{0, 0, 612, 792} {
		t.Fatalf("MediaBox or index = %#v", page)
	}
	if page.CropBox != [4]float64{10, 20, 600, 770} {
		t.Fatalf("CropBox = %#v", page.CropBox)
	}
	if page.Rotate != 90 {
		t.Fatalf("Rotate = %d, want 90", page.Rotate)
	}
}

func TestOpenPDFFileOwnsAndClosesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample.pdf")
	if err := os.WriteFile(path, minimalPDFForOpenTest(), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := OpenPDFFile(path, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if count, err := doc.PageCount(); err != nil || count != 1 {
		t.Fatalf("PageCount = %d, err = %v", count, err)
	}
	if err := doc.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := doc.PageCount(); !IsCode(err, ErrClosed) {
		t.Fatalf("PageCount after Close error = %v, want ErrClosed", err)
	}
}

func TestPageAccessRequiresParsedDocument(t *testing.T) {
	data := []byte("%PDF-1.7 sample")
	doc, err := Open(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	if _, err := doc.PageCount(); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("PageCount error = %v, want ErrInvalidInput", err)
	}
}
