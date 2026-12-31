package pdf

import (
	"context"
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/geometry"
)

// ImageXObjectInvocation records a Do operator and the CTM active at that
// operator. Resource lookup and image decoding are deliberately separate.
type ImageXObjectInvocation struct {
	ResourceName string
	Offset int
	CTM geometry.Matrix
}

const pageImageInvocationRecordBudget = 1 << 16

// clonePageImageXObjectInvocationsContext grows the retained page invocation
// slice while observing cancellation around the bounded contiguous copy. The
// copy itself is not interruptible; the record ceiling bounds its maximum size.
func clonePageImageXObjectInvocationsContext(ctx context.Context, records []ImageXObjectInvocation, capacity int) ([]ImageXObjectInvocation, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "image", "TracePageImageXObjectInvocations", fmt.Errorf("nil context"))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if capacity < len(records) {
		return nil, wrapError(ErrInvalidInput, "image", "TracePageImageXObjectInvocations", fmt.Errorf("invocation capacity %d is smaller than record count %d", capacity, len(records)))
	}
	out := make([]ImageXObjectInvocation, len(records), capacity)
	copy(out, records)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// TracePageImageXObjectInvocations traces image-placement candidates in page
// content order. It interprets q, Q, and cm so each Do receives the exact CTM
// active at its operator. It does not resolve resources, decode images, or
// interpret Form XObject contents.
func (d *Document) TracePageImageXObjectInvocations(pageIndex int, opts ContentParseOptions) ([]ImageXObjectInvocation, error) {
	return d.TracePageImageXObjectInvocationsContext(context.Background(), pageIndex, opts)
}

// TracePageImageXObjectInvocationsContext is the cancellable variant of
// TracePageImageXObjectInvocations.
func (d *Document) TracePageImageXObjectInvocationsContext(ctx context.Context, pageIndex int, opts ContentParseOptions) ([]ImageXObjectInvocation, error) {
	if ctx == nil { return nil, wrapError(ErrInvalidInput, "image", "TracePageImageXObjectInvocations", fmt.Errorf("nil context")) }
	if err := ctx.Err(); err != nil { return nil, err }
	operations, err := d.ParsePageContentsContext(ctx, pageIndex, opts)
	if err != nil { return nil, err }
	return tracePageImageXObjectInvocationsContext(ctx, operations, opts)
}

func tracePageImageXObjectInvocationsContext(ctx context.Context, operations []ContentOperation, opts ContentParseOptions) ([]ImageXObjectInvocation, error) {
	if ctx == nil { return nil, fmt.Errorf("nil context") }
	if err := ctx.Err(); err != nil { return nil, err }
	maxDepth := opts.MaxGraphicsStateDepth
	if maxDepth == 0 { maxDepth = 256 }
	if maxDepth < 0 {
		return nil, wrapError(ErrInvalidInput, "image", "TracePageImageXObjectInvocations", fmt.Errorf("graphics-state depth cannot be negative"))
	}
	ctm := geometry.Identity()
	stack := make([]geometry.Matrix, 0)
	invocations := make([]ImageXObjectInvocation, 0)
	for _, operation := range operations {
		if err := ctx.Err(); err != nil { return nil, err }
		switch operation.Name {
		case "q":
			if len(operation.Operands) != 0 {
				return nil, graphicsError(operation, "q must not have operands")
			}
			if len(stack) >= maxDepth {
				return nil, wrapError(ErrResourceLimit, "image", "TracePageImageXObjectInvocations", fmt.Errorf("graphics-state stack exceeds limit %d at byte %d", maxDepth, operation.Offset))
			}
			stack = append(stack, ctm)
		case "Q":
			if len(operation.Operands) != 0 {
				return nil, graphicsError(operation, "Q must not have operands")
			}
			if len(stack) == 0 {
				return nil, graphicsError(operation, "graphics-state stack underflow")
			}
			ctm = stack[len(stack)-1]
			stack = stack[:len(stack)-1]
		case "cm":
			if len(operation.Operands) != 6 {
				return nil, graphicsError(operation, "cm requires six numeric operands")
			}
			values := [6]float64{}
			for i, operand := range operation.Operands {
				if operand.Kind != ContentNumber || math.IsNaN(operand.Number) || math.IsInf(operand.Number, 0) {
					return nil, graphicsError(operation, "cm operands must be finite numbers")
				}
				values[i] = operand.Number
			}
			next := ctm.Mul(geometry.Matrix{A: values[0], B: values[1], C: values[2], D: values[3], E: values[4], F: values[5]})
			if !finiteMatrix(next) {
				return nil, graphicsError(operation, "matrix concatenation overflows the current transformation matrix")
			}
			ctm = next
		case "Do":
			if len(operation.Operands) != 1 || operation.Operands[0].Kind != ContentName || len(operation.Operands[0].Bytes) == 0 {
				return nil, graphicsError(operation, "Do requires one non-empty XObject resource name")
			}
			if len(invocations) >= pageImageInvocationRecordBudget {
				return nil, wrapError(ErrResourceLimit, "image", "TracePageImageXObjectInvocations", fmt.Errorf("page image invocation count exceeds limit %d at byte %d", pageImageInvocationRecordBudget, operation.Offset))
			}
			resourceName, err := cloneFormInvocationResourceNameContext(ctx, operation.Operands[0].Bytes)
			if err != nil {
				return nil, err
			}
			if len(invocations) == cap(invocations) {
				nextCapacity := cap(invocations) * 2
				if nextCapacity == 0 {
					nextCapacity = 1
				}
				if nextCapacity > pageImageInvocationRecordBudget {
					nextCapacity = pageImageInvocationRecordBudget
				}
				next, err := clonePageImageXObjectInvocationsContext(ctx, invocations, nextCapacity)
				if err != nil {
					return nil, err
				}
				invocations = next
			}
			invocations = append(invocations, ImageXObjectInvocation{
				ResourceName: resourceName,
				Offset: operation.Offset,
				CTM: ctm,
			})
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(stack) != 0 {
		return nil, wrapError(ErrMalformedPDF, "image", "TracePageImageXObjectInvocations", fmt.Errorf("content ends with %d unbalanced graphics-state saves", len(stack)))
	}
	return invocations, nil
}
