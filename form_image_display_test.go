package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/font"
)

type cancelOnSecondFormImageErrContext struct { context.Context; calls int }
func (c *cancelOnSecondFormImageErrContext) Err() error { c.calls++; if c.calls >= 2 { return context.Canceled }; return nil }

func TestFormImageDisplayCommandContextReleasesCanceledOwnershipTransfer(t *testing.T) {
	decoded := &DecodedImage{Width: 1, Height: 1, Pixels: []byte{10, 20, 30, 255}}
	ctx := &cancelOnSecondFormImageErrContext{Context: context.Background()}
	command, drawable, err := formImageDisplayCommandContext(ctx, decoded, geometry.Identity(), nil, 0, nil)
	if !errors.Is(err, context.Canceled) { t.Fatalf("command error = %v, want context.Canceled", err) }
	if drawable || command.Image != nil { t.Fatal("canceled Form image conversion returned a retained command") }
	if decoded.Pixels != nil { t.Fatal("decoded image retained pixel alias after ownership transfer") }
	if ctx.calls != 2 { t.Fatalf("context Err calls = %d, want 2", ctx.calls) }
}

func TestFormImageDisplayCommandContextRejectsPreCanceledContext(t *testing.T) {
	decoded := &DecodedImage{Width: 1, Height: 1, Pixels: []byte{10, 20, 30, 255}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	command, drawable, err := formImageDisplayCommandContext(ctx, decoded, geometry.Identity(), nil, 0, nil)
	if !errors.Is(err, context.Canceled) { t.Fatalf("command error = %v, want context.Canceled", err) }
	if drawable || command.Image != nil || decoded.Pixels == nil { t.Fatal("pre-canceled conversion changed image ownership") }
}
func TestFormImageContextErrorPrefersCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	parseErr := fmt.Errorf("synthetic parse failure")
	if got := formImageContextError(ctx, parseErr); !errors.Is(got, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled to take precedence", got)
	}

	ctx = context.Background()
	if got := formImageContextError(ctx, parseErr); !errors.Is(got, parseErr) {
		t.Fatalf("error = %v, want original parse error", got)
	}
}

func TestFormImageDisplayCommandReleasesTransferredPixelsOnNonDrawableTransform(t *testing.T) {
	decoded := &DecodedImage{Width: 1, Height: 1, Pixels: []byte{1, 2, 3, 4}}
	command, drawable, err := formImageDisplayCommand(decoded, geometry.Matrix{}, nil, 0, nil)
	if err != nil {
		t.Fatalf("formImageDisplayCommand() error = %v", err)
	}
	if drawable {
		t.Fatal("singular image transform unexpectedly produced a drawable command")
	}
	if decoded.Pixels != nil {
		t.Fatalf("decoder retained %d transferred pixel bytes after non-drawable return", len(decoded.Pixels))
	}
	if command.Image != nil {
		t.Fatal("non-drawable command unexpectedly retained an image")
	}
}

func TestFormImageDisplayCommandReleasesTransferredPixelsOnTransformError(t *testing.T) {
	decoded := &DecodedImage{Width: 1, Height: 1, Pixels: []byte{1, 2, 3, 4}}
	_, _, err := formImageDisplayCommand(decoded, geometry.Matrix{A: math.NaN(), D: 1}, nil, 0, nil)
	if !IsCode(err, ErrMalformedPDF) {
		t.Fatalf("non-finite image transform error = %v, want ErrMalformedPDF", err)
	}
	if decoded.Pixels != nil {
		t.Fatalf("decoder retained %d transferred pixel bytes after transform error", len(decoded.Pixels))
	}
}

func TestFormImageDisplayCommandTransfersPixelsToDrawableCommand(t *testing.T) {
	decoded := &DecodedImage{Width: 1, Height: 1, Pixels: []byte{1, 2, 3, 4}}
	command, drawable, err := formImageDisplayCommand(decoded, geometry.Identity(), nil, 0, nil)
	if err != nil {
		t.Fatalf("formImageDisplayCommand() error = %v", err)
	}
	if !drawable || command.Image == nil {
		t.Fatal("identity transform did not produce a drawable image command")
	}
	if decoded.Pixels != nil {
		t.Fatal("decoder still references pixels after ownership transfer")
	}
	got := make([]byte, 4)
	if err := display.RasterizeImageRGBA(got, command.Image, geometry.Identity(), display.Tile{Width: 1, Height: 1}); err != nil {
		t.Fatalf("rasterize transferred command image: %v", err)
	}
	if !bytes.Equal(got, []byte{1, 2, 3, 4}) {
		t.Fatalf("command image pixels = %v, want [1 2 3 4]", got)
	}
}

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

func TestBuildPageCombinedDisplayListPassesRemainingBudgetToFormImageClips(t *testing.T) {
	image := []byte{0x12, 0x80, 0xf0}
	imageObject := bytes.NewBuffer(nil)
	fmt.Fprintf(imageObject, "6 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n", len(image))
	imageObject.Write(image)
	imageObject.WriteString("\nendstream\nendobj\n")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /XObject << /Inner 6 0 R >> >> >>",
		[]byte("/Inner Do"),
		imageObject.Bytes(),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	builders := []struct {
		name  string
		build func(int) (*display.List, error)
	}{
		{"user space", func(limit int) (*display.List, error) {
			return doc.BuildPageCombinedDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, limit)
		}},
		{"display space", func(limit int) (*display.List, error) {
			return doc.BuildPageCombinedDisplayListForDisplay(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, limit)
		}},
	}
	for _, builder := range builders {
		t.Run(builder.name, func(t *testing.T) {
			if _, err := builder.build(7); !IsCode(err, ErrResourceLimit) {
				t.Fatalf("one-under Form image clip budget error = %v, want ErrResourceLimit", err)
			}
			list, err := builder.build(8)
			if err != nil {
				t.Fatalf("exact Form image clip budget: %v", err)
			}
			if list.Len() != 1 || list.Commands[0].Kind != display.KindImage {
				t.Fatalf("combined commands = %#v, want one image", list.Commands)
			}
			if got := displayClipRegionsSegmentCount(list.Commands[0].ActiveClips); got != 4 {
				t.Fatalf("retained Form BBox clip segments = %d, want 4", got)
			}
		})
	}
}

func TestBuildPageCombinedDisplayListInterleavesFormPathsAndImages(t *testing.T) {
	image := []byte{0x12, 0x80, 0xf0}
	imageObject := bytes.NewBuffer(nil)
	fmt.Fprintf(imageObject, "6 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n", len(image))
	imageObject.Write(image)
	imageObject.WriteString("\nendstream\nendobj\n")
	payload := []byte("1 1 m 2 1 l 2 2 l f /PageImage Do 3 3 m 4 3 l 4 4 l f")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] >>",
		payload,
		imageObject.Bytes(),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	list, err := doc.BuildPageCombinedDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 256)
	if err != nil {
		t.Fatal(err)
	}
	if list.Len() != 3 {
		t.Fatalf("combined command count = %d, want path/image/path", list.Len())
	}
	want := []display.Kind{display.KindPath, display.KindImage, display.KindPath}
	for i, kind := range want {
		if list.Commands[i].Kind != kind {
			t.Fatalf("combined command %d kind = %v, want %v", i, list.Commands[i].Kind, kind)
		}
		if len(list.Commands[i].PaintOrder) != 2 {
			t.Fatalf("combined command %d paint-order key = %v, want page/Form offsets", i, list.Commands[i].PaintOrder)
		}
	}
	if !(list.Commands[0].PaintOrder[1] < list.Commands[1].PaintOrder[1] && list.Commands[1].PaintOrder[1] < list.Commands[2].PaintOrder[1]) {
		t.Fatalf("combined Form paint order = %#v", list.Commands)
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

func TestBuildPageFormImageDisplayListChecksCancellationBeforeTracing(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = doc.BuildPageFormImageDisplayListContext(ctx, -1, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16)
	if err != context.Canceled {
		t.Fatalf("pre-canceled request error = %v, want context.Canceled before page tracing", err)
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

type cancelDuringDecodedPageContentContext struct {
	context.Context
	budget *Budget
	threshold int64
	observed bool
}

func (ctx *cancelDuringDecodedPageContentContext) Err() error {
	if ctx.budget.Used("decoded_bytes") >= ctx.threshold {
		ctx.observed = true
		return context.Canceled
	}
	return ctx.Context.Err()
}

func TestBuildPageFormImageDisplayListContextCancelsDuringPageRootDecode(t *testing.T) {
	pagePayload := strings.Repeat("q Q ", 1<<17)
	data := formXObjectPDFForTestWithPageContent(
		pagePayload,
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>",
		[]byte("q Q"),
		nil,
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx := &cancelDuringDecodedPageContentContext{
		Context: context.Background(),
		budget: doc.budget,
		threshold: 1 << 16,
	}
	_, err = doc.BuildPageFormImageDisplayListContext(
		ctx, 0, ContentParseOptions{MaxDecodedBytes: 2 << 20},
		ImageXObjectOptions{}, 8, 16,
	)
	if err != context.Canceled {
		t.Fatalf("Form image display build error = %v, want context.Canceled during page-root decode", err)
	}
	if !ctx.observed {
		t.Fatal("context was not checked while the page decoded-byte lease was held")
	}
	if active := doc.budget.ActiveTasks(); active != 0 {
		t.Fatalf("active document tasks after canceled page-root trace = %d, want 0", active)
	}
}

type cancelOnErrCallContext struct {
	context.Context
	cancelAt int
	calls    int
}

func (c *cancelOnErrCallContext) Err() error {
	c.calls++
	if c.calls >= c.cancelAt {
		return context.Canceled
	}
	return nil
}

func TestBuildPageFormImageDisplayListRechecksCancellationAfterFormTracing(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q"))
	for _, tc := range []struct {
		name      string
		cancelAt  int
		wantCalls int
	}{
		{name: "during path tracing", cancelAt: 6, wantCalls: 7},
		{name: "during invocation traversal", cancelAt: 12, wantCalls: 13},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer doc.Close()

			ctx := &cancelOnErrCallContext{Context: context.Background(), cancelAt: tc.cancelAt}
			_, err = doc.BuildPageFormImageDisplayListContext(ctx, 0, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16)
			if err != context.Canceled {
				t.Fatalf("request error = %v, want context.Canceled", err)
			}
			if ctx.calls != tc.wantCalls {
				t.Fatalf("context Err calls = %d, want %d", ctx.calls, tc.wantCalls)
			}
		})
	}
}

func TestBuildPageFormImageDisplayListComposesNestedMatricesAndClips(t *testing.T) {
	outerPayload := []byte("0 0 8 8 re W n /Inner Do")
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
	if len(command.ActiveClips) != 3 {
		t.Fatalf("nested Form clip count = %d, want outer BBox + parent path clip + inner BBox", len(command.ActiveClips))
	}
	if len(command.PaintOrder) != 3 {
		t.Fatalf("nested image paint-order depth = %d, want page-Do/outer-Form-Do/inner-Form-image-Do", len(command.PaintOrder))
	}
	if command.PaintOrder[0] != command.ContentOffset {
		t.Fatalf("nested image paint-order root = %d, want page invocation offset %d", command.PaintOrder[0], command.ContentOffset)
	}
	if command.ActiveClips[0].Contours[0].Points[0] != (geometry.Point{X: 2, Y: 3}) {
		t.Fatalf("outer clip first point = %+v", command.ActiveClips[0].Contours[0].Points[0])
	}
	if command.ActiveClips[1].Contours[0].Points[0] != (geometry.Point{X: 2, Y: 3}) || len(command.ActiveClips[1].Contours[0].Points) != 4 {
		t.Fatalf("parent path clip = %+v", command.ActiveClips[1])
	}
	if command.ActiveClips[2].Contours[0].Points[0] != (geometry.Point{X: 9, Y: 11}) {
		t.Fatalf("inner clip first point = %+v", command.ActiveClips[2].Contours[0].Points[0])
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

func TestBuildPageCombinedDisplayListIncludesRecursiveFormImages(t *testing.T) {
	image := []byte{0x12, 0x80, 0xf0}
	imageObject := bytes.NewBuffer(nil)
	fmt.Fprintf(imageObject, "6 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n", len(image))
	imageObject.Write(image)
	imageObject.WriteString("\nendstream\nendobj\n")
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

func TestBuildPageFormImageDisplayListEnforcesAggregatePixelBudget(t *testing.T) {
	image := []byte{0x12, 0x80, 0xf0}
	imageObject := bytes.NewBuffer(nil)
	fmt.Fprintf(imageObject, "6 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n", len(image))
	imageObject.Write(image)
	imageObject.WriteString("\nendstream\nendobj\n")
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

	_, err = doc.BuildPageFormImageDisplayList(
		0,
		ContentParseOptions{},
		ImageXObjectOptions{MaxTotalPixelBytes: 3},
		8,
		16,
	)
	if !IsCode(err, ErrResourceLimit) {
		t.Fatalf("aggregate pixel budget error = %v, want resource limit", err)
	}
}

// TestBuildPageFormImageDisplayListAccountsForRepeatedImageInvocations verifies
// that each emitted invocation consumes the aggregate retained-pixel budget,
// even when multiple Do operators reference the same image object.
func TestBuildPageFormImageDisplayListAccountsForRepeatedImageInvocations(t *testing.T) {
	image := []byte{0x12, 0x80, 0xf0}
	imageObject := bytes.NewBuffer(nil)
	fmt.Fprintf(imageObject, "6 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n", len(image))
	imageObject.Write(image)
	imageObject.WriteString("\nendstream\nendobj\n")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /XObject << /Inner 6 0 R >> >>",
		[]byte("/Inner Do /Inner Do"),
		imageObject.Bytes(),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	_, err = doc.BuildPageFormImageDisplayList(
		0, ContentParseOptions{}, ImageXObjectOptions{MaxTotalPixelBytes: 7}, 8, 16,
	)
	if !IsCode(err, ErrResourceLimit) {
		t.Fatalf("two 4-byte images with a 7-byte aggregate budget: error = %v, want resource limit", err)
	}

	list, err := doc.BuildPageFormImageDisplayList(
		0, ContentParseOptions{}, ImageXObjectOptions{MaxTotalPixelBytes: 8}, 8, 16,
	)
	if err != nil {
		t.Fatalf("two 4-byte images with an 8-byte aggregate budget: %v", err)
	}
	if list.Len() != 2 {
		t.Fatalf("image command count = %d, want 2", list.Len())
	}
	for i, command := range list.Commands {
		if command.Kind != display.KindImage || command.Image == nil {
			t.Fatalf("command %d = %+v, want retained image", i, command)
		}
	}
}

func TestConsumeFormDecodedByteBudgetAggregatesSiblingAndNestedForms(t *testing.T) {
	used, err := consumeFormDecodedByteBudget(0, 4, 10, "BuildPageFormImageDisplayList")
	if err != nil {
		t.Fatalf("first Form: %v", err)
	}
	used, err = consumeFormDecodedByteBudget(used, 6, 10, "BuildPageFormImageDisplayList")
	if err != nil {
		t.Fatalf("nested/sibling Form exact budget: %v", err)
	}
	if used != 10 {
		t.Fatalf("used bytes = %d, want 10", used)
	}
	if _, err := consumeFormDecodedByteBudget(used, 1, 10, "BuildPageFormImageDisplayList"); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("one-byte-over budget error = %v, want ErrResourceLimit", err)
	}
}

func TestConsumeFormDecodedByteBudgetPreservesOperation(t *testing.T) {
	const operation = "BuildPageFormImageDisplayList"
	_, err := consumeFormDecodedByteBudget(10, 1, 10, operation)
	if err == nil {
		t.Fatal("over-budget Form image tree returned nil error")
	}
	if !strings.Contains(err.Error(), operation) {
		t.Fatalf("budget error = %q, want operation %q", err, operation)
	}
}

func TestConsumeFormDecodedByteBudgetRejectsInvalidAndOverflowingCounts(t *testing.T) {
	if _, err := consumeFormDecodedByteBudget(0, -1, 10, "BuildPageFormImageDisplayList"); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("negative decoded bytes error = %v, want ErrInvalidInput", err)
	}
	if _, err := consumeFormDecodedByteBudget(0, 1, -1, "BuildPageFormImageDisplayList"); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("negative budget error = %v, want ErrInvalidInput", err)
	}
	if _, err := consumeFormDecodedByteBudget(10, 1, 10, "BuildPageFormImageDisplayList"); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("over-limit prior usage error = %v, want ErrResourceLimit", err)
	}
	if _, err := consumeFormDecodedByteBudget(1<<63-2, 10, 1<<63-1, "BuildPageFormImageDisplayList"); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("overflowing addition error = %v, want ErrResourceLimit", err)
	}
}

func TestFormImageClipSnapshotBudgetFits(t *testing.T) {
	tests := []struct {
		name               string
		used, added, limit int
		want               bool
	}{
		{name: "empty", used: 0, added: 0, limit: 8, want: true},
		{name: "two copies fit exactly", used: 2, added: 3, limit: 8, want: true},
		{name: "one copy only does not fit", used: 2, added: 4, limit: 8, want: false},
		{name: "retained budget exhausted", used: 8, added: 0, limit: 8, want: true},
		{name: "retained budget exhausted with geometry", used: 8, added: 1, limit: 8, want: false},
		{name: "used exceeds limit", used: 9, added: 0, limit: 8, want: false},
		{name: "negative used", used: -1, added: 0, limit: 8, want: false},
		{name: "negative addition", used: 0, added: -1, limit: 8, want: false},
		{name: "negative limit", used: 0, added: 0, limit: -1, want: false},
		{name: "native integer boundary", used: 0, added: int(^uint(0) >> 1), limit: int(^uint(0) >> 1), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formImageClipSnapshotBudgetFits(tt.used, tt.added, tt.limit); got != tt.want {
				t.Fatalf("formImageClipSnapshotBudgetFits(%d, %d, %d) = %v, want %v", tt.used, tt.added, tt.limit, got, tt.want)
			}
		})
	}
}

func TestBuildPageFormImageDisplayListRestoresClipStateAfterQ(t *testing.T) {
	image := []byte{0x12, 0x80, 0xf0}
	imageObject := bytes.NewBuffer(nil)
	fmt.Fprintf(imageObject, "6 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n", len(image))
	imageObject.Write(image)
	imageObject.WriteString("\nendstream\nendobj\n")
	payload := []byte("q 0 0 5 5 re W n /Inner Do Q /Inner Do")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /XObject << /Inner 6 0 R >> >>",
		payload,
		imageObject.Bytes(),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	list, err := doc.BuildPageFormImageDisplayList(0, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16)
	if err != nil {
		t.Fatal(err)
	}
	if list.Len() != 2 {
		t.Fatalf("image command count = %d, want two invocations", list.Len())
	}
	if got := len(list.Commands[0].ActiveClips); got != 2 {
		t.Fatalf("image inside q clip count = %d, want Form BBox + path clip", got)
	}
	if got := len(list.Commands[1].ActiveClips); got != 1 {
		t.Fatalf("image after Q clip count = %d, want only restored Form BBox", got)
	}
}

// Nested Form image traversal must share the same retained path/clip geometry
// ceiling across parent and child Forms, even though only the leaf emits an image.
func TestBuildPageFormImageDisplayListSharesNestedPathGeometryLedger(t *testing.T) {
	parentPayload := formBudgetPathPayload(35000, "/Inner Do")
	childPayload := formBudgetPathPayload(35000, "/Leaf Do")
	child := bytes.NewBuffer(nil)
	fmt.Fprintf(child, "6 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 20 20] /Resources << /XObject << /Leaf 7 0 R >> >> /Length %d >>\nstream\n", len(childPayload))
	child.Write(childPayload)
	child.WriteString("\nendstream\nendobj\n")
	imageBytes := []byte{0x12, 0x80, 0xf0}
	leaf := bytes.NewBuffer(nil)
	fmt.Fprintf(leaf, "7 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n", len(imageBytes))
	leaf.Write(imageBytes)
	leaf.WriteString("\nendstream\nendobj\n")
	data := formXObjectPDFForTestWithChildObjects(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 20 20] /Resources << /XObject << /Inner 6 0 R >> >>",
		parentPayload,
		child.Bytes(),
		leaf.Bytes(),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	_, err = doc.BuildPageFormImageDisplayList(0, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16)
	if !IsCode(err, ErrResourceLimit) {
		t.Fatalf("nested Form retained path geometry error = %v, want ErrResourceLimit", err)
	}
}

// Sequential sibling Form image walks must release each child's retained path
// geometry before tracing the next sibling, while keeping the parent charged.
func TestBuildPageFormImageDisplayListReleasesSiblingPathGeometry(t *testing.T) {
	makeForm := func(objectNumber int, payload []byte, childName string, childRef int) []byte {
		object := bytes.NewBuffer(nil)
		fmt.Fprintf(object, "%d 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 20 20] /Resources << /XObject << /%s %d 0 R >> >> /Length %d >>\nstream\n",
			objectNumber, childName, childRef, len(payload))
		object.Write(payload)
		object.WriteString("\nendstream\nendobj\n")
		return object.Bytes()
	}
	makeImage := func(objectNumber int) []byte {
		image := bytes.NewBuffer(nil)
		pixels := []byte{0x12, 0x80, 0xf0}
		fmt.Fprintf(image, "%d 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n",
			objectNumber, len(pixels))
		image.Write(pixels)
		image.WriteString("\nendstream\nendobj\n")
		return image.Bytes()
	}

	parentPayload := formBudgetPathPayload(1000, "/First Do /Second Do")
	firstPayload := formBudgetPathPayload(20000, "/Leaf Do")
	secondPayload := formBudgetPathPayload(20000, "/Leaf Do")
	data := formXObjectPDFForTestWithChildObjects(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 20 20] /Resources << /XObject << /First 6 0 R /Second 8 0 R >> >>",
		parentPayload,
		makeForm(6, firstPayload, "Leaf", 7),
		makeImage(7),
		makeForm(8, secondPayload, "Leaf", 9),
		makeImage(9),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	list, err := doc.BuildPageFormImageDisplayList(0, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16)
	if err != nil {
		t.Fatalf("sequential sibling Form traversal: %v", err)
	}
	if list.Len() != 2 {
		t.Fatalf("image command count = %d, want two sibling images", list.Len())
	}
}


func TestBuildPageFormImageDisplayListRespectsInitialCombinedDashCharge(t *testing.T) {
	parentPayload := append([]byte("[2 2] 0 d "), formBudgetPathPayload(4, "/Leaf Do")...)
	imageBytes := []byte{0x12, 0x80, 0xf0}
	leaf := bytes.NewBuffer(nil)
	fmt.Fprintf(leaf, "7 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n", len(imageBytes))
	leaf.Write(imageBytes)
	leaf.WriteString("\nendstream\nendobj\n")
	data := formXObjectPDFForTestWithChildObjects(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 20 20] /Resources << /XObject << /Leaf 7 0 R >> >>",
		parentPayload,
		nil,
		leaf.Bytes(),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	_, err = doc.buildPageFormImageDisplayListContextWithInitialDashEntries(
		context.Background(), 0, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16, pathClipTrackerDashEntryBudget-1,
	)
	if !IsCode(err, ErrResourceLimit) {
		t.Fatalf("Form image trace with one entry of remaining shared dash budget = %v, want ErrResourceLimit", err)
	}
}


func TestBuildPageCombinedDisplayListEnforcesAggregatePageAndFormImagePixelBudget(t *testing.T) {
	image := []byte{0x12, 0x80, 0xf0}
	imageObject := bytes.NewBuffer(nil)
	fmt.Fprintf(imageObject, "6 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n", len(image))
	imageObject.Write(image)
	imageObject.WriteString("\nendstream\nendobj\n")
	data := formXObjectPDFForTestWithPageContent(
		"/PageImage Do /Fm1 Do",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /XObject << /Inner 6 0 R >> >>",
		[]byte("/Inner Do"),
		imageObject.Bytes(),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	builders := []struct {
		name string
		build func(int64) (*display.List, error)
	}{
		{"user space", func(budget int64) (*display.List, error) {
			return doc.buildPageCombinedDisplayListWithImageBudget(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 128, budget)
		}},
		{"display space", func(budget int64) (*display.List, error) {
			return doc.buildPageCombinedDisplayListForDisplayWithImageBudget(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 128, budget)
		}},
	}
	for _, builder := range builders {
		t.Run(builder.name, func(t *testing.T) {
			if _, err := builder.build(7); !IsCode(err, ErrResourceLimit) {
				t.Fatalf("7-byte combined page/Form image budget error = %v, want ErrResourceLimit", err)
			}
			list, err := builder.build(8)
			if err != nil {
				t.Fatalf("8-byte combined page/Form image budget: %v", err)
			}
			if got := displayListImagePixelBytes(list); got != 8 {
				t.Fatalf("combined retained image bytes = %d, want 8", got)
			}
			var images int
			for _, command := range list.Commands {
				if command.Kind == display.KindImage {
					images++
					if command.Image == nil {
						t.Fatalf("image command has no retained image: %+v", command)
					}
				}
			}
			if images != 2 {
				t.Fatalf("combined image command count = %d, want 2", images)
			}
		})
	}
}


func TestBuildPageFormImageDisplayListForDisplayContextRechecksCancellationBeforeReturning(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q"))
	openDoc := func() *Document {
		doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}

	// Use separate, identically initialized documents: the first successful
	// build populates resolver/page caches, which can change the number of
	// Context.Err calls in a second build on the same Document.
	baselineDoc := openDoc()
	baseline := &cancelOnErrCallContext{Context: context.Background(), cancelAt: 1 << 30}
	if _, err := baselineDoc.BuildPageFormImageDisplayListForDisplayContext(baseline, 0, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16); err != nil {
		baselineDoc.Close()
		t.Fatalf("baseline build error = %v", err)
	}
	if err := baselineDoc.Close(); err != nil {
		t.Fatal(err)
	}

	doc := openDoc()
	defer doc.Close()
	ctx := &cancelOnErrCallContext{Context: context.Background(), cancelAt: baseline.calls}
	list, err := doc.BuildPageFormImageDisplayListForDisplayContext(ctx, 0, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16)
	if err != context.Canceled {
		t.Fatalf("request error = %v after %d Context.Err calls (baseline %d), want context.Canceled at final display-transform check", err, ctx.calls, baseline.calls)
	}
	if list != nil {
		t.Fatal("canceled display-space Form image build returned a partial DisplayList")
	}
	if ctx.calls != baseline.calls {
		t.Fatalf("context Err calls = %d, want %d", ctx.calls, baseline.calls)
	}
}

func TestBuildPageFormImageDisplayListForDisplayContextHonorsPreCanceledContextBeforePageLookup(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	list, err := doc.BuildPageFormImageDisplayListForDisplayContext(ctx, -1, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("request error = %v, want context.Canceled before invalid page lookup", err)
	}
	if list != nil {
		t.Fatal("pre-canceled display-space Form image build returned a DisplayList")
	}
}


type cancelAtFormImageHelperErrContext struct {
	context.Context
	calls int
	cancelAt int
}

func (c *cancelAtFormImageHelperErrContext) Err() error {
	c.calls++
	if c.calls >= c.cancelAt { return context.Canceled }
	return nil
}

func TestDisplayClipRegionsFromPathClipsContextCancelsDuringFlatten(t *testing.T) {
	segments := make([]PathSegment, 128)
	segments[0] = PathSegment{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}}
	for i := 1; i < len(segments); i++ {
		segments[i] = PathSegment{Kind: PathLine, Points: [3]geometry.Point{{X: float64(i), Y: 0}}}
	}
	ctx := &cancelAtFormImageHelperErrContext{Context: context.Background(), cancelAt: 5}
	clips, err := displayClipRegionsFromPathClipsContext(ctx, []PathClipRegion{{Segments: segments}}, 0.1, 256)
	if !errors.Is(err, context.Canceled) { t.Fatalf("clip conversion error = %v, want context.Canceled", err) }
	if clips != nil { t.Fatalf("canceled clip conversion returned %d regions", len(clips)) }
}

func TestDisplayClipRegionsFromPathClipsContextCancelsDuringPointCopy(t *testing.T) {
	segments := []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 1, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 2, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 3, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 4, Y: 0}}},
	}
	ctx := &cancelAtFormImageHelperErrContext{Context: context.Background(), cancelAt: 13}
	clips, err := displayClipRegionsFromPathClipsContext(ctx, []PathClipRegion{{Segments: segments}}, 0.1, 16)
	if !errors.Is(err, context.Canceled) { t.Fatalf("clip point copy error = %v, want context.Canceled after %d checks", err, ctx.calls) }
	if clips != nil { t.Fatalf("canceled clip point copy returned %d regions", len(clips)) }
}

func TestCloneFormImageClipRegionsContextCancelsDuringCommandCopy(t *testing.T) {
	points := make([]geometry.Point, 128)
	for i := range points { points[i] = geometry.Point{X: float64(i), Y: 1} }
	ctx := &cancelAtFormImageHelperErrContext{Context: context.Background(), cancelAt: 8}
	clips, err := cloneFormImageClipRegionsContext(ctx, []display.ClipRegion{{Contours: []display.Contour{{Points: points, Closed: true}}}})
	if !errors.Is(err, context.Canceled) { t.Fatalf("clip snapshot error = %v, want context.Canceled", err) }
	if clips != nil { t.Fatalf("canceled clip snapshot returned %d regions", len(clips)) }
}


func TestFormImageDisplayCommandContextPreservesCancellationDuringPixelCompaction(t *testing.T) {
	backing := make([]byte, (96<<10)+64)
	for i := range backing {
		backing[i] = byte(i)
	}
	pixels := backing[:96<<10]
	decoded := &DecodedImage{Width: (96 << 10) / 4, Height: 1, Pixels: pixels}
	ctx := &cancelAtFormImageHelperErrContext{Context: context.Background(), cancelAt: 5}
	command, drawable, err := formImageDisplayCommandContext(ctx, decoded, geometry.Identity(), nil, 0, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("command error = %v after %d checks, want context.Canceled", err, ctx.calls)
	}
	if IsCode(err, ErrResourceLimit) {
		t.Fatalf("cancellation was misclassified as a resource limit: %v", err)
	}
	if drawable || command.Image != nil {
		t.Fatal("canceled pixel compaction returned a drawable command")
	}
	if len(decoded.Pixels) != 96<<10 || decoded.Pixels[0] != 0 {
		t.Fatal("canceled pixel compaction did not retain caller ownership")
	}
}
