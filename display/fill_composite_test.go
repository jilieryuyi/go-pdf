package display

import (
	"reflect"
	"testing"
)

func TestCompositeFillMaskRGBAOpaqueSource(t *testing.T) {
	dst := []byte{10, 20, 30, 255, 1, 2, 3, 255}
	mask := []byte{255, 0}
	if err := CompositeFillMaskRGBA(dst, mask, RGBAColor{R:200, G:100, B:50, A:255}); err != nil {
		t.Fatal(err)
	}
	want := []byte{200, 100, 50, 255, 1, 2, 3, 255}
	if !reflect.DeepEqual(dst, want) {
		t.Fatalf("composite=%v, want %v", dst, want)
	}
}

func TestCompositeFillMaskRGBAFractionalCoverage(t *testing.T) {
	dst := []byte{0, 0, 0, 0}
	if err := CompositeFillMaskRGBA(dst, []byte{128}, RGBAColor{R:255, G:64, B:0, A:255}); err != nil {
		t.Fatal(err)
	}
	want := []byte{255, 64, 0, 128}
	if !reflect.DeepEqual(dst, want) {
		t.Fatalf("half-covered transparent pixel=%v, want %v", dst, want)
	}
}

func TestCompositeFillMaskRGBACompositesOverTranslucentDestination(t *testing.T) {
	dst := []byte{0, 0, 255, 128}
	if err := CompositeFillMaskRGBA(dst, []byte{128}, RGBAColor{R:255, G:0, B:0, A:128}); err != nil {
		t.Fatal(err)
	}
	// Source alpha is approximately 64/255 after coverage. The output is
	// straight-alpha red-over-blue, with alpha approximately 160/255.
	if dst[0] < 101 || dst[0] > 103 || dst[1] != 0 || dst[2] < 152 || dst[2] > 154 || dst[3] < 159 || dst[3] > 161 {
		t.Fatalf("translucent source-over result=%v", dst)
	}
}

func TestCompositeFillMaskRGBAZeroAlphaAndCoverageAreNoOps(t *testing.T) {
	original := []byte{7, 8, 9, 10, 11, 12, 13, 14}
	for _, source := range []RGBAColor{{R:255, G:255, B:255, A:0}, {R:255, G:255, B:255, A:255}} {
		dst := append([]byte(nil), original...)
		if err := CompositeFillMaskRGBA(dst, []byte{255, 0}, source); err != nil {
			t.Fatal(err)
		}
		if source.A == 0 && !reflect.DeepEqual(dst, original) {
			t.Fatalf("transparent source changed destination: %v", dst)
		}
		if source.A != 0 && !reflect.DeepEqual(dst[4:], original[4:]) {
			t.Fatalf("zero-coverage pixel changed: %v", dst)
		}
	}
}

func TestCompositeFillMaskRGBAValidatesDestinationLength(t *testing.T) {
	for _, dst := range [][]byte{nil, make([]byte, 3), make([]byte, 5)} {
		if err := CompositeFillMaskRGBA(dst, []byte{255}, RGBAColor{A:255}); err == nil {
			t.Fatalf("accepted destination length %d", len(dst))
		}
	}
	if err := CompositeFillMaskRGBA(nil, nil, RGBAColor{}); err != nil {
		t.Fatalf("empty mask should be valid: %v", err)
	}
}
