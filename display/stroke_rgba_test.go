package display

import (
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

func TestRasterizePathStrokeRGBARejectsDashedStrokeAtomically(t *testing.T) {
	path := lineStrokePath()
	path.DashPattern = []float64{2, 1}
	dst := []byte{1, 2, 3, 4}
	mask := []byte{0x5a}
	if err := RasterizePathStrokeRGBA(dst, mask, path, geometry.Identity(), Tile{Width: 1, Height: 1},
		StrokeRasterOptions{}, RGBAColor{R: 255, A: 255}); err == nil {
		t.Fatal("silently accepted dashed stroke")
	}
	if got := dst; got[0] != 1 || got[1] != 2 || got[2] != 3 || got[3] != 4 {
		t.Fatalf("RGBA destination changed after unsupported dashed stroke: %v", got)
	}
	if mask[0] != 0x5a {
		t.Fatalf("mask changed after unsupported dashed stroke: got %d, want %d", mask[0], 0x5a)
	}
}
