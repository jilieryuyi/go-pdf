package display

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func TestPathContainsFillPointUsesSelectedRule(t *testing.T) {
	outer:=Contour{Points:[]geometry.Point{{X: 0, Y: 0},{X: 10, Y: 0},{X: 10, Y: 10},{X: 0, Y: 10}},Closed:true}
	inner:=Contour{Points:[]geometry.Point{{X: 2, Y: 2},{X: 8, Y: 2},{X: 8, Y: 8},{X: 2, Y: 8}},Closed:true}
	path:=&Path{Fill:true,EvenOdd:true,Contours:[]Contour{outer,inner}}
	if path.ContainsFillPoint(geometry.Point{X: 5, Y: 5}) { t.Fatal("even-odd hole reported filled") }
	if !path.ContainsFillPoint(geometry.Point{X: 1, Y: 1}) { t.Fatal("outer region reported empty") }
	path.EvenOdd=false
	if !path.ContainsFillPoint(geometry.Point{X: 5, Y: 5}) { t.Fatal("same-winding nested contour should be filled under nonzero rule") }
}

func TestPathContainsClipPointUsesClipRule(t *testing.T) {
	path:=&Path{Clip:true,ClipEvenOdd:true,Contours:[]Contour{
		{Points:[]geometry.Point{{X: 0, Y: 0},{X: 10, Y: 0},{X: 10, Y: 10},{X: 0, Y: 10}}},
		{Points:[]geometry.Point{{X: 2, Y: 2},{X: 8, Y: 2},{X: 8, Y: 8},{X: 2, Y: 8}}},
	}}
	if path.ContainsClipPoint(geometry.Point{X: 5, Y: 5}) { t.Fatal("clip hole reported inside") }
	if !path.ContainsClipPoint(geometry.Point{X: 1, Y: 1}) { t.Fatal("clip shell reported outside") }
	if path.ContainsFillPoint(geometry.Point{X: 1, Y: 1}) { t.Fatal("clip-only path must not be treated as fill") }
}

func TestNilPathContainment(t *testing.T) {
	var path *Path
	if path.ContainsFillPoint(geometry.Point{}) || path.ContainsClipPoint(geometry.Point{}) {
		t.Fatal("nil path must not contain points")
	}
}
