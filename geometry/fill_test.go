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
