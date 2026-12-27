package display

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func squarePath(minX, minY, maxX, maxY float64) *Path {
	return &Path{Fill: true, Contours: []Contour{{
		Closed: true,
		Points: []geometry.Point{{X:minX,Y:minY},{X:maxX,Y:minY},{X:maxX,Y:maxY},{X:minX,Y:maxY}},
	}}}
}

func TestRasterizePathFillMaskProducesCoverage(t *testing.T) {
	path := squarePath(0, 0, 1, 1)
	dst := make([]byte, 4)
	err := RasterizePathFillMask(path, geometry.Identity(), Tile{Width:2, Height:2},
		FillRasterOptions{SamplesPerAxis:2}, dst)
	if err != nil { t.Fatal(err) }
	want := []byte{255, 0, 0, 0}
	for i := range want {
		if dst[i] != want[i] { t.Fatalf("coverage[%d]=%d, want %d (all=%v)", i, dst[i], want[i], dst) }
	}
}

func TestRasterizePathFillMaskAppliesTransformAndActiveClip(t *testing.T) {
	path := squarePath(0, 0, 2, 2)
	path.ActiveClips = []ClipRegion{{Contours: []Contour{{
		Closed:true,
		Points:[]geometry.Point{{X:0,Y:0},{X:1,Y:0},{X:1,Y:2},{X:0,Y:2}},
	}}}}
	transform := geometry.Matrix{A:2,D:2,E:10,F:20}
	dst := make([]byte, 8)
	err := RasterizePathFillMask(path, transform, Tile{X:10,Y:20,Width:4,Height:2},
		FillRasterOptions{SamplesPerAxis:1}, dst)
	if err != nil { t.Fatal(err) }
	want := []byte{255,255,0,0,255,255,0,0}
	for i := range want {
		if dst[i] != want[i] { t.Fatalf("coverage=%v, want %v", dst, want) }
	}
}

func TestRasterizePathFillMaskUsesEvenOddRule(t *testing.T) {
	path := squarePath(0, 0, 3, 3)
	path.EvenOdd = true
	path.Contours = append(path.Contours, Contour{Closed:true,Points:[]geometry.Point{
		{X:1,Y:1},{X:2,Y:1},{X:2,Y:2},{X:1,Y:2},
	}})
	dst := make([]byte, 9)
	if err := RasterizePathFillMask(path, geometry.Identity(), Tile{Width:3,Height:3},
		FillRasterOptions{SamplesPerAxis:1}, dst); err != nil { t.Fatal(err) }
	if dst[4] != 0 { t.Fatalf("even-odd hole coverage=%d, want 0",dst[4]) }
	if dst[0] != 255 { t.Fatalf("outer fill coverage=%d, want 255",dst[0]) }
}

func TestRasterizePathFillMaskValidatesLimitsAndClearsEmptyPath(t *testing.T) {
	tile := Tile{Width:2,Height:2}
	if err := RasterizePathFillMask(squarePath(0,0,1,1), geometry.Identity(), tile, FillRasterOptions{}, make([]byte,3)); err == nil {
		t.Fatal("accepted mismatched destination length")
	}
	if err := RasterizePathFillMask(squarePath(0,0,1,1), geometry.Identity(), tile,
		FillRasterOptions{SamplesPerAxis:4,MaxSampleEvaluations:63}, make([]byte,4)); err == nil {
		t.Fatal("accepted exceeded sample evaluation budget")
	}
	if err := RasterizePathFillMask(squarePath(0,0,1,1), geometry.Matrix{}, tile, FillRasterOptions{}, make([]byte,4)); err == nil {
		t.Fatal("accepted singular transform")
	}
	dst := []byte{1,2,3,4}
	if err := RasterizePathFillMask(&Path{}, geometry.Identity(), tile, FillRasterOptions{}, dst); err != nil { t.Fatal(err) }
	for _, value := range dst { if value != 0 { t.Fatalf("empty path left stale coverage: %v",dst) } }
}


func TestRasterizePathFillMaskComputesFractionalCoverage(t *testing.T) {
	path := squarePath(0.25, 0.25, 0.75, 0.75)
	dst := make([]byte, 1)
	if err := RasterizePathFillMask(path, geometry.Identity(), Tile{Width:1,Height:1},
		FillRasterOptions{SamplesPerAxis:4}, dst); err != nil { t.Fatal(err) }
	if dst[0] != 64 { t.Fatalf("fractional coverage=%d, want 64/255", dst[0]) }
}


func TestRasterizePathFillMaskBudgetIncludesActiveClipPredicates(t *testing.T) {
	path := squarePath(0,0,1,1)
	path.ActiveClips = []ClipRegion{{Contours: []Contour{{
		Points: []geometry.Point{{X:0,Y:0},{X:1,Y:0},{X:1,Y:1},{X:0,Y:1}},
	}}}}
	tile := Tile{Width:1,Height:1}
	if err := RasterizePathFillMask(path, geometry.Identity(), tile,
		FillRasterOptions{SamplesPerAxis:1,MaxSampleEvaluations:1}, make([]byte,1)); err == nil {
		t.Fatal("accepted a budget that cannot evaluate both fill and clip predicates")
	}
	if err := RasterizePathFillMask(path, geometry.Identity(), tile,
		FillRasterOptions{SamplesPerAxis:1,MaxSampleEvaluations:2}, make([]byte,1)); err != nil {
		t.Fatalf("exact fill-plus-clip predicate budget rejected: %v",err)
	}
}



func TestRasterizePathFillMaskBoundsAggregateGeometryBeforeMutation(t *testing.T) {
	path := squarePath(0, 0, 1, 1)
	dst := []byte{7}
	if err := RasterizePathFillMask(path, geometry.Identity(), Tile{Width:1, Height:1},
		FillRasterOptions{SamplesPerAxis:1, MaxGeometryElements:4}, dst); err == nil {
		t.Fatal("accepted path geometry larger than its budget")
	}
	if dst[0] != 7 { t.Fatalf("rejected path modified destination: %v", dst) }

	if err := RasterizePathFillMask(path, geometry.Identity(), Tile{Width:1, Height:1},
		FillRasterOptions{SamplesPerAxis:1, MaxGeometryElements:5}, dst); err != nil {
		t.Fatalf("exact path geometry budget rejected: %v", err)
	}
	if dst[0] != 255 { t.Fatalf("exact-budget fill coverage=%d, want 255", dst[0]) }
}

func TestRasterizePathFillMaskGeometryBudgetIncludesActiveClips(t *testing.T) {
	path := squarePath(0, 0, 1, 1)
	path.ActiveClips = []ClipRegion{{Contours: []Contour{{Points: []geometry.Point{
		{X:0,Y:0}, {X:1,Y:0}, {X:1,Y:1}, {X:0,Y:1},
	}}}}}
	dst := []byte{9}
	if err := RasterizePathFillMask(path, geometry.Identity(), Tile{Width:1, Height:1},
		FillRasterOptions{SamplesPerAxis:1, MaxGeometryElements:10}, dst); err == nil {
		t.Fatal("accepted active-clip geometry larger than its aggregate budget")
	}
	if dst[0] != 9 { t.Fatalf("rejected clip geometry modified destination: %v", dst) }
	if err := RasterizePathFillMask(path, geometry.Identity(), Tile{Width:1, Height:1},
		FillRasterOptions{SamplesPerAxis:1, MaxGeometryElements:11}, dst); err != nil {
		t.Fatalf("exact fill-plus-clip geometry budget rejected: %v", err)
	}
	if dst[0] != 255 { t.Fatalf("clipped fill coverage=%d, want 255", dst[0]) }
}



func TestRasterizePathFillMaskBoundsAggregatePointTraversal(t *testing.T) {
	path := squarePath(0, 0, 1, 1)
	dst := []byte{13}
	if err := RasterizePathFillMask(path, geometry.Identity(), Tile{Width:1, Height:1},
		FillRasterOptions{SamplesPerAxis:1, MaxPointEvaluations:3}, dst); err == nil {
		t.Fatal("accepted a point-traversal budget smaller than the contour")
	}
	if dst[0] != 13 { t.Fatalf("rejected point traversal modified destination: %v", dst) }
	if err := RasterizePathFillMask(path, geometry.Identity(), Tile{Width:1, Height:1},
		FillRasterOptions{SamplesPerAxis:1, MaxPointEvaluations:4}, dst); err != nil {
		t.Fatalf("exact point-traversal budget rejected: %v", err)
	}
	if dst[0] != 255 { t.Fatalf("point-budget fill coverage=%d, want 255", dst[0]) }
}
