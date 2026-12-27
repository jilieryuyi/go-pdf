package geometry

import (
	"math"
	"testing"
)

func TestMatrixInverseRoundTrip(t *testing.T) {
	m := Matrix{A:2, B:0.5, C:0.25, D:3, E:10, F:-4}
	inv, ok := m.Inverse()
	if !ok { t.Fatal("matrix should be invertible") }
	p := Point{X:12, Y:8}
	got := inv.Transform(m.Transform(p))
	if math.Abs(got.X-p.X) > 1e-9 || math.Abs(got.Y-p.Y) > 1e-9 { t.Fatalf("round trip mismatch: %+v", got) }
}


func TestMatrixInverseScaleAware(t *testing.T) {
	tests := []struct {
		name string
		matrix Matrix
		point Point
	}{
		{
			name: "uniformly small",
			matrix: Matrix{A: 1e-100, D: 1e-100, E: 3, F: -4},
			point: Point{X: 2, Y: -5},
		},
		{
			name: "uniformly large",
			matrix: Matrix{A: 1e100, D: 1e100, E: 2, F: 3},
			point: Point{X: 0.25, Y: -0.5},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inverse, ok := tt.matrix.Inverse()
			if !ok {
				t.Fatal("well-conditioned matrix should be invertible")
			}
			got := inverse.Transform(tt.matrix.Transform(tt.point))
			if math.Abs(got.X-tt.point.X) > 1e-9 || math.Abs(got.Y-tt.point.Y) > 1e-9 {
				t.Fatalf("round trip = %+v, want %+v", got, tt.point)
			}
		})
	}
}

func TestMatrixInverseRejectsInvalidAndIllConditionedMatrices(t *testing.T) {
	tests := []struct {
		name string
		matrix Matrix
	}{
		{name: "zero", matrix: Matrix{}},
		{name: "singular", matrix: Matrix{A: 1, B: 2, C: 2, D: 4}},
		{name: "ill conditioned", matrix: Matrix{A: 1, D: 1e-16}},
		{name: "nan linear", matrix: Matrix{A: math.NaN(), D: 1}},
		{name: "infinite linear", matrix: Matrix{A: math.Inf(1), D: 1}},
		{name: "nan translation", matrix: Matrix{A: 1, D: 1, E: math.NaN()}},
		{name: "infinite translation", matrix: Matrix{A: 1, D: 1, F: math.Inf(-1)}},
		{name: "inverse overflow", matrix: Matrix{A: 1e-320, D: 1e-320}},
		{name: "translation overflow", matrix: Matrix{A: 1e-308, D: 1e-308, E: 1e308}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if inverse, ok := tt.matrix.Inverse(); ok {
				t.Fatalf("Inverse() = %+v, true; want false", inverse)
			}
		})
	}
}
