package geometry

import "math"

// FillRule selects the PDF path winding rule.
type FillRule uint8

const (
	FillRuleNonZero FillRule = iota
	FillRuleEvenOdd
)

// ContainsPath reports whether p lies inside the implicitly closed polygonal
// contours according to rule. Points on an edge or vertex are considered
// inside. Contours with fewer than three distinct vertices enclose no area.
// All coordinates must be finite; otherwise the result is false.
func ContainsPath(contours [][]Point, p Point, rule FillRule) bool {
	if !finitePoint(p) || (rule != FillRuleNonZero && rule != FillRuleEvenOdd) {
		return false
	}
	winding := 0
	inside := false
	for _, contour := range contours {
		if len(contour) < 3 {
			continue
		}
		valid := true
		for _, point := range contour {
			if !finitePoint(point) {
				valid = false
				break
			}
		}
		if !valid {
			return false
		}
		// A contour with three or more entries can still have zero area
		// (for example, a collinear path or repeated vertices). Such a
		// contour must not turn its line segments into filled boundary.
		if !contourHasArea(contour) {
			continue
		}
		for i, a := range contour {
			b := contour[(i+1)%len(contour)]
			if pointOnSegment(p, a, b) {
				return true
			}
			orientation := orientationSign(a, b, p)
			if rule == FillRuleEvenOdd {
				// For a Y-straddling edge, the ray intersection lies to the
				// right of p exactly when orientation has the same sign as
				// the edge's Y direction. Avoid constructing the intersection
				// coordinate, which can overflow for large finite geometry.
				if (a.Y > p.Y) != (b.Y > p.Y) &&
					((b.Y > a.Y && orientation > 0) || (b.Y < a.Y && orientation < 0)) {
					inside = !inside
				}
				continue
			}
			if a.Y <= p.Y {
				if b.Y > p.Y && orientation > 0 {
					winding++
				}
			} else if b.Y <= p.Y && orientation < 0 {
				winding--
			}
		}
	}
	if rule == FillRuleEvenOdd {
		return inside
	}
	return winding != 0
}

func pointOnSegment(p, a, b Point) bool {
	// Affine inverse mapping and explicit forward transformation can place
	// the same mathematical boundary sample a few ULPs apart. Use a small
	// scale-relative roundoff envelope here (not in the winding predicate),
	// so boundary inclusion remains stable without broadly dilating edges.
	scale := math.Max(math.Max(math.Abs(a.X), math.Abs(a.Y)),
		math.Max(math.Max(math.Abs(b.X), math.Abs(b.Y)),
			math.Max(math.Abs(p.X), math.Abs(p.Y))))
	if scale == 0 {
		return true
	}
	ax, ay := a.X/scale, a.Y/scale
	dx1, dy1 := b.X/scale-ax, b.Y/scale-ay
	dx2, dy2 := p.X/scale-ax, p.Y/scale-ay
	deltaScale := math.Max(math.Max(math.Abs(dx1), math.Abs(dy1)),
		math.Max(math.Abs(dx2), math.Abs(dy2)))
	if deltaScale == 0 {
		return true
	}
	dx1, dy1 = dx1/deltaScale, dy1/deltaScale
	dx2, dy2 = dx2/deltaScale, dy2/deltaScale
	determinant := math.FMA(dx1, dy2, -dy1*dx2)
	epsilon := math.Nextafter(1, 2) - 1
	errorBound := 8 * epsilon *
		(math.Abs(dx1) + math.Abs(dy1) + math.Abs(dx2) + math.Abs(dy2))
	if math.Abs(determinant) > errorBound {
		return false
	}
	tolerance := 8 * epsilon
	return p.X/scale >= math.Min(a.X/scale, b.X/scale)-tolerance &&
		p.X/scale <= math.Max(a.X/scale, b.X/scale)+tolerance &&
		p.Y/scale >= math.Min(a.Y/scale, b.Y/scale)-tolerance &&
		p.Y/scale <= math.Max(a.Y/scale, b.Y/scale)+tolerance
}

// orientationSign returns the sign of the oriented area (b-a)×(p-a).
// Scaling coordinate differences before the determinant keeps both very
// large and very small finite segments away from overflow and underflow.
func orientationSign(a, b, p Point) int {
	// Normalize coordinates before subtraction. This prevents finite
	// opposite-sign values from overflowing while retaining subnormal-scale
	// geometry by scaling it relative to its own magnitude.
	scale := math.Max(math.Max(math.Abs(a.X), math.Abs(a.Y)),
		math.Max(math.Max(math.Abs(b.X), math.Abs(b.Y)),
			math.Max(math.Abs(p.X), math.Abs(p.Y))))
	if scale == 0 {
		return 0
	}
	ax, ay := a.X/scale, a.Y/scale
	dx1, dy1 := b.X/scale-ax, b.Y/scale-ay
	dx2, dy2 := p.X/scale-ax, p.Y/scale-ay
	deltaScale := math.Max(math.Max(math.Abs(dx1), math.Abs(dy1)),
		math.Max(math.Abs(dx2), math.Abs(dy2)))
	if deltaScale == 0 {
		return 0
	}
	dx1, dy1 = dx1/deltaScale, dy1/deltaScale
	dx2, dy2 = dx2/deltaScale, dy2/deltaScale
	determinant := math.FMA(dx1, dy2, -dy1*dx2)
	if determinant > 0 {
		return 1
	}
	if determinant < 0 {
		return -1
	}
	return 0
}


// contourHasArea reports whether a finite contour contains at least one
// non-collinear triple. Each candidate triple is normalized independently,
// so a distant vertex cannot erase a small but representable local feature.
func contourHasArea(contour []Point) bool {
	if len(contour) < 3 {
		return false
	}
	origin := contour[0]
	firstIndex := -1
	for i := 1; i < len(contour); i++ {
		if contour[i] != origin {
			firstIndex = i
			break
		}
	}
	if firstIndex < 0 {
		return false
	}
	first := contour[firstIndex]
	for i := 1; i < len(contour); i++ {
		if i == firstIndex {
			continue
		}
		if orientationSign(origin, first, contour[i]) != 0 {
			return true
		}
	}
	return false
}
