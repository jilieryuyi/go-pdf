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
	if orientationSign(a, b, p) != 0 {
		return false
	}
	return p.X >= math.Min(a.X,b.X) && p.X <= math.Max(a.X,b.X) &&
		p.Y >= math.Min(a.Y,b.Y) && p.Y <= math.Max(a.Y,b.Y)
}

// orientationSign returns the sign of the oriented area (b-a)×(p-a).
// Scaling coordinate differences before the determinant keeps both very
// large and very small finite segments away from overflow and underflow.
func orientationSign(a, b, p Point) int {
	dx1, dy1 := b.X-a.X, b.Y-a.Y
	dx2, dy2 := p.X-a.X, p.Y-a.Y
	if math.IsInf(dx1, 0) || math.IsInf(dy1, 0) ||
		math.IsInf(dx2, 0) || math.IsInf(dy2, 0) {
		scale := math.Max(math.Max(math.Abs(a.X), math.Abs(a.Y)),
			math.Max(math.Max(math.Abs(b.X), math.Abs(b.Y)),
				math.Max(math.Abs(p.X), math.Abs(p.Y))))
		if scale == 0 {
			return 0
		}
		ax, ay := a.X/scale, a.Y/scale
		dx1, dy1 = b.X/scale-ax, b.Y/scale-ay
		dx2, dy2 = p.X/scale-ax, p.Y/scale-ay
	}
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
// non-collinear triple. It scales coordinate differences before taking the
// cross product so large finite coordinates do not overflow the test.
func contourHasArea(contour []Point) bool {
	if len(contour) < 3 {
		return false
	}
	origin := contour[0]
	coordinateScale := 0.0
	overflowedDifference := false
	for _, point := range contour {
		dx, dy := point.X-origin.X, point.Y-origin.Y
		if math.IsInf(dx, 0) || math.IsInf(dy, 0) {
			overflowedDifference = true
		}
		coordinateScale = math.Max(coordinateScale, math.Abs(point.X))
		coordinateScale = math.Max(coordinateScale, math.Abs(point.Y))
	}

	deltaScale := 0.0
	if overflowedDifference {
		if coordinateScale == 0 {
			return false
		}
		origin = Point{X:origin.X / coordinateScale, Y:origin.Y / coordinateScale}
		for _, point := range contour[1:] {
			dx := point.X/coordinateScale - origin.X
			dy := point.Y/coordinateScale - origin.Y
			deltaScale = math.Max(deltaScale, math.Abs(dx))
			deltaScale = math.Max(deltaScale, math.Abs(dy))
		}
		if deltaScale == 0 {
			return false
		}
		var first Point
		found := false
		for _, point := range contour[1:] {
			dx := (point.X/coordinateScale - origin.X) / deltaScale
			dy := (point.Y/coordinateScale - origin.Y) / deltaScale
			if dx != 0 || dy != 0 {
				first, found = Point{X:dx,Y:dy}, true
				break
			}
		}
		if !found {
			return false
		}
		for _, point := range contour[1:] {
			dx := (point.X/coordinateScale - origin.X) / deltaScale
			dy := (point.Y/coordinateScale - origin.Y) / deltaScale
			if math.FMA(first.X, dy, -first.Y*dx) != 0 {
				return true
			}
		}
		return false
	}

	for _, point := range contour[1:] {
		dx, dy := point.X-origin.X, point.Y-origin.Y
		deltaScale = math.Max(deltaScale, math.Abs(dx))
		deltaScale = math.Max(deltaScale, math.Abs(dy))
	}
	if deltaScale == 0 {
		return false
	}
	var first Point
	found := false
	for _, point := range contour[1:] {
		dx, dy := (point.X-origin.X)/deltaScale, (point.Y-origin.Y)/deltaScale
		if dx != 0 || dy != 0 {
			first, found = Point{X:dx,Y:dy}, true
			break
		}
	}
	if !found {
		return false
	}
	for _, point := range contour[1:] {
		dx, dy := (point.X-origin.X)/deltaScale, (point.Y-origin.Y)/deltaScale
		if math.FMA(first.X, dy, -first.Y*dx) != 0 {
			return true
		}
	}
	return false
}
