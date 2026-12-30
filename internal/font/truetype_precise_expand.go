package font

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

// TrueTypePreciseGlyphPoint retains transformed design-unit coordinates as
// float64 instead of rounding each composite component to int16.
type TrueTypePreciseGlyphPoint struct {
	X, Y float64
	OnCurve bool
}

// TrueTypePreciseGlyph is the fractional-coordinate counterpart of
// TrueTypeGlyph. Contour endpoints retain the same zero-based indexing.
type TrueTypePreciseGlyph struct {
	NumberOfContours int16
	Points []TrueTypePreciseGlyphPoint
	ContourEnds []uint16
	XMin, YMin, XMax, YMax int16
	Instructions []byte
}

// TrueTypePreciseGlyphPath converts a precise glyph into closed quadratic
// contours without discarding fractional coordinates.
func TrueTypePreciseGlyphPath(glyph *TrueTypePreciseGlyph) (*TrueTypePath, error) {
	if glyph == nil {
		return nil, fmt.Errorf("TrueType precise glyph is nil")
	}
	if glyph.NumberOfContours < 0 || len(glyph.ContourEnds) != int(glyph.NumberOfContours) {
		return nil, fmt.Errorf("TrueType precise glyph contour metadata does not match contour count")
	}
	for pointIndex, point := range glyph.Points {
		if !isFiniteTrueType(point.X) || !isFiniteTrueType(point.Y) {
			return nil, fmt.Errorf("TrueType precise point %d has a non-finite coordinate", pointIndex)
		}
	}
	path := &TrueTypePath{Segments: make([]TrueTypePathSegment, 0, len(glyph.Points)+len(glyph.ContourEnds))}
	start := 0
	for contourIndex, endValue := range glyph.ContourEnds {
		end := int(endValue)
		if end < start || end >= len(glyph.Points) {
			return nil, fmt.Errorf("TrueType precise contour %d endpoint %d is invalid for %d points", contourIndex, end, len(glyph.Points))
		}
		segments, err := trueTypePreciseContourPath(glyph.Points[start:end+1])
		if err != nil {
			return nil, fmt.Errorf("TrueType precise contour %d: %w", contourIndex, err)
		}
		path.Segments = append(path.Segments, segments...)
		start = end + 1
	}
	if start != len(glyph.Points) {
		return nil, fmt.Errorf("TrueType precise glyph has %d unassigned trailing points", len(glyph.Points)-start)
	}
	return path, nil
}

// trueTypePreciseMidpoint computes a finite midpoint without overflowing
// same-sign large values or underflowing equal subnormal values.
func trueTypePreciseMidpoint(a, b float64) float64 {
	if math.Signbit(a) != math.Signbit(b) {
		return (a + b) / 2
	}
	return a + (b-a)/2
}

func trueTypePreciseContourPath(points []TrueTypePreciseGlyphPoint) ([]TrueTypePathSegment, error) {
	if len(points) == 0 {
		return nil, fmt.Errorf("contour has no points")
	}
	toPath := func(p TrueTypePreciseGlyphPoint) TrueTypePathPoint {
		return TrueTypePathPoint{X:p.X, Y:p.Y}
	}
	midpoint := func(a,b TrueTypePreciseGlyphPoint) TrueTypePathPoint {
		return TrueTypePathPoint{X: trueTypePreciseMidpoint(a.X, b.X), Y: trueTypePreciseMidpoint(a.Y, b.Y)}
	}
	first,last := points[0],points[len(points)-1]
	startPoint := TrueTypePathPoint{}
	index := 0
	if first.OnCurve {
		startPoint=toPath(first); index=1
	} else if last.OnCurve {
		startPoint=toPath(last)
	} else {
		startPoint=midpoint(last,first)
	}
	segments:=[]TrueTypePathSegment{{Kind:TrueTypePathMove,End:startPoint}}
	current:=startPoint
	consumed:=0
	for consumed<len(points) {
		point:=points[index%len(points)]
		if point.OnCurve {
			next:=toPath(point)
			if next!=current { segments=append(segments,TrueTypePathSegment{Kind:TrueTypePathLine,End:next}) }
			current=next; index++; consumed++; continue
		}
		next:=points[(index+1)%len(points)]
		end,advance:=TrueTypePathPoint{},1
		if next.OnCurve { end=toPath(next); advance=2 } else { end=midpoint(point,next) }
		segments=append(segments,TrueTypePathSegment{Kind:TrueTypePathQuadratic,Control:toPath(point),End:end})
		current=end; index+=advance; consumed+=advance
	}
	if current!=startPoint { segments=append(segments,TrueTypePathSegment{Kind:TrueTypePathLine,End:startPoint}) }
	segments=append(segments,TrueTypePathSegment{Kind:TrueTypePathClose})
	return segments,nil
}

// ExpandTrueTypeGlyphPrecise expands simple and composite glyphs while
// retaining fractional coordinates throughout nested component transforms.
// XY placement is rounded only when ROUND_XY_TO_GRID is set. Coordinates are
// bounded to avoid non-finite or unreasonable geometry from hostile fonts.
func ExpandTrueTypeGlyphPrecise(sfnt *SFNT, loca *TrueTypeLoca, gid uint16, opts TrueTypeGlyphExpansionOptions) (*TrueTypePreciseGlyph,error) {
	if sfnt==nil || loca==nil { return nil,fmt.Errorf("TrueType precise glyph expansion requires SFNT and loca") }
	if opts.MaxGlyphBytes<=0 { opts.MaxGlyphBytes=defaultTrueTypeMaxGlyphBytes }
	if opts.MaxPoints<=0 { opts.MaxPoints=defaultTrueTypeMaxPoints }
	if opts.MaxContours<=0 { opts.MaxContours=defaultTrueTypeMaxContours }
	if opts.MaxInstructionBytes<=0 { opts.MaxInstructionBytes=defaultTrueTypeMaxInstructions }
	if opts.MaxComponentsPerGlyph<=0 { opts.MaxComponentsPerGlyph=defaultTrueTypeMaxComponents }
	if opts.MaxDepth<=0 { opts.MaxDepth=defaultTrueTypeMaxCompositeDepth }
	if opts.MaxTotalComponents<=0 { opts.MaxTotalComponents=defaultTrueTypeMaxTotalComponents }
	if opts.MaxTotalPoints<=0 { opts.MaxTotalPoints=defaultTrueTypeMaxPoints }
	state:=trueTypePreciseExpansionState{sfnt:sfnt,loca:loca,opts:opts,active:make(map[uint16]bool)}
	return state.expand(gid,0)
}

type trueTypePreciseExpansionState struct {
	sfnt *SFNT
	loca *TrueTypeLoca
	opts TrueTypeGlyphExpansionOptions
	active map[uint16]bool
	totalComponents,totalPoints int
}

func (s *trueTypePreciseExpansionState) expand(gid uint16,depth int) (*TrueTypePreciseGlyph,error) {
	if depth>s.opts.MaxDepth { return nil,fmt.Errorf("TrueType precise expansion exceeds depth limit %d",s.opts.MaxDepth) }
	if s.active[gid] { return nil,fmt.Errorf("TrueType precise composite cycle at GID %d",gid) }
	if _,_,ok:=s.loca.GlyphRange(gid); !ok { return nil,fmt.Errorf("TrueType glyph ID %d is out of range",gid) }
	s.active[gid]=true; defer delete(s.active,gid)
	pointCount, compositeGlyph, preflightErr := trueTypeSimpleGlyphPointCount(s.sfnt, s.loca, gid, TrueTypeGlyphOptions{
		MaxGlyphBytes: s.opts.MaxGlyphBytes, MaxPoints: s.opts.MaxPoints, MaxContours: s.opts.MaxContours,
	})
	if preflightErr != nil {
		return nil, preflightErr
	}
	if !compositeGlyph && pointCount > s.opts.MaxTotalPoints-s.totalPoints {
		return nil, fmt.Errorf("TrueType precise expansion exceeds total point limit %d", s.opts.MaxTotalPoints)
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
	if err==nil {
		if len(glyph.Points)>s.opts.MaxTotalPoints-s.totalPoints { return nil,fmt.Errorf("TrueType precise expansion exceeds total point limit %d",s.opts.MaxTotalPoints) }
		s.totalPoints+=len(glyph.Points)
		result:=&TrueTypePreciseGlyph{NumberOfContours:glyph.NumberOfContours,ContourEnds:glyph.ContourEnds,XMin:glyph.XMin,YMin:glyph.YMin,XMax:glyph.XMax,YMax:glyph.YMax,Instructions:glyph.Instructions}
		result.Points=make([]TrueTypePreciseGlyphPoint,len(glyph.Points))
		for i,p:=range glyph.Points { result.Points[i]=TrueTypePreciseGlyphPoint{X:float64(p.X),Y:float64(p.Y),OnCurve:p.OnCurve} }
		if err := validateTrueTypePreciseGlyphBounds(result); err != nil {
			return nil, fmt.Errorf("validate TrueType glyph %d outline bounds: %w", gid, err)
		}
		return result,nil
	}
	if glyph!=nil || !errors.Is(err,errTrueTypeCompositeGlyph) { return nil,err }
	composite,err:=ParseTrueTypeCompositeGlyph(s.sfnt,s.loca,gid,TrueTypeCompositeOptions{MaxGlyphBytes:s.opts.MaxGlyphBytes,MaxComponents:s.opts.MaxComponentsPerGlyph,MaxInstructionBytes:s.opts.MaxInstructionBytes})
	if err!=nil { return nil,err }
	result:=&TrueTypePreciseGlyph{XMin:composite.XMin,YMin:composite.YMin,XMax:composite.XMax,YMax:composite.YMax,Instructions:composite.Instructions}
	for index,component:=range composite.Components {
		if s.totalComponents>=s.opts.MaxTotalComponents { return nil,fmt.Errorf("TrueType precise expansion exceeds total component limit %d",s.opts.MaxTotalComponents) }
		s.totalComponents++
		child,err:=s.expand(component.GlyphID,depth+1)
		if err!=nil { return nil,fmt.Errorf("expand precise component %d (GID %d) of glyph %d: %w",index,component.GlyphID,gid,err) }
		if len(child.Points)>s.opts.MaxPoints-len(result.Points) { return nil,fmt.Errorf("TrueType precise glyph exceeds point limit %d",s.opts.MaxPoints) }
		if len(child.ContourEnds)>s.opts.MaxContours-len(result.ContourEnds) || len(child.ContourEnds)>math.MaxInt16-len(result.ContourEnds) { return nil,fmt.Errorf("TrueType precise expansion exceeds contour limit %d",s.opts.MaxContours) }
		base:=len(result.Points)
		if base==0 && len(result.ContourEnds)==0 {
			// Reuse the first child's fresh buffers; no parent-sized copy is needed.
			result.Points=child.Points
			result.ContourEnds=child.ContourEnds
			err=transformTrueTypePreciseComponentPointsInPlace(result.Points,component)
		} else {
			result.Points,err=appendTrueTypePreciseComponentPoints(result.Points,child.Points,component)
			if err==nil {
				start:=len(result.ContourEnds)
				result.ContourEnds=slices.Grow(result.ContourEnds,len(child.ContourEnds))
				result.ContourEnds=result.ContourEnds[:start+len(child.ContourEnds)]
				for i,end:=range child.ContourEnds {
					absolute:=base+int(end)
					if absolute>math.MaxUint16 { return nil,fmt.Errorf("TrueType precise contour endpoint exceeds uint16") }
					result.ContourEnds[start+i]=uint16(absolute)
				}
			}
		}
		if err!=nil { return nil,fmt.Errorf("place precise component %d (GID %d) of glyph %d: %w",index,component.GlyphID,gid,err) }
		if len(result.ContourEnds)>s.opts.MaxContours || len(result.ContourEnds)>math.MaxInt16 { return nil,fmt.Errorf("TrueType precise expansion exceeds contour limit %d",s.opts.MaxContours) }
	}
	// Match the legacy expansion budget semantics: leaf outline points are
	// charged when decoded; composite concatenation does not charge them again.
	result.NumberOfContours=int16(len(result.ContourEnds))
	if err := validateTrueTypePreciseGlyphBounds(result); err != nil {
		return nil, fmt.Errorf("validate TrueType composite glyph %d outline bounds: %w", gid, err)
	}
	return result,nil
}

// validateTrueTypePreciseGlyphBounds ensures the decoded outline points are
// enclosed by the glyph header bbox. The check is performed after all nested
// component transforms and point-attachment translations have been applied.
func validateTrueTypePreciseGlyphBounds(glyph *TrueTypePreciseGlyph) error {
	if glyph == nil {
		return fmt.Errorf("TrueType precise glyph is nil")
	}
	for index, point := range glyph.Points {
		if err := validateTrueTypePointBounds(point.X, point.Y, glyph.XMin, glyph.YMin, glyph.XMax, glyph.YMax); err != nil {
			return fmt.Errorf("point %d: %w", index, err)
		}
	}
	return nil
}

// appendTrueTypePreciseComponentPoints writes transformed points directly
// into dst, avoiding component-sized transformed and placed scratch slices.
// transformTrueTypePreciseComponentPointsInPlace transforms a donated
// first-child point buffer without allocating a second full-size slice.
func transformTrueTypePreciseComponentPointsInPlace(points []TrueTypePreciseGlyphPoint, component TrueTypeCompositeComponent) error {
	if !component.ArgsAreXY { return fmt.Errorf("first component cannot use point attachment without parent points") }
	dx,dy:=trueTypeComponentXYOffset(component)
	for i,p:=range points {
		x:=p.X*component.XX+p.Y*component.XY+dx
		y:=p.X*component.YX+p.Y*component.YY+dy
		if !isFiniteTrueType(x)||!isFiniteTrueType(y)||math.Abs(x)>1<<30||math.Abs(y)>1<<30 { return fmt.Errorf("placed point %d has invalid or excessive coordinate",i) }
		points[i]=TrueTypePreciseGlyphPoint{X:x,Y:y,OnCurve:p.OnCurve}
	}
	return nil
}

func appendTrueTypePreciseComponentPoints(dst, child []TrueTypePreciseGlyphPoint, component TrueTypeCompositeComponent) ([]TrueTypePreciseGlyphPoint, error) {
	if len(child) == 0 { return dst, nil }
	dx,dy:=0.0,0.0
	if component.ArgsAreXY {
		dx,dy=trueTypeComponentXYOffset(component)
	} else {
		pi,ci:=int(component.ParentPoint),int(component.ComponentPoint)
		if pi>=len(dst)||ci>=len(child) { return nil,fmt.Errorf("point-matching indices parent=%d child=%d exceed available points %d/%d",pi,ci,len(dst),len(child)) }
		p:=child[ci]
		x:=p.X*component.XX+p.Y*component.XY
		y:=p.X*component.YX+p.Y*component.YY
		if !isFiniteTrueType(x)||!isFiniteTrueType(y)||math.Abs(x)>1<<30||math.Abs(y)>1<<30 { return nil,fmt.Errorf("component transform produced an invalid or excessive coordinate") }
		dx=dst[pi].X-x; dy=dst[pi].Y-y
	}
	start:=len(dst)
	dst=slices.Grow(dst,len(child))
	dst=dst[:start+len(child)]
	for i,p:=range child {
		x:=p.X*component.XX+p.Y*component.XY+dx
		y:=p.X*component.YX+p.Y*component.YY+dy
		if !isFiniteTrueType(x)||!isFiniteTrueType(y)||math.Abs(x)>1<<30||math.Abs(y)>1<<30 { return nil,fmt.Errorf("placed point %d has invalid or excessive coordinate",i) }
		dst[start+i]=TrueTypePreciseGlyphPoint{X:x,Y:y,OnCurve:p.OnCurve}
	}
	return dst,nil
}

func placeTrueTypePreciseComponent(parent,child []TrueTypePreciseGlyphPoint,component TrueTypeCompositeComponent) ([]TrueTypePreciseGlyphPoint,error) {
	transformed:=make([][2]float64,len(child))
	for i,p:=range child {
		x:=p.X*component.XX+p.Y*component.XY
		y:=p.X*component.YX+p.Y*component.YY
		if !isFiniteTrueType(x)||!isFiniteTrueType(y)||math.Abs(x)>1<<30||math.Abs(y)>1<<30 { return nil,fmt.Errorf("component transform produced an invalid or excessive coordinate") }
		transformed[i]=[2]float64{x,y}
	}
	dx,dy:=0.0,0.0
	if component.ArgsAreXY {
		dx,dy=trueTypeComponentXYOffset(component)
	} else {
		pi,ci:=int(component.ParentPoint),int(component.ComponentPoint)
		if pi>=len(parent)||ci>=len(transformed) { return nil,fmt.Errorf("point-matching indices parent=%d child=%d exceed available points %d/%d",pi,ci,len(parent),len(transformed)) }
		dx=parent[pi].X-transformed[ci][0]; dy=parent[pi].Y-transformed[ci][1]
	}
	placed:=make([]TrueTypePreciseGlyphPoint,len(child))
	for i,p:=range child {
		x,y:=transformed[i][0]+dx,transformed[i][1]+dy
		if !isFiniteTrueType(x)||!isFiniteTrueType(y)||math.Abs(x)>1<<30||math.Abs(y)>1<<30 { return nil,fmt.Errorf("placed point %d has invalid or excessive coordinate",i) }
		placed[i]=TrueTypePreciseGlyphPoint{X:x,Y:y,OnCurve:p.OnCurve}
	}
	return placed,nil
}


// ExpandTrueTypeGlyphPreciseWithMetrics combines fractional outline expansion
// with USE_MY_METRICS inheritance. The returned metric follows the same
// component-selection rules as ExpandTrueTypeGlyphWithMetrics.
func ExpandTrueTypeGlyphPreciseWithMetrics(
	sfnt *SFNT,
	loca *TrueTypeLoca,
	metrics *TrueTypeMetrics,
	gid uint16,
	opts TrueTypeGlyphExpansionOptions,
) (*TrueTypePreciseGlyph, TrueTypeGlyphMetric, error) {
	if sfnt == nil || loca == nil || metrics == nil {
		return nil, TrueTypeGlyphMetric{}, fmt.Errorf("TrueType precise metric-aware expansion requires SFNT, loca, and metrics")
	}
	if err := validateTrueTypeMetricsLoca(metrics, loca); err != nil {
		return nil, TrueTypeGlyphMetric{}, err
	}
	if _, ok := metrics.GlyphMetric(gid); !ok {
		return nil, TrueTypeGlyphMetric{}, fmt.Errorf("TrueType glyph ID %d has no horizontal metric", gid)
	}
	glyph, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, gid, opts)
	if err != nil {
		return nil, TrueTypeGlyphMetric{}, err
	}
	opts = normalizeTrueTypeGlyphExpansionOptions(opts)
	metric, err := resolveTrueTypeGlyphMetric(sfnt, loca, metrics, gid, 0, opts, true, make(map[uint16]bool))
	if err != nil { return nil, TrueTypeGlyphMetric{}, err }
	return glyph, metric, nil
}
