package pdf

import (
	"context"
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func formImageContextError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return err
}

// BuildPageFormImageDisplayListContext recursively emits Image XObjects
// invoked from page-level and nested Form XObjects. Form /BBox clips and
// completed Form-local W/W* path clips are captured in page user space from
// outermost to innermost and attached to each image at its invocation offset.
// Page-level clipping is replayed separately by the combined DisplayList API.
func (d *Document) BuildPageFormImageDisplayListContext(ctx context.Context, pageIndex int, contentOpts ContentParseOptions, imageOpts ImageXObjectOptions, maxDepth, maxObjects int) (*display.List, error) {
	return d.buildPageFormImageDisplayListContextWithInitialDashEntries(ctx, pageIndex, contentOpts, imageOpts, maxDepth, maxObjects, 0)
}

func (d *Document) buildPageFormImageDisplayListContextWithInitialDashEntries(ctx context.Context, pageIndex int, contentOpts ContentParseOptions, imageOpts ImageXObjectOptions, maxDepth, maxObjects, initialDashEntries int) (*display.List, error) {
	return d.buildPageFormImageDisplayListContextWithBudgets(ctx, pageIndex, contentOpts, imageOpts, maxDepth, maxObjects, initialDashEntries, 1<<16)
}

// buildPageFormImageDisplayListContextWithBudgets lets combined-list assembly
// constrain Form image clip snapshots to geometry left by earlier components.
func (d *Document) buildPageFormImageDisplayListContextWithBudgets(ctx context.Context, pageIndex int, contentOpts ContentParseOptions, imageOpts ImageXObjectOptions, maxDepth, maxObjects, initialDashEntries, maxClipSegments int) (*display.List, error) {
	if maxClipSegments < 0 {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormImageDisplayList", fmt.Errorf("clip segment budget cannot be negative"))
	}
	if maxClipSegments == 0 {
		maxClipSegments = 1 << 16
	}
	if initialDashEntries < 0 || initialDashEntries > pathClipTrackerDashEntryBudget {
		return nil, wrapError(ErrResourceLimit, "display", "BuildPageFormImageDisplayList", fmt.Errorf("initial recursive dash entries exceed budget %d", pathClipTrackerDashEntryBudget))
	}
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormImageDisplayList", fmt.Errorf("nil context"))
	}
	if d == nil {
		return nil, nilDocumentError("display", "BuildPageFormImageDisplayList")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if maxDepth < 0 || maxObjects < 0 || contentOpts.MaxDecodedBytes < 0 {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormImageDisplayList", fmt.Errorf("Form limits and decoded-byte budget cannot be negative"))
	}
	if maxDepth == 0 {
		maxDepth = 32
	}
	if maxObjects == 0 {
		maxObjects = 10000
	}
	totalPixelBudget, err := totalImagePixelBudget(imageOpts)
	if err != nil {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormImageDisplayList", err)
	}
	usedPixelBytes := int64(0)
	// Parent and child Form path paints and clip trackers coexist during recursion.
	// Share one peak-live ledger so independently valid per-Form traces cannot multiply.
	clipLedger := &pathClipGeometryLedger{usedDashEntries: initialDashEntries}
	// Bound retained Form-image clip snapshots across the whole traversal. During
	// command construction both the flattened working clips and the command's
	// deep copy are live, so preflight two copies before allocating either.
	clipSegmentBudget := maxClipSegments
	usedClipSegments := 0
	maxDecoded := contentOpts.MaxDecodedBytes
	if maxDecoded == 0 {
		maxDecoded = 64 << 20
	}
	roots, err := d.TracePageImageXObjectInvocationsContext(ctx, pageIndex, contentOpts)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	releaseTask, err := d.budget.AcquireTask(ctx)
	if err != nil {
		return nil, err
	}
	defer releaseTask()

	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		return nil, &Error{Code: ErrClosed, Stage: "display", Op: "BuildPageFormImageDisplayList", Offset: -1, Object: -1, Page: pageIndex}
	}
	if d.pdfState == nil {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormImageDisplayList", fmt.Errorf("document was opened without OpenPDF"))
	}
	if pageIndex < 0 || pageIndex >= len(d.pdfState.pageResources) {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormImageDisplayList", fmt.Errorf("page index %d out of range", pageIndex))
	}

	usedDecoded, objectCount := int64(0), 0
	visited := make(map[syntax.Reference]bool)
	out := &display.List{}

	var walk func(*FormXObject, syntax.Reference, geometry.Matrix, []PathClipRegion, int, int, []int) error
	walk = func(form *FormXObject, ref syntax.Reference, caller geometry.Matrix, inherited []PathClipRegion, depth, rootOffset int, orderPrefix []int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth > maxDepth {
			return wrapError(ErrResourceLimit, "display", "BuildPageFormImageDisplayList", fmt.Errorf("Form depth exceeds limit %d", maxDepth))
		}
		if visited[ref] {
			return wrapError(ErrMalformedPDF, "form", "BuildPageFormImageDisplayList", fmt.Errorf("cyclic Form reference %d %d R", ref.ObjectNumber, ref.Generation))
		}
		visited[ref] = true
		defer delete(visited, ref)
		usedDecoded, err = consumeFormDecodedByteBudget(usedDecoded, int64(form.DecodedBytes), maxDecoded, "BuildPageFormImageDisplayList")
		if err != nil {
			return err
		}

		formBBox, err := formBBoxPathClip(form, caller)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			return err
		}
		formInitialClips, err := pathClipRegionReferencesWithLedger(inherited, formBBox, clipLedger)
		if err != nil {
			return err
		}
		releaseInitialClips := func() {
			clipLedger.releaseResources(len(formBBox.Segments), len(formInitialClips))
		}
		paths, err := form.tracePathsWithInitialClipsAndLedgerContext(ctx, caller, formInitialClips, contentOpts.MaxGraphicsStateDepth, clipLedger)
		if err != nil {
			releaseInitialClips()
			return err
		}
		defer func() {
			clipLedger.releaseResources(pathPaintGeometrySegmentCount(paths), pathPaintGeometryDescriptorCount(paths))
			clipLedger.releaseDashEntries(pathPaintDashEntryCount(paths))
		}()
		if ctxErr := ctx.Err(); ctxErr != nil {
			releaseInitialClips()
			return ctxErr
		}
		// Invocations are returned in content-stream order. Replay q/Q and
		// completed W/W* paths once, rather than rescanning and cloning the
		// entire Form clip history for every image or nested Form Do.
		clipTracker, err := newPathClipStateTrackerWithLedgerContext(ctx, form.Operations, paths, contentOpts.MaxGraphicsStateDepth, formInitialClips, clipLedger)
		if err != nil {
			releaseInitialClips()
			return err
		}
		releaseInitialClips()
		defer clipTracker.Close()
		invocations, err := form.traceInvocationsWithinBudgetContext(ctx, caller, contentOpts.MaxGraphicsStateDepth, formInvocationRecordBudget)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			return err
		}
		for _, invocation := range invocations {
			if err := ctx.Err(); err != nil {
				return err
			}
			childRef, err := resolveFormXObjectReference(d.pdfState.objects, form.resources, invocation.ResourceName)
			if err != nil {
				return err
			}
			indirect, err := d.pdfState.objects.ResolveContext(ctx, childRef)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if err != nil {
				return classifyOpenPDFParseError("form-object", "BuildPageFormImageDisplayList", err)
			}
			stream, ok := indirect.Value.(syntax.Stream)
			if !ok {
				return wrapError(ErrMalformedPDF, "form-object", "BuildPageFormImageDisplayList", fmt.Errorf("XObject /%s is not a stream", invocation.ResourceName))
			}
			subtype, ok := stream.Dictionary["Subtype"].(syntax.Name)
			if !ok {
				return wrapError(ErrMalformedPDF, "form-object", "BuildPageFormImageDisplayList", fmt.Errorf("XObject /%s has no valid subtype", invocation.ResourceName))
			}
			objectCount++
			if objectCount > maxObjects {
				return wrapError(ErrResourceLimit, "display", "BuildPageFormImageDisplayList", fmt.Errorf("XObject count exceeds limit %d", maxObjects))
			}
			switch string(subtype) {
			case "Image":
				boundedImageOpts, err := imageOptionsWithRemainingPixelBudget(imageOpts, totalPixelBudget-usedPixelBytes)
				if err != nil {
					return wrapError(ErrResourceLimit, "display", "BuildPageFormImageDisplayList", err)
				}
				decoded, err := d.decodeImageXObjectStreamContext(ctx, stream, childRef, pageIndex, invocation.ResourceName, boundedImageOpts)
				if ctxErr := ctx.Err(); ctxErr != nil {
					return ctxErr
				}
				if err != nil {
					return err
				}
				// Capture the retained RGBA size before formImageDisplayCommand
				// transfers ownership and clears decoded.Pixels.
				decodedPixelBytes := int64(len(decoded.Pixels))
				invocationPathClips, err := clipTracker.SnapshotAt(invocation.Offset)
				if err != nil {
					return err
				}
				var activeClips []display.ClipRegion
				clipSegments := 0
				if len(invocationPathClips) != 0 {
					remaining := clipSegmentBudget - usedClipSegments
					workingLimit := remaining / 2 // flattened working copy + command-owned deep copy
					if workingLimit <= 0 {
						clipTracker.ReleaseSnapshot(invocationPathClips)
						return wrapError(ErrResourceLimit, "display", "BuildPageFormImageDisplayList", fmt.Errorf("Form image clip snapshots exceed segment budget %d", clipSegmentBudget))
					}
					activeClips, err = displayClipRegionsFromPathClipsContext(ctx, invocationPathClips, 0.1, workingLimit)
					if err != nil {
						clipTracker.ReleaseSnapshot(invocationPathClips)
						return err
					}
					clipSegments = displayClipRegionsSegmentCount(activeClips)
					if !formImageClipSnapshotBudgetFits(usedClipSegments, clipSegments, clipSegmentBudget) {
						clipTracker.ReleaseSnapshot(invocationPathClips)
						return wrapError(ErrResourceLimit, "display", "BuildPageFormImageDisplayList", fmt.Errorf("Form image clip snapshots exceed segment budget %d", clipSegmentBudget))
					}
				}
				command, drawable, err := formImageDisplayCommandContext(ctx, decoded, invocation.CTM, activeClips, rootOffset, appendPaintOrder(orderPrefix, invocation.Offset))
				clipTracker.ReleaseSnapshot(invocationPathClips)
				if err != nil {
					return err
				}
				if drawable {
					usedPixelBytes += decodedPixelBytes
					usedClipSegments += clipSegments
					decoded.Pixels = nil // the immutable DisplayList image owns its copy.
					out.Append(command)
				}
			case "Form":
				if depth >= maxDepth {
					return wrapError(ErrResourceLimit, "display", "BuildPageFormImageDisplayList", fmt.Errorf("Form nesting exceeds limit %d", maxDepth))
				}
				if visited[childRef] {
					return wrapError(ErrMalformedPDF, "form", "BuildPageFormImageDisplayList", fmt.Errorf("cyclic Form reference %d %d R", childRef.ObjectNumber, childRef.Generation))
				}
				remaining := maxDecoded - usedDecoded
				if remaining <= 0 {
					return wrapError(ErrResourceLimit, "display", "BuildPageFormImageDisplayList", fmt.Errorf("Form tree exhausted decoded-byte budget %d", maxDecoded))
				}
				childOpts := contentOpts
				childOpts.MaxDecodedBytes = remaining
				child, err := d.parseFormXObjectValue(ctx, indirect.Value, form.resources, invocation.ResourceName, childOpts, "BuildPageFormImageDisplayList")
				if ctxErr := ctx.Err(); ctxErr != nil {
					return ctxErr
				}
				if err != nil {
					return err
				}
				invocationPathClips, err := clipTracker.SnapshotAt(invocation.Offset)
				if err != nil {
					return err
				}
				childErr := walk(child, childRef, invocation.CTM, invocationPathClips, depth+1, rootOffset, appendPaintOrder(orderPrefix, invocation.Offset))
				clipTracker.ReleaseSnapshot(invocationPathClips)
				if childErr != nil {
					return childErr
				}
			default:
				return wrapError(ErrUnsupported, "display", "BuildPageFormImageDisplayList", fmt.Errorf("XObject /%s has unsupported subtype /%s", invocation.ResourceName, subtype))
			}
		}
		return nil
	}

	for _, root := range roots {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ref, err := resolveFormXObjectReference(d.pdfState.objects, d.pdfState.pageResources[pageIndex], root.ResourceName)
		if err != nil {
			return nil, err
		}
		indirect, err := d.pdfState.objects.ResolveContext(ctx, ref)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err != nil {
			return nil, classifyOpenPDFParseError("form-object", "BuildPageFormImageDisplayList", err)
		}
		stream, ok := indirect.Value.(syntax.Stream)
		if !ok {
			return nil, wrapError(ErrMalformedPDF, "form-object", "BuildPageFormImageDisplayList", fmt.Errorf("XObject /%s is not a stream", root.ResourceName))
		}
		subtype, ok := stream.Dictionary["Subtype"].(syntax.Name)
		if !ok {
			return nil, wrapError(ErrMalformedPDF, "form-object", "BuildPageFormImageDisplayList", fmt.Errorf("XObject /%s has no valid subtype", root.ResourceName))
		}
		if string(subtype) != "Form" {
			continue
		}
		if objectCount >= maxObjects {
			return nil, wrapError(ErrResourceLimit, "display", "BuildPageFormImageDisplayList", fmt.Errorf("XObject count exceeds limit %d", maxObjects))
		}
		formOpts := contentOpts
		if remaining := maxDecoded - usedDecoded; formOpts.MaxDecodedBytes == 0 || formOpts.MaxDecodedBytes > remaining {
			if remaining <= 0 {
				return nil, wrapError(ErrResourceLimit, "display", "BuildPageFormImageDisplayList", fmt.Errorf("Form tree exhausted decoded-byte budget %d", maxDecoded))
			}
			formOpts.MaxDecodedBytes = remaining
		}
		form, err := d.parseFormXObjectValue(ctx, indirect.Value, d.pdfState.pageResources[pageIndex], root.ResourceName, formOpts, "BuildPageFormImageDisplayList")
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err != nil {
			return nil, err
		}
		objectCount++
		if objectCount > maxObjects {
			return nil, wrapError(ErrResourceLimit, "display", "BuildPageFormImageDisplayList", fmt.Errorf("XObject count exceeds limit %d", maxObjects))
		}
		if err := walk(form, ref, root.CTM, nil, 1, root.Offset, []int{root.Offset}); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// BuildPageFormImageDisplayListForDisplayContext emits recursive Form images
// with the page's checked user-to-display transform attached exactly once.
func (d *Document) BuildPageFormImageDisplayListForDisplayContext(ctx context.Context, pageIndex int, contentOpts ContentParseOptions, imageOpts ImageXObjectOptions, maxDepth, maxObjects int) (*display.List, error) {
	return d.buildPageFormImageDisplayListForDisplayContextWithInitialDashEntries(ctx, pageIndex, contentOpts, imageOpts, maxDepth, maxObjects, 0)
}

func (d *Document) buildPageFormImageDisplayListForDisplayContextWithInitialDashEntries(ctx context.Context, pageIndex int, contentOpts ContentParseOptions, imageOpts ImageXObjectOptions, maxDepth, maxObjects, initialDashEntries int) (*display.List, error) {
	return d.buildPageFormImageDisplayListForDisplayContextWithBudgets(ctx, pageIndex, contentOpts, imageOpts, maxDepth, maxObjects, initialDashEntries, 1<<16)
}

func (d *Document) buildPageFormImageDisplayListForDisplayContextWithBudgets(ctx context.Context, pageIndex int, contentOpts ContentParseOptions, imageOpts ImageXObjectOptions, maxDepth, maxObjects, initialDashEntries, maxClipSegments int) (*display.List, error) {
	if maxClipSegments < 0 {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormImageDisplayListForDisplay", fmt.Errorf("clip segment budget cannot be negative"))
	}
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormImageDisplayListForDisplay", fmt.Errorf("nil context"))
	}
	if d == nil {
		return nil, nilDocumentError("display", "BuildPageFormImageDisplayListForDisplay")
	}
	// Honor cancellation before page lookup and display-matrix validation.
	// These checks are cheap individually, but a canceled request must not
	// begin any page-specific work before the delegated builder is reached.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	page, err := d.Page(pageIndex)
	if err != nil {
		return nil, err
	}
	transform, err := page.UserToDisplayMatrixChecked()
	if err != nil {
		return nil, wrapError(ErrMalformedPDF, "display", "BuildPageFormImageDisplayListForDisplay", err)
	}
	list, err := d.buildPageFormImageDisplayListContextWithBudgets(ctx, pageIndex, contentOpts, imageOpts, maxDepth, maxObjects, initialDashEntries, maxClipSegments)
	if err != nil {
		return nil, err
	}
	for i := range list.Commands {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		list.Commands[i].Transform = transform.Mul(list.Commands[i].Transform)
		list.Commands[i].ClipTransform = transform
		if !finiteMatrix(list.Commands[i].Transform) {
			return nil, wrapError(ErrMalformedPDF, "display", "BuildPageFormImageDisplayListForDisplay", fmt.Errorf("image display transform is non-finite"))
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return list, nil
}

// BuildPageFormImageDisplayListForDisplay is the non-cancellable display-space wrapper.
func (d *Document) BuildPageFormImageDisplayListForDisplay(pageIndex int, contentOpts ContentParseOptions, imageOpts ImageXObjectOptions, maxDepth, maxObjects int) (*display.List, error) {
	return d.BuildPageFormImageDisplayListForDisplayContext(context.Background(), pageIndex, contentOpts, imageOpts, maxDepth, maxObjects)
}

// BuildPageFormImageDisplayList is the non-cancellable convenience wrapper.
func (d *Document) BuildPageFormImageDisplayList(pageIndex int, contentOpts ContentParseOptions, imageOpts ImageXObjectOptions, maxDepth, maxObjects int) (*display.List, error) {
	return d.BuildPageFormImageDisplayListContext(context.Background(), pageIndex, contentOpts, imageOpts, maxDepth, maxObjects)
}

// formImageDisplayCommandContext prevents a completed RGBA ownership transfer
// from being retained when cancellation races with Form-image command creation.
func formImageDisplayCommandContext(ctx context.Context, decoded *DecodedImage, ctm geometry.Matrix, clips []display.ClipRegion, rootOffset int, paintOrder []int) (display.Command, bool, error) {
	return formImageDisplayCommandWithContext(ctx, decoded, ctm, clips, rootOffset, paintOrder)
}

// formImageDisplayCommand converts a decoded Form image to a page-user-space
// DisplayList command while preserving the enclosing Form clip stack.
func formImageDisplayCommand(decoded *DecodedImage, ctm geometry.Matrix, clips []display.ClipRegion, rootOffset int, paintOrder []int) (display.Command, bool, error) {
	return formImageDisplayCommandWithContext(context.Background(), decoded, ctm, clips, rootOffset, paintOrder)
}

// formImageDisplayCommandWithContext makes the image ownership transfer and
// both command-owned metadata copies cancellable. If a clip copy is interrupted,
// the transferred image is left unreachable rather than publishing a partial command.
func formImageDisplayCommandWithContext(ctx context.Context, decoded *DecodedImage, ctm geometry.Matrix, clips []display.ClipRegion, rootOffset int, paintOrder []int) (display.Command, bool, error) {
	if ctx == nil { return display.Command{}, false, wrapError(ErrInvalidInput, "display", "BuildPageFormImageDisplayList", fmt.Errorf("nil context")) }
	// The owned-pixel constructor performs the first cancellation check.
	// Avoid checking twice before transfer: a cancellation observed by that
	// constructor must leave decoded.Pixels with the caller, while cancellation
	// after a successful transfer must not retain the decoder's alias.
	if decoded == nil || decoded.Width <= 0 || decoded.Height <= 0 {
		return display.Command{}, false, wrapError(ErrMalformedPDF, "display", "BuildPageFormImageDisplayList", fmt.Errorf("decoded image dimensions are invalid"))
	}
	rgba, err := display.NewRGBAImageFromOwnedPixelsContext(ctx, decoded.Width, decoded.Height, decoded.Pixels, display.RGBAImageOptions{MaxBytes: display.DefaultMaxRGBAImageBytes})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return display.Command{}, false, ctxErr
		}
		return display.Command{}, false, wrapError(ErrResourceLimit, "display", "BuildPageFormImageDisplayList", err)
	}
	decoded.Pixels = nil
	pixelToUser := ctm.Mul(geometry.Matrix{A: 1 / float64(decoded.Width), D: -1 / float64(decoded.Height), F: 1})
	if !finiteMatrix(pixelToUser) {
		return display.Command{}, false, wrapError(ErrMalformedPDF, "display", "BuildPageFormImageDisplayList", fmt.Errorf("image transform is non-finite"))
	}
	if _, ok := pixelToUser.Inverse(); !ok {
		if err := ctx.Err(); err != nil { return display.Command{}, false, err }
		return display.Command{}, false, nil
	}
	corners := [...]geometry.Point{
		pixelToUser.Transform(geometry.Point{}),
		pixelToUser.Transform(geometry.Point{X: float64(decoded.Width)}),
		pixelToUser.Transform(geometry.Point{X: float64(decoded.Width), Y: float64(decoded.Height)}),
		pixelToUser.Transform(geometry.Point{Y: float64(decoded.Height)}),
	}
	bounds := geometry.Rect{Min: geometry.Point{X: math.Inf(1), Y: math.Inf(1)}, Max: geometry.Point{X: math.Inf(-1), Y: math.Inf(-1)}}
	for _, point := range corners {
		if err := ctx.Err(); err != nil { return display.Command{}, false, err }
		if !finitePoint(point) {
			return display.Command{}, false, wrapError(ErrMalformedPDF, "display", "BuildPageFormImageDisplayList", fmt.Errorf("image bounds are non-finite"))
		}
		bounds.Min.X = math.Min(bounds.Min.X, point.X)
		bounds.Min.Y = math.Min(bounds.Min.Y, point.Y)
		bounds.Max.X = math.Max(bounds.Max.X, point.X)
		bounds.Max.Y = math.Max(bounds.Max.Y, point.Y)
	}
	commandClips, err := cloneFormImageClipRegionsContext(ctx, clips)
	if err != nil { return display.Command{}, false, err }
	commandPaintOrder := make([]int, len(paintOrder))
	for i, offset := range paintOrder {
		if err := ctx.Err(); err != nil { return display.Command{}, false, err }
		commandPaintOrder[i] = offset
	}
	if err := ctx.Err(); err != nil { return display.Command{}, false, err }
	return display.Command{
		Kind: display.KindImage, Bounds: bounds, Transform: pixelToUser,
		Image: rgba, ContentOffset: rootOffset, PaintOrder: commandPaintOrder, ActiveClips: commandClips,
		PreserveActiveClips: true,
	}, true, nil
}

// cloneFormImageClipRegionsContext creates the command-owned deep copy of
// flattened clips without allowing a large point buffer to mask cancellation.
func cloneFormImageClipRegionsContext(ctx context.Context, regions []display.ClipRegion) ([]display.ClipRegion, error) {
	if ctx == nil { return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormImageDisplayList", fmt.Errorf("nil context")) }
	if err := ctx.Err(); err != nil { return nil, err }
	out := make([]display.ClipRegion, len(regions))
	for i, region := range regions {
		if err := ctx.Err(); err != nil { return nil, err }
		contours := make([]display.Contour, len(region.Contours))
		for j, contour := range region.Contours {
			if err := ctx.Err(); err != nil { return nil, err }
			points, err := copyGeometryPointsContext(ctx, contour.Points)
			if err != nil { return nil, err }
			contours[j] = display.Contour{Points: points, Closed: contour.Closed}
		}
		out[i] = display.ClipRegion{Contours: contours, EvenOdd: region.EvenOdd}
	}
	return out, nil
}

// consumeFormDecodedByteBudget adds one Form stream's decoded size to the
// traversal-wide budget without allowing signed overflow to bypass the limit.
func consumeFormDecodedByteBudget(used, added, limit int64, operation string) (int64, error) {
	if used < 0 || added < 0 || limit < 0 {
		return used, wrapError(ErrInvalidInput, "display", operation, fmt.Errorf("decoded-byte counts and limit cannot be negative"))
	}
	if used > limit || added > limit-used {
		return used, wrapError(ErrResourceLimit, "display", operation, fmt.Errorf("Form tree exceeds decoded-byte budget %d for operation %s", limit, operation))
	}
	return used + added, nil
}

// formImageClipSnapshotBudgetFits accounts for the temporary flattened clips
// and the independent command-owned deep copy that coexist during emission.
func formImageClipSnapshotBudgetFits(used, added, limit int) bool {
	if used < 0 || added < 0 || limit < 0 || used > limit {
		return false
	}
	remaining := limit - used
	return added <= remaining/2
}
