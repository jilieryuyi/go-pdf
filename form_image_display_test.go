package pdf

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/font"
)

func TestBuildPageFormImageDisplayListResolvesScopedImageAndBBoxClip(t *testing.T) {
	image := []byte{0x12, 0x80, 0xf0}
	imageObject := bytes.NewBuffer(nil)
	fmt.Fprintf(imageObject, "6 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n", len(image))
	imageObject.Write(image)
	imageObject.WriteString("\nendstream\nendobj\n")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Matrix [1 0 0 1 2 3] /Resources << /XObject << /Inner 6 0 R >> >>",
		[]byte("/Inner Do"),
		imageObject.Bytes(),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	list, err := doc.BuildPageFormImageDisplayListContext(context.Background(), 0, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16)
	if err != nil {
		t.Fatal(err)
	}
	if list.Len() != 1 {
		t.Fatalf("image command count = %d, want 1", list.Len())
	}
	command := list.Commands[0]
	if command.Kind != display.KindImage || command.Image == nil {
		t.Fatalf("command = %+v, want image", command)
	}
	if command.Transform != (geometry.Matrix{A: 1, D: -1, E: 2, F: 4}) {
		t.Fatalf("image transform = %+v", command.Transform)
	}
	if command.Bounds.Min != (geometry.Point{X: 2, Y: 3}) || command.Bounds.Max != (geometry.Point{X: 3, Y: 4}) {
		t.Fatalf("image bounds = %+v", command.Bounds)
	}
	if len(command.ActiveClips) != 1 || len(command.ActiveClips[0].Contours) != 1 {
		t.Fatalf("Form BBox clips = %+v, want one root clip", command.ActiveClips)
	}
	want := []geometry.Point{{X: 2, Y: 3}, {X: 12, Y: 3}, {X: 12, Y: 13}, {X: 2, Y: 13}}
	got := command.ActiveClips[0].Contours[0].Points
	if len(got) != len(want) {
		t.Fatalf("clip points = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("clip point %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if command.ContentOffset != len("/Fm1 ") {
		t.Fatalf("Form image page invocation offset = %d, want %d (Do operator offset)", command.ContentOffset, len("/Fm1 "))
	}
}

func TestBuildPageFormImageDisplayListEnforcesDepthAndObjectBudgets(t *testing.T) {
	imageObject := []byte("6 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length 3 >>\nstream\nabc\nendstream\nendobj\n")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject << /Inner 6 0 R >> >>",
		[]byte("/Inner Do"),
		imageObject,
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	if _, err := doc.BuildPageFormImageDisplayList(0, ContentParseOptions{}, ImageXObjectOptions{}, 1, 1); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("object limit error = %v, want resource limit", err)
	}
	if _, err := doc.BuildPageFormImageDisplayList(0, ContentParseOptions{MaxDecodedBytes: -1}, ImageXObjectOptions{}, 8, 16); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("negative decoded budget error = %v, want invalid input", err)
	}
}

func TestBuildPageFormImageDisplayListHonorsCancellation(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := doc.BuildPageFormImageDisplayListContext(ctx, 0, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16); err == nil {
		t.Fatal("expected cancellation error")
	}
}

func TestBuildPageFormImageDisplayListComposesNestedMatricesAndClips(t *testing.T) {
	outerPayload := []byte("/Inner Do")
	outer := bytes.NewBuffer(nil)
	fmt.Fprintf(outer, "4 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Matrix [1 0 0 1 2 3] /Resources << /XObject << /Inner 6 0 R >> >> /Length %d >>\nstream\n", len(outerPayload))
	outer.Write(outerPayload)
	outer.WriteString("\nendstream\nendobj\n")
	pagePayload := []byte("/Outer Do")
	page := bytes.NewBuffer(nil)
	fmt.Fprintf(page, "5 0 obj\n<< /Length %d >>\nstream\n", len(pagePayload))
	page.Write(pagePayload)
	page.WriteString("\nendstream\nendobj\n")
	innerPayload := []byte("/Leaf Do")
	inner := bytes.NewBuffer(nil)
	fmt.Fprintf(inner, "6 0 obj\n<< /Type /XObject /Subtype /Form /BBox [1 1 4 4] /Matrix [2 0 0 2 5 6] /Resources << /XObject << /Leaf 7 0 R >> >> /Length %d >>\nstream\n", len(innerPayload))
	inner.Write(innerPayload)
	inner.WriteString("\nendstream\nendobj\n")
	image := []byte{1, 2, 3}
	leaf := bytes.NewBuffer(nil)
	fmt.Fprintf(leaf, "7 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n", len(image))
	leaf.Write(image)
	leaf.WriteString("\nendstream\nendobj\n")
	objects := [][]byte{
		[]byte("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n"),
		[]byte("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 20 20] /Resources << /XObject << /Outer 4 0 R >> >> >>\nendobj\n"),
		[]byte("3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 5 0 R >>\nendobj\n"),
		outer.Bytes(), page.Bytes(), inner.Bytes(), leaf.Bytes(),
	}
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

	doc, err := OpenPDF(bytes.NewReader(data.Bytes()), int64(data.Len()), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	if _, err := doc.BuildPageFormImageDisplayList(0, ContentParseOptions{}, ImageXObjectOptions{}, 1, 16); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("depth limit error = %v, want resource limit", err)
	}
	list, err := doc.BuildPageFormImageDisplayList(0, ContentParseOptions{}, ImageXObjectOptions{}, 2, 16)
	if err != nil {
		t.Fatal(err)
	}
	if list.Len() != 1 {
		t.Fatalf("nested image command count = %d, want 1", list.Len())
	}
	command := list.Commands[0]
	if command.Transform != (geometry.Matrix{A: 2, D: -2, E: 7, F: 11}) {
		t.Fatalf("nested image transform = %+v", command.Transform)
	}
	if len(command.ActiveClips) != 2 {
		t.Fatalf("nested Form clip count = %d, want 2", len(command.ActiveClips))
	}
	if command.ActiveClips[0].Contours[0].Points[0] != (geometry.Point{X: 2, Y: 3}) {
		t.Fatalf("outer clip first point = %+v", command.ActiveClips[0].Contours[0].Points[0])
	}
	if command.ActiveClips[1].Contours[0].Points[0] != (geometry.Point{X: 9, Y: 11}) {
		t.Fatalf("inner clip first point = %+v", command.ActiveClips[1].Contours[0].Points[0])
	}
}

func TestBuildPageFormImageDisplayListEnforcesDecodedByteBudget(t *testing.T) {
	data := formXObjectPDFForTest(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>",
		[]byte("q Q"),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	_, err = doc.BuildPageFormImageDisplayList(
		0,
		ContentParseOptions{MaxDecodedBytes: 2},
		ImageXObjectOptions{},
		8,
		16,
	)
	if !IsCode(err, ErrResourceLimit) {
		t.Fatalf("decoded-byte budget error = %v, want resource limit", err)
	}
}

func formXObjectPDFForTest(formDictionary string, formPayload []byte) []byte {
	return formXObjectPDFForTestWithChildObject(formDictionary, formPayload, nil)
}

func formXObjectPDFForTestWithChildObject(formDictionary string, formPayload, childObject []byte) []byte {
	dictionary := strings.TrimSpace(formDictionary)
	if strings.Count(dictionary, "<<") == strings.Count(dictionary, ">>") {
		dictionary = strings.TrimSuffix(dictionary, ">>")
	}
	form := bytes.NewBuffer(nil)
	fmt.Fprintf(form, "4 0 obj\n%s\n/Length %d >>\nstream\n", dictionary, len(formPayload))
	form.Write(formPayload)
	form.WriteString("\nendstream\nendobj\n")

	pagePayload := []byte("/Fm1 Do")
	pageContent := bytes.NewBuffer(nil)
	fmt.Fprintf(pageContent, "5 0 obj\n<< /Length %d >>\nstream\n", len(pagePayload))
	pageContent.Write(pagePayload)
	pageContent.WriteString("\nendstream\nendobj\n")

	objects := map[int][]byte{
		1: []byte("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n"),
		2: []byte("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 20 20] >>\nendobj\n"),
		3: []byte("3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 5 0 R /Resources << /XObject << /Fm1 4 0 R >> >> >>\nendobj\n"),
		4: form.Bytes(),
		5: pageContent.Bytes(),
	}
	if len(childObject) != 0 {
		var childNumber int
		if _, err := fmt.Sscanf(string(childObject), "%d 0 obj", &childNumber); err != nil || childNumber < 6 {
			panic("invalid child PDF object fixture")
		}
		objects[childNumber] = append([]byte(nil), childObject...)
	}
	maxObject := 5
	for number := range objects {
		if number > maxObject {
			maxObject = number
		}
	}
	var data bytes.Buffer
	data.WriteString("%PDF-1.7\n")
	offsets := make([]int, maxObject+1)
	for number := 1; number <= maxObject; number++ {
		object, exists := objects[number]
		if !exists {
			continue
		}
		offsets[number] = data.Len()
		data.Write(object)
	}
	xrefOffset := data.Len()
	fmt.Fprintf(&data, "xref\n0 %d\n", maxObject+1)
	data.WriteString("0000000000 65535 f \n")
	for number := 1; number <= maxObject; number++ {
		if offsets[number] == 0 {
			data.WriteString("0000000000 00000 f \n")
			continue
		}
		fmt.Fprintf(&data, "%010d 00000 n \n", offsets[number])
	}
	fmt.Fprintf(&data, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", maxObject+1, xrefOffset)
	return data.Bytes()
}


func TestBuildPageCombinedDisplayListIncludesRecursiveFormImages(t *testing.T) {
	image := []byte{0x12, 0x80, 0xf0}
	imageObject := bytes.NewBuffer(nil)
	fmt.Fprintf(imageObject, "6 0 obj\\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\\nstream\\n", len(image))
	imageObject.Write(image)
	imageObject.WriteString("\\nendstream\\nendobj\\n")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /XObject << /Inner 6 0 R >> >>",
		[]byte("/Inner Do"),
		imageObject.Bytes(),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	list, err := doc.BuildPageCombinedDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 128)
	if err != nil {
		t.Fatal(err)
	}
	var images int
	for _, command := range list.Commands {
		if command.Kind != display.KindImage {
			continue
		}
		images++
		if command.Image == nil || !command.PreserveActiveClips || len(command.ActiveClips) != 1 {
			t.Fatalf("combined Form image command lost pixels or Form clip: %+v", command)
		}
	}
	if images != 1 {
		t.Fatalf("combined Form image command count = %d, want 1; commands=%+v", images, list.Commands)
	}
}
