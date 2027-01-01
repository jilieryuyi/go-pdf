package geometry

import (
	"context"
	"fmt"
	"math"
)

// FlattenCubic approximates a cubic Bézier curve with line segments using
// adaptive De Casteljau subdivision. The returned points exclude p0 and
// include p3. maxSegments bounds output growth; zero selects 65536.
func FlattenCubic(p0, p1, p2, p3 Point, tolerance float64, maxSegments int) ([]Point, error) {
	return FlattenCubicContext(context.Background(), p0, p1, p2, p3, tolerance, maxSegments)
}

// FlattenCubicContext adaptively subdivides a cubic while observing cancellation
// between subdivision steps. A single flatness calculation is not interruptible.
func FlattenCubicContext(ctx context.Context, p0, p1, p2, p3 Point, tolerance float64, maxSegments int) ([]Point, error) {
	if ctx == nil { return nil, fmt.Errorf("nil context") }
	if err := ctx.Err(); err != nil { return nil, err }
	if !finitePoint(p0) || !finitePoint(p1) || !finitePoint(p2) || !finitePoint(p3) {
		return nil, fmt.Errorf("cubic control points must be finite")
	}
	if !finite(tolerance) || tolerance <= 0 {
		return nil, fmt.Errorf("flattening tolerance must be finite and positive")
	}
	if maxSegments < 0 {
		return nil, fmt.Errorf("maximum segment count cannot be negative")
	}
	if maxSegments == 0 {
		maxSegments = 1 << 16
	}
	type curve struct {
		p0, p1, p2, p3 Point
		depth int
	}
	stack := []curve{{p0:p0,p1:p1,p2:p2,p3:p3}}
	points := make([]Point,0,16)
	for len(stack)>0 {
		if err := ctx.Err(); err != nil { return nil, err }
		c:=stack[len(stack)-1]
		stack=stack[:len(stack)-1]
		if cubicFlatEnough(c.p0,c.p1,c.p2,c.p3,tolerance) {
			if len(points)>=maxSegments { return nil,fmt.Errorf("flattened curve exceeds segment limit %d",maxSegments) }
			points=append(points,c.p3)
			continue
		}
		if c.depth>=32 { return nil,fmt.Errorf("cubic subdivision exceeded depth limit") }
		p01:=midpoint(c.p0,c.p1);p12:=midpoint(c.p1,c.p2);p23:=midpoint(c.p2,c.p3)
		p012:=midpoint(p01,p12);p123:=midpoint(p12,p23);p0123:=midpoint(p012,p123)
		// LIFO: push right first so output remains in path order.
		stack=append(stack,
			curve{p0:p0123,p1:p123,p2:p23,p3:c.p3,depth:c.depth+1},
			curve{p0:c.p0,p1:p01,p2:p012,p3:p0123,depth:c.depth+1},
		)
		// Every pending curve must eventually contribute at least one segment.
		if len(points)>maxSegments || len(stack)>maxSegments-len(points) {
			return nil,fmt.Errorf("flattened curve exceeds segment limit %d",maxSegments)
		}
	}
	return points,nil
}

func cubicFlatEnough(p0,p1,p2,p3 Point,tolerance float64) bool {
	return pointSegmentDistance(p1,p0,p3)<=tolerance && pointSegmentDistance(p2,p0,p3)<=tolerance
}
func pointSegmentDistance(p,a,b Point) float64 {
	dx,dy:=b.X-a.X,b.Y-a.Y
	length:=math.Hypot(dx,dy)
	if !finite(length) { return math.Inf(1) }
	if length==0 { return math.Hypot(p.X-a.X,p.Y-a.Y) }
	ux,uy:=dx/length,dy/length
	vx,vy:=p.X-a.X,p.Y-a.Y
	if !finite(vx)||!finite(vy) { return math.Inf(1) }
	projection:=vx*ux+vy*uy
	if !finite(projection) { return math.Inf(1) }
	if projection<0 { return math.Hypot(vx,vy) }
	if projection>length { return math.Hypot(p.X-b.X,p.Y-b.Y) }
	return math.Abs(vx*uy-vy*ux)
}
func midpoint(a,b Point) Point { return Point{X:a.X/2+b.X/2,Y:a.Y/2+b.Y/2} }
func finite(v float64) bool { return !math.IsNaN(v)&&!math.IsInf(v,0) }
func finitePoint(p Point) bool { return finite(p.X)&&finite(p.Y) }
