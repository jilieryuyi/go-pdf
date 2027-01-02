package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func minimalPDFForOpenTest() []byte { return minimalPDFForOpenTestWithUserUnit(0) }

func minimalPDFForOpenTestWithUserUnit(userUnit float64) []byte {
	return minimalPDFForOpenTestWithKidsAndUserUnit("3 0 R", userUnit)
}

func minimalPDFForOpenTestWithKids(kids string) []byte {
	return minimalPDFForOpenTestWithKidsAndUserUnit(kids, 0)
}

func minimalPDFForOpenTestWithKidsAndUserUnit(kids string, userUnit float64) []byte {
	userUnitEntry := ""
	if userUnit != 0 { userUnitEntry = fmt.Sprintf(" /UserUnit %g", userUnit) }
	objects := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		fmt.Sprintf("2 0 obj\n<< /Type /Pages /Kids [%s] /Count 1 /MediaBox [0 0 612 792] /CropBox [10 20 600 770] /Rotate 90 >>\nendobj\n", kids),
		"3 0 obj\n<< /Type /Page /Parent 2 0 R" + userUnitEntry + " >>\nendobj\n",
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

func minimalPDFForNestedPageTreeCountTest(nestedCount string) []byte {
	nestedCountEntry := ""
	if nestedCount != "" {
		nestedCountEntry = " /Count " + nestedCount
	}
	objects := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 612 792] >>\nendobj\n",
		"3 0 obj\n<< /Type /Pages /Parent 2 0 R /Kids [4 0 R]" + nestedCountEntry + " >>\nendobj\n",
		"4 0 obj\n<< /Type /Page /Parent 3 0 R >>\nendobj\n",
	}
	var data bytes.Buffer
	data.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objects)+1)
	for i, object := range objects {
		offsets[i+1] = data.Len()
		data.WriteString(object)
	}
	xrefOffset := data.Len()
	data.WriteString(fmt.Sprintf("xref\n0 %d\n", len(offsets)))
	data.WriteString("0000000000 65535 f \n")
	for i := 1; i < len(offsets); i++ {
		data.WriteString(fmt.Sprintf("%010d 00000 n \n", offsets[i]))
	}
	data.WriteString(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\n", len(offsets)))
	data.WriteString(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", xrefOffset))
	return data.Bytes()
}

func TestDocumentPDFAPIsRejectNilReceiver(t *testing.T) {
	var doc *Document
	ctx := context.Background()

	if _, err := doc.PageCount(); !IsCode(err, ErrInvalidInput) {
		t.Errorf("PageCount error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.Page(0); !IsCode(err, ErrInvalidInput) {
		t.Errorf("Page error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.PageContentStreamInfo(0, 0); !IsCode(err, ErrInvalidInput) {
		t.Errorf("PageContentStreamInfo error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.PageContentStream(0, 0); !IsCode(err, ErrInvalidInput) {
		t.Errorf("PageContentStream error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.DecodePageContentStream(0, 0, 1024); !IsCode(err, ErrInvalidInput) {
		t.Errorf("DecodePageContentStream error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.DecodePageContentStreamContext(ctx, 0, 0, 1024); !IsCode(err, ErrInvalidInput) {
		t.Errorf("DecodePageContentStreamContext error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.DecodePageContents(0, 1024); !IsCode(err, ErrInvalidInput) {
		t.Errorf("DecodePageContents error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.DecodePageContentsContext(ctx, 0, 1024); !IsCode(err, ErrInvalidInput) {
		t.Errorf("DecodePageContentsContext error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.ParsePageContents(0, ContentParseOptions{}); !IsCode(err, ErrInvalidInput) {
		t.Errorf("ParsePageContents error = %v, want ErrInvalidInput", err)
	}
}

func TestOpenPDFRejectsEncryptedTrailer(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{name: "indirect encryption dictionary", value: "4 0 R"},
		{name: "direct encryption dictionary", value: "<< /Filter /Standard >>"},
		{name: "null encryption declaration", value: "null"},
		{name: "invalid boolean encryption declaration", value: "false"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data := bytes.Replace(
				minimalPDFForOpenTest(),
				[]byte("/Root 1 0 R"),
				[]byte("/Root 1 0 R /Encrypt "+test.value),
				1,
			)
			if bytes.Equal(data, minimalPDFForOpenTest()) {
				t.Fatal("test fixture did not add the trailer /Encrypt entry")
			}
			_, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
			if !IsCode(err, ErrUnsupported) {
				t.Fatalf("OpenPDF error = %v, want ErrUnsupported for present /Encrypt entry", err)
			}
		})
	}
}

func TestOpenPDFRejectsEncryptionInheritedFromPreviousRevision(t *testing.T) {
	data := bytes.Replace(
		minimalPDFForOpenTest(),
		[]byte("/Root 1 0 R"),
		[]byte("/Root 1 0 R /Encrypt 4 0 R"),
		1,
	)
	if bytes.Equal(data, minimalPDFForOpenTest()) {
		t.Fatal("test fixture did not add the original trailer /Encrypt entry")
	}

	startXRef := bytes.LastIndex(data, []byte("startxref\n"))
	if startXRef < 0 {
		t.Fatal("original PDF has no startxref")
	}
	var previousXRefOffset uint64
	if _, err := fmt.Sscanf(string(data[startXRef+len("startxref\n"):]), "%d", &previousXRefOffset); err != nil {
		t.Fatalf("parse original startxref: %v", err)
	}

	newXRefOffset := len(data)
	data = append(data, []byte(fmt.Sprintf(
		"xref\n0 1\n0000000000 65535 f \ntrailer\n<< /Size 4 /Prev %d >>\nstartxref\n%d\n%%%%EOF\n",
		previousXRefOffset,
		newXRefOffset,
	))...)

	_, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if !IsCode(err, ErrUnsupported) {
		t.Fatalf("OpenPDF error = %v, want ErrUnsupported for /Encrypt inherited from previous revision", err)
	}
}

func TestOpenPDFUsesRootFromNewestIncrementalRevision(t *testing.T) {
	data := bytes.Replace(
		minimalPDFForOpenTest(),
		[]byte("/Root 1 0 R"),
		[]byte("/Root 99 0 R"),
		1,
	)
	if bytes.Equal(data, minimalPDFForOpenTest()) {
		t.Fatal("test fixture did not replace the original trailer /Root")
	}

	startXRef := bytes.LastIndex(data, []byte("startxref\n"))
	if startXRef < 0 {
		t.Fatal("original PDF has no startxref")
	}
	var previousXRefOffset uint64
	if _, err := fmt.Sscanf(string(data[startXRef+len("startxref\n"):]), "%d", &previousXRefOffset); err != nil {
		t.Fatalf("parse original startxref: %v", err)
	}

	newCatalogOffset := len(data)
	data = append(data, []byte("4 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")...)
	newXRefOffset := len(data)
	data = append(data, []byte(fmt.Sprintf(
		"xref\n4 1\n%010d 00000 n \ntrailer\n<< /Size 5 /Root 4 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n",
		newCatalogOffset,
		previousXRefOffset,
		newXRefOffset,
	))...)

	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatalf("OpenPDF should use the newer valid /Root instead of resolving the superseded reference: %v", err)
	}
	defer doc.Close()

	count, err := doc.PageCount()
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("PageCount = %d, want 1 from the newer catalog", count)
	}
}

func appendHybridOpenTestRevision(data []byte, previousXRefOffset uint64, rootReference string) ([]byte, uint64) {
	classicXRefOffset := len(data)
	placeholderTrailer := fmt.Sprintf(
		"trailer\n<< /Size 5 /Root %s /Prev %d /XRefStm %010d >>\n",
		rootReference,
		previousXRefOffset,
		0,
	)
	classicTable := "xref\n0 1\n0000000000 65535 f \n"
	supplementOffset := classicXRefOffset + len(classicTable) + len(placeholderTrailer)
	trailer := fmt.Sprintf(
		"trailer\n<< /Size 5 /Root %s /Prev %d /XRefStm %010d >>\n",
		rootReference,
		previousXRefOffset,
		supplementOffset,
	)
	data = append(data, []byte(classicTable+trailer)...)

	streamRecords := []byte{
		1,
		byte(supplementOffset >> 24),
		byte(supplementOffset >> 16),
		byte(supplementOffset >> 8),
		byte(supplementOffset),
		0,
		0,
	}
	stream := fmt.Sprintf(
		"4 0 obj\n<< /Type /XRef /Size 5 /W [1 4 2] /Index [4 1] /Length %d >>\nstream\n",
		len(streamRecords),
	)
	data = append(data, []byte(stream)...)
	data = append(data, streamRecords...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	return data, uint64(classicXRefOffset)
}


func appendHybridOpenTestCompressedCatalogRevision(data []byte, previousXRefOffset uint64) []byte {
	objectStreamMembers := []byte("1 0 << /Type /Catalog /Pages 2 0 R >>")
	objectStreamHeader := []byte("1 0 ")
	objectStreamOffset := len(data)
	objectStream := fmt.Sprintf(
		"6 0 obj\n<< /Type /ObjStm /N 1 /First %d /Length %d >>\nstream\n",
		len(objectStreamHeader),
		len(objectStreamMembers),
	)
	data = append(data, []byte(objectStream)...)
	data = append(data, objectStreamMembers...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	classicXRefOffset := len(data)
	classicTable := "xref\n0 1\n0000000000 65535 f \n"
	placeholderTrailer := fmt.Sprintf(
		"trailer\n<< /Size 7 /Root 1 0 R /Prev %d /XRefStm %010d >>\n",
		previousXRefOffset,
		0,
	)
	supplementOffset := classicXRefOffset + len(classicTable) + len(placeholderTrailer)
	trailer := fmt.Sprintf(
		"trailer\n<< /Size 7 /Root 1 0 R /Prev %d /XRefStm %010d >>\n",
		previousXRefOffset,
		supplementOffset,
	)
	data = append(data, []byte(classicTable+trailer)...)

	records := []byte{
		2, 0, 0, 0, 6, 0, 0, // object 1: compressed Catalog in object stream 6, member 0
		1, byte(supplementOffset >> 24), byte(supplementOffset >> 16), byte(supplementOffset >> 8), byte(supplementOffset), 0, 0, // object 4: XRef stream
		1, byte(objectStreamOffset >> 24), byte(objectStreamOffset >> 16), byte(objectStreamOffset >> 8), byte(objectStreamOffset), 0, 0, // object 6: object stream
	}
	stream := fmt.Sprintf(
		"4 0 obj\n<< /Type /XRef /Size 7 /W [1 4 2] /Index [1 1 4 1 6 1] /Length %d >>\nstream\n",
		len(records),
	)
	data = append(data, []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", classicXRefOffset))...)
	return data
}


func appendHybridOpenTestCompressedPagesRevision(data []byte, previousXRefOffset uint64) []byte {
	objectStreamMembers := []byte("2 0 << /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 612 792] /CropBox [10 20 600 770] /Rotate 90 >>")
	objectStreamHeader := []byte("2 0 ")
	objectStreamOffset := len(data)
	objectStream := fmt.Sprintf(
		"6 0 obj\n<< /Type /ObjStm /N 1 /First %d /Length %d >>\nstream\n",
		len(objectStreamHeader),
		len(objectStreamMembers),
	)
	data = append(data, []byte(objectStream)...)
	data = append(data, objectStreamMembers...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	classicXRefOffset := len(data)
	classicTable := "xref\n0 1\n0000000000 65535 f \n"
	placeholderTrailer := fmt.Sprintf(
		"trailer\n<< /Size 7 /Root 1 0 R /Prev %d /XRefStm %010d >>\n",
		previousXRefOffset,
		0,
	)
	supplementOffset := classicXRefOffset + len(classicTable) + len(placeholderTrailer)
	trailer := fmt.Sprintf(
		"trailer\n<< /Size 7 /Root 1 0 R /Prev %d /XRefStm %010d >>\n",
		previousXRefOffset,
		supplementOffset,
	)
	data = append(data, []byte(classicTable+trailer)...)

	records := []byte{
		2, 0, 0, 0, 6, 0, 0, // object 2: compressed Pages node in object stream 6, member 0
		1, byte(supplementOffset >> 24), byte(supplementOffset >> 16), byte(supplementOffset >> 8), byte(supplementOffset), 0, 0, // object 4: XRef stream
		1, byte(objectStreamOffset >> 24), byte(objectStreamOffset >> 16), byte(objectStreamOffset >> 8), byte(objectStreamOffset), 0, 0, // object 6: object stream
	}
	stream := fmt.Sprintf(
		"4 0 obj\n<< /Type /XRef /Size 7 /W [1 4 2] /Index [2 1 4 1 6 1] /Length %d >>\nstream\n",
		len(records),
	)
	data = append(data, []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", classicXRefOffset))...)
	return data
}



func appendHybridOpenTestCompressedPageLeafRevision(data []byte, previousXRefOffset uint64) []byte {
	pagesMember := []byte("<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 612 792] /CropBox [10 20 600 770] /Rotate 90 >>")
	pageMember := []byte("<< /Type /Page /Parent 2 0 R >>")
	objectStreamHeader := []byte(fmt.Sprintf("2 0 3 %d ", len(pagesMember)+1))
	objectStreamMembers := make([]byte, 0, len(pagesMember)+1+len(pageMember))
	objectStreamMembers = append(objectStreamMembers, pagesMember...)
	objectStreamMembers = append(objectStreamMembers, ' ')
	objectStreamMembers = append(objectStreamMembers, pageMember...)

	objectStreamOffset := len(data)
	objectStream := fmt.Sprintf(
		"6 0 obj\n<< /Type /ObjStm /N 2 /First %d /Length %d >>\nstream\n",
		len(objectStreamHeader),
		len(objectStreamHeader)+len(objectStreamMembers),
	)
	data = append(data, []byte(objectStream)...)
	data = append(data, objectStreamHeader...)
	data = append(data, objectStreamMembers...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	classicXRefOffset := len(data)
	classicTable := "xref\n0 1\n0000000000 65535 f \n"
	placeholderTrailer := fmt.Sprintf(
		"trailer\n<< /Size 7 /Root 1 0 R /Prev %d /XRefStm %010d >>\n",
		previousXRefOffset,
		0,
	)
	supplementOffset := classicXRefOffset + len(classicTable) + len(placeholderTrailer)
	trailer := fmt.Sprintf(
		"trailer\n<< /Size 7 /Root 1 0 R /Prev %d /XRefStm %010d >>\n",
		previousXRefOffset,
		supplementOffset,
	)
	data = append(data, []byte(classicTable+trailer)...)

	records := []byte{
		2, 0, 0, 0, 6, 0, 0, // object 2: compressed Pages node, member index 0
		2, 0, 0, 0, 6, 0, 1, // object 3: compressed Page leaf, member index 1
		1, byte(supplementOffset >> 24), byte(supplementOffset >> 16), byte(supplementOffset >> 8), byte(supplementOffset), 0, 0, // object 4: XRef stream
		1, byte(objectStreamOffset >> 24), byte(objectStreamOffset >> 16), byte(objectStreamOffset >> 8), byte(objectStreamOffset), 0, 0, // object 6: object stream
	}
	stream := fmt.Sprintf(
		"4 0 obj\n<< /Type /XRef /Size 7 /W [1 4 2] /Index [2 2 4 1 6 1] /Length %d >>\nstream\n",
		len(records),
	)
	data = append(data, []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", classicXRefOffset))...)
	return data
}

func TestOpenPDFResolvesCompressedPageTreeAndLeafFromHybridXRefRevision(t *testing.T) {
	data := minimalPDFForOpenTest()
	startXRef := bytes.LastIndex(data, []byte("startxref\n"))
	if startXRef < 0 {
		t.Fatal("original PDF has no startxref")
	}
	var previousXRefOffset uint64
	if _, err := fmt.Sscanf(string(data[startXRef+len("startxref\n"):]), "%d", &previousXRefOffset); err != nil {
		t.Fatalf("parse original startxref: %v", err)
	}

	data = appendHybridOpenTestCompressedPageLeafRevision(data, previousXRefOffset)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatalf("OpenPDF should resolve compressed Pages and Page objects supplied by the hybrid revision: %v", err)
	}
	defer doc.Close()

	count, err := doc.PageCount()
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("PageCount = %d, want 1 from the compressed page tree", count)
	}
	page, err := doc.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	if page.MediaBox != [4]float64{0, 0, 612, 792} {
		t.Fatalf("MediaBox = %#v, want geometry inherited from compressed Pages node", page.MediaBox)
	}
	if page.CropBox != [4]float64{10, 20, 600, 770} {
		t.Fatalf("CropBox = %#v, want geometry inherited from compressed Pages node", page.CropBox)
	}
	if page.Rotate != 90 {
		t.Fatalf("Rotate = %d, want 90 inherited from compressed Pages node", page.Rotate)
	}
}

func TestOpenPDFResolvesCompressedPagesFromHybridXRefRevision(t *testing.T) {
	data := minimalPDFForOpenTest()
	startXRef := bytes.LastIndex(data, []byte("startxref\n"))
	if startXRef < 0 {
		t.Fatal("original PDF has no startxref")
	}
	var previousXRefOffset uint64
	if _, err := fmt.Sscanf(string(data[startXRef+len("startxref\n"):]), "%d", &previousXRefOffset); err != nil {
		t.Fatalf("parse original startxref: %v", err)
	}

	data = appendHybridOpenTestCompressedPagesRevision(data, previousXRefOffset)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatalf("OpenPDF should resolve the compressed Pages node supplied by the hybrid revision: %v", err)
	}
	defer doc.Close()

	count, err := doc.PageCount()
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("PageCount = %d, want 1 from the compressed Pages node", count)
	}
	page, err := doc.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	if page.MediaBox != [4]float64{0, 0, 612, 792} {
		t.Fatalf("MediaBox = %#v, want geometry from compressed Pages node", page.MediaBox)
	}
	if page.CropBox != [4]float64{10, 20, 600, 770} {
		t.Fatalf("CropBox = %#v, want inherited geometry from compressed Pages node", page.CropBox)
	}
	if page.Rotate != 90 {
		t.Fatalf("Rotate = %d, want 90 from compressed Pages node", page.Rotate)
	}
}

func TestOpenPDFResolvesCompressedCatalogFromHybridXRefRevision(t *testing.T) {
	data := minimalPDFForOpenTest()
	startXRef := bytes.LastIndex(data, []byte("startxref\n"))
	if startXRef < 0 {
		t.Fatal("original PDF has no startxref")
	}
	var previousXRefOffset uint64
	if _, err := fmt.Sscanf(string(data[startXRef+len("startxref\n"):]), "%d", &previousXRefOffset); err != nil {
		t.Fatalf("parse original startxref: %v", err)
	}

	data = appendHybridOpenTestCompressedCatalogRevision(data, previousXRefOffset)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatalf("OpenPDF should resolve the compressed Catalog supplied by the hybrid revision: %v", err)
	}
	defer doc.Close()

	count, err := doc.PageCount()
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("PageCount = %d, want 1 from the compressed Catalog", count)
	}
}

func TestOpenPDFUsesNewestRootAcrossHybridIncrementalRevision(t *testing.T) {
	data := bytes.Replace(
		minimalPDFForOpenTest(),
		[]byte("/Root 1 0 R"),
		[]byte("/Root 99 0 R"),
		1,
	)
	startXRef := bytes.LastIndex(data, []byte("startxref\n"))
	if startXRef < 0 {
		t.Fatal("original PDF has no startxref")
	}
	var originalXRefOffset uint64
	if _, err := fmt.Sscanf(string(data[startXRef+len("startxref\n"):]), "%d", &originalXRefOffset); err != nil {
		t.Fatalf("parse original startxref: %v", err)
	}

	data, hybridXRefOffset := appendHybridOpenTestRevision(data, originalXRefOffset, "98 0 R")
	newCatalogOffset := len(data)
	data = append(data, []byte("5 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")...)
	newestXRefOffset := len(data)
	data = append(data, []byte(fmt.Sprintf(
		"xref\n5 1\n%010d 00000 n \ntrailer\n<< /Size 6 /Root 5 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n",
		newCatalogOffset,
		hybridXRefOffset,
		newestXRefOffset,
	))...)

	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatalf("OpenPDF should use the newest /Root across a hybrid intermediate revision: %v", err)
	}
	defer doc.Close()
	count, err := doc.PageCount()
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("PageCount = %d, want 1 from newest catalog", count)
	}
}

func TestOpenPDFRejectsEncryptionInheritedAcrossHybridIncrementalRevision(t *testing.T) {
	data := bytes.Replace(
		minimalPDFForOpenTest(),
		[]byte("/Root 1 0 R"),
		[]byte("/Root 1 0 R /Encrypt 4 0 R"),
		1,
	)
	startXRef := bytes.LastIndex(data, []byte("startxref\n"))
	if startXRef < 0 {
		t.Fatal("original PDF has no startxref")
	}
	var originalXRefOffset uint64
	if _, err := fmt.Sscanf(string(data[startXRef+len("startxref\n"):]), "%d", &originalXRefOffset); err != nil {
		t.Fatalf("parse original startxref: %v", err)
	}

	data, hybridXRefOffset := appendHybridOpenTestRevision(data, originalXRefOffset, "1 0 R")
	newestXRefOffset := len(data)
	data = append(data, []byte(fmt.Sprintf(
		"xref\n0 1\n0000000000 65535 f \ntrailer\n<< /Size 5 /Prev %d >>\nstartxref\n%d\n%%%%EOF\n",
		hybridXRefOffset,
		newestXRefOffset,
	))...)

	_, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if !IsCode(err, ErrUnsupported) {
		t.Fatalf("OpenPDF error = %v, want ErrUnsupported for /Encrypt inherited across hybrid incremental revision", err)
	}
}

func TestOpenPDFRejectsDirectTrailerRoot(t *testing.T) {
	data := bytes.Replace(
		minimalPDFForOpenTest(),
		[]byte("/Root 1 0 R"),
		[]byte("/Root << /Type /Catalog /Pages 2 0 R >>"),
		1,
	)
	if bytes.Equal(data, minimalPDFForOpenTest()) {
		t.Fatal("test fixture did not replace the trailer /Root reference")
	}
	_, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if !IsCode(err, ErrMalformedPDF) {
		t.Fatalf("OpenPDF error = %v, want ErrMalformedPDF for direct trailer /Root", err)
	}
}

func TestOpenPDFRejectsDirectCatalogPagesRoot(t *testing.T) {
	data := bytes.Replace(
		minimalPDFForOpenTest(),
		[]byte("/Pages 2 0 R"),
		[]byte("/Pages << /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 612 792] /CropBox [10 20 600 770] /Rotate 90 >>"),
		1,
	)
	if bytes.Equal(data, minimalPDFForOpenTest()) {
		t.Fatal("test fixture did not replace the Catalog /Pages reference")
	}
	_, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if !IsCode(err, ErrMalformedPDF) {
		t.Fatalf("OpenPDF error = %v, want ErrMalformedPDF for direct Catalog /Pages", err)
	}
}

func TestOpenPDFRejectsPageLeafAsCatalogPagesRoot(t *testing.T) {
	data := bytes.Replace(
		minimalPDFForOpenTest(),
		[]byte("/Pages 2 0 R"),
		[]byte("/Pages 3 0 R"),
		1,
	)
	data = bytes.Replace(
		data,
		[]byte("3 0 obj\n<< /Type /Page /Parent 2 0 R >>"),
		[]byte("3 0 obj\n<< /Type /Page >>"),
		1,
	)
	if bytes.Contains(data, []byte("/Pages 2 0 R")) || !bytes.Contains(data, []byte("/Pages 3 0 R")) {
		t.Fatal("test fixture did not point Catalog /Pages at the standalone Page leaf")
	}
	_, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{Mode: StrictMode})
	if !IsCode(err, ErrMalformedPDF) {
		t.Fatalf("OpenPDF error = %v, want ErrMalformedPDF for /Type /Page used as the page-tree root", err)
	}
}

func TestOpenPDFRejectsDirectPageTreeKidsEntryInStrictMode(t *testing.T) {
	data := minimalPDFForOpenTestWithKids("<< /Type /Page /Parent 2 0 R >>")
	if !bytes.Contains(data, []byte("/Kids [<< /Type /Page /Parent 2 0 R >>]")) || bytes.Contains(data, []byte("/Kids [3 0 R]")) {
		t.Fatal("test fixture does not contain the intended direct /Kids entry")
	}
	if _, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{Mode: StrictMode}); !IsCode(err, ErrMalformedPDF) {
		t.Fatalf("strict OpenPDF error = %v, want ErrMalformedPDF for a direct /Kids entry", err)
	}
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{Mode: CompatibilityMode})
	if err != nil {
		t.Fatalf("compatibility OpenPDF: %v", err)
	}
	if err := doc.Close(); err != nil {
		t.Fatalf("compatibility document Close: %v", err)
	}
}

func TestOpenPDFRejectsDuplicateAndCyclicPageTreeReferences(t *testing.T) {
	tests := []struct {
		name string
		kids string
	}{
		{name: "duplicate child reference", kids: "3 0 R 3 0 R"},
		{name: "cycle to containing Pages node", kids: "2 0 R"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := minimalPDFForOpenTestWithKids(tt.kids)
			for _, mode := range []ParseMode{StrictMode, CompatibilityMode} {
				t.Run(fmt.Sprintf("mode_%d", mode), func(t *testing.T) {
					_, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{Mode: mode})
					if !IsCode(err, ErrMalformedPDF) {
						t.Fatalf("OpenPDF mode %v error = %v, want ErrMalformedPDF", mode, err)
					}
				})
			}
		})
	}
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
	if doc.pdfState != nil {
		t.Fatal("Document.Close retained parsed PDF state")
	}
	if doc.source != nil || doc.closer != nil {
		t.Fatal("Document.Close retained source or closer references")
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


func TestOpenPDFInheritsResourcesAndReadsEncodedPageContents(t *testing.T) {
	objects := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 300] /Resources << /Font << /F1 5 0 R >> /XObject << /Im1 6 0 R >> >> >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents [4 0 R 7 0 R] >>\nendobj\n",
		"4 0 obj\n<< /Length 7 /Filter /ASCIIHexDecode >>\nstream\n712051>\nendstream\nendobj\n",
		"5 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n",
		"6 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << >> /Length 0 >>\nstream\n\nendstream\nendobj\n",
		"7 0 obj\n<< /Length 173 /Filter /ASCIIHexDecode >>\nstream\n71203220772031204A2032206A2035204D205B33203220315D20312064202F52656C6174697665436F6C6F72696D657472696320726920323520692074727565205341203120302030203120313020323020636D2051>\nendstream\nendobj\n",
	}
	var data bytes.Buffer
	data.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objects)+1)
	for i, object := range objects {
		offsets[i+1] = data.Len()
		data.WriteString(object)
	}
	xrefOffset := data.Len()
	data.WriteString(fmt.Sprintf("xref\n0 %d\n", len(offsets)))
	data.WriteString("0000000000 65535 f \n")
	for i := 1; i < len(offsets); i++ {
		data.WriteString(fmt.Sprintf("%010d 00000 n \n", offsets[i]))
	}
	data.WriteString(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\n", len(offsets)))
	data.WriteString(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", xrefOffset))

	doc, err := OpenPDF(bytes.NewReader(data.Bytes()), int64(data.Len()), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	page, err := doc.Page(0)
	if err != nil { t.Fatal(err) }
	if page.ContentStreamCount != 2 { t.Fatalf("ContentStreamCount = %d, want 2", page.ContentStreamCount) }
	if len(page.ResourceNames.Fonts) != 1 || page.ResourceNames.Fonts[0] != "F1" {
		t.Fatalf("inherited fonts = %#v", page.ResourceNames.Fonts)
	}
	if len(page.ResourceNames.XObjects) != 1 || page.ResourceNames.XObjects[0] != "Im1" {
		t.Fatalf("inherited XObjects = %#v", page.ResourceNames.XObjects)
	}
	page.ResourceNames.Fonts[0] = "mutated"
	again, err := doc.Page(0)
	if err != nil { t.Fatal(err) }
	if again.ResourceNames.Fonts[0] != "F1" { t.Fatal("Page returned mutable internal resource metadata") }

	info, err := doc.PageContentStreamInfo(0, 0)
	if err != nil { t.Fatal(err) }
	if info.Length != 7 || len(info.Filters) != 1 || info.Filters[0] != "ASCIIHexDecode" {
		t.Fatalf("content stream info = %#v", info)
	}
	raw, err := doc.PageContentStream(0, 0)
	if err != nil { t.Fatal(err) }
	if string(raw) != "712051>" { t.Fatalf("encoded content = %q, want %q", raw, "712051>") }
	raw[0] = 'x'
	againRaw, err := doc.PageContentStream(0, 0)
	if err != nil { t.Fatal(err) }
	if string(againRaw) != "712051>" { t.Fatal("PageContentStream returned aliased stream storage") }
	decoded, err := doc.DecodePageContentStream(0, 0, 64)
	if err != nil { t.Fatal(err) }
	if string(decoded) != "q Q" { t.Fatalf("decoded content = %q, want %q", decoded, "q Q") }
	// Intermediate filter buffers participate in the shared Document budget,
	// and budget exhaustion must not be reclassified as malformed PDF data.
	originalDecodedLimit := doc.budget.limits.MaxDecodedBytes
	doc.budget.limits.MaxDecodedBytes = 1
	if _, err := doc.DecodePageContentStream(0, 0, 64); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("content decode budget error = %v, want ErrResourceLimit", err)
	}
	doc.budget.limits.MaxDecodedBytes = originalDecodedLimit
	// The two decoded streams plus the separator exceed 64 bytes. This is
	// deliberately an aggregate page budget, not a per-stream budget.
	allDecoded, err := doc.DecodePageContents(0, 256)
	if err != nil { t.Fatal(err) }
	if string(allDecoded) != "q Q\nq 2 w 1 J 2 j 5 M [3 2 1] 1 d /RelativeColorimetric ri 25 i true SA 1 0 0 1 10 20 cm Q" { t.Fatalf("decoded page contents = %q", allDecoded) }
	if _, err := doc.DecodePageContents(0, 3); err == nil { t.Fatal("expected page decoded-byte budget error") }
	operations, err := doc.ParsePageContents(0, ContentParseOptions{MaxDecodedBytes: 256})
	if err != nil { t.Fatal(err) }
	if len(operations) != 13 || operations[0].Name != "q" || operations[1].Name != "Q" || operations[2].Name != "q" || operations[11].Name != "cm" || operations[12].Name != "Q" {
		t.Fatalf("parsed page operations = %#v", operations)
	}
	// Both page content streams are decoded by this operation; the combined
	// decoded payload is larger than the single-stream 64-byte allowance above.
	events, err := doc.TracePageGraphicsState(0, ContentParseOptions{MaxDecodedBytes: 256})
	if err != nil { t.Fatal(err) }
	if len(events) != 13 || events[0].Operator != "q" || events[0].StackDepth != 1 || events[1].Operator != "Q" || events[1].StackDepth != 0 || events[2].Operator != "q" || events[2].StackDepth != 1 || events[11].Operator != "cm" || events[11].StackDepth != 1 || events[12].Operator != "Q" || events[12].StackDepth != 0 {
		t.Fatalf("graphics-state trace = %#v", events)
	}
	if events[0].CTM != events[1].CTM || events[1].CTM != (geometry.Identity()) {
		t.Fatalf("q/Q did not restore the identity CTM: %#v", events)
	}
	if events[11].CTM.E != 10 || events[11].CTM.F != 20 {
		t.Fatalf("cm did not concatenate translation matrix: %#v", events[11].CTM)
	}
	if events[12].CTM != (geometry.Identity()) {
		t.Fatalf("Q did not restore the saved CTM: %#v", events[12].CTM)
	}
	if events[12].LineWidth != 1 || events[12].LineCap != 0 || events[12].LineJoin != 0 || events[12].MiterLimit != 10 || events[12].RenderingIntent != "RelativeColorimetric" || events[12].Flatness != 1 {
		t.Fatalf("Q did not restore the default graphics state: %#v", events[12])
	}
	state := events[10]
	if state.LineWidth != 2 || state.LineCap != 1 || state.LineJoin != 2 || state.MiterLimit != 5 {
		t.Fatalf("line state was not interpreted: %#v", state)
	}
	if len(state.DashPattern) != 3 || state.DashPattern[0] != 3 || state.DashPattern[1] != 2 || state.DashPattern[2] != 1 || state.DashPhase != 1 {
		t.Fatalf("dash pattern was not interpreted: %#v", state)
	}
	if state.RenderingIntent != "RelativeColorimetric" || state.Flatness != 25 || !state.StrokeAdjustment {
		t.Fatalf("rendering state was not interpreted: %#v", state)
	}
	if _, err := doc.TracePageGraphicsState(0, ContentParseOptions{MaxDecodedBytes: 256, MaxGraphicsStateDepth: -1}); err == nil {
		t.Fatal("expected negative graphics-state depth error")
	}
	if _, err := doc.ParsePageContents(0, ContentParseOptions{MaxDecodedBytes: 2}); err == nil {
		t.Fatal("expected ParsePageContents decoded-byte budget error")
	}
	if _, err := doc.ParsePageContents(0, ContentParseOptions{MaxDecodedBytes: -1}); err == nil {
		t.Fatal("expected negative decoded-byte budget error")
	}
	if _, err := doc.ParsePageContents(0, ContentParseOptions{MaxDepth: -1}); err == nil {
		t.Fatal("expected negative parser depth limit error")
	}
}

func TestContentFiltersParsesDecodeParameters(t *testing.T) {
	filters, err := contentFilters(nil,
		syntax.Array{syntax.Name("ASCII85Decode"), syntax.Name("LZWDecode")},
		syntax.Array{syntax.Null{}, syntax.Dictionary{
			"Predictor": syntax.Number(15),
			"Colors": syntax.Number(3),
			"Columns": syntax.Number(64),
			"BitsPerComponent": syntax.Number(8),
			"EarlyChange": syntax.Number(0),
		}},
	)
	if err != nil { t.Fatal(err) }
	if len(filters) != 2 { t.Fatalf("got %d filters, want 2", len(filters)) }
	if filters[0].Name != "ASCII85Decode" { t.Fatalf("first filter = %#v", filters[0]) }
	if filters[1].Name != "LZWDecode" || filters[1].Predictor != 15 || filters[1].Colors != 3 || filters[1].Columns != 64 || filters[1].BitsPerComponent != 8 {
		t.Fatalf("second filter = %#v", filters[1])
	}
	if filters[1].EarlyChange == nil || *filters[1].EarlyChange != 0 {
		t.Fatalf("LZW EarlyChange parameter = %#v, want 0", filters[1].EarlyChange)
	}
}

func TestContentFiltersRejectInvalidLZWEarlyChange(t *testing.T) {
	_, err := contentFilters(nil, syntax.Name("LZWDecode"), syntax.Dictionary{
		"EarlyChange": syntax.Number(2),
	})
	if err == nil { t.Fatal("expected invalid LZW EarlyChange to be rejected") }
}

func TestContentFiltersRejectMismatchedDecodeParameters(t *testing.T) {
	_, err := contentFilters(nil,
		syntax.Array{syntax.Name("FlateDecode"), syntax.Name("ASCII85Decode")},
		syntax.Dictionary{"Predictor": syntax.Number(1)},
	)
	if err == nil { t.Fatal("expected DecodeParms mismatch error") }
}


func TestContentFiltersRejectsEmptyDecodeParmsArray(t *testing.T) {
	_, err := contentFilters(nil, syntax.Name("FlateDecode"), syntax.Array{})
	if err == nil {
		t.Fatal("expected empty DecodeParms array to mismatch one Filter")
	}
}

func TestContentFiltersRejectsDecodeParmsWithoutFilter(t *testing.T) {
	_, err := contentFilters(nil, nil, syntax.Dictionary{"Predictor": syntax.Number(1)})
	if err == nil {
		t.Fatal("expected non-null DecodeParms without Filter to be rejected")
	}
	if _, err := contentFilters(nil, nil, syntax.Null{}); err != nil {
		t.Fatalf("null DecodeParms without Filter should be accepted: %v", err)
	}
}


func TestContentFiltersResolvesIndirectFilterAndDecodeParmsEntries(t *testing.T) {
	data := []byte("7 0 obj /FlateDecode endobj\n8 0 obj << /Predictor 1 >> endobj\n")
	offset7 := bytes.Index(data, []byte("7 0 obj"))
	offset8 := bytes.Index(data, []byte("8 0 obj"))
	resolver, err := syntax.NewObjectResolver(bytes.NewReader(data), int64(len(data)), syntax.XRefTable{
		Entries: map[uint32]syntax.XRefEntry{
			7: {Kind: syntax.XRefInUse, Offset: uint64(offset7)},
			8: {Kind: syntax.XRefInUse, Offset: uint64(offset8)},
		},
	}, syntax.ResolverOptions{})
	if err != nil { t.Fatal(err) }
	defer resolver.Close()

	filters, err := contentFilters(resolver,
		syntax.Array{syntax.Reference{ObjectNumber: 7}},
		syntax.Array{syntax.Reference{ObjectNumber: 8}},
	)
	if err != nil { t.Fatal(err) }
	if len(filters) != 1 || filters[0].Name != "FlateDecode" || filters[0].Predictor != 1 {
		t.Fatalf("resolved filters = %#v, want FlateDecode with Predictor 1", filters)
	}
}

func TestResolvePDFValueRejectsReferenceWithoutResolver(t *testing.T) {
	_, err := resolvePDFValue(nil, syntax.Reference{ObjectNumber: 7})
	if err == nil {
		t.Fatal("expected missing object resolver to return an error")
	}
}

func TestContentFiltersResolvesNestedIndirectReferences(t *testing.T) {
	data := []byte("7 0 obj 9 0 R endobj\n9 0 obj /FlateDecode endobj\n8 0 obj << /Predictor 10 0 R >> endobj\n10 0 obj 15 endobj\n")
	offsets := map[uint32]uint64{}
	for _, number := range []uint32{7, 8, 9, 10} {
		needle := []byte(fmt.Sprintf("%d 0 obj", number))
		offsets[number] = uint64(bytes.Index(data, needle))
	}
	entries := make(map[uint32]syntax.XRefEntry, len(offsets))
	for number, offset := range offsets {
		entries[number] = syntax.XRefEntry{Kind: syntax.XRefInUse, Offset: offset}
	}
	resolver, err := syntax.NewObjectResolver(bytes.NewReader(data), int64(len(data)), syntax.XRefTable{Entries: entries}, syntax.ResolverOptions{})
	if err != nil { t.Fatal(err) }
	defer resolver.Close()

	filters, err := contentFilters(resolver,
		syntax.Array{syntax.Reference{ObjectNumber: 7}},
		syntax.Array{syntax.Reference{ObjectNumber: 8}},
	)
	if err != nil { t.Fatal(err) }
	if len(filters) != 1 || filters[0].Name != "FlateDecode" || filters[0].Predictor != 15 {
		t.Fatalf("resolved filters = %#v, want FlateDecode with indirect Predictor 15", filters)
	}
}

func TestResolvePDFValueRejectsIndirectReferenceCycle(t *testing.T) {
	data := []byte("7 0 obj 8 0 R endobj\n8 0 obj 7 0 R endobj\n")
	offset7 := bytes.Index(data, []byte("7 0 obj"))
	offset8 := bytes.Index(data, []byte("8 0 obj"))
	resolver, err := syntax.NewObjectResolver(bytes.NewReader(data), int64(len(data)), syntax.XRefTable{
		Entries: map[uint32]syntax.XRefEntry{
			7: {Kind: syntax.XRefInUse, Offset: uint64(offset7)},
			8: {Kind: syntax.XRefInUse, Offset: uint64(offset8)},
		},
	}, syntax.ResolverOptions{})
	if err != nil { t.Fatal(err) }
	defer resolver.Close()
	_, err = resolvePDFValue(resolver, syntax.Reference{ObjectNumber: 7})
	if err == nil { t.Fatal("expected cyclic indirect reference to be rejected") }
}


func TestResolvePDFValueAcceptsReferenceDepthLimit(t *testing.T) {
	var data bytes.Buffer
	entries := make(map[uint32]syntax.XRefEntry, maxPDFValueReferenceDepth)
	for number := uint32(1); number < maxPDFValueReferenceDepth; number++ {
		offset := data.Len()
		entries[number] = syntax.XRefEntry{Kind: syntax.XRefInUse, Offset: uint64(offset)}
		fmt.Fprintf(&data, "%d 0 obj %d 0 R endobj\n", number, number+1)
	}
	offset := data.Len()
	entries[maxPDFValueReferenceDepth] = syntax.XRefEntry{Kind: syntax.XRefInUse, Offset: uint64(offset)}
	fmt.Fprintf(&data, "%d 0 obj /FlateDecode endobj\n", maxPDFValueReferenceDepth)

	resolver, err := syntax.NewObjectResolver(bytes.NewReader(data.Bytes()), int64(data.Len()), syntax.XRefTable{Entries: entries}, syntax.ResolverOptions{})
	if err != nil { t.Fatal(err) }
	defer resolver.Close()
	value, err := resolvePDFValue(resolver, syntax.Reference{ObjectNumber: 1})
	if err != nil { t.Fatalf("resolve chain at depth limit %d: %v", maxPDFValueReferenceDepth, err) }
	if name, ok := value.(syntax.Name); !ok || string(name) != "FlateDecode" {
		t.Fatalf("resolved value = %#v, want /FlateDecode", value)
	}
}

func TestResolvePDFValueEnforcesReferenceDepthLimit(t *testing.T) {
	var data bytes.Buffer
	entries := make(map[uint32]syntax.XRefEntry, maxPDFValueReferenceDepth+2)
	for number := uint32(1); number <= maxPDFValueReferenceDepth+1; number++ {
		offset := data.Len()
		entries[number] = syntax.XRefEntry{Kind: syntax.XRefInUse, Offset: uint64(offset)}
		fmt.Fprintf(&data, "%d 0 obj %d 0 R endobj\n", number, number+1)
	}
	offset := data.Len()
	entries[maxPDFValueReferenceDepth+2] = syntax.XRefEntry{Kind: syntax.XRefInUse, Offset: uint64(offset)}
	fmt.Fprintf(&data, "%d 0 obj /FlateDecode endobj\n", maxPDFValueReferenceDepth+2)

	resolver, err := syntax.NewObjectResolver(bytes.NewReader(data.Bytes()), int64(data.Len()), syntax.XRefTable{Entries: entries}, syntax.ResolverOptions{})
	if err != nil { t.Fatal(err) }
	defer resolver.Close()
	_, err = resolvePDFValue(resolver, syntax.Reference{ObjectNumber: 1})
	if err == nil { t.Fatalf("expected reference chain deeper than %d to be rejected", maxPDFValueReferenceDepth) }
	want := fmt.Sprintf("indirect reference depth exceeds limit %d", maxPDFValueReferenceDepth)
	if err.Error() != want { t.Fatalf("reference depth error = %v, want %q", err, want) }
}



func TestOpenPDFUsesCompatibleDecodedObjectStreamBudgets(t *testing.T) {
	data := minimalPDFForOpenTest()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatalf("OpenPDF with default limits: %v", err) }
	defer doc.Close()
	if doc.pdfState == nil || doc.pdfState.objects == nil { t.Fatal("OpenPDF did not initialize its object resolver") }
}


func TestAppendWithinDecodedBudgetBoundsCapacity(t *testing.T) {
	out, err := appendWithinDecodedBudget(nil, []byte("123456789"), 10)
	if err != nil { t.Fatal(err) }
	if string(out) != "123456789" { t.Fatalf("output = %q", out) }
	if cap(out) > 10 { t.Fatalf("capacity = %d, exceeds budget 10", cap(out)) }
	out, err = appendWithinDecodedBudget(out, []byte("0"), 10)
	if err != nil { t.Fatal(err) }
	if string(out) != "1234567890" { t.Fatalf("output = %q", out) }
	if cap(out) > 10 { t.Fatalf("capacity after exact fill = %d, exceeds budget 10", cap(out)) }
	if _, err := appendWithinDecodedBudget(out, []byte("x"), 10); err == nil {
		t.Fatal("expected append beyond decoded-byte budget to fail")
	}
}

func TestAppendWithinDecodedBudgetGrowsWithoutExceedingLimit(t *testing.T) {
	var out []byte
	for i:=0;i<100;i++ {
		var err error
		out, err = appendWithinDecodedBudget(out, []byte("x"), 100)
		if err != nil { t.Fatal(err) }
		if cap(out) > 100 { t.Fatalf("capacity %d exceeds budget 100 at length %d", cap(out), len(out)) }
	}
	if len(out) != 100 { t.Fatalf("length = %d, want 100", len(out)) }
}

func TestOpenPDFEnforcesDocumentWideReadWindowBudget(t *testing.T) {
	data := minimalPDFForOpenTest()
	_, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{
		Limits: Limits{MaxReadBytes: 1},
	})
	if !IsCode(err, ErrResourceLimit) {
		t.Fatalf("OpenPDF error = %v, want document read budget ErrResourceLimit", err)
	}
}


func TestDocumentCloseReleasesResolverCacheBudget(t *testing.T) {
	data := minimalPDFForOpenTest()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	if used := doc.Budget().Used("cache_bytes"); used <= 0 {
		t.Fatalf("cache budget before close = %d, want retained resolver cache", used)
	}
	if err := doc.Close(); err != nil { t.Fatal(err) }
	if used := doc.Budget().Used("cache_bytes"); used != 0 {
		t.Fatalf("cache budget after close = %d, want 0", used)
	}
}


func TestPageContentDecodeUsesDocumentTaskLimitAndCancellation(t *testing.T) {
	data := minimalPDFForOpenTest()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{
		Limits: Limits{MaxConcurrentTasks: 1},
	})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	release, err := doc.Budget().AcquireTask(context.Background())
	if err != nil { t.Fatal(err) }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := doc.DecodePageContentsContext(ctx, 0, 1024); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled decode error = %v, want context.Canceled", err)
	}
	if got := doc.Budget().ActiveTasks(); got != 1 {
		t.Fatalf("active tasks after canceled admission = %d, want held slot only (1)", got)
	}
	release()
	if got := doc.Budget().ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after releasing held slot = %d, want 0", got)
	}

	if _, err := doc.DecodePageContents(0, 1024); err != nil {
		t.Fatalf("legacy decode API: %v", err)
	}
	if got := doc.Budget().ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after legacy decode = %d, want 0", got)
	}
}

func TestPageContentDecodeWaitCancellationDoesNotConsumeTaskSlot(t *testing.T) {
	data := minimalPDFForOpenTest()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{
		Limits: Limits{MaxConcurrentTasks: 1},
	})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	release, err := doc.Budget().AcquireTask(context.Background())
	if err != nil { t.Fatal(err) }
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err = doc.DecodePageContentStreamContext(ctx, 0, 0, 1024)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting decode error = %v, want context.DeadlineExceeded", err)
	}
	if got := doc.Budget().ActiveTasks(); got != 1 {
		t.Fatalf("active tasks after canceled waiter = %d, want 1", got)
	}
	release()
	if got := doc.Budget().ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after release = %d, want 0", got)
	}
}


func TestDocumentCloseDoesNotWaitForQueuedPageDecode(t *testing.T) {
	data := minimalPDFForOpenTest()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{
		Limits: Limits{MaxConcurrentTasks: 1},
	})
	if err != nil { t.Fatal(err) }

	release, err := doc.Budget().AcquireTask(context.Background())
	if err != nil { t.Fatal(err) }
	decodeDone := make(chan error, 1)
	go func() {
		_, err := doc.DecodePageContentsContext(context.Background(), 0, 1024)
		decodeDone <- err
	}()
	time.Sleep(20 * time.Millisecond)

	closeDone := make(chan error, 1)
	go func() { closeDone <- doc.Close() }()
	select {
	case err := <-closeDone:
		if err != nil { t.Fatalf("Document.Close: %v", err) }
	case <-time.After(time.Second):
		release()
		t.Fatal("Document.Close blocked behind a task waiting for admission")
	}
	release()
	select {
	case err := <-decodeDone:
		if !IsCode(err, ErrClosed) { t.Fatalf("queued decode error = %v, want ErrClosed", err) }
	case <-time.After(time.Second):
		t.Fatal("queued decode did not finish after task slot release")
	}
	if got := doc.Budget().ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after close and queued decode = %d, want 0", got)
	}
}


func TestOpenPDFPreservesPageTreeResourceLimit(t *testing.T) {
	objects := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 612 792] >>\nendobj\n",
		"3 0 obj\n<< /Type /Pages /Parent 2 0 R /Kids [4 0 R] /Count 1 >>\nendobj\n",
		"4 0 obj\n<< /Type /Page /Parent 3 0 R >>\nendobj\n",
	}
	var data bytes.Buffer
	data.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objects)+1)
	for i, object := range objects {
		offsets[i+1] = data.Len()
		data.WriteString(object)
	}
	xrefOffset := data.Len()
	data.WriteString(fmt.Sprintf("xref\n0 %d\n", len(offsets)))
	data.WriteString("0000000000 65535 f \n")
	for i := 1; i < len(offsets); i++ {
		data.WriteString(fmt.Sprintf("%010d 00000 n \n", offsets[i]))
	}
	data.WriteString(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\n", len(offsets)))
	data.WriteString(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", xrefOffset))

	_, err := OpenPDF(bytes.NewReader(data.Bytes()), int64(data.Len()), OpenOptions{
		Limits: Limits{MaxRecursionDepth: 1},
	})
	if !IsCode(err, ErrResourceLimit) {
		t.Fatalf("OpenPDF error = %v, want ErrResourceLimit", err)
	}
}


func TestOpenPDFStrictNestedPageTreeCountValidation(t *testing.T) {
	tests := []struct {
		name  string
		count string
	}{
		{name: "mismatch", count: "2"},
		{name: "negative", count: "-1"},
		{name: "fractional", count: "1.5"},
		{name: "wrong type", count: "/Invalid"},
		{name: "missing", count: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := minimalPDFForNestedPageTreeCountTest(tt.count)
			if _, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{Mode: StrictMode}); !IsCode(err, ErrMalformedPDF) {
				t.Fatalf("strict OpenPDF error = %v, want ErrMalformedPDF", err)
			}
			doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{Mode: CompatibilityMode})
			if err != nil {
				t.Fatalf("compatibility OpenPDF: %v", err)
			}
			if err := doc.Close(); err != nil {
				t.Fatalf("compatibility Close: %v", err)
			}
		})
	}
}

func TestOpenPDFStrictPageTreeParentAndCountValidation(t *testing.T) {
	tests := []struct {
		name string
		from string
		to   string
	}{
		{name: "missing parent", from: "/Parent 2 0 R", to: "             "},
		{name: "wrong parent", from: "/Parent 2 0 R", to: "/Parent 1 0 R"},
		{name: "count mismatch", from: "/Count 1 /MediaBox", to: "/Count 2 /MediaBox"},
		{name: "missing count", from: "/Count 1", to: "        "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := bytes.Replace(minimalPDFForOpenTest(), []byte(tt.from), []byte(tt.to), 1)
			if bytes.Equal(data, minimalPDFForOpenTest()) {
				t.Fatal("test fixture mutation did not apply")
			}
			if _, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{Mode: StrictMode}); !IsCode(err, ErrMalformedPDF) {
				t.Fatalf("strict OpenPDF error = %v, want ErrMalformedPDF", err)
			}
			doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{Mode: CompatibilityMode})
			if err != nil {
				t.Fatalf("compatibility OpenPDF: %v", err)
			}
			_ = doc.Close()
		})
	}
}


func TestPageUserUnitValidation(t *testing.T) {
	tests := []struct {
		name string
		value syntax.Object
		want float64
		wantErr bool
	}{
		{name: "default", value: nil, want: 1},
		{name: "one", value: syntax.Number(1), want: 1},
		{name: "scaled", value: syntax.Number(2.5), want: 2.5},
		{name: "maximum", value: syntax.Number(75000), want: 75000},
		{name: "zero", value: syntax.Number(0), wantErr: true},
		{name: "negative", value: syntax.Number(-1), wantErr: true},
		{name: "too large", value: syntax.Number(75001), wantErr: true},
		{name: "not a number", value: syntax.Name("Large"), wantErr: true},
		{name: "infinity", value: syntax.Number(math.Inf(1)), wantErr: true},
		{name: "nan", value: syntax.Number(math.NaN()), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := pageUserUnit(context.Background(), nil, tt.value)
			if (err != nil) != tt.wantErr {
				t.Fatalf("pageUserUnit() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Fatalf("pageUserUnit() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPageInfoDisplaySizeAppliesCropUserUnitAndRotation(t *testing.T) {
	page := PageInfo{
		CropBox: [4]float64{10, 20, 610, 820},
		Rotate: 90,
		UserUnit: 2,
	}
	width, height := page.DisplaySize()
	if width != 1600 || height != 1200 {
		t.Fatalf("DisplaySize() = (%v, %v), want (1600, 1200)", width, height)
	}
	page.Rotate = 180
	width, height = page.DisplaySize()
	if width != 1200 || height != 1600 {
		t.Fatalf("DisplaySize() at 180 degrees = (%v, %v), want (1200, 1600)", width, height)
	}
}


func TestOpenPDFReadsPageLocalUserUnit(t *testing.T) {
	data := minimalPDFForOpenTestWithUserUnit(2)
	xrefOffset, err := syntax.LocateStartXRef(bytes.NewReader(data), int64(len(data)), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if xrefOffset+4 > uint64(len(data)) || string(data[int(xrefOffset):int(xrefOffset+4)]) != "xref" {
		t.Fatalf("startxref offset %d does not point to classic xref table", xrefOffset)
	}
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
		t.Fatalf("page count = %d, want 1", count)
	}
	page, err := doc.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	if page.UserUnit != 2 {
		t.Fatalf("UserUnit = %v, want 2", page.UserUnit)
	}
	width, height := page.DisplaySize()
	if width != 1500 || height != 1180 {
		t.Fatalf("DisplaySize() = (%v, %v), want (1500, 1180)", width, height)
	}
}


func TestIntersectPageBoxesClipsCropToMedia(t *testing.T) {
	media := [4]float64{0, 0, 600, 800}
	crop := [4]float64{-20, 40, 620, 900}
	got, ok := intersectPageBoxes(media, crop)
	if !ok {
		t.Fatal("expected overlapping boxes")
	}
	want := [4]float64{0, 40, 600, 800}
	if got != want {
		t.Fatalf("intersection = %v, want %v", got, want)
	}
	if _, ok := intersectPageBoxes(media, [4]float64{700, 0, 800, 100}); ok {
		t.Fatal("expected non-overlapping boxes to be rejected")
	}
}


func TestPageCoordinateTransforms(t *testing.T) {
	page := PageInfo{
		MediaBox: [4]float64{0, 0, 620, 830},
		CropBox: [4]float64{10, 20, 610, 820},
		UserUnit: 2,
	}
	corners := []struct {
		rotation int
		input geometry.Point
		want geometry.Point
	}{
		{0, geometry.Point{X: 10, Y: 820}, geometry.Point{X: 0, Y: 0}},
		{0, geometry.Point{X: 610, Y: 20}, geometry.Point{X: 1200, Y: 1600}},
		{90, geometry.Point{X: 10, Y: 20}, geometry.Point{X: 0, Y: 0}},
		{90, geometry.Point{X: 610, Y: 820}, geometry.Point{X: 1600, Y: 1200}},
		{180, geometry.Point{X: 610, Y: 820}, geometry.Point{X: 0, Y: 1600}},
		{180, geometry.Point{X: 10, Y: 20}, geometry.Point{X: 1200, Y: 0}},
		{270, geometry.Point{X: 610, Y: 820}, geometry.Point{X: 0, Y: 0}},
		{270, geometry.Point{X: 10, Y: 20}, geometry.Point{X: 1600, Y: 1200}},
	}
	for _, tt := range corners {
		t.Run(fmt.Sprintf("rotation_%d", tt.rotation), func(t *testing.T) {
			page.Rotate = tt.rotation
			got := page.UserToDisplayMatrix().Transform(tt.input)
			if math.Abs(got.X-tt.want.X) > 1e-9 || math.Abs(got.Y-tt.want.Y) > 1e-9 {
				t.Fatalf("transform(%+v) = %+v, want %+v", tt.input, got, tt.want)
			}
			inverse, ok := page.DisplayToUserMatrix()
			if !ok {
				t.Fatal("expected invertible page transform")
			}
			back := inverse.Transform(got)
			if math.Abs(back.X-tt.input.X) > 1e-9 || math.Abs(back.Y-tt.input.Y) > 1e-9 {
				t.Fatalf("inverse transform = %+v, want %+v", back, tt.input)
			}
		})
	}
}

func TestPageUserToDeviceMatrix(t *testing.T) {
	page := PageInfo{MediaBox: [4]float64{0, 0, 612, 792}, CropBox: [4]float64{0, 0, 612, 792}, UserUnit: 1, Rotate: 0}
	matrix, err := page.UserToDeviceMatrix(144)
	if err != nil {
		t.Fatal(err)
	}
	got := matrix.Transform(geometry.Point{X: 72, Y: 720})
	if got != (geometry.Point{X: 144, Y: 144}) {
		t.Fatalf("device point = %+v, want {144 144}", got)
	}
	for _, dpi := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		if _, err := page.UserToDeviceMatrix(dpi); err == nil {
			t.Errorf("UserToDeviceMatrix(%v) expected error", dpi)
		}
	}
}


func TestPageInfoValidate(t *testing.T) {
	valid := PageInfo{
		MediaBox: [4]float64{0, 0, 1000, 1200},
		CropBox: [4]float64{10, 20, 900, 1100},
		Rotate: 270,
		UserUnit: 2,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid page geometry: %v", err)
	}
	tests := []struct {
		name string
		mutate func(*PageInfo)
	}{
		{"non-finite media coordinate", func(p *PageInfo) { p.MediaBox[0] = math.NaN() }},
		{"degenerate media box", func(p *PageInfo) { p.MediaBox[2] = p.MediaBox[0] }},
		{"non-finite crop coordinate", func(p *PageInfo) { p.CropBox[3] = math.Inf(1) }},
		{"crop outside media", func(p *PageInfo) { p.CropBox[0] = -1 }},
		{"invalid rotation", func(p *PageInfo) { p.Rotate = 45 }},
		{"zero user unit", func(p *PageInfo) { p.UserUnit = 0 }},
		{"user unit above PDF maximum", func(p *PageInfo) { p.UserUnit = 75001 }},
		{"scaled dimension overflow", func(p *PageInfo) {
			p.MediaBox = [4]float64{-1e308, 0, 1e308, 100}
			p.CropBox = p.MediaBox
			p.UserUnit = 2
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			page := valid
			tt.mutate(&page)
			if err := page.Validate(); err == nil {
				t.Fatal("Validate() succeeded for invalid geometry")
			}
		})
	}
}

func TestPageUserToDeviceMatrixRejectsGeometryAndTransformOverflow(t *testing.T) {
	valid := PageInfo{
		MediaBox: [4]float64{0, 0, 612, 792},
		CropBox: [4]float64{0, 0, 612, 792},
		UserUnit: 1,
	}
	invalid := valid
	invalid.CropBox[0] = -1
	if _, err := invalid.UserToDeviceMatrix(72); err == nil {
		t.Fatal("expected invalid CropBox to be rejected")
	}
	extreme := valid
	extreme.UserUnit = 75000
	if _, err := extreme.UserToDeviceMatrix(math.MaxFloat64); err == nil {
		t.Fatal("expected overflowing device transform to be rejected")
	}
}


func TestPageInfoCheckedCoordinateTransforms(t *testing.T) {
	valid := PageInfo{
		MediaBox: [4]float64{0, 0, 612, 792},
		CropBox: [4]float64{10, 20, 610, 780},
		Rotate: 90,
		UserUnit: 2,
	}
	checked, err := valid.UserToDisplayMatrixChecked()
	if err != nil {
		t.Fatalf("UserToDisplayMatrixChecked: %v", err)
	}
	if legacy := valid.UserToDisplayMatrix(); checked != legacy {
		t.Fatalf("checked matrix = %#v, legacy matrix = %#v", checked, legacy)
	}
	inverse, ok := valid.DisplayToUserMatrix()
	if !ok {
		t.Fatal("valid page transform should be invertible")
	}
	point := geometry.Point{X: 10, Y: 20}
	if got := inverse.Transform(checked.Transform(point)); math.Abs(got.X-point.X) > 1e-9 || math.Abs(got.Y-point.Y) > 1e-9 {
		t.Fatalf("checked transform round trip = %+v, want %+v", got, point)
	}
	invalid := valid
	invalid.Rotate = 450
	if _, err := invalid.UserToDisplayMatrixChecked(); err == nil {
		t.Fatal("expected non-normalized rotation to be rejected")
	}
	if _, err := invalid.DisplayToUserMatrixChecked(); err == nil {
		t.Fatal("invalid page geometry must not expose a checked inverse transform")
	}
	invalid = valid
	invalid.CropBox[0] = math.NaN()
	if _, err := invalid.UserToDisplayMatrixChecked(); err == nil {
		t.Fatal("expected non-finite crop coordinate to be rejected")
	}
}

func TestPageInfoCheckedInverseAcrossRotations(t *testing.T) {
	page := PageInfo{
		MediaBox: [4]float64{0, 0, 620, 830},
		CropBox: [4]float64{10, 20, 610, 820},
		UserUnit: 2,
	}
	point := geometry.Point{X: 123, Y: 456}
	for _, rotation := range []int{0, 90, 180, 270} {
		t.Run(fmt.Sprintf("rotation_%d", rotation), func(t *testing.T) {
			page.Rotate = rotation
			forward, err := page.UserToDisplayMatrixChecked()
			if err != nil {
				t.Fatalf("checked forward transform: %v", err)
			}
			inverse, err := page.DisplayToUserMatrixChecked()
			if err != nil {
				t.Fatalf("checked inverse transform: %v", err)
			}
			got := inverse.Transform(forward.Transform(point))
			if math.Abs(got.X-point.X) > 1e-9 || math.Abs(got.Y-point.Y) > 1e-9 {
				t.Fatalf("checked round trip = %+v, want %+v", got, point)
			}
		})
	}
}

func TestPageInfoValidateRejectsUnnormalizedRotations(t *testing.T) {
	page := PageInfo{
		MediaBox: [4]float64{0, 0, 100, 200},
		CropBox: [4]float64{0, 0, 100, 200},
		UserUnit: 1,
	}
	for _, rotation := range []int{-90, 360, 450} {
		page.Rotate = rotation
		if err := page.Validate(); err == nil {
			t.Errorf("Validate() accepted rotation %d", rotation)
		}
	}
}

func TestOpenPDFFailureAfterResolverCreationIsMalformed(t *testing.T) {
	// The root object is successfully resolved and cached before Catalog
	// validation fails. OpenPDF must close that still-locally-owned resolver
	// rather than relying on Document.Close before pdfState is published.
	data := bytes.Replace(minimalPDFForOpenTest(), []byte("/Type /Catalog"), []byte("/Type /Pages"), 1)
	if bytes.Equal(data, minimalPDFForOpenTest()) {
		t.Fatal("test fixture mutation did not apply")
	}
	if _, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{}); !IsCode(err, ErrMalformedPDF) {
		t.Fatalf("OpenPDF error = %v, want ErrMalformedPDF", err)
	}
}

func TestDecodePageContentsReleasesDecodedStreamLeaseAfterAggregation(t *testing.T) {
	objects := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 612 792] >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>\nendobj\n",
		"4 0 obj\n<< /Length 3 >>\nstream\nabc\nendstream\nendobj\n",
	}
	var data bytes.Buffer
	data.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objects)+1)
	for i, object := range objects {
		offsets[i+1] = data.Len()
		data.WriteString(object)
	}
	xrefOffset := data.Len()
	data.WriteString(fmt.Sprintf("xref\n0 %d\n", len(offsets)))
	data.WriteString("0000000000 65535 f \n")
	for i := 1; i < len(offsets); i++ {
		data.WriteString(fmt.Sprintf("%010d 00000 n \n", offsets[i]))
	}
	data.WriteString(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\n", len(offsets)))
	data.WriteString(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", xrefOffset))

	doc, err := OpenPDF(bytes.NewReader(data.Bytes()), int64(data.Len()), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	got, err := doc.DecodePageContents(0, 16)
	if err != nil {
		t.Fatalf("DecodePageContents: %v", err)
	}
	if string(got) != "abc" {
		t.Fatalf("decoded page contents = %q, want abc", got)
	}
	if used := doc.Budget().Used("decoded_bytes"); used != 0 {
		t.Fatalf("decoded-byte budget after aggregation = %d, want 0", used)
	}
}



type pageContentsPanicErrContext struct {
	context.Context
	calls   int
	panicAt int
}

func (c *pageContentsPanicErrContext) Err() error {
	c.calls++
	if c.panicAt > 0 && c.calls == c.panicAt {
		panic("page contents Context.Err panic")
	}
	return c.Context.Err()
}

func pageContentsLeaseTestPDF() []byte {
	objects := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 612 792] >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>\nendobj\n",
		"4 0 obj\n<< /Length 3 >>\nstream\nabc\nendstream\nendobj\n",
	}
	var data bytes.Buffer
	data.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objects)+1)
	for i, object := range objects {
		offsets[i+1] = data.Len()
		data.WriteString(object)
	}
	xrefOffset := data.Len()
	data.WriteString(fmt.Sprintf("xref\n0 %d\n", len(offsets)))
	data.WriteString("0000000000 65535 f \n")
	for i := 1; i < len(offsets); i++ {
		data.WriteString(fmt.Sprintf("%010d 00000 n \n", offsets[i]))
	}
	data.WriteString(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\n", len(offsets)))
	data.WriteString(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", xrefOffset))
	return data.Bytes()
}

func TestDecodePageContentsReleasesDecodedLeaseWhenContextErrPanics(t *testing.T) {
	data := pageContentsLeaseTestPDF()
	baselineDoc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	baselineContext := &pageContentsPanicErrContext{Context: context.Background()}
	if _, err := baselineDoc.DecodePageContentsContext(baselineContext, 0, 16); err != nil {
		t.Fatalf("baseline DecodePageContentsContext: %v", err)
	}
	panicAt := baselineContext.calls
	if panicAt == 0 {
		t.Fatal("baseline did not check Context.Err")
	}
	if used := baselineDoc.Budget().Used("decoded_bytes"); used != 0 {
		t.Fatalf("baseline decoded-byte budget = %d, want 0", used)
	}
	if err := baselineDoc.Close(); err != nil {
		t.Fatal(err)
	}

	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	panicContext := &pageContentsPanicErrContext{Context: context.Background(), panicAt: panicAt}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _ = doc.DecodePageContentsContext(panicContext, 0, 16)
	}()
	if recovered != "page contents Context.Err panic" {
		t.Fatalf("DecodePageContentsContext panic = %v, want injected Context.Err panic", recovered)
	}
	if used := doc.Budget().Used("decoded_bytes"); used != 0 {
		t.Fatalf("decoded-byte budget after Context.Err panic = %d, want 0", used)
	}
	if active := doc.Budget().ActiveTasks(); active != 0 {
		t.Fatalf("active task slots after Context.Err panic = %d, want 0", active)
	}
	if err := doc.Close(); err != nil {
		t.Fatalf("Document.Close after Context.Err panic: %v", err)
	}
}

type gatedReaderAt struct {
	data    []byte
	block   bool
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (r *gatedReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if r.block {
		r.once.Do(func() { close(r.entered) })
		<-r.release
	}
	return bytes.NewReader(r.data).ReadAt(p, off)
}

func newGatedPageContentReader() *gatedReaderAt {
	objects := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 100 100] >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>\nendobj\n",
		"4 0 obj\n[5 0 R]\nendobj\n",
		"5 0 obj\n<< /Length 3 >>\nstream\nabc\nendstream\nendobj\n",
	}
	var data bytes.Buffer
	data.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objects)+1)
	for i, object := range objects {
		offsets[i+1] = data.Len()
		data.WriteString(object)
	}
	xrefOffset := data.Len()
	data.WriteString(fmt.Sprintf("xref\n0 %d\n", len(offsets)))
	data.WriteString("0000000000 65535 f \n")
	for i := 1; i < len(offsets); i++ {
		data.WriteString(fmt.Sprintf("%010d 00000 n \n", offsets[i]))
	}
	data.WriteString(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\n", len(offsets)))
	data.WriteString(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", xrefOffset))
	return &gatedReaderAt{data: data.Bytes(), entered: make(chan struct{}), release: make(chan struct{})}
}

func TestDocumentCloseWaitsForActivePageContentResolution(t *testing.T) {
	source := newGatedPageContentReader()
	releaseSource := func() {
		select {
		case <-source.release:
		default:
			close(source.release)
		}
	}
	defer releaseSource()
	doc, err := OpenPDF(source, int64(len(source.data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	source.block = true

	readDone := make(chan error, 1)
	go func() {
		_, err := doc.PageContentStream(0, 0)
		readDone <- err
	}()
	select {
	case <-source.entered:
	case <-time.After(time.Second):
		t.Fatal("PageContentStream did not enter the underlying ReaderAt")
	}

	closeDone := make(chan error, 1)
	go func() { closeDone <- doc.Close() }()
	select {
	case err := <-closeDone:
		t.Fatalf("Document.Close returned before active page-content resolution completed: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	releaseSource()
	if err := <-readDone; err != nil {
		t.Fatalf("PageContentStream: %v", err)
	}
	if err := <-closeDone; err != nil {
		t.Fatalf("Document.Close: %v", err)
	}
	if doc.pdfState != nil || doc.source != nil {
		t.Fatal("Document.Close retained parsed state or source after active page-content resolution")
	}
}

func TestDocumentCloseWaitsForActivePageContentDecode(t *testing.T) {
	source := newGatedPageContentReader()
	releaseSource := func() {
		select {
		case <-source.release:
		default:
			close(source.release)
		}
	}
	defer releaseSource()

	doc, err := OpenPDF(source, int64(len(source.data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	source.block = true

	decodeDone := make(chan error, 1)
	go func() {
		_, err := doc.DecodePageContentsContext(context.Background(), 0, 64)
		decodeDone <- err
	}()
	select {
	case <-source.entered:
	case <-time.After(time.Second):
		t.Fatal("DecodePageContentsContext did not enter the underlying ReaderAt")
	}

	closeDone := make(chan error, 1)
	go func() { closeDone <- doc.Close() }()
	select {
	case err := <-closeDone:
		t.Fatalf("Document.Close returned before active page-content decoding completed: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	releaseSource()
	if err := <-decodeDone; err != nil {
		t.Fatalf("DecodePageContentsContext: %v", err)
	}
	if err := <-closeDone; err != nil {
		t.Fatalf("Document.Close: %v", err)
	}
	if doc.pdfState != nil || doc.source != nil {
		t.Fatal("Document.Close retained parsed state or source after active page-content decoding")
	}
}

func TestDocumentCloseWaitsForActiveSinglePageContentDecode(t *testing.T) {
	source := newGatedPageContentReader()
	releaseSource := func() {
		select {
		case <-source.release:
		default:
			close(source.release)
		}
	}
	defer releaseSource()

	doc, err := OpenPDF(source, int64(len(source.data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	source.block = true

	decodeDone := make(chan error, 1)
	go func() {
		_, err := doc.DecodePageContentStreamContext(context.Background(), 0, 0, 64)
		decodeDone <- err
	}()
	select {
	case <-source.entered:
	case <-time.After(time.Second):
		t.Fatal("DecodePageContentStreamContext did not enter the underlying ReaderAt")
	}

	closeDone := make(chan error, 1)
	go func() { closeDone <- doc.Close() }()
	select {
	case err := <-closeDone:
		t.Fatalf("Document.Close returned before active single-stream decoding completed: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	releaseSource()
	if err := <-decodeDone; err != nil {
		t.Fatalf("DecodePageContentStreamContext: %v", err)
	}
	if err := <-closeDone; err != nil {
		t.Fatalf("Document.Close: %v", err)
	}
	if doc.pdfState != nil || doc.source != nil {
		t.Fatal("Document.Close retained parsed state or source after active single-stream decoding")
	}
}




func TestPageContentDecodeReleasesTaskSlotAfterBudgetError(t *testing.T) {
	source := newGatedPageContentReader()
	doc, err := OpenPDF(source, int64(len(source.data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	if _, err := doc.DecodePageContentStreamContext(context.Background(), 0, 0, 2); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("DecodePageContentStreamContext with undersized budget error = %v, want resource limit", err)
	}
	if active := doc.Budget().ActiveTasks(); active != 0 {
		t.Fatalf("active task slots after decode budget error = %d, want 0", active)
	}

	decoded, err := doc.DecodePageContentStreamContext(context.Background(), 0, 0, 3)
	if err != nil {
		t.Fatalf("DecodePageContentStreamContext after budget error: %v", err)
	}
	if string(decoded) != "abc" {
		t.Fatalf("decoded content = %q, want %q", decoded, "abc")
	}
	if active := doc.Budget().ActiveTasks(); active != 0 {
		t.Fatalf("active task slots after successful decode = %d, want 0", active)
	}
}


func TestDocumentCloseDoesNotWaitForQueuedSingleStreamPageDecode(t *testing.T) {
	data := minimalPDFForOpenTest()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{
		Limits: Limits{MaxConcurrentTasks: 1},
	})
	if err != nil {
		t.Fatal(err)
	}

	release, err := doc.Budget().AcquireTask(context.Background())
	if err != nil {
		_ = doc.Close()
		t.Fatal(err)
	}
	defer release()

	decodeDone := make(chan error, 1)
	go func() {
		_, err := doc.DecodePageContentStreamContext(context.Background(), 0, 0, 1024)
		decodeDone <- err
	}()
	time.Sleep(20 * time.Millisecond)

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- doc.Close()
	}()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Document.Close: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Document.Close blocked behind a single-stream decode waiting for task admission")
	}

	release()
	select {
	case err := <-decodeDone:
		if !IsCode(err, ErrClosed) {
			t.Fatalf("queued single-stream decode error = %v, want ErrClosed", err)
		}
	case <-time.After(time.Second):
		t.Fatal("queued single-stream decode did not finish after task slot release")
	}
	if got := doc.Budget().ActiveTasks(); got != 0 {
		t.Fatalf("active tasks after close and queued single-stream decode = %d, want 0", got)
	}
}

type observedPDFResolveContext struct {
	context.Context
	waiting chan struct{}
	once sync.Once
}

func (c *observedPDFResolveContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

type blockingPDFObjectReaderAt struct {
	started chan struct{}
	release chan struct{}
	once sync.Once
	data []byte
}

func (r *blockingPDFObjectReaderAt) ReadAt(p []byte, off int64) (int, error) {
	r.once.Do(func() { close(r.started) })
	<-r.release
	return bytes.NewReader(r.data).ReadAt(p, off)
}

func TestResolvePDFValueContextPropagatesCancellationWhileWaitingForResolution(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	reader := &blockingPDFObjectReaderAt{
		started: make(chan struct{}),
		release: make(chan struct{}),
		data: data,
	}
	var releaseOnce sync.Once
	releaseReader := func() { releaseOnce.Do(func() { close(reader.release) }) }
	resolver, err := syntax.NewObjectResolver(reader, int64(len(data)), syntax.XRefTable{Entries: map[uint32]syntax.XRefEntry{
		7: {Kind: syntax.XRefInUse, Offset: 0},
	}}, syntax.ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		releaseReader()
		resolver.Close()
	}()

	ref := syntax.Reference{ObjectNumber: 7}
	producerDone := make(chan error, 1)
	go func() {
		_, err := resolver.ResolveContext(context.Background(), ref)
		producerDone <- err
	}()
	select {
	case <-reader.started:
	case <-time.After(5 * time.Second):
		t.Fatal("producer did not enter ReaderAt")
	}

	base, cancel := context.WithCancel(context.Background())
	ctx := &observedPDFResolveContext{Context: base, waiting: make(chan struct{})}
	waiterDone := make(chan error, 1)
	go func() {
		_, err := resolvePDFValueContext(ctx, resolver, ref)
		waiterDone <- err
	}()
	select {
	case <-ctx.waiting:
	case <-time.After(5 * time.Second):
		t.Fatal("context-aware value resolver did not join the in-flight resolution")
	}
	cancel()
	select {
	case err := <-waiterDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("resolvePDFValueContext() error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("context-aware value resolver did not stop waiting after cancellation")
	}

	releaseReader()
	select {
	case err := <-producerDone:
		if err != nil {
			t.Fatalf("background producer ResolveContext(): %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("background producer did not finish after ReaderAt was released")
	}
}

func TestResolvePDFValueContextHonorsCancellationBeforeResolution(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ref := syntax.Reference{ObjectNumber: 1, Generation: 0}
	_, err := resolvePDFValueContext(ctx, nil, ref)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("resolve error = %v, want context.Canceled", err)
	}
}

func TestClassifyOpenPDFParseErrorPreservesContextErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "canceled", err: context.Canceled},
		{name: "deadline exceeded", err: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cause := fmt.Errorf("page tree traversal: %w", tc.err)
			classified := classifyOpenPDFParseError("pages", "OpenPDF", cause)
			if !errors.Is(classified, tc.err) {
				t.Fatalf("classified error = %v, want errors.Is(_, %v)", classified, tc.err)
			}
			if IsCode(classified, ErrMalformedPDF) {
				t.Fatalf("classified error = %v, must not be ErrMalformedPDF", classified)
			}
		})
	}
}

func TestClassifyContentDecodeErrorPreservesSyntaxResourceLimit(t *testing.T) {
	cause := fmt.Errorf("resolve page content stream: %w", syntax.ErrResourceLimit)
	for _, op := range []string{"PageContentStreamInfo", "PageContentStream", "DecodePageContentStream", "DecodePageContents"} {
		t.Run(op, func(t *testing.T) {
			err := classifyContentDecodeError(op, cause)
			if !IsCode(err, ErrResourceLimit) {
				t.Fatalf("classified error = %v, want ErrResourceLimit", err)
			}
			if IsCode(err, ErrMalformedPDF) {
				t.Fatalf("classified error = %v, must not be ErrMalformedPDF", err)
			}
		})
	}
}

func TestContentFiltersContextPropagatesCancellationWhileWaitingForResolution(t *testing.T) {
	data := []byte("7 0 obj /FlateDecode endobj")
	reader := &blockingPDFObjectReaderAt{started: make(chan struct{}), release: make(chan struct{}), data: data}
	var releaseOnce sync.Once
	releaseReader := func() { releaseOnce.Do(func() { close(reader.release) }) }
	resolver, err := syntax.NewObjectResolver(reader, int64(len(data)), syntax.XRefTable{Entries: map[uint32]syntax.XRefEntry{
		7: {Kind: syntax.XRefInUse, Offset: 0},
	}}, syntax.ResolverOptions{})
	if err != nil { t.Fatal(err) }
	defer func() { releaseReader(); resolver.Close() }()
	ref := syntax.Reference{ObjectNumber: 7}
	producerDone := make(chan error, 1)
	go func() { _, err := resolver.ResolveContext(context.Background(), ref); producerDone <- err }()
	select { case <-reader.started: case <-time.After(5 * time.Second): t.Fatal("producer did not enter ReaderAt") }
	base, cancel := context.WithCancel(context.Background())
	ctx := &observedPDFResolveContext{Context: base, waiting: make(chan struct{})}
	waiterDone := make(chan error, 1)
	go func() { _, err := contentFiltersContext(ctx, resolver, ref, nil); waiterDone <- err }()
	select { case <-ctx.waiting: case <-time.After(5 * time.Second): t.Fatal("content filter resolver did not join the in-flight resolution") }
	cancel()
	select {
	case err := <-waiterDone:
		if !errors.Is(err, context.Canceled) { t.Fatalf("contentFiltersContext() error = %v, want context.Canceled", err) }
	case <-time.After(5 * time.Second): t.Fatal("content filter resolution did not stop waiting after cancellation")
	}
	releaseReader()
	select { case err := <-producerDone: if err != nil { t.Fatalf("background producer ResolveContext(): %v", err) }; case <-time.After(5 * time.Second): t.Fatal("background producer did not finish after ReaderAt was released") }
}

func TestResolveFormXObjectReferenceContextPropagatesCancellationWhileWaitingForResolution(t *testing.T) {
	data := []byte("7 0 obj << /Fm 8 0 R >> endobj")
	reader := &blockingPDFObjectReaderAt{started: make(chan struct{}), release: make(chan struct{}), data: data}
	var releaseOnce sync.Once
	releaseReader := func() { releaseOnce.Do(func() { close(reader.release) }) }
	resolver, err := syntax.NewObjectResolver(reader, int64(len(data)), syntax.XRefTable{Entries: map[uint32]syntax.XRefEntry{
		7: {Kind: syntax.XRefInUse, Offset: 0},
	}}, syntax.ResolverOptions{})
	if err != nil { t.Fatal(err) }
	defer func() { releaseReader(); resolver.Close() }()
	ref := syntax.Reference{ObjectNumber: 7}
	producerDone := make(chan error, 1)
	go func() { _, err := resolver.ResolveContext(context.Background(), ref); producerDone <- err }()
	select { case <-reader.started: case <-time.After(5 * time.Second): t.Fatal("producer did not enter ReaderAt") }
	base, cancel := context.WithCancel(context.Background())
	ctx := &observedPDFResolveContext{Context: base, waiting: make(chan struct{})}
	waiterDone := make(chan error, 1)
	go func() { _, err := resolveFormXObjectReferenceContext(ctx, resolver, syntax.Dictionary{"XObject": ref}, "Fm"); waiterDone <- err }()
	select { case <-ctx.waiting: case <-time.After(5 * time.Second): t.Fatal("Form XObject resolver did not join the in-flight resolution") }
	cancel()
	select {
	case err := <-waiterDone:
		if !errors.Is(err, context.Canceled) { t.Fatalf("resolveFormXObjectReferenceContext() error = %v, want context.Canceled", err) }
	case <-time.After(5 * time.Second): t.Fatal("Form XObject resolution did not stop waiting after cancellation")
	}
	releaseReader()
	select { case err := <-producerDone: if err != nil { t.Fatalf("background producer ResolveContext(): %v", err) }; case <-time.After(5 * time.Second): t.Fatal("background producer did not finish after ReaderAt was released") }
}
