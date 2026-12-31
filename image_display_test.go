package pdf

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jilieryuyi/go-pdf/display"
)

type cancelOnSecondErrContext struct { context.Context; calls int }
func (c *cancelOnSecondErrContext) Err() error { c.calls++; if c.calls >= 2 { return context.Canceled }; return nil }

func TestNewPageImageRGBAContextRechecksCancellationAfterOwnershipTransfer(t *testing.T) {
	decoded := &DecodedImage{Width: 1, Height: 1, Pixels: []byte{1, 2, 3, 255}}
	ctx := &cancelOnThirdErrContext{Context: context.Background()}
	rgba, err := newPageImageRGBAContext(ctx, decoded, display.RGBAImageOptions{MaxBytes: 4})
	if !errors.Is(err, context.Canceled) { t.Fatalf("image conversion error = %v, want context.Canceled", err) }
	if rgba != nil { t.Fatal("canceled image conversion returned a retained RGBA image") }
	if decoded.Pixels != nil { t.Fatal("decoded image retained an alias after RGBA ownership transfer") }
	if ctx.calls != 3 { t.Fatalf("context Err calls = %d, want 3", ctx.calls) }
}

func TestNewPageImageRGBAContextCancelsDuringPixelCompaction(t *testing.T) {
	backing := make([]byte, (96<<10)+64)
	pixels := backing[:96<<10]
	for i := range pixels { pixels[i] = byte(i) }
	decoded := &DecodedImage{Width: len(pixels)/4, Height: 1, Pixels: pixels}
	ctx := &cancelOnThirdErrContext{Context: context.Background()}
	rgba, err := newPageImageRGBAContext(ctx, decoded, display.RGBAImageOptions{MaxBytes: len(pixels)})
	if !errors.Is(err, context.Canceled) { t.Fatalf("image conversion error = %v, want context.Canceled", err) }
	if rgba != nil { t.Fatal("canceled pixel compaction returned an RGBA image") }
	if len(decoded.Pixels) != len(pixels) || &decoded.Pixels[0] != &backing[0] {
		t.Fatal("canceled pixel compaction changed caller-owned decoded pixels")
	}
	if ctx.calls != 3 { t.Fatalf("context Err calls = %d, want 3", ctx.calls) }
}

func TestNewPageImageRGBAContextRejectsPreCanceledContextBeforeOwnershipTransfer(t *testing.T) {
	decoded := &DecodedImage{Width: 1, Height: 1, Pixels: []byte{1, 2, 3, 255}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rgba, err := newPageImageRGBAContext(ctx, decoded, display.RGBAImageOptions{MaxBytes: 4})
	if !errors.Is(err, context.Canceled) { t.Fatalf("image conversion error = %v, want context.Canceled", err) }
	if rgba != nil || decoded.Pixels == nil { t.Fatal("pre-canceled conversion changed pixel ownership") }
}
func TestBuildPageImageDisplayListContextHonorsPreCanceledContextBeforeTracing(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = doc.BuildPageImageDisplayListContext(ctx, -1, ContentParseOptions{}, ImageXObjectOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled request error = %v, want context.Canceled before page tracing", err)
	}
}

type cancelAfterFirstErrContext struct {
	context.Context
	calls int
}

func (c *cancelAfterFirstErrContext) Err() error {
	c.calls++
	if c.calls > 1 {
		return context.Canceled
	}
	return nil
}

func TestBuildPageImageDisplayListContextRechecksCancellationAfterTracing(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx := &cancelAfterFirstErrContext{Context: context.Background()}
	_, err = doc.BuildPageImageDisplayListContext(ctx, 0, ContentParseOptions{}, ImageXObjectOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("request error = %v, want context.Canceled after page tracing", err)
	}
	if ctx.calls != 3 {
		t.Fatalf("context Err calls = %d, want preflight, context-aware trace, and post-trace checks", ctx.calls)
	}
}


type cancelOnThirdErrContext struct {
	context.Context
	calls int
}

func (c *cancelOnThirdErrContext) Err() error {
	c.calls++
	if c.calls >= 3 {
		return context.Canceled
	}
	return nil
}

func TestBuildPageImageDisplayListContextRechecksCancellationBeforeReturning(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx := &cancelOnThirdErrContext{Context: context.Background()}
	list, err := doc.BuildPageImageDisplayListContext(ctx, 0, ContentParseOptions{}, ImageXObjectOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("request error = %v, want context.Canceled at final return check", err)
	}
	if list != nil {
		t.Fatal("canceled page image build returned a partial DisplayList")
	}
	if ctx.calls != 4 {
		t.Fatalf("context Err calls = %d, want preflight, context-aware trace, post-trace, and final checks", ctx.calls)
	}
}

func TestBuildPageImageDisplayListContextCancelsDuringPageRootDecode(t *testing.T) {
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
		Context:   context.Background(),
		budget:    doc.budget,
		threshold: 1 << 16,
	}
	_, err = doc.BuildPageImageDisplayListContext(
		ctx, 0, ContentParseOptions{MaxDecodedBytes: 2 << 20}, ImageXObjectOptions{},
	)
	if err != context.Canceled {
		t.Fatalf("page image display build error = %v, want context.Canceled during page-root decode", err)
	}
	if !ctx.observed {
		t.Fatal("context was not checked while the page decoded-byte lease was held")
	}
	if active := doc.budget.ActiveTasks(); active != 0 {
		t.Fatalf("active document tasks after canceled page-root trace = %d, want 0", active)
	}
}
