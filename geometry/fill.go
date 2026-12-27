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
