package pdf

import (
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/geometry"
)

// GraphicsStateEvent records the supported graphics-state operators q, Q and cm.
// CTM is the current transformation matrix after the operator has been applied.
type GraphicsStateEvent struct {
	Operator string
	Offset int
	StackDepth int
	CTM geometry.Matrix
}

// TracePageGraphicsState applies the q/Q/cm subset of a page's content stream.
// Other operators are intentionally ignored until their semantics are implemented.
func (d *Document) TracePageGraphicsState(pageIndex int, opts ContentParseOptions) ([]GraphicsStateEvent, error) {
	operations, err := d.ParsePageContents(pageIndex, opts)
	if err != nil { return nil, err }
	maxDepth := opts.MaxGraphicsStateDepth
	if maxDepth == 0 { maxDepth = 256 }
	if maxDepth < 0 { return nil, wrapError(ErrInvalidInput, "graphics", "TracePageGraphicsState", fmt.Errorf("graphics-state depth cannot be negative")) }

	state := geometry.Identity()
	stack := make([]geometry.Matrix, 0)
	events := make([]GraphicsStateEvent, 0)
	for _, operation := range operations {
		switch operation.Name {
		case "q":
			if len(operation.Operands) != 0 {
				return nil, wrapError(ErrMalformedPDF, "graphics", "TracePageGraphicsState", fmt.Errorf("q at byte %d must not have operands", operation.Offset))
			}
			if len(stack) >= maxDepth {
				return nil, wrapError(ErrMalformedPDF, "graphics", "TracePageGraphicsState", fmt.Errorf("graphics-state stack exceeds limit %d", maxDepth))
			}
			stack = append(stack, state)
		case "Q":
			if len(operation.Operands) != 0 {
				return nil, wrapError(ErrMalformedPDF, "graphics", "TracePageGraphicsState", fmt.Errorf("Q at byte %d must not have operands", operation.Offset))
			}
			if len(stack) == 0 {
				return nil, wrapError(ErrMalformedPDF, "graphics", "TracePageGraphicsState", fmt.Errorf("graphics-state stack underflow at byte %d", operation.Offset))
			}
			state = stack[len(stack)-1]
			stack = stack[:len(stack)-1]
		case "cm":
			if len(operation.Operands) != 6 {
				return nil, wrapError(ErrMalformedPDF, "graphics", "TracePageGraphicsState", fmt.Errorf("cm at byte %d requires six numeric operands", operation.Offset))
			}
			values := [6]float64{}
			for i, operand := range operation.Operands {
				if operand.Kind != ContentNumber || math.IsNaN(operand.Number) || math.IsInf(operand.Number, 0) {
					return nil, wrapError(ErrMalformedPDF, "graphics", "TracePageGraphicsState", fmt.Errorf("cm operand %d at byte %d must be a finite number", i, operation.Offset))
				}
				values[i] = operand.Number
			}
			matrix := geometry.Matrix{A: values[0], B: values[1], C: values[2], D: values[3], E: values[4], F: values[5]}
			next := state.Mul(matrix)
			if !finiteMatrix(next) {
				return nil, wrapError(ErrMalformedPDF, "graphics", "TracePageGraphicsState", fmt.Errorf("cm at byte %d overflows the current transformation matrix", operation.Offset))
			}
			state = next
		default:
			continue
		}
		events = append(events, GraphicsStateEvent{Operator: operation.Name, Offset: operation.Offset, StackDepth: len(stack), CTM: state})
	}
	if len(stack) != 0 {
		return nil, wrapError(ErrMalformedPDF, "graphics", "TracePageGraphicsState", fmt.Errorf("content ends with %d unbalanced graphics-state saves", len(stack)))
	}
	return events, nil
}

func finiteMatrix(matrix geometry.Matrix) bool {
	values := [...]float64{matrix.A, matrix.B, matrix.C, matrix.D, matrix.E, matrix.F}
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) { return false }
	}
	return true
}
