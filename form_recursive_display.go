package pdf

import (
	"context"
	"fmt"
	"sort"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func (f *FormXObject) tracePathsWithClips(callerCTM geometry.Matrix, inherited []PathClipRegion, maxGraphicsStateDepth int) ([]PathPaint, error) {
	if f == nil {
		return nil, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("nil Form XObject"))
	}
	if !finiteFormMatrix(callerCTM) || !finiteFormMatrix(f.Matrix) {
		return nil, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("caller and Form matrices must be finite"))
	}
	if !finiteRect(f.BBox) {
		return nil, wrapError(ErrMalformedPDF, "form", "TracePaths", fmt.Errorf("Form BBox must be finite and ordered"))
	}
	if maxGraphicsStateDepth < 0 {
		return nil, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("graphics-state depth cannot be negative"))
	}
	initialCTM := callerCTM.Mul(f.Matrix)
	if !finiteFormMatrix(initialCTM) {
		return nil, wrapError(ErrMalformedPDF, "form", "TracePaths", fmt.Errorf("caller and Form matrix composition overflows"))
	}
	bboxClip := PathClipRegion{Segments: []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{initialCTM.Transform(f.BBox.Min)}},
		{Kind: PathLine, Points: [3]geometry.Point{initialCTM.Transform(geometry.Point{X: f.BBox.Max.X, Y: f.BBox.Min.Y})}},
		{Kind: PathLine, Points: [3]geometry.Point{initialCTM.Transform(f.BBox.Max)}},
		{Kind: PathLine, Points: [3]geometry.Point{initialCTM.Transform(geometry.Point{X: f.BBox.Min.X, Y: f.BBox.Max.Y})}},
		{Kind: PathClose},
	}}
	for _, segment := range bboxClip.Segments {
		for _, point := range segment.Points {
			if !finitePoint(point) {
				return nil, wrapError(ErrMalformedPDF, "form", "TracePaths", fmt.Errorf("transformed Form BBox is non-finite"))
			}
		}
	}
	clips := cloneClipRegions(inherited)
	clips = append(clips, bboxClip)
	return tracePathOperationsWithState(f.Operations, maxGraphicsStateDepth, initialCTM, clips)
}

// BuildPageFormPathDisplayListContext recursively emits vector paths from
// page-invoked Form XObjects and nested child Forms, preserving Do/path order.
// It deliberately omits Image XObjects and text. ContentOffset values remain
// local to their source stream; list order is the authoritative paint order.
func (d *Document) BuildPageFormPathDisplayListContext(ctx context.Context, pageIndex int, opts ContentParseOptions, tolerance float64, maxSegmentsPerPath, maxDepth, maxObjects int) (*display.List, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormPathDisplayList", fmt.Errorf("nil context"))
	}
	if maxDepth < 0 || maxObjects < 0 {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormPathDisplayList", fmt.Errorf("Form tree limits cannot be negative"))
	}
	if maxDepth == 0 { maxDepth = 32 }
	if maxObjects == 0 { maxObjects = 10000 }
	roots, err := d.TracePageImageXObjectInvocations(pageIndex, opts)
	if err != nil { return nil, err }
	releaseTask, err := d.budget.AcquireTask(ctx)
	if err != nil { return nil, err }
	defer releaseTask()

	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		return nil, &Error{Code: ErrClosed, Stage: "display", Op: "BuildPageFormPathDisplayList", Offset: -1, Object: -1, Page: pageIndex}
	}
	if d.pdfState == nil {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormPathDisplayList", fmt.Errorf("document was opened without OpenPDF"))
	}
	if pageIndex < 0 || pageIndex >= len(d.pdfState.pageResources) {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormPathDisplayList", fmt.Errorf("page index %d out of range", pageIndex))
	}
	maxDecoded := opts.MaxDecodedBytes
	if maxDecoded < 0 { return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormPathDisplayList", fmt.Errorf("decoded-byte budget cannot be negative")) }
	if maxDecoded == 0 { maxDecoded = 64 << 20 }
	usedDecoded, objectCount := int64(0), 0
	visited := make(map[syntax.Reference]bool)
	out := &display.List{}

	var walk func(*FormXObject, syntax.Reference, geometry.Matrix, []PathClipRegion, int, int, []int) error
	walk = func(form *FormXObject, ref syntax.Reference, caller geometry.Matrix, inherited []PathClipRegion, depth, rootOffset int, orderPrefix []int) error {
		if err := ctx.Err(); err != nil { return err }
		if depth > maxDepth { return wrapError(ErrResourceLimit, "display", "BuildPageFormPathDisplayList", fmt.Errorf("Form depth exceeds limit %d", maxDepth)) }
		if visited[ref] { return wrapError(ErrMalformedPDF, "form", "BuildPageFormPathDisplayList", fmt.Errorf("cyclic Form reference %d %d R", ref.ObjectNumber, ref.Generation)) }
		visited[ref] = true
		defer delete(visited, ref)
		objectCount++
		if objectCount > maxObjects { return wrapError(ErrResourceLimit, "display", "BuildPageFormPathDisplayList", fmt.Errorf("Form object count exceeds limit %d", maxObjects)) }
		usedDecoded += int64(form.DecodedBytes)
		if usedDecoded > maxDecoded { return wrapError(ErrResourceLimit, "display", "BuildPageFormPathDisplayList", fmt.Errorf("Form tree exceeds decoded-byte budget %d", maxDecoded)) }

		paths, err := form.tracePathsWithClips(caller, inherited, opts.MaxGraphicsStateDepth)
		if err != nil { return err }
		local, err := displayListFromPaths(paths, tolerance, maxSegmentsPerPath)
		if err != nil { return err }
		invocations, err := form.TraceInvocations(caller, opts.MaxGraphicsStateDepth)
		if err != nil { return err }

		type event struct { offset int; command *display.Command; invocation *FormXObjectInvocation }
		events := make([]event, 0, local.Len()+len(invocations))
		for i := range local.Commands { events = append(events, event{offset: local.Commands[i].ContentOffset, command: &local.Commands[i]}) }
		for i := range invocations { events = append(events, event{offset: invocations[i].Offset, invocation: &invocations[i]}) }
		sort.SliceStable(events, func(i,j int) bool { return events[i].offset < events[j].offset })
		for _, item := range events {
			if err := ctx.Err(); err != nil { return err }
			if item.command != nil {
				command := *item.command
				// Child content offsets are local to each Form stream. Use
				// the page-level invocation offset for cross-stream merging;
				// stable append order retains the Form's internal paint order.
				command.ContentOffset = rootOffset
				command.PaintOrder = appendPaintOrder(orderPrefix, item.offset)
				command.PreserveActiveClips = true
				out.Append(command)
				continue
			}
			childRef, err := resolveFormXObjectReference(d.pdfState.objects, form.resources, item.invocation.ResourceName)
			if err != nil { return err }
			indirect, err := d.pdfState.objects.ResolveContext(ctx, childRef)
			if err != nil { return classifyOpenPDFParseError("form-object", "BuildPageFormPathDisplayList", err) }
			stream, ok := indirect.Value.(syntax.Stream)
			if !ok { return wrapError(ErrMalformedPDF, "form-object", "BuildPageFormPathDisplayList", fmt.Errorf("XObject /%s is not a stream", item.invocation.ResourceName)) }
			subtype, ok := stream.Dictionary["Subtype"].(syntax.Name)
			if !ok { return wrapError(ErrMalformedPDF, "form-object", "BuildPageFormPathDisplayList", fmt.Errorf("XObject /%s has no valid subtype", item.invocation.ResourceName)) }
			if string(subtype) != "Form" { continue }
			if depth >= maxDepth { return wrapError(ErrResourceLimit, "display", "BuildPageFormPathDisplayList", fmt.Errorf("Form nesting exceeds limit %d", maxDepth)) }
			if visited[childRef] { return wrapError(ErrMalformedPDF, "form", "BuildPageFormPathDisplayList", fmt.Errorf("cyclic Form reference %d %d R", childRef.ObjectNumber, childRef.Generation)) }
			if objectCount >= maxObjects { return wrapError(ErrResourceLimit, "display", "BuildPageFormPathDisplayList", fmt.Errorf("Form object count exceeds limit %d", maxObjects)) }
			remaining := maxDecoded-usedDecoded
			if remaining <= 0 { return wrapError(ErrResourceLimit, "display", "BuildPageFormPathDisplayList", fmt.Errorf("Form tree exhausted decoded-byte budget %d", maxDecoded)) }
			childOpts := opts
			childOpts.MaxDecodedBytes = remaining
			child, err := d.parseFormXObjectValue(ctx, indirect.Value, form.resources, item.invocation.ResourceName, childOpts, "BuildPageFormPathDisplayList")
			if err != nil { return err }
			childInherited := cloneClipRegions(inherited)
			parentBBox, err := formBBoxClip(form, caller)
			if err != nil { return err }
			childInherited = append(childInherited, parentBBox)
			if err := walk(child, childRef, item.invocation.CTM, childInherited, depth+1, rootOffset, appendPaintOrder(orderPrefix, item.invocation.Offset)); err != nil { return err }
		}
		return nil
	}

	for _, root := range roots {
		if err := ctx.Err(); err != nil { return nil, err }
		ref, err := resolveFormXObjectReference(d.pdfState.objects, d.pdfState.pageResources[pageIndex], root.ResourceName)
		if err != nil { return nil, err }
		indirect, err := d.pdfState.objects.ResolveContext(ctx, ref)
		if err != nil { return nil, classifyOpenPDFParseError("form-object", "BuildPageFormPathDisplayList", err) }
		stream, ok := indirect.Value.(syntax.Stream)
		if !ok { return nil, wrapError(ErrMalformedPDF, "form-object", "BuildPageFormPathDisplayList", fmt.Errorf("XObject /%s is not a stream", root.ResourceName)) }
		subtype, ok := stream.Dictionary["Subtype"].(syntax.Name)
		if !ok { return nil, wrapError(ErrMalformedPDF, "form-object", "BuildPageFormPathDisplayList", fmt.Errorf("XObject /%s has no valid subtype", root.ResourceName)) }
		if string(subtype) != "Form" { continue }
		if objectCount >= maxObjects { return nil, wrapError(ErrResourceLimit, "display", "BuildPageFormPathDisplayList", fmt.Errorf("Form object count exceeds limit %d", maxObjects)) }
		if visited[ref] { return nil, wrapError(ErrMalformedPDF, "form", "BuildPageFormPathDisplayList", fmt.Errorf("cyclic Form reference %d %d R", ref.ObjectNumber, ref.Generation)) }
		rootOpts := opts
		if remaining := maxDecoded-usedDecoded; rootOpts.MaxDecodedBytes == 0 || int64(rootOpts.MaxDecodedBytes) > remaining {
			if remaining <= 0 { return nil, wrapError(ErrResourceLimit, "display", "BuildPageFormPathDisplayList", fmt.Errorf("Form tree exhausted decoded-byte budget %d", maxDecoded)) }
			rootOpts.MaxDecodedBytes = remaining
		}
		child, err := d.parseFormXObjectValue(ctx, indirect.Value, d.pdfState.pageResources[pageIndex], root.ResourceName, rootOpts, "BuildPageFormPathDisplayList")
		if err != nil { return nil, err }
		if err := walk(child, ref, root.CTM, nil, 1, root.Offset, []int{root.Offset}); err != nil { return nil, err }
	}
	return out, nil
}

// BuildPageFormPathDisplayListForDisplayContext emits recursive Form paths
// with the checked page user-to-display transform attached to each command.
// Path geometry and active clips remain in page user space.
func (d *Document) BuildPageFormPathDisplayListForDisplayContext(ctx context.Context, pageIndex int, opts ContentParseOptions, tolerance float64, maxSegmentsPerPath, maxDepth, maxObjects int) (*display.List, error) {
	if ctx == nil { return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormPathDisplayListForDisplay", fmt.Errorf("nil context")) }
	page, err := d.Page(pageIndex)
	if err != nil { return nil, err }
	transform, err := page.UserToDisplayMatrixChecked()
	if err != nil { return nil, wrapError(ErrMalformedPDF, "display", "BuildPageFormPathDisplayListForDisplay", err) }
	list, err := d.BuildPageFormPathDisplayListContext(ctx, pageIndex, opts, tolerance, maxSegmentsPerPath, maxDepth, maxObjects)
	if err != nil { return nil, err }
	for i := range list.Commands { list.Commands[i].Transform = transform }
	return list, nil
}

// BuildPageFormPathDisplayListForDisplay is the non-cancellable display-space wrapper.
func (d *Document) BuildPageFormPathDisplayListForDisplay(pageIndex int, opts ContentParseOptions, tolerance float64, maxSegmentsPerPath, maxDepth, maxObjects int) (*display.List, error) {
	return d.BuildPageFormPathDisplayListForDisplayContext(context.Background(), pageIndex, opts, tolerance, maxSegmentsPerPath, maxDepth, maxObjects)
}

// BuildPageFormPathDisplayList is the non-cancellable convenience wrapper.
func (d *Document) BuildPageFormPathDisplayList(pageIndex int, opts ContentParseOptions, tolerance float64, maxSegmentsPerPath, maxDepth, maxObjects int) (*display.List, error) {
	return d.BuildPageFormPathDisplayListContext(context.Background(), pageIndex, opts, tolerance, maxSegmentsPerPath, maxDepth, maxObjects)
}

func formBBoxClip(form *FormXObject, caller geometry.Matrix) (PathClipRegion, error) {
	if form == nil || !finiteFormMatrix(caller) || !finiteFormMatrix(form.Matrix) || !finiteRect(form.BBox) {
		return PathClipRegion{}, wrapError(ErrMalformedPDF, "form", "formBBoxClip", fmt.Errorf("invalid Form clip geometry"))
	}
	transform := caller.Mul(form.Matrix)
	if !finiteFormMatrix(transform) { return PathClipRegion{}, wrapError(ErrMalformedPDF, "form", "formBBoxClip", fmt.Errorf("Form clip transform overflows")) }
	points := []geometry.Point{
		transform.Transform(form.BBox.Min),
		transform.Transform(geometry.Point{X: form.BBox.Max.X, Y: form.BBox.Min.Y}),
		transform.Transform(form.BBox.Max),
		transform.Transform(geometry.Point{X: form.BBox.Min.X, Y: form.BBox.Max.Y}),
	}
	for _, point := range points { if !finitePoint(point) { return PathClipRegion{}, wrapError(ErrMalformedPDF, "form", "formBBoxClip", fmt.Errorf("Form clip point is non-finite")) } }
	return PathClipRegion{Segments: []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{points[0]}},
		{Kind: PathLine, Points: [3]geometry.Point{points[1]}},
		{Kind: PathLine, Points: [3]geometry.Point{points[2]}},
		{Kind: PathLine, Points: [3]geometry.Point{points[3]}},
		{Kind: PathClose},
	}}, nil
}
