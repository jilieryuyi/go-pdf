package font

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

// TrueTypeGlyphExpansionOptions bounds recursive composite-glyph expansion.
// Non-positive values select conservative defaults.
type TrueTypeGlyphExpansionOptions struct {
	MaxGlyphBytes int
	MaxPoints int
	MaxContours int
	MaxInstructionBytes int
	MaxComponentsPerGlyph int
	MaxDepth int
	MaxTotalComponents int
	MaxTotalPoints int
}

const (
	defaultTrueTypeMaxCompositeDepth = 32
	defaultTrueTypeMaxTotalComponents = 1 << 16
)

// ExpandTrueTypeGlyph loads a glyph and recursively expands composite
// components into one simple-glyph point/contour representation. Component
// transforms are applied before placement; point-matching arguments align a
// transformed child point with an already assembled parent point.
func ExpandTrueTypeGlyph(sfnt *SFNT, loca *TrueTypeLoca, gid uint16, opts TrueTypeGlyphExpansionOptions) (*TrueTypeGlyph, error) {
	if sfnt == nil || loca == nil {
		return nil, fmt.Errorf("TrueType glyph expansion requires SFNT and loca")
	}
	opts = normalizeTrueTypeGlyphExpansionOptions(opts)

	state := trueTypeExpansionState{
		sfnt: sfnt,
		loca: loca,
		opts: opts,
		active: make(map[uint16]bool),
	}
	return state.expand(gid, 0)
}

func normalizeTrueTypeGlyphExpansionOptions(opts TrueTypeGlyphExpansionOptions) TrueTypeGlyphExpansionOptions {
	if opts.MaxGlyphBytes <= 0 { opts.MaxGlyphBytes = defaultTrueTypeMaxGlyphBytes }
	if opts.MaxPoints <= 0 { opts.MaxPoints = defaultTrueTypeMaxPoints }
	if opts.MaxContours <= 0 { opts.MaxContours = defaultTrueTypeMaxContours }
	if opts.MaxInstructionBytes <= 0 { opts.MaxInstructionBytes = defaultTrueTypeMaxInstructions }
	if opts.MaxComponentsPerGlyph <= 0 { opts.MaxComponentsPerGlyph = defaultTrueTypeMaxComponents }
	if opts.MaxDepth <= 0 { opts.MaxDepth = defaultTrueTypeMaxCompositeDepth }
	if opts.MaxTotalComponents <= 0 { opts.MaxTotalComponents = defaultTrueTypeMaxTotalComponents }
	if opts.MaxTotalPoints <= 0 { opts.MaxTotalPoints = defaultTrueTypeMaxPoints }
	return opts
}

type trueTypeExpansionState struct {
	sfnt *SFNT
	loca *TrueTypeLoca
	opts TrueTypeGlyphExpansionOptions
	active map[uint16]bool
	totalComponents int
	totalPoints int
}

func (s *trueTypeExpansionState) expand(gid uint16, depth int) (*TrueTypeGlyph, error) {
	if depth > s.opts.MaxDepth {
		return nil, fmt.Errorf("TrueType composite expansion exceeds depth limit %d", s.opts.MaxDepth)
	}
	if s.active[gid] {
		return nil, fmt.Errorf("TrueType composite glyph cycle detected at GID %d", gid)
	}
	if _, _, ok := s.loca.GlyphRange(gid); !ok {
		return nil, fmt.Errorf("TrueType glyph ID %d is out of range", gid)
	}
	s.active[gid] = true
	defer delete(s.active, gid)

	pointCount, compositeGlyph, preflightErr := trueTypeSimpleGlyphPointCount(s.sfnt, s.loca, gid, TrueTypeGlyphOptions{
		MaxGlyphBytes: s.opts.MaxGlyphBytes, MaxPoints: s.opts.MaxPoints, MaxContours: s.opts.MaxContours,
	})
	if preflightErr != nil {
		return nil, preflightErr
	}
	if !compositeGlyph && pointCount > s.opts.MaxTotalPoints-s.totalPoints {
		return nil, fmt.Errorf("TrueType expansion exceeds total point limit %d", s.opts.MaxTotalPoints)
	}
	var glyph *TrueTypeGlyph
	var err error
	if !compositeGlyph {
		glyph, err = ParseTrueTypeGlyph(s.sfnt, s.loca, gid, TrueTypeGlyphOptions{
			MaxGlyphBytes: s.opts.MaxGlyphBytes, MaxPoints: s.opts.MaxPoints,
			MaxContours: s.opts.MaxContours, MaxInstructionBytes: s.opts.MaxInstructionBytes,
		})
	} else {
		err = errTrueTypeCompositeGlyph
	}
	if err == nil {
		if err := validateTrueTypeGlyphBounds(glyph); err != nil {
			return nil, fmt.Errorf("validate TrueType glyph %d outline bounds: %w", gid, err)
		}
		if len(glyph.Points) > s.opts.MaxTotalPoints-s.totalPoints {
			return nil, fmt.Errorf("TrueType expansion exceeds total point limit %d", s.opts.MaxTotalPoints)
		}
		s.totalPoints += len(glyph.Points)
		return glyph, nil
	}
	if glyph != nil || !isTrueTypeCompositeUnsupported(err) {
		return nil, err
	}

	composite, err := ParseTrueTypeCompositeGlyph(s.sfnt, s.loca, gid, TrueTypeCompositeOptions{
		MaxGlyphBytes: s.opts.MaxGlyphBytes,
		MaxComponents: s.opts.MaxComponentsPerGlyph,
		MaxInstructionBytes: s.opts.MaxInstructionBytes,
	})
	if err != nil { return nil, err }
	result := &TrueTypeGlyph{
		NumberOfContours: 0,
		XMin: composite.XMin, YMin: composite.YMin,
		XMax: composite.XMax, YMax: composite.YMax,
		Composite: false,
		Instructions: composite.Instructions,
	}
	for index, component := range composite.Components {
		if s.totalComponents >= s.opts.MaxTotalComponents {
			return nil, fmt.Errorf("TrueType expansion exceeds total component limit %d", s.opts.MaxTotalComponents)
		}
		s.totalComponents++
		child, err := s.expand(component.GlyphID, depth+1)
		if err != nil {
			return nil, fmt.Errorf("expand component %d (GID %d) of glyph %d: %w", index, component.GlyphID, gid, err)
		}
		if len(child.Points) > s.opts.MaxPoints-len(result.Points) {
			return nil, fmt.Errorf("TrueType expanded glyph exceeds point limit %d", s.opts.MaxPoints)
		}
		if len(child.ContourEnds) > s.opts.MaxContours-len(result.ContourEnds) || len(child.ContourEnds) > math.MaxInt16-len(result.ContourEnds) {
			return nil, fmt.Errorf("TrueType expansion exceeds contour limit %d", s.opts.MaxContours)
		}
		base := len(result.Points)
		if base == 0 && len(result.ContourEnds) == 0 {
			// The first component can donate its freshly expanded buffers to the
			// parent. Transform in place instead of copying the entire child.
			result.Points = child.Points
			result.ContourEnds = child.ContourEnds
			err = transformTrueTypeComponentPointsInPlace(result.Points, component)
		} else {
			result.Points, err = appendTrueTypeComponentPoints(result.Points, child.Points, component)
			if err == nil {
				start := len(result.ContourEnds)
				result.ContourEnds = slices.Grow(result.ContourEnds, len(child.ContourEnds))
				result.ContourEnds = result.ContourEnds[:start+len(child.ContourEnds)]
				for i, end := range child.ContourEnds {
					absolute := base + int(end)
					if absolute > math.MaxUint16 { return nil, fmt.Errorf("TrueType expanded contour endpoint exceeds uint16") }
					result.ContourEnds[start+i] = uint16(absolute)
				}
			}
		}
		if err != nil {
			return nil, fmt.Errorf("place component %d (GID %d) of glyph %d: %w", index, component.GlyphID, gid, err)
		}
		if len(result.ContourEnds) > s.opts.MaxContours || len(result.ContourEnds) > math.MaxInt16 {
			return nil, fmt.Errorf("TrueType expansion exceeds contour limit %d", s.opts.MaxContours)
		}
	}
	result.NumberOfContours = int16(len(result.ContourEnds))
	if err := validateTrueTypeGlyphBounds(result); err != nil {
		return nil, fmt.Errorf("validate TrueType composite glyph %d outline bounds: %w", gid, err)
	}
	if len(result.Points) > s.opts.MaxPoints {
		return nil, fmt.Errorf("TrueType expanded glyph exceeds point limit %d", s.opts.MaxPoints)
	}
	return result, nil
}

func isTrueTypeCompositeUnsupported(err error) bool {
	return errors.Is(err, errTrueTypeCompositeGlyph)
}

// transformTrueTypeComponentPointsInPlace applies the first component's
// transform to a donated child buffer, avoiding a full parent-sized copy.
func transformTrueTypeComponentPointsInPlace(points []TrueTypeGlyphPoint, component TrueTypeCompositeComponent) error {
	if !component.ArgsAreXY {
		return fmt.Errorf("first component cannot use point attachment without parent points")
	}
	dx,dy:=trueTypeComponentXYOffset(component)
	for i,p:=range points {
		x:=math.Round(float64(p.X)*component.XX+float64(p.Y)*component.XY+dx)
		y:=math.Round(float64(p.X)*component.YX+float64(p.Y)*component.YY+dy)
		if !isFiniteTrueType(x)||!isFiniteTrueType(y) { return fmt.Errorf("component transform produced a non-finite coordinate") }
		if x<math.MinInt16||x>math.MaxInt16||y<math.MinInt16||y>math.MaxInt16 { return fmt.Errorf("transformed point %d exceeds int16 design-unit range",i) }
		points[i]=TrueTypeGlyphPoint{X:int16(x),Y:int16(y),OnCurve:p.OnCurve}
	}
	return nil
}

// appendTrueTypeComponentPoints transforms directly into dst without component-sized scratch slices.
func appendTrueTypeComponentPoints(dst, child []TrueTypeGlyphPoint, component TrueTypeCompositeComponent) ([]TrueTypeGlyphPoint, error) {
	if len(child) == 0 {
		return dst, nil
	}
	dx, dy := 0.0, 0.0
	if component.ArgsAreXY {
		dx, dy = trueTypeComponentXYOffset(component)
	} else {
		parentIndex, childIndex := int(component.ParentPoint), int(component.ComponentPoint)
		if parentIndex >= len(dst) || childIndex >= len(child) {
			return nil, fmt.Errorf("point-matching indices parent=%d child=%d exceed available points %d/%d", parentIndex, childIndex, len(dst), len(child))
		}
		p := child[childIndex]
		x := float64(p.X)*component.XX + float64(p.Y)*component.XY
		y := float64(p.X)*component.YX + float64(p.Y)*component.YY
		if !isFiniteTrueType(x) || !isFiniteTrueType(y) {
			return nil, fmt.Errorf("component transform produced a non-finite coordinate")
		}
		dx = float64(dst[parentIndex].X) - x
		dy = float64(dst[parentIndex].Y) - y
	}
	start := len(dst)
	dst = slices.Grow(dst, len(child))
	dst = dst[:start+len(child)]
	for i, point := range child {
		x := math.Round(float64(point.X)*component.XX + float64(point.Y)*component.XY + dx)
		y := math.Round(float64(point.X)*component.YX + float64(point.Y)*component.YY + dy)
		if !isFiniteTrueType(x) || !isFiniteTrueType(y) {
			return nil, fmt.Errorf("component transform produced a non-finite coordinate")
		}
		if x < math.MinInt16 || x > math.MaxInt16 || y < math.MinInt16 || y > math.MaxInt16 {
			return nil, fmt.Errorf("transformed point %d exceeds int16 design-unit range", i)
		}
		dst[start+i] = TrueTypeGlyphPoint{X: int16(x), Y: int16(y), OnCurve: point.OnCurve}
	}
	return dst, nil
}

func placeTrueTypeComponent(parent, child []TrueTypeGlyphPoint, component TrueTypeCompositeComponent) ([]TrueTypeGlyphPoint, error) {
	placed := make([]TrueTypeGlyphPoint, len(child))
	transformed := make([][2]float64, len(child))
	for i, point := range child {
		x := float64(point.X)*component.XX + float64(point.Y)*component.XY
		y := float64(point.X)*component.YX + float64(point.Y)*component.YY
		if !isFiniteTrueType(x) || !isFiniteTrueType(y) {
			return nil, fmt.Errorf("component transform produced a non-finite coordinate")
		}
		transformed[i] = [2]float64{x, y}
	}
	dx, dy := 0.0, 0.0
	if component.ArgsAreXY {
		dx, dy = trueTypeComponentXYOffset(component)
	} else {
		parentIndex, childIndex := int(component.ParentPoint), int(component.ComponentPoint)
		if parentIndex >= len(parent) || childIndex >= len(transformed) {
			return nil, fmt.Errorf("point-matching indices parent=%d child=%d exceed available points %d/%d", parentIndex, childIndex, len(parent), len(transformed))
		}
		dx = float64(parent[parentIndex].X) - transformed[childIndex][0]
		dy = float64(parent[parentIndex].Y) - transformed[childIndex][1]
	}
	for i, point := range child {
		x := math.Round(transformed[i][0] + dx)
		y := math.Round(transformed[i][1] + dy)
		if x < math.MinInt16 || x > math.MaxInt16 || y < math.MinInt16 || y > math.MaxInt16 {
			return nil, fmt.Errorf("transformed point %d exceeds int16 design-unit range", i)
		}
		placed[i] = TrueTypeGlyphPoint{X: int16(x), Y: int16(y), OnCurve: point.OnCurve}
	}
	return placed, nil
}

// trueTypeComponentXYOffset applies component offset flags consistently for
// integer and precise outline expansion. The caller must check ArgsAreXY.
func trueTypeComponentXYOffset(component TrueTypeCompositeComponent) (float64, float64) {
	dx, dy := float64(component.Arg1), float64(component.Arg2)
	if component.Flags&trueTypeCompositeScaledOffset != 0 {
		dx, dy = dx*component.XX+dy*component.XY, dx*component.YX+dy*component.YY
	}
	if component.Flags&trueTypeCompositeRoundXY != 0 {
		dx, dy = math.Round(dx), math.Round(dy)
	}
	return dx, dy
}

func isFiniteTrueType(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}


// validateTrueTypeGlyphBounds checks integer-coordinate expansion against the
// glyph-local header box. Precise expansion uses the same point-level predicate.
func validateTrueTypeGlyphBounds(glyph *TrueTypeGlyph) error {
	if glyph == nil {
		return fmt.Errorf("TrueType glyph is nil")
	}
	for index, point := range glyph.Points {
		if err := validateTrueTypePointBounds(float64(point.X), float64(point.Y), glyph.XMin, glyph.YMin, glyph.XMax, glyph.YMax); err != nil {
			return fmt.Errorf("point %d: %w", index, err)
		}
	}
	return nil
}

// validateTrueTypePointBounds is shared by integer and precise glyph expansion.
func validateTrueTypePointBounds(x, y float64, xMin, yMin, xMax, yMax int16) error {
	if !isFiniteTrueType(x) || !isFiniteTrueType(y) {
		return fmt.Errorf("outline point has a non-finite coordinate")
	}
	if xMin > xMax || yMin > yMax {
		return fmt.Errorf("invalid glyph bounds [%d,%d,%d,%d]", xMin, yMin, xMax, yMax)
	}
	if x < float64(xMin) || x > float64(xMax) || y < float64(yMin) || y > float64(yMax) {
		return fmt.Errorf("point at (%g,%g) lies outside glyph bounds [%d,%d,%d,%d]", x, y, xMin, yMin, xMax, yMax)
	}
	return nil
}
