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
