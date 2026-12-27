package display

import (
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/geometry"
)

const (
	// DefaultMaxGlyphPathSegments bounds the flattened output of one glyph.
	DefaultMaxGlyphPathSegments = 1 << 16
	maxGlyphQuadraticDepth      = 32
)

// Flatten converts a quadratic glyph outline into the polyline representation
// used by the path rasterizers. tolerance is the maximum accepted control-point
// distance from each emitted chord, in the same user-space units as Segments.
// maxSegments bounds all emitted line edges, including contour closures; a
// non-positive value selects DefaultMaxGlyphPathSegments. The returned Path
// preserves the glyph's fill/stroke intent. Stroke style remains the caller's
// graphics-state responsibility and must be populated before stroke rasterizing.
func (g *Glyph) Flatten(tolerance float64, maxSegments int) (*Path, error) {
	if g == nil {
		return nil, fmt.Errorf("glyph is nil")
	}
	if !finiteGlyphPathValue(tolerance) || tolerance <= 0 {
		return nil, fmt.Errorf("glyph flattening tolerance must be finite and positive")
	}
	if maxSegments <= 0 {
		maxSegments = DefaultMaxGlyphPathSegments
	}

	result := &Path{Fill: g.Fill, Stroke: g.Stroke}
	var current geometry.Point
	var active bool
	used := 0
	charge := func() error {
		if used >= maxSegments {
			return fmt.Errorf("glyph outline exceeds segment limit %d", maxSegments)
		}
		used++
		return nil
	}
	for i, segment := range g.Segments {
		switch segment.Kind {
		case GlyphMove:
			if active {
				return nil, fmt.Errorf("glyph segment %d starts a contour before closing the previous contour", i)
			}
			if !finiteGlyphPathPoint(segment.End) {
				return nil, fmt.Errorf("glyph segment %d has a non-finite move point", i)
			}
			result.Contours = append(result.Contours, Contour{Points: []geometry.Point{segment.End}})
			current = segment.End
			active = true
		case GlyphLine:
			if !active {
				return nil, fmt.Errorf("glyph segment %d draws outside a contour", i)
			}
			if !finiteGlyphPathPoint(segment.End) {
				return nil, fmt.Errorf("glyph segment %d has a non-finite line endpoint", i)
			}
			if err := charge(); err != nil {
				return nil, err
			}
			last := len(result.Contours) - 1
			result.Contours[last].Points = append(result.Contours[last].Points, segment.End)
			current = segment.End
		case GlyphQuadratic:
			if !active {
				return nil, fmt.Errorf("glyph segment %d draws outside a contour", i)
			}
			if !finiteGlyphPathPoint(segment.Control) || !finiteGlyphPathPoint(segment.End) {
				return nil, fmt.Errorf("glyph segment %d has non-finite quadratic geometry", i)
			}
			last := len(result.Contours) - 1
			points, err := flattenGlyphQuadratic(current, segment.Control, segment.End, tolerance, maxSegments-used)
			if err != nil {
				return nil, fmt.Errorf("glyph segment %d: %w", i, err)
			}
			used += len(points)
			result.Contours[last].Points = append(result.Contours[last].Points, points...)
			current = segment.End
		case GlyphClose:
			if !active {
				return nil, fmt.Errorf("glyph segment %d closes outside a contour", i)
			}
			if err := charge(); err != nil {
				return nil, err
			}
			result.Contours[len(result.Contours)-1].Closed = true
			active = false
		default:
			return nil, fmt.Errorf("glyph segment %d has unknown kind %d", i, segment.Kind)
		}
	}
	if active {
		return nil, fmt.Errorf("glyph outline ends with an open contour")
	}
	return result, nil
}

type glyphQuadratic struct {
	start, control, end geometry.Point
	depth               int
}

func flattenGlyphQuadratic(start, control, end geometry.Point, tolerance float64, budget int) ([]geometry.Point, error) {
	if budget <= 0 {
		return nil, fmt.Errorf("glyph outline segment budget exceeded")
	}
	stack := []glyphQuadratic{{start: start, control: control, end: end}}
	points := make([]geometry.Point, 0, min(budget, 16))
	for len(stack) > 0 {
		last := len(stack) - 1
		curve := stack[last]
		stack = stack[:last]
		if glyphControlDistance(curve.start, curve.control, curve.end) <= tolerance {
			if len(points) >= budget {
				return nil, fmt.Errorf("glyph outline segment budget exceeded")
			}
			points = append(points, curve.end)
			continue
		}
		if curve.depth >= maxGlyphQuadraticDepth {
			return nil, fmt.Errorf("quadratic flattening exceeded subdivision depth %d", maxGlyphQuadraticDepth)
		}
		midpoint := func(a, b geometry.Point) geometry.Point {
			return geometry.Point{X: a.X/2 + b.X/2, Y: a.Y/2 + b.Y/2}
		}
		leftControl := midpoint(curve.start, curve.control)
		rightControl := midpoint(curve.control, curve.end)
		middle := midpoint(leftControl, rightControl)
		// Push right first so the left half is emitted first.
		stack = append(stack,
			glyphQuadratic{start: middle, control: rightControl, end: curve.end, depth: curve.depth + 1},
			glyphQuadratic{start: curve.start, control: leftControl, end: middle, depth: curve.depth + 1},
		)
		if len(stack)+len(points) > budget+maxGlyphQuadraticDepth {
			return nil, fmt.Errorf("glyph outline subdivision exceeds segment budget %d", budget)
		}
	}
	return points, nil
}

func glyphControlDistance(start, control, end geometry.Point) float64 {
	dx, dy := end.X-start.X, end.Y-start.Y
	lengthSquared := dx*dx + dy*dy
	if lengthSquared == 0 {
		return math.Hypot(control.X-start.X, control.Y-start.Y)
	}
	t := ((control.X-start.X)*dx + (control.Y-start.Y)*dy) / lengthSquared
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	nearestX, nearestY := start.X+t*dx, start.Y+t*dy
	return math.Hypot(control.X-nearestX, control.Y-nearestY)
}

func finiteGlyphPathValue(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func finiteGlyphPathPoint(point geometry.Point) bool {
	return finiteGlyphPathValue(point.X) && finiteGlyphPathValue(point.Y)
}
