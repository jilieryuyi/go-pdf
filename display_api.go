package pdf

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/font"
)

// validateDisplayListFlattenOptions rejects invalid caller budgets before any
// page parsing or path tracing work is started.
func validateDisplayListFlattenOptions(tolerance float64, maxSegmentsPerPath int, op string) error {
	if math.IsNaN(tolerance) || math.IsInf(tolerance, 0) || tolerance <= 0 {
		return wrapError(ErrInvalidInput, "display", op, fmt.Errorf("flattening tolerance must be finite and positive"))
	}
	if maxSegmentsPerPath < 0 {
		return wrapError(ErrInvalidInput, "display", op, fmt.Errorf("maximum segment count cannot be negative"))
	}
	return nil
}

// BuildPageDisplayList builds path commands in PDF default user space.
// Command.Transform is identity; page rotation, CropBox, and UserUnit are not
// applied. Use BuildPageDisplayListForDisplay when a display-space transform
// should be attached to every command.
func (d *Document) BuildPageDisplayList(pageIndex int, opts ContentParseOptions, tolerance float64, maxSegmentsPerPath int) (*display.List, error) {
	if err := validateDisplayListFlattenOptions(tolerance, maxSegmentsPerPath, "BuildPageDisplayList"); err != nil {
		return nil, err
	}
	if d == nil {
		return nil, nilDocumentError("display", "BuildPageDisplayList")
	}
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
	if err := validateDisplayListFlattenOptions(tolerance, maxSegmentsPerPath, "BuildPageDisplayListForDisplay"); err != nil {
		return nil, err
	}
	if d == nil {
		return nil, nilDocumentError("display", "BuildPageDisplayListForDisplay")
	}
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
// saturatingSegmentCountAdd adds non-negative geometry counts without allowing
// integer overflow to turn an over-budget value into a smaller count.
func saturatingSegmentCountAdd(count, added int) int {
	maxInt := int(^uint(0) >> 1)
	if count < 0 || added < 0 || added > maxInt-count {
		return maxInt
	}
	return count + added
}

func contourSegmentCount(points []geometry.Point, closed bool) int {
	if len(points) < 2 {
		return 0
	}
	count := len(points) - 1
	if closed && points[len(points)-1] != points[0] {
		count++
	}
	return count
}

func flattenedSegmentCount(path FlattenedPath) int {
	count := 0
	for _, contour := range path.Contours {
		count = saturatingSegmentCountAdd(count, contourSegmentCount(contour.Points, contour.Closed))
	}
	return count
}

func finiteRect(rect geometry.Rect) bool {
	return finitePoint(rect.Min) && finitePoint(rect.Max) &&
		rect.Min.X <= rect.Max.X && rect.Min.Y <= rect.Max.Y
}

// initialDisplayStorageCapacity bounds speculative slice storage when an input
// collection can contain entries that do not produce retained output. Slices
// still grow normally when their actual output exceeds this initial hint.
func initialDisplayStorageCapacity(inputCount int) int {
	if inputCount <= 0 {
		return 0
	}
	if inputCount > 256 {
		return 256
	}
	return inputCount
}

func displayListFromPaths(paths []PathPaint, tolerance float64, maxSegmentsPerPath int) (*display.List, error) {
	return displayListFromPathsWithTransform(paths, tolerance, maxSegmentsPerPath, geometry.Identity())
}

func displayListFromPathsWithTransform(paths []PathPaint, tolerance float64, maxSegmentsPerPath int, transform geometry.Matrix) (*display.List, error) {
	return displayListFromPathsWithTransformContext(context.Background(), paths, tolerance, maxSegmentsPerPath, transform)
}

// copyGeometryPointsContext copies retained geometry in cancellable steps.
// A canceled copy never exposes its partially populated destination.
func copyGeometryPointsContext(ctx context.Context, points []geometry.Point) ([]geometry.Point, error) {
	if err := ctx.Err(); err != nil { return nil, err }
	copied := make([]geometry.Point, len(points))
	for i, point := range points {
		if err := ctx.Err(); err != nil { return nil, err }
		copied[i] = point
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return copied, nil
}
func displayListFromPathsWithTransformContext(ctx context.Context, paths []PathPaint, tolerance float64, maxSegmentsPerPath int, transform geometry.Matrix) (*display.List, error) {
	if ctx == nil { return nil, wrapError(ErrInvalidInput, "display", "BuildPageDisplayList", fmt.Errorf("nil context")) }
	if err := ctx.Err(); err != nil { return nil, err }
	// Keep this lower-level guard because callers inside the package can
	// bypass the public page builders and supply synthetic path collections.
	if err := validateDisplayListFlattenOptions(tolerance, maxSegmentsPerPath, "BuildPageDisplayList"); err != nil {
		return nil, err
	}
	if !finiteMatrix(transform) {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageDisplayList", fmt.Errorf("display transform must be finite"))
	}
	// Avoid eagerly duplicating an attacker-controlled path count in the
	// command backing array. Normal append growth still accommodates larger
	// legitimate display lists as commands are actually emitted.
	list := &display.List{Commands: make([]display.Command, 0, initialDisplayStorageCapacity(len(paths)))}
	segmentLimit := maxSegmentsPerPath
	if segmentLimit == 0 {
		segmentLimit = 1 << 16
	}
	if segmentLimit < 0 {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageDisplayList", fmt.Errorf("maximum segment count cannot be negative"))
	}
	for i,path:=range paths {
		if err := ctx.Err(); err != nil { return nil, err }
		// A path terminated by W n / W* n only establishes a clipping
		// region. It participates in subsequent clip snapshots, but has no
		// visible paint and therefore must not become a DisplayList command.
		// Do not infer clipping from absent paint flags alone: synthetic paths
		// and callers that leave both flags false still retain their geometry.
		if !path.Fill && !path.Stroke && path.Clip { continue }
		flattened,err:=path.FlattenContext(ctx,tolerance,segmentLimit)
		if err!=nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) { return nil, err }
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
			if err := ctx.Err(); err != nil { return nil, err }
			points, copyErr := copyGeometryPointsContext(ctx, contour.Points)
			if copyErr != nil { return nil, copyErr }
			if len(points)==0{continue}
			contours=append(contours,display.Contour{Points:points,Closed:contour.Closed})
			for _,point:=range points {
				if err := ctx.Err(); err != nil { return nil, err }
				if !finitePoint(point){return nil,wrapError(ErrMalformedPDF,"display","BuildPageDisplayList",fmt.Errorf("path %d contains a non-finite point",i))}
				if point.X<bounds.Min.X{bounds.Min.X=point.X};if point.Y<bounds.Min.Y{bounds.Min.Y=point.Y}
				if point.X>bounds.Max.X{bounds.Max.X=point.X};if point.Y>bounds.Max.Y{bounds.Max.Y=point.Y}
				hasPoint=true
			}
		}
		for _,segment:=range path.Segments {
			if err := ctx.Err(); err != nil { return nil, err }
			var points []geometry.Point
			switch segment.Kind {
			case PathMove,PathLine: points=[]geometry.Point{segment.Points[0]}
			case PathCurve: points=segment.Points[:]
			}
			for _,point:=range points {
				if err := ctx.Err(); err != nil { return nil, err }
				if !finitePoint(point){return nil,wrapError(ErrMalformedPDF,"display","BuildPageDisplayList",fmt.Errorf("path %d contains a non-finite control point",i))}
				if point.X<bounds.Min.X{bounds.Min.X=point.X};if point.Y<bounds.Min.Y{bounds.Min.Y=point.Y}
				if point.X>bounds.Max.X{bounds.Max.X=point.X};if point.Y>bounds.Max.Y{bounds.Max.Y=point.Y}
				hasPoint=true
			}
		}
		if !hasPoint {continue}
		activeClips:=make([]display.ClipRegion,0,len(path.ActiveClips))
		for clipIndex,region:=range path.ActiveClips {
			if err := ctx.Err(); err != nil { return nil, err }
			remainingSegments := segmentLimit - usedSegments
			clipLimit := remainingSegments
			if clipLimit == 0 {
				// Permit an empty clip when the budget is exactly exhausted;
				// any generated edge is rejected by the aggregate check below.
				clipLimit = 1
			}
			flatClip,clipErr:=(PathPaint{Segments:region.Segments,Fill:true}).FlattenContext(ctx,tolerance,clipLimit)
			if clipErr!=nil {
				if errors.Is(clipErr, context.Canceled) || errors.Is(clipErr, context.DeadlineExceeded) { return nil, clipErr }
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
				if err := ctx.Err(); err != nil { return nil, err }
				points, copyErr := copyGeometryPointsContext(ctx, contour.Points)
				if copyErr != nil { return nil, copyErr }
				for _,point:=range points{if err := ctx.Err(); err != nil { return nil, err }; if !finitePoint(point){return nil,wrapError(ErrMalformedPDF,"display","BuildPageDisplayList",fmt.Errorf("path %d active clip %d contains a non-finite point",i,clipIndex))}}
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
		dashPattern, dashErr := cloneFloat64Context(ctx, path.StrokeStyle.Dash)
		if dashErr != nil {
			return nil, dashErr
		}
		pathCopy:=&display.Path{Contours:contours,Stroke:path.Stroke,Fill:path.Fill,EvenOdd:path.EvenOdd,Clip:path.Clip,ClipEvenOdd:path.ClipEvenOdd,ActiveClips:activeClips,StrokeWidth:path.StrokeStyle.Width,LineCap:path.StrokeStyle.Cap,LineJoin:path.StrokeStyle.Join,MiterLimit:path.StrokeStyle.MiterLimit,DashPattern:dashPattern,DashPhase:path.StrokeStyle.DashPhase}
		list.Append(display.Command{Kind:display.KindPath,Bounds:bounds,Transform:transform,Path:pathCopy,ContentOffset:path.Offset})
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return list,nil
}


// textGlyphEventDashEntryCount counts dash values retained by traced text events.
func textGlyphEventDashEntryCount(events []TextGlyphEvent) int {
	total := 0
	for i := range events {
		total = saturatingSegmentCountAdd(total, len(events[i].DashPattern))
	}
	return total
}

// reserveTextGlyphEventDashEntries charges traced event snapshots before
// buildTextDisplayList creates the independently owned Glyph.DashPattern copies.
func reserveTextGlyphEventDashEntries(events []TextGlyphEvent, ledger *pathClipGeometryLedger, operation string) (int, error) {
	entries := textGlyphEventDashEntryCount(events)
	if ledger != nil && !ledger.reserveDashEntries(entries) {
		return 0, wrapError(ErrResourceLimit, "display", operation, fmt.Errorf("text event dash entries exceed shared budget %d", pathClipTrackerDashEntryBudget))
	}
	return entries, nil
}

// reserveTextGlyphDashEntries charges the independently owned transformed
// DashPattern copy that will be retained by one emitted glyph command.
func reserveTextGlyphDashEntries(ledger *pathClipGeometryLedger, entries int, operation string) error {
	if entries < 0 {
		return wrapError(ErrInvalidInput, "display", operation, fmt.Errorf("glyph dash entry count cannot be negative"))
	}
	if ledger != nil && !ledger.reserveDashEntries(entries) {
		return wrapError(ErrResourceLimit, "display", operation, fmt.Errorf("glyph dash patterns exceed shared entry budget %d", pathClipTrackerDashEntryBudget))
	}
	return nil
}

// displayListGlyphDashEntryCount counts dash values retained by emitted glyphs.
func displayListGlyphDashEntryCount(list *display.List) int {
	if list == nil {
		return 0
	}
	total := 0
	for i := range list.Commands {
		if list.Commands[i].Glyph != nil {
			total = saturatingSegmentCountAdd(total, len(list.Commands[i].Glyph.DashPattern))
		}
	}
	return total
}

// reserveDisplayListDashEntries charges the retained Dash Pattern copies in
// a completed component list to the caller's shared combined-list ledger.
func reserveDisplayListDashEntries(list *display.List, ledger *pathClipGeometryLedger, operation string) error {
	if ledger == nil {
		return nil
	}
	entries := displayListDashEntryCount(list)
	if !ledger.reserveDashEntries(entries) {
		return wrapError(ErrResourceLimit, "display", operation, fmt.Errorf("retained DisplayList dash entries exceed shared budget %d", pathClipTrackerDashEntryBudget))
	}
	return nil
}

// displayListDashEntryCount counts dash values retained by path and glyph commands.
// Saturation keeps the result safe for resource-budget comparisons.
func displayListDashEntryCount(list *display.List) int {
	if list == nil {
		return 0
	}
	total := 0
	for i := range list.Commands {
		if list.Commands[i].Path != nil {
			total = saturatingSegmentCountAdd(total, len(list.Commands[i].Path.DashPattern))
		}
		if list.Commands[i].Glyph != nil {
			total = saturatingSegmentCountAdd(total, len(list.Commands[i].Glyph.DashPattern))
		}
	}
	return total
}

// BuildPageCombinedDisplayList combines page-level vector paths, Type 0 text,
// Image XObjects, and recursively expanded Form paths and images. Form commands
// retain hierarchical source-offset paint keys so parent and nested Form
// content interleave in source order. Form-local text is expanded recursively with inherited Form BBox and path clips.
func (d *Document) BuildPageCombinedDisplayList(pageIndex int, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, tolerance float64, maxSegments int) (*display.List, error) {
	return d.buildPageCombinedDisplayListWithImageBudget(pageIndex, opts, expansion, tolerance, maxSegments, DefaultMaxTotalImagePixelBytes)
}

func (d *Document) buildPageCombinedDisplayListWithImageBudget(pageIndex int, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, tolerance float64, maxSegments int, imageBudget int64) (*display.List, error) {
	if err := validateDisplayListFlattenOptions(tolerance, maxSegments, "BuildPageCombinedDisplayList"); err != nil {
		return nil, err
	}
	if d == nil {
		return nil, nilDocumentError("display", "BuildPageCombinedDisplayList")
	}
	segmentBudget := effectiveCombinedDisplayListSegmentBudget(maxSegments)
	pagePaths, err := d.TracePagePaths(pageIndex, opts.Content)
	if err != nil { return nil, err }
	// The page PathPaint arrays remain live for clip-state replay while their
	// DisplayList copies are retained. Reserve both generations before Forms
	// are traversed so page and Form paths share one peak-live dash ceiling.
	dashLedger := &pathClipGeometryLedger{}
	pagePaintDashEntries := pathPaintDashEntryCount(pagePaths)
	if !dashLedger.reserveDashEntries(pagePaintDashEntries) {
		return nil, wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList", fmt.Errorf("page path dash entries exceed shared budget %d", pathClipTrackerDashEntryBudget))
	}
	paths, _, err := displayListFromPathsWithinGeometryBudgetWithTransformAndOperationAndPaintFilter(pagePaths, tolerance, segmentBudget, segmentBudget, geometry.Identity(), dashLedger, "BuildPageCombinedDisplayList", false)
	if err != nil { return nil, err }
	remaining, err := remainingCombinedDisplayListSegmentBudget(segmentBudget, paths)
	if err != nil { return nil, wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList", err) }
	text, err := d.buildPageTextDisplayListWithDashLedger(pageIndex, opts, expansion, combinedDisplayListBudgetArgument(remaining), geometry.Identity(), dashLedger)
	if err != nil { return nil, err }
	remaining, err = remainingCombinedDisplayListSegmentBudget(segmentBudget, paths, text)
	if err != nil { return nil, wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList", err) }
	images, err := d.BuildPageImageDisplayList(pageIndex, opts.Content, ImageXObjectOptions{MaxTotalPixelBytes: imageBudget})
	if err != nil { return nil, err }
	remaining, err = remainingCombinedDisplayListSegmentBudget(segmentBudget, paths, text, images)
	if err != nil { return nil, wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList", err) }
	forms, err := d.buildPageFormPathDisplayListContextWithInitialDashEntries(context.Background(), pageIndex, opts.Content, tolerance, combinedDisplayListBudgetArgument(remaining), 32, 10000, false, dashLedger.usedDashEntries)
	if err != nil { return nil, err }
	remaining, err = remainingCombinedDisplayListSegmentBudget(segmentBudget, paths, text, images, forms)
	if err != nil { return nil, wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList", err) }
	if err := reserveDisplayListDashEntries(forms, dashLedger, "BuildPageCombinedDisplayList"); err != nil {
		return nil, err
	}
	combinedPathDashEntries := dashLedger.usedDashEntries
	remainingImageBudget := imageBudget - displayListImagePixelBytes(images)
	if remainingImageBudget <= 0 {
		// Every supported RGBA image needs at least four bytes. One byte keeps
		// zero distinct from the option's "use default" value; any image then
		// fails before pixel allocation.
		remainingImageBudget = 1
	}
	remaining, err = remainingCombinedDisplayListSegmentBudget(segmentBudget, paths, text, images, forms)
	if err != nil {
		return nil, wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList", err)
	}
	formImages, err := d.buildPageFormImageDisplayListContextWithBudgets(context.Background(), pageIndex, opts.Content, ImageXObjectOptions{MaxTotalPixelBytes: remainingImageBudget}, 32, 10000, combinedPathDashEntries, combinedDisplayListBudgetArgument(remaining))
	if err != nil { return nil, err }
	remaining, err = remainingCombinedDisplayListSegmentBudget(segmentBudget, paths, text, images, forms, formImages)
	if err != nil { return nil, wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList", err) }
	formText, err := d.buildPageFormTextDisplayListContextWithDashLedger(context.Background(), pageIndex, opts, expansion, combinedDisplayListBudgetArgument(remaining), geometry.Identity(), 32, 10000, dashLedger)
	if err != nil { return nil, err }
	operations, err := d.ParsePageContents(pageIndex, opts.Content)
	if err != nil { return nil, err }
	merged := mergePageDisplayLists(paths, forms, text, images, formImages, formText)
	remaining, err = remainingCombinedDisplayListSegmentBudget(segmentBudget, paths, text, images, forms, formImages, formText)
	if err != nil {
		return nil, wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList", err)
	}
	if err := applyCombinedClipState(merged.Commands, operations, pagePaths, opts.Content.MaxGraphicsStateDepth, combinedDisplayListBudgetArgument(remaining)); err != nil { return nil, err }
	if err := validateCombinedDisplayListSegmentBudget(merged, segmentBudget); err != nil { return nil, err }
	return merged, nil
}

// BuildPageCombinedDisplayListForDisplay is the display-space counterpart of
// BuildPageCombinedDisplayList.
func (d *Document) BuildPageCombinedDisplayListForDisplay(pageIndex int, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, tolerance float64, maxSegments int) (*display.List, error) {
	return d.buildPageCombinedDisplayListForDisplayWithImageBudget(pageIndex, opts, expansion, tolerance, maxSegments, DefaultMaxTotalImagePixelBytes)
}

func (d *Document) buildPageCombinedDisplayListForDisplayWithImageBudget(pageIndex int, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, tolerance float64, maxSegments int, imageBudget int64) (*display.List, error) {
	if err := validateDisplayListFlattenOptions(tolerance, maxSegments, "BuildPageCombinedDisplayListForDisplay"); err != nil {
		return nil, err
	}
	if d == nil {
		return nil, nilDocumentError("display", "BuildPageCombinedDisplayListForDisplay")
	}
	segmentBudget := effectiveCombinedDisplayListSegmentBudget(maxSegments)
	pagePaths, err := d.TracePagePaths(pageIndex, opts.Content)
	if err != nil { return nil, err }
	// Keep the source PathPaint dash slices and transformed DisplayList copies
	// in the same peak budget while recursively expanding Form paths.
	dashLedger := &pathClipGeometryLedger{}
	pagePaintDashEntries := pathPaintDashEntryCount(pagePaths)
	if !dashLedger.reserveDashEntries(pagePaintDashEntries) {
		return nil, wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayListForDisplay", fmt.Errorf("page path dash entries exceed shared budget %d", pathClipTrackerDashEntryBudget))
	}
	page, err := d.Page(pageIndex)
	if err != nil { return nil, err }
	pageTransformForPaths, err := page.UserToDisplayMatrixChecked()
	if err != nil { return nil, wrapError(ErrMalformedPDF, "display", "BuildPageCombinedDisplayListForDisplay", err) }
	paths, _, err := displayListFromPathsWithinGeometryBudgetWithTransformAndOperationAndPaintFilter(pagePaths, tolerance, segmentBudget, segmentBudget, pageTransformForPaths, dashLedger, "BuildPageCombinedDisplayListForDisplay", false)
	if err != nil { return nil, err }
	remaining, err := remainingCombinedDisplayListSegmentBudget(segmentBudget, paths)
	if err != nil { return nil, wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayListForDisplay", err) }
	text, err := d.buildPageTextDisplayListWithDashLedger(pageIndex, opts, expansion, combinedDisplayListBudgetArgument(remaining), pageTransformForPaths, dashLedger)
	if err != nil { return nil, err }
	remaining, err = remainingCombinedDisplayListSegmentBudget(segmentBudget, paths, text)
	if err != nil { return nil, wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayListForDisplay", err) }
	images, err := d.BuildPageImageDisplayListForDisplay(pageIndex, opts.Content, ImageXObjectOptions{MaxTotalPixelBytes: imageBudget})
	if err != nil { return nil, err }
	remaining, err = remainingCombinedDisplayListSegmentBudget(segmentBudget, paths, text, images)
	if err != nil { return nil, wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayListForDisplay", err) }
	forms, err := d.buildPageFormPathDisplayListContextWithInitialDashEntries(context.Background(), pageIndex, opts.Content, tolerance, combinedDisplayListBudgetArgument(remaining), 32, 10000, false, dashLedger.usedDashEntries)
	if err != nil { return nil, err }
	remaining, err = remainingCombinedDisplayListSegmentBudget(segmentBudget, paths, text, images, forms)
	if err != nil { return nil, wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayListForDisplay", err) }
	if err := reserveDisplayListDashEntries(forms, dashLedger, "BuildPageCombinedDisplayListForDisplay"); err != nil {
		return nil, err
	}
	combinedPathDashEntries := dashLedger.usedDashEntries
	for i := range forms.Commands {
		forms.Commands[i].Transform = pageTransformForPaths
	}
	remainingImageBudget := imageBudget - displayListImagePixelBytes(images)
	if remainingImageBudget <= 0 {
		remainingImageBudget = 1
	}
	remaining, err = remainingCombinedDisplayListSegmentBudget(segmentBudget, paths, text, images, forms)
	if err != nil {
		return nil, wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayListForDisplay", err)
	}
	formImages, err := d.buildPageFormImageDisplayListForDisplayContextWithBudgets(context.Background(), pageIndex, opts.Content, ImageXObjectOptions{MaxTotalPixelBytes: remainingImageBudget}, 32, 10000, combinedPathDashEntries, combinedDisplayListBudgetArgument(remaining))
	if err != nil { return nil, err }
	remaining, err = remainingCombinedDisplayListSegmentBudget(segmentBudget, paths, text, images, forms, formImages)
	if err != nil { return nil, wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayListForDisplay", err) }
	formText, err := d.buildPageFormTextDisplayListContextWithDashLedger(context.Background(), pageIndex, opts, expansion, combinedDisplayListBudgetArgument(remaining), pageTransformForPaths, 32, 10000, dashLedger)
	if err != nil { return nil, err }
	operations, err := d.ParsePageContents(pageIndex, opts.Content)
	if err != nil { return nil, err }
	merged := mergePageDisplayLists(paths, forms, text, images, formImages, formText)
	remaining, err = remainingCombinedDisplayListSegmentBudget(segmentBudget, paths, text, images, forms, formImages, formText)
	if err != nil {
		return nil, wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayListForDisplay", err)
	}
	if err := applyCombinedClipState(merged.Commands, operations, pagePaths, opts.Content.MaxGraphicsStateDepth, combinedDisplayListBudgetArgument(remaining)); err != nil { return nil, err }
	if err := validateCombinedDisplayListSegmentBudget(merged, segmentBudget); err != nil { return nil, err }
	return merged, nil
}

// displayListImagePixelBytes returns the retained RGBA payload size in a list.
// Saturation makes the result safe even if a future backend changes dimensions.
func displayListImagePixelBytes(list *display.List) int64 {
	if list == nil { return 0 }
	const maxInt64 = int64(^uint64(0) >> 1)
	var total int64
	for _, command := range list.Commands {
		if command.Kind != display.KindImage || command.Image == nil { continue }
		width, height := int64(command.Image.Width()), int64(command.Image.Height())
		if width <= 0 || height <= 0 || width > maxInt64/4/height { return maxInt64 }
		bytes := width * height * 4
		if total > maxInt64-bytes { return maxInt64 }
		total += bytes
	}
	return total
}

// effectiveCombinedDisplayListSegmentBudget resolves the combined-list default once
// so every component builder enforces the same aggregate ceiling before allocation.
func effectiveCombinedDisplayListSegmentBudget(requested int) int {
	if requested == 0 {
		return 1 << 16
	}
	return requested
}

// remainingCombinedDisplayListSegmentBudget subtracts every retained geometry
// segment in a component DisplayList from the combined-list allowance. This
// lets later component builders receive only the budget that is still free.
func remainingCombinedDisplayListSegmentBudget(limit int, lists ...*display.List) (int, error) {
	if limit < 0 {
		return 0, fmt.Errorf("combined geometry limit cannot be negative")
	}
	used := 0
	for _, list := range lists {
		count, err := displayListRetainedGeometrySegmentCount(list)
		if err != nil {
			return 0, err
		}
		if count > limit-used {
			return 0, fmt.Errorf("retained component geometry exceeds combined segment limit %d", limit)
		}
		used += count
	}
	return limit - used, nil
}

// combinedDisplayListBudgetArgument preserves empty-list behavior when a
// component API interprets zero as its standalone default. The caller must
// verify the returned list against the exact remaining budget immediately.
func combinedDisplayListBudgetArgument(remaining int) int {
	if remaining == 0 {
		return 1
	}
	return remaining
}

// formBBoxSnapshotBudgetFits checks whether all command-owned BBox copies
// fit alongside geometry already retained by a Form text DisplayList.
func formBBoxSnapshotBudgetFits(used, bboxSegments, copies, limit int) bool {
	if used < 0 || bboxSegments < 0 || copies < 0 || limit < 0 || used > limit {
		return false
	}
	if copies == 0 {
		return true
	}
	return bboxSegments <= (limit-used)/copies
}

// displayListRetainedGeometrySegmentCount counts every geometry segment
// owned by a DisplayList, rejecting negative or overflowing accounting values.
func displayListRetainedGeometrySegmentCount(list *display.List) (int, error) {
	if list == nil {
		return 0, nil
	}
	maxInt := int(^uint(0) >> 1)
	used := 0
	add := func(count int) error {
		if count < 0 || count > maxInt-used {
			return fmt.Errorf("retained geometry segment count overflows int")
		}
		used += count
		return nil
	}
	addClips := func(clips []display.ClipRegion) error {
		for _, clip := range clips {
			if err := add(displayContourSegmentCount(clip.Contours)); err != nil {
				return err
			}
		}
		return nil
	}
	for i, command := range list.Commands {
		switch command.Kind {
		case display.KindPath:
			if command.Path != nil {
				if err := add(displayContourSegmentCount(command.Path.Contours)); err != nil { return 0, fmt.Errorf("command %d path: %w", i, err) }
				if err := addClips(command.Path.ActiveClips); err != nil { return 0, fmt.Errorf("command %d clips: %w", i, err) }
			}
		case display.KindText:
			if command.Glyph != nil {
				if err := add(len(command.Glyph.Segments)); err != nil { return 0, fmt.Errorf("command %d glyph: %w", i, err) }
				if err := addClips(command.Glyph.ActiveClips); err != nil { return 0, fmt.Errorf("command %d clips: %w", i, err) }
			}
		case display.KindImage:
			if err := addClips(command.ActiveClips); err != nil { return 0, fmt.Errorf("command %d clips: %w", i, err) }
		}
	}
	return used, nil
}

// validateCombinedDisplayListSegmentBudget bounds the aggregate geometry retained
// by a combined page list. Individual path, text, and Form builders each enforce
// their own limits; without this final check their independent budgets could
// multiply when the lists are merged.
func validateCombinedDisplayListSegmentBudget(list *display.List, maxSegments int) error {
	if maxSegments < 0 {
		return wrapError(ErrInvalidInput, "display", "BuildPageCombinedDisplayList", fmt.Errorf("maximum segment count cannot be negative"))
	}
	if maxSegments == 0 {
		maxSegments = 1 << 16
	}
	used := 0
	add := func(count int) bool {
		if count < 0 || count > maxSegments-used {
			return false
		}
		used += count
		return true
	}
	addClips := func(clips []display.ClipRegion) bool {
		for _, clip := range clips {
			if !add(displayContourSegmentCount(clip.Contours)) {
				return false
			}
		}
		return true
	}
	if list == nil {
		return nil
	}
	for i, command := range list.Commands {
		switch command.Kind {
		case display.KindPath:
			if command.Path != nil {
				if !add(displayContourSegmentCount(command.Path.Contours)) ||
					!addClips(command.Path.ActiveClips) {
					return wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList",
						fmt.Errorf("combined command %d exceeds aggregate segment limit %d", i, maxSegments))
				}
			}
		case display.KindText:
			if command.Glyph != nil {
				if !add(len(command.Glyph.Segments)) || !addClips(command.Glyph.ActiveClips) {
					return wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList",
						fmt.Errorf("combined command %d exceeds aggregate segment limit %d", i, maxSegments))
				}
			}
		case display.KindImage:
			if !addClips(command.ActiveClips) {
				return wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList",
					fmt.Errorf("combined command %d exceeds aggregate segment limit %d", i, maxSegments))
			}
		}
	}
	return nil
}

// clipSegmentBudgetFits checks the combined live geometry charge without
// adding counters until the subtraction-based bounds prove the sum is safe.
// The helper performs subtraction-based bounds checks for retained snapshot
// charges. Active source geometry is accounted independently.
func clipSegmentBudgetFits(active, retained, added, limit int) bool {
	if active < 0 || retained < 0 || added < 0 || limit < 0 || active > limit {
		return false
	}
	if retained > limit-active {
		return false
	}
	return added <= limit-active-retained
}

// applyCombinedClipState and all emitted clip commands over the
// merged operator stream. This gives text glyphs the same active path clips
// as ordinary paths and preserves text-clip lifetime across graphics restores.
func applyCombinedClipState(commands []display.Command, operations []ContentOperation, pagePaths []PathPaint, maxDepth, maxSegments int) error {
	if maxDepth == 0 { maxDepth = 256 }
	if maxDepth < 0 {
		return wrapError(ErrInvalidInput, "display", "BuildPageCombinedDisplayList", fmt.Errorf("graphics-state depth cannot be negative"))
	}
	active := make([]display.ClipRegion, 0)
	activeClipSegments := 0
	stack := make([][]display.ClipRegion, 0)
	stackClipSegments := make([]int, 0)
	// Clipping geometry is copied into each command snapshot and each q-stack
	// entry. Bound those retained copies while replaying, before they can grow
	// quadratically and before the final DisplayList validation runs.
	clipSegmentLimit := maxSegments
	if clipSegmentLimit == 0 {
		clipSegmentLimit = 1 << 16
	}
	retainedClipSegments := 0
	reserveSnapshot := func(regions []display.ClipRegion) error {
		count := displayClipRegionsSegmentCount(regions)
		if !clipSegmentBudgetFits(activeClipSegments, retainedClipSegments, count, clipSegmentLimit) {
			return wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList",
				fmt.Errorf("retained clipping snapshots exceed segment limit %d", clipSegmentLimit))
		}
		retainedClipSegments += count
		return nil
	}
	if clipSegmentLimit < 0 {
		return wrapError(ErrInvalidInput, "display", "BuildPageCombinedDisplayList", fmt.Errorf("maximum segment count cannot be negative"))
	}
	appendActiveClip := func(region display.ClipRegion) error {
		count := displayClipRegionsSegmentCount([]display.ClipRegion{region})
		if !clipSegmentBudgetFits(activeClipSegments, retainedClipSegments, count, clipSegmentLimit) {
			return wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList",
				fmt.Errorf("active clipping geometry exceeds segment limit %d", clipSegmentLimit))
		}
		region.Contours = cloneDisplayContours(region.Contours)
		active = append(active, region)
		activeClipSegments += count
		return nil
	}
	opIndex := 0
	pathIndex := 0
	for commandIndex := range commands {
		command := &commands[commandIndex]
		for opIndex < len(operations) && operations[opIndex].Offset <= command.ContentOffset {
			op := operations[opIndex]
			// Apply earlier clip events before saving/restoring graphics state;
			// otherwise a clip created inside q/Q could escape the restore.
			for pathIndex < len(pagePaths) && pagePaths[pathIndex].Offset < op.Offset {
				path := pagePaths[pathIndex]
				if path.Clip {
					contours, err := pathSegmentsToDisplayContours(path.Segments, clipSegmentLimit)
					if err != nil { return wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList", fmt.Errorf("page clip at byte %d: %w", path.Offset, err)) }
					if err := appendActiveClip(display.ClipRegion{Contours: contours, EvenOdd: path.ClipEvenOdd}); err != nil { return err }
				}
				pathIndex++
			}
			switch op.Name {
			case "q":
				if len(stack) >= maxDepth {
					return wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList", fmt.Errorf("graphics-state stack exceeds limit %d", maxDepth))
				}
				if err := reserveSnapshot(active); err != nil { return err }
				stack = append(stack, cloneDisplayClipRegions(active))
				stackClipSegments = append(stackClipSegments, activeClipSegments)
			case "Q":
				if len(stack) == 0 {
					return wrapError(ErrMalformedPDF, "display", "BuildPageCombinedDisplayList", fmt.Errorf("graphics-state stack underflow at byte %d", op.Offset))
				}
				last := len(stack) - 1
				active = stack[last]
				activeClipSegments = stackClipSegments[last]
				// The saved snapshot is no longer retained after Q restores it.
				// Release its budget charge and clear the backing-array slot so
				// the deep-copied contours can be reclaimed by the garbage collector.
				retainedClipSegments -= stackClipSegments[last]
				stack[last] = nil
				stackClipSegments[last] = 0
				stack = stack[:last]
				stackClipSegments = stackClipSegments[:last]
			}
			opIndex++
		}
		// Consume clip events strictly before this command. Events at the
		// same source offset take effect after the command, matching PDF path
		// clipping semantics (the path being clipped is not clipped by itself).
		for pathIndex < len(pagePaths) && pagePaths[pathIndex].Offset < command.ContentOffset {
			path := pagePaths[pathIndex]
			if path.Clip {
				contours, err := pathSegmentsToDisplayContours(path.Segments, clipSegmentLimit)
				if err != nil { return wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList", fmt.Errorf("page clip at byte %d: %w", path.Offset, err)) }
				if err := appendActiveClip(display.ClipRegion{Contours: contours, EvenOdd: path.ClipEvenOdd}); err != nil { return err }
			}
			pathIndex++
		}
		pageClipTraceAtCommand := false
		for i := pathIndex; i < len(pagePaths) && pagePaths[i].Offset == command.ContentOffset; i++ {
			if pagePaths[i].Clip { pageClipTraceAtCommand = true; break }
		}
		switch command.Kind {
		case display.KindText:
			if command.Glyph != nil {
				var inheritedClips []display.ClipRegion
				if command.PreserveActiveClips {
					inheritedClips = command.Glyph.ActiveClips
				}
				if err := reserveSnapshot(active); err != nil { return err }
				if err := reserveSnapshot(inheritedClips); err != nil { return err }
				command.Glyph.ActiveClips = append(cloneDisplayClipRegions(active), cloneDisplayClipRegions(inheritedClips)...)
			}
		case display.KindPath:
			if command.Path != nil {
				// Form commands arrive with their own BBox and Form-local
				// clipping stack already captured. Preserve it while adding
				// the page-level clipping intersection.
				var inheritedClips []display.ClipRegion
				if command.PreserveActiveClips {
					inheritedClips = command.Path.ActiveClips
				}
				if err := reserveSnapshot(active); err != nil { return err }
				if err := reserveSnapshot(inheritedClips); err != nil { return err }
				command.Path.ActiveClips = append(cloneDisplayClipRegions(active), cloneDisplayClipRegions(inheritedClips)...)
				// A path's clipping operator takes effect after the path has
				// been painted. Page traces normally carry the same clip-only
				// path separately; when that event is present at this exact
				// offset, do not push the same region a second time.
				if command.Path.Clip && !pageClipTraceAtCommand {
					if err := appendActiveClip(display.ClipRegion{
						Contours: command.Path.Contours,
						EvenOdd: command.Path.ClipEvenOdd,
					}); err != nil { return err }
				}
			}
		case display.KindImage:
			// Form image commands carry their enclosing Form /BBox clips
			// before page-level clipping is replayed. Preserve that stack
			// and prepend the page clips, just as for Form path commands.
			var inheritedClips []display.ClipRegion
			if command.PreserveActiveClips {
				inheritedClips = command.ActiveClips
			}
			if err := reserveSnapshot(active); err != nil { return err }
			if err := reserveSnapshot(inheritedClips); err != nil { return err }
			command.ActiveClips = append(cloneDisplayClipRegions(active), cloneDisplayClipRegions(inheritedClips)...)
		}
		// A trace event at this command's offset is committed only after the
		// command has captured its pre-clip state.
		for pathIndex < len(pagePaths) && pagePaths[pathIndex].Offset <= command.ContentOffset {
			path := pagePaths[pathIndex]
			if path.Clip {
				contours, err := pathSegmentsToDisplayContours(path.Segments, clipSegmentLimit)
				if err != nil { return wrapError(ErrResourceLimit, "display", "BuildPageCombinedDisplayList", fmt.Errorf("page clip at byte %d: %w", path.Offset, err)) }
				if err := appendActiveClip(display.ClipRegion{Contours: contours, EvenOdd: path.ClipEvenOdd}); err != nil { return err }
			}
			pathIndex++
		}
	}
	return nil
}


func pathSegmentsToDisplayContours(segments []PathSegment, maxSegments int) ([]display.Contour, error) {
	flattened, err := (PathPaint{Segments: segments, Fill: true}).Flatten(0.1, maxSegments)
	if err != nil {
		return nil, err
	}
	contours := make([]display.Contour, 0, len(flattened.Contours))
	for _, contour := range flattened.Contours {
		contours = append(contours, display.Contour{
			Points: append([]geometry.Point(nil), contour.Points...),
			Closed: true,
		})
	}
	return contours, nil
}

// displayClipRegionsSegmentCount returns the aggregate flattened edge count
// retained by a clip stack. Saturation prevents integer wraparound from
// turning malformed geometry accounting into a smaller budget charge.
func displayClipRegionsSegmentCount(regions []display.ClipRegion) int {
	count := 0
	for _, region := range regions {
		for _, contour := range region.Contours {
			count = saturatingSegmentCountAdd(count, contourSegmentCount(contour.Points, contour.Closed))
		}
	}
	return count
}

func cloneDisplayClipRegions(regions []display.ClipRegion) []display.ClipRegion {
	out := make([]display.ClipRegion, len(regions))
	for i, region := range regions {
		out[i] = display.ClipRegion{Contours: cloneDisplayContours(region.Contours), EvenOdd: region.EvenOdd}
	}
	return out
}

func cloneDisplayContours(contours []display.Contour) []display.Contour {
	out := make([]display.Contour, len(contours))
	for i, contour := range contours {
		out[i] = display.Contour{Points: append([]geometry.Point(nil), contour.Points...), Closed: contour.Closed}
	}
	return out
}

func mergePageDisplayLists(lists ...*display.List) *display.List {
	merged := &display.List{}
	for _, list := range lists {
		if list != nil { merged.Commands = append(merged.Commands, list.Commands...) }
	}
	sort.SliceStable(merged.Commands, func(i, j int) bool {
		return lessPaintOrder(merged.Commands[i], merged.Commands[j])
	})
	return merged
}

// appendPaintOrder extends a hierarchical source-offset key without sharing
// the caller's backing array with sibling traversal branches.
func appendPaintOrder(prefix []int, offset int) []int {
	order := make([]int, len(prefix)+1)
	copy(order, prefix)
	order[len(prefix)] = offset
	return order
}

func lessPaintOrder(a, b display.Command) bool {
	left, right := a.PaintOrder, b.PaintOrder
	if len(left) == 0 { left = []int{a.ContentOffset} }
	if len(right) == 0 { right = []int{b.ContentOffset} }
	for i := 0; i < len(left) && i < len(right); i++ {
		if left[i] != right[i] { return left[i] < right[i] }
	}
	return len(left) < len(right)
}

// BuildPageTextDisplayList resolves Type 0 FontFile2 outlines for every traced
// glyph and emits vector-preserving glyph commands in page user space. The
// CTM and text matrix are baked into each outline exactly once. maxSegments
// bounds the aggregate number of outline commands for the page; zero selects
// a conservative default.
func (d *Document) BuildPageTextDisplayList(pageIndex int, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, maxSegments int) (*display.List, error) {
	if d == nil {
		return nil, nilDocumentError("display", "BuildPageTextDisplayList")
	}
	return d.buildPageTextDisplayList(pageIndex, opts, expansion, maxSegments, geometry.Identity())
}

// BuildPageTextDisplayListForDisplay is the display-space counterpart. Glyph
// outlines remain in page user space and Command.Transform carries the
// checked page CropBox/Rotate/UserUnit transform.
func (d *Document) BuildPageTextDisplayListForDisplay(pageIndex int, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, maxSegments int) (*display.List, error) {
	if d == nil {
		return nil, nilDocumentError("display", "BuildPageTextDisplayListForDisplay")
	}
	page, err := d.Page(pageIndex)
	if err != nil { return nil, err }
	transform, err := page.UserToDisplayMatrixChecked()
	if err != nil { return nil, wrapError(ErrMalformedPDF, "display", "BuildPageTextDisplayListForDisplay", err) }
	return d.buildPageTextDisplayList(pageIndex, opts, expansion, maxSegments, transform)
}

func (d *Document) buildPageTextDisplayList(pageIndex int, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, maxSegments int, pageTransform geometry.Matrix) (*display.List, error) {
	return d.buildPageTextDisplayListWithDashLedger(pageIndex, opts, expansion, maxSegments, pageTransform, nil)
}

func (d *Document) buildPageTextDisplayListWithDashLedger(pageIndex int, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, maxSegments int, pageTransform geometry.Matrix, ledger *pathClipGeometryLedger) (*display.List, error) {
	events, err := d.TracePageText(pageIndex, opts)
	if err != nil { return nil, err }
	sourceDashEntries, err := reserveTextGlyphEventDashEntries(events, ledger, "BuildPageTextDisplayList")
	if err != nil {
		return nil, err
	}
	if ledger != nil {
		defer ledger.releaseDashEntries(sourceDashEntries)
	}
	operations, err := d.ParsePageContents(pageIndex, opts.Content)
	if err != nil { return nil, err }
	return d.buildTextDisplayList(events, opts, expansion, maxSegments, pageTransform, operations,
		func(name string) (*font.Type0FontResource, error) { return d.PageType0Font(pageIndex, name, opts.Font) },
		func(name string) (*font.SimpleFontResource, error) { return d.PageSimpleFont(pageIndex, name, opts.SimpleFont) }, ledger)
}

func (d *Document) buildTextDisplayList(events []TextGlyphEvent, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, maxSegments int, pageTransform geometry.Matrix, operations []ContentOperation,
	type0Font func(string) (*font.Type0FontResource, error), simpleFont func(string) (*font.SimpleFontResource, error), ledger *pathClipGeometryLedger) (*display.List, error) {
	if maxSegments < 0 { return nil, wrapError(ErrInvalidInput, "display", "BuildTextDisplayList", fmt.Errorf("maximum glyph segment count cannot be negative")) }
	if maxSegments == 0 { maxSegments = 1 << 20 }
	if !finiteMatrix(pageTransform) { return nil, wrapError(ErrInvalidInput, "display", "BuildTextDisplayList", fmt.Errorf("page transform must be finite")) }
	list := &display.List{Commands: make([]display.Command, 0, len(events))}
	resources := make(map[string]*font.Type0FontResource)
	simpleResources := make(map[string]*font.SimpleFontResource)
	usedSegments := 0
	usedClipSegments := 0
	retainedDashEntries := 0
	completed := false
	defer func() {
		if !completed && ledger != nil {
			ledger.releaseDashEntries(retainedDashEntries)
		}
	}()
	var err error
	var textClipContours []display.Contour
	var textClipBounds geometry.Rect
	hasTextClipBounds := false
	for eventIndex, event := range events {
		fill, stroke, paintErr := glyphPaintForRenderingMode(event.RenderingMode)
		if paintErr != nil {
			return nil, wrapError(ErrUnsupported, "display", "BuildTextDisplayList", fmt.Errorf("glyph event %d: %w", eventIndex, paintErr))
		}
		if event.RenderingMode == 3 {
			appendInvisibleTextCommand(list, event, pageTransform)
			if event.TextObjectID > 0 && (eventIndex == len(events)-1 || events[eventIndex+1].TextObjectID != event.TextObjectID) {
				if len(textClipContours) > 0 {
					appendTextClipCommand(list, textClipContours, textClipBounds, pageTransform, event.TextObjectEndOffset)
				}
				textClipContours = nil
				hasTextClipBounds = false
			}
			continue
		}
		var outline *font.TrueTypePath
		code := append([]byte(nil), event.Glyph.Code...)
		cid, gid := event.Glyph.CID, event.Glyph.GID
		unicodeText, hasUnicode := event.Glyph.Unicode, event.Glyph.HasUnicode
		if event.HasSimpleGlyph {
			simple := simpleResources[event.FontResource]
			if simple == nil {
				simple, err = simpleFont(event.FontResource)
				if err != nil { return nil, wrapError(ErrMalformedPDF, "display", "BuildTextDisplayList", fmt.Errorf("glyph event %d simple font /%s: %w", eventIndex, event.FontResource, err)) }
				simpleResources[event.FontResource] = simple
			}
			if simple.TrueTypeProgram == nil {
				return nil, wrapError(ErrUnsupported, "display", "BuildTextDisplayList", fmt.Errorf("glyph event %d simple font /%s has no embedded TrueType program", eventIndex, event.FontResource))
			}
			if !event.SimpleGlyph.HasGlyphID {
				return nil, wrapError(ErrUnsupported, "display", "BuildTextDisplayList", fmt.Errorf("glyph event %d simple-font code %d has no Unicode-to-GID mapping", eventIndex, event.SimpleGlyph.Code))
			}
			resolved, resolveErr := simple.TrueTypeProgram.GlyphToPDF(event.SimpleGlyph.GlyphID, event.FontSize, font.TrueTypePathPoint{}, expansion)
			if resolveErr != nil {
				return nil, wrapError(ErrMalformedPDF, "display", "BuildTextDisplayList", fmt.Errorf("glyph event %d GID %d: %w", eventIndex, event.SimpleGlyph.GlyphID, resolveErr))
			}
			outline = resolved.Path
			code = []byte{event.SimpleGlyph.Code}
			cid, gid = 0, event.SimpleGlyph.GlyphID
			unicodeText, hasUnicode = event.SimpleGlyph.Unicode, event.SimpleGlyph.HasUnicode
		} else {
			resource := resources[event.FontResource]
			if resource == nil {
				resource, err = type0Font(event.FontResource)
				if err != nil { return nil, wrapError(ErrMalformedPDF, "display", "BuildTextDisplayList", fmt.Errorf("glyph event %d font /%s: %w", eventIndex, event.FontResource, err)) }
				resources[event.FontResource] = resource
			}
			resolved, _, resolveErr := resource.ResolveTrueTypeGlyph(event.Glyph.Code, event.FontSize, font.TrueTypePathPoint{}, expansion)
			if resolveErr != nil { return nil, wrapError(ErrMalformedPDF, "display", "BuildTextDisplayList", fmt.Errorf("glyph event %d CID %d: %w", eventIndex, event.Glyph.CID, resolveErr)) }
			if resolved.Outline == nil || resolved.Outline.Path == nil { return nil, wrapError(ErrMalformedPDF, "display", "BuildTextDisplayList", fmt.Errorf("glyph event %d has no outline path", eventIndex)) }
			outline = resolved.Outline.Path
		}
		if outline == nil { return nil, wrapError(ErrMalformedPDF, "display", "BuildTextDisplayList", fmt.Errorf("glyph event %d has no outline path", eventIndex)) }
		segments := outline.Segments
		_, err = consumeTextDisplayGeometryBudget(usedSegments, usedClipSegments, len(segments), maxSegments)
		if err != nil { return nil, wrapError(ErrResourceLimit, "display", "BuildTextDisplayList", fmt.Errorf("glyph outlines exceed aggregate segment limit %d: %w", maxSegments, err)) }
		usedSegments += len(segments)
		matrix := pageGlyphOutlineTransform(event)
		transformed, transformErr := outline.Transform(matrix)
		if transformErr != nil { return nil, wrapError(ErrMalformedPDF, "display", "BuildTextDisplayList", fmt.Errorf("glyph event %d transform: %w", eventIndex, transformErr)) }
		bounds, ok := transformed.Bounds()
		if !ok && len(transformed.Segments) != 0 { return nil, wrapError(ErrMalformedPDF, "display", "BuildTextDisplayList", fmt.Errorf("glyph event %d produced an invalid outline", eventIndex)) }
		if !ok { bounds = font.TrueTypePathBounds{MinX:event.DeviceGlyphOrigin.X, MinY:event.DeviceGlyphOrigin.Y, MaxX:event.DeviceGlyphOrigin.X, MaxY:event.DeviceGlyphOrigin.Y} }
		dashEntries := len(event.DashPattern)
		if err := reserveTextGlyphDashEntries(ledger, dashEntries, "BuildTextDisplayList"); err != nil {
			return nil, err
		}
		if ledger != nil {
			retainedDashEntries += dashEntries
		}
		strokeWidth, dashPattern, dashPhase, strokeStateErr := pageGlyphStrokeStyle(event)
		if strokeStateErr != nil {
			if ledger != nil {
				ledger.releaseDashEntries(dashEntries)
				retainedDashEntries -= dashEntries
			}
			return nil, wrapError(ErrMalformedPDF, "display", "BuildTextDisplayList", fmt.Errorf("glyph event %d stroke state: %w", eventIndex, strokeStateErr))
		}
		glyph := &display.Glyph{
			FontResource: event.FontResource, Code: code,
			CID: cid, GID: gid, Unicode: unicodeText, HasUnicode: hasUnicode,
			FontSize: event.FontSize, WritingMode: event.WritingMode, RenderingMode: event.RenderingMode,
			Fill: fill, Stroke: stroke, Clip: event.RenderingMode >= 4,
			StrokeWidth: strokeWidth, LineCap: event.LineCap, LineJoin: event.LineJoin,
			MiterLimit: event.MiterLimit, DashPattern: dashPattern, DashPhase: dashPhase,
			Segments: make([]display.GlyphSegment, len(transformed.Segments)),
		}
		for i, segment := range transformed.Segments {
			kind := display.GlyphSegmentKind(segment.Kind)
			glyph.Segments[i] = display.GlyphSegment{Kind: kind, Control: geometry.Point{X: segment.Control.X, Y: segment.Control.Y}, End: geometry.Point{X: segment.End.X, Y: segment.End.Y}}
		}
		list.Append(display.Command{Kind: display.KindText, Bounds: geometry.Rect{Min: geometry.Point{X: bounds.MinX, Y: bounds.MinY}, Max: geometry.Point{X: bounds.MaxX, Y: bounds.MaxY}}, Transform: pageTransform, Glyph: glyph, ContentOffset: event.Offset})
		if glyph.Clip {
			remainingClipSegments := maxSegments - usedSegments - usedClipSegments
			flattenedClip, clipEdges, clipErr := flattenTextClipGlyph(glyph, remainingClipSegments)
			if clipErr != nil {
				if IsCode(clipErr, ErrResourceLimit) {
					return nil, wrapError(ErrResourceLimit, "display", "BuildTextDisplayList", fmt.Errorf("text clipping outlines exceed aggregate segment limit %d: %w", maxSegments, clipErr))
				}
				return nil, wrapError(ErrMalformedPDF, "display", "BuildTextDisplayList", fmt.Errorf("glyph event %d text clip outline: %w", eventIndex, clipErr))
			}
			if flattenedClip != nil {
				usedClipSegments, err = consumeTextDisplayGeometryBudget(usedSegments, usedClipSegments, clipEdges, maxSegments)
				if err != nil {
					return nil, wrapError(ErrResourceLimit, "display", "BuildTextDisplayList", fmt.Errorf("text clipping outlines exceed aggregate segment limit %d: %w", maxSegments, err))
				}
				for _, contour := range flattenedClip.Contours {
					textClipContours = append(textClipContours, display.Contour{Points: append([]geometry.Point(nil), contour.Points...), Closed: true})
				}
				if len(flattenedClip.Contours) > 0 {
					if !hasTextClipBounds {
						textClipBounds = geometry.Rect{Min: geometry.Point{X: bounds.MinX, Y: bounds.MinY}, Max: geometry.Point{X: bounds.MaxX, Y: bounds.MaxY}}
						hasTextClipBounds = true
					} else {
						if bounds.MinX < textClipBounds.Min.X { textClipBounds.Min.X = bounds.MinX }
						if bounds.MinY < textClipBounds.Min.Y { textClipBounds.Min.Y = bounds.MinY }
						if bounds.MaxX > textClipBounds.Max.X { textClipBounds.Max.X = bounds.MaxX }
						if bounds.MaxY > textClipBounds.Max.Y { textClipBounds.Max.Y = bounds.MaxY }
					}
				}
			}
		}
		if event.TextObjectID > 0 && (eventIndex == len(events)-1 || events[eventIndex+1].TextObjectID != event.TextObjectID) {
			if len(textClipContours) > 0 {
				appendTextClipCommand(list, textClipContours, textClipBounds, pageTransform, event.TextObjectEndOffset)
			}
			textClipContours = nil
			hasTextClipBounds = false
		}
	}
	if err := applyCombinedClipState(list.Commands, operations, nil, opts.Content.MaxGraphicsStateDepth, maxSegments); err != nil { return nil, err }
	completed = true
	return list, nil
}


// BuildFormTextDisplayList resolves embedded TrueType outlines for text in a
// Form XObject. Glyph geometry is emitted in the caller's user-space coordinate
// system; the Form matrix and caller CTM are baked into each glyph exactly once.
func (d *Document) BuildFormTextDisplayList(form *FormXObject, callerCTM geometry.Matrix, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, maxSegments int) (*display.List, error) {
	return d.buildFormTextDisplayListWithDashLedger(form, callerCTM, opts, expansion, maxSegments, nil)
}

func (d *Document) buildFormTextDisplayListWithDashLedger(form *FormXObject, callerCTM geometry.Matrix, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, maxSegments int, ledger *pathClipGeometryLedger) (*display.List, error) {
	if form == nil {
		return nil, wrapError(ErrInvalidInput, "display", "BuildFormTextDisplayList", fmt.Errorf("nil Form XObject"))
	}
	if !finiteMatrix(callerCTM) {
		return nil, wrapError(ErrInvalidInput, "display", "BuildFormTextDisplayList", fmt.Errorf("caller transform must be finite"))
	}
	if d == nil {
		return nil, nilDocumentError("display", "BuildFormTextDisplayList")
	}
	events, err := d.TraceFormText(form, callerCTM, opts)
	if err != nil { return nil, err }
	sourceDashEntries, err := reserveTextGlyphEventDashEntries(events, ledger, "BuildFormTextDisplayList")
	if err != nil {
		return nil, err
	}
	if ledger != nil {
		defer ledger.releaseDashEntries(sourceDashEntries)
	}
	list, err := d.buildTextDisplayList(events, opts, expansion, maxSegments, geometry.Identity(), form.Operations,
		func(name string) (*font.Type0FontResource, error) { return d.FormType0Font(form, name, opts.Font) },
		func(name string) (*font.SimpleFontResource, error) { return d.FormSimpleFont(form, name, opts.SimpleFont) }, ledger)
	if err != nil { return nil, err }
	retainedGlyphDashEntries := displayListGlyphDashEntryCount(list)
	completed := false
	defer func() {
		if !completed && ledger != nil {
			ledger.releaseDashEntries(retainedGlyphDashEntries)
		}
	}()

	bboxClip, err := formBBoxPathClip(form, callerCTM)
	if err != nil { return nil, err }
	clipLimit := maxSegments
	if clipLimit == 0 { clipLimit = 1 << 20 }
	bboxClips, err := displayClipRegionsFromPathClips([]PathClipRegion{bboxClip}, 0.1, clipLimit)
	if err != nil { return nil, err }
	budget := maxSegments
	if budget == 0 {
		budget = 1 << 20
	}
	// Each paint command owns a deep copy of the Form BBox clip. Count the
	// existing list geometry and all prospective copies before allocating any
	// per-command snapshots; a post-copy validation alone would bound retained
	// output but not the temporary allocation peak on rejected input.
	usedSegments, err := displayListRetainedGeometrySegmentCount(list)
	if err != nil {
		return nil, wrapError(ErrResourceLimit, "display", "BuildFormTextDisplayList", fmt.Errorf("count existing Form text geometry: %w", err))
	}
	bboxSegments := displayClipRegionsSegmentCount(bboxClips)
	bboxCopies := 0
	for i := range list.Commands {
		command := &list.Commands[i]
		if (command.Kind == display.KindText && command.Glyph != nil) ||
			(command.Kind == display.KindPath && command.Path != nil) {
			bboxCopies++
		}
	}
	if !formBBoxSnapshotBudgetFits(usedSegments, bboxSegments, bboxCopies, budget) {
		return nil, wrapError(ErrResourceLimit, "display", "BuildFormTextDisplayList",
			fmt.Errorf("Form BBox snapshots would exceed aggregate segment budget %d", budget))
	}
	for i := range list.Commands {
		command := &list.Commands[i]
		switch command.Kind {
		case display.KindText:
			if command.Glyph != nil {
				command.Glyph.ActiveClips = append(cloneDisplayClipRegions(command.Glyph.ActiveClips), cloneDisplayClipRegions(bboxClips)...)
			}
		case display.KindPath:
			if command.Path != nil {
				command.Path.ActiveClips = append(cloneDisplayClipRegions(command.Path.ActiveClips), cloneDisplayClipRegions(bboxClips)...)
			}
		}
	}
	// Retain the aggregate validator as a postcondition in case command
	// accounting changes independently of this allocation preflight.
	if err := validateCombinedDisplayListSegmentBudget(list, budget); err != nil {
		return nil, wrapError(ErrResourceLimit, "display", "BuildFormTextDisplayList", fmt.Errorf("Form BBox clip snapshots exceed aggregate segment budget: %w", err))
	}
	completed = true
	return list, nil
}

// flattenTextClipGlyph converts a retained glyph outline for text clipping.
// Empty glyphs contribute no clip geometry and are valid even when the shared
// geometry budget is exhausted.
func flattenTextClipGlyph(glyph *display.Glyph, maxSegments int) (*display.Path, int, error) {
	if glyph == nil {
		return nil, 0, wrapError(ErrInvalidInput, "display", "TextClipGlyph", fmt.Errorf("nil glyph"))
	}
	if len(glyph.Segments) == 0 {
		return nil, 0, nil
	}
	if maxSegments <= 0 {
		return nil, 0, wrapError(ErrResourceLimit, "display", "TextClipGlyph", fmt.Errorf("text clipping outlines exceed remaining segment budget"))
	}
	flattened, err := glyph.Flatten(0.1, maxSegments)
	if err != nil {
		if errors.Is(err, display.ErrGlyphSegmentLimit) {
			return nil, 0, wrapError(ErrResourceLimit, "display", "TextClipGlyph", err)
		}
		return nil, 0, err
	}
	return flattened, displayContourSegmentCount(flattened.Contours), nil
}

// displayContourSegmentCount counts explicit edges and the implicit close
// edge for each flattened text glyph contour.
func displayContourSegmentCount(contours []display.Contour) int {
	count := 0
	for _, contour := range contours {
		count = saturatingSegmentCountAdd(count, contourSegmentCount(contour.Points, contour.Closed))
	}
	return count
}

// appendTextClipCommand applies the union of the glyph outlines accumulated
// during one BT/ET object as a deferred clipping path.
func appendTextClipCommand(list *display.List, contours []display.Contour, bounds geometry.Rect, transform geometry.Matrix, offset int) {
	if len(contours) == 0 {
		return
	}
	path := &display.Path{Contours: contours, Clip: true, TextClip: true}
	list.Append(display.Command{Kind: display.KindPath, Bounds: bounds, Transform: transform, Path: path, ContentOffset: offset})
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
	code := append([]byte(nil), event.Glyph.Code...)
	cid, gid := event.Glyph.CID, event.Glyph.GID
	unicodeText, hasUnicode := event.Glyph.Unicode, event.Glyph.HasUnicode
	if event.HasSimpleGlyph {
		code = []byte{event.SimpleGlyph.Code}
		cid, gid = 0, event.SimpleGlyph.GlyphID
		unicodeText, hasUnicode = event.SimpleGlyph.Unicode, event.SimpleGlyph.HasUnicode
	}
	glyph := &display.Glyph{
		FontResource: event.FontResource, Code: code,
		CID: cid, GID: gid, Unicode: unicodeText, HasUnicode: hasUnicode,
		FontSize: event.FontSize, WritingMode: event.WritingMode, RenderingMode: event.RenderingMode,
		Fill: false, Stroke: false,
	}
	origin := event.DeviceGlyphOrigin
	list.Append(display.Command{Kind: display.KindText, Bounds: geometry.Rect{Min: origin, Max: origin}, Transform: pageTransform, Glyph: glyph, ContentOffset: event.Offset})
}

// consumeTextDisplayGeometryBudget accounts for glyph geometry and its
// separately retained flattened text-clipping geometry against one limit.
func consumeTextDisplayGeometryBudget(usedGlyph, usedClip, added, limit int) (int, error) {
	if usedGlyph < 0 || usedClip < 0 || added < 0 || limit < 0 {
		return usedClip, wrapError(ErrInvalidInput, "display", "TextGeometryBudget", fmt.Errorf("segment counts and limit must be non-negative"))
	}
	if usedGlyph > limit || usedClip > limit-usedGlyph || added > limit-usedGlyph-usedClip {
		return usedClip, wrapError(ErrResourceLimit, "display", "TextGeometryBudget", fmt.Errorf("retained text geometry exceeds segment limit %d", limit))
	}
	return usedClip + added, nil
}


// glyphPaintForRenderingMode returns the paint component of PDF text
// rendering modes. Modes 4-7 additionally set Glyph.Clip and emit a deferred
// clipping-path command at the end of their BT/ET text object.
func glyphPaintForRenderingMode(mode int) (fill, stroke bool, err error) {
	switch mode {
	case 0, 4:
		return true, false, nil
	case 1, 5:
		return false, true, nil
	case 2, 6:
		return true, true, nil
	case 3, 7:
		return false, false, nil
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

