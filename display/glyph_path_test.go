package display

import (
	"math"
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func TestGlyphFlattenPreservesPaintAndClosesContours(t *testing.T) {
	glyph := &Glyph{
		Fill: true,
		Stroke: true,
		Segments: []GlyphSegment{
			{Kind: GlyphMove, End: geometry.Point{X: 0, Y: 0}},
			{Kind: GlyphLine, End: geometry.Point{X: 10, Y: 0}},
			{Kind: GlyphQuadratic, Control: geometry.Point{X: 12, Y: 8}, End: geometry.Point{X: 10, Y: 10}},
			{Kind: GlyphClose},
		},
	}
	path, err := glyph.Flatten(0.25, 128)
	if err != nil {
		t.Fatal(err)
	}
	if !path.Fill || !path.Stroke {
		t.Fatalf("paint flags = fill %t stroke %t", path.Fill, path.Stroke)
	}
	if len(path.Contours) != 1 || !path.Contours[0].Closed {
		t.Fatalf("flattened contours = %#v", path.Contours)
	}
	points := path.Contours[0].Points
	if len(points) < 4 || points[0] != (geometry.Point{X: 0, Y: 0}) ||
		points[1] != (geometry.Point{X: 10, Y: 0}) ||
		points[len(points)-1] != (geometry.Point{X: 10, Y: 10}) {
		t.Fatalf("unexpected flattened points: %#v", points)
	}
}

func TestGlyphFlattenHonorsSegmentBudget(t *testing.T) {
	glyph := &Glyph{Segments: []GlyphSegment{
		{Kind: GlyphMove, End: geometry.Point{X: 0, Y: 0}},
		{Kind: GlyphQuadratic, Control: geometry.Point{X: 50, Y: 100}, End: geometry.Point{X: 100, Y: 0}},
		{Kind: GlyphClose},
	}}
	if _, err := glyph.Flatten(0.001, 2); err == nil {
		t.Fatal("expected a highly curved glyph to exceed a two-edge budget")
	}
	if _, err := glyph.Flatten(0.001, 1024); err != nil {
		t.Fatalf("adequate segment budget rejected glyph: %v", err)
	}
}

func TestGlyphFlattenRejectsMalformedGeometry(t *testing.T) {
	tests := []struct {
		name string
		glyph *Glyph
		tolerance float64
	}{
		{"nil glyph", nil, 0.1},
		{"zero tolerance", &Glyph{}, 0},
		{"nan tolerance", &Glyph{}, math.NaN()},
		{"draw before move", &Glyph{Segments: []GlyphSegment{{Kind: GlyphLine, End: geometry.Point{X: 1}}}}, 0.1},
		{"open contour", &Glyph{Segments: []GlyphSegment{{Kind: GlyphMove}}}, 0.1},
		{"nested contour", &Glyph{Segments: []GlyphSegment{{Kind: GlyphMove}, {Kind: GlyphMove}}}, 0.1},
		{"nonfinite point", &Glyph{Segments: []GlyphSegment{{Kind: GlyphMove, End: geometry.Point{X: math.Inf(1)}}}}, 0.1},
		{"unknown command", &Glyph{Segments: []GlyphSegment{{Kind: 255}}}, 0.1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := test.glyph.Flatten(test.tolerance, 128); err == nil {
				t.Fatal("expected malformed glyph geometry to be rejected")
			}
		})
	}
}

func TestGlyphFlattenSupportsMultipleContours(t *testing.T) {
	glyph := &Glyph{Segments: []GlyphSegment{
		{Kind: GlyphMove, End: geometry.Point{X: 0, Y: 0}},
		{Kind: GlyphLine, End: geometry.Point{X: 1, Y: 0}},
		{Kind: GlyphClose},
		{Kind: GlyphMove, End: geometry.Point{X: 5, Y: 5}},
		{Kind: GlyphLine, End: geometry.Point{X: 6, Y: 5}},
		{Kind: GlyphClose},
	}}
	path, err := glyph.Flatten(0.1, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(path.Contours) != 2 || !path.Contours[0].Closed || !path.Contours[1].Closed {
		t.Fatalf("multi-contour result = %#v", path.Contours)
	}
}
