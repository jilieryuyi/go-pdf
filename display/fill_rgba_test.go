package display

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func TestRasterizePathFillRGBAProducesExpectedPixels(t *testing.T) {
	path := squarePath(0, 0, 1, 1)
	dst := make([]byte, 4*4)
	mask := make([]byte, 1)
	err := RasterizePathFillRGBA(dst, mask, path, geometry.Identity(), Tile{Width:1,Height:1},
		FillRasterOptions{SamplesPerAxis:2}, RGBAColor{R:12,G:34,B:56,A:255})
	if err != nil { t.Fatal(err) }
	want := []byte{12,34,56,255}
	for i := range want { if dst[i] != want[i] { t.Fatalf("pixel=%v, want %v",dst,want) } }
	if mask[0] != 255 { t.Fatalf("coverage=%d, want 255",mask[0]) }
}

func TestRasterizePathFillRGBAKeepsDestinationOnRasterError(t *testing.T) {
	dst := []byte{1,2,3,4}
	mask := []byte{9}
	before := append([]byte(nil),dst...)
	err := RasterizePathFillRGBA(dst,mask,squarePath(0,0,1,1),geometry.Matrix{},Tile{Width:1,Height:1},
		FillRasterOptions{},RGBAColor{R:255,A:255})
	if err == nil { t.Fatal("expected singular-transform error") }
	for i := range dst { if dst[i] != before[i] { t.Fatalf("destination modified on error: %v",dst) } }
}

func TestRasterizePathFillRGBAValidatesBuffersBeforeRasterizing(t *testing.T) {
	dst := []byte{1,2,3,4}
	mask := []byte{7}
	if err := RasterizePathFillRGBA(dst[:3],mask,squarePath(0,0,1,1),geometry.Identity(),Tile{Width:1,Height:1},FillRasterOptions{},RGBAColor{A:255}); err == nil {
		t.Fatal("accepted short RGBA destination")
	}
	if mask[0] != 7 { t.Fatalf("mask modified before buffer validation: %v",mask) }
	if err := RasterizePathFillRGBA(dst,mask,squarePath(0,0,1,1),geometry.Identity(),Tile{Width:1,Height:1},FillRasterOptions{},RGBAColor{A:255}); err != nil {
		t.Fatalf("valid buffers rejected: %v",err)
	}
}
