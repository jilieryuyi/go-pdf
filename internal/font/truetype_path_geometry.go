package font

import (
	"fmt"
	"math"
	"math/big"
)

// TrueTypePathBounds is an axis-aligned rectangle in font design units.
type TrueTypePathBounds struct {
	MinX float64
	MinY float64
	MaxX float64
	MaxY float64
}

// TrueTypePathTransform is a 2D affine transform:
// x' = A*x + C*y + E, y' = B*x + D*y + F.
type TrueTypePathTransform struct {
	A, B, C, D, E, F float64
}

// Transform returns a transformed copy without mutating the source path.
// Fractional design-unit coordinates are preserved.
func (p *TrueTypePath) Transform(m TrueTypePathTransform) (*TrueTypePath, error) {
	if p == nil {
		return nil, fmt.Errorf("TrueType path is nil")
	}
	values := [...]float64{m.A, m.B, m.C, m.D, m.E, m.F}
	for _, value := range values {
		if !isFiniteTrueType(value) {
			return nil, fmt.Errorf("TrueType path transform contains a non-finite value")
		}
	}
	result := &TrueTypePath{Segments: make([]TrueTypePathSegment, len(p.Segments))}
	for i, segment := range p.Segments {
		if segment.Kind < TrueTypePathMove || segment.Kind > TrueTypePathClose {
			return nil, fmt.Errorf("TrueType path segment %d has unknown kind %d", i, segment.Kind)
		}
		converted := segment
		if segment.Kind != TrueTypePathClose {
			var err error
			converted.End, err = transformTrueTypePathPoint(segment.End, m)
			if err != nil {
				return nil, fmt.Errorf("transform segment %d endpoint: %w", i, err)
			}
		}
		if segment.Kind == TrueTypePathQuadratic {
			var err error
			converted.Control, err = transformTrueTypePathPoint(segment.Control, m)
			if err != nil {
				return nil, fmt.Errorf("transform segment %d control point: %w", i, err)
			}
		}
		result.Segments[i] = converted
	}
	return result, nil
}

func transformTrueTypePathPoint(point TrueTypePathPoint, m TrueTypePathTransform) (TrueTypePathPoint, error) {
	if !isFiniteTrueType(point.X) || !isFiniteTrueType(point.Y) {
		return TrueTypePathPoint{}, fmt.Errorf("source point contains a non-finite coordinate")
	}
	// FMA retains the product's rounding residual during cancellation.
	// If the nested operations still overflow, recompute at higher precision.
	result := TrueTypePathPoint{
		X: transformTrueTypeCoordinate(m.A, point.X, m.C, point.Y, m.E),
		Y: transformTrueTypeCoordinate(m.B, point.X, m.D, point.Y, m.F),
	}
	if !isFiniteTrueType(result.X) || !isFiniteTrueType(result.Y) {
		return TrueTypePathPoint{}, fmt.Errorf("transform produced a non-finite coordinate")
	}
	return result, nil
}

func transformTrueTypeCoordinate(a, x, c, y, offset float64) float64 {
	// Compute the complete affine coordinate before rounding. A nested FMA
	// rounds the inner product-plus-offset first and can discard its residual
	// even when the final result is finite (for example, equal large products
	// with opposite signs). The full float64 exponent span, including exact
	// products of subnormals and maximum finite values, fits in this precision.
	const precision = 4352
	var ax, cy, sum, translation big.Float
	ax.SetPrec(precision).SetFloat64(a)
	ax.Mul(&ax, new(big.Float).SetPrec(precision).SetFloat64(x))
	cy.SetPrec(precision).SetFloat64(c)
	cy.Mul(&cy, new(big.Float).SetPrec(precision).SetFloat64(y))
	sum.SetPrec(precision).Add(&ax, &cy)
	translation.SetPrec(precision).SetFloat64(offset)
	sum.Add(&sum, &translation)
	result, _ := sum.Float64()
	return result
}

// Bounds computes the exact axis-aligned bounds of line and quadratic
// segments, including interior quadratic extrema. It returns false for an
// empty or structurally invalid path.
func (p *TrueTypePath) Bounds() (TrueTypePathBounds, bool) {
	if p == nil || len(p.Segments) == 0 {
		return TrueTypePathBounds{}, false
	}
	var bounds TrueTypePathBounds
	havePoint := false
	var current, contourStart TrueTypePathPoint
	active := false
	include := func(point TrueTypePathPoint) bool {
		if !isFiniteTrueType(point.X) || !isFiniteTrueType(point.Y) {
			return false
		}
		if !havePoint {
			bounds = TrueTypePathBounds{MinX: point.X, MinY: point.Y, MaxX: point.X, MaxY: point.Y}
			havePoint = true
			return true
		}
		bounds.MinX = math.Min(bounds.MinX, point.X)
		bounds.MinY = math.Min(bounds.MinY, point.Y)
		bounds.MaxX = math.Max(bounds.MaxX, point.X)
		bounds.MaxY = math.Max(bounds.MaxY, point.Y)
		return true
	}
	for _, segment := range p.Segments {
		switch segment.Kind {
		case TrueTypePathMove:
			if active || !include(segment.End) {
				return TrueTypePathBounds{}, false
			}
			current, contourStart, active = segment.End, segment.End, true
		case TrueTypePathLine:
			if !active || !include(segment.End) {
				return TrueTypePathBounds{}, false
			}
			current = segment.End
		case TrueTypePathQuadratic:
			if !active || !isFiniteTrueType(segment.Control.X) || !isFiniteTrueType(segment.Control.Y) ||
				!include(segment.End) || !includeQuadraticExtrema(&bounds, &havePoint, current, segment.Control, segment.End) {
				return TrueTypePathBounds{}, false
			}
			current = segment.End
		case TrueTypePathClose:
			if !active {
				return TrueTypePathBounds{}, false
			}
			if !include(contourStart) {
				return TrueTypePathBounds{}, false
			}
			current, active = contourStart, false
		default:
			return TrueTypePathBounds{}, false
		}
	}
	if active || !havePoint {
		return TrueTypePathBounds{}, false
	}
	return bounds, true
}

func includeQuadraticExtrema(bounds *TrueTypePathBounds, havePoint *bool, p0, p1, p2 TrueTypePathPoint) bool {
	for axis := 0; axis < 2; axis++ {
		value := func(p TrueTypePathPoint) float64 {
			if axis == 0 { return p.X }
			return p.Y
		}
		a, b, c := value(p0), value(p1), value(p2)
		// Normalize before solving the derivative. Direct differences can
		// overflow even when all three coordinates and the true extremum
		// are finite (for example, +MaxFloat64, -MaxFloat64, +MaxFloat64).
		scale := math.Max(math.Abs(a), math.Max(math.Abs(b), math.Abs(c)))
		if scale == 0 {
			continue
		}
		na, nb, nc := a/scale, b/scale, c/scale
		denominator := na - 2*nb + nc
		if denominator == 0 {
			continue
		}
		t := (na - nb) / denominator
		if t <= 0 || t >= 1 || math.IsNaN(t) {
			continue
		}
		u := 1 - t
		normalizedExtreme := u*u*na + 2*u*t*nb + t*t*nc
		extreme := normalizedExtreme * scale
		point := p0
		if axis == 0 { point.X = extreme } else { point.Y = extreme }
		if !isFiniteTrueType(extreme) {
			return false
		}
		if !*havePoint {
			*bounds = TrueTypePathBounds{MinX: point.X, MinY: point.Y, MaxX: point.X, MaxY: point.Y}
			*havePoint = true
		} else if axis == 0 {
			bounds.MinX = math.Min(bounds.MinX, extreme)
			bounds.MaxX = math.Max(bounds.MaxX, extreme)
		} else {
			bounds.MinY = math.Min(bounds.MinY, extreme)
			bounds.MaxY = math.Max(bounds.MaxY, extreme)
		}
	}
	return true
}
