package font

import "fmt"

// TrueTypePathSegmentKind identifies a normalized TrueType contour command.
type TrueTypePathSegmentKind uint8

const (
	TrueTypePathMove TrueTypePathSegmentKind = iota + 1
	TrueTypePathLine
	TrueTypePathQuadratic
	TrueTypePathClose
)

// TrueTypePathSegment represents a move, line, quadratic Bézier, or close.
// Control is meaningful only for quadratic segments; End is meaningful for
// move, line, and quadratic segments.
type TrueTypePathSegment struct {
	Kind TrueTypePathSegmentKind
	Control TrueTypePathPoint
	End TrueTypePathPoint
}

// TrueTypePathPoint uses float64 so implied midpoints between off-curve
// TrueType points can be represented exactly as half design units.
type TrueTypePathPoint struct {
	X float64
	Y float64
}

// TrueTypePath contains independent, closed contours in font design units.
type TrueTypePath struct {
	Segments []TrueTypePathSegment
}

// TrueTypeGlyphPath converts a decoded simple glyph or an expanded
// composite glyph into closed quadratic contours. TrueType's implied on-curve
// midpoints between consecutive
// off-curve points are inserted as required by the outline specification.
func TrueTypeGlyphPath(glyph *TrueTypeGlyph) (*TrueTypePath, error) {
	if glyph == nil {
		return nil, fmt.Errorf("TrueType glyph is nil")
	}
	if glyph.Composite || glyph.NumberOfContours < 0 {
		return nil, fmt.Errorf("TrueType composite glyph outlines are not supported")
	}
	if len(glyph.ContourEnds) != int(glyph.NumberOfContours) {
		return nil, fmt.Errorf("TrueType glyph contour metadata does not match contour count")
	}
	path := &TrueTypePath{Segments: make([]TrueTypePathSegment, 0, len(glyph.Points)+len(glyph.ContourEnds))}
	start := 0
	for contourIndex, endValue := range glyph.ContourEnds {
		end := int(endValue)
		if end < start || end >= len(glyph.Points) {
			return nil, fmt.Errorf("TrueType contour %d endpoint %d is invalid for %d points", contourIndex, end, len(glyph.Points))
		}
		points := glyph.Points[start : end+1]
		segments, err := trueTypeContourPath(points)
		if err != nil {
			return nil, fmt.Errorf("TrueType contour %d: %w", contourIndex, err)
		}
		path.Segments = append(path.Segments, segments...)
		start = end + 1
	}
	if start != len(glyph.Points) {
		return nil, fmt.Errorf("TrueType glyph has %d unassigned trailing points", len(glyph.Points)-start)
	}
	return path, nil
}

func trueTypeContourPath(points []TrueTypeGlyphPoint) ([]TrueTypePathSegment, error) {
	if len(points) == 0 {
		return nil, fmt.Errorf("contour has no points")
	}
	toPathPoint := func(p TrueTypeGlyphPoint) TrueTypePathPoint {
		return TrueTypePathPoint{X: float64(p.X), Y: float64(p.Y)}
	}
	midpoint := func(a, b TrueTypeGlyphPoint) TrueTypePathPoint {
		return TrueTypePathPoint{
			X: (float64(a.X) + float64(b.X)) / 2,
			Y: (float64(a.Y) + float64(b.Y)) / 2,
		}
	}

	first, last := points[0], points[len(points)-1]
	startPoint := TrueTypePathPoint{}
	index := 0
	if first.OnCurve {
		startPoint = toPathPoint(first)
		index = 1
	} else if last.OnCurve {
		startPoint = toPathPoint(last)
	} else {
		startPoint = midpoint(last, first)
	}
	segments := []TrueTypePathSegment{{Kind: TrueTypePathMove, End: startPoint}}
	current := startPoint
	consumed := 0
	for consumed < len(points) {
		point := points[index%len(points)]
		if point.OnCurve {
			next := toPathPoint(point)
			if next != current {
				segments = append(segments, TrueTypePathSegment{Kind: TrueTypePathLine, End: next})
			}
			current = next
			index++
			consumed++
			continue
		}

		nextIndex := (index + 1) % len(points)
		next := points[nextIndex]
		var end TrueTypePathPoint
		advance := 1
		if next.OnCurve {
			end = toPathPoint(next)
			advance = 2
		} else {
			end = midpoint(point, next)
		}
		segments = append(segments, TrueTypePathSegment{
			Kind: TrueTypePathQuadratic,
			Control: toPathPoint(point),
			End: end,
		})
		current = end
		index += advance
		consumed += advance
	}
	if current != startPoint {
		segments = append(segments, TrueTypePathSegment{Kind: TrueTypePathLine, End: startPoint})
	}
	segments = append(segments, TrueTypePathSegment{Kind: TrueTypePathClose})
	return segments, nil
}
