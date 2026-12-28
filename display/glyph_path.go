package display

import (
	"errors"
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/geometry"
)

// ErrGlyphSegmentLimit marks an outline-flattening failure caused by the
// caller-provided segment budget, distinct from malformed glyph geometry.
var ErrGlyphSegmentLimit = errors.New("glyph outline segment budget exceeded")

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
// preserves the glyph's fill/stroke intent. The legacy entry point supplies PDF default stroke parameters; callers that
// need the active page graphics state should use FlattenCapturedStroke or
// FlattenWithOptions.
// GlyphPathOptions controls curve flattening and the PDF stroke state copied
// onto the resulting Path. Stroke fields are validated and copied only when
// the glyph requests stroking; a zero width is a valid PDF hairline, while
// negative/non-finite widths are rejected. Fill-only glyphs do not depend on stroke state.
type GlyphPathOptions struct {
	Tolerance float64
	MaxSegments int
	StrokeWidth float64
	LineCap int
	LineJoin int
	MiterLimit float64
	DashPattern []float64
	DashPhase float64
}

// Flatten converts a quadratic glyph outline into a path using the requested
// tolerance and segment budget. Use FlattenWithOptions when the glyph is
// stroked and its active PDF graphics-state style must be carried to the path.
func (g *Glyph) Flatten(tolerance float64, maxSegments int) (*Path, error) {
	// Preserve the legacy API's ability to produce a paintable stroked path.
	// These are the PDF default graphics-state values; callers that need the
	// actual page state should use FlattenCapturedStroke or FlattenWithOptions.
	return g.flattenWithOptions(GlyphPathOptions{
		Tolerance: tolerance, MaxSegments: maxSegments,
		StrokeWidth: 1, LineCap: LineCapButt, LineJoin: LineJoinMiter,
		MiterLimit: 10,
	}, true)
}

// FlattenWithOptions converts a glyph outline to a rasterizer-ready Path.
// The supplied stroke state is copied, never aliased, and is required only
// when Glyph.Stroke is true.
func (g *Glyph) FlattenWithOptions(options GlyphPathOptions) (*Path, error) {
	return g.flattenWithOptions(options, true)
}

// FlattenCapturedStroke converts the glyph using the stroke style captured
// from the PDF graphics state when the glyph was traced into the display list.
// It is the direct bridge from DisplayList glyph metadata to the path rasterizer.
func (g *Glyph) FlattenCapturedStroke(tolerance float64, maxSegments int) (*Path, error) {
	if g == nil {
		return nil, fmt.Errorf("glyph is nil")
	}
	return g.FlattenWithOptions(GlyphPathOptions{
		Tolerance: tolerance, MaxSegments: maxSegments,
		StrokeWidth: g.StrokeWidth, LineCap: g.LineCap, LineJoin: g.LineJoin,
		MiterLimit: g.MiterLimit, DashPattern: g.DashPattern, DashPhase: g.DashPhase,
	})
}

func (g *Glyph) flattenWithOptions(options GlyphPathOptions, requireStrokeStyle bool) (*Path, error) {
	tolerance, maxSegments := options.Tolerance, options.MaxSegments
	if g == nil {
		return nil, fmt.Errorf("glyph is nil")
	}
	if !finiteGlyphPathValue(tolerance) || tolerance <= 0 {
		return nil, fmt.Errorf("glyph flattening tolerance must be finite and positive")
	}
	if maxSegments <= 0 {
		maxSegments = DefaultMaxGlyphPathSegments
	}
	if g.Stroke && requireStrokeStyle {
		if !finiteGlyphPathValue(options.StrokeWidth) || options.StrokeWidth < 0 {
			return nil, fmt.Errorf("glyph stroke width must be finite and non-negative")
		}
		if options.LineCap < LineCapButt || options.LineCap > LineCapSquare {
			return nil, fmt.Errorf("invalid glyph stroke line cap %d", options.LineCap)
		}
		if options.LineJoin < LineJoinMiter || options.LineJoin > LineJoinBevel {
			return nil, fmt.Errorf("invalid glyph stroke line join %d", options.LineJoin)
		}
		if !finiteGlyphPathValue(options.MiterLimit) || options.MiterLimit < 0 {
			return nil, fmt.Errorf("invalid glyph stroke miter limit")
		}
		if !finiteGlyphPathValue(options.DashPhase) {
			return nil, fmt.Errorf("glyph stroke dash phase must be finite")
		}
		if len(options.DashPattern)%2 != 0 {
			return nil, fmt.Errorf("glyph stroke dash pattern must have an even number of entries")
		}
		var dashTotal float64
		for _, dash := range options.DashPattern {
			if !finiteGlyphPathValue(dash) || dash < 0 {
				return nil, fmt.Errorf("glyph stroke dash entries must be finite and non-negative")
			}
			dashTotal += dash
			if !finiteGlyphPathValue(dashTotal) {
				return nil, fmt.Errorf("glyph stroke dash pattern length overflows")
			}
		}
		if len(options.DashPattern) > 0 && dashTotal <= 0 {
			return nil, fmt.Errorf("glyph stroke dash pattern must contain a positive length")
		}
	}

	result := &Path{
		Fill: g.Fill, Stroke: g.Stroke, Clip: g.Clip, TextClip: g.Clip,
		StrokeWidth: options.StrokeWidth,
		LineCap: options.LineCap,
		LineJoin: options.LineJoin,
		MiterLimit: options.MiterLimit,
		DashPattern: append([]float64(nil), options.DashPattern...),
		DashPhase: options.DashPhase,
		ActiveClips: cloneClipRegions(g.ActiveClips),
	}
	var current geometry.Point
	var active bool
	used := 0
	charge := func() error {
		if used >= maxSegments {
			return fmt.Errorf("glyph outline exceeds segment limit %d: %w", maxSegments, ErrGlyphSegmentLimit)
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
		return nil, fmt.Errorf("glyph outline segment budget exceeded: %w", ErrGlyphSegmentLimit)
	}
	stack := []glyphQuadratic{{start: start, control: control, end: end}}
	points := make([]geometry.Point, 0, min(budget, 16))
	for len(stack) > 0 {
		last := len(stack) - 1
		curve := stack[last]
		stack = stack[:last]
		if glyphControlDistance(curve.start, curve.control, curve.end) <= tolerance {
			if len(points) >= budget {
				return nil, fmt.Errorf("glyph outline segment budget exceeded: %w", ErrGlyphSegmentLimit)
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
		// The explicit stack is depth-first and therefore bounded by the
		// subdivision depth, independent of the number of emitted edges.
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
