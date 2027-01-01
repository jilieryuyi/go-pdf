package display

import (
	"math"
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

// FuzzTransformHairlinePath exercises the bounded user-space dash splitting
// and target-space conversion used by PDF zero-width strokes.
func FuzzTransformHairlinePath(f *testing.F) {
	f.Add([]byte{2, 31, 63, 95, 127, 17, 33, 49, 65, 81, 97, 113})
	f.Add([]byte{0, 0, 0, 0, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) == 0 {
			return
		}
		at := func(i int) byte { return data[i%len(data)] }
		pointCount := 2 + int(at(0)%3)
		points := make([]geometry.Point, pointCount)
		for i := range points {
			points[i] = geometry.Point{
				X: float64(int8(at(1+i*2))) / 4,
				Y: float64(int8(at(2+i*2))) / 4,
			}
		}

		path := &Path{
			Stroke:     true,
			StrokeWidth: 0,
			LineCap:    LineCapButt,
			LineJoin:   LineJoinMiter,
			MiterLimit: 10,
			Contours:   []Contour{{Points: points, Closed: at(7)&1 != 0}},
			ActiveClips: []ClipRegion{{Contours: []Contour{{Closed: true, Points: []geometry.Point{
				{X: -16, Y: -16}, {X: 16, Y: -16}, {X: 16, Y: 16}, {X: -16, Y: 16},
			}}}}},
		}
		if at(8)&1 != 0 {
			path.DashPattern = []float64{
				float64(at(9)) / 32,
				float64(at(10)) / 32,
			}
			if path.DashPattern[0] == 0 && path.DashPattern[1] == 0 {
				path.DashPattern[1] = 1
			}
			path.DashPhase = float64(int8(at(11))) / 16
		}

		transform := geometry.Matrix{
			A: float64(int8(at(12))) / 64,
			B: float64(int8(at(13))) / 64,
			C: float64(int8(at(14))) / 64,
			D: float64(int8(at(15))) / 64,
			E: float64(int8(at(16))),
			F: float64(int8(at(17))),
		}
		got, err := transformHairlinePath(path, transform, 4096)
		if err != nil {
			return
		}
		if got == nil {
			t.Fatal("successful conversion returned a nil path")
		}
		if got.StrokeWidth != 1 {
			t.Fatalf("converted hairline width = %v, want 1", got.StrokeWidth)
		}
		if len(got.DashPattern) != 0 || got.DashPhase != 0 {
			t.Fatalf("converted hairline retained source dash state: %#v phase %v", got.DashPattern, got.DashPhase)
		}
		if len(got.ActiveClips) != len(path.ActiveClips) {
			t.Fatalf("converted clip count = %d, want %d", len(got.ActiveClips), len(path.ActiveClips))
		}
		checkContours := func(name string, contours []Contour) {
			t.Helper()
			for ci, contour := range contours {
				for pi, point := range contour.Points {
					if math.IsNaN(point.X) || math.IsInf(point.X, 0) ||
						math.IsNaN(point.Y) || math.IsInf(point.Y, 0) {
						t.Fatalf("%s contour %d point %d is non-finite: %+v", name, ci, pi, point)
					}
				}
			}
		}
		checkContours("path", got.Contours)
		for i, clip := range got.ActiveClips {
			checkContours("clip", clip.Contours)
			if clip.EvenOdd != path.ActiveClips[i].EvenOdd {
				t.Fatalf("clip %d fill rule changed", i)
			}
		}
		// Conversion must not rewrite the caller-owned source geometry or dash
		// state; downstream display-list commands may still share the source.
		if path.StrokeWidth != 0 || len(path.Contours) != 1 || len(path.Contours[0].Points) != pointCount {
			t.Fatal("hairline conversion mutated source path")
		}
		for i, point := range points {
			if path.Contours[0].Points[i] != point {
				t.Fatalf("hairline conversion mutated source point %d", i)
			}
		}
	})
}
