package pdf

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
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
	if command.ContentOffset != 0 {
		t.Fatalf("Form image page invocation offset = %d, want 0", command.ContentOffset)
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
