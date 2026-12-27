package pdf

import (
	"errors"
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
)

// BuildPageDisplayList builds path commands in PDF default user space.
// Command.Transform is identity; page rotation, CropBox, and UserUnit are not
// applied. Use BuildPageDisplayListForDisplay when a display-space transform
// should be attached to every command.
func (d *Document) BuildPageDisplayList(pageIndex int, opts ContentParseOptions, tolerance float64, maxSegmentsPerPath int) (*display.List, error) {
	paths, err := d.TracePagePaths(pageIndex, opts)
	if err != nil {
		return nil, err
	}
	return displayListFromPaths(paths, tolerance, maxSegmentsPerPath)
}

// BuildPageDisplayListForDisplay builds the same default-user-space geometry
// and attaches the page's checked user-to-display transform to each command.
// Path contours, active clips, and Bounds remain in default user space; a
// backend must apply Command.Transform exactly once when consuming them.
func (d *Document) BuildPageDisplayListForDisplay(pageIndex int, opts ContentParseOptions, tolerance float64, maxSegmentsPerPath int) (*display.List, error) {
	page, err := d.Page(pageIndex)
	if err != nil {
		return nil, err
	}
	transform, err := page.UserToDisplayMatrixChecked()
	if err != nil {
		return nil, wrapError(ErrMalformedPDF, "display", "BuildPageDisplayListForDisplay", err)
	}
	paths, err := d.TracePagePaths(pageIndex, opts)
	if err != nil {
		return nil, err
	}
	return displayListFromPathsWithTransform(paths, tolerance, maxSegmentsPerPath, transform)
}

// flattenedSegmentCount includes explicit polyline edges and implicit closure
// edges. It is used to enforce one aggregate budget across a painted path and
// all of its captured clipping regions.
func flattenedSegmentCount(path FlattenedPath) int {
	count := 0
	for _, contour := range path.Contours {
		if len(contour.Points) > 1 {
			count += len(contour.Points) - 1
			if contour.Closed && contour.Points[len(contour.Points)-1] != contour.Points[0] {
				count++
			}
		}
	}
	return count
}

func finiteRect(rect geometry.Rect) bool {
	return finitePoint(rect.Min) && finitePoint(rect.Max) &&
		rect.Min.X <= rect.Max.X && rect.Min.Y <= rect.Max.Y
}

func displayListFromPaths(paths []PathPaint, tolerance float64, maxSegmentsPerPath int) (*display.List, error) {
	return displayListFromPathsWithTransform(paths, tolerance, maxSegmentsPerPath, geometry.Identity())
}

func displayListFromPathsWithTransform(paths []PathPaint, tolerance float64, maxSegmentsPerPath int, transform geometry.Matrix) (*display.List, error) {
	if !finiteMatrix(transform) {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageDisplayList", fmt.Errorf("display transform must be finite"))
	}
	list := &display.List{Commands: make([]display.Command, 0, len(paths))}
	segmentLimit := maxSegmentsPerPath
	if segmentLimit == 0 {
		segmentLimit = 1 << 16
	}
	if segmentLimit < 0 {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageDisplayList", fmt.Errorf("maximum segment count cannot be negative"))
	}
	for i,path:=range paths {
		flattened,err:=path.Flatten(tolerance,segmentLimit)
		if err!=nil {
			kind := ErrInvalidInput
			if errors.Is(err, ErrResourceLimit) { kind = ErrResourceLimit }
			return nil,wrapError(kind,"display","BuildPageDisplayList",fmt.Errorf("path %d: %w",i,err))
		}
		usedSegments := flattenedSegmentCount(flattened)
		if usedSegments > segmentLimit {
			return nil, wrapError(ErrResourceLimit, "display", "BuildPageDisplayList", fmt.Errorf("path %d including active clips exceeds segment limit %d", i, segmentLimit))
		}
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
		for _,segment:=range path.Segments {
			var points []geometry.Point
			switch segment.Kind {
			case PathMove,PathLine: points=[]geometry.Point{segment.Points[0]}
			case PathCurve: points=segment.Points[:]
			}
			for _,point:=range points {
				if !finitePoint(point){return nil,wrapError(ErrMalformedPDF,"display","BuildPageDisplayList",fmt.Errorf("path %d contains a non-finite control point",i))}
				if point.X<bounds.Min.X{bounds.Min.X=point.X};if point.Y<bounds.Min.Y{bounds.Min.Y=point.Y}
				if point.X>bounds.Max.X{bounds.Max.X=point.X};if point.Y>bounds.Max.Y{bounds.Max.Y=point.Y}
				hasPoint=true
			}
		}
		if !hasPoint {continue}
		activeClips:=make([]display.ClipRegion,0,len(path.ActiveClips))
		for clipIndex,region:=range path.ActiveClips {
			remainingSegments := segmentLimit - usedSegments
			clipLimit := remainingSegments
			if clipLimit == 0 {
				// Permit an empty clip when the budget is exactly exhausted;
				// any generated edge is rejected by the aggregate check below.
				clipLimit = 1
			}
			flatClip,clipErr:=(PathPaint{Segments:region.Segments,Fill:true}).Flatten(tolerance,clipLimit)
			if clipErr!=nil {
				kind := ErrInvalidInput
				if errors.Is(clipErr, ErrResourceLimit) { kind = ErrResourceLimit }
				return nil,wrapError(kind,"display","BuildPageDisplayList",fmt.Errorf("path %d active clip %d: %w",i,clipIndex,clipErr))
			}
			clipSegments := flattenedSegmentCount(flatClip)
			if clipSegments > remainingSegments {
				return nil, wrapError(ErrResourceLimit, "display", "BuildPageDisplayList", fmt.Errorf("path %d active clip %d exceeds remaining segment budget %d", i, clipIndex, remainingSegments))
			}
			usedSegments += clipSegments
			clipContours:=make([]display.Contour,0,len(flatClip.Contours))
			for _,contour:=range flatClip.Contours {
				points:=append([]geometry.Point(nil),contour.Points...)
				for _,point:=range points{if !finitePoint(point){return nil,wrapError(ErrMalformedPDF,"display","BuildPageDisplayList",fmt.Errorf("path %d active clip %d contains a non-finite point",i,clipIndex))}}
				clipContours=append(clipContours,display.Contour{Points:points,Closed:true})
			}
			activeClips=append(activeClips,display.ClipRegion{Contours:clipContours,EvenOdd:region.EvenOdd})
		}
		expansion := 0.0
		if path.Stroke {
			expansion = path.StrokeStyle.Width / 2
			// A miter can extend beyond the half-width envelope. Use the
			// configured miter limit as a conservative bound; round and
			// bevel joins remain within the half-width envelope.
			if path.StrokeStyle.Join == 0 && path.StrokeStyle.MiterLimit > 1 {
				expansion *= path.StrokeStyle.MiterLimit
			}
			if !finite(expansion) || expansion < 0 {
				return nil, wrapError(ErrMalformedPDF, "display", "BuildPageDisplayList", fmt.Errorf("path %d has invalid stroke expansion", i))
			}
			bounds.Min.X -= expansion
			bounds.Min.Y -= expansion
			bounds.Max.X += expansion
			bounds.Max.Y += expansion
			if !finiteRect(bounds) {
				return nil, wrapError(ErrMalformedPDF, "display", "BuildPageDisplayList", fmt.Errorf("path %d stroke bounds overflow", i))
			}
		}
		pathCopy:=&display.Path{Contours:contours,Stroke:path.Stroke,Fill:path.Fill,EvenOdd:path.EvenOdd,Clip:path.Clip,ClipEvenOdd:path.ClipEvenOdd,ActiveClips:activeClips,StrokeWidth:path.StrokeStyle.Width,LineCap:path.StrokeStyle.Cap,LineJoin:path.StrokeStyle.Join,MiterLimit:path.StrokeStyle.MiterLimit,DashPattern:append([]float64(nil),path.StrokeStyle.Dash...),DashPhase:path.StrokeStyle.DashPhase}
		list.Append(display.Command{Kind:display.KindPath,Bounds:bounds,Transform:transform,Path:pathCopy})
	}
	return list,nil
}
