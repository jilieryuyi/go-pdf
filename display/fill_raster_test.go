package display

import (
	"math"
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



func TestRasterizePathFillMaskRejectsNonFiniteGeometryBeforeMutation(t *testing.T) {
	cases := []struct {
		name string
		value float64
	}{
		{name:"nan", value:math.NaN()},
		{name:"positive_infinity", value:math.Inf(1)},
		{name:"negative_infinity", value:math.Inf(-1)},
	}
	for _, tc := range cases {
		t.Run("fill_"+tc.name, func(t *testing.T) {
			path := squarePath(0, 0, 1, 1)
			path.Contours[0].Points[2].X = tc.value
			dst := []byte{17}
			err := RasterizePathFillMask(path, geometry.Identity(), Tile{Width:1,Height:1},
				FillRasterOptions{SamplesPerAxis:1}, dst)
			if err == nil { t.Fatal("accepted non-finite fill geometry") }
			if dst[0] != 17 { t.Fatalf("rejected geometry modified destination: %v",dst) }
		})
		t.Run("clip_"+tc.name, func(t *testing.T) {
			path := squarePath(0, 0, 1, 1)
			path.ActiveClips = []ClipRegion{{Contours: []Contour{{Points: []geometry.Point{
				{X:0,Y:0},{X:1,Y:0},{X:tc.value,Y:1},{X:0,Y:1},
			}}}}}
			dst := []byte{23}
			err := RasterizePathFillMask(path, geometry.Identity(), Tile{Width:1,Height:1},
				FillRasterOptions{SamplesPerAxis:1}, dst)
			if err == nil { t.Fatal("accepted non-finite active-clip geometry") }
			if dst[0] != 23 { t.Fatalf("rejected clip geometry modified destination: %v",dst) }
		})
	}
}

func FuzzRasterizePathFillMaskFiniteGeometry(f *testing.F) {
	f.Add([]byte{0, 32, 64, 96, 128, 160, 192, 224})
	f.Add([]byte{255, 0, 255, 0, 127, 128})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64 { t.Skip() }
		pointCount := 3
		if len(data) > 0 { pointCount += len(data) % 8 }
		points := make([]geometry.Point, pointCount)
		for i := range points {
			var x, y byte
			if len(data) > 0 {
				x = data[(2*i)%len(data)]
				y = data[(2*i+1)%len(data)]
			}
			points[i] = geometry.Point{X:float64(int8(x))/16, Y:float64(int8(y))/16}
		}
		path := &Path{Fill:true, Contours:[]Contour{{Closed:true, Points:points}}}
		if len(data) > 1 && data[0]&1 != 0 {
			path.ActiveClips = []ClipRegion{{Contours:[]Contour{{Closed:true, Points:append([]geometry.Point(nil), points...)}}}}
		}
		opts := FillRasterOptions{SamplesPerAxis:1 + len(data)%4}
		first, second := make([]byte, 4), make([]byte, 4)
		if err := RasterizePathFillMask(path, geometry.Identity(), Tile{Width:2,Height:2}, opts, first); err != nil {
			t.Fatalf("finite bounded geometry rejected: %v",err)
		}
		if err := RasterizePathFillMask(path, geometry.Identity(), Tile{Width:2,Height:2}, opts, second); err != nil {
			t.Fatalf("repeat rasterization failed: %v",err)
		}
		for i := range first {
			if first[i] != second[i] { t.Fatalf("non-deterministic coverage: %v vs %v",first,second) }
		}
	})
}


func TestRasterizePathFillMaskIgnoresZeroAreaContours(t *testing.T) {
	path := &Path{Fill:true, Contours:[]Contour{
		{Closed:true, Points:[]geometry.Point{{X:0,Y:0},{X:1,Y:1},{X:2,Y:2}}},
	}}
	dst := []byte{91}
	if err := RasterizePathFillMask(path,geometry.Identity(),Tile{Width:1,Height:1},
		FillRasterOptions{SamplesPerAxis:4},dst); err != nil {
		t.Fatal(err)
	}
	if dst[0] != 0 { t.Fatalf("zero-area contour coverage=%d, want 0",dst[0]) }
}


func TestRasterizePathFillMaskNormalizesRepeatedContourVertices(t *testing.T) {
	base := squarePath(0.1, 0.1, 0.9, 0.9)
	repeated := &Path{Fill:true, Contours:[]Contour{{
		Closed:true,
		Points:[]geometry.Point{
			{X:0.1,Y:0.1},{X:0.1,Y:0.1},
			{X:0.9,Y:0.1},{X:0.9,Y:0.9},
			{X:0.1,Y:0.9},{X:0.1,Y:0.1},
		},
	}}}
	tile := Tile{Width:2,Height:2}
	want, got := make([]byte,4), make([]byte,4)
	options := FillRasterOptions{SamplesPerAxis:4}
	if err := RasterizePathFillMask(base,geometry.Identity(),tile,options,want); err != nil {
		t.Fatal(err)
	}
	if err := RasterizePathFillMask(repeated,geometry.Identity(),tile,options,got); err != nil {
		t.Fatal(err)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("repeated-vertex coverage differs at %d: got %v, want %v",i,got,want)
		}
	}
}

func TestRasterizePathFillMaskDegenerateActiveClipRejectsAllCoverage(t *testing.T) {
	path := squarePath(0,0,1,1)
	path.ActiveClips = []ClipRegion{{Contours:[]Contour{{
		Closed:true,
		Points:[]geometry.Point{{X:0,Y:0},{X:0.5,Y:0.5},{X:1,Y:1},{X:0,Y:0}},
	}}}}
	dst := []byte{99}
	if err := RasterizePathFillMask(path,geometry.Identity(),Tile{Width:1,Height:1},
		FillRasterOptions{SamplesPerAxis:4},dst); err != nil {
		t.Fatal(err)
	}
	if dst[0] != 0 {
		t.Fatalf("degenerate active clip left fill coverage %d, want 0",dst[0])
	}
}


func TestRasterizePathFillMaskAffineTransformKeepsFillAndClipAligned(t *testing.T) {
	base := squarePath(0,0,2,2)
	base.ActiveClips = []ClipRegion{{Contours:[]Contour{{Closed:true,Points:[]geometry.Point{
		{X:0,Y:0},{X:1,Y:0},{X:1,Y:2},{X:0,Y:2},
	}}}}}
	transforms := []struct {
		name string
		matrix geometry.Matrix
		tile Tile
	}{
		{name:"non_uniform_scale",matrix:geometry.Matrix{A:2,D:1,E:1,F:1},tile:Tile{X:1,Y:1,Width:4,Height:2}},
		{name:"quarter_turn",matrix:geometry.Matrix{A:0,B:1,C:-1,D:0,E:5,F:1},tile:Tile{X:1,Y:1,Width:2,Height:4}},
		{name:"reflection",matrix:geometry.Matrix{A:-1,D:1,E:5,F:1},tile:Tile{X:1,Y:1,Width:4,Height:2}},
		{name:"shear",matrix:geometry.Matrix{A:1,B:1,C:1,D:2,E:1,F:1},tile:Tile{X:1,Y:1,Width:6,Height:6}},
	}
	transformPath := func(source *Path, matrix geometry.Matrix) *Path {
		out := *source
		out.Contours = make([]Contour,len(source.Contours))
		for i, contour := range source.Contours {
			out.Contours[i] = contour
			out.Contours[i].Points = make([]geometry.Point,len(contour.Points))
			for j, point := range contour.Points {
				out.Contours[i].Points[j] = matrix.Transform(point)
			}
		}
		out.ActiveClips = make([]ClipRegion,len(source.ActiveClips))
		for i, clip := range source.ActiveClips {
			out.ActiveClips[i] = clip
			out.ActiveClips[i].Contours = make([]Contour,len(clip.Contours))
			for j, contour := range clip.Contours {
				out.ActiveClips[i].Contours[j] = contour
				out.ActiveClips[i].Contours[j].Points = make([]geometry.Point,len(contour.Points))
				for k, point := range contour.Points {
					out.ActiveClips[i].Contours[j].Points[k] = matrix.Transform(point)
				}
			}
		}
		return &out
	}
	for _, tc := range transforms {
		t.Run(tc.name,func(t *testing.T) {
			got,want := make([]byte,tc.tile.Width*tc.tile.Height),make([]byte,tc.tile.Width*tc.tile.Height)
			options := FillRasterOptions{SamplesPerAxis:3}
			if err := RasterizePathFillMask(base,tc.matrix,tc.tile,options,got); err != nil {
				t.Fatalf("rasterize transformed source path: %v",err)
			}
			if err := RasterizePathFillMask(transformPath(base,tc.matrix),geometry.Identity(),tc.tile,options,want); err != nil {
				t.Fatalf("rasterize explicitly transformed path: %v",err)
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("fill/clip transform mismatch at mask index %d: inverse-mapped=%v explicit=%v",i,got,want)
				}
			}
		})
	}
}


func TestRasterizePathFillMaskRejectsNonFiniteTransformedGeometryBeforeMutation(t *testing.T) {
	path := squarePath(0, 0, 2, 2)
	dst := []byte{31}
	transform := geometry.Matrix{A: 1e308, D: 1e308}
	if err := RasterizePathFillMask(path, transform, Tile{Width: 1, Height: 1},
		FillRasterOptions{SamplesPerAxis: 1}, dst); err == nil {
		t.Fatal("accepted geometry whose affine transform overflows")
	}
	if dst[0] != 31 {
		t.Fatalf("rejected transformed geometry modified destination: %v", dst)
	}
}


// FuzzRasterizePathFillMaskAffineEquivalence checks that transforming source
// contours during rasterization produces the same mask as explicitly
// transforming fill and clip vertices before rasterization.
func FuzzRasterizePathFillMaskAffineEquivalence(f *testing.F) {
	f.Add([]byte{32, 0, 0, 32, 0, 0})
	f.Add([]byte{32, 16, 8, 24, 32, 16})
	f.Add([]byte{64, 32, 16, 48, 255, 1})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64 {
			t.Skip()
		}
		at := func(i int) byte {
			if len(data) == 0 {
				return 0
			}
			return data[i%len(data)]
		}
		matrix := geometry.Matrix{
			A: float64(int8(at(0))) / 32,
			B: float64(int8(at(1))) / 32,
			C: float64(int8(at(2))) / 32,
			D: float64(int8(at(3))) / 32,
			E: float64(int8(at(4))) / 16,
			F: float64(int8(at(5))) / 16,
		}
		if _, ok := matrix.Inverse(); !ok {
			t.Skip()
		}

		path := squarePath(0, 0, 2, 2)
		path.ActiveClips = []ClipRegion{{Contours: []Contour{{
			Closed: true,
			Points: []geometry.Point{{X: 0.25, Y: 0.25}, {X: 1.5, Y: 0.25},
				{X: 1.5, Y: 1.75}, {X: 0.25, Y: 1.75}},
		}}}}
		explicit := *path
		explicit.Contours = make([]Contour, len(path.Contours))
		for i, contour := range path.Contours {
			explicit.Contours[i] = contour
			explicit.Contours[i].Points = make([]geometry.Point, len(contour.Points))
			for j, point := range contour.Points {
				explicit.Contours[i].Points[j] = matrix.Transform(point)
			}
		}
		explicit.ActiveClips = make([]ClipRegion, len(path.ActiveClips))
		for i, clip := range path.ActiveClips {
			explicit.ActiveClips[i] = clip
			explicit.ActiveClips[i].Contours = make([]Contour, len(clip.Contours))
			for j, contour := range clip.Contours {
				explicit.ActiveClips[i].Contours[j] = contour
				explicit.ActiveClips[i].Contours[j].Points = make([]geometry.Point, len(contour.Points))
				for k, point := range contour.Points {
					explicit.ActiveClips[i].Contours[j].Points[k] = matrix.Transform(point)
				}
			}
		}

		tile := Tile{X: 0, Y: 0, Width: 8, Height: 8}
		options := FillRasterOptions{SamplesPerAxis: 2}
		got, want := make([]byte, tile.Width*tile.Height), make([]byte, tile.Width*tile.Height)
		if err := RasterizePathFillMask(path, matrix, tile, options, got); err != nil {
			t.Fatalf("rasterize affine source geometry: %v", err)
		}
		if err := RasterizePathFillMask(&explicit, geometry.Identity(), tile, options, want); err != nil {
			t.Fatalf("rasterize explicitly transformed geometry: %v", err)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("affine mask mismatch at index %d: transformed=%v explicit=%v matrix=%+v", i, got, want, matrix)
			}
		}
	})
}
