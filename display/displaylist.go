// Package display contains the backend-neutral, page-scoped display representation.
package display

import (
	"math"

	"github.com/jilieryuyi/go-pdf/geometry"
)

type Kind uint8
const (
	KindPath Kind = iota + 1
	KindText
	KindImage
	KindForm
)

// Path and glyph geometry, active clips, and Bounds are expressed in PDF
// default user space. For those commands Transform maps user space to target
// space; for KindImage it maps image pixel-edge coordinates to target space.
type Command struct {
	Kind Kind
	Bounds geometry.Rect
	Transform geometry.Matrix
	SourceObject int64
	// ContentOffset is the page content-stream offset used to merge independent
	// page-level traces and replay page graphics-state changes.
	ContentOffset int
	// PaintOrder is a hierarchical sequence of operator offsets. The first
	// element is the page invocation offset; subsequent elements identify
	// operators within each nested Form stream. It preserves paint order across
	// independently produced Form path and image commands.
	PaintOrder []int
	Path *Path
	Glyph *Glyph
	Image *RGBAImage
	// ActiveClips are PDF default-user-space clipping regions captured at the
	// command's content offset. ClipTransform maps that space to target pixels.
	ActiveClips []ClipRegion
	// PreserveActiveClips marks producer-captured inherited clips that must
	// be intersected with, not replaced by, page-level replayed clips.
	PreserveActiveClips bool
	ClipTransform geometry.Matrix
}

// Glyph stores one resolved outline in page user space. Quadratic segments are
// preserved so vector backends do not need to approximate glyph curves.
type Glyph struct {
	FontResource string
	Code []byte
	CID uint32
	GID uint16
	Unicode string
	HasUnicode bool
	FontSize float64
	WritingMode int
	RenderingMode int
	Fill bool
	Stroke bool
	// Clip indicates that this glyph contributes its outline to the text
	// clipping path, which becomes active at the end of its BT/ET text object.
	Clip bool
	// StrokeStyle is captured from the PDF graphics state at the text-show
	// operator and expressed in the glyph's page-user-space coordinates.
	StrokeWidth float64
	LineCap int
	LineJoin int
	MiterLimit float64
	DashPattern []float64
	DashPhase float64
	// ActiveClips contains the clipping regions active when this glyph is
	// painted in a combined page display list.
	ActiveClips []ClipRegion
	Segments []GlyphSegment
}

// GlyphSegment is a move, line, quadratic Bézier, or close command.
type GlyphSegment struct {
	Kind GlyphSegmentKind
	Control geometry.Point
	End geometry.Point
}

type GlyphSegmentKind uint8

const (
	GlyphMove GlyphSegmentKind = iota + 1
	GlyphLine
	GlyphQuadratic
	GlyphClose
)

// Path stores flattened default-user-space contours and their PDF paint semantics.
type Path struct {
	Contours []Contour
	Stroke bool
	Fill bool
	EvenOdd bool
	Clip bool
	ClipEvenOdd bool
	// TextClip identifies a deferred clip command sourced from glyph outlines
	// at the end of a BT/ET text object.
	TextClip bool
	ActiveClips []ClipRegion
	StrokeWidth float64
	LineCap int
	LineJoin int
	MiterLimit float64
	DashPattern []float64
	DashPhase float64
}

// ClipRegion is a flattened member of the active clipping intersection.
type ClipRegion struct {
	Contours []Contour
	EvenOdd bool
}

func cloneClipRegions(regions []ClipRegion) []ClipRegion {
	out := make([]ClipRegion, len(regions))
	for i, region := range regions {
		out[i] = ClipRegion{Contours: make([]Contour, len(region.Contours)), EvenOdd: region.EvenOdd}
		for j, contour := range region.Contours {
			out[i].Contours[j] = Contour{Points: append([]geometry.Point(nil), contour.Points...), Closed: contour.Closed}
		}
	}
	return out
}

// Contour is an ordered polyline. Closed indicates an explicit or implicit
// closure (the latter occurs for PDF fill and clipping operations).
type Contour struct {
	Points []geometry.Point
	Closed bool
}

// List is intentionally page-scoped. Producers and backends should stream
// commands rather than materializing an entire document in memory.
type List struct { Commands []Command }

func (l *List) Append(c Command) { l.Commands = append(l.Commands, c) }
func (l *List) Len() int { return len(l.Commands) }

// ContainsFillPoint evaluates the polygonal fill using its PDF fill rule.
func (p *Path) ContainsFillPoint(point geometry.Point) bool {
	if p == nil || !p.Fill { return false }
	return geometry.ContainsPath(polygonContours(p.Contours), point, pathFillRule(p.EvenOdd))
}

// ContainsClipPoint evaluates this path's pending clipping region.
func (p *Path) ContainsClipPoint(point geometry.Point) bool {
	if p == nil || !p.Clip { return false }
	return geometry.ContainsPath(polygonContours(p.Contours), point, pathFillRule(p.ClipEvenOdd))
}

// WithinActiveClip reports whether point lies inside every captured clip region.
func (p *Path) WithinActiveClip(point geometry.Point) bool {
	if p == nil || math.IsNaN(point.X) || math.IsNaN(point.Y) || math.IsInf(point.X, 0) || math.IsInf(point.Y, 0) { return false }
	for _, region := range p.ActiveClips {
		if !geometry.ContainsPath(polygonContours(region.Contours), point, pathFillRule(region.EvenOdd)) { return false }
	}
	return true
}

// ContainsVisibleFillPoint combines the path fill test with its active clip.
func (p *Path) ContainsVisibleFillPoint(point geometry.Point) bool {
	return p != nil && p.ContainsFillPoint(point) && p.WithinActiveClip(point)
}

func polygonContours(contours []Contour) [][]geometry.Point {
	out := make([][]geometry.Point, 0, len(contours))
	for _, contour := range contours { if len(contour.Points) >= 3 { out = append(out, contour.Points) } }
	return out
}
func pathFillRule(evenOdd bool) geometry.FillRule {
	if evenOdd { return geometry.FillRuleEvenOdd }
	return geometry.FillRuleNonZero
}
