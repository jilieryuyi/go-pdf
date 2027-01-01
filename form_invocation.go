package pdf

import (
	"context"
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/geometry"
)

// FormXObjectInvocation records a nested Do operator in a parsed Form stream.
// CTM includes the caller transform, Form /Matrix, and Form-local cm state.
// ClipBBox is expressed in Form coordinates; ClipTransform maps it into the
// caller's user space. The pair represents the Form's invocation-time clip,
// which remains fixed while the Form content changes its CTM.
type FormXObjectInvocation struct {
	ResourceName  string
	Offset        int
	CTM           geometry.Matrix
	ClipBBox      geometry.Rect
	ClipTransform geometry.Matrix
}

const formInvocationRecordBudget = 1 << 16

// cloneFormInvocationResourceNameContext detaches a resource name and checks
// cancellation immediately before and after the contiguous byte-to-string copy.
// The runtime copy itself is not interruptible.
func cloneFormInvocationResourceNameContext(ctx context.Context, value []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	name := string(value)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return name, nil
}

// cloneFormXObjectInvocationsContext grows the retained invocation slice while
// observing cancellation around the bounded contiguous copy. The copy itself
// is not interruptible; the record ceiling bounds its maximum size.
func cloneFormXObjectInvocationsContext(ctx context.Context, records []FormXObjectInvocation, capacity int) ([]FormXObjectInvocation, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "form", "TraceInvocations", fmt.Errorf("nil context"))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if capacity < len(records) {
		return nil, wrapError(ErrInvalidInput, "form", "TraceInvocations", fmt.Errorf("invocation capacity %d is smaller than record count %d", capacity, len(records)))
	}
	out := make([]FormXObjectInvocation, len(records), capacity)
	copy(out, records)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// TraceInvocations interprets the Form-local q, Q, cm, and Do operators.
// It is a bounded placement-tracing primitive: resource lookup, nested Form
// expansion, painting, and clipping are intentionally performed by higher
// layers. A zero stack limit selects the conservative default of 256;
// invocation records are independently capped by formInvocationRecordBudget.

func (f *FormXObject) TraceInvocations(callerCTM geometry.Matrix, maxGraphicsStateDepth int) ([]FormXObjectInvocation, error) {
	return f.traceInvocationsWithinBudget(callerCTM, maxGraphicsStateDepth, formInvocationRecordBudget)
}

func (f *FormXObject) traceInvocationsWithinBudget(callerCTM geometry.Matrix, maxGraphicsStateDepth, maxInvocations int) ([]FormXObjectInvocation, error) {
	return f.traceInvocationsWithinBudgetContext(context.Background(), callerCTM, maxGraphicsStateDepth, maxInvocations)
}

func (f *FormXObject) traceInvocationsWithinBudgetContext(ctx context.Context, callerCTM geometry.Matrix, maxGraphicsStateDepth, maxInvocations int) ([]FormXObjectInvocation, error) {
	if ctx == nil { return nil, wrapError(ErrInvalidInput, "form", "TraceInvocations", fmt.Errorf("nil context")) }
	if err := ctx.Err(); err != nil { return nil, err }
	if f == nil {
		return nil, wrapError(ErrInvalidInput, "form", "TraceInvocations", fmt.Errorf("nil Form XObject"))
	}
	if !finiteFormMatrix(callerCTM) || !finiteFormMatrix(f.Matrix) {
		return nil, wrapError(ErrInvalidInput, "form", "TraceInvocations", fmt.Errorf("caller and Form matrices must be finite"))
	}
	if !finiteRect(f.BBox) {
		return nil, wrapError(ErrMalformedPDF, "form", "TraceInvocations", fmt.Errorf("Form BBox must be finite and ordered"))
	}
	if maxGraphicsStateDepth < 0 {
		return nil, wrapError(ErrInvalidInput, "form", "TraceInvocations", fmt.Errorf("graphics-state depth cannot be negative"))
	}
	if maxInvocations < 0 {
		return nil, wrapError(ErrInvalidInput, "form", "TraceInvocations", fmt.Errorf("invocation limit cannot be negative"))
	}
	if maxGraphicsStateDepth == 0 {
		maxGraphicsStateDepth = 256
	}

	ctm := callerCTM.Mul(f.Matrix)
	if !finiteFormMatrix(ctm) {
		return nil, wrapError(ErrMalformedPDF, "form", "TraceInvocations", fmt.Errorf("caller and Form matrix composition overflows"))
	}
	stack := make([]geometry.Matrix, 0)
	invocations := make([]FormXObjectInvocation, 0)
	for _, operation := range f.Operations {
		if err := ctx.Err(); err != nil { return nil, err }
		switch operation.Name {
		case "q":
			if len(operation.Operands) != 0 {
				return nil, graphicsError(operation, "q must not have operands")
			}
			if len(stack) >= maxGraphicsStateDepth {
				return nil, wrapError(ErrResourceLimit, "form", "TraceInvocations", fmt.Errorf("graphics-state stack exceeds limit %d at byte %d", maxGraphicsStateDepth, operation.Offset))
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
			if !finiteFormMatrix(next) {
				return nil, graphicsError(operation, "matrix concatenation overflows the current transformation matrix")
			}
			ctm = next
		case "Do":
			if len(operation.Operands) != 1 || operation.Operands[0].Kind != ContentName || len(operation.Operands[0].Bytes) == 0 {
				return nil, graphicsError(operation, "Do requires one non-empty XObject resource name")
			}
			if len(invocations) >= maxInvocations {
				return nil, wrapError(ErrResourceLimit, "form", "TraceInvocations", fmt.Errorf("Form invocation count exceeds limit %d at byte %d", maxInvocations, operation.Offset))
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
				if nextCapacity > maxInvocations {
					nextCapacity = maxInvocations
				}
				next, err := cloneFormXObjectInvocationsContext(ctx, invocations, nextCapacity)
				if err != nil {
					return nil, err
				}
				invocations = next
			}
			invocations = append(invocations, FormXObjectInvocation{
				ResourceName: resourceName,
				Offset: operation.Offset,
				CTM: ctm,
				ClipBBox: f.BBox,
				ClipTransform: callerCTM.Mul(f.Matrix),
			})
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(stack) != 0 {
		return nil, wrapError(ErrMalformedPDF, "form", "TraceInvocations", fmt.Errorf("Form content ends with %d unbalanced graphics-state saves", len(stack)))
	}
	return invocations, nil
}

// finiteFormMatrix validates every affine coefficient explicitly. Keeping this
// guard local makes Form tracing reject both NaN and +/-Inf even if a broader
// geometry validation helper changes its policy.
func finiteFormMatrix(m geometry.Matrix) bool {
	values := [...]float64{m.A, m.B, m.C, m.D, m.E, m.F}
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
	}
	return true
}
