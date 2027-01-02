package pdf

import (
	"context"
	"fmt"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/font"
	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// buildPageFormTextDisplayList recursively emits glyph commands from page-
// invoked Form XObjects. Each command keeps the page invocation offset for
// page graphics-state replay and a hierarchical PaintOrder for stream order.
func (d *Document) buildPageFormTextDisplayList(pageIndex int, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, maxSegments int, pageTransform geometry.Matrix) (*display.List, error) {
	return d.buildPageFormTextDisplayListContext(context.Background(), pageIndex, opts, expansion, maxSegments, pageTransform, 32, 10000)
}

func (d *Document) buildPageFormTextDisplayListContext(ctx context.Context, pageIndex int, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, maxSegments int, pageTransform geometry.Matrix, maxDepth, maxObjects int) (*display.List, error) {
	return d.buildPageFormTextDisplayListContextWithDashLedger(ctx, pageIndex, opts, expansion, maxSegments, pageTransform, maxDepth, maxObjects, nil)
}

func (d *Document) buildPageFormTextDisplayListContextWithDashLedger(ctx context.Context, pageIndex int, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, maxSegments int, pageTransform geometry.Matrix, maxDepth, maxObjects int, ledger *pathClipGeometryLedger) (*display.List, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormTextDisplayList", fmt.Errorf("nil context"))
	}
	if d == nil {
		return nil, nilDocumentError("display", "BuildPageFormTextDisplayList")
	}
	if maxDepth < 0 || maxObjects < 0 || opts.Content.MaxDecodedBytes < 0 {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormTextDisplayList", fmt.Errorf("Form limits and decoded-byte budget cannot be negative"))
	}
	if maxDepth == 0 { maxDepth = 32 }
	if maxObjects == 0 { maxObjects = 10000 }
	// Reject pre-canceled requests before tracing page content, then check
	// again afterward to preserve cancellation precedence over trace errors.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	roots, err := d.TracePageImageXObjectInvocationsContext(ctx, pageIndex, opts.Content)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	releaseTask, err := d.budget.AcquireTask(ctx)
	if err != nil { return nil, err }
	defer releaseTask()

	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		return nil, &Error{Code: ErrClosed, Stage: "display", Op: "BuildPageFormTextDisplayList", Offset: -1, Object: -1, Page: pageIndex}
	}
	if d.pdfState == nil {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormTextDisplayList", fmt.Errorf("document was opened without OpenPDF"))
	}
	if pageIndex < 0 || pageIndex >= len(d.pdfState.pageResources) {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormTextDisplayList", fmt.Errorf("page index %d out of range", pageIndex))
	}
	maxDecoded := opts.Content.MaxDecodedBytes
	if maxDecoded == 0 { maxDecoded = 64 << 20 }
	usedDecoded, objectCount := int64(0), 0
	usedGlyphSegments := 0
	usedClipSegments := 0
	activeWorkingClipSegments := 0
	clipLedger := &pathClipGeometryLedger{}
	clipBudget := maxSegments
	if clipBudget == 0 { clipBudget = 1 << 20 }
	visited := make(map[syntax.Reference]bool)
	out := &display.List{}

	var walk func(*FormXObject, syntax.Reference, geometry.Matrix, []PathClipRegion, int, int, []int) error
	walk = func(form *FormXObject, ref syntax.Reference, caller geometry.Matrix, inherited []PathClipRegion, depth, rootOffset int, orderPrefix []int) error {
		if err := ctx.Err(); err != nil { return err }
		if depth > maxDepth {
			return wrapError(ErrResourceLimit, "display", "BuildPageFormTextDisplayList", fmt.Errorf("Form depth exceeds limit %d", maxDepth))
		}
		if visited[ref] {
			return wrapError(ErrMalformedPDF, "form", "BuildPageFormTextDisplayList", fmt.Errorf("cyclic Form reference %d %d R", ref.ObjectNumber, ref.Generation))
		}
		visited[ref] = true
		defer delete(visited, ref)
		objectCount++
		if objectCount > maxObjects {
			return wrapError(ErrResourceLimit, "display", "BuildPageFormTextDisplayList", fmt.Errorf("Form object count exceeds limit %d", maxObjects))
		}
		usedDecoded, err = consumeFormDecodedByteBudget(usedDecoded, int64(form.DecodedBytes), maxDecoded, "BuildPageFormTextDisplayList")
		if err != nil {
			return err
		}

		formBBox, err := formBBoxPathClip(form, caller)
		if err != nil { return err }
		formInitialClips, err := pathClipRegionReferencesWithLedger(inherited, formBBox, clipLedger)
		if err != nil { return err }
		releaseInitialClips := func() { clipLedger.releaseResources(len(formBBox.Segments), len(formInitialClips)) }
		paths, err := form.tracePathsWithInitialClipsAndLedgerContext(ctx, caller, formInitialClips, opts.Content.MaxGraphicsStateDepth, clipLedger)
		if err != nil { releaseInitialClips(); return err }
		defer func() {
			clipLedger.releaseResources(pathPaintGeometrySegmentCount(paths), pathPaintGeometryDescriptorCount(paths))
			clipLedger.releaseDashEntries(pathPaintDashEntryCount(paths))
		}()
		clipTracker, err := newPathClipStateTrackerWithLedgerContext(ctx, form.Operations, paths, opts.Content.MaxGraphicsStateDepth, formInitialClips, clipLedger)
		if err != nil { releaseInitialClips(); return err }
		releaseInitialClips()
		defer clipTracker.Close()
		// The flattened inherited clip list is a temporary working snapshot
		// kept alive while this Form's commands and nested invocations are
		// processed. Bound and charge it in addition to command-owned copies.
		availableClipSegments := clipBudget - usedGlyphSegments - usedClipSegments - activeWorkingClipSegments
		if availableClipSegments < 1 { availableClipSegments = 1 }
		inheritedDisplayClips, err := displayClipRegionsFromPathClips(inherited, 0.1, availableClipSegments)
		if err != nil { return err }
		workingClipSegments := displayClipRegionsSegmentCount(inheritedDisplayClips)
		if _, err := consumeFormTextClipSnapshotBudget(usedGlyphSegments, usedClipSegments, activeWorkingClipSegments, workingClipSegments, clipBudget); err != nil {
			return wrapError(ErrResourceLimit, "display", "BuildPageFormTextDisplayList", fmt.Errorf("Form tree working clip snapshots exceed segment budget %d: %w", clipBudget, err))
		}
		activeWorkingClipSegments += workingClipSegments
		defer func() { activeWorkingClipSegments -= workingClipSegments }()
		// Bound this Form's temporary text list by the page-tree budget still
		// available after previously emitted glyphs, clip snapshots, and active
		// ancestor working snapshots. The standalone builder otherwise applies
		// its own full default to every recursive Form before the tree-wide
		// accounting below can reject the result.
		remainingBuildSegments, err := remainingFormTextGeometryBudget(usedGlyphSegments, usedClipSegments, activeWorkingClipSegments, clipBudget)
		if err != nil {
			return wrapError(ErrResourceLimit, "display", "BuildPageFormTextDisplayList", fmt.Errorf("Form tree has no remaining text geometry budget: %w", err))
		}
		// Zero means "use default" to the public builder; use a one-segment
		// sentinel when the tree is exactly at budget so empty Forms still work.
		// Any actual geometry is checked against the exact remaining budget
		// before it is retained in the page result.
		if remainingBuildSegments == 0 {
			remainingBuildSegments = 1
		}
		// BuildFormTextDisplayList resolves fonts through Document methods
		// that acquire the read lock themselves. Drop this traversal's read
		// lock around that call to avoid recursive RWMutex read-lock deadlocks
		// when a writer is waiting.
		d.mu.RUnlock()
		local, err := d.buildFormTextDisplayListWithDashLedger(form, caller, opts, expansion, remainingBuildSegments, ledger)
		d.mu.RLock()
		if d.closed {
			return &Error{Code: ErrClosed, Stage: "display", Op: "BuildPageFormTextDisplayList", Offset: -1, Object: -1, Page: pageIndex}
		}
		if err != nil { return err }
		invocations, err := form.traceInvocationsWithinBudgetContext(ctx, caller, opts.Content.MaxGraphicsStateDepth, formInvocationRecordBudget)
		if err != nil { return err }

		// Both builders emit content-ordered streams. Merge them lazily so
		// ignored Image invocations never occupy temporary event storage.
		commandIndex, invocationIndex := 0, 0
		for commandIndex < len(local.Commands) || invocationIndex < len(invocations) {
			if err := ctx.Err(); err != nil { return err }
			item, nextCommandIndex, nextInvocationIndex := nextFormDisplayEvent(local.Commands, invocations, commandIndex, invocationIndex)
			commandIndex, invocationIndex = nextCommandIndex, nextInvocationIndex
			if item.command != nil {
				command := *item.command
				command.ContentOffset = rootOffset
				command.PaintOrder = appendPaintOrder(orderPrefix, item.offset)
				command.Transform = pageTransform
				command.PreserveActiveClips = true

				// Preflight all geometry charges before cloning inherited clips.
				// The local Form builder already accounts for its own BBox and
				// text-clip snapshots; this traversal adds ancestor clip copies
				// owned by each emitted command.
				nextGlyphSegments := usedGlyphSegments
				inheritedClipSegments := 0
				switch command.Kind {
				case display.KindText:
					if command.Glyph != nil {
						nextGlyphSegments, err = consumeFormGlyphSegmentBudget(usedGlyphSegments, len(command.Glyph.Segments), maxSegments)
						if err != nil { return err }
						inheritedClipSegments = displayClipRegionsSegmentCount(inheritedDisplayClips)
					}
				case display.KindPath:
					if command.Path != nil {
						inheritedClipSegments = displayClipRegionsSegmentCount(inheritedDisplayClips)
					}
				}
				nextClipSegments, err := consumeFormTextClipSnapshotBudget(nextGlyphSegments, usedClipSegments, activeWorkingClipSegments, formTextCommandRetainedClipSegmentCount(command), clipBudget)
				if err != nil {
					return wrapError(ErrResourceLimit, "display", "BuildPageFormTextDisplayList", fmt.Errorf("Form tree retained clip geometry exceeds segment budget %d: %w", clipBudget, err))
				}
				nextClipSegments, err = consumeFormTextClipSnapshotBudget(nextGlyphSegments, nextClipSegments, activeWorkingClipSegments, inheritedClipSegments, clipBudget)
				if err != nil {
					return wrapError(ErrResourceLimit, "display", "BuildPageFormTextDisplayList", fmt.Errorf("Form tree inherited clip snapshots exceed segment budget %d: %w", clipBudget, err))
				}

				// Only after both checks succeed do we deep-copy the ancestor
				// clips into this command's independently retained snapshot.
				switch command.Kind {
				case display.KindText:
					if command.Glyph != nil {
						command.Glyph.ActiveClips = prependClonedDisplayClipRegions(inheritedDisplayClips, command.Glyph.ActiveClips)
					}
				case display.KindPath:
					if command.Path != nil {
						command.Path.ActiveClips = prependClonedDisplayClipRegions(inheritedDisplayClips, command.Path.ActiveClips)
					}
				}
				usedGlyphSegments = nextGlyphSegments
				usedClipSegments = nextClipSegments
				out.Append(command)
				// The command now owns the local geometry and clip buffers. Drop
				// the temporary-list slot so it cannot retain a second reference
				// while recursive Form traversal continues.
				*item.command = display.Command{}
				continue
			}

			childRef, err := resolveFormXObjectReferenceContext(ctx, d.pdfState.objects, form.resources, item.invocation.ResourceName)
			if err != nil { return err }
			indirect, err := d.pdfState.objects.ResolveContext(ctx, childRef)
			if err != nil { return classifyOpenPDFParseError("form-object", "BuildPageFormTextDisplayList", err) }
			stream, ok := indirect.Value.(syntax.Stream)
			if !ok { return wrapError(ErrMalformedPDF, "form-object", "BuildPageFormTextDisplayList", fmt.Errorf("XObject /%s is not a stream", item.invocation.ResourceName)) }
			subtype, ok := stream.Dictionary["Subtype"].(syntax.Name)
			if !ok { return wrapError(ErrMalformedPDF, "form-object", "BuildPageFormTextDisplayList", fmt.Errorf("XObject /%s has no valid subtype", item.invocation.ResourceName)) }
			if string(subtype) != "Form" {
				if string(subtype) == "Image" { continue }
				return wrapError(ErrUnsupported, "display", "BuildPageFormTextDisplayList", fmt.Errorf("XObject /%s has unsupported subtype /%s", item.invocation.ResourceName, subtype))
			}
			if depth >= maxDepth {
				return wrapError(ErrResourceLimit, "display", "BuildPageFormTextDisplayList", fmt.Errorf("Form nesting exceeds limit %d", maxDepth))
			}
			if visited[childRef] {
				return wrapError(ErrMalformedPDF, "form", "BuildPageFormTextDisplayList", fmt.Errorf("cyclic Form reference %d %d R", childRef.ObjectNumber, childRef.Generation))
			}
			remaining := maxDecoded - usedDecoded
			if remaining <= 0 {
				return wrapError(ErrResourceLimit, "display", "BuildPageFormTextDisplayList", fmt.Errorf("Form tree exhausted decoded-byte budget %d", maxDecoded))
			}
			childOpts := opts.Content
			childOpts.MaxDecodedBytes = remaining
			child, err := d.parseFormXObjectValue(ctx, indirect.Value, form.resources, item.invocation.ResourceName, childOpts, "BuildPageFormTextDisplayList")
			if err != nil { return err }
			childInherited, err := clipTracker.SnapshotAt(item.invocation.Offset)
			if err != nil { return err }
			childErr := walk(child, childRef, item.invocation.CTM, childInherited, depth+1, rootOffset, appendPaintOrder(orderPrefix, item.invocation.Offset))
			clipTracker.ReleaseSnapshot(childInherited)
			if childErr != nil { return childErr }
		}
		return nil
	}

	for _, root := range roots {
		if err := ctx.Err(); err != nil { return nil, err }
		ref, err := resolveFormXObjectReferenceContext(ctx, d.pdfState.objects, d.pdfState.pageResources[pageIndex], root.ResourceName)
		if err != nil { return nil, err }
		indirect, err := d.pdfState.objects.ResolveContext(ctx, ref)
		if err != nil { return nil, classifyOpenPDFParseError("form-object", "BuildPageFormTextDisplayList", err) }
		stream, ok := indirect.Value.(syntax.Stream)
		if !ok { return nil, wrapError(ErrMalformedPDF, "form-object", "BuildPageFormTextDisplayList", fmt.Errorf("XObject /%s is not a stream", root.ResourceName)) }
		subtype, ok := stream.Dictionary["Subtype"].(syntax.Name)
		if !ok { return nil, wrapError(ErrMalformedPDF, "form-object", "BuildPageFormTextDisplayList", fmt.Errorf("XObject /%s has no valid subtype", root.ResourceName)) }
		if string(subtype) != "Form" { continue }
		formOpts := opts.Content
		remaining := maxDecoded-usedDecoded
		if remaining <= 0 { return nil, wrapError(ErrResourceLimit, "display", "BuildPageFormTextDisplayList", fmt.Errorf("Form tree exhausted decoded-byte budget %d", maxDecoded)) }
		if formOpts.MaxDecodedBytes == 0 || int64(formOpts.MaxDecodedBytes) > remaining { formOpts.MaxDecodedBytes = remaining }
		form, err := d.parseFormXObjectValue(ctx, indirect.Value, d.pdfState.pageResources[pageIndex], root.ResourceName, formOpts, "BuildPageFormTextDisplayList")
		if err != nil { return nil, err }
		if err := walk(form, ref, root.CTM, nil, 1, root.Offset, []int{root.Offset}); err != nil { return nil, err }
	}
	// A cancellation racing with the final root traversal must not return a
	// successful (possibly empty) DisplayList after all per-root checks finish.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// consumeFormGlyphSegmentBudget enforces one glyph-outline segment budget across
// every Form visited by a page traversal. Per-Form text builders have their own
// limits; this shared counter prevents nested Forms from multiplying that limit.
func consumeFormGlyphSegmentBudget(used, added, maxSegments int) (int, error) {
	if used < 0 || added < 0 || maxSegments < 0 {
		return used, wrapError(ErrInvalidInput, "display", "BuildPageFormTextDisplayList", fmt.Errorf("glyph segment counts and limit cannot be negative"))
	}
	if maxSegments == 0 {
		maxSegments = 1 << 20
	}
	if used > maxSegments || added > maxSegments-used {
		return used, wrapError(ErrResourceLimit, "display", "BuildPageFormTextDisplayList", fmt.Errorf("Form tree glyph outlines exceed segment budget %d", maxSegments))
	}
	return used + added, nil
}


// formTextCommandRetainedClipSegmentCount counts clip geometry retained by one
// emitted Form text command, including active clip snapshots and deferred text
// clipping paths. Glyph outlines are accounted separately.
func formTextCommandRetainedClipSegmentCount(command display.Command) int {
	count := 0
	switch command.Kind {
	case display.KindText:
		if command.Glyph != nil {
			count += displayClipRegionsSegmentCount(command.Glyph.ActiveClips)
		}
	case display.KindPath:
		if command.Path != nil {
			if command.Path.TextClip {
				count += displayContourSegmentCount(command.Path.Contours)
			}
			count += displayClipRegionsSegmentCount(command.Path.ActiveClips)
		}
	case display.KindImage:
		count += displayClipRegionsSegmentCount(command.ActiveClips)
	}
	return count
}


// prependClonedDisplayClipRegions clones inherited clips into one destination
// and transfers the already-owned local clips by descriptor. The caller must
// clear the source command slot after transferring the command to its output.
func prependClonedDisplayClipRegions(inherited, local []display.ClipRegion) []display.ClipRegion {
	out := make([]display.ClipRegion, len(inherited)+len(local))
	for i, region := range inherited {
		out[i] = display.ClipRegion{Contours: cloneDisplayContours(region.Contours), EvenOdd: region.EvenOdd}
	}
	copy(out[len(inherited):], local)
	return out
}

// remainingFormTextGeometryBudget returns the page-tree allowance available
// to the next temporary Form text list after all currently live geometry.
func remainingFormTextGeometryBudget(usedGlyph, emittedClips, workingClips, limit int) (int, error) {
	if workingClips < 0 {
		return 0, wrapError(ErrInvalidInput, "display", "FormTextBuildBudget", fmt.Errorf("working clip segment count cannot be negative"))
	}
	usedClips, err := consumeTextDisplayGeometryBudget(usedGlyph, emittedClips, workingClips, limit)
	if err != nil {
		return 0, err
	}
	return limit - usedGlyph - usedClips, nil
}

// consumeFormTextClipSnapshotBudget accounts for emitted command snapshots,
// active per-Form flattened working snapshots, and the next retained addition.
func consumeFormTextClipSnapshotBudget(usedGlyph, emittedClips, workingClips, added, limit int) (int, error) {
	if workingClips < 0 {
		return emittedClips, wrapError(ErrInvalidInput, "display", "FormTextClipBudget", fmt.Errorf("working clip segment count cannot be negative"))
	}
	workingTotal, err := consumeTextDisplayGeometryBudget(usedGlyph, emittedClips, workingClips, limit)
	if err != nil {
		return emittedClips, err
	}
	total, err := consumeTextDisplayGeometryBudget(usedGlyph, workingTotal, added, limit)
	if err != nil {
		return emittedClips, err
	}
	return total - workingClips, nil
}
