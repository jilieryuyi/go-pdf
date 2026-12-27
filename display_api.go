package pdf

import (
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/font"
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
			if IsCode(err, ErrResourceLimit) { kind = ErrResourceLimit }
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
				if IsCode(clipErr, ErrResourceLimit) { kind = ErrResourceLimit }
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


// BuildPageTextDisplayList resolves Type 0 FontFile2 outlines for every traced
// glyph and emits vector-preserving glyph commands in page user space. The
// CTM and text matrix are baked into each outline exactly once. maxSegments
// bounds the aggregate number of outline commands for the page; zero selects
// a conservative default.
func (d *Document) BuildPageTextDisplayList(pageIndex int, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, maxSegments int) (*display.List, error) {
	return d.buildPageTextDisplayList(pageIndex, opts, expansion, maxSegments, geometry.Identity())
}

// BuildPageTextDisplayListForDisplay is the display-space counterpart. Glyph
// outlines remain in page user space and Command.Transform carries the
// checked page CropBox/Rotate/UserUnit transform.
func (d *Document) BuildPageTextDisplayListForDisplay(pageIndex int, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, maxSegments int) (*display.List, error) {
	page, err := d.Page(pageIndex)
	if err != nil { return nil, err }
	transform, err := page.UserToDisplayMatrixChecked()
	if err != nil { return nil, wrapError(ErrMalformedPDF, "display", "BuildPageTextDisplayListForDisplay", err) }
	return d.buildPageTextDisplayList(pageIndex, opts, expansion, maxSegments, transform)
}

func (d *Document) buildPageTextDisplayList(pageIndex int, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, maxSegments int, pageTransform geometry.Matrix) (*display.List, error) {
	if maxSegments < 0 { return nil, wrapError(ErrInvalidInput, "display", "BuildPageTextDisplayList", fmt.Errorf("maximum glyph segment count cannot be negative")) }
	if maxSegments == 0 { maxSegments = 1 << 20 }
	if !finiteMatrix(pageTransform) { return nil, wrapError(ErrInvalidInput, "display", "BuildPageTextDisplayList", fmt.Errorf("page transform must be finite")) }
	events, err := d.TracePageText(pageIndex, opts)
	if err != nil { return nil, err }
	list := &display.List{Commands: make([]display.Command, 0, len(events))}
	resources := make(map[string]*font.Type0FontResource)
	usedSegments := 0
	for eventIndex, event := range events {
		fill, stroke, paintErr := glyphPaintForRenderingMode(event.RenderingMode)
		if paintErr != nil {
			return nil, wrapError(ErrUnsupported, "display", "BuildPageTextDisplayList", fmt.Errorf("glyph event %d: %w", eventIndex, paintErr))
		}
		if event.RenderingMode == 3 {
			appendInvisibleTextCommand(list, event, pageTransform)
			continue
		}
		resource := resources[event.FontResource]
		if resource == nil {
			resource, err = d.PageType0Font(pageIndex, event.FontResource, opts.Font)
			if err != nil { return nil, wrapError(ErrMalformedPDF, "display", "BuildPageTextDisplayList", fmt.Errorf("glyph event %d font /%s: %w", eventIndex, event.FontResource, err)) }
			resources[event.FontResource] = resource
		}
		resolved, _, resolveErr := resource.ResolveTrueTypeGlyph(event.Glyph.Code, event.FontSize, font.TrueTypePathPoint{}, expansion)
		if resolveErr != nil { return nil, wrapError(ErrMalformedPDF, "display", "BuildPageTextDisplayList", fmt.Errorf("glyph event %d CID %d: %w", eventIndex, event.Glyph.CID, resolveErr)) }
		if resolved.Outline == nil || resolved.Outline.Path == nil { return nil, wrapError(ErrMalformedPDF, "display", "BuildPageTextDisplayList", fmt.Errorf("glyph event %d has no outline path", eventIndex)) }
		segments := resolved.Outline.Path.Segments
		if len(segments) > maxSegments-usedSegments { return nil, wrapError(ErrResourceLimit, "display", "BuildPageTextDisplayList", fmt.Errorf("glyph outlines exceed aggregate segment limit %d", maxSegments)) }
		usedSegments += len(segments)
		matrix := pageGlyphOutlineTransform(event)
		transformed, transformErr := resolved.Outline.Path.Transform(matrix)
		if transformErr != nil { return nil, wrapError(ErrMalformedPDF, "display", "BuildPageTextDisplayList", fmt.Errorf("glyph event %d transform: %w", eventIndex, transformErr)) }
		bounds, ok := transformed.Bounds()
		if !ok && len(transformed.Segments) != 0 { return nil, wrapError(ErrMalformedPDF, "display", "BuildPageTextDisplayList", fmt.Errorf("glyph event %d produced an invalid outline", eventIndex)) }
		if !ok { bounds = font.TrueTypePathBounds{MinX:event.DeviceGlyphOrigin.X, MinY:event.DeviceGlyphOrigin.Y, MaxX:event.DeviceGlyphOrigin.X, MaxY:event.DeviceGlyphOrigin.Y} }
		strokeWidth, dashPattern, dashPhase, strokeStateErr := pageGlyphStrokeStyle(event)
		if strokeStateErr != nil {
			return nil, wrapError(ErrMalformedPDF, "display", "BuildPageTextDisplayList", fmt.Errorf("glyph event %d stroke state: %w", eventIndex, strokeStateErr))
		}
		glyph := &display.Glyph{
			FontResource: event.FontResource, Code: append([]byte(nil), event.Glyph.Code...),
			CID: event.Glyph.CID, GID: event.Glyph.GID, Unicode: event.Glyph.Unicode, HasUnicode: event.Glyph.HasUnicode,
			FontSize: event.FontSize, WritingMode: event.WritingMode, RenderingMode: event.RenderingMode,
			Fill: fill, Stroke: stroke,
			StrokeWidth: strokeWidth, LineCap: event.LineCap, LineJoin: event.LineJoin,
			MiterLimit: event.MiterLimit, DashPattern: dashPattern, DashPhase: dashPhase,
			Segments: make([]display.GlyphSegment, len(transformed.Segments)),
		}
		for i, segment := range transformed.Segments {
			kind := display.GlyphSegmentKind(segment.Kind)
			glyph.Segments[i] = display.GlyphSegment{Kind: kind, Control: geometry.Point{X: segment.Control.X, Y: segment.Control.Y}, End: geometry.Point{X: segment.End.X, Y: segment.End.Y}}
		}
		list.Append(display.Command{Kind: display.KindText, Bounds: geometry.Rect{Min: geometry.Point{X: bounds.MinX, Y: bounds.MinY}, Max: geometry.Point{X: bounds.MaxX, Y: bounds.MaxY}}, Transform: pageTransform, Glyph: glyph})
	}
	return list, nil
}


// pageGlyphStrokeStyle maps the active PDF line state into the page-user-space
// coordinate system used by the transformed glyph outline.
func pageGlyphStrokeStyle(event TextGlyphEvent) (float64, []float64, float64, error) {
	scale := matrixMaxScale(event.CTM)
	if !finite(scale) || scale < 0 {
		return 0, nil, 0, fmt.Errorf("graphics CTM has an invalid stroke scale")
	}
	width := event.StrokeWidth * scale
	phase := event.DashPhase * scale
	if !finite(width) || !finite(phase) {
		return 0, nil, 0, fmt.Errorf("transformed stroke width or dash phase overflows")
	}
	dash := make([]float64, len(event.DashPattern))
	for i, value := range event.DashPattern {
		dash[i] = value * scale
		if !finite(dash[i]) {
			return 0, nil, 0, fmt.Errorf("transformed dash entry %d overflows", i)
		}
	}
	return width, dash, phase, nil
}

func appendInvisibleTextCommand(list *display.List, event TextGlyphEvent, pageTransform geometry.Matrix) {
	glyph := &display.Glyph{
		FontResource: event.FontResource, Code: append([]byte(nil), event.Glyph.Code...),
		CID: event.Glyph.CID, GID: event.Glyph.GID, Unicode: event.Glyph.Unicode, HasUnicode: event.Glyph.HasUnicode,
		FontSize: event.FontSize, WritingMode: event.WritingMode, RenderingMode: event.RenderingMode,
		Fill: false, Stroke: false,
	}
	origin := event.DeviceGlyphOrigin
	list.Append(display.Command{Kind: display.KindText, Bounds: geometry.Rect{Min: origin, Max: origin}, Transform: pageTransform, Glyph: glyph})
}

// glyphPaintForRenderingMode converts the four directly paintable PDF text
// modes. Modes 4-7 also modify the text clipping path, which the current
// DisplayList cannot represent and therefore must not silently discard.
func glyphPaintForRenderingMode(mode int) (fill, stroke bool, err error) {
	switch mode {
	case 0:
		return true, false, nil
	case 1:
		return false, true, nil
	case 2:
		return true, true, nil
	case 3:
		return false, false, nil
	case 4, 5, 6, 7:
		return false, false, fmt.Errorf("text rendering mode %d requires text clipping, which is not represented by the display list", mode)
	default:
		return false, false, fmt.Errorf("invalid text rendering mode %d", mode)
	}
}

// pageGlyphOutlineTransform maps font-size-scaled outline coordinates through
// horizontal text scaling, text matrix, and graphics CTM. Its translation is
// the already-computed device glyph origin (including vertical origin and rise).
func pageGlyphOutlineTransform(event TextGlyphEvent) font.TrueTypePathTransform {
	combined := event.CTM.Mul(event.TextMatrix)
	scale := event.HorizontalScale
	return font.TrueTypePathTransform{
		A: combined.A * scale, B: combined.B * scale,
		C: combined.C, D: combined.D,
		E: event.DeviceGlyphOrigin.X, F: event.DeviceGlyphOrigin.Y,
	}
}

