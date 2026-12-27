package display

import (
	"math"
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func lineStrokePath() *Path {
	return &Path{Stroke:true,StrokeWidth:1,LineCap:LineCapButt,LineJoin:LineJoinMiter,MiterLimit:10,
		Contours:[]Contour{{Points:[]geometry.Point{{X:1,Y:1.5},{X:4,Y:1.5}}}}}
}

func TestRasterizePathStrokeMaskProducesSolidCoverage(t *testing.T) {
	path:=lineStrokePath()
	// A 2-unit stroke fully contains both vertical sample rows in this pixel.
	// The 1-unit boundary case is covered separately below.
	path.StrokeWidth = 2
	dst:=make([]byte,5*4)
	if err:=RasterizePathStrokeMask(path,geometry.Identity(),Tile{Width:5,Height:4},StrokeRasterOptions{SamplesPerAxis:2},dst);err!=nil{t.Fatal(err)}
	if dst[1*5+2]!=255 { t.Fatalf("centerline coverage=%d, want 255",dst[1*5+2]) }
	if dst[0]!=0 { t.Fatalf("distant pixel coverage=%d, want 0",dst[0]) }
}

func TestRasterizePathStrokeMaskCapStyles(t *testing.T) {
	for _,tc:=range []struct{name string;cap int;want bool}{{"butt",LineCapButt,false},{"round",LineCapRound,true},{"square",LineCapSquare,true}} {
		t.Run(tc.name,func(t *testing.T){
			p:=lineStrokePath();p.LineCap=tc.cap
			dst:=make([]byte,5*4)
			if err:=RasterizePathStrokeMask(p,geometry.Identity(),Tile{Width:5,Height:4},StrokeRasterOptions{SamplesPerAxis:4},dst);err!=nil{t.Fatal(err)}
			// Pixel centered at x=0.5 is before the open segment endpoint x=1.
			got:=dst[1*5+0]>0
			if got!=tc.want { t.Fatalf("start-cap coverage=%d, want present=%v",dst[5],tc.want) }
		})
	}
}

func TestRasterizePathStrokeMaskAcceptsPDFHairline(t *testing.T) {
	p:=lineStrokePath()
	p.StrokeWidth=0
	dst:=make([]byte,5*4)
	if err:=RasterizePathStrokeMask(p,geometry.Identity(),Tile{Width:5,Height:4},StrokeRasterOptions{SamplesPerAxis:4},dst);err!=nil {
		t.Fatalf("zero-width PDF hairline rejected: %v",err)
	}
	if dst[1*5+2] == 0 {
		t.Fatalf("hairline did not cover the pixel intersected by its centerline: %v",dst)
	}
	if dst[0] != 0 {
		t.Fatalf("hairline expanded beyond one target-space unit: %v",dst)
	}
}

func TestRasterizePathStrokeMaskHairlineUsesTargetSpaceAndTransformsClips(t *testing.T) {
	p:=lineStrokePath()
	p.StrokeWidth=0
	p.ActiveClips=[]ClipRegion{{Contours:[]Contour{{Closed:true,Points:[]geometry.Point{
		{X:0,Y:0},{X:2,Y:0},{X:2,Y:4},{X:0,Y:4},
	}}}}}
	transform:=geometry.Matrix{A:2,D:3,E:10,F:20}
	dst:=make([]byte,6*3)
	if err:=RasterizePathStrokeMask(p,transform,Tile{X:12,Y:23,Width:6,Height:3},StrokeRasterOptions{SamplesPerAxis:2},dst);err!=nil {
		t.Fatal(err)
	}
	// The user-space clip [0,2] maps to target x=[10,14]. The line maps
	// to x=[12,18], and its one-unit hairline width is measured in target space.
	if dst[1*6+1] == 0 {
		t.Fatalf("transformed hairline lost visible clipped segment: %v",dst)
	}
	if dst[1*6+4] != 0 {
		t.Fatalf("transformed active clip did not limit hairline: %v",dst)
	}
}

func TestTransformHairlinePathKeepsDashLengthsInUserSpace(t *testing.T) {
	p:=lineStrokePath()
	p.StrokeWidth=0
	p.DashPattern=[]float64{1,1}
	transform:=geometry.Matrix{A:2,D:3,E:10,F:20}
	got,err:=transformHairlinePath(p,transform,DefaultMaxStrokeGeometryElements)
	if err!=nil { t.Fatal(err) }
	if len(got.DashPattern)!=0 || len(got.Contours)!=2 {
		t.Fatalf("hairline dash conversion = %#v, want two pre-split runs",got)
	}
	want:=[][2]float64{{12,14},{16,18}}
	for i, contour:=range got.Contours {
		if len(contour.Points)!=2 || contour.Points[0].X!=want[i][0] || contour.Points[1].X!=want[i][1] {
			t.Fatalf("dash run %d = %#v, want x=[%v,%v]",i,contour.Points,want[i][0],want[i][1])
		}
	}
}

func TestRasterizePathStrokeMaskStillRejectsNegativeAndNonFiniteWidths(t *testing.T) {
	for _,width:=range []float64{-1,math.NaN(),math.Inf(1)} {
		p:=lineStrokePath()
		p.StrokeWidth=width
		dst:=[]byte{0x5a}
		if err:=RasterizePathStrokeMask(p,geometry.Identity(),Tile{Width:1,Height:1},StrokeRasterOptions{},dst);err==nil {
			t.Fatalf("accepted invalid stroke width %v",width)
		}
		if dst[0]!=0x5a { t.Fatalf("invalid width %v modified destination",width) }
	}
}

func TestTransformHairlinePathRejectsGeometryBudgetAndNonFinitePoints(t *testing.T) {
	p:=lineStrokePath()
	if _,err:=transformHairlinePath(p,geometry.Identity(),1);err==nil {
		t.Fatal("accepted transformed hairline beyond geometry budget")
	}
	p.Contours[0].Points[0].X=math.NaN()
	if _,err:=transformHairlinePath(p,geometry.Identity(),DefaultMaxStrokeGeometryElements);err==nil {
		t.Fatal("accepted non-finite transformed hairline geometry")
	}
	p.Contours[0].Points[0].X=1
	invalidTransform:=geometry.Matrix{A:math.NaN(),D:1}
	if _,err:=transformHairlinePath(p,invalidTransform,DefaultMaxStrokeGeometryElements);err==nil {
		t.Fatal("accepted non-finite hairline transform coefficients")
	}
}

func TestRasterizePathStrokeMaskAppliesActiveClip(t *testing.T) {
	p:=lineStrokePath()
	p.ActiveClips=[]ClipRegion{{Contours:[]Contour{{Points:[]geometry.Point{{X:0,Y:0},{X:2,Y:0},{X:2,Y:4},{X:0,Y:4}}}}}}
	dst:=make([]byte,5*4)
	if err:=RasterizePathStrokeMask(p,geometry.Identity(),Tile{Width:5,Height:4},StrokeRasterOptions{SamplesPerAxis:2},dst);err!=nil{t.Fatal(err)}
	if dst[1*5+3]!=0 { t.Fatalf("clipped pixel coverage=%d, want 0",dst[8]) }
}

func TestRasterizePathStrokeMaskValidatesBuffersAndTransform(t *testing.T) {
	p:=lineStrokePath()
	if err:=RasterizePathStrokeMask(p,geometry.Matrix{},Tile{Width:1,Height:1},StrokeRasterOptions{},make([]byte,1));err==nil{t.Fatal("accepted singular transform")}
	if err:=RasterizePathStrokeMask(p,geometry.Identity(),Tile{Width:2,Height:2},StrokeRasterOptions{},make([]byte,3));err==nil{t.Fatal("accepted short mask")}
}

func TestRasterizePathStrokeMaskJoinStyles(t *testing.T) {
	path := &Path{Stroke:true,StrokeWidth:2,LineCap:LineCapButt,LineJoin:LineJoinMiter,MiterLimit:10,
		Contours:[]Contour{{Points:[]geometry.Point{{X:1,Y:1},{X:3,Y:1},{X:3,Y:3}}}}}
	render := func(join int) []byte {
		path.LineJoin=join
		dst:=make([]byte,5*5)
		if err:=RasterizePathStrokeMask(path,geometry.Identity(),Tile{Width:5,Height:5},StrokeRasterOptions{SamplesPerAxis:4},dst);err!=nil{t.Fatal(err)}
		return dst
	}
	miter:=render(LineJoinMiter)
	bevel:=render(LineJoinBevel)
	round:=render(LineJoinRound)
	// The outer miter wedge reaches farther than the bevel and round joins.
	if miter[0*5+3] <= bevel[0*5+3] { t.Fatalf("miter coverage=%d, bevel=%d",miter[3],bevel[3]) }
	if miter[3] <= round[3] { t.Fatalf("miter coverage=%d, round=%d",miter[3],round[3]) }
}

func TestRasterizePathStrokeMaskClosedContourJoinsAcrossSeam(t *testing.T) {
	p := &Path{
		Stroke: true, StrokeWidth: 1, LineCap: LineCapButt, LineJoin: LineJoinRound,
		Contours: []Contour{{Closed: true, Points: []geometry.Point{
			{X: 2, Y: 2}, {X: 4, Y: 2}, {X: 2, Y: 4},
		}}},
	}
	dst := make([]byte, 5*5)
	if err := RasterizePathStrokeMask(p, geometry.Identity(), Tile{Width: 5, Height: 5},
		StrokeRasterOptions{SamplesPerAxis: 4}, dst); err != nil {
		t.Fatal(err)
	}
	// This sample lies in the outer round sector at the first vertex. It is
	// outside both adjacent segment bodies, so only the closing seam join covers it.
	if got := dst[1*5+1]; got == 0 {
		t.Fatal("closed contour omitted the join between its last and first segments")
	}
}

func TestRasterizePathStrokeMaskClosedTwoPointContourHasNoCaps(t *testing.T) {
	for _, cap := range []struct{name string; style int} {
		{name: "butt", style: LineCapButt},
		{name: "round", style: LineCapRound},
		{name: "square", style: LineCapSquare},
	} {
		t.Run(cap.name, func(t *testing.T) {
			p := lineStrokePath()
			p.LineCap = cap.style
			p.Contours[0].Closed = true
			dst := make([]byte, 5*4)
			if err := RasterizePathStrokeMask(p, geometry.Identity(), Tile{Width: 5, Height: 4},
				StrokeRasterOptions{SamplesPerAxis: 4}, dst); err != nil {
				t.Fatal(err)
			}
			if got := dst[1*5]; got != 0 {
				t.Fatalf("closed two-point contour endpoint coverage=%d, want 0 (no caps)", got)
			}
		})
	}
}

func TestPointInStrokeRoundJoinFillsOnlyOuterSector(t *testing.T) {
	for _, tc := range []struct {
		name string
		next strokeSegment
		outer, opposite geometry.Point
	}{
		{
			name: "counterclockwise",
			next: strokeSegment{dx: 0, dy: 1},
			outer: geometry.Point{X: 0.5, Y: -0.5},
			opposite: geometry.Point{X: -0.5, Y: 0.5},
		},
		{
			name: "clockwise",
			next: strokeSegment{dx: 0, dy: -1},
			outer: geometry.Point{X: 0.5, Y: 0.5},
			opposite: geometry.Point{X: -0.5, Y: -0.5},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prev := strokeSegment{dx: 1, dy: 0}
			vertex := geometry.Point{}
			if !pointInStrokeJoin(tc.outer, vertex, prev, tc.next, 1, LineJoinRound, 10) {
				t.Fatal("round join omitted a point in the outer turn sector")
			}
			if pointInStrokeJoin(tc.opposite, vertex, prev, tc.next, 1, LineJoinRound, 10) {
				t.Fatal("round join incorrectly filled the opposite, non-stroke sector")
			}
		})
	}
}

func TestPointInStrokeRoundJoinRetainsNearCollinearTurn(t *testing.T) {
	prev := strokeSegment{dx: 1, dy: 0}
	next := strokeSegment{dx: 1, dy: 1e-13}
	if !pointInStrokeJoin(geometry.Point{X: 0, Y: -0.5}, geometry.Point{}, prev, next, 1, LineJoinRound, 10) {
		t.Fatal("round join discarded a representable near-collinear outer sector")
	}
}

func TestRasterizePathStrokeMaskBudgetIncludesPathComplexity(t *testing.T) {
	p:=lineStrokePath()
	p.Contours[0].Points=[]geometry.Point{{X:0,Y:0},{X:1,Y:0},{X:1,Y:1},{X:2,Y:1}}
	if err:=RasterizePathStrokeMask(p,geometry.Identity(),Tile{Width:1,Height:1},StrokeRasterOptions{SamplesPerAxis:1,MaxSampleEvaluations:1},make([]byte,1));err==nil {
		t.Fatal("accepted sample budget that ignores segment and join work")
	}
}


func TestRasterizePathStrokeMaskRejectsOverflowingSegmentDeltaAtomically(t *testing.T) {
	max := math.MaxFloat64
	p := &Path{
		Stroke: true, StrokeWidth: 1, LineCap: LineCapButt,
		LineJoin: LineJoinBevel,
		Contours: []Contour{{Points: []geometry.Point{{X: -max, Y: 0}, {X: max, Y: 0}}}},
	}
	dst := []byte{0x5a}
	err := RasterizePathStrokeMask(p, geometry.Identity(), Tile{Width: 1, Height: 1}, StrokeRasterOptions{}, dst)
	if err == nil {
		t.Fatal("accepted a segment whose coordinate delta overflows")
	}
	if dst[0] != 0x5a {
		t.Fatalf("destination changed before geometry validation completed: %x", dst[0])
	}
}

func TestRasterizePathStrokeMaskRejectsOverflowingMiterExpansionAtomically(t *testing.T) {
	max := math.MaxFloat64
	p := &Path{
		Stroke: true, StrokeWidth: 2e150, LineCap: LineCapButt,
		LineJoin: LineJoinMiter, MiterLimit: 1e158,
		Contours: []Contour{{Points: []geometry.Point{{X: max, Y: 0}, {X: max, Y: 1}}}},
	}
	dst := []byte{0x6b}
	err := RasterizePathStrokeMask(p, geometry.Identity(), Tile{Width: 1, Height: 1}, StrokeRasterOptions{}, dst)
	if err == nil {
		t.Fatal("accepted a miter expansion that overflows coordinates")
	}
	if dst[0] != 0x6b {
		t.Fatalf("destination changed before expansion validation completed: %x", dst[0])
	}
}


// A stroke centered on a pixel boundary covers only half of the adjacent
// pixel row. Keep this separate from the full-coverage center-pixel fixture.
func TestRasterizePathStrokeMaskComputesFractionalBoundaryCoverage(t *testing.T) {
	path := lineStrokePath()
	path.Contours[0].Points = []geometry.Point{{X: 1, Y: 2}, {X: 4, Y: 2}}
	dst := make([]byte, 5*4)
	if err := RasterizePathStrokeMask(path, geometry.Identity(), Tile{Width: 5, Height: 4},
		StrokeRasterOptions{SamplesPerAxis: 2}, dst); err != nil {
		t.Fatal(err)
	}
	if got := dst[1*5+2]; got != 128 {
		t.Fatalf("boundary coverage=%d, want 128", got)
	}
	if got := dst[2*5+2]; got != 128 {
		t.Fatalf("opposite boundary coverage=%d, want 128", got)
	}
}

func TestRasterizePathStrokeMaskBoundsAggregateGeometryBeforeMutation(t *testing.T) {
	p := lineStrokePath()
	p.Contours[0].Points = []geometry.Point{{X: 1, Y: 1}, {X: 2, Y: 1}, {X: 3, Y: 1}}
	p.ActiveClips = []ClipRegion{{Contours: []Contour{{Points: []geometry.Point{
		{X: 0, Y: 0}, {X: 4, Y: 0}, {X: 4, Y: 4}, {X: 0, Y: 4},
	}}}}}
	dst := []byte{0x5a}
	err := RasterizePathStrokeMask(p, geometry.Identity(), Tile{Width: 1, Height: 1},
		StrokeRasterOptions{MaxGeometryElements: 8}, dst)
	if err == nil { t.Fatal("accepted path and clip geometry above the aggregate element budget") }
	if dst[0] != 0x5a { t.Fatalf("destination changed before geometry budget validation: %x", dst[0]) }
}

func TestRasterizePathStrokeMaskBoundsEmptyContourDescriptors(t *testing.T) {
	p := lineStrokePath()
	p.Contours = make([]Contour, 9)
	dst := []byte{0x6b}
	err := RasterizePathStrokeMask(p, geometry.Identity(), Tile{Width: 1, Height: 1},
		StrokeRasterOptions{MaxGeometryElements: 8}, dst)
	if err == nil { t.Fatal("accepted empty contour descriptors above the geometry budget") }
	if dst[0] != 0x6b { t.Fatalf("destination changed before contour budget validation: %x", dst[0]) }
}

func TestRasterizePathStrokeMaskGeometryBudgetCanBeRaised(t *testing.T) {
	p := lineStrokePath()
	dst := make([]byte, 5*4)
	if err := RasterizePathStrokeMask(p, geometry.Identity(), Tile{Width: 5, Height: 4},
		StrokeRasterOptions{MaxGeometryElements: 16}, dst); err != nil {
		t.Fatalf("raised geometry budget rejected ordinary stroke: %v", err)
	}
}

func TestStrokeJoinGeometryRejectsInvalidIndices(t *testing.T) {
	points := []geometry.Point{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}}
	segs := []strokeSegment{{}, {}, {}}
	if _, _, _, ok := strokeJoinGeometry(points, segs, true, 3); ok {
		t.Fatal("accepted closed join index beyond segment count")
	}
	if _, _, _, ok := strokeJoinGeometry(points, segs[:2], true, 0); ok {
		t.Fatal("accepted inconsistent closed point/segment counts")
	}
	// A closed two-point contour is represented by one undirected segment:
	// its sole helper slot is valid but resolves to the same segment twice.
	degeneratePoints := points[:2]
	degenerateSegs := segs[:1]
	_, prev, next, ok := strokeJoinGeometry(degeneratePoints, degenerateSegs, true, 0)
	if !ok || prev != next {
		t.Fatal("closed two-point contour did not resolve as a no-op join")
	}
	if _, _, _, ok := strokeJoinGeometry(degeneratePoints, degenerateSegs, true, 1); ok {
		t.Fatal("accepted a closed two-point join index beyond its sole slot")
	}
	if _, _, _, ok := strokeJoinGeometry(points, segs[:2], false, 1); ok {
		t.Fatal("accepted open join without a successor segment")
	}
}

func TestStrokeDashContoursSplitsAndCarriesPhaseAcrossVertices(t *testing.T) {
	contours:=[][]geometry.Point{{{X:0,Y:0},{X:5,Y:0},{X:10,Y:0}}}
	runs,closed,err:=strokeDashContours(contours,[]bool{false},[]float64{3,2},0,DefaultMaxStrokeGeometryElements)
	if err!=nil { t.Fatal(err) }
	if len(runs)!=2 || len(closed)!=2 { t.Fatalf("got %d runs, want 2",len(runs)) }
	if !samePoint(runs[0][0],geometry.Point{X:0,Y:0}) || !samePoint(runs[0][len(runs[0])-1],geometry.Point{X:3,Y:0}) { t.Fatalf("unexpected first dash: %#v",runs[0]) }
	if !samePoint(runs[1][0],geometry.Point{X:5,Y:0}) || !samePoint(runs[1][len(runs[1])-1],geometry.Point{X:8,Y:0}) { t.Fatalf("unexpected second dash: %#v",runs[1]) }
}

func TestStrokeDashContoursAppliesNegativePhaseAndZeroEntries(t *testing.T) {
	contours:=[][]geometry.Point{{{X:0,Y:0},{X:10,Y:0}}}
	runs,_,err:=strokeDashContours(contours,[]bool{false},[]float64{0,2,3,1},-1,DefaultMaxStrokeGeometryElements)
	if err!=nil { t.Fatal(err) }
	if len(runs)==0 { t.Fatal("expected visible dash runs") }
	if !finitePoint(runs[0][0]) { t.Fatalf("non-finite dash start: %#v",runs[0][0]) }
}

func TestStrokeDashContoursMergesClosedSeamRun(t *testing.T) {
	contours:=[][]geometry.Point{{{X:0,Y:0},{X:4,Y:0},{X:4,Y:4},{X:0,Y:4}}}
	runs,closed,err:=strokeDashContours(contours,[]bool{true},[]float64{20,2},0,DefaultMaxStrokeGeometryElements)
	if err!=nil { t.Fatal(err) }
	if len(runs)!=1 || len(closed)!=1 || !closed[0] { t.Fatalf("expected one closed run, got runs=%d closed=%v",len(runs),closed) }
}

func TestStrokeDashContoursRepeatsOddLengthPDFPattern(t *testing.T) {
	contours := [][]geometry.Point{{{X: 0, Y: 0}, {X: 12, Y: 0}}}
	runs, closed, err := strokeDashContours(contours, []bool{false}, []float64{2, 1, 3}, 0, DefaultMaxStrokeGeometryElements)
	if err != nil {
		t.Fatal(err)
	}
	want := [][]geometry.Point{
		{{X: 0, Y: 0}, {X: 2, Y: 0}},
		{{X: 3, Y: 0}, {X: 6, Y: 0}},
		{{X: 8, Y: 0}, {X: 9, Y: 0}},
	}
	if len(runs) != len(want) || len(closed) != len(want) {
		t.Fatalf("got %d runs and %d closed flags, want %d", len(runs), len(closed), len(want))
	}
	for i := range want {
		if closed[i] || len(runs[i]) != len(want[i]) {
			t.Fatalf("run %d topology = %#v closed=%v, want open two-point run", i, runs[i], closed[i])
		}
		for j := range want[i] {
			if !samePoint(runs[i][j], want[i][j]) {
				t.Fatalf("run %d point %d = %#v, want %#v", i, j, runs[i][j], want[i][j])
			}
		}
	}
}

func TestRasterizePathStrokeMaskAcceptsOddLengthPDFDashPattern(t *testing.T) {
	path := lineStrokePath()
	path.Contours[0].Points = []geometry.Point{{X: 0, Y: 2}, {X: 8, Y: 2}}
	path.DashPattern = []float64{1}
	dst := make([]byte, 10*5)
	if err := RasterizePathStrokeMask(path, geometry.Identity(), Tile{Width: 10, Height: 5},
		StrokeRasterOptions{SamplesPerAxis: 2}, dst); err != nil {
		t.Fatalf("odd-length PDF dash array rejected: %v", err)
	}
	if dst[2*10+0] == 0 || dst[2*10+1] != 0 || dst[2*10+2] == 0 || dst[2*10+3] != 0 {
		t.Fatalf("single-entry dash array was not repeated as alternating dash/gap pairs: %v", dst[2*10:2*10+8])
	}
}

func TestTransformHairlinePathRepeatsOddLengthPDFDashPattern(t *testing.T) {
	path := lineStrokePath()
	path.StrokeWidth = 0
	path.Contours[0].Points = []geometry.Point{{X: 0, Y: 2}, {X: 9, Y: 2}}
	path.DashPattern = []float64{2, 1, 3}
	got, err := transformHairlinePath(path, geometry.Identity(), DefaultMaxStrokeGeometryElements)
	if err != nil {
		t.Fatalf("odd-length hairline dash array rejected: %v", err)
	}
	if len(got.DashPattern) != 0 || len(got.Contours) != 3 {
		t.Fatalf("hairline conversion produced %d contours and pattern %v, want 3 pre-split runs", len(got.Contours), got.DashPattern)
	}
}

func TestRasterizePathStrokeMaskRendersDashGaps(t *testing.T) {
	p:=lineStrokePath()
	p.Contours[0].Points=[]geometry.Point{{X:1,Y:2},{X:9,Y:2}}
	p.DashPattern=[]float64{2,2}
	dst:=make([]byte,12*5)
	if err:=RasterizePathStrokeMask(p,geometry.Identity(),Tile{Width:12,Height:5},StrokeRasterOptions{SamplesPerAxis:2},dst);err!=nil { t.Fatal(err) }
	covered:=func(x int)bool{return dst[2*12+x]>0}
	if !covered(1) || covered(3) || !covered(5) || covered(7) { t.Fatalf("unexpected dash coverage: x1=%v x3=%v x5=%v x7=%v",covered(1),covered(3),covered(5),covered(7)) }
}

func TestRasterizePathStrokeMaskMeasuresDashesInUserSpaceUnderAffineTransforms(t *testing.T) {
	// The dashed path and its explicit on-runs must rasterize identically under
	// every CTM. This catches implementations that measure dash lengths after
	// applying non-uniform scale or shear instead of along the user-space path.
	cases := []struct {
		name string
		transform geometry.Matrix
		tile Tile
	}{
		{
			name: "non-uniform scale",
			transform: geometry.Matrix{A: 2, D: 1},
			tile: Tile{Width: 22, Height: 6},
		},
		{
			name: "shear",
			transform: geometry.Matrix{A: 1, B: 0.5, C: 0, D: 1},
			tile: Tile{Width: 12, Height: 10},
		},
		{
			name: "rotation non-uniform scale and shear",
			transform: geometry.Matrix{A: 0, B: 2, C: -1, D: 0.5, E: 12, F: 2},
			tile: Tile{Width: 16, Height: 12},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dashed := &Path{
				Stroke: true, StrokeWidth: 1, LineCap: LineCapButt,
				LineJoin: LineJoinMiter, MiterLimit: 10,
				DashPattern: []float64{2, 2},
				Contours: []Contour{{Points: []geometry.Point{{X: 1, Y: 2}, {X: 9, Y: 2}}}},
			}
			explicitRuns := &Path{
				Stroke: true, StrokeWidth: 1, LineCap: LineCapButt,
				LineJoin: LineJoinMiter, MiterLimit: 10,
				Contours: []Contour{
					{Points: []geometry.Point{{X: 1, Y: 2}, {X: 3, Y: 2}}},
					{Points: []geometry.Point{{X: 5, Y: 2}, {X: 7, Y: 2}}},
				},
			}
			got := make([]byte, tc.tile.Width*tc.tile.Height)
			want := make([]byte, len(got))
			options := StrokeRasterOptions{SamplesPerAxis: 4}
			if err := RasterizePathStrokeMask(dashed, tc.transform, tc.tile, options, got); err != nil {
				t.Fatal(err)
			}
			if err := RasterizePathStrokeMask(explicitRuns, tc.transform, tc.tile, options, want); err != nil {
				t.Fatal(err)
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("transformed dashed mask differs from explicit user-space runs at pixel (%d,%d): got %d, want %d",
						i%tc.tile.Width, i/tc.tile.Width, got[i], want[i])
				}
			}
		})
	}
}

func TestStrokeDashContoursHandlesZeroLengthDashAndGapEntries(t *testing.T) {
	contours := [][]geometry.Point{{{X: 0, Y: 0}, {X: 10, Y: 0}}}
	tests := []struct {
		name    string
		pattern []float64
		wantX   [][]float64
	}{
		{
			name:    "zero length dash",
			pattern: []float64{0, 2, 3, 1},
			wantX:   [][]float64{{2, 5}, {8, 10}},
		},
		{
			name:    "zero length gap joins adjacent dashes",
			pattern: []float64{2, 0, 3, 1},
			// The zero gap joins the 2- and 3-unit on intervals. The
			// original contour vertex at x=2 remains in the merged run.
			// The second on-interval also retains the source vertex at x=8.
			wantX: [][]float64{{0, 2, 5}, {6, 8, 10}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runs, closed, err := strokeDashContours(contours, []bool{false}, tc.pattern, 0, 128)
			if err != nil {
				t.Fatal(err)
			}
			if len(runs) != len(tc.wantX) || len(closed) != len(tc.wantX) {
				t.Fatalf("got %d runs and %d closed flags, want %d", len(runs), len(closed), len(tc.wantX))
			}
			for i, want := range tc.wantX {
				if closed[i] || len(runs[i]) != len(want) {
					t.Fatalf("run %d = %#v closed=%v, want an open run with %d points", i, runs[i], closed[i], len(want))
				}
				for j, x := range want {
					if runs[i][j] != (geometry.Point{X: x, Y: 0}) {
						t.Fatalf("run %d point %d = %#v, want x=%v", i, j, runs[i][j], x)
					}
				}
			}
		})
	}
}

func TestStrokeDashContoursMergesClosedPathRunAcrossSeam(t *testing.T) {
	contours := [][]geometry.Point{{
		{X: 0, Y: 0}, {X: 4, Y: 0}, {X: 4, Y: 4}, {X: 0, Y: 4},
	}}
	runs, closed, err := strokeDashContours(contours, []bool{true}, []float64{10, 2}, 0, 128)
	if err != nil {
		t.Fatal(err)
	}
	want := []geometry.Point{
		{X: 0, Y: 4}, {X: 0, Y: 0}, {X: 4, Y: 0}, {X: 4, Y: 4}, {X: 2, Y: 4},
	}
	if len(runs) != 1 || len(closed) != 1 || closed[0] {
		t.Fatalf("got %d runs and closed flags %v, want one open seam-joined run", len(runs), closed)
	}
	if len(runs[0]) != len(want) {
		t.Fatalf("seam-joined run has %d points, want %d: %#v", len(runs[0]), len(want), runs[0])
	}
	for i := range want {
		if !samePoint(runs[0][i], want[i]) {
			t.Fatalf("seam-joined point %d = %#v, want %#v", i, runs[0][i], want[i])
		}
	}
}

func TestStrokeDashContoursPreservesFullyDashedClosedPath(t *testing.T) {
	contours := [][]geometry.Point{{
		{X: 0, Y: 0}, {X: 4, Y: 0}, {X: 4, Y: 4}, {X: 0, Y: 4},
	}}
	runs, closed, err := strokeDashContours(contours, []bool{true}, []float64{100, 1}, 0, 128)
	if err != nil {
		t.Fatal(err)
	}
	want := []geometry.Point{{X: 0, Y: 0}, {X: 4, Y: 0}, {X: 4, Y: 4}, {X: 0, Y: 4}}
	if len(runs) != 1 || len(closed) != 1 || !closed[0] {
		t.Fatalf("got %d runs and closed flags %v, want one closed run", len(runs), closed)
	}
	if len(runs[0]) != len(want) {
		t.Fatalf("closed run has %d points, want %d: %#v", len(runs[0]), len(want), runs[0])
	}
	for i := range want {
		if !samePoint(runs[0][i], want[i]) {
			t.Fatalf("closed run point %d = %#v, want %#v", i, runs[0][i], want[i])
		}
	}
}

func TestStrokeDashContoursChargesDashPatternAgainstBudget(t *testing.T) {
	pattern := []float64{1, 1, 1}
	if _, _, err := strokeDashContours(nil, nil, pattern, 0, len(pattern)-1); err == nil {
		t.Fatal("accepted dash metadata larger than the segmentation budget")
	}
	runs, closed, err := strokeDashContours(nil, nil, pattern, 0, len(pattern))
	if err != nil {
		t.Fatalf("exact dash-metadata budget rejected an empty path: %v", err)
	}
	if len(runs) != 0 || len(closed) != 0 {
		t.Fatalf("empty path produced runs=%v closed=%v", runs, closed)
	}
}

func TestRasterizePathStrokeMaskChargesDashPatternAgainstGeometryBudget(t *testing.T) {
	path := &Path{
		Stroke: true, StrokeWidth: 1, LineCap: LineCapButt,
		LineJoin: LineJoinMiter, MiterLimit: 10,
		DashPattern: []float64{1, 1, 1},
	}
	dst := []byte{0x5a}
	err := RasterizePathStrokeMask(path, geometry.Identity(), Tile{Width: 1, Height: 1},
		StrokeRasterOptions{MaxGeometryElements: 2}, dst)
	if err == nil {
		t.Fatal("accepted dash metadata beyond the aggregate geometry budget")
	}
	if dst[0] != 0x5a {
		t.Fatalf("budget rejection modified destination: got %d, want %d", dst[0], 0x5a)
	}
}

func TestTransformHairlinePathChargesDashPatternAgainstGeometryBudget(t *testing.T) {
	path := &Path{
		Stroke: true, StrokeWidth: 0, DashPattern: []float64{1, 1, 1},
	}
	if _, err := transformHairlinePath(path, geometry.Identity(), 2); err == nil {
		t.Fatal("accepted hairline dash metadata beyond the geometry budget")
	}
	if _, err := transformHairlinePath(path, geometry.Identity(), 3); err != nil {
		t.Fatalf("exact dash-metadata budget rejected an empty hairline path: %v", err)
	}
}

func TestStrokeDashContoursEnforcesDerivedGeometryBudget(t *testing.T) {
	contours:=[][]geometry.Point{{{X:0,Y:0},{X:100,Y:0}}}
	if _,_,err:=strokeDashContours(contours,[]bool{false},[]float64{0.01,0.01},0,32);err==nil {
		t.Fatal("expected dense dash segmentation to exceed geometry budget")
	}
}

func TestStrokeDashContoursRejectsUnrepresentableProgress(t *testing.T) {
	contours:=[][]geometry.Point{{{X:1e16,Y:0},{X:1e16+2,Y:0}}}
	if _,_,err:=strokeDashContours(contours,[]bool{false},[]float64{1e-10,1e-10},0,64);err==nil {
		t.Fatal("expected dash segmentation without representable progress to fail")
	}
}

func TestStrokeDashContoursRejectsInvalidDashStateWithoutPanicking(t *testing.T) {
	tests := []struct {
		name    string
		pattern []float64
		phase   float64
	}{
		{name: "empty pattern"},
		{name: "all zero entries", pattern: []float64{0, 0}},
		{name: "negative entry", pattern: []float64{1, -1}},
		{name: "NaN entry", pattern: []float64{1, math.NaN()}},
		{name: "infinite entry", pattern: []float64{1, math.Inf(1)}},
		{name: "NaN phase", pattern: []float64{1, 1}, phase: math.NaN()},
		{name: "infinite phase", pattern: []float64{1, 1}, phase: math.Inf(1)},
		{name: "even period overflow", pattern: []float64{math.MaxFloat64, math.MaxFloat64}},
		{name: "odd repeated period overflow", pattern: []float64{math.MaxFloat64}},
	}
	contours := [][]geometry.Point{{{X: 0, Y: 0}, {X: 4, Y: 0}}}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, input := range []struct {
				name     string
				contours [][]geometry.Point
				closed   []bool
			}{
				{name: "non-empty", contours: contours, closed: []bool{false}},
				{name: "empty", contours: nil, closed: nil},
			} {
				t.Run(input.name, func(t *testing.T) {
					runs, closed, err := strokeDashContours(input.contours, input.closed, test.pattern, test.phase, 64)
					if err == nil {
						t.Fatalf("accepted invalid dash state: pattern=%v phase=%v", test.pattern, test.phase)
					}
					if runs != nil || closed != nil {
						t.Fatalf("invalid dash state returned partial output: runs=%v closed=%v", runs, closed)
					}
				})
			}
		})
	}
}

func TestRasterizePathStrokeMaskRejectsInvalidDashParametersAtomically(t *testing.T) {
	cases := []struct {
		name string
		pattern []float64
		phase float64
	}{
		{name: "negative entry", pattern: []float64{1, -1}},
		{name: "zero period", pattern: []float64{0, 0}},
		{name: "NaN entry", pattern: []float64{math.NaN(), 1}},
		{name: "infinite entry", pattern: []float64{math.Inf(1), 1}},
		{name: "period overflow", pattern: []float64{math.MaxFloat64, math.MaxFloat64}},
		{name: "odd repeated period overflow", pattern: []float64{math.MaxFloat64}},
		{name: "NaN phase", pattern: []float64{1, 1}, phase: math.NaN()},
		{name: "infinite phase", pattern: []float64{1, 1}, phase: math.Inf(1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := lineStrokePath()
			path.DashPattern = tc.pattern
			path.DashPhase = tc.phase
			dst := []byte{0x5a}
			if err := RasterizePathStrokeMask(path, geometry.Identity(), Tile{Width: 1, Height: 1}, StrokeRasterOptions{}, dst); err == nil {
				t.Fatal("accepted invalid dash parameters")
			}
			if dst[0] != 0x5a {
				t.Fatalf("modified destination on invalid dash parameters: got %d, want %d", dst[0], 0x5a)
			}
		})
	}
}

func TestStrokeDashContoursPreservesOriginalVertexInsideOnRun(t *testing.T) {
	contours := [][]geometry.Point{{{X: 0, Y: 0}, {X: 5, Y: 0}, {X: 10, Y: 0}}}
	runs, closed, err := strokeDashContours(contours, []bool{false}, []float64{6, 4}, 0, DefaultMaxStrokeGeometryElements)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || len(closed) != 1 || closed[0] {
		t.Fatalf("got runs=%d closed=%v, want one open run", len(runs), closed)
	}
	want := []geometry.Point{{X: 0, Y: 0}, {X: 5, Y: 0}, {X: 6, Y: 0}}
	if len(runs[0]) != len(want) {
		t.Fatalf("dash run has %d points, want %d: %#v", len(runs[0]), len(want), runs[0])
	}
	for i := range want {
		if !samePoint(runs[0][i], want[i]) {
			t.Fatalf("dash point %d = %#v, want %#v", i, runs[0][i], want[i])
		}
	}
}

func TestStrokeDashContoursMergesOnlyTheClosedSeamOnRun(t *testing.T) {
	contours := [][]geometry.Point{{{X: 0, Y: 0}, {X: 4, Y: 0}, {X: 4, Y: 4}, {X: 0, Y: 4}}}
	runs, closed, err := strokeDashContours(contours, []bool{true}, []float64{3, 2}, 1, DefaultMaxStrokeGeometryElements)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 3 || len(closed) != 3 {
		t.Fatalf("got %d runs, want 3 seam-aware runs", len(runs))
	}
	for i, isClosed := range closed {
		if isClosed {
			t.Fatalf("dash run %d was marked closed; separated dash runs must retain caps", i)
		}
	}
	wantSeamRun := []geometry.Point{{X: 0, Y: 2}, {X: 0, Y: 0}, {X: 2, Y: 0}}
	if len(runs[0]) != len(wantSeamRun) {
		t.Fatalf("merged seam run has %d points, want %d: %#v", len(runs[0]), len(wantSeamRun), runs[0])
	}
	for i := range wantSeamRun {
		if !samePoint(runs[0][i], wantSeamRun[i]) {
			t.Fatalf("merged seam point %d = %#v, want %#v", i, runs[0][i], wantSeamRun[i])
		}
	}
}

func TestStrokeDashContoursNormalizesPositiveAndNegativePhaseAtBoundaries(t *testing.T) {
	contours := [][]geometry.Point{{{X: 0, Y: 0}, {X: 10, Y: 0}}}
	cases := []struct {
		name  string
		phase float64
		want  [][2]float64
	}{
		{name: "zero", phase: 0, want: [][2]float64{{0, 2}, {4, 6}, {8, 10}}},
		{name: "inside on", phase: 1, want: [][2]float64{{0, 1}, {3, 5}, {7, 9}}},
		{name: "exact on boundary", phase: 2, want: [][2]float64{{2, 4}, {6, 8}}},
		{name: "inside off", phase: 3, want: [][2]float64{{1, 3}, {5, 7}, {9, 10}}},
		{name: "negative equivalent", phase: -1, want: [][2]float64{{1, 3}, {5, 7}, {9, 10}}},
		{name: "one full period", phase: 4, want: [][2]float64{{0, 2}, {4, 6}, {8, 10}}},
		{name: "negative full period", phase: -4, want: [][2]float64{{0, 2}, {4, 6}, {8, 10}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runs, closed, err := strokeDashContours(contours, []bool{false}, []float64{2, 2}, tc.phase, DefaultMaxStrokeGeometryElements)
			if err != nil {
				t.Fatal(err)
			}
			if len(runs) != len(tc.want) || len(closed) != len(tc.want) {
				t.Fatalf("got %d runs, want %d: %#v", len(runs), len(tc.want), runs)
			}
			for i, want := range tc.want {
				if closed[i] || len(runs[i]) != 2 {
					t.Fatalf("run %d topology = %#v closed=%v", i, runs[i], closed[i])
				}
				if runs[i][0].X != want[0] || runs[i][1].X != want[1] || runs[i][0].Y != 0 || runs[i][1].Y != 0 {
					t.Fatalf("run %d = %#v, want x=[%v,%v]", i, runs[i], want[0], want[1])
				}
			}
		})
	}
}

func TestStrokeDashContoursRestartsPhaseForEachSubpath(t *testing.T) {
	contours := [][]geometry.Point{
		{{X: 0, Y: 0}, {X: 5, Y: 0}},
		{{X: 10, Y: 0}, {X: 15, Y: 0}},
	}
	runs, closed, err := strokeDashContours(contours, []bool{false, false}, []float64{2, 2}, 0, DefaultMaxStrokeGeometryElements)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 4 || len(closed) != 4 {
		t.Fatalf("got %d runs, want four independently phased runs: %#v", len(runs), runs)
	}
	want := [][2]float64{{0, 2}, {4, 5}, {10, 12}, {14, 15}}
	for i, interval := range want {
		if len(runs[i]) != 2 || runs[i][0].X != interval[0] || runs[i][1].X != interval[1] || closed[i] {
			t.Fatalf("run %d = %#v closed=%v, want [%v,%v] open", i, runs[i], closed[i], interval[0], interval[1])
		}
	}
}


func TestStrokeDashContoursPreservesPhaseAcrossZeroLengthEdges(t *testing.T) {
	contours := [][]geometry.Point{
		{{X: 0, Y: 0}, {X: 2, Y: 0}, {X: 2, Y: 0}, {X: 5, Y: 0}},
	}
	runs, closed, err := strokeDashContours(contours, []bool{false}, []float64{2, 1}, 0, 32)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 || len(closed) != 2 {
		t.Fatalf("got %d runs and %d closed flags, want 2 runs", len(runs), len(closed))
	}
	want := [][]geometry.Point{
		{{X: 0, Y: 0}, {X: 2, Y: 0}},
		{{X: 3, Y: 0}, {X: 5, Y: 0}},
	}
	for i := range want {
		if closed[i] {
			t.Fatalf("open contour run %d marked closed", i)
		}
		if len(runs[i]) != len(want[i]) {
			t.Fatalf("run %d has %d points, want %d: %#v", i, len(runs[i]), len(want[i]), runs[i])
		}
		for j := range want[i] {
			if !samePoint(runs[i][j], want[i][j]) {
				t.Fatalf("run %d point %d = %#v, want %#v", i, j, runs[i][j], want[i][j])
			}
		}
	}
}

func TestRasterizePathStrokeMaskIntersectsDashRunsWithActiveClip(t *testing.T) {
	clip := []ClipRegion{{
		Contours: []Contour{{Points: []geometry.Point{
			{X: 0, Y: 0}, {X: 6, Y: 0}, {X: 6, Y: 4}, {X: 0, Y: 4},
		}}},
	}}
	dashed := lineStrokePath()
	dashed.Contours[0].Points = []geometry.Point{{X: 1, Y: 2}, {X: 9, Y: 2}}
	dashed.DashPattern = []float64{2, 2}
	dashed.ActiveClips = clip

	explicitRuns := lineStrokePath()
	explicitRuns.Contours = []Contour{
		{Points: []geometry.Point{{X: 1, Y: 2}, {X: 3, Y: 2}}},
		{Points: []geometry.Point{{X: 5, Y: 2}, {X: 7, Y: 2}}},
	}
	explicitRuns.ActiveClips = clip

	const width, height = 10, 5
	got := make([]byte, width*height)
	want := make([]byte, len(got))
	options := StrokeRasterOptions{SamplesPerAxis: 4}
	if err := RasterizePathStrokeMask(dashed, geometry.Identity(), Tile{Width: width, Height: height}, options, got); err != nil {
		t.Fatal(err)
	}
	if err := RasterizePathStrokeMask(explicitRuns, geometry.Identity(), Tile{Width: width, Height: height}, options, want); err != nil {
		t.Fatal(err)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("dash/clip mask differs from explicitly segmented clipped path at (%d,%d): got %d, want %d",
				i%width, i/width, got[i], want[i])
		}
	}
	if got[2*width+3] != 0 {
		t.Fatalf("dash gap received clipped coverage: %d", got[2*width+3])
	}
	if got[2*width+6] != 0 {
		t.Fatalf("stroke outside active clip received coverage: %d", got[2*width+6])
	}
}

func TestStrokeDashContoursClosedSeamPreservesRunGeometryUnderClip(t *testing.T) {
	clip := []ClipRegion{{
		Contours: []Contour{{Points: []geometry.Point{
			{X: -1, Y: -1}, {X: 3, Y: -1}, {X: 3, Y: 5}, {X: -1, Y: 5},
		}}},
	}}
	contours := [][]geometry.Point{{
		{X: 0, Y: 0}, {X: 4, Y: 0}, {X: 4, Y: 4}, {X: 0, Y: 4},
	}}
	runs, closed, err := strokeDashContours(contours, []bool{true}, []float64{3, 2}, 1, 128)
	if err != nil {
		t.Fatal(err)
	}
	want := [][]geometry.Point{
		{{X: 0, Y: 2}, {X: 0, Y: 0}, {X: 2, Y: 0}},
		{{X: 4, Y: 0}, {X: 4, Y: 3}},
		{{X: 3, Y: 4}, {X: 0, Y: 4}},
	}
	if len(runs) != len(want) || len(closed) != len(want) {
		t.Fatalf("got %d runs and %d closed flags, want %d open runs", len(runs), len(closed), len(want))
	}
	for i := range want {
		if closed[i] || len(runs[i]) != len(want[i]) {
			t.Fatalf("run %d topology = %#v closed=%v, want %#v open", i, runs[i], closed[i], want[i])
		}
		for j := range want[i] {
			if !samePoint(runs[i][j], want[i][j]) {
				t.Fatalf("run %d point %d = %#v, want %#v", i, j, runs[i][j], want[i][j])
			}
		}
	}

	// Keep the raster integration check independent of a hand-authored stroke
	// coverage oracle at the seam endpoints: the active clip must still reject
	// all samples beyond its right edge.
	dashed := &Path{
		Stroke: true, StrokeWidth: 1, LineCap: LineCapButt,
		LineJoin: LineJoinRound, MiterLimit: 10,
		DashPattern: []float64{3, 2}, DashPhase: 1,
		Contours: []Contour{{Closed: true, Points: contours[0]}},
		ActiveClips: clip,
	}
	const width, height = 6, 6
	mask := make([]byte, width*height)
	if err := RasterizePathStrokeMask(dashed, geometry.Identity(), Tile{Width: width, Height: height},
		StrokeRasterOptions{SamplesPerAxis: 4}, mask); err != nil {
		t.Fatal(err)
	}
	if mask[2*width+4] != 0 {
		t.Fatalf("stroke outside active clip received coverage: %d", mask[2*width+4])
	}
	if mask[0] == 0 {
		t.Fatal("closed dash seam produced no raster coverage")
	}
}

func TestRasterizePathStrokeMaskBudgetIncludesContourTraversal(t *testing.T) {
	t.Run("degenerate path contours", func(t *testing.T) {
		p := lineStrokePath()
		p.Contours = make([]Contour, 8)
		for i := range p.Contours {
			p.Contours[i] = Contour{Points: []geometry.Point{{X: float64(i), Y: 0}}}
		}
		err := RasterizePathStrokeMask(p, geometry.Identity(), Tile{Width: 1, Height: 1},
			StrokeRasterOptions{SamplesPerAxis: 1, MaxSampleEvaluations: 4}, make([]byte, 1))
		if err == nil {
			t.Fatal("accepted path contour traversal beyond the sample evaluation budget")
		}
	})

	t.Run("empty active clips", func(t *testing.T) {
		p := lineStrokePath()
		p.ActiveClips = make([]ClipRegion, 8)
		err := RasterizePathStrokeMask(p, geometry.Identity(), Tile{Width: 1, Height: 1},
			StrokeRasterOptions{SamplesPerAxis: 1, MaxSampleEvaluations: 4}, make([]byte, 1))
		if err == nil {
			t.Fatal("accepted active clip traversal beyond the sample evaluation budget")
		}
	})
}

func TestRasterizePathStrokeMaskBudgetIncludesDerivedGeometryCopies(t *testing.T) {
	t.Run("normalized contours and segments", func(t *testing.T) {
		p := lineStrokePath()
		dst := []byte{0xa5}
		err := RasterizePathStrokeMask(p, geometry.Identity(), Tile{Width: 1, Height: 1},
			StrokeRasterOptions{SamplesPerAxis: 1, MaxGeometryElements: 8}, dst)
		if err == nil {
			t.Fatal("accepted derived normalized and segment geometry beyond the budget")
		}
		if dst[0] != 0xa5 {
			t.Fatalf("budget rejection modified destination: got %#x", dst[0])
		}
	})

	t.Run("converted active clip polygons", func(t *testing.T) {
		p := lineStrokePath()
		p.ActiveClips = []ClipRegion{{Contours: []Contour{{Points: []geometry.Point{
			{X: -1, Y: -1}, {X: 2, Y: -1}, {X: 2, Y: 2}, {X: -1, Y: 2},
		}}}}}
		dst := []byte{0x5a}
		err := RasterizePathStrokeMask(p, geometry.Identity(), Tile{Width: 1, Height: 1},
			StrokeRasterOptions{SamplesPerAxis: 1, MaxGeometryElements: 20}, dst)
		if err == nil {
			t.Fatal("accepted converted active-clip geometry beyond the budget")
		}
		if dst[0] != 0x5a {
			t.Fatalf("budget rejection modified destination: got %#x", dst[0])
		}
	})
}


func TestPointInTriangleHandlesLargeFiniteCoordinates(t *testing.T) {
	const scale = 1e155
	a := geometry.Point{X: 0, Y: 0}
	b := geometry.Point{X: scale, Y: 0}
	c := geometry.Point{X: 0, Y: scale}

	if pointInTriangle(geometry.Point{X: scale, Y: scale}, a, b, c) {
		t.Fatal("accepted a point outside a large finite triangle")
	}
	if !pointInTriangle(geometry.Point{X: scale / 4, Y: scale / 4}, a, b, c) {
		t.Fatal("rejected a point inside a large finite triangle")
	}
	if pointInTriangle(geometry.Point{X: scale, Y: scale}, a, c, b) {
		t.Fatal("orientation result changed when triangle winding was reversed")
	}
}

func TestOrientationSignHandlesOppositeExtremeCoordinates(t *testing.T) {
	const max = 1.7e308
	a := geometry.Point{X: -max, Y: 0}
	b := geometry.Point{X: max, Y: 0}
	c := geometry.Point{X: 0, Y: max}
	if got := orientationSign(a, b, c); got <= 0 {
		t.Fatalf("orientation sign = %d, want positive for a counter-clockwise triangle", got)
	}
}


func TestPointInStrokeRoundJoinRejectsOutsideRadiusAtExtremeScale(t *testing.T) {
	prev := strokeSegment{dx: 1, dy: 0}
	next := strokeSegment{dx: 0, dy: 1}
	point := geometry.Point{X: 1e308, Y: -1e308}
	if pointInStrokeJoin(point, geometry.Point{}, prev, next, 1e308, LineJoinRound, 10) {
		t.Fatal("accepted a point outside the round join radius when squared distances overflow")
	}
}

func TestPointInStrokeRoundJoinHandlesLargeFiniteInteriorPoint(t *testing.T) {
	prev := strokeSegment{dx: 1, dy: 0}
	next := strokeSegment{dx: 0, dy: 1}
	point := geometry.Point{X: 5e307, Y: -5e307}
	if !pointInStrokeJoin(point, geometry.Point{}, prev, next, 1e308, LineJoinRound, 10) {
		t.Fatal("rejected a finite point inside the round join outer sector")
	}
}


func TestPointInStrokeMiterJoinFallsBackNearReversal(t *testing.T) {
	vertex := geometry.Point{}
	prev := strokeSegment{dx: 1, dy: 0}
	next := strokeSegment{dx: -1, dy: 1e-6}
	// This point lies well beyond the tiny bevel wedge. A raw line-intersection
	// calculation is ill-conditioned here and can produce a spuriously short miter.
	point := geometry.Point{X: 0.5, Y: 0}
	if pointInStrokeJoin(point, vertex, prev, next, 1, LineJoinMiter, 10) {
		t.Fatal("near-reversing segments exceeded the miter limit but retained miter coverage")
	}
}

func TestPointInStrokeMiterJoinKeepsOrdinaryMiter(t *testing.T) {
	vertex := geometry.Point{}
	prev := strokeSegment{dx: 1, dy: 0}
	next := strokeSegment{dx: 0, dy: 1}
	point := geometry.Point{X: 0.75, Y: -0.75}
	if !pointInStrokeJoin(point, vertex, prev, next, 1, LineJoinMiter, 10) {
		t.Fatal("ordinary right-angle miter lost expected wedge coverage")
	}
}


func TestPointOnStrokeSegmentRoundCapRejectsOutsideAtExtremeScale(t *testing.T) {
	segment := strokeSegment{
		a: geometry.Point{}, b: geometry.Point{X: 1e308},
		length: 1e308, dx: 1, dy: 0,
	}
	point := geometry.Point{X: -1e308, Y: 1e308}
	if pointOnStrokeSegment(point, segment, 1e308, LineCapRound, true, false) {
		t.Fatal("accepted a point outside the round start cap when squared distances overflow")
	}
}

func TestPointOnStrokeSegmentRoundCapAcceptsLargeFiniteInterior(t *testing.T) {
	segment := strokeSegment{
		a: geometry.Point{}, b: geometry.Point{X: 1e308},
		length: 1e308, dx: 1, dy: 0,
	}
	point := geometry.Point{X: -5e307, Y: 5e307}
	if !pointOnStrokeSegment(point, segment, 1e308, LineCapRound, true, false) {
		t.Fatal("rejected a finite point inside the round start cap")
	}
}

func TestPointOnStrokeSegmentRoundEndCapRejectsOutsideAtExtremeScale(t *testing.T) {
	segment := strokeSegment{
		a: geometry.Point{}, b: geometry.Point{X: 1e308},
		length: 1e308, dx: 1, dy: 0,
	}
	point := geometry.Point{X: 1.7e308, Y: 1e308}
	if pointOnStrokeSegment(point, segment, 1e308, LineCapRound, false, true) {
		t.Fatal("accepted a point outside the round end cap when squared distances overflow")
	}
}


func TestPointOnStrokeSegmentRejectsOverflowingProjectionOutsideFiniteSegment(t *testing.T) {
	segment := strokeSegment{
		a: geometry.Point{X: -1.7e308, Y: 0},
		b: geometry.Point{X: -1.6e308, Y: 0},
		length: 1e307, dx: 1, dy: 0,
	}
	point := geometry.Point{X: 1.7e308, Y: 0}
	for _, cap := range []int{LineCapButt, LineCapSquare, LineCapRound} {
		if pointOnStrokeSegment(point, segment, 1e307, cap, true, true) {
			t.Fatalf("cap %d accepted a point whose projection exceeds the finite segment and cap extension", cap)
		}
	}
}

func TestPointOnStrokeSegmentPreservesOrdinaryCapBoundaries(t *testing.T) {
	segment := strokeSegment{
		a: geometry.Point{}, b: geometry.Point{X: 10},
		length: 10, dx: 1, dy: 0,
	}
	cases := []struct {
		name string
		point geometry.Point
		cap int
		want bool
	}{
		{"butt_inside", geometry.Point{X: 0, Y: 0.5}, LineCapButt, true},
		{"butt_before_start", geometry.Point{X: -0.1, Y: 0}, LineCapButt, false},
		{"square_extension", geometry.Point{X: -0.5, Y: 0}, LineCapSquare, true},
		{"square_beyond_extension", geometry.Point{X: -0.6, Y: 0}, LineCapSquare, false},
		{"round_corner", geometry.Point{X: -0.3, Y: 0.3}, LineCapRound, true},
		{"round_outside", geometry.Point{X: -0.4, Y: 0.4}, LineCapRound, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := pointOnStrokeSegment(tc.point, segment, 0.5, tc.cap, true, false)
			if got != tc.want {
				t.Fatalf("pointOnStrokeSegment(%+v, cap %d) = %v, want %v", tc.point, tc.cap, got, tc.want)
			}
		})
	}
}


func TestPointOnStrokeSegmentRejectsNonFiniteAndDegenerateInputs(t *testing.T) {
	valid := strokeSegment{
		a: geometry.Point{}, b: geometry.Point{X: 1},
		length: 1, dx: 1, dy: 0,
	}
	cases := []struct {
		name string
		point geometry.Point
		segment strokeSegment
		radius float64
	}{
		{"nan_sample", geometry.Point{X: math.NaN(), Y: 0}, valid, 1},
		{"infinite_sample", geometry.Point{X: math.Inf(1), Y: 0}, valid, 1},
		{"nan_radius", geometry.Point{}, valid, math.NaN()},
		{"infinite_radius", geometry.Point{}, valid, math.Inf(1)},
		{"negative_radius", geometry.Point{}, valid, -1},
		{"zero_length_segment", geometry.Point{}, strokeSegment{a: geometry.Point{}, b: geometry.Point{}, dx: 1, dy: 0}, 1},
		{"nan_direction", geometry.Point{}, strokeSegment{a: geometry.Point{}, b: geometry.Point{X: 1}, length: 1, dx: math.NaN(), dy: 0}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if pointOnStrokeSegment(tc.point, tc.segment, tc.radius, LineCapRound, true, true) {
				t.Fatal("accepted non-finite or degenerate stroke segment input")
			}
		})
	}
}

func TestPointOnStrokeSegmentHandlesSmallestRepresentableLength(t *testing.T) {
	tiny := math.SmallestNonzeroFloat64
	segment := strokeSegment{
		a: geometry.Point{}, b: geometry.Point{X: tiny},
		length: tiny, dx: 1, dy: 0,
	}
	if !pointOnStrokeSegment(geometry.Point{X: tiny}, segment, 0, LineCapButt, false, false) {
		t.Fatal("rejected endpoint of the smallest representable non-zero segment")
	}
}


func TestNewStrokeSegmentRejectsZeroLengthEdge(t *testing.T) {
	point := geometry.Point{X: 3, Y: 4}
	if _, err := newStrokeSegment(point, point); err == nil {
		t.Fatal("accepted a zero-length edge that should have been removed during contour normalization")
	}
}

func TestNewStrokeSegmentPreservesSubnormalEdge(t *testing.T) {
	tiny := math.SmallestNonzeroFloat64
	segment, err := newStrokeSegment(geometry.Point{}, geometry.Point{X: tiny})
	if err != nil {
		t.Fatalf("rejected smallest representable non-zero edge: %v", err)
	}
	if segment.length != tiny || segment.dx != 1 || segment.dy != 0 {
		t.Fatalf("subnormal segment = %+v, want length %g and direction (1,0)", segment, tiny)
	}
}

func TestRasterizePathStrokeMaskNormalizesRepeatedOpenAndClosedVertices(t *testing.T) {
	for _, closed := range []bool{false, true} {
		t.Run(map[bool]string{false: "open", true: "closed"}[closed], func(t *testing.T) {
			base := lineStrokePath()
			base.LineCap = LineCapRound
			base.Contours[0].Closed = closed
			repeated := lineStrokePath()
			repeated.LineCap = LineCapRound
			repeated.Contours[0].Closed = closed
			repeated.Contours[0].Points = []geometry.Point{
				{X: 1, Y: 1.5}, {X: 1, Y: 1.5},
				{X: 4, Y: 1.5}, {X: 4, Y: 1.5},
			}
			if closed {
				repeated.Contours[0].Points = append(repeated.Contours[0].Points,
					geometry.Point{X: 1, Y: 1.5}, geometry.Point{X: 1, Y: 1.5})
			}
			want, got := make([]byte, 5*4), make([]byte, 5*4)
			opts := StrokeRasterOptions{SamplesPerAxis: 4}
			tile := Tile{Width: 5, Height: 4}
			if err := RasterizePathStrokeMask(base, geometry.Identity(), tile, opts, want); err != nil {
				t.Fatal(err)
			}
			if err := RasterizePathStrokeMask(repeated, geometry.Identity(), tile, opts, got); err != nil {
				t.Fatal(err)
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("repeated vertices changed coverage at byte %d: got %d, want %d", i, got[i], want[i])
				}
			}
		})
	}
}


func TestPointInStrokeJoinRejectsOverflowingOffsetVertices(t *testing.T) {
	max := math.MaxFloat64
	prev := strokeSegment{
		a: geometry.Point{}, b: geometry.Point{X: 1},
		length: 1, dx: 1, dy: 0,
	}
	next := strokeSegment{
		a: geometry.Point{}, b: geometry.Point{Y: 1},
		length: 1, dx: 0, dy: 1,
	}
	vertex := geometry.Point{X: max, Y: max}
	if pointInStrokeJoin(vertex, vertex, prev, next, max, LineJoinBevel, 10) {
		t.Fatal("accepted a join whose finite offset inputs overflow to non-finite vertices")
	}
}

func TestPointInStrokeJoinPreservesFiniteBevelGeometry(t *testing.T) {
	prev := strokeSegment{
		a: geometry.Point{}, b: geometry.Point{X: 1},
		length: 1, dx: 1, dy: 0,
	}
	next := strokeSegment{
		a: geometry.Point{}, b: geometry.Point{Y: 1},
		length: 1, dx: 0, dy: 1,
	}
	if !pointInStrokeJoin(geometry.Point{X: 0.2, Y: -0.2}, geometry.Point{}, prev, next, 1, LineJoinBevel, 10) {
		t.Fatal("rejected a point inside an ordinary finite bevel join")
	}
}


func TestStrokeMiterGeometryRightAngleAndNearReversal(t *testing.T) {
	prev := strokeSegment{dx: 1, dy: 0}
	right := strokeSegment{dx: 0, dy: 1}
	ratio, bx, by, ok := strokeMiterGeometry(prev, right)
	if !ok || math.Abs(ratio-math.Sqrt2) > 1e-15 || math.Abs(bx+math.Sqrt2/2) > 1e-15 || math.Abs(by-math.Sqrt2/2) > 1e-15 {
		t.Fatalf("right-angle miter geometry = (%g,%g,%g,%v), want (sqrt(2),-sqrt(1/2),sqrt(1/2),true)", ratio, bx, by, ok)
	}

	nearReverse := strokeSegment{dx: -1, dy: 1e-12}
	nearRatio, nx, ny, nearOK := strokeMiterGeometry(prev, nearReverse)
	if !nearOK || nearRatio < 1e11 || nearRatio > 1e13 || math.IsNaN(nx) || math.IsNaN(ny) || math.IsInf(nx, 0) || math.IsInf(ny, 0) {
		t.Fatalf("near-reversing miter geometry = (%g,%g,%g,%v), want finite large ratio and unit bisector", nearRatio, nx, ny, nearOK)
	}

	exactReverse := strokeSegment{dx: -1, dy: 0}
	if _, _, _, reverseOK := strokeMiterGeometry(prev, exactReverse); reverseOK {
		t.Fatal("exactly reversing directions produced a finite miter bisector")
	}
}

func TestStrokeMiterGeometryReturnsFiniteLimitValue(t *testing.T) {
	prev := strokeSegment{dx: 1, dy: 0}
	next := strokeSegment{dx: 0, dy: 1}
	ratio, _, _, ok := strokeMiterGeometry(prev, next)
	if !ok {
		t.Fatal("right-angle miter geometry was rejected")
	}
	if ratio <= 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
		t.Fatalf("invalid miter ratio at limit boundary: %g", ratio)
	}
}


func TestRasterizePathStrokeMaskRejectsNonFiniteActiveClipBeforeMutation(t *testing.T) {
	cases := []struct {
		name  string
		value float64
	}{
		{name: "nan", value: math.NaN()},
		{name: "positive_infinity", value: math.Inf(1)},
		{name: "negative_infinity", value: math.Inf(-1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := lineStrokePath()
			path.ActiveClips = []ClipRegion{{Contours: []Contour{{
				Closed: true,
				Points: []geometry.Point{
					{X: 0, Y: 0}, {X: 5, Y: 0},
					{X: tc.value, Y: 4}, {X: 0, Y: 4},
				},
			}}}}
			dst := []byte{37, 41, 43, 47}
			before := append([]byte(nil), dst...)
			err := RasterizePathStrokeMask(path, geometry.Identity(), Tile{Width: 2, Height: 2},
				StrokeRasterOptions{SamplesPerAxis: 1}, dst)
			if err == nil {
				t.Fatal("accepted non-finite active clipping geometry")
			}
			for i := range before {
				if dst[i] != before[i] {
					t.Fatalf("rejected active clip modified destination: got %v, want %v", dst, before)
				}
			}
		})
	}
}


// FuzzRasterizePathStrokeMaskAffineDeterministic exercises bounded stroke
// geometry, active clipping, and affine sampling while asserting repeatable
// coverage for the same inputs.
func FuzzRasterizePathStrokeMaskAffineDeterministic(f *testing.F) {
	f.Add([]byte{32, 64, 96, 128, 160, 192, 224, 16})
	f.Add([]byte{255, 0, 127, 1, 128, 64, 32, 240})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64 {
			t.Skip()
		}
		at := func(i int) byte {
			if len(data) == 0 {
				return 0
			}
			return data[i%len(data)]
		}
		coordinate := func(i int) float64 {
			return float64(int8(at(i))) / 64
		}
		matrix := geometry.Matrix{
			A: 0.5 + float64(at(0))/128,
			B: coordinate(1) / 4,
			C: coordinate(2) / 4,
			D: 0.5 + float64(at(3))/128,
			E: coordinate(4),
			F: coordinate(5),
		}
		if _, ok := matrix.Inverse(); !ok {
			t.Skip()
		}

		path := &Path{
			Stroke: true,
			StrokeWidth: 0.25 + float64(at(6))/64,
			LineCap: int(at(1) % 3),
			LineJoin: int(at(2) % 3),
			MiterLimit: 2 + float64(at(7))/32,
			Contours: []Contour{{Points: []geometry.Point{
				{X: coordinate(8), Y: coordinate(9)},
				{X: coordinate(10) + 1, Y: coordinate(11)},
				{X: coordinate(12) + 2, Y: coordinate(13)},
				{X: coordinate(14) + 3, Y: coordinate(15)},
			}}},
			ActiveClips: []ClipRegion{{Contours: []Contour{{Closed: true, Points: []geometry.Point{
				{X: -2, Y: -2}, {X: 6, Y: -2}, {X: 6, Y: 6}, {X: -2, Y: 6},
			}}}}},
		}
		if at(0)&1 != 0 {
			path.DashPattern = []float64{0.25 + float64(at(3))/64, 0.25 + float64(at(4))/64}
			path.DashPhase = float64(at(5)) / 32
		}
		tile := Tile{X: 0, Y: 0, Width: 4, Height: 4}
		options := StrokeRasterOptions{SamplesPerAxis: 2}
		first, second := make([]byte, tile.Width*tile.Height), make([]byte, tile.Width*tile.Height)
		if err := RasterizePathStrokeMask(path, matrix, tile, options, first); err != nil {
			t.Fatalf("rasterize bounded affine stroke: %v", err)
		}
		if err := RasterizePathStrokeMask(path, matrix, tile, options, second); err != nil {
			t.Fatalf("repeat affine stroke rasterization: %v", err)
		}
		for i := range first {
			if first[i] != second[i] {
				t.Fatalf("non-deterministic affine stroke coverage at byte %d: %v vs %v", i, first, second)
			}
		}
	})
}


func FuzzStrokeDashContoursOutputInvariants(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11})
	f.Add([]byte{255, 0, 128, 64, 32, 16, 8, 4, 2, 1, 0, 255})
	f.Add([]byte{7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64 {
			data = data[:64]
		}
		at := func(i int) byte {
			if len(data) == 0 {
				return 0
			}
			return data[i%len(data)]
		}
		pointCount := 2 + int(at(0)%4)
		points := make([]geometry.Point, pointCount)
		for i := range points {
			points[i] = geometry.Point{
				X: float64(int8(at(1+2*i))) / 16,
				Y: float64(int8(at(2+2*i))) / 16,
			}
		}
		pattern := []float64{
			0.0625 + float64(at(11))/32,
			0.0625 + float64(at(12))/32,
		}
		if at(18)&1 != 0 {
			pattern[0] = 0 // exercise zero-length dash or gap entries
		}
		if at(19)&1 != 0 {
			pattern[1] = 0
		}
		if pattern[0] == 0 && pattern[1] == 0 {
			pattern[0] = 0.0625 // keep the effective period positive
		}
		if at(13)&1 != 0 {
			third := 0.0625 + float64(at(14))/32
			if at(20)&1 != 0 {
				third = 0
			}
			pattern = append(pattern, third)
		}
		phase := float64(int8(at(16))) / 8
		closed := at(17)&1 != 0
		const maxElements = 4096
		runs, runClosed, err := strokeDashContours(
			[][]geometry.Point{points}, []bool{closed}, pattern, phase, maxElements,
		)
		if err != nil {
			// Precision and geometry-budget rejection are valid outcomes for
			// adversarial dash intervals; successful output must be well formed.
			return
		}
		period := 0.0
		for _, length := range pattern {
			period += length
		}
		if len(pattern)%2 != 0 {
			period *= 2
		}
		shiftedRuns, shiftedClosed, shiftedErr := strokeDashContours(
			[][]geometry.Point{points}, []bool{closed}, pattern, phase+2*period, maxElements,
		)
		if shiftedErr != nil {
			t.Fatalf("adding two dash periods changed a successful segmentation into an error: %v", shiftedErr)
		}

		// Inserting zero-length edges must not affect dash phase or geometry.
		duplicated := make([]geometry.Point, 0, len(points)*2)
		for _, point := range points {
			duplicated = append(duplicated, point, point)
		}
		duplicateRuns, duplicateClosed, duplicateErr := strokeDashContours(
			[][]geometry.Point{duplicated}, []bool{closed}, pattern, phase, maxElements,
		)
		if duplicateErr != nil {
			t.Fatalf("inserting duplicate vertices changed successful segmentation into an error: %v", duplicateErr)
		}
		if len(runs) != len(duplicateRuns) || len(runClosed) != len(duplicateClosed) {
			t.Fatalf("zero-length edge insertion changed run counts: (%d,%d) vs (%d,%d)", len(runs), len(runClosed), len(duplicateRuns), len(duplicateClosed))
		}
		for i := range runClosed {
			if runClosed[i] != duplicateClosed[i] || len(runs[i]) != len(duplicateRuns[i]) {
				t.Fatalf("zero-length edge insertion changed run %d topology", i)
			}
			for j := range runs[i] {
				if runs[i][j] != duplicateRuns[i][j] {
					t.Fatalf("zero-length edge insertion changed run %d point %d: %#v vs %#v", i, j, runs[i][j], duplicateRuns[i][j])
				}
			}
		}
		if len(runs) != len(shiftedRuns) || len(runClosed) != len(shiftedClosed) {
			t.Fatalf("dash phase periodicity changed run counts: (%d,%d) vs (%d,%d)", len(runs), len(runClosed), len(shiftedRuns), len(shiftedClosed))
		}
		for i := range runClosed {
			if runClosed[i] != shiftedClosed[i] || len(runs[i]) != len(shiftedRuns[i]) {
				t.Fatalf("dash phase periodicity changed run %d topology", i)
			}
			for j := range runs[i] {
				if runs[i][j] != shiftedRuns[i][j] {
					t.Fatalf("dash phase periodicity changed run %d point %d: %#v vs %#v", i, j, runs[i][j], shiftedRuns[i][j])
				}
			}
		}
		if len(runs) != len(runClosed) {
			t.Fatalf("run topology mismatch: %d runs, %d closed flags", len(runs), len(runClosed))
		}
		used := 0
		for i, run := range runs {
			if len(run) < 2 {
				t.Fatalf("run %d has fewer than two points: %#v", i, run)
			}
			used += len(run) + 1
			for j, point := range run {
				if !finitePoint(point) {
					t.Fatalf("run %d point %d is non-finite: %#v", i, j, point)
				}
				if j > 0 && samePoint(run[j-1], point) {
					t.Fatalf("run %d contains duplicate adjacent points at %d", i, j)
				}
			}
		}
		if used > maxElements {
			t.Fatalf("successful output exceeds geometry budget: %d > %d", used, maxElements)
		}
	})
}
