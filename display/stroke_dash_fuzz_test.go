package display

import (
	"math"
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

// FuzzStrokeDashContoursProducesFiniteBoundedRuns exercises dash-state
// transitions, phase normalization, vertex crossings, and closed-seam merging.
// The deliberately small source path and fixed output budget keep each fuzz
// iteration bounded even when the generated pattern is dense.
func FuzzStrokeDashContoursProducesFiniteBoundedRuns(f *testing.F) {
	f.Add([]byte{0, 0, 8, 8, 1})
	f.Add([]byte{1, 1, 0, 4, 0, 4, 255})
	f.Add([]byte{2, 0, 1, 2, 3, 4, 5, 6, 127})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 3 {
			return
		}
		patternEntries := 2 + 2*int(data[0]%3)
		if len(data) < patternEntries+2 {
			return
		}

		pattern := make([]float64, patternEntries)
		for i := range pattern {
			// Positive entries avoid invalid-input rejection dominating this
			// target; the public rasterizer separately validates bad patterns.
			pattern[i] = float64(data[i+1]%8+1) / 4
		}
		phaseByte := int8(data[patternEntries+1])
		phase := float64(phaseByte) / 4

		points := [][]geometry.Point{{
			{X: 0, Y: 0},
			{X: 10, Y: float64(data[patternEntries]%9) - 4},
			{X: 20, Y: 0},
		}}
		closed := []bool{data[1]&1 != 0}
		const maxElements = 4096
		runs, runClosed, err := strokeDashContours(points, closed, pattern, phase, maxElements)
		if err != nil {
			return // A bounded, explicit rejection is a valid outcome.
		}
		if len(runs) != len(runClosed) {
			t.Fatalf("run topology mismatch: %d runs, %d closed flags", len(runs), len(runClosed))
		}

		elements := 0
		for i, run := range runs {
			elements++
			elements += len(run)
			if elements > maxElements {
				t.Fatalf("returned geometry exceeds budget: %d > %d", elements, maxElements)
			}
			if runClosed[i] && !closed[0] {
				t.Fatalf("open source contour produced closed run %d", i)
			}
			for j, point := range run {
				if math.IsNaN(point.X) || math.IsNaN(point.Y) ||
					math.IsInf(point.X, 0) || math.IsInf(point.Y, 0) {
					t.Fatalf("run %d point %d is non-finite: %#v", i, j, point)
				}
			}
		}
	})
}
