package font

import (
	"math"
	"testing"
)

func TestTrueTypePathBoundsIncludesQuadraticExtrema(t *testing.T) {
	path := &TrueTypePath{Segments: []TrueTypePathSegment{
		{Kind: TrueTypePathMove, End: TrueTypePathPoint{0, 0}},
		{Kind: TrueTypePathQuadratic, Control: TrueTypePathPoint{50, 100}, End: TrueTypePathPoint{100, 0}},
		{Kind: TrueTypePathClose},
	}}
	bounds, ok := path.Bounds()
	if !ok {
		t.Fatal("expected valid path bounds")
	}
	want := TrueTypePathBounds{MinX: 0, MinY: 0, MaxX: 100, MaxY: 50}
	if bounds != want {
		t.Fatalf("bounds = %+v; want %+v", bounds, want)
	}
}

func TestTrueTypePathBoundsAcrossContours(t *testing.T) {
	path := &TrueTypePath{Segments: []TrueTypePathSegment{
		{Kind: TrueTypePathMove, End: TrueTypePathPoint{3, 4}},
		{Kind: TrueTypePathLine, End: TrueTypePathPoint{8, 9}},
		{Kind: TrueTypePathClose},
		{Kind: TrueTypePathMove, End: TrueTypePathPoint{-5, 12}},
		{Kind: TrueTypePathLine, End: TrueTypePathPoint{2, -7}},
		{Kind: TrueTypePathClose},
	}}
	bounds, ok := path.Bounds()
	if !ok {
		t.Fatal("expected valid multi-contour bounds")
	}
	want := TrueTypePathBounds{MinX: -5, MinY: -7, MaxX: 8, MaxY: 12}
	if bounds != want {
		t.Fatalf("bounds = %+v; want %+v", bounds, want)
	}
}

func TestTrueTypePathTransformPreservesFractionalCoordinates(t *testing.T) {
	path := &TrueTypePath{Segments: []TrueTypePathSegment{
		{Kind: TrueTypePathMove, End: TrueTypePathPoint{1, 2}},
		{Kind: TrueTypePathQuadratic, Control: TrueTypePathPoint{3, 4}, End: TrueTypePathPoint{5, 6}},
		{Kind: TrueTypePathClose},
	}}
	// Rotate 90 degrees, then translate by (10, -2).
	transformed, err := path.Transform(TrueTypePathTransform{A: 0, B: 1, C: -1, D: 0, E: 10, F: -2})
	if err != nil {
		t.Fatal(err)
	}
	want := []TrueTypePathSegment{
		{Kind: TrueTypePathMove, End: TrueTypePathPoint{8, -1}},
		{Kind: TrueTypePathQuadratic, Control: TrueTypePathPoint{6, 1}, End: TrueTypePathPoint{4, 3}},
		{Kind: TrueTypePathClose},
	}
	if len(transformed.Segments) != len(want) {
		t.Fatalf("got %d segments; want %d", len(transformed.Segments), len(want))
	}
	for i := range want {
		if transformed.Segments[i] != want[i] {
			t.Fatalf("segment %d = %+v; want %+v", i, transformed.Segments[i], want[i])
		}
	}
	if path.Segments[0].End != (TrueTypePathPoint{1, 2}) {
		t.Fatal("Transform mutated the source path")
	}

	fractional, err := (&TrueTypePath{Segments: []TrueTypePathSegment{
		{Kind: TrueTypePathMove, End: TrueTypePathPoint{1, 1}},
		{Kind: TrueTypePathLine, End: TrueTypePathPoint{2, 2}},
		{Kind: TrueTypePathClose},
	}}).Transform(TrueTypePathTransform{A: 0.5, D: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	if fractional.Segments[0].End != (TrueTypePathPoint{0.5, 0.5}) {
		t.Fatalf("fractional coordinate was rounded: %+v", fractional.Segments[0].End)
	}
}

func TestTrueTypePathGeometryRejectsInvalidInputs(t *testing.T) {
	if _, err := (*TrueTypePath)(nil).Transform(TrueTypePathTransform{}); err == nil {
		t.Fatal("expected nil path transform rejection")
	}
	if _, err := (&TrueTypePath{Segments: []TrueTypePathSegment{
		{Kind: TrueTypePathMove, End: TrueTypePathPoint{1, 1}},
	}}).Transform(TrueTypePathTransform{A: math.NaN(), D: 1}); err == nil {
		t.Fatal("expected non-finite matrix rejection")
	}
	if _, err := (&TrueTypePath{Segments: []TrueTypePathSegment{
		{Kind: 99},
	}}).Transform(TrueTypePathTransform{A: 1, D: 1}); err == nil {
		t.Fatal("expected unknown segment rejection")
	}
	if _, ok := (&TrueTypePath{Segments: []TrueTypePathSegment{
		{Kind: TrueTypePathLine, End: TrueTypePathPoint{1, 1}},
	}}).Bounds(); ok {
		t.Fatal("expected invalid path bounds rejection")
	}
	if _, ok := (&TrueTypePath{}).Bounds(); ok {
		t.Fatal("expected empty path to have no bounds")
	}
	if _, ok := (&TrueTypePath{Segments: []TrueTypePathSegment{
		{Kind: TrueTypePathMove, End: TrueTypePathPoint{0, 0}},
		{Kind: TrueTypePathQuadratic, Control: TrueTypePathPoint{X: math.NaN(), Y: 1}, End: TrueTypePathPoint{2, 2}},
		{Kind: TrueTypePathClose},
	}}).Bounds(); ok {
		t.Fatal("expected non-finite quadratic control point rejection")
	}
}

func TestTrueTypePathBoundsQuadraticExtremaAvoidIntermediateOverflow(t *testing.T) {
	path := &TrueTypePath{Segments: []TrueTypePathSegment{
		{Kind: TrueTypePathMove, End: TrueTypePathPoint{X: math.MaxFloat64, Y: 0}},
		{Kind: TrueTypePathQuadratic, Control: TrueTypePathPoint{X: -math.MaxFloat64, Y: 0}, End: TrueTypePathPoint{X: math.MaxFloat64, Y: 0}},
		{Kind: TrueTypePathClose},
	}}
	bounds, ok := path.Bounds()
	if !ok {
		t.Fatal("expected finite bounds for a finite quadratic")
	}
	if bounds.MinX != 0 || bounds.MaxX != math.MaxFloat64 {
		t.Fatalf("quadratic bounds = %+v; want minX=0 and maxX=MaxFloat64", bounds)
	}
}

func TestTrueTypePathTransformRecoversFiniteCancellationAfterOverflow(t *testing.T) {
	path := &TrueTypePath{Segments: []TrueTypePathSegment{
		{Kind: TrueTypePathMove, End: TrueTypePathPoint{X: 2, Y: 2}},
		{Kind: TrueTypePathLine, End: TrueTypePathPoint{X: 3, Y: 3}},
		{Kind: TrueTypePathClose},
	}}
	transformed, err := path.Transform(TrueTypePathTransform{
		A: 1e308, B: 1e308, C: -1e308, D: -1e308,
	})
	if err != nil {
		t.Fatalf("finite cancellation should be preserved: %v", err)
	}
	for i, segment := range transformed.Segments[:2] {
		if segment.End != (TrueTypePathPoint{}) {
			t.Fatalf("segment %d transformed to %+v; want origin", i, segment.End)
		}
	}
}

func TestTrueTypePathTransformCancelsEqualRoundedProductsExactly(t *testing.T) {
	path := &TrueTypePath{Segments: []TrueTypePathSegment{
		{Kind: TrueTypePathMove, End: TrueTypePathPoint{X: 1.0000000000000002, Y: 1.0000000000000002}},
		{Kind: TrueTypePathClose},
	}}
	transformed, err := path.Transform(TrueTypePathTransform{
		A: 1e16, B: 1e16, C: -1e16, D: -1e16,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := transformed.Segments[0].End
	if got != (TrueTypePathPoint{}) {
		t.Fatalf("equal opposite products should cancel exactly, got %+v", got)
	}

	translated, err := path.Transform(TrueTypePathTransform{
		A: 1e16, B: 1e16, C: -1e16, D: -1e16, E: 2, F: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := translated.Segments[0].End; got != (TrueTypePathPoint{X: 2, Y: 2}) {
		t.Fatalf("translation after exact cancellation = %+v; want {2 2}", got)
	}
}

func TestTrueTypePathTransformPreservesCancellationResidual(t *testing.T) {
	path := &TrueTypePath{Segments: []TrueTypePathSegment{
		{Kind: TrueTypePathMove, End: TrueTypePathPoint{X: 1.0000000000000002, Y: 1.0}},
		{Kind: TrueTypePathClose},
	}}
	transformed, err := path.Transform(TrueTypePathTransform{
		A: 1e16, B: 1e16, C: -1e16, D: -1e16,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := math.FMA(1e16, 1.0000000000000002, -1e16)
	got := transformed.Segments[0].End
	if got.X != want || got.Y != want {
		t.Fatalf("transformed point = %+v; want cancellation residual %.17g", got, want)
	}
	if want == 2 {
		t.Fatal("test setup did not expose the lost product residual")
	}
}

