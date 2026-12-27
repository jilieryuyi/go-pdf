package pdf

import (
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
)

// BuildPageDisplayList creates a backend-neutral list of flattened vector path
// commands for a page. maxSegmentsPerPath bounds each command independently.
func (d *Document) BuildPageDisplayList(pageIndex int, opts ContentParseOptions, tolerance float64, maxSegmentsPerPath int) (*display.List, error) {
	paths,err:=d.TracePagePaths(pageIndex,opts)
	if err!=nil{return nil,err}
	return displayListFromPaths(paths,tolerance,maxSegmentsPerPath)
}

func displayListFromPaths(paths []PathPaint,tolerance float64,maxSegmentsPerPath int)(*display.List,error){
	list:=&display.List{Commands:make([]display.Command,0,len(paths))}
	for i,path:=range paths {
		flattened,err:=path.Flatten(tolerance,maxSegmentsPerPath)
		if err!=nil{return nil,wrapError(ErrInvalidInput,"display","BuildPageDisplayList",fmt.Errorf("path %d: %w",i,err))}
		contours:=make([]display.Contour,0,len(flattened.Contours))
		bounds:=geometry.Rect{Min:geometry.Point{X:math.Inf(1),Y:math.Inf(1)},Max:geometry.Point{X:math.Inf(-1),Y:math.Inf(-1)}}
		hasPoint:=false
		for _,contour:=range flattened.Contours {
			points:=append([]geometry.Point(nil),contour.Points...)
			if len(points)==0{continue}
			contours=append(contours,display.Contour{Points:points,Closed:contour.Closed})
			for _,point:=range points {
				if !finitePoint(point){return nil,wrapError(ErrMalformedPDF,"display","BuildPageDisplayList",fmt.Errorf("path %d contains a non-finite point",i))}
				if point.X<bounds.Min.X{bounds.Min.X=point.X};if point.Y<bounds.Min.Y{bounds.Min.Y=point.Y}
				if point.X>bounds.Max.X{bounds.Max.X=point.X};if point.Y>bounds.Max.Y{bounds.Max.Y=point.Y}
				hasPoint=true
			}
		}
		// Bézier control points bound the complete curve's convex hull;
		// include them so bounds do not under-estimate between flattened points.
		for _,segment:=range path.Segments {
			points:=[]geometry.Point(nil)
			switch segment.Kind {
			case PathMove,PathLine:
				points=[]geometry.Point{segment.Points[0]}
			case PathCurve:
				points=segment.Points[:]
			}
			for _,point:=range points {
				if !finitePoint(point){return nil,wrapError(ErrMalformedPDF,"display","BuildPageDisplayList",fmt.Errorf("path %d contains a non-finite control point",i))}
				if point.X<bounds.Min.X{bounds.Min.X=point.X};if point.Y<bounds.Min.Y{bounds.Min.Y=point.Y}
				if point.X>bounds.Max.X{bounds.Max.X=point.X};if point.Y>bounds.Max.Y{bounds.Max.Y=point.Y}
				hasPoint=true
			}
		}
		if !hasPoint {continue}
		activeClips := make([]display.ClipRegion, 0, len(path.ActiveClips))
		for clipIndex, region := range path.ActiveClips {
			flatClip, clipErr := (PathPaint{Segments: region.Segments, Fill: true}).Flatten(tolerance, maxSegmentsPerPath)
			if clipErr != nil { return nil, wrapError(ErrInvalidInput, "display", "BuildPageDisplayList", fmt.Errorf("path %d active clip %d: %w", i, clipIndex, clipErr)) }
			clipContours := make([]display.Contour, 0, len(flatClip.Contours))
			for _, contour := range flatClip.Contours {
				points := append([]geometry.Point(nil), contour.Points...)
				for _, point := range points { if !finitePoint(point) { return nil, wrapError(ErrMalformedPDF, "display", "BuildPageDisplayList", fmt.Errorf("path %d active clip %d contains a non-finite point", i, clipIndex)) } }
				clipContours = append(clipContours, display.Contour{Points: points, Closed: true})
			}
			activeClips = append(activeClips, display.ClipRegion{Contours: clipContours, EvenOdd: region.EvenOdd})
		}
		pathCopy:=&display.Path{Contours:contours,Stroke:path.Stroke,Fill:path.Fill,EvenOdd:path.EvenOdd,Clip:path.Clip,ClipEvenOdd:path.ClipEvenOdd,ActiveClips:activeClips}
		list.Append(display.Command{Kind:display.KindPath,Bounds:bounds,Transform:geometry.Identity(),Path:pathCopy})
	}
	return list,nil
}
