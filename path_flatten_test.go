package pdf

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func TestPathPaintFlattenPreservesContoursAndClosure(t *testing.T) {
	path:=PathPaint{Segments:[]PathSegment{
		{Kind:PathMove,Points:[3]geometry.Point{geometry.Point{X: 0, Y: 0}}},
		{Kind:PathCurve,Points:[3]geometry.Point{geometry.Point{X: 0, Y: 10},geometry.Point{X: 10, Y: 10},geometry.Point{X: 10, Y: 0}}},
		{Kind:PathClose},
		{Kind:PathMove,Points:[3]geometry.Point{geometry.Point{X: 20, Y: 20}}},
		{Kind:PathLine,Points:[3]geometry.Point{geometry.Point{X: 30, Y: 20}}},
	}}
	got,err:=path.Flatten(0.1,1024)
	if err!=nil { t.Fatal(err) }
	if len(got.Contours)!=2 || !got.Contours[0].Closed || got.Contours[1].Closed { t.Fatalf("unexpected contours: %#v",got.Contours) }
	if len(got.Contours[0].Points)<3 || got.Contours[0].Points[0]!=(geometry.Point{X: 0, Y: 0}) || got.Contours[0].Points[len(got.Contours[0].Points)-1]!=(geometry.Point{X: 10, Y: 0}) { t.Fatalf("curve points: %#v",got.Contours[0].Points) }
	if len(got.Contours[1].Points)!=2 { t.Fatalf("second contour points: %#v",got.Contours[1].Points) }
}

func TestPathPaintFlattenEnforcesTotalSegmentBudget(t *testing.T) {
	path:=PathPaint{Segments:[]PathSegment{
		{Kind:PathMove,Points:[3]geometry.Point{geometry.Point{X: 0, Y: 0}}},
		{Kind:PathLine,Points:[3]geometry.Point{geometry.Point{X: 1, Y: 0}}},
		{Kind:PathCurve,Points:[3]geometry.Point{geometry.Point{X: 1, Y: 10},geometry.Point{X: 10, Y: 10},geometry.Point{X: 10, Y: 0}}},
	}}
	if _,err:=path.Flatten(0.01,1);err==nil { t.Fatal("expected total segment budget error") }
}

func TestPathPaintFlattenRejectsInvalidSegmentSequence(t *testing.T) {
	path:=PathPaint{Segments:[]PathSegment{{Kind:PathLine,Points:[3]geometry.Point{geometry.Point{X: 1, Y: 1}}}}}
	if _,err:=path.Flatten(0.1,10);err==nil { t.Fatal("expected missing move error") }
}
