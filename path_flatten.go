package pdf

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/geometry"
)

// FlattenedContour is a polyline approximation of one PDF subpath.
type FlattenedContour struct {
	Points []geometry.Point
	Closed bool
}

// FlattenedPath preserves subpath boundaries and closure while replacing
// cubic Bézier segments with bounded polylines.
type FlattenedPath struct {
	Contours []FlattenedContour
}

// Flatten converts a semantic path into polylines. tolerance is measured in
// transformed page-space units. maxSegments bounds the total number of
// generated line segments; zero selects a conservative default.
func (p PathPaint) Flatten(tolerance float64, maxSegments int) (FlattenedPath, error) {
	return p.FlattenContext(context.Background(), tolerance, maxSegments)
}

// FlattenContext converts a semantic path to polylines and checks cancellation
// between source segments and while subdividing cubic curves.
func (p PathPaint) FlattenContext(ctx context.Context, tolerance float64, maxSegments int) (FlattenedPath, error) {
	if ctx == nil { return FlattenedPath{}, wrapError(ErrInvalidInput, "path", "Flatten", fmt.Errorf("nil context")) }
	if err := ctx.Err(); err != nil { return FlattenedPath{}, err }
	if math.IsNaN(tolerance) || math.IsInf(tolerance,0) || tolerance<=0 {
		return FlattenedPath{},wrapError(ErrInvalidInput,"path","Flatten",fmt.Errorf("flattening tolerance must be finite and positive"))
	}
	if maxSegments < 0 {
		return FlattenedPath{}, wrapError(ErrInvalidInput,"path","Flatten",fmt.Errorf("maximum segment count cannot be negative"))
	}
	if maxSegments == 0 { maxSegments = 1 << 16 }
	out:=FlattenedPath{Contours:make([]FlattenedContour,0)}
	current:=geometry.Point{}
	start:=geometry.Point{}
	hasCurrent:=false
	used:=0
	for i,segment:=range p.Segments {
		if err := ctx.Err(); err != nil { return FlattenedPath{}, err }
		switch segment.Kind {
		case PathMove:
			point:=segment.Points[0]
			if !finitePoint(point) { return FlattenedPath{},pathFlattenError(i,"move point is not finite") }
			out.Contours=append(out.Contours,FlattenedContour{Points:[]geometry.Point{point}})
			current,start,hasCurrent=point,point,true
		case PathLine:
			if !hasCurrent { return FlattenedPath{},pathFlattenError(i,"line segment has no current point") }
			point:=segment.Points[0]
			if !finitePoint(point) { return FlattenedPath{},pathFlattenError(i,"line point is not finite") }
			if err:=reserveFlattenedSegments(&used,1,maxSegments);err!=nil{return FlattenedPath{},err}
			last:=len(out.Contours)-1
			out.Contours[last].Points=append(out.Contours[last].Points,point)
			current=point
		case PathCurve:
			if !hasCurrent { return FlattenedPath{},pathFlattenError(i,"curve segment has no current point") }
			remaining:=maxSegments-used
			if remaining<=0 { return FlattenedPath{},wrapError(ErrResourceLimit,"path","Flatten",fmt.Errorf("flattened path exceeds segment limit %d",maxSegments)) }
			points,err:=geometry.FlattenCubicContext(ctx,current,segment.Points[0],segment.Points[1],segment.Points[2],tolerance,remaining)
			if err!=nil {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) { return FlattenedPath{}, err }
				return FlattenedPath{},wrapError(ErrInvalidInput,"path","Flatten",fmt.Errorf("segment %d: %w",i,err))
			}
			if err:=reserveFlattenedSegments(&used,len(points),maxSegments);err!=nil{return FlattenedPath{},err}
			last:=len(out.Contours)-1
			out.Contours[last].Points=append(out.Contours[last].Points,points...)
			current=segment.Points[2]
		case PathClose:
			if !hasCurrent { return FlattenedPath{},pathFlattenError(i,"close segment has no current point") }
			out.Contours[len(out.Contours)-1].Closed=true
			current=start
		default:
			return FlattenedPath{},pathFlattenError(i,fmt.Sprintf("unknown segment kind %d",segment.Kind))
		}
	}
	// PDF fill and clipping implicitly close every open subpath.
	if p.Fill || p.Clip {
		for i:=range out.Contours {
			if err := ctx.Err(); err != nil { return FlattenedPath{}, err }
			out.Contours[i].Closed=true
		}
	}
	return out,nil
}

func reserveFlattenedSegments(used *int,n,limit int) error {
	if n<0||n>limit-*used{return wrapError(ErrResourceLimit,"path","Flatten",fmt.Errorf("flattened path exceeds segment limit %d",limit))}
	*used+=n
	return nil
}
func pathFlattenError(index int,message string) error {
	return wrapError(ErrMalformedPDF,"path","Flatten",fmt.Errorf("segment %d: %s",index,message))
}
