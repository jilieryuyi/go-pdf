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
	// Exercise both zero-length on and off entries with a positive period.
	f.Add([]byte{0, 0, 1, 0, 4, 0, 8, 0, 2, 0, 6, 0, 3, 0, 9, 0})
	f.Add([]byte{0, 0, 1, 8, 0, 0, 8, 0, 2, 0, 6, 0, 3, 0, 9, 0})
	// Odd-length PDF arrays are repeated once, including zero entries.
	f.Add([]byte{2, 0, 1, 0, 4, 0, 8, 0, 2, 0, 6, 0, 3, 0, 9, 0})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 4 {
			return
		}

		// Include both even and odd PDF arrays; odd arrays are logically
		// repeated by the dash-state implementation.
		patternEntries := 1 + int(data[0]%6)
		pattern := make([]float64, patternEntries)
		var period float64
		for i := range pattern {
			// Zero entries are valid PDF dash components. Keep the overall
			// period positive so this target explores valid state transitions;
			// malformed and all-zero patterns are covered deterministically.
			pattern[i] = float64(data[(i+3)%len(data)]%8) / 4
			period += pattern[i]
		}
		if period == 0 {
			pattern[0] = 0.25
			period = 0.25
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

		// Inserting duplicate vertices must not consume dash distance or
		// change any generated run, including when zero dash entries occur.
		duplicated := make([][]geometry.Point, len(contours))
		for i, contour := range contours {
			duplicated[i] = make([]geometry.Point, 0, 2*len(contour))
			for _, point := range contour {
				duplicated[i] = append(duplicated[i], point, point)
			}
		}
		duplicateRuns, duplicateClosed, duplicateErr := strokeDashContours(
			duplicated, closed, pattern, phase, maxElements)
		if duplicateErr != nil {
			t.Fatalf("equivalent duplicate-vertex path was rejected: %v", duplicateErr)
		}
		assertEquivalentDashRuns(t, "duplicate vertices", runs, runClosed, duplicateRuns, duplicateClosed)

		// The generated geometry is periodic in phase. These binary-fraction
		// inputs make adding one complete period exactly representable.
		period, err := validateStrokeDashPattern(pattern, phase)
		if err != nil {
			t.Fatalf("generated valid pattern rejected: %v", err)
		}
		periodicRuns, periodicClosed, periodicErr := strokeDashContours(
			contours, closed, pattern, phase+period, maxElements)
		if periodicErr != nil {
			t.Fatalf("phase shifted by one period was rejected: %v", periodicErr)
		}
		assertEquivalentDashRuns(t, "one-period phase shift", runs, runClosed, periodicRuns, periodicClosed)

		hasClosedSource := false
		for _, isClosed := range closed {
			hasClosedSource = hasClosedSource || isClosed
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
				if !hasClosedSource {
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

func assertEquivalentDashRuns(t *testing.T, label string, want [][]geometry.Point, wantClosed []bool, got [][]geometry.Point, gotClosed []bool) {
	t.Helper()
	if len(got) != len(want) || len(gotClosed) != len(wantClosed) {
		t.Fatalf("%s changed run topology: got %d/%d, want %d/%d", label, len(got), len(gotClosed), len(want), len(wantClosed))
	}
	for i := range want {
		if gotClosed[i] != wantClosed[i] || len(got[i]) != len(want[i]) {
			t.Fatalf("%s changed run %d shape: got %#v closed=%v, want %#v closed=%v", label, i, got[i], gotClosed[i], want[i], wantClosed[i])
		}
		for j := range want[i] {
			if !samePoint(got[i][j], want[i][j]) {
				t.Fatalf("%s changed run %d point %d: got %#v, want %#v", label, i, j, got[i][j], want[i][j])
			}
		}
	}
}
