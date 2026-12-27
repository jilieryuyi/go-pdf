package display

import (
	"math"
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

// FuzzStrokeDashContoursProducesFiniteBoundedRuns exercises dash-state
// transitions across multiple independent open and closed polylines. Input
// sizes and the derived-geometry budget are deliberately bounded so the
// target remains useful under sustained fuzzing.
func FuzzStrokeDashContoursProducesFiniteBoundedRuns(f *testing.F) {
	f.Add([]byte{0, 0, 0, 8, 8, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11})
	f.Add([]byte{1, 1, 3, 0, 4, 0, 4, 255, 2, 7, 1, 8, 3, 9, 4, 10})
	f.Add([]byte{2, 127, 2, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 4 {
			return
		}

		patternEntries := 2 + 2*int(data[0]%3)
		pattern := make([]float64, patternEntries)
		for i := range pattern {
			// Keep entries positive here to explore valid segmentation deeply;
			// malformed patterns are covered by deterministic API tests.
			pattern[i] = float64(data[(i+3)%len(data)]%8+1) / 4
		}
		phase := float64(int8(data[1])) / 4

		contourCount := 1 + int(data[2]%4)
		contours := make([][]geometry.Point, contourCount)
		closed := make([]bool, contourCount)
		cursor := 3
		nextByte := func() byte {
			value := data[cursor%len(data)]
			cursor++
			return value
		}
		for i := range contours {
			pointCount := 2 + int(nextByte()%5)
			closed[i] = nextByte()&1 != 0
			contours[i] = make([]geometry.Point, pointCount)
			for j := range contours[i] {
				contours[i][j] = geometry.Point{
					X: float64(int8(nextByte())) / 8,
					Y: float64(int8(nextByte())) / 8,
				}
			}
		}

		const maxElements = 8192
		runs, runClosed, err := strokeDashContours(contours, closed, pattern, phase, maxElements)
		if err != nil {
			return // Explicit bounded rejection is a valid outcome.
		}
		if len(runs) != len(runClosed) {
			t.Fatalf("run topology mismatch: %d runs, %d closed flags", len(runs), len(runClosed))
		}

		elements := 0
		for i, run := range runs {
			elements++ // returned contour descriptor
			elements += len(run)
			if elements > maxElements {
				t.Fatalf("returned geometry exceeds budget: %d > %d", elements, maxElements)
			}
			if len(run) < 2 {
				t.Fatalf("run %d has fewer than two points: %#v", i, run)
			}
			if runClosed[i] {
				if !closedSourceHasClosedRun(contours, closed, run) {
					t.Fatalf("run %d is closed although no source contour is closed", i)
				}
				if samePoint(run[0], run[len(run)-1]) {
					t.Fatalf("closed run %d redundantly repeats its seam point", i)
				}
			}
			for j, point := range run {
				if math.IsNaN(point.X) || math.IsNaN(point.Y) ||
					math.IsInf(point.X, 0) || math.IsInf(point.Y, 0) {
					t.Fatalf("run %d point %d is non-finite: %#v", i, j, point)
				}
				if j > 0 && samePoint(run[j-1], point) {
					t.Fatalf("run %d contains duplicate adjacent points at %d", i, j)
				}
			}
		}
	})
}

func closedSourceHasClosedRun(contours [][]geometry.Point, closed []bool, _ []geometry.Point) bool {
	for i := range contours {
		if closed[i] {
			return true
		}
	}
	return false
}
