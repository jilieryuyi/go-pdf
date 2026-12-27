package geometry

import (
	"math"
	"testing"
)

func TestContainsPathFillRulesAndHoles(t *testing.T) {
	outer:=[]Point{{0,0},{10,0},{10,10},{0,10}}
	innerSame:=[]Point{{2,2},{8,2},{8,8},{2,8}}
	innerOpposite:=[]Point{{2,2},{2,8},{8,8},{8,2}}
	if !ContainsPath([][]Point{outer,innerSame},Point{5,5},FillRuleNonZero) {
		t.Fatal("same-direction contours should remain filled under nonzero rule")
	}
	if ContainsPath([][]Point{outer,innerSame},Point{5,5},FillRuleEvenOdd) {
		t.Fatal("nested contour should create a hole under even-odd rule")
	}
	if ContainsPath([][]Point{outer,innerOpposite},Point{5,5},FillRuleNonZero) {
		t.Fatal("opposite winding should create a hole under nonzero rule")
	}
	if !ContainsPath([][]Point{outer,innerOpposite},Point{1,1},FillRuleEvenOdd) {
		t.Fatal("outer shell should remain filled")
	}
}

func TestContainsPathEdgesAndImplicitClosure(t *testing.T) {
	triangle:=[]Point{{0,0},{10,0},{5,10}}
	if !ContainsPath([][]Point{triangle},Point{5,0},FillRuleNonZero) {
		t.Fatal("point on edge should be inside")
	}
	if !ContainsPath([][]Point{triangle},Point{5,5},FillRuleEvenOdd) {
		t.Fatal("triangle should be implicitly closed")
	}
	if ContainsPath([][]Point{triangle},Point{20,20},FillRuleNonZero) {
		t.Fatal("outside point reported inside")
	}
}

func TestContainsPathRejectsInvalidCoordinatesAndRule(t *testing.T) {
	if ContainsPath(nil,Point{math.NaN(),0},FillRuleNonZero) {
		t.Fatal("non-finite query point should be outside")
	}
	if ContainsPath([][]Point{{{0,0},{1,0},{0,1}}},Point{0,0},FillRule(99)) {
		t.Fatal("unknown fill rule should be outside")
	}
	if ContainsPath([][]Point{{{0,0},{1,0},{0,math.Inf(1)}}},Point{0,0},FillRuleNonZero) {
		t.Fatal("non-finite contour should be rejected")
	}
}



func TestContainsPathIgnoresZeroAreaContours(t *testing.T) {
	cases := []struct {
		name string
		contour []Point
	}{
		{name:"collinear", contour:[]Point{{0,0},{5,0},{10,0}}},
		{name:"repeated_vertices", contour:[]Point{{2,2},{2,2},{2,2},{2,2}}},
		{name:"collinear_with_repeated_closure", contour:[]Point{{0,0},{5,5},{10,10},{0,0}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, rule := range []FillRule{FillRuleNonZero,FillRuleEvenOdd} {
				if ContainsPath([][]Point{tc.contour},Point{5,5},rule) {
					t.Fatalf("zero-area contour contains a point under rule %d",rule)
				}
			}
		})
	}
}

func TestContainsPathKeepsLargeFiniteNonDegenerateContour(t *testing.T) {
	cases := []struct {
		name string
		limit float64
	}{
		{name:"large", limit:1e150},
		{name:"near_float_limit", limit:math.MaxFloat64},
	}
	for _, tc := range cases {
		t.Run(tc.name,func(t *testing.T) {
			contour := []Point{{-tc.limit,-tc.limit},{tc.limit,-tc.limit},{0,tc.limit}}
			for _, rule := range []FillRule{FillRuleNonZero,FillRuleEvenOdd} {
				if !ContainsPath([][]Point{contour},Point{0,0},rule) {
					t.Fatalf("large finite non-degenerate contour lost its interior under rule %d",rule)
				}
			}
		})
	}
}


func TestContainsPathStableForExtremeFiniteScales(t *testing.T) {
	cases := []struct {
		name string
		contour []Point
		inside Point
		edge Point
	}{
		{
			name:"large",
			contour:[]Point{{-1e200,-1e200},{1e200,-1e200},{1e200,1e200},{-1e200,1e200}},
			inside:Point{0,0},
			edge:Point{0,-1e200},
		},
		{
			name:"small",
			contour:[]Point{{-1e-200,-1e-200},{1e-200,-1e-200},{1e-200,1e-200},{-1e-200,1e-200}},
			inside:Point{0,0},
			edge:Point{0,-1e-200},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name,func(t *testing.T) {
			for _, rule := range []FillRule{FillRuleNonZero,FillRuleEvenOdd} {
				if !ContainsPath([][]Point{tc.contour},tc.inside,rule) {
					t.Fatalf("interior point lost at extreme scale for rule %d",rule)
				}
				if !ContainsPath([][]Point{tc.contour},tc.edge,rule) {
					t.Fatalf("boundary point lost at extreme scale for rule %d",rule)
				}
			}
		})
	}
}

func TestContainsPathEvenOddAvoidsOverflowingRayIntersection(t *testing.T) {
	contour := []Point{{-1e200,-1e200},{1e200,-1e200},{1e200,1e200},{-1e200,1e200}}
	if !ContainsPath([][]Point{contour},Point{0,0},FillRuleEvenOdd) {
		t.Fatal("even-odd ray crossing failed for large finite coordinates")
	}
	if ContainsPath([][]Point{contour},Point{2e200,0},FillRuleEvenOdd) {
		t.Fatal("even-odd ray crossing included an outside point")
	}
}


func TestContourHasAreaPreservesSmallLocalFeatureBesideDistantVertex(t *testing.T) {
	contour := []Point{{0,0},{1e-300,0},{0,1e-300},{1e150,1e150}}
	if !contourHasArea(contour) {
		t.Fatal("small non-collinear feature was lost when contour also contains a distant vertex")
	}
}


func TestContainsPathSelfIntersectingBowTie(t *testing.T) {
	bowTie := []Point{{0,0},{10,10},{0,10},{10,0}}
	for _, rule := range []FillRule{FillRuleNonZero, FillRuleEvenOdd} {
		for _, sample := range []Point{{5,2},{5,8}} {
			if !ContainsPath([][]Point{bowTie}, sample, rule) {
				t.Fatalf("self-intersecting lobe point %+v lost under fill rule %d", sample, rule)
			}
		}
		if !ContainsPath([][]Point{bowTie}, Point{5,5}, rule) {
			t.Fatalf("self-intersection point should be boundary-inclusive under fill rule %d", rule)
		}
		if ContainsPath([][]Point{bowTie}, Point{1,5}, rule) {
			t.Fatalf("point outside both lobes reported inside under fill rule %d", rule)
		}
	}
}

func TestContainsPathVertexRayAndHorizontalEdgeSemantics(t *testing.T) {
	rectangle := []Point{{0,0},{10,0},{10,10},{0,10}}
	for _, rule := range []FillRule{FillRuleNonZero, FillRuleEvenOdd} {
		if ContainsPath([][]Point{rectangle}, Point{-1,0}, rule) {
			t.Fatalf("horizontal edge endpoint caused a false crossing under fill rule %d", rule)
		}
		if ContainsPath([][]Point{rectangle}, Point{-1,10}, rule) {
			t.Fatalf("upper vertex ray caused a false crossing under fill rule %d", rule)
		}
		if !ContainsPath([][]Point{rectangle}, Point{5,0}, rule) {
			t.Fatalf("horizontal boundary was not inclusive under fill rule %d", rule)
		}
		if !ContainsPath([][]Point{rectangle}, Point{5,5}, rule) {
			t.Fatalf("interior lost when ray aligns with no horizontal crossing under fill rule %d", rule)
		}
	}
}

func TestContainsPathCoincidentContoursFollowFillRule(t *testing.T) {
	clockwise := []Point{{0,0},{10,0},{10,10},{0,10}}
	counterclockwise := []Point{{0,0},{0,10},{10,10},{10,0}}
	sample := Point{5,5}
	if !ContainsPath([][]Point{clockwise, clockwise}, sample, FillRuleNonZero) {
		t.Fatal("same-direction coincident contours should remain filled under nonzero")
	}
	if ContainsPath([][]Point{clockwise, clockwise}, sample, FillRuleEvenOdd) {
		t.Fatal("same-direction coincident contours should cancel under even-odd")
	}
	if ContainsPath([][]Point{clockwise, counterclockwise}, sample, FillRuleNonZero) {
		t.Fatal("opposite-direction coincident contours should cancel under nonzero")
	}
	if ContainsPath([][]Point{clockwise, counterclockwise}, sample, FillRuleEvenOdd) {
		t.Fatal("two coincident contours should cancel under even-odd regardless of direction")
	}
}


func TestContainsPathBoundaryStableUnderAffineRoundoff(t *testing.T) {
	// The shear matrix {A:1,B:1,C:1,D:2,E:1,F:1} maps the
	// source edge y=2 to target y=x+2. Inverse-mapping the target
	// sample below produces y=1.9999999999999996, while explicitly
	// transforming the edge keeps it at y=2.
	contour := []Point{{0, 0}, {2, 0}, {2, 2}, {0, 2}}
	sample := Point{X: 0.8333333333333339, Y: 1.9999999999999996}
	for _, rule := range []FillRule{FillRuleNonZero, FillRuleEvenOdd} {
		if !ContainsPath([][]Point{contour}, sample, rule) {
			t.Fatalf("inverse-mapped boundary sample was excluded under fill rule %d", rule)
		}
	}
	// The tolerance is only for floating-point roundoff, not geometric
	// expansion: a representably separated point remains outside.
	outside := Point{X: 0.5, Y: 2 + 1e-12}
	if ContainsPath([][]Point{contour}, outside, FillRuleNonZero) {
		t.Fatal("point separated from boundary by 1e-12 was included")
	}
}
