package pdf

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/content"
	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// FormXObject is a parsed Form XObject snapshot. Operations and resource names
// are caller-owned; DecodedBytes reports the decoded stream length.
type FormXObject struct {
	owner *Document
	BBox geometry.Rect
	Matrix geometry.Matrix
	Operations []ContentOperation
	ResourceNames PageResourceNames
	DecodedBytes int
	objectCount int

	// resources is the resolved resource scope used by this Form. It remains
	// private so callers cannot mutate the document's parsed resource graph.
	resources syntax.Dictionary
}

// ParsePageFormXObject parses a named Form XObject using the page's inherited
// resources. A Form's own /Resources dictionary overrides the page resources;
// when omitted, the invoking page resources are inherited.
func (d *Document) ParsePageFormXObject(pageIndex int, resourceName string, opts ContentParseOptions) (*FormXObject, error) {
	return d.ParsePageFormXObjectContext(context.Background(), pageIndex, resourceName, opts)
}

// ParsePageFormXObjectContext is the cancellable variant of
// ParsePageFormXObject.
func (d *Document) ParsePageFormXObjectContext(ctx context.Context, pageIndex int, resourceName string, opts ContentParseOptions) (*FormXObject, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "form", "ParsePageFormXObject", fmt.Errorf("nil context"))
	}
	if d == nil {
		return nil, nilDocumentError("form", "ParsePageFormXObject")
	}
	if resourceName == "" {
		return nil, wrapError(ErrInvalidInput, "form", "ParsePageFormXObject", fmt.Errorf("XObject resource name is empty"))
	}
	maxDecoded := opts.MaxDecodedBytes
	if maxDecoded < 0 || opts.MaxInlineImageBytes < 0 || opts.MaxTokenBytes < 0 || opts.MaxDepth < 0 || opts.MaxOperands < 0 || opts.MaxOperations < 0 || opts.MaxObjects < 0 {
		return nil, wrapError(ErrInvalidInput, "form", "ParsePageFormXObject", fmt.Errorf("Form content parser limits cannot be negative"))
	}
	if maxDecoded == 0 {
		maxDecoded = 64 << 20
	}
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
		return nil, &Error{Code: ErrClosed, Stage: "form", Op: "ParsePageFormXObject", Offset: -1, Object: -1, Page: pageIndex}
	}
	if d.pdfState == nil {
		return nil, wrapError(ErrInvalidInput, "form", "ParsePageFormXObject", fmt.Errorf("document was opened without OpenPDF"))
	}
	if pageIndex < 0 || pageIndex >= len(d.pdfState.pageResources) {
		return nil, wrapError(ErrInvalidInput, "form", "ParsePageFormXObject", fmt.Errorf("page index %d out of range", pageIndex))
	}
	pageResources := d.pdfState.pageResources[pageIndex]
	ref, err := resolveFormXObjectReferenceContext(ctx, d.pdfState.objects, pageResources, resourceName)
	if err != nil {
		return nil, err
	}
	indirect, err := d.pdfState.objects.ResolveContext(ctx, ref)
	if err != nil {
		return nil, classifyOpenPDFParseError("form-object", "ParsePageFormXObject", err)
	}
	return d.parseFormXObjectValue(ctx, indirect.Value, pageResources, resourceName, opts, "ParsePageFormXObject")
}


// parseFormXObjectValue parses a Form stream against the resource scope inherited
// from its caller. Keeping this independent of page indices allows child Forms
// to use their own /Resources dictionaries without re-entering the public,
// page-oriented API (or reacquiring the Document lock).
func (d *Document) parseFormXObjectValue(ctx context.Context, value syntax.Object, inheritedResources syntax.Dictionary, resourceName string, opts ContentParseOptions, op string) (*FormXObject, error) {
	if ctx == nil { return nil, wrapError(ErrInvalidInput, "form", op, fmt.Errorf("nil context")) }
	if opts.MaxDecodedBytes < 0 || opts.MaxInlineImageBytes < 0 || opts.MaxTokenBytes < 0 || opts.MaxDepth < 0 || opts.MaxOperands < 0 || opts.MaxOperations < 0 || opts.MaxObjects < 0 {
		return nil, wrapError(ErrInvalidInput, "form", op, fmt.Errorf("Form content parser limits cannot be negative"))
	}
	if err := ctx.Err(); err != nil { return nil, err }
	maxDecoded := opts.MaxDecodedBytes
	if maxDecoded <= 0 { maxDecoded = 64 << 20 }
	stream, ok := value.(syntax.Stream)
	if !ok {
		return nil, wrapError(ErrMalformedPDF, "form-object", op, fmt.Errorf("XObject /%s resolves to %T, not a stream", resourceName, value))
	}
	if subtype, ok := stream.Dictionary["Subtype"].(syntax.Name); !ok || string(subtype) != "Form" {
		return nil, wrapError(ErrUnsupported, "form-object", op, fmt.Errorf("XObject /%s is not a /Subtype /Form", resourceName))
	}

	bboxObject, err := resolvePDFValueContext(ctx, d.pdfState.objects, stream.Dictionary["BBox"])
	if err != nil {
		return nil, classifyOpenPDFParseError("form-object", op, err)
	}
	bboxArray, ok := bboxObject.(syntax.Array)
	if !ok || len(bboxArray) != 4 {
		return nil, wrapError(ErrMalformedPDF, "form-object", op, fmt.Errorf("Form /BBox must be an array of four numbers"))
	}
	box := [4]float64{}
	for i, item := range bboxArray {
		item, err = resolvePDFValueContext(ctx, d.pdfState.objects, item)
		if err != nil {
			return nil, classifyOpenPDFParseError("form-object", op, err)
		}
		number, ok := item.(syntax.Number)
		if !ok || math.IsNaN(float64(number)) || math.IsInf(float64(number), 0) {
			return nil, wrapError(ErrMalformedPDF, "form-object", op, fmt.Errorf("Form /BBox[%d] must be a finite number", i))
		}
		box[i] = float64(number)
	}
	if box[2] < box[0] || box[3] < box[1] {
		return nil, wrapError(ErrMalformedPDF, "form-object", op, fmt.Errorf("Form /BBox coordinates are reversed"))
	}

	matrix := geometry.Identity()
	if rawMatrix, exists := stream.Dictionary["Matrix"]; exists {
		matrixObject, err := resolvePDFValueContext(ctx, d.pdfState.objects, rawMatrix)
		if err != nil {
			return nil, classifyOpenPDFParseError("form-object", op, err)
		}
		matrixArray, ok := matrixObject.(syntax.Array)
		if !ok || len(matrixArray) != 6 {
			return nil, wrapError(ErrMalformedPDF, "form-object", op, fmt.Errorf("Form /Matrix must be an array of six numbers"))
		}
		values := [6]float64{}
		for i, item := range matrixArray {
			item, err = resolvePDFValueContext(ctx, d.pdfState.objects, item)
			if err != nil {
				return nil, classifyOpenPDFParseError("form-object", op, err)
			}
			number, ok := item.(syntax.Number)
			if !ok || math.IsNaN(float64(number)) || math.IsInf(float64(number), 0) {
				return nil, wrapError(ErrMalformedPDF, "form-object", op, fmt.Errorf("Form /Matrix[%d] must be a finite number", i))
			}
			values[i] = float64(number)
		}
		matrix = geometry.Matrix{A: values[0], B: values[1], C: values[2], D: values[3], E: values[4], F: values[5]}
	}

	resources := inheritedResources
	if rawResources, exists := stream.Dictionary["Resources"]; exists {
		resourceObject, err := resolvePDFValueContext(ctx, d.pdfState.objects, rawResources)
		if err != nil {
			return nil, classifyOpenPDFParseError("form-resources", op, err)
		}
		resources, ok = resourceObject.(syntax.Dictionary)
		if !ok {
			return nil, wrapError(ErrMalformedPDF, "form-resources", op, fmt.Errorf("Form /Resources must resolve to a dictionary"))
		}
	}
	resourceNames, err := pageResourceNames(ctx, d.pdfState.objects, resources)
	if err != nil {
		return nil, classifyOpenPDFParseError("form-resources", op, err)
	}

	// The object resolver already bounds encoded stream bytes. MaxDecodedBytes
	// applies only to the filter output, which may be larger or smaller.
	filters, err := contentFiltersContext(ctx, d.pdfState.objects, stream.Dictionary["Filter"], stream.Dictionary["DecodeParms"])
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) { return nil, err }
		return nil, classifyContentDecodeError(op, err)
	}
	// An unfiltered stream is already its decoded representation. Check this
	// before copying it so the Form API reports a resource limit directly and
	// does not depend on downstream decoder error wrapping.
	if len(filters) == 0 && int64(len(stream.Data)) > maxDecoded {
		return nil, wrapError(ErrResourceLimit, "content", op, fmt.Errorf("%w: input exceeds decoded-byte budget %d", content.ErrDecodedByteLimit, maxDecoded))
	}
	// Keep the decoder's final-buffer lease through parsing and conversion.
	// DecodeWithBudget releases that lease before returning, which would leave
	// the decoded slice briefly unaccounted before a second reservation.
	decoded, releaseDecoded, err := content.DecodeWithBudgetLeaseContext(ctx, stream.Data, filters, maxDecoded, func(n int64) (func(), error) {
		return d.budget.ReserveLease("decoded_bytes", n)
	})
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) { return nil, err }
		return nil, classifyContentDecodeError(op, err)
	}
	if releaseDecoded != nil {
		defer releaseDecoded()
	}
	operations, err := content.ParseContext(ctx, decoded, content.Options{
		MaxTokenBytes: opts.MaxTokenBytes,
		MaxInlineImageBytes: opts.MaxInlineImageBytes,
		MaxDepth: opts.MaxDepth,
		MaxOperands: opts.MaxOperands,
		MaxOperations: opts.MaxOperations,
		MaxObjects: opts.MaxObjects,
	})
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		if errors.Is(err, content.ErrOperationLimit) || errors.Is(err, content.ErrObjectLimit) {
			return nil, wrapError(ErrResourceLimit, "form-content", op, err)
		}
		return nil, wrapError(ErrMalformedPDF, "form-content", op, err)
	}
	out := &FormXObject{
		owner: d,
		BBox: geometry.Rect{Min: geometry.Point{X: box[0], Y: box[1]}, Max: geometry.Point{X: box[2], Y: box[3]}},
		Matrix: matrix,
		ResourceNames: resourceNames,
		DecodedBytes: len(decoded),
		resources: resources,
		Operations: make([]ContentOperation, 0, len(operations)),
	}
	for _, operation := range operations {
		if err := ctx.Err(); err != nil { return nil, err }
		inlineImageData, err := copyInlineImageDataContext(ctx, operation.InlineImageData)
		if err != nil {
			return nil, err
		}
		converted := ContentOperation{Name: operation.Name, Offset: operation.Offset, InlineImageData: inlineImageData}
		for key, item := range operation.InlineImageDictionary {
			if err := ctx.Err(); err != nil { return nil, err }
			value, err := publicContentValueContext(ctx, item)
			if err != nil {
				if ctxErr := ctx.Err(); ctxErr != nil { return nil, ctxErr }
				return nil, wrapError(ErrMalformedPDF, "form-content", op, fmt.Errorf("inline image dictionary key %q: %w", key, err))
			}
			if converted.InlineImageDictionary == nil {
				converted.InlineImageDictionary = make(map[string]ContentValue)
			}
			converted.InlineImageDictionary[key] = value
		}
		for _, operand := range operation.Operands {
			if err := ctx.Err(); err != nil { return nil, err }
			value, err := publicContentValueContext(ctx, operand)
			if err != nil {
				if ctxErr := ctx.Err(); ctxErr != nil { return nil, ctxErr }
				return nil, wrapError(ErrMalformedPDF, "form-content", op, err)
			}
			converted.Operands = append(converted.Operands, value)
		}
		out.Operations = append(out.Operations, converted)
	}
	objectCount, ok, countErr := countFormXObjectContentObjectsContext(ctx, out.Operations)
	if countErr != nil {
		return nil, countErr
	}
	if !ok {
		return nil, wrapError(ErrResourceLimit, "form-content", op, fmt.Errorf("Form content object count overflows int"))
	}
	out.objectCount = objectCount
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}


const formInlineImageCopyChunkSize = 32 << 10

// copyInlineImageDataContext detaches an inline-image payload from parser-owned
// storage while keeping large copies responsive to cancellation.
func copyInlineImageDataContext(ctx context.Context, data []byte) ([]byte, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "form-content", "copyInlineImageDataContext", fmt.Errorf("nil context"))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Allocate the destination once at its exact size. Chunked copy avoids
	// append growth reallocations that could otherwise copy the accumulated
	// payload without observing cancellation.
	copied := make([]byte, len(data))
	for offset := 0; offset < len(data); {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := len(data)
		if remaining := len(data) - offset; remaining > formInlineImageCopyChunkSize {
			end = offset + formInlineImageCopyChunkSize
		}
		copy(copied[offset:end], data[offset:end])
		offset = end
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return copied, nil
}
func countContentValueObjects(value ContentValue) (int, bool) {
	count, ok, _ := countContentValueObjectsContext(context.Background(), value)
	return count, ok
}

// countContentValueObjectsContext counts a nested public content value while
// observing cancellation at every container boundary and child value.
func countContentValueObjectsContext(ctx context.Context, value ContentValue) (int, bool, error) {
	if ctx == nil {
		return 0, false, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}
	count := 1
	add := func(additional int) bool {
		maxInt := int(^uint(0) >> 1)
		if additional < 0 || count > maxInt-additional {
			return false
		}
		count += additional
		return true
	}
	for _, item := range value.Array {
		if err := ctx.Err(); err != nil {
			return 0, false, err
		}
		childCount, ok, err := countContentValueObjectsContext(ctx, item)
		if err != nil {
			return 0, false, err
		}
		if !ok || !add(childCount) {
			return 0, false, nil
		}
	}
	for _, item := range value.Dictionary {
		if err := ctx.Err(); err != nil {
			return 0, false, err
		}
		if !add(1) { // Dictionary key.
			return 0, false, nil
		}
		childCount, ok, err := countContentValueObjectsContext(ctx, item)
		if err != nil {
			return 0, false, err
		}
		if !ok || !add(childCount) {
			return 0, false, nil
		}
	}
	return count, true, nil
}

func countFormXObjectContentObjects(operations []ContentOperation) (int, bool) {
	count, ok, _ := countFormXObjectContentObjectsContext(context.Background(), operations)
	return count, ok
}

// countFormXObjectContentObjectsContext accounts for operation operands and
// inline-image dictionaries without making aggregate budget checks
// uninterruptible after parsing has completed.
func countFormXObjectContentObjectsContext(ctx context.Context, operations []ContentOperation) (int, bool, error) {
	if ctx == nil {
		return 0, false, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}
	count := 0
	add := func(additional int) bool {
		maxInt := int(^uint(0) >> 1)
		if additional < 0 || count > maxInt-additional {
			return false
		}
		count += additional
		return true
	}
	for _, operation := range operations {
		if err := ctx.Err(); err != nil {
			return 0, false, err
		}
		if operation.Name == "BI" && !add(1) { // Inline-image object record.
			return 0, false, nil
		}
		for _, value := range operation.InlineImageDictionary {
			if err := ctx.Err(); err != nil {
				return 0, false, err
			}
			if !add(1) { // Inline-image dictionary key.
				return 0, false, nil
			}
			valueCount, ok, err := countContentValueObjectsContext(ctx, value)
			if err != nil {
				return 0, false, err
			}
			if !ok || !add(valueCount) {
				return 0, false, nil
			}
		}
		for _, value := range operation.Operands {
			if err := ctx.Err(); err != nil {
				return 0, false, err
			}
			valueCount, ok, err := countContentValueObjectsContext(ctx, value)
			if err != nil {
				return 0, false, err
			}
			if !ok || !add(valueCount) {
				return 0, false, nil
			}
		}
	}
	return count, true, nil
}

// parseFormChildXObjectLocked parses a child Form using the parent's resource
// scope. The caller must hold d.mu.RLock and ensure the document is open.
func (d *Document) parseFormChildXObjectLocked(ctx context.Context, parent *FormXObject, resourceName string, opts ContentParseOptions) (*FormXObject, error) {
	if ctx == nil { return nil, wrapError(ErrInvalidInput, "form", "parseFormChildXObjectLocked", fmt.Errorf("nil context")) }
	if d.pdfState == nil { return nil, wrapError(ErrInvalidInput, "form", "parseFormChildXObjectLocked", fmt.Errorf("document was opened without OpenPDF")) }
	if parent == nil { return nil, wrapError(ErrInvalidInput, "form", "parseFormChildXObjectLocked", fmt.Errorf("nil parent Form")) }
	ref, err := resolveFormXObjectReferenceContext(ctx, d.pdfState.objects, parent.resources, resourceName)
	if err != nil { return nil, err }
	indirect, err := d.pdfState.objects.ResolveContext(ctx, ref)
	if err != nil { return nil, classifyOpenPDFParseError("form-object", "parseFormChildXObjectLocked", err) }
	return d.parseFormXObjectValue(ctx, indirect.Value, parent.resources, resourceName, opts, "parseFormChildXObjectLocked")
}


// resolveFormXObjectReference resolves a named XObject in a resource scope.
// It is shared by page-level parsing and subsequent Form-local traversal so
// nested Forms use their own /Resources rather than accidentally falling back
// to the page dictionary.
func resolveFormXObjectReference(objects *syntax.ObjectResolver, resources syntax.Dictionary, resourceName string) (syntax.Reference, error) {
	return resolveFormXObjectReferenceContext(context.Background(), objects, resources, resourceName)
}

func resolveFormXObjectReferenceContext(ctx context.Context, objects *syntax.ObjectResolver, resources syntax.Dictionary, resourceName string) (syntax.Reference, error) {
	if ctx == nil { return syntax.Reference{}, wrapError(ErrInvalidInput, "form-resources", "resolveFormXObjectReferenceContext", fmt.Errorf("nil context")) }
	if err := ctx.Err(); err != nil { return syntax.Reference{}, err }
	if resourceName == "" {
		return syntax.Reference{}, wrapError(ErrInvalidInput, "form-resources", "resolveFormXObjectReference", fmt.Errorf("XObject resource name is empty"))
	}
	if resources == nil {
		return syntax.Reference{}, wrapError(ErrMalformedPDF, "form-resources", "resolveFormXObjectReference", fmt.Errorf("resource scope is nil"))
	}
	categoryObject, err := resolvePDFValueContext(ctx, objects, resources["XObject"])
	if err != nil {
		return syntax.Reference{}, classifyOpenPDFParseError("form-resources", "resolveFormXObjectReference", err)
	}
	category, ok := categoryObject.(syntax.Dictionary)
	if !ok {
		return syntax.Reference{}, wrapError(ErrMalformedPDF, "form-resources", "resolveFormXObjectReference", fmt.Errorf("/XObject resources must be a dictionary"))
	}
	raw, ok := category[resourceName]
	if !ok {
		return syntax.Reference{}, wrapError(ErrInvalidInput, "form-resources", "resolveFormXObjectReference", fmt.Errorf("XObject resource /%s does not exist", resourceName))
	}
	ref, ok := raw.(syntax.Reference)
	if !ok {
		return syntax.Reference{}, wrapError(ErrMalformedPDF, "form-resources", "resolveFormXObjectReference", fmt.Errorf("XObject /%s must be an indirect stream reference", resourceName))
	}
	return ref, nil
}
