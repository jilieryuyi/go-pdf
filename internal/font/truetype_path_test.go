package font

import "testing"

func TestTrueTypeGlyphPathAllOnCurve(t *testing.T) {
	glyph := &TrueTypeGlyph{
		NumberOfContours: 1,
		Points: []TrueTypeGlyphPoint{
			{X: 0, Y: 0, OnCurve: true},
			{X: 10, Y: 0, OnCurve: true},
			{X: 10, Y: 10, OnCurve: true},
		},
		ContourEnds: []uint16{2},
	}
	path, err := TrueTypeGlyphPath(glyph)
	if err != nil {
		t.Fatal(err)
	}
	want := []TrueTypePathSegment{
		{Kind: TrueTypePathMove, End: TrueTypePathPoint{0, 0}},
		{Kind: TrueTypePathLine, End: TrueTypePathPoint{10, 0}},
		{Kind: TrueTypePathLine, End: TrueTypePathPoint{10, 10}},
		{Kind: TrueTypePathLine, End: TrueTypePathPoint{0, 0}},
		{Kind: TrueTypePathClose},
	}
	if len(path.Segments) != len(want) {
		t.Fatalf("got %d segments; want %d: %+v", len(path.Segments), len(want), path.Segments)
	}
	for i := range want {
		if path.Segments[i] != want[i] {
			t.Fatalf("segment %d = %+v; want %+v", i, path.Segments[i], want[i])
		}
	}
}

func TestTrueTypeGlyphPathImpliedMidpointAndWraparound(t *testing.T) {
	glyph := &TrueTypeGlyph{
		NumberOfContours: 1,
		Points: []TrueTypeGlyphPoint{
			{X: 0, Y: 0, OnCurve: false},
			{X: 10, Y: 0, OnCurve: false},
			{X: 10, Y: 10, OnCurve: true},
			{X: 0, Y: 10, OnCurve: false},
		},
		ContourEnds: []uint16{3},
	}
	path, err := TrueTypeGlyphPath(glyph)
	if err != nil {
		t.Fatal(err)
	}
	var quadratics []TrueTypePathSegment
	for _, segment := range path.Segments {
		if segment.Kind == TrueTypePathQuadratic {
			quadratics = append(quadratics, segment)
		}
	}
	if len(quadratics) != 3 {
		t.Fatalf("got %d quadratic segments; want 3: %+v", len(quadratics), path.Segments)
	}
	if quadratics[0].Control != (TrueTypePathPoint{0, 0}) || quadratics[0].End != (TrueTypePathPoint{5, 0}) {
		t.Fatalf("first implied segment = %+v", quadratics[0])
	}
	if quadratics[2].Control != (TrueTypePathPoint{0, 10}) || quadratics[2].End != (TrueTypePathPoint{0, 5}) {
		t.Fatalf("wraparound implied segment = %+v", quadratics[2])
	}
	if path.Segments[0].Kind != TrueTypePathMove || path.Segments[len(path.Segments)-1].Kind != TrueTypePathClose {
		t.Fatalf("contour is not explicitly closed: %+v", path.Segments)
	}
}

func TestTrueTypeGlyphPathHandlesSinglePointAndMultipleContours(t *testing.T) {
	glyph := &TrueTypeGlyph{
		NumberOfContours: 2,
		Points: []TrueTypeGlyphPoint{
			{X: 3, Y: 4, OnCurve: true},
			{X: 20, Y: 20, OnCurve: true},
			{X: 30, Y: 20, OnCurve: true},
		},
		ContourEnds: []uint16{0, 2},
	}
	path, err := TrueTypeGlyphPath(glyph)
	if err != nil {
		t.Fatal(err)
	}
	moves, closes := 0, 0
	for _, segment := range path.Segments {
		if segment.Kind == TrueTypePathMove {
			moves++
		}
		if segment.Kind == TrueTypePathClose {
			closes++
		}
	}
	if moves != 2 || closes != 2 {
		t.Fatalf("got %d moves and %d closes; want 2 each", moves, closes)
	}
}

func TestTrueTypeGlyphPathRejectsInconsistentContours(t *testing.T) {
	tests := []*TrueTypeGlyph{
		nil,
		{NumberOfContours: 1, ContourEnds: []uint16{0}},
		{NumberOfContours: 1, Points: []TrueTypeGlyphPoint{{X: 1, Y: 1, OnCurve: true}}, ContourEnds: []uint16{1}},
		{NumberOfContours: 0, Points: []TrueTypeGlyphPoint{{X: 1, Y: 1, OnCurve: true}}},
		{NumberOfContours: -1, Composite: true},
	}
	for i, glyph := range tests {
		if _, err := TrueTypeGlyphPath(glyph); err == nil {
			t.Fatalf("case %d: expected invalid glyph rejection", i)
		}
	}
}

func TestTrueTypeGlyphPathAllOffCurveAndEmptyGlyph(t *testing.T) {
	glyph := &TrueTypeGlyph{
		NumberOfContours: 1,
		Points: []TrueTypeGlyphPoint{
			{X: 0, Y: 0, OnCurve: false},
			{X: 10, Y: 0, OnCurve: false},
			{X: 10, Y: 10, OnCurve: false},
		},
		ContourEnds: []uint16{2},
	}
	path, err := TrueTypeGlyphPath(glyph)
	if err != nil {
		t.Fatal(err)
	}
	quadratics := 0
	for _, segment := range path.Segments {
		if segment.Kind == TrueTypePathQuadratic {
			quadratics++
		}
	}
	if quadratics != 3 {
		t.Fatalf("got %d quadratic segments; want 3: %+v", quadratics, path.Segments)
	}
	if path.Segments[0].Kind != TrueTypePathMove || path.Segments[len(path.Segments)-1].Kind != TrueTypePathClose {
		t.Fatalf("all-off-curve contour was not closed: %+v", path.Segments)
	}

	empty, err := TrueTypeGlyphPath(&TrueTypeGlyph{NumberOfContours: 0})
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Segments) != 0 {
		t.Fatalf("empty glyph produced %d path segments", len(empty.Segments))
	}
}
