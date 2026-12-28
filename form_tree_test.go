package pdf

import (
	"bytes"
	"context"
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func TestTracePageXObjectTreeExpandsFormLocalResources(t *testing.T) {
	data := formXObjectPDFForTest(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject << /Inner 6 0 R >> >>",
		[]byte("/Inner Do"),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	got, err := doc.TracePageXObjectTree(context.Background(), 0, ContentParseOptions{}, 8, 16)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("tree invocation count = %d, want 2: %+v", len(got), got)
	}
	if got[0].ResourceName != "Fm1" || got[0].Subtype != "Form" || got[0].Depth != 1 {
		t.Fatalf("root invocation = %+v", got[0])
	}
	if got[1].ResourceName != "Inner" || got[1].Subtype != "Image" || got[1].Depth != 2 {
		t.Fatalf("nested invocation = %+v", got[1])
	}
	if got[1].ClipBBox.Min != (geometry.Point{X: 0, Y: 0}) ||
		got[1].ClipBBox.Max != (geometry.Point{X: 1, Y: 1}) {
		t.Fatalf("nested invocation BBox clip = %+v, want [0 0 1 1]", got[1].ClipBBox)
	}
	if got[1].ClipTransform != geometry.Identity() {
		t.Fatalf("nested invocation BBox transform = %+v, want identity", got[1].ClipTransform)
	}
	if got[0].ClipBBox != (geometry.Rect{}) || got[0].ClipTransform != geometry.Identity() {
		t.Fatalf("page-root invocation should not inherit a Form clip: %+v", got[0])
	}
}

func TestTracePageXObjectTreeEnforcesDepthAndObjectLimits(t *testing.T) {
	data := formXObjectPDFForTest(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject << /Inner 6 0 R >> >>",
		[]byte("/Inner Do"),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	if _, err := doc.TracePageXObjectTree(context.Background(), 0, ContentParseOptions{}, 1, 16); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("depth limit error = %v, want resource limit", err)
	}
	if _, err := doc.TracePageXObjectTree(context.Background(), 0, ContentParseOptions{}, 8, 1); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("object limit error = %v, want resource limit", err)
	}
}

func TestTracePageXObjectTreeRejectsNegativeDecodedBudgetBeforeTracing(t *testing.T) {
	data := formXObjectPDFForTest(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject << /Inner 6 0 R >> >>",
		[]byte("/Inner Do"),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	opts := ContentParseOptions{MaxDecodedBytes: -1}
	if _, err := doc.TracePageXObjectTree(context.Background(), 0, opts, 8, 16); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("negative decoded-byte budget error = %v, want invalid input", err)
	}
}
