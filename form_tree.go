package pdf

import (
	"context"
	"fmt"

	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// FormXObjectClip describes one enclosing Form's invocation-time /BBox clip.
type FormXObjectClip struct {
	BBox geometry.Rect
	Transform geometry.Matrix
}

// FormXObjectTreeInvocation records a page or nested Form Do invocation.
// ClipBBox and ClipTransform describe the nearest enclosing Form clip for
// compatibility. Clips retains every enclosing Form clip from outermost to
// innermost so nested Forms cannot discard an ancestor's clipping constraint.
type FormXObjectTreeInvocation struct {
	ResourceName  string
	Subtype       string
	Offset        int
	Depth         int
	CTM           geometry.Matrix
	ClipBBox      geometry.Rect
	ClipTransform geometry.Matrix
	Clips         []FormXObjectClip
}

const (
	formXObjectTreeClipDescriptorBudget = 1 << 16
	formXObjectTreeOperationRecordBudget = 1 << 16
	formXObjectTreeObjectBudget = 1 << 20
)

// reserveFormXObjectTreeClipDescriptors performs subtraction-based accounting
// before allocating invocation-time copies of inherited Form clips.
func reserveFormXObjectTreeClipDescriptors(used, additional, limit int) (int, bool) {
	if used < 0 {
		return 0, false
	}
	if additional < 0 || limit < 0 || used > limit || additional > limit-used {
		return used, false
	}
	return used + additional, true
}

// reserveFormXObjectTreeOperationRecords accounts for the capacities of Form
// operation slices retained by active recursive frames.
func reserveFormXObjectTreeOperationRecords(used, additional, limit int) (int, bool) {
	if used < 0 {
		return 0, false
	}
	if additional < 0 || limit < 0 || used > limit || additional > limit-used {
		return used, false
	}
	return used + additional, true
}

// formXObjectTreeParseOperationLimit reserves room for both the parser's
// temporary operation slice and the converted Form operation slice. During
// conversion both slices are live, and each can have capacity up to the
// parser's MaxOperations limit.
func formXObjectTreeParseOperationLimit(remaining int) (int, bool) {
	if remaining < 2 {
		return 0, false
	}
	return remaining / 2, true
}


// reserveFormXObjectTreeObjects accounts for retained public content values
// across active recursive Form frames.
func reserveFormXObjectTreeObjects(used, additional, limit int) (int, bool) {
	if used < 0 {
		return 0, false
	}
	if additional < 0 || limit < 0 || used > limit || additional > limit-used {
		return used, false
	}
	return used + additional, true
}

// formXObjectTreeParseObjectLimit reserves room for the parser's temporary
// syntax-object graph and the converted public ContentValue graph.
func formXObjectTreeParseObjectLimit(remaining int) (int, bool) {
	if remaining < 2 {
		return 0, false
	}
	return remaining / 2, true
}

func cloneFormXObjectClips(clips []FormXObjectClip) []FormXObjectClip {
	if len(clips) == 0 {
		return nil
	}
	out := make([]FormXObjectClip, len(clips))
	copy(out, clips)
	return out
}

func appendFormXObjectTreeInvocation(out []FormXObjectTreeInvocation, invocation FormXObjectTreeInvocation, maxObjects int) []FormXObjectTreeInvocation {
	if len(out) == cap(out) {
		nextCapacity := cap(out) * 2
		if nextCapacity == 0 {
			nextCapacity = 1
		}
		if nextCapacity > maxObjects {
			nextCapacity = maxObjects
		}
		grown := make([]FormXObjectTreeInvocation, len(out), nextCapacity)
		copy(grown, out)
		out = grown
	}
	return append(out, invocation)
}

// TracePageXObjectTree recursively traces page XObjects through Form-local
// resource scopes. Form BBox clipping is retained on child invocation records;
// this method traces placement and resources but does not paint commands.
func (d *Document) TracePageXObjectTree(ctx context.Context, pageIndex int, opts ContentParseOptions, maxDepth, maxObjects int) ([]FormXObjectTreeInvocation, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "form", "TracePageXObjectTree", fmt.Errorf("nil context"))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d == nil {
		return nil, nilDocumentError("form", "TracePageXObjectTree")
	}
	maxDepth, maxObjects, err := normalizeFormTraversalLimits(maxDepth, maxObjects)
	if err != nil {
		return nil, wrapError(ErrInvalidInput, "form", "TracePageXObjectTree", err)
	}
	if opts.MaxDecodedBytes < 0 {
		return nil, wrapError(ErrInvalidInput, "form", "TracePageXObjectTree", fmt.Errorf("decoded-byte budget cannot be negative"))
	}
	roots, err := d.TracePageImageXObjectInvocationsContext(ctx, pageIndex, opts)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Root page-content decoding owns its own task slot and releases it before
	// returning. Keep a separate slot for recursive Form decoding and tracing;
	// otherwise nested streams bypass the document-wide concurrency ceiling.
	releaseTask, err := d.budget.AcquireTask(ctx)
	if err != nil {
		return nil, err
	}
	defer releaseTask()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		return nil, &Error{Code: ErrClosed, Stage: "form", Op: "TracePageXObjectTree", Offset: -1, Object: -1, Page: pageIndex}
	}
	if d.pdfState == nil {
		return nil, wrapError(ErrInvalidInput, "form", "TracePageXObjectTree", fmt.Errorf("document was opened without OpenPDF"))
	}
	if pageIndex < 0 || pageIndex >= len(d.pdfState.pageResources) {
		return nil, wrapError(ErrInvalidInput, "form", "TracePageXObjectTree", fmt.Errorf("page index %d out of range", pageIndex))
	}
	maxDecoded := opts.MaxDecodedBytes
	if maxDecoded == 0 {
		maxDecoded = 64 << 20
	}
	resources := d.pdfState.pageResources[pageIndex]
	usedDecoded := int64(0)
	visited := make(map[syntax.Reference]bool)
	objectCount := 0
	clipDescriptors := 0
	activeInvocationCapacity := 0
	activeOperationCapacity := 0
	activeObjectCount := 0
	out := make([]FormXObjectTreeInvocation, 0, min(len(roots), maxObjects))

	var walk func(syntax.Dictionary, string, int, int, geometry.Matrix, int, geometry.Rect, geometry.Matrix, []FormXObjectClip) error
	walk = func(scope syntax.Dictionary, name string, offset, depth int, ctm geometry.Matrix, formStackDepth int, clipBBox geometry.Rect, clipTransform geometry.Matrix, clips []FormXObjectClip) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth > maxDepth {
			return wrapError(ErrResourceLimit, "form", "TracePageXObjectTree", fmt.Errorf("Form tree depth exceeds limit %d", maxDepth))
		}
		objectCount++
		if objectCount > maxObjects {
			return wrapError(ErrResourceLimit, "form", "TracePageXObjectTree", fmt.Errorf("Form tree object count exceeds limit %d", maxObjects))
		}
		ref, err := resolveFormXObjectReferenceContext(ctx, d.pdfState.objects, scope, name)
		if err != nil {
			return err
		}
		indirect, err := d.pdfState.objects.ResolveContext(ctx, ref)
		if err != nil {
			return classifyOpenPDFParseError("form-object", "TracePageXObjectTree", err)
		}
		stream, ok := indirect.Value.(syntax.Stream)
		if !ok {
			return wrapError(ErrMalformedPDF, "form-object", "TracePageXObjectTree", fmt.Errorf("XObject /%s resolves to %T, not a stream", name, indirect.Value))
		}
		subtype, ok := stream.Dictionary["Subtype"].(syntax.Name)
		if !ok {
			return wrapError(ErrMalformedPDF, "form-object", "TracePageXObjectTree", fmt.Errorf("XObject /%s has no valid /Subtype", name))
		}
		clipDescriptors, ok = reserveFormXObjectTreeClipDescriptors(clipDescriptors, len(clips), formXObjectTreeClipDescriptorBudget)
		if !ok {
			return wrapError(ErrResourceLimit, "form", "TracePageXObjectTree", fmt.Errorf("Form tree retained clip descriptors exceed limit %d", formXObjectTreeClipDescriptorBudget))
		}
		out = appendFormXObjectTreeInvocation(out, FormXObjectTreeInvocation{
			ResourceName: name, Subtype: string(subtype), Offset: offset, Depth: depth,
			CTM: ctm, ClipBBox: clipBBox, ClipTransform: clipTransform,
			Clips: cloneFormXObjectClips(clips),
		}, maxObjects)
		if string(subtype) != "Form" {
			return nil
		}
		if visited[ref] {
			return wrapError(ErrMalformedPDF, "form", "TracePageXObjectTree", fmt.Errorf("cyclic Form XObject reference %d %d R", ref.ObjectNumber, ref.Generation))
		}
		if formStackDepth >= maxDepth {
			return wrapError(ErrResourceLimit, "form", "TracePageXObjectTree", fmt.Errorf("Form nesting exceeds limit %d", maxDepth))
		}
		remaining := maxDecoded - usedDecoded
		if remaining <= 0 {
			return wrapError(ErrResourceLimit, "form", "TracePageXObjectTree", fmt.Errorf("Form tree exhausted decoded-byte budget %d before parsing another Form", maxDecoded))
		}
		childOpts := opts
		childOpts.MaxDecodedBytes = remaining
		if childOpts.MaxOperations >= 0 {
			remainingOperationRecords := formXObjectTreeOperationRecordBudget - activeOperationCapacity
			parseOperationLimit, ok := formXObjectTreeParseOperationLimit(remainingOperationRecords)
			if !ok {
				return wrapError(ErrResourceLimit, "form", "TracePageXObjectTree", fmt.Errorf("Form tree has insufficient operation-record budget for parser conversion within limit %d", formXObjectTreeOperationRecordBudget))
			}
			if childOpts.MaxOperations == 0 || childOpts.MaxOperations > parseOperationLimit {
				childOpts.MaxOperations = parseOperationLimit
			}
		}
		if childOpts.MaxObjects >= 0 {
			remainingObjects := formXObjectTreeObjectBudget - activeObjectCount
			parseObjectLimit, ok := formXObjectTreeParseObjectLimit(remainingObjects)
			if !ok {
				return wrapError(ErrResourceLimit, "form", "TracePageXObjectTree", fmt.Errorf("Form tree has insufficient content-object budget for parser conversion within limit %d", formXObjectTreeObjectBudget))
			}
			if childOpts.MaxObjects == 0 || childOpts.MaxObjects > parseObjectLimit {
				childOpts.MaxObjects = parseObjectLimit
			}
		}
		form, err := d.parseFormXObjectValue(ctx, indirect.Value, scope, name, childOpts, "TracePageXObjectTree")
		if err != nil {
			return err
		}
		nextOperationCapacity, fits := reserveFormXObjectTreeOperationRecords(activeOperationCapacity, cap(form.Operations), formXObjectTreeOperationRecordBudget)
		if !fits {
			return wrapError(ErrResourceLimit, "form", "TracePageXObjectTree", fmt.Errorf("Form tree active operation records exceed limit %d", formXObjectTreeOperationRecordBudget))
		}
		nextObjectCount, fits := reserveFormXObjectTreeObjects(activeObjectCount, form.objectCount, formXObjectTreeObjectBudget)
		if !fits {
			return wrapError(ErrResourceLimit, "form", "TracePageXObjectTree", fmt.Errorf("Form tree retained content objects exceed limit %d", formXObjectTreeObjectBudget))
		}
		operationCapacity := cap(form.Operations)
		activeOperationCapacity = nextOperationCapacity
		defer func() { activeOperationCapacity -= operationCapacity }()
		objectCount := form.objectCount
		activeObjectCount = nextObjectCount
		defer func() { activeObjectCount -= objectCount }()
		usedDecoded += int64(form.DecodedBytes)
		if usedDecoded > maxDecoded {
			return wrapError(ErrResourceLimit, "form", "TracePageXObjectTree", fmt.Errorf("Form tree exceeds decoded-byte budget %d", maxDecoded))
		}
		visited[ref] = true
		defer delete(visited, ref)
		remainingInvocations := formInvocationRecordBudget - activeInvocationCapacity
		children, err := form.traceInvocationsWithinBudgetContext(ctx, ctm, opts.MaxGraphicsStateDepth, remainingInvocations)
		if err != nil {
			return err
		}
		childInvocationCapacity := cap(children)
		activeInvocationCapacity += childInvocationCapacity
		defer func() { activeInvocationCapacity -= childInvocationCapacity }()
		childClipCount := len(clips) + 1
		clipDescriptors, ok = reserveFormXObjectTreeClipDescriptors(clipDescriptors, childClipCount, formXObjectTreeClipDescriptorBudget)
		if !ok {
			return wrapError(ErrResourceLimit, "form", "TracePageXObjectTree", fmt.Errorf("Form tree live clip descriptors exceed limit %d", formXObjectTreeClipDescriptorBudget))
		}
		childClips := make([]FormXObjectClip, childClipCount)
		copy(childClips, clips)
		childClips[len(clips)] = FormXObjectClip{BBox: form.BBox, Transform: ctm.Mul(form.Matrix)}
		defer func() { clipDescriptors -= childClipCount }()
		for _, child := range children {
			if err := walk(form.resources, child.ResourceName, child.Offset, depth+1, child.CTM, formStackDepth+1, child.ClipBBox, child.ClipTransform, childClips); err != nil {
				return err
			}
		}
		return nil
	}

	for _, root := range roots {
		if err := walk(resources, root.ResourceName, root.Offset, 1, root.CTM, 0, geometry.Rect{}, geometry.Identity(), nil); err != nil {
			return nil, err
		}
	}
	return out, nil
}
