package display

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func lineStrokePath() *Path {
	return &Path{Stroke:true,StrokeWidth:1,LineCap:LineCapButt,LineJoin:LineJoinMiter,MiterLimit:10,
		Contours:[]Contour{{Points:[]geometry.Point{{X:1,Y:2},{X:4,Y:2}}}}}
}

func TestRasterizePathStrokeMaskProducesSolidCoverage(t *testing.T) {
	path:=lineStrokePath()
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

func TestRasterizePathStrokeMaskRejectsDashAndInvalidWidth(t *testing.T) {
	p:=lineStrokePath();p.DashPattern=[]float64{2,1}
	if err:=RasterizePathStrokeMask(p,geometry.Identity(),Tile{Width:1,Height:1},StrokeRasterOptions{},make([]byte,1));err==nil{t.Fatal("silently accepted dashed stroke")}
	p.DashPattern=nil;p.StrokeWidth=0
	if err:=RasterizePathStrokeMask(p,geometry.Identity(),Tile{Width:1,Height:1},StrokeRasterOptions{},make([]byte,1));err==nil{t.Fatal("accepted zero-width stroke")}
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
