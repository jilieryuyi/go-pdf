package pdf

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/display"
)

func TestPathPaintFlattenImplicitlyClosesFillContours(t *testing.T) {
	path:=PathPaint{Fill:true,Segments:[]PathSegment{{Kind:PathMove,Points:[3]geometry.Point{{1,2}}},{Kind:PathLine,Points:[3]geometry.Point{{5,2}}}}}
	got,err:=path.Flatten(0.1,10);if err!=nil{t.Fatal(err)}
	if len(got.Contours)!=1||!got.Contours[0].Closed{t.Fatalf("fill contour was not implicitly closed: %#v",got)}
}
func TestDisplayListFromPathsBuildsBoundsAndPaintSemantics(t *testing.T) {
	paths:=[]PathPaint{{Stroke:true,Fill:true,EvenOdd:true,Clip:true,ClipEvenOdd:true,Segments:[]PathSegment{{Kind:PathMove,Points:[3]geometry.Point{{2,3}}},{Kind:PathLine,Points:[3]geometry.Point{{12,23}}}}}}
	got,err:=displayListFromPaths(paths,0.1,10);if err!=nil{t.Fatal(err)}
	if got.Len()!=1{t.Fatalf("command count = %d",got.Len())}
	cmd:=got.Commands[0]
	if cmd.Kind!=display.KindPath||cmd.Path==nil{t.Fatalf("unexpected command: %#v",cmd)}
	if cmd.Bounds.Min!=(geometry.Point{2,3})||cmd.Bounds.Max!=(geometry.Point{12,23}){t.Fatalf("bounds: %#v",cmd.Bounds)}
	if !cmd.Path.Stroke||!cmd.Path.Fill||!cmd.Path.EvenOdd||!cmd.Path.Clip||!cmd.Path.ClipEvenOdd{t.Fatalf("paint semantics: %#v",cmd.Path)}
	if !cmd.Path.Contours[0].Closed{t.Fatal("clipping contour must be implicitly closed")}
}
func TestDisplayListFromPathsRejectsInvalidFlattenOptions(t *testing.T) {
	paths:=[]PathPaint{{Segments:[]PathSegment{{Kind:PathMove,Points:[3]geometry.Point{{0,0}}}}}}
	if _,err:=displayListFromPaths(paths,0,10);err==nil{t.Fatal("expected invalid tolerance error")}
}
func TestDisplayListBoundsIncludeBezierControlHull(t *testing.T) {
	path:=PathPaint{Segments:[]PathSegment{{Kind:PathMove,Points:[3]geometry.Point{{0,0}}},{Kind:PathCurve,Points:[3]geometry.Point{{0,10},{10,10},{10,0}}}}}
	got,err:=displayListFromPaths([]PathPaint{path},0.5,1024);if err!=nil{t.Fatal(err)}
	if got.Commands[0].Bounds.Max.Y!=10{t.Fatalf("curve control hull not included in bounds: %#v",got.Commands[0].Bounds)}
}
func TestDisplayListAppliesCumulativeClipPointQueries(t *testing.T) {
	paths:=[]PathPaint{{Fill:true,Segments:[]PathSegment{{Kind:PathMove,Points:[3]geometry.Point{{0,0}}},{Kind:PathLine,Points:[3]geometry.Point{{20,0}}},{Kind:PathLine,Points:[3]geometry.Point{{20,20}}},{Kind:PathLine,Points:[3]geometry.Point{{0,20}}},{Kind:PathClose}},ActiveClips:[]PathClipRegion{{Segments:[]PathSegment{{Kind:PathMove,Points:[3]geometry.Point{{0,0}}},{Kind:PathLine,Points:[3]geometry.Point{{10,0}}},{Kind:PathLine,Points:[3]geometry.Point{{10,10}}},{Kind:PathLine,Points:[3]geometry.Point{{0,10}}},{Kind:PathClose}}}}}}
	list,err:=displayListFromPaths(paths,0.1,100);if err!=nil{t.Fatal(err)}
	path:=list.Commands[0].Path
	if len(path.ActiveClips)!=1{t.Fatalf("active clip count=%d",len(path.ActiveClips))}
	if !path.ContainsVisibleFillPoint(geometry.Point{5,5}){t.Fatal("point inside active clip should remain visible")}
	if path.ContainsVisibleFillPoint(geometry.Point{15,15}){t.Fatal("point outside active clip must be clipped")}
}
func TestDisplayListExpandsBoundsForStrokeAndPreservesStyle(t *testing.T) {
	path:=PathPaint{Stroke:true,StrokeStyle:StrokeStyle{Width:4,Cap:1,Join:0,MiterLimit:3,Dash:[]float64{2,1},DashPhase:1},Segments:[]PathSegment{{Kind:PathMove,Points:[3]geometry.Point{{0,0}}},{Kind:PathLine,Points:[3]geometry.Point{{10,0}}}}}
	list,err:=displayListFromPaths([]PathPaint{path},0.1,100);if err!=nil{t.Fatal(err)}
	cmd:=list.Commands[0]
	if cmd.Bounds.Min!=(geometry.Point{-6,-6})||cmd.Bounds.Max!=(geometry.Point{16,6}){t.Fatalf("stroke-expanded bounds=%#v",cmd.Bounds)}
	if cmd.Path.StrokeWidth!=4||cmd.Path.LineCap!=1||cmd.Path.LineJoin!=0||cmd.Path.MiterLimit!=3||len(cmd.Path.DashPattern)!=2||cmd.Path.DashPhase!=1{t.Fatalf("stroke style was not preserved: %#v",cmd.Path)}
}
