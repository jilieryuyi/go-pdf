package display

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func TestPathContainsFillPointUsesSelectedRule(t *testing.T) {
	outer:=Contour{Points:[]geometry.Point{{0,0},{10,0},{10,10},{0,10}},Closed:true}
	inner:=Contour{Points:[]geometry.Point{{2,2},{8,2},{8,8},{2,8}},Closed:true}
	path:=&Path{Fill:true,EvenOdd:true,Contours:[]Contour{outer,inner}}
	if path.ContainsFillPoint(geometry.Point{5,5}) { t.Fatal("even-odd hole reported filled") }
	if !path.ContainsFillPoint(geometry.Point{1,1}) { t.Fatal("outer region reported empty") }
	path.EvenOdd=false
	if !path.ContainsFillPoint(geometry.Point{5,5}) { t.Fatal("same-winding nested contour should be filled under nonzero rule") }
}

func TestPathContainsClipPointUsesClipRule(t *testing.T) {
	path:=&Path{Clip:true,ClipEvenOdd:true,Contours:[]Contour{
		{Points:[]geometry.Point{{0,0},{10,0},{10,10},{0,10}}},
		{Points:[]geometry.Point{{2,2},{8,2},{8,8},{2,8}}},
	}}
	if path.ContainsClipPoint(geometry.Point{5,5}) { t.Fatal("clip hole reported inside") }
	if !path.ContainsClipPoint(geometry.Point{1,1}) { t.Fatal("clip shell reported outside") }
	if path.ContainsFillPoint(geometry.Point{1,1}) { t.Fatal("clip-only path must not be treated as fill") }
}

func TestNilPathContainment(t *testing.T) {
	var path *Path
	if path.ContainsFillPoint(geometry.Point{}) || path.ContainsClipPoint(geometry.Point{}) {
		t.Fatal("nil path must not contain points")
	}
}
