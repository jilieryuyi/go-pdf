package display

import (
	"fmt"
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func TestRasterizePathStrokeRGBACompositesPaint(t *testing.T) {
	path:=lineStrokePath()
	// Keep the compositing assertion independent of edge antialiasing.
	path.StrokeWidth = 2
	dst:=make([]byte,5*4*4)
	mask:=make([]byte,5*4)
	if err:=RasterizePathStrokeRGBA(dst,mask,path,geometry.Identity(),Tile{Width:5,Height:4},StrokeRasterOptions{SamplesPerAxis:2},RGBAColor{R:20,G:40,B:60,A:255});err!=nil{t.Fatal(err)}
	pixel:=(1*5+2)*4
	if dst[pixel]!=20||dst[pixel+1]!=40||dst[pixel+2]!=60||dst[pixel+3]!=255 { t.Fatalf("stroke RGBA pixel=%v",dst[pixel:pixel+4]) }
}

func TestRasterizePathStrokeRGBAKeepsDestinationOnRasterError(t *testing.T) {
	path:=lineStrokePath()
	dst:=[]byte{1,2,3,4}
	mask:=[]byte{5}
	if err:=RasterizePathStrokeRGBA(dst,mask,path,geometry.Matrix{},Tile{Width:1,Height:1},StrokeRasterOptions{},RGBAColor{A:255});err==nil{t.Fatal("expected singular-transform error")}
	if dst[0]!=1||dst[1]!=2||dst[2]!=3||dst[3]!=4{t.Fatalf("destination changed after rasterization error: %v",dst)}
}
 
func TestRasterizePathStrokeRGBACompositesDashedStroke(t *testing.T) {
	path := lineStrokePath()
	path.Contours[0].Points = []geometry.Point{{X: 1, Y: 2}, {X: 9, Y: 2}}
	path.DashPattern = []float64{2, 2}
	dst := make([]byte, 12*5*4)
	mask := make([]byte, 12*5)
	if err := RasterizePathStrokeRGBA(dst, mask, path, geometry.Identity(), Tile{Width: 12, Height: 5},
		StrokeRasterOptions{SamplesPerAxis: 2}, RGBAColor{R: 20, G: 40, B: 60, A: 255}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct { x int; covered bool }{{1, true}, {3, false}, {5, true}, {7, false}} {
		t.Run(fmt.Sprintf("x=%d", tc.x), func(t *testing.T) {
			pixel := (2*12 + tc.x) * 4
			got := dst[pixel+3] != 0
			if got != tc.covered { t.Fatalf("alpha at x=%d is %d, want covered=%v", tc.x, dst[pixel+3], tc.covered) }
			if (mask[2*12+tc.x] != 0) != tc.covered { t.Fatalf("mask at x=%d is %d, want covered=%v", tc.x, mask[2*12+tc.x], tc.covered) }
		})
	}
}
