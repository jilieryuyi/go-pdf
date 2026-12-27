package display

import (
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/geometry"
)

const (
	LineCapButt = iota
	LineCapRound
	LineCapSquare
)
const (
	LineJoinMiter = iota
	LineJoinRound
	LineJoinBevel
)

const (
	DefaultStrokeSamplesPerAxis = 4
	DefaultMaxStrokeSampleEvaluations = 64 << 20
	// DefaultMaxStrokeGeometryElements bounds source and derived stroke geometry.
	DefaultMaxStrokeGeometryElements = 1 << 18
)

// StrokeRasterOptions bounds supersampling work for one tile.
type StrokeRasterOptions struct {
	SamplesPerAxis int
	MaxSampleEvaluations int
	// MaxGeometryElements bounds source geometry, dash metadata, and conservative derived-allocation reservations.
	// Non-positive values use DefaultMaxStrokeGeometryElements.
	MaxGeometryElements int
}



type strokeSegment struct {
	a, b geometry.Point
	length float64
	dx, dy float64
}

// RasterizePathStrokeMask rasterizes a flattened stroked path into an 8-bit
// coverage mask. Positive StrokeWidth and contours are in default user space;
// transform maps them to target space. A zero StrokeWidth uses the PDF hairline
// rule (one target-space unit). The current implementation supports
// solid strokes and PDF Butt/Round/ProjectingSquare caps plus Miter/Round/Bevel
// joins. Dash patterns are segmented into bounded on-runs before stroke
// geometry is evaluated.
func RasterizePathStrokeMask(path *Path, transform geometry.Matrix, tile Tile, options StrokeRasterOptions, dst []byte) error {
	if tile.X < 0 || tile.Y < 0 || tile.Width <= 0 || tile.Height <= 0 {
		return fmt.Errorf("tile has invalid target rectangle")
	}
	maxInt := int(^uint(0) >> 1)
	if tile.X > maxInt-tile.Width || tile.Y > maxInt-tile.Height || tile.Width > maxInt/tile.Height {
		return fmt.Errorf("stroke tile bounds or pixel count overflow int")
	}
	pixels := tile.Width * tile.Height
	if len(dst) != pixels { return fmt.Errorf("stroke mask length %d does not match tile pixel count %d",len(dst),pixels) }
	samples := options.SamplesPerAxis
	if samples <= 0 { samples = DefaultStrokeSamplesPerAxis }
	if samples > 8 { return fmt.Errorf("stroke samples per axis %d exceeds maximum 8",samples) }
	budget := options.MaxSampleEvaluations
	if budget <= 0 { budget = DefaultMaxStrokeSampleEvaluations }
	if samples > maxInt/samples {
		return fmt.Errorf("stroke raster sample evaluation budget exceeded")
	}
	// PDF hairlines have zero user-space width but render as one target-space
	// unit. Transform their centerlines and clip geometry into target space,
	// then reuse the ordinary stroke rasterizer with a one-unit width.
	if path != nil && path.Stroke && path.StrokeWidth == 0 {
		geometryLimit := options.MaxGeometryElements
		if geometryLimit <= 0 { geometryLimit = DefaultMaxStrokeGeometryElements }
		hairline, err := transformHairlinePath(path, transform, geometryLimit)
		if err != nil { return err }
		path = hairline
		transform = geometry.Identity()
	}
	inverse, ok := transform.Inverse()
	if !ok { return fmt.Errorf("stroke transform is not invertible") }
	maxX,maxY:=tile.X+tile.Width,tile.Y+tile.Height
	for _, corner := range [...]geometry.Point{{X:float64(tile.X),Y:float64(tile.Y)},{X:float64(maxX),Y:float64(tile.Y)},{X:float64(maxX),Y:float64(maxY)},{X:float64(tile.X),Y:float64(maxY)}} {
		p:=inverse.Transform(corner)
		if !finitePoint(p) { return fmt.Errorf("inverse-transformed stroke bounds are not finite") }
	}
	if path==nil || !path.Stroke { clear(dst); return nil }
	geometryLimit := options.MaxGeometryElements
	if geometryLimit <= 0 { geometryLimit = DefaultMaxStrokeGeometryElements }
	geometryElements := 0
	reserveGeometry := func(elements int) error {
		if elements < 0 || elements > geometryLimit-geometryElements {
			return fmt.Errorf("stroke raster geometry budget exceeded")
		}
		geometryElements += elements
		return nil
	}
	chargeContours := func(contours []Contour) error {
		for _, contour := range contours {
			if err := reserveGeometry(1); err != nil { return err } // source contour descriptor
			if err := reserveGeometry(len(contour.Points)); err != nil { return err }
		}
		return nil
	}
	if len(path.ActiveClips) > geometryLimit-geometryElements { return fmt.Errorf("stroke raster geometry budget exceeded") }
	geometryElements += len(path.ActiveClips) // clip descriptors
	if err := chargeContours(path.Contours); err != nil { return err }
	for clipIndex, clip := range path.ActiveClips {
		if err := chargeContours(clip.Contours); err != nil { return err }
		for contourIndex, contour := range clip.Contours {
			for pointIndex, point := range contour.Points {
				if !finitePoint(point) {
					return fmt.Errorf("stroke active clip %d contour %d point %d is not finite", clipIndex, contourIndex, pointIndex)
				}
			}
		}
	}
	if !finitePositive(path.StrokeWidth) { return fmt.Errorf("stroke width must be finite and positive, or zero for a PDF hairline") }

	if path.LineCap<LineCapButt || path.LineCap>LineCapSquare { return fmt.Errorf("invalid stroke line cap %d",path.LineCap) }
	if path.LineJoin<LineJoinMiter || path.LineJoin>LineJoinBevel { return fmt.Errorf("invalid stroke line join %d",path.LineJoin) }
	if path.MiterLimit<0 || math.IsNaN(path.MiterLimit) || math.IsInf(path.MiterLimit,0) { return fmt.Errorf("invalid stroke miter limit") }
	radius:=path.StrokeWidth/2
	if !finitePositive(radius) || math.IsInf(radius*radius,0) { return fmt.Errorf("stroke radius is outside the supported numeric range") }
	if path.MiterLimit > 0 && math.IsInf(path.MiterLimit*radius, 0) {
		return fmt.Errorf("stroke miter extent overflows")
	}
	extent := radius
	if path.LineJoin == LineJoinMiter {
		miterLimit := path.MiterLimit
		if miterLimit == 0 {
			miterLimit = 10
		}
		extent *= miterLimit
	}
	if !finitePositive(extent) {
		return fmt.Errorf("stroke expansion is outside the supported numeric range")
	}
	// Validate the largest possible stroke expansion before allocating derived
	// geometry or clearing the caller's destination. This prevents finite input
	// coordinates from overflowing when caps or joins are constructed.
	for _, contour := range path.Contours {
		for _, point := range contour.Points {
			if !finitePoint(point) ||
				!finitePoint(geometry.Point{X: point.X - extent, Y: point.Y - extent}) ||
				!finitePoint(geometry.Point{X: point.X + extent, Y: point.Y + extent}) {
				return fmt.Errorf("stroke expansion overflows floating-point coordinates")
			}
		}
	}
	// Normalization copies each retained path point into a new contour slice
	// and builds parallel contour descriptors. Reserve the worst-case copy
	// before allocating any of those slices.
	normalizedElements := len(path.Contours)
	for _, contour := range path.Contours {
		if len(contour.Points) > geometryLimit-normalizedElements {
			return fmt.Errorf("stroke raster geometry budget exceeded")
		}
		normalizedElements += len(contour.Points)
	}
	if err := reserveGeometry(normalizedElements); err != nil { return err }
	contours:=make([][]geometry.Point,0,len(path.Contours))
	closedFlags:=make([]bool,0,len(path.Contours))
	for _, contour:=range path.Contours {
		points:=make([]geometry.Point,0,len(contour.Points))
		for _,p:=range contour.Points {
			if !finitePoint(p) { return fmt.Errorf("stroke path contains non-finite point") }
			if len(points)==0 || !samePoint(points[len(points)-1],p) { points=append(points,p) }
		}
		if len(points)>1 && contour.Closed && samePoint(points[0],points[len(points)-1]) { points=points[:len(points)-1] }
		if len(points)>0 { contours=append(contours,points); closedFlags=append(closedFlags,contour.Closed && len(points)>1) }
	}
	if len(path.DashPattern) != 0 {
		if _, err := validateStrokeDashPattern(path.DashPattern, path.DashPhase); err != nil {
			return err
		}
		if err := reserveGeometry(len(path.DashPattern)); err != nil {
			return err
		}
		remaining := geometryLimit - geometryElements
		if remaining < 0 {
			return fmt.Errorf("stroke raster geometry budget exceeded")
		}
		// The segmentation-local budget includes dash metadata as well as
		// temporary and returned runs; metadata has already been reserved in
		// the aggregate raster budget above.
		dashedContours, dashedClosed, err := strokeDashContours(contours, closedFlags, path.DashPattern, path.DashPhase, remaining+len(path.DashPattern))
		if err != nil {
			return err
		}
		derivedElements := 0
		for _, contour := range dashedContours {
			if derivedElements >= remaining {
				return fmt.Errorf("stroke raster geometry budget exceeded")
			}
			derivedElements++
			if len(contour) > remaining-derivedElements {
				return fmt.Errorf("stroke raster geometry budget exceeded")
			}
			derivedElements += len(contour)
		}
		geometryElements += derivedElements
		contours, closedFlags = dashedContours, dashedClosed
	}

	// Segment slices coexist with normalized points throughout rasterization.
	// Bound their outer descriptors and worst-case edge storage before make.
	segmentElements := len(contours)
	for _, points := range contours {
		if len(points) > geometryLimit-segmentElements {
			return fmt.Errorf("stroke raster geometry budget exceeded")
		}
		segmentElements += len(points)
	}
	if err := reserveGeometry(segmentElements); err != nil { return err }
	segments:=make([][]strokeSegment,len(contours))
	for i,points:=range contours {
		if len(points)<2 { continue }
		count:=len(points)-1
		// A closed two-point contour traverses the same edge in both directions.
		// Keep one undirected segment: the reverse duplicate creates a 180-degree
		// cusp at each endpoint and can incorrectly turn joins into cap-like coverage.
		if closedFlags[i] && len(points)>2 { count++ }
		segments[i]=make([]strokeSegment,0,count)
		for j:=0;j<count;j++ {
			a,b:=points[j%len(points)],points[(j+1)%len(points)]
			segment, err := newStrokeSegment(a, b)
			if err != nil {
				return fmt.Errorf("stroke contour %d edge %d: %w", i, j, err)
			}
			segments[i] = append(segments[i], segment)
		}
	}
	// Clip conversion duplicates polygon contour descriptors and points.
	// Charge the full source shape as an upper bound (degenerate contours may
	// be discarded) before constructing the converted polygon slices.
	clipCopyElements := len(path.ActiveClips)
	for _, clip := range path.ActiveClips {
		for _, contour := range clip.Contours {
			if clipCopyElements >= geometryLimit {
				return fmt.Errorf("stroke raster geometry budget exceeded")
			}
			clipCopyElements++
			if len(contour.Points) > geometryLimit-clipCopyElements {
				return fmt.Errorf("stroke raster geometry budget exceeded")
			}
			clipCopyElements += len(contour.Points)
		}
	}
	if err := reserveGeometry(clipCopyElements); err != nil { return err }
	clipPolygons := make([][][]geometry.Point, len(path.ActiveClips))
	for i, clip := range path.ActiveClips {
		polygons := make([][]geometry.Point, 0, len(clip.Contours))
		for _, contour := range clip.Contours {
			if len(contour.Points) >= 3 {
				polygons = append(polygons, contour.Points)
			}
		}
		clipPolygons[i] = polygons
	}
	// Charge each sample for segment, join, and clip predicates rather than
	// merely counting samples; this bounds work for paths with many vertices.
	operationsPerSample:=0
	addSampleWork := func(work int) error {
		if work < 0 || operationsPerSample > maxInt-work {
			return fmt.Errorf("stroke raster sample evaluation budget exceeded")
		}
		operationsPerSample += work
		return nil
	}
	// Each sample visits every normalized path contour and every active clip,
	// even when a contour has too few points to form a segment or polygon.
	if err := addSampleWork(len(contours)); err != nil { return err }
	if err := addSampleWork(len(path.ActiveClips)); err != nil { return err }
	for _,clip:=range path.ActiveClips {
		if err := addSampleWork(len(clip.Contours)); err != nil { return err }
		for _,contour:=range clip.Contours {
			if len(contour.Points)>=3 {
				if err := addSampleWork(len(contour.Points)); err != nil { return err }
			}
		}
	}
	for i,points:=range contours {
		work:=0
		if len(points)>1 { work+=len(segments[i]) }
		if len(points)>2 {
			if closedFlags[i] { work+=len(points) } else { work+=len(points)-2 }
		}
		if err := addSampleWork(work); err != nil { return err }
	}
	if operationsPerSample<1 { operationsPerSample=1 }
	if samples*samples>maxInt/operationsPerSample || pixels>budget/(samples*samples*operationsPerSample) {
		return fmt.Errorf("stroke raster sample evaluation budget exceeded")
	}
	clear(dst)
	sampleCount:=samples*samples
	for y:=0;y<tile.Height;y++ {
		for x:=0;x<tile.Width;x++ {
			covered:=0
			for sy:=0;sy<samples;sy++ { for sx:=0;sx<samples;sx++ {
				target:=geometry.Point{X:float64(tile.X+x)+(float64(sx)+0.5)/float64(samples),Y:float64(tile.Y+y)+(float64(sy)+0.5)/float64(samples)}
				user:=inverse.Transform(target)
				if !finitePoint(user) { return fmt.Errorf("inverse-transformed stroke sample is not finite") }
				inside:=false
				for ci,points:=range contours {
					segs:=segments[ci]
					if len(points)==1 {
						if path.LineCap==LineCapRound && distanceSquared(user,points[0])<=radius*radius { inside=true; break }
						if path.LineCap==LineCapSquare && math.Abs(user.X-points[0].X)<=radius && math.Abs(user.Y-points[0].Y)<=radius { inside=true; break }
						continue
					}
					closed:=closedFlags[ci]
					for si,seg:=range segs {
						startCap,endCap:=!closed&&si==0,!closed&&si==len(segs)-1
						if pointOnStrokeSegment(user,seg,radius,path.LineCap,startCap,endCap) { inside=true; break }
					}
					if inside { break }
					if closed {
						// Closed joins are indexed only by the actual cyclic segment list.
						// A one-segment two-point contour has no corner to join.
						if len(segs)>1 {
							if len(points)!=len(segs) { return fmt.Errorf("closed stroke contour %d has inconsistent point/segment counts",ci) }
							for ji:=0;ji<len(segs);ji++ {
								prevIndex:=(ji+len(segs)-1)%len(segs)
								vertex:=points[ji]
								prev,next:=segs[prevIndex],segs[ji]
								if pointInStrokeJoin(user,vertex,prev,next,radius,path.LineJoin,path.MiterLimit) { inside=true; break }
							}
						}
					} else {
						// Open joins exist only at interior points; never inspect a
						// successor vertex until its bounds have been established.
						for ji:=0;ji+2<=len(points) && ji+1<len(segs);ji++ {
							vertex:=points[ji+1]
							prev,next:=segs[ji],segs[ji+1]
							if pointInStrokeJoin(user,vertex,prev,next,radius,path.LineJoin,path.MiterLimit) { inside=true; break }
						}
					}
					if inside { break }
				}
				if inside {
					for i,clip:=range path.ActiveClips {
						if !geometry.ContainsPath(clipPolygons[i],user,pathFillRule(clip.EvenOdd)) { inside=false; break }
					}
				}
				if inside { covered++ }
			} }
			dst[y*tile.Width+x]=uint8((covered*255+sampleCount/2)/sampleCount)
		}
	}
	return nil
}

func transformHairlinePath(source *Path, transform geometry.Matrix, maxElements int) (*Path, error) {
	if source == nil { return nil, fmt.Errorf("nil hairline path") }
	for _, value := range [...]float64{transform.A, transform.B, transform.C, transform.D, transform.E, transform.F} {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, fmt.Errorf("hairline transform contains non-finite coefficients")
		}
	}
	if maxElements <= 0 { maxElements = DefaultMaxStrokeGeometryElements }
	used := 0
	charge := func(count int) error {
		if count < 0 || count > maxElements-used {
			return fmt.Errorf("stroke raster geometry budget exceeded while transforming hairline")
		}
		used += count
		return nil
	}
	transformContours := func(contours []Contour) ([]Contour, error) {
		if err := charge(len(contours)); err != nil { return nil, err }
		out := make([]Contour, len(contours))
		for i, contour := range contours {
			if err := charge(len(contour.Points)); err != nil { return nil, err }
			out[i] = Contour{Closed: contour.Closed, Points: make([]geometry.Point, len(contour.Points))}
			for j, point := range contour.Points {
				mapped := transform.Transform(point)
				if !finitePoint(mapped) {
					return nil, fmt.Errorf("hairline transform produced non-finite geometry at contour %d point %d", i, j)
				}
				out[i].Points[j] = mapped
			}
		}
		return out, nil
	}
	sourceContours := source.Contours
	clearDash := len(source.DashPattern) != 0
	if clearDash {
		if _, err := validateStrokeDashPattern(source.DashPattern, source.DashPhase); err != nil {
			return nil, fmt.Errorf("invalid hairline dash pattern: %w", err)
		}
		if err := charge(len(source.DashPattern)); err != nil { return nil, err }
		if err := charge(len(sourceContours)); err != nil { return nil, err }
		normalized := make([][]geometry.Point, 0, len(sourceContours))
		closed := make([]bool, 0, len(sourceContours))
		for _, contour := range sourceContours {
			if err := charge(len(contour.Points)); err != nil { return nil, err }
			points := make([]geometry.Point, 0, len(contour.Points))
			for _, point := range contour.Points {
				if !finitePoint(point) { return nil, fmt.Errorf("hairline path contains non-finite point") }
				if len(points) == 0 || !samePoint(points[len(points)-1], point) { points = append(points, point) }
			}
			if len(points) > 1 && contour.Closed && samePoint(points[0], points[len(points)-1]) { points = points[:len(points)-1] }
			if len(points) > 0 {
				normalized = append(normalized, points)
				closed = append(closed, contour.Closed && len(points) > 1)
			}
		}
		dashBudget := maxElements - used + len(source.DashPattern)
		dashed, dashedClosed, err := strokeDashContours(normalized, closed, source.DashPattern, source.DashPhase, dashBudget)
		if err != nil { return nil, err }
		if err := charge(len(dashed)); err != nil { return nil, err }
		sourceContours = make([]Contour, len(dashed))
		for i, points := range dashed {
			if err := charge(len(points)); err != nil { return nil, err }
			sourceContours[i] = Contour{Points: points, Closed: dashedClosed[i]}
		}
	}
	contours, err := transformContours(sourceContours)
	if err != nil { return nil, err }
	if err := charge(len(source.ActiveClips)); err != nil { return nil, err }
	clips := make([]ClipRegion, len(source.ActiveClips))
	for i, clip := range source.ActiveClips {
		clips[i].EvenOdd = clip.EvenOdd
		clips[i].Contours, err = transformContours(clip.Contours)
		if err != nil { return nil, fmt.Errorf("active clip %d: %w", i, err) }
	}
	result := *source
	result.Contours = contours
	result.ActiveClips = clips
	if clearDash {
		result.DashPattern = nil
		result.DashPhase = 0
	}
	result.StrokeWidth = 1
	return &result, nil
}

type strokeDashState struct {
	pattern []float64
	count int // logical entry count; odd PDF arrays are repeated once
	index int
	remaining float64
	on bool
}

// validateStrokeDashPattern validates a PDF dash array and returns its
// effective period. PDF repeats an odd-length array once so dash/gap parity
// continues alternating across the repetition boundary.
func validateStrokeDashPattern(pattern []float64, phase float64) (float64, error) {
	if len(pattern) == 0 {
		return 0, fmt.Errorf("dash pattern must not be empty")
	}
	if math.IsNaN(phase) || math.IsInf(phase, 0) {
		return 0, fmt.Errorf("dash phase must be finite")
	}
	var period float64
	for _, length := range pattern {
		if length < 0 || math.IsNaN(length) || math.IsInf(length, 0) {
			return 0, fmt.Errorf("dash entries must be finite and non-negative")
		}
		period += length
		if math.IsInf(period, 0) {
			return 0, fmt.Errorf("dash pattern length overflows")
		}
	}
	if len(pattern)%2 != 0 {
		period *= 2
		if math.IsInf(period, 0) {
			return 0, fmt.Errorf("dash pattern period overflows")
		}
	}
	if period <= 0 {
		return 0, fmt.Errorf("dash pattern must contain a positive length")
	}
	return period, nil
}

func newStrokeDashState(pattern []float64, phase float64) (strokeDashState, error) {
	period, err := validateStrokeDashPattern(pattern, phase)
	if err != nil {
		return strokeDashState{}, err
	}
	count := len(pattern)
	if count%2 != 0 {
		count *= 2
	}
	phase = math.Mod(phase, period)
	if phase < 0 {
		phase += period
	}
	state := strokeDashState{pattern: pattern, count: count}
	for {
		length := pattern[state.index%len(pattern)]
		if length == 0 {
			state.index = (state.index + 1) % state.count
			continue
		}
		if phase >= length {
			phase -= length
			state.index = (state.index + 1) % state.count
			continue
		}
		state.remaining = length - phase
		state.on = state.index%2 == 0
		return state, nil
	}
}

func (s *strokeDashState) advance() {
	for {
		s.index = (s.index + 1) % s.count
		length := s.pattern[s.index%len(s.pattern)]
		if length == 0 {
			continue
		}
		s.remaining = length
		s.on = s.index%2 == 0
		return
	}
}

func appendStrokeDashPoint(points []geometry.Point,p geometry.Point) []geometry.Point {
	if len(points)==0 || !samePoint(points[len(points)-1],p) { return append(points,p) }
	return points
}

// strokeDashContours splits each subpath into on-runs while carrying dash
// phase continuously across its vertices. A closed subpath joins the first
// and last run across its seam when the dash is on at that seam.
func strokeDashContours(contours [][]geometry.Point,closed []bool,pattern []float64,phase float64,maxElements int)([][]geometry.Point,[]bool,error) {
	if len(contours)!=len(closed) { return nil,nil,fmt.Errorf("dash contour topology mismatch") }
	if maxElements<=0 { return nil,nil,fmt.Errorf("dash geometry budget must be positive") }
	if len(pattern) > maxElements {
		return nil, nil, fmt.Errorf("stroke dash pattern exceeds geometry budget")
	}
	initialState, err := newStrokeDashState(pattern, phase)
	if err != nil {
		return nil, nil, err
	}
	out:=make([][]geometry.Point,0)
	outClosed:=make([]bool,0)
	used:=len(pattern) // dash metadata also consumes bounded segmentation work
	appendRun:=func(points []geometry.Point,isClosed bool) error {
		if len(points)<2 { return nil }
		if used>=maxElements { return fmt.Errorf("stroke dash geometry budget exceeded") }
		used++ // derived contour descriptor; points were charged as generated
		out=append(out,points)
		outClosed=append(outClosed,isClosed)
		return nil
	}
	for ci,points:=range contours {
		if len(points)<2 { continue }
		state:=initialState // each PDF subpath restarts from the declared dash phase
		runs:=make([][]geometry.Point,0)
		var current []geometry.Point
		appendPoint:=func(p geometry.Point) error {
			if len(current)>0&&samePoint(current[len(current)-1],p) { return nil }
			if used>=maxElements { return fmt.Errorf("stroke dash geometry budget exceeded") }
			used++
			current=append(current,p)
			return nil
		}
		finishRun:=func() error {
			if len(current)>1 {
				if used>=maxElements { return fmt.Errorf("stroke dash geometry budget exceeded") }
				used++ // temporary run descriptor
				runs=append(runs,current)
			}
			current=nil
			return nil
		}
		edgeCount:=len(points)-1
		if closed[ci] { edgeCount++ }
		for edge:=0;edge<edgeCount;edge++ {
			a,b:=points[edge%len(points)],points[(edge+1)%len(points)]
			dx,dy:=b.X-a.X,b.Y-a.Y
			length:=math.Hypot(dx,dy)
			if math.IsNaN(length)||math.IsInf(length,0) { return nil,nil,fmt.Errorf("dash segment length is not finite") }
			if length==0 { continue }
			position:=0.0
			for position<length {
				step:=math.Min(state.remaining,length-position)
				if step<=0||math.IsNaN(step)||math.IsInf(step,0) { return nil,nil,fmt.Errorf("dash state cannot make finite progress") }
				reachesDashBoundary:=step>=state.remaining
				startPoint:=geometry.Point{X:a.X+dx*(position/length),Y:a.Y+dy*(position/length)}
				endPosition:=position+step
				if endPosition<=position { return nil,nil,fmt.Errorf("dash segmentation cannot make floating-point progress") }
				if endPosition>length { endPosition=length }
				endPoint:=geometry.Point{X:a.X+dx*(endPosition/length),Y:a.Y+dy*(endPosition/length)}
				if !finitePoint(startPoint)||!finitePoint(endPoint) { return nil,nil,fmt.Errorf("dash interpolation produced non-finite coordinates") }
				if samePoint(startPoint,endPoint) { return nil,nil,fmt.Errorf("dash interval is below coordinate precision") }
				if state.on {
					if err:=appendPoint(startPoint);err!=nil{return nil,nil,err}
					if err:=appendPoint(endPoint);err!=nil{return nil,nil,err}
				}
				position=endPosition
				if reachesDashBoundary {
					wasOn:=state.on
					state.advance()
					if wasOn&&!state.on { if err:=finishRun();err!=nil{return nil,nil,err} }
				} else { state.remaining-=step }
			}
		}
		if err:=finishRun();err!=nil{return nil,nil,err}
		if len(runs)==0 { continue }
		if closed[ci]&&len(runs)==1&&samePoint(runs[0][0],runs[0][len(runs[0])-1]) {
			runs[0]=runs[0][:len(runs[0])-1]
			if err:=appendRun(runs[0],true);err!=nil{return nil,nil,err}
			continue
		}
		if closed[ci]&&len(runs)>1&&samePoint(runs[0][0],runs[len(runs)-1][len(runs[len(runs)-1])-1]) {
			last,first:=runs[len(runs)-1],runs[0]
			mergedLength:=len(last)+len(first)-1
			if mergedLength>maxElements-used { return nil,nil,fmt.Errorf("stroke dash geometry budget exceeded") }
			merged:=append([]geometry.Point(nil),last...)
			for _,p:=range first[1:] { merged=appendStrokeDashPoint(merged,p) }
			used+=len(merged) // account for the seam-merge copy
			runs[0]=merged
			runs=runs[:len(runs)-1]
		}
		for _,run:=range runs { if err:=appendRun(run,false);err!=nil{return nil,nil,err} }
	}
	return out,outClosed,nil
}

func pointOnStrokeSegment(p geometry.Point,s strokeSegment,r float64,cap int,start,end bool) bool {
	// Raster samples and derived segments must be finite. In particular, a
	// NaN delta makes Max/ordering comparisons false and must not fall through
	// to the zero-delta fast path as a covered point.
	if !finitePoint(p) || !finitePoint(s.a) || !finitePoint(s.b) ||
		!finitePositive(s.length) || math.IsNaN(r) || math.IsInf(r, 0) || r < 0 ||
		math.IsNaN(s.dx) || math.IsNaN(s.dy) || math.IsInf(s.dx, 0) || math.IsInf(s.dy, 0) {
		return false
	}
	vx, vy := p.X-s.a.X, p.Y-s.a.Y
	deltaScale := math.Max(math.Abs(vx), math.Abs(vy))
	if math.IsInf(deltaScale, 0) {
		// A finite subtraction can overflow when the point and endpoint have
		// opposite signs near MaxFloat64. Scale coordinates before subtracting.
		deltaScale = math.Max(math.Max(math.Abs(p.X), math.Abs(p.Y)), math.Max(math.Abs(s.a.X), math.Abs(s.a.Y)))
		if !finitePositive(deltaScale) {
			return false
		}
		vx = p.X/deltaScale - s.a.X/deltaScale
		vy = p.Y/deltaScale - s.a.Y/deltaScale
	} else if deltaScale > 0 {
		vx /= deltaScale
		vy /= deltaScale
	} else {
		// The sample is exactly at the segment start.
		return true
	}

	// Work in units of deltaScale so projection and perpendicular products
	// stay bounded even when the original coordinate difference is enormous.
	along := vx*s.dx + vy*s.dy
	perp := math.Abs(vx*(-s.dy) + vy*s.dx)
	radius := r / deltaScale
	if math.IsNaN(along) || math.IsNaN(perp) || perp > radius {
		return false
	}
	length := s.length / deltaScale
	if !start && !end {
		return along >= 0 && along <= length
	}
	if cap == LineCapSquare {
		minAlong, maxAlong := 0.0, length
		if start { minAlong -= radius }
		if end { maxAlong += radius }
		return along >= minAlong && along <= maxAlong
	}
	if along >= 0 && along <= length {
		return true
	}
	if cap == LineCapRound {
		if start && along < 0 {
			return math.Hypot(p.X-s.a.X, p.Y-s.a.Y) <= r
		}
		if end && along > length {
			return math.Hypot(p.X-s.b.X, p.Y-s.b.Y) <= r
		}
	}
	return false
}

func pointInStrokeJoin(p,v geometry.Point,prev,next strokeSegment,r float64,join int,miterLimit float64) bool {
	// Join predicates use only the segment directions. Do not require the
	// cached segment lengths or endpoints here: callers that construct a
	// direction-only segment for geometric queries need not populate them.
	if !finitePoint(p) || !finitePoint(v) || !finitePositive(r) ||
		!finitePoint(geometry.Point{X: prev.dx, Y: prev.dy}) ||
		!finitePoint(geometry.Point{X: next.dx, Y: next.dy}) ||
		!finitePositive(math.Hypot(prev.dx, prev.dy)) ||
		!finitePositive(math.Hypot(next.dx, next.dy)) {
		return false
	}
	cross := math.FMA(prev.dx, next.dy, -prev.dy*next.dx)
	if cross == 0 { return false }
	outerSign:=1.0
	if cross>0 { outerSign=-1 }
	if join==LineJoinRound {
		// A round join fills only the outer sector between the two offset
		// segment normals. The segment rectangles already cover the inner side;
		// using a full disk here incorrectly fattens the inside of the bend.
		q := geometry.Point{X: p.X - v.X, Y: p.Y - v.Y}
		// Squared distances overflow for perfectly finite large coordinates
		// (and can turn Inf > Inf into a false result). Hypot scales its
		// operands internally and also rejects an unrepresentable delta.
		if math.Hypot(q.X, q.Y) > r {
			return false
		}
		qScale := math.Max(math.Abs(q.X), math.Abs(q.Y))
		if qScale == 0 {
			return true
		}
		qx, qy := q.X/qScale, q.Y/qScale
		n1 := geometry.Point{X: outerSign * -prev.dy, Y: outerSign * prev.dx}
		n2 := geometry.Point{X: outerSign * -next.dy, Y: outerSign * next.dx}
		// Only the signs of these cross products are needed for sector
		// membership. Normalize q first so the products cannot overflow.
		c1 := n1.X*qy - n1.Y*qx
		c2 := qx*n2.Y - qy*n2.X
		if cross > 0 {
			return c1 >= 0 && c2 >= 0
		}
		return c1 <= 0 && c2 <= 0
	}
	p1:=geometry.Point{X:v.X+outerSign*(-prev.dy)*r,Y:v.Y+outerSign*prev.dx*r}
	p2:=geometry.Point{X:v.X+outerSign*(-next.dy)*r,Y:v.Y+outerSign*next.dx*r}
	// Offset construction can overflow even when the source vertex and radius
	// are individually finite. Never pass non-finite derived vertices into
	// orientation tests, where unordered comparisons can look like coverage.
	if !finitePoint(p1) || !finitePoint(p2) {
		return false
	}
	if join==LineJoinMiter {
		limit:=miterLimit
		if limit==0 { limit=10 }
		// Segment directions are unit length. The miter lies on the
		// normalized sum-direction bisector and its distance from the vertex
		// is r * 2/|prev+next|. This avoids dividing two nearly cancelling
		// line-intersection determinants for almost-reversing segments.
		miterRatio, bisectorX, bisectorY, ok := strokeMiterGeometry(prev, next)
		if ok && miterRatio <= limit && r <= math.MaxFloat64/miterRatio {
			miterDistance := r * miterRatio
			miter := geometry.Point{
				X: v.X + outerSign*bisectorX*miterDistance,
				Y: v.Y + outerSign*bisectorY*miterDistance,
			}
			if finitePoint(miter) {
				return pointInTriangle(p,v,p1,miter)||pointInTriangle(p,v,miter,p2)
			}
		}
	}
	return pointInTriangle(p,v,p1,p2)
}

// strokeMiterGeometry returns the miter ratio and its outward unit bisector.
// The sum of unit directions approaches zero for a reversing corner; use
// Hypot so the ratio remains stable without squaring a tiny sum.
func strokeMiterGeometry(prev, next strokeSegment) (ratio, bisectorX, bisectorY float64, ok bool) {
	sumX, sumY := prev.dx+next.dx, prev.dy+next.dy
	sumLength := math.Hypot(sumX, sumY)
	if !finitePositive(sumLength) {
		return 0, 0, 0, false
	}
	ratio = 2 / sumLength
	if !finitePositive(ratio) {
		return 0, 0, 0, false
	}
	return ratio, -sumY / sumLength, sumX / sumLength, true
}

func pointInTriangle(p, a, b, c geometry.Point) bool {
	d1 := orientationSign(a, b, p)
	d2 := orientationSign(b, c, p)
	d3 := orientationSign(c, a, p)
	neg := d1 < 0 || d2 < 0 || d3 < 0
	pos := d1 > 0 || d2 > 0 || d3 > 0
	return !(neg && pos)
}

// orientationSign returns the sign of the 2D orientation determinant without
// allowing large, finite coordinates to overflow intermediate products.
// Differences are scaled before multiplication; if a subtraction itself
// overflows, coordinates are scaled first (that case necessarily spans a
// substantial fraction of the floating-point range).
func orientationSign(a, b, c geometry.Point) int {
	dx1, dy1 := b.X-a.X, b.Y-a.Y
	dx2, dy2 := c.X-a.X, c.Y-a.Y
	if math.IsInf(dx1, 0) || math.IsInf(dy1, 0) || math.IsInf(dx2, 0) || math.IsInf(dy2, 0) {
		scale := math.Max(math.Max(math.Abs(a.X), math.Abs(a.Y)),
			math.Max(math.Max(math.Abs(b.X), math.Abs(b.Y)), math.Max(math.Abs(c.X), math.Abs(c.Y))))
		if scale == 0 || math.IsInf(scale, 0) || math.IsNaN(scale) {
			return 0
		}
		dx1, dy1 = b.X/scale-a.X/scale, b.Y/scale-a.Y/scale
		dx2, dy2 = c.X/scale-a.X/scale, c.Y/scale-a.Y/scale
	}
	scale := math.Max(math.Max(math.Abs(dx1), math.Abs(dy1)), math.Max(math.Abs(dx2), math.Abs(dy2)))
	if scale == 0 || math.IsInf(scale, 0) || math.IsNaN(scale) {
		return 0
	}
	determinant := math.FMA(dx1/scale, dy2/scale, -(dy1/scale)*(dx2/scale))
	switch {
	case determinant < 0:
		return -1
	case determinant > 0:
		return 1
	default:
		return 0
	}
}

func distanceSquared(a,b geometry.Point) float64 { dx,dy:=a.X-b.X,a.Y-b.Y; return dx*dx+dy*dy }
func samePoint(a,b geometry.Point) bool { return a.X==b.X&&a.Y==b.Y }
func finitePoint(p geometry.Point) bool { return !math.IsNaN(p.X)&&!math.IsNaN(p.Y)&&!math.IsInf(p.X,0)&&!math.IsInf(p.Y,0) }

func newStrokeSegment(a, b geometry.Point) (strokeSegment, error) {
	if !finitePoint(a) || !finitePoint(b) {
		return strokeSegment{}, fmt.Errorf("segment endpoints must be finite")
	}
	dx, dy := b.X-a.X, b.Y-a.Y
	if math.IsNaN(dx) || math.IsNaN(dy) || math.IsInf(dx, 0) || math.IsInf(dy, 0) {
		return strokeSegment{}, fmt.Errorf("segment delta overflows floating-point range")
	}
	length := math.Hypot(dx, dy)
	if math.IsNaN(length) || math.IsInf(length, 0) {
		return strokeSegment{}, fmt.Errorf("segment length overflows floating-point range")
	}
	if length == 0 {
		return strokeSegment{}, fmt.Errorf("normalized contour contains a zero-length edge")
	}
	unitX, unitY := dx/length, dy/length
	if math.IsNaN(unitX) || math.IsNaN(unitY) || math.IsInf(unitX, 0) || math.IsInf(unitY, 0) {
		return strokeSegment{}, fmt.Errorf("segment direction is not finite")
	}
	return strokeSegment{a: a, b: b, length: length, dx: unitX, dy: unitY}, nil
}

func finitePositive(v float64) bool { return v>0&&!math.IsNaN(v)&&!math.IsInf(v,0) }

 // strokeJoinGeometry resolves one join without evaluating indices belonging
 // to the other contour topology. It also guards derived-geometry invariants.
func strokeJoinGeometry(points []geometry.Point, segs []strokeSegment, closed bool, index int) (geometry.Point, strokeSegment, strokeSegment, bool) {
	if closed {
		// A closed contour reduced to two distinct points has one undirected
		// segment and therefore no join. Treat its sole slot as a valid no-op
		// so older callers cannot turn this degenerate topology into an error.
		if len(points) == 2 && len(segs) == 1 {
			if index != 0 { return geometry.Point{}, strokeSegment{}, strokeSegment{}, false }
			return points[0], segs[0], segs[0], true
		}
		if index < 0 || index >= len(segs) || len(points) != len(segs) || len(segs) == 0 {
			return geometry.Point{}, strokeSegment{}, strokeSegment{}, false
		}
		previous := (index + len(segs) - 1) % len(segs)
		return points[index], segs[previous], segs[index], true
	}
	if index < 0 || index+1 >= len(points) || index+1 >= len(segs) {
		return geometry.Point{}, strokeSegment{}, strokeSegment{}, false
	}
	return points[index+1], segs[index], segs[index+1], true
}
