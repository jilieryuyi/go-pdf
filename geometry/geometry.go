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

func (m Matrix) Inverse() (Matrix, bool) {
	det := m.A*m.D - m.B*m.C
	if math.Abs(det) < 1e-15 { return Matrix{}, false }
	inv := 1/det
	r := Matrix{A:m.D*inv, B:-m.B*inv, C:-m.C*inv, D:m.A*inv}
	r.E = -(r.A*m.E + r.C*m.F)
	r.F = -(r.B*m.E + r.D*m.F)
	return r, true
}

func (r Rect) Width() float64 { return r.Max.X-r.Min.X }
func (r Rect) Height() float64 { return r.Max.Y-r.Min.Y }
func (r Rect) Contains(p Point) bool {
	return p.X >= r.Min.X && p.X <= r.Max.X && p.Y >= r.Min.Y && p.Y <= r.Max.Y
}
