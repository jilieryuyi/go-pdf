// Package geometry defines explicit PDF/page/device coordinate primitives.
package geometry

import "math"

type Point struct { X, Y float64 }
type Rect struct { Min, Max Point }
type Matrix struct { A, B, C, D, E, F float64 }

func Identity() Matrix { return Matrix{A:1, D:1} }

func (m Matrix) Transform(p Point) Point {
	return Point{X:m.A*p.X + m.C*p.Y + m.E, Y:m.B*p.X + m.D*p.Y + m.F}
}

// Mul composes matrices: m.Mul(n) applies n first, then m.
func (m Matrix) Mul(n Matrix) Matrix {
	return Matrix{
		A:m.A*n.A + m.C*n.B, B:m.B*n.A + m.D*n.B,
		C:m.A*n.C + m.C*n.D, D:m.B*n.C + m.D*n.D,
		E:m.A*n.E + m.C*n.F + m.E, F:m.B*n.E + m.D*n.F + m.F,
	}
}

// Inverse returns the affine inverse when the linear part is sufficiently
// well-conditioned and every input and output coefficient is finite.
// Singularity is tested relative to the largest linear coefficient, so a
// uniformly small but well-conditioned scale remains invertible.
func (m Matrix) Inverse() (Matrix, bool) {
	values := [...]float64{m.A, m.B, m.C, m.D, m.E, m.F}
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return Matrix{}, false
		}
	}

	scale := math.Max(math.Max(math.Abs(m.A), math.Abs(m.B)), math.Max(math.Abs(m.C), math.Abs(m.D)))
	if scale == 0 {
		return Matrix{}, false
	}

	a, b := m.A/scale, m.B/scale
	c, d := m.C/scale, m.D/scale
	det := a*d - b*c
	if math.IsNaN(det) || math.IsInf(det, 0) || math.Abs(det) <= 1e-15 {
		return Matrix{}, false
	}

	factor := 1 / (det * scale)
	r := Matrix{A:d * factor, B:-b * factor, C:-c * factor, D:a * factor}
	r.E = -(r.A*m.E + r.C*m.F)
	r.F = -(r.B*m.E + r.D*m.F)

	inverseValues := [...]float64{r.A, r.B, r.C, r.D, r.E, r.F}
	for _, value := range inverseValues {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return Matrix{}, false
		}
	}
	return r, true
}

func (r Rect) Width() float64 { return r.Max.X-r.Min.X }
func (r Rect) Height() float64 { return r.Max.Y-r.Min.Y }
func (r Rect) Contains(p Point) bool {
	return p.X >= r.Min.X && p.X <= r.Max.X && p.Y >= r.Min.Y && p.Y <= r.Max.Y
}
