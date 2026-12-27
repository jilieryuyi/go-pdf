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
			if rule == FillRuleEvenOdd {
				if (a.Y > p.Y) != (b.Y > p.Y) {
					x := a.X + (p.Y-a.Y)*(b.X-a.X)/(b.Y-a.Y)
					if x > p.X {
						inside = !inside
					}
				}
				continue
			}
			cross := (b.X-a.X)*(p.Y-a.Y) - (p.X-a.X)*(b.Y-a.Y)
			if a.Y <= p.Y {
				if b.Y > p.Y && cross > 0 {
					winding++
				}
			} else if b.Y <= p.Y && cross < 0 {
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
	cross := (p.X-a.X)*(b.Y-a.Y) - (p.Y-a.Y)*(b.X-a.X)
	if cross != 0 {
		return false
	}
	return p.X >= math.Min(a.X,b.X) && p.X <= math.Max(a.X,b.X) &&
		p.Y >= math.Min(a.Y,b.Y) && p.Y <= math.Max(a.Y,b.Y)
}


// contourHasArea reports whether a finite contour contains at least one
// non-collinear triple. It scales coordinate differences before taking the
// cross product so large finite coordinates do not overflow the test.
func contourHasArea(contour []Point) bool {
	if len(contour) < 3 {
		return false
	}
	origin := contour[0]
	var first Point
	found := false
	for _, point := range contour[1:] {
		dx, dy := point.X-origin.X, point.Y-origin.Y
		if math.IsInf(dx, 0) || math.IsInf(dy, 0) {
			// Subtraction overflowed. Normalize the source coordinates first.
			scale := 0.0
			for _, candidate := range contour {
				scale = math.Max(scale, math.Abs(candidate.X))
				scale = math.Max(scale, math.Abs(candidate.Y))
			}
			if scale == 0 {
				return false
			}
			origin = Point{X: origin.X / scale, Y: origin.Y / scale}
			point = Point{X: point.X / scale, Y: point.Y / scale}
			dx, dy = point.X-origin.X, point.Y-origin.Y
			first = Point{X: dx, Y: dy}
			found = dx != 0 || dy != 0
			if !found {
				continue
			}
			// Continue in normalized coordinates for all remaining points.
			for _, candidate := range contour {
				candidate = Point{X:candidate.X / scale, Y:candidate.Y / scale}
				cx, cy := candidate.X-origin.X, candidate.Y-origin.Y
				cross := math.FMA(first.X, cy, -first.Y*cx)
				if cross != 0 {
					return true
				}
			}
			return false
		}
		if dx != 0 || dy != 0 {
			first = Point{X: dx, Y: dy}
			found = true
			break
		}
	}
	if !found {
		return false
	}
	scale := math.Max(math.Abs(first.X), math.Abs(first.Y))
	first.X /= scale
	first.Y /= scale
	for _, point := range contour[1:] {
		dx, dy := point.X-origin.X, point.Y-origin.Y
		if math.IsInf(dx, 0) || math.IsInf(dy, 0) {
			return true // handled by the normalized-coordinate path above
		}
		deltaScale := math.Max(math.Abs(dx), math.Abs(dy))
		if deltaScale == 0 {
			continue
		}
		dx /= deltaScale
		dy /= deltaScale
		cross := math.FMA(first.X, dy, -first.Y*dx)
		if cross != 0 {
			return true
		}
	}
	return false
}
