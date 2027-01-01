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


func TestTrueTypeGlyphPathDegenerateContours(t *testing.T) {
	tests := []struct {
		name   string
		points []TrueTypeGlyphPoint
		want   []TrueTypePathSegmentKind
	}{
		{name: "single on-curve point", points: []TrueTypeGlyphPoint{{X: 7, Y: -3, OnCurve: true}}, want: []TrueTypePathSegmentKind{TrueTypePathMove, TrueTypePathClose}},
		{name: "single off-curve point", points: []TrueTypeGlyphPoint{{X: 7, Y: -3, OnCurve: false}}, want: []TrueTypePathSegmentKind{TrueTypePathMove, TrueTypePathQuadratic, TrueTypePathClose}},
		{
			name: "coincident on-curve points",
			points: []TrueTypeGlyphPoint{
				{X: 4, Y: 9, OnCurve: true},
				{X: 4, Y: 9, OnCurve: true},
				{X: 4, Y: 9, OnCurve: true},
			},
			want: []TrueTypePathSegmentKind{TrueTypePathMove, TrueTypePathClose},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			glyph := &TrueTypeGlyph{NumberOfContours: 1, Points: tt.points, ContourEnds: []uint16{uint16(len(tt.points) - 1)}}
			path, err := TrueTypeGlyphPath(glyph)
			if err != nil {
				t.Fatal(err)
			}
			if len(path.Segments) != len(tt.want) {
				t.Fatalf("got %d segments; want %d: %+v", len(path.Segments), len(tt.want), path.Segments)
			}
			for i, kind := range tt.want {
				if path.Segments[i].Kind != kind {
					t.Fatalf("segment %d kind = %d; want %d", i, path.Segments[i].Kind, kind)
				}
			}
		})
	}
}

func FuzzTrueTypeGlyphPath(f *testing.F) {
	f.Add([]byte{1, 3, 0, 0, 1, 10, 0, 0, 10, 10, 1, 2})
	f.Add([]byte{1, 1, 7, 9, 0, 0})
	f.Add([]byte{0, 0})
	f.Add([]byte{2, 2, 1, 2, 1, 3, 4, 0, 5, 6, 1})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 256 {
			data = data[:256]
		}
		pointCount := 0
		if len(data) > 2 {
			pointCount = (len(data) - 2) / 3
			if pointCount > 32 {
				pointCount = 32
			}
		}
		points := make([]TrueTypeGlyphPoint, pointCount)
		for i := range points {
			offset := 2 + i*3
			points[i] = TrueTypeGlyphPoint{X: int16(int8(data[offset])), Y: int16(int8(data[offset+1])), OnCurve: data[offset+2]&1 != 0}
		}

		contourCount := 0
		if len(data) > 1 {
			contourCount = int(data[1] % 34)
		}
		if contourCount > len(data)-2-pointCount*3 {
			contourCount = len(data) - 2 - pointCount*3
		}
		if contourCount < 0 {
			contourCount = 0
		}
		ends := make([]uint16, contourCount)
		for i := range ends {
			ends[i] = uint16(data[2+pointCount*3+i])
		}

		glyph := &TrueTypeGlyph{NumberOfContours: int16(contourCount), Points: points, ContourEnds: ends}
		path, err := TrueTypeGlyphPath(glyph)
		if err != nil {
			if path != nil {
				t.Fatal("error result unexpectedly returned a path")
			}
			return
		}
		if path == nil {
			t.Fatal("successful conversion returned a nil path")
		}
		if len(path.Segments) > len(points)+2*contourCount {
			t.Fatalf("path has %d segments for %d points and %d contours", len(path.Segments), len(points), contourCount)
		}

		activeContour := false
		moves, closes := 0, 0
		for i, segment := range path.Segments {
			switch segment.Kind {
			case TrueTypePathMove:
				if activeContour {
					t.Fatalf("nested move at segment %d", i)
				}
				activeContour = true
				moves++
			case TrueTypePathLine, TrueTypePathQuadratic:
				if !activeContour {
					t.Fatalf("drawing segment outside contour at %d", i)
				}
			case TrueTypePathClose:
				if !activeContour {
					t.Fatalf("close outside contour at %d", i)
				}
				activeContour = false
				closes++
			default:
				t.Fatalf("unknown segment kind %d", segment.Kind)
			}
		}
		if activeContour || moves != contourCount || closes != contourCount {
			t.Fatalf("invalid contour structure: active=%v moves=%d closes=%d want=%d", activeContour, moves, closes, contourCount)
		}
	})
}
