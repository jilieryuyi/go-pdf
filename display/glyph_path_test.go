package display

import (
	"errors"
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
	if path.StrokeWidth != 1 || path.LineCap != LineCapButt ||
		path.LineJoin != LineJoinMiter || path.MiterLimit != 10 {
		t.Fatalf("legacy flattening did not apply PDF default stroke state: %#v", path)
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

func TestGlyphFlattenReportsSegmentBudgetSentinel(t *testing.T) {
	glyph := &Glyph{Segments: []GlyphSegment{
		{Kind: GlyphMove, End: geometry.Point{X: 0, Y: 0}},
		{Kind: GlyphQuadratic, Control: geometry.Point{X: 50, Y: 100}, End: geometry.Point{X: 100, Y: 0}},
		{Kind: GlyphClose},
	}}
	if _, err := glyph.Flatten(0.001, 2); !errors.Is(err, ErrGlyphSegmentLimit) {
		t.Fatalf("budget exhaustion error = %v, want ErrGlyphSegmentLimit", err)
	}
	if _, err := glyph.Flatten(0.1, 3); !errors.Is(err, ErrGlyphSegmentLimit) {
		t.Fatalf("line/close budget exhaustion error = %v, want ErrGlyphSegmentLimit", err)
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

func TestGlyphFlattenWithOptionsCarriesStrokeGraphicsState(t *testing.T) {
	glyph := &Glyph{Stroke: true, Segments: []GlyphSegment{
		{Kind: GlyphMove, End: geometry.Point{X: 0, Y: 0}},
		{Kind: GlyphLine, End: geometry.Point{X: 10, Y: 0}},
		{Kind: GlyphClose},
	}}
	dash := []float64{3, 2}
	path, err := glyph.FlattenWithOptions(GlyphPathOptions{
		Tolerance: 0.1, MaxSegments: 16,
		StrokeWidth: 2.5, LineCap: LineCapRound, LineJoin: LineJoinBevel,
		MiterLimit: 4, DashPattern: dash, DashPhase: 1.25,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !path.Stroke || path.StrokeWidth != 2.5 || path.LineCap != LineCapRound ||
		path.LineJoin != LineJoinBevel || path.MiterLimit != 4 || path.DashPhase != 1.25 {
		t.Fatalf("stroke graphics state was not preserved: %#v", path)
	}
	if len(path.DashPattern) != 2 || path.DashPattern[0] != 3 || path.DashPattern[1] != 2 {
		t.Fatalf("dash pattern was not copied: %v", path.DashPattern)
	}
	dash[0] = 99
	if path.DashPattern[0] != 3 {
		t.Fatal("flattened path retained caller-owned dash storage")
	}
}

func TestGlyphFlattenWithOptionsRejectsInvalidStrokeState(t *testing.T) {
	glyph := &Glyph{Stroke: true, Segments: []GlyphSegment{
		{Kind: GlyphMove, End: geometry.Point{X: 0, Y: 0}},
		{Kind: GlyphLine, End: geometry.Point{X: 1, Y: 0}},
		{Kind: GlyphClose},
	}}
	tests := []struct {
		name string
		mutate func(*GlyphPathOptions)
	}{
		{"negative width", func(o *GlyphPathOptions) { o.StrokeWidth = -1 }},
		{"invalid cap", func(o *GlyphPathOptions) { o.LineCap = 99 }},
		{"invalid join", func(o *GlyphPathOptions) { o.LineJoin = 99 }},
		{"negative miter", func(o *GlyphPathOptions) { o.MiterLimit = -1 }},
		{"nan dash phase", func(o *GlyphPathOptions) { o.DashPhase = math.NaN() }},
		{"odd dash count", func(o *GlyphPathOptions) { o.DashPattern = []float64{1} }},
		{"negative dash", func(o *GlyphPathOptions) { o.DashPattern = []float64{1, -1} }},
		{"zero dash period", func(o *GlyphPathOptions) { o.DashPattern = []float64{0, 0} }},
		{"infinite dash", func(o *GlyphPathOptions) { o.DashPattern = []float64{1, math.Inf(1)} }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			options := GlyphPathOptions{Tolerance: 0.1, MaxSegments: 16, StrokeWidth: 1}
			test.mutate(&options)
			if _, err := glyph.FlattenWithOptions(options); err == nil {
				t.Fatal("expected invalid stroke state to be rejected")
			}
		})
	}
}

func TestGlyphFlattenWithOptionsAcceptsZeroWidthHairline(t *testing.T) {
	glyph := &Glyph{Stroke: true, Segments: []GlyphSegment{
		{Kind: GlyphMove, End: geometry.Point{X: 0, Y: 0}},
		{Kind: GlyphLine, End: geometry.Point{X: 1, Y: 0}},
		{Kind: GlyphClose},
	}}
	path, err := glyph.FlattenWithOptions(GlyphPathOptions{
		Tolerance: 0.1, MaxSegments: 8, StrokeWidth: 0,
		LineCap: LineCapButt, LineJoin: LineJoinMiter, MiterLimit: 10,
	})
	if err != nil {
		t.Fatalf("zero-width PDF hairline rejected: %v", err)
	}
	if !path.Stroke || path.StrokeWidth != 0 {
		t.Fatalf("hairline path state = %#v", path)
	}
}

func TestGlyphFlattenWithOptionsDoesNotRequireStrokeStateForFillOnlyGlyph(t *testing.T) {
	glyph := &Glyph{Fill: true, Segments: []GlyphSegment{
		{Kind: GlyphMove, End: geometry.Point{X: 0, Y: 0}},
		{Kind: GlyphLine, End: geometry.Point{X: 1, Y: 0}},
		{Kind: GlyphClose},
	}}
	path, err := glyph.FlattenWithOptions(GlyphPathOptions{Tolerance: 0.1, MaxSegments: 8})
	if err != nil {
		t.Fatal(err)
	}
	if !path.Fill || path.Stroke || path.StrokeWidth != 0 {
		t.Fatalf("unexpected fill-only path state: %#v", path)
	}
}

func TestGlyphFlattenCapturedStrokeUsesDisplayListStyle(t *testing.T) {
	glyph := &Glyph{
		Stroke: true, StrokeWidth: 2.5, LineCap: LineCapRound,
		LineJoin: LineJoinBevel, MiterLimit: 4,
		DashPattern: []float64{3, 2}, DashPhase: 1.25,
		Segments: []GlyphSegment{
			{Kind: GlyphMove, End: geometry.Point{X: 0, Y: 0}},
			{Kind: GlyphLine, End: geometry.Point{X: 10, Y: 0}},
			{Kind: GlyphClose},
		},
	}
	path, err := glyph.FlattenCapturedStroke(0.1, 16)
	if err != nil {
		t.Fatal(err)
	}
	if path.StrokeWidth != glyph.StrokeWidth || path.LineCap != glyph.LineCap ||
		path.LineJoin != glyph.LineJoin || path.MiterLimit != glyph.MiterLimit ||
		path.DashPhase != glyph.DashPhase || len(path.DashPattern) != 2 ||
		path.DashPattern[0] != 3 || path.DashPattern[1] != 2 {
		t.Fatalf("captured style not propagated to raster path: %#v", path)
	}
}

func TestGlyphFlattenCapturedZeroWidthStrokeUsesHairlineRasterizer(t *testing.T) {
	glyph := &Glyph{
		Stroke: true, StrokeWidth: 0,
		Segments: []GlyphSegment{
			{Kind: GlyphMove, End: geometry.Point{X: 1, Y: 1.5}},
			{Kind: GlyphLine, End: geometry.Point{X: 4, Y: 1.5}},
			{Kind: GlyphClose},
		},
	}
	path, err := glyph.FlattenCapturedStroke(0.1, 8)
	if err != nil { t.Fatal(err) }
	if path.StrokeWidth != 0 { t.Fatalf("captured hairline width = %v, want 0", path.StrokeWidth) }
	mask := make([]byte, 5*4)
	if err := RasterizePathStrokeMask(path, geometry.Identity(), Tile{Width: 5, Height: 4},
		StrokeRasterOptions{SamplesPerAxis: 4}, mask); err != nil {
		t.Fatalf("rasterize captured glyph hairline: %v", err)
	}
	if mask[1*5+2] == 0 { t.Fatalf("captured glyph hairline produced no coverage: %v", mask) }
}

func TestGlyphFlattenPreservesActiveTextClips(t *testing.T) {
	glyph := &Glyph{
		Clip: true,
		ActiveClips: []ClipRegion{{Contours: []Contour{{
			Points: []geometry.Point{{X: 0, Y: 0}, {X: 2, Y: 0}, {X: 2, Y: 2}},
			Closed: true,
		}}}},
		Segments: []GlyphSegment{
			{Kind: GlyphMove, End: geometry.Point{X: 1, Y: 1}},
			{Kind: GlyphLine, End: geometry.Point{X: 3, Y: 1}},
			{Kind: GlyphClose},
		},
	}
	path, err := glyph.Flatten(0.1, 8)
	if err != nil {
		t.Fatal(err)
	}
	if !path.Clip || !path.TextClip {
		t.Fatalf("glyph clipping intent not preserved: %#v", path)
	}
	if len(path.ActiveClips) != 1 || len(path.ActiveClips[0].Contours) != 1 {
		t.Fatalf("active clips not preserved: %#v", path.ActiveClips)
	}
	glyph.ActiveClips[0].Contours[0].Points[0].X = 99
	if path.ActiveClips[0].Contours[0].Points[0].X != 0 {
		t.Fatal("flattened path aliases glyph active clip geometry")
	}
}

