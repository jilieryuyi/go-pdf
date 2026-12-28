package pdf

import (
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/geometry"
)

// GraphicsStateEvent records the supported graphics-state operators.
// CTM and line attributes represent the state after the operator has been applied.
type GraphicsStateEvent struct {
	Operator string
	Offset int
	StackDepth int
	CTM geometry.Matrix
	LineWidth float64
	LineCap int
	LineJoin int
	MiterLimit float64
	DashPattern []float64
	DashPhase float64
	RenderingIntent string
	Flatness float64
	StrokeAdjustment bool
	StrokeAlpha float64
	FillAlpha float64
	BlendModes []string
	OverprintStroke bool
	OverprintFill bool
	OverprintMode int
	AlphaIsShape bool
	TextKnockout bool
}

type graphicsState struct {
	ctm geometry.Matrix
	lineWidth float64
	lineCap int
	lineJoin int
	miterLimit float64
	dashPattern []float64
	dashPhase float64
	renderingIntent string
	flatness float64
	strokeAdjustment bool
	strokeAlpha float64
	fillAlpha float64
	blendModes []string
	overprintStroke bool
	overprintFill bool
	overprintMode int
	alphaIsShape bool
	textKnockout bool
}

// TracePageGraphicsState interprets the q/Q/cm and common line/rendering state
// operators. Operators outside this subset are parsed but intentionally ignored.
func (d *Document) TracePageGraphicsState(pageIndex int, opts ContentParseOptions) ([]GraphicsStateEvent, error) {
	if d == nil {
		return nil, nilDocumentError("graphics", "TracePageGraphicsState")
	}
	operations, err := d.ParsePageContents(pageIndex, opts)
	if err != nil { return nil, err }
	maxDepth := opts.MaxGraphicsStateDepth
	if maxDepth == 0 { maxDepth = 256 }
	if maxDepth < 0 { return nil, wrapError(ErrInvalidInput, "graphics", "TracePageGraphicsState", fmt.Errorf("graphics-state depth cannot be negative")) }

		state := graphicsState{ctm: geometry.Identity(), lineWidth: 1, miterLimit: 10, renderingIntent: "RelativeColorimetric", flatness: 1, strokeAlpha: 1, fillAlpha: 1, blendModes: []string{"Normal"}, textKnockout: true}
	stack := make([]graphicsState, 0)
	events := make([]GraphicsStateEvent, 0)
	for _, operation := range operations {
		values := make([]float64, len(operation.Operands))
		for i, operand := range operation.Operands {
			if operand.Kind != ContentNumber || !finite(operand.Number) {
				values[i] = math.NaN()
			} else { values[i] = operand.Number }
		}
		switch operation.Name {
		case "q":
			if len(values) != 0 { return nil, graphicsError(operation, "q must not have operands") }
			if len(stack) >= maxDepth { return nil, graphicsError(operation, fmt.Sprintf("graphics-state stack exceeds limit %d", maxDepth)) }
			saved := state
			saved.dashPattern = append([]float64(nil), state.dashPattern...)
			stack = append(stack, saved)
		case "Q":
			if len(values) != 0 { return nil, graphicsError(operation, "Q must not have operands") }
			if len(stack) == 0 { return nil, graphicsError(operation, "graphics-state stack underflow") }
			state = stack[len(stack)-1]
			stack = stack[:len(stack)-1]
		case "cm":
			if err := requireNumbers(operation, values, 6); err != nil { return nil, err }
			matrix := geometry.Matrix{A:values[0], B:values[1], C:values[2], D:values[3], E:values[4], F:values[5]}
			next := state.ctm.Mul(matrix)
			if !finiteMatrix(next) { return nil, graphicsError(operation, "matrix concatenation overflows the current transformation matrix") }
			state.ctm = next
		case "w":
			if err := requireNumbers(operation, values, 1); err != nil { return nil, err }
			if values[0] < 0 { return nil, graphicsError(operation, "line width must be non-negative") }
			state.lineWidth = values[0]
		case "J":
			if err := requireNumbers(operation, values, 1); err != nil { return nil, err }
			if values[0] < 0 || values[0] > 2 || math.Trunc(values[0]) != values[0] { return nil, graphicsError(operation, "line cap must be 0, 1, or 2") }
			state.lineCap = int(values[0])
		case "j":
			if err := requireNumbers(operation, values, 1); err != nil { return nil, err }
			if values[0] < 0 || values[0] > 2 || math.Trunc(values[0]) != values[0] { return nil, graphicsError(operation, "line join must be 0, 1, or 2") }
			state.lineJoin = int(values[0])
		case "M":
			if err := requireNumbers(operation, values, 1); err != nil { return nil, err }
			if values[0] < 1 { return nil, graphicsError(operation, "miter limit must be at least 1") }
			state.miterLimit = values[0]
		case "d":
			if len(operation.Operands) != 2 || operation.Operands[0].Kind != ContentArray || operation.Operands[1].Kind != ContentNumber || !finite(operation.Operands[1].Number) {
				return nil, graphicsError(operation, "dash pattern requires an array and a numeric phase")
			}
			pattern := make([]float64, len(operation.Operands[0].Array))
			for i, item := range operation.Operands[0].Array {
				if item.Kind != ContentNumber || !finite(item.Number) || item.Number < 0 { return nil, graphicsError(operation, "dash array entries must be finite non-negative numbers") }
				pattern[i] = item.Number
			}
			if err := validatePDFDashArray(pattern); err != nil {
				return nil, graphicsError(operation, err.Error())
			}
			phase := operation.Operands[1].Number
			if phase < 0 { return nil, graphicsError(operation, "dash phase must be non-negative") }
			state.dashPattern, state.dashPhase = pattern, phase
		case "ri":
			if len(operation.Operands) != 1 || operation.Operands[0].Kind != ContentName { return nil, graphicsError(operation, "rendering intent requires one name") }
			intent := string(operation.Operands[0].Bytes)
			switch intent {
			case "AbsoluteColorimetric", "RelativeColorimetric", "Saturation", "Perceptual":
				state.renderingIntent = intent
			default:
				return nil, graphicsError(operation, "unsupported rendering intent")
			}
		case "i":
			if err := requireNumbers(operation, values, 1); err != nil { return nil, err }
			if values[0] < 0 || values[0] > 100 { return nil, graphicsError(operation, "flatness must be between 0 and 100") }
			state.flatness = values[0]
		case "SA":
			if len(operation.Operands) != 1 || operation.Operands[0].Kind != ContentBoolean { return nil, graphicsError(operation, "stroke adjustment requires one boolean") }
			state.strokeAdjustment = operation.Operands[0].Boolean
		case "gs":
			if len(operation.Operands) != 1 || operation.Operands[0].Kind != ContentName { return nil, graphicsError(operation, "gs requires one ExtGState resource name") }
			attrs, err := d.PageExtGState(pageIndex, string(operation.Operands[0].Bytes))
			if err != nil { return nil, graphicsError(operation, err.Error()) }
			if attrs.Present["LW"] { state.lineWidth = attrs.LineWidth }
			if attrs.Present["LC"] { state.lineCap = attrs.LineCap }
			if attrs.Present["LJ"] { state.lineJoin = attrs.LineJoin }
			if attrs.Present["ML"] { state.miterLimit = attrs.MiterLimit }
			if attrs.Present["D"] { state.dashPattern, state.dashPhase = append([]float64(nil), attrs.DashPattern...), attrs.DashPhase }
			if attrs.Present["CA"] { state.strokeAlpha = attrs.StrokeAlpha }
			if attrs.Present["ca"] { state.fillAlpha = attrs.FillAlpha }
			if attrs.Present["BM"] { state.blendModes = append([]string(nil), attrs.BlendModes...) }
			if attrs.Present["OP"] { state.overprintStroke = attrs.OverprintStroke; state.overprintFill = attrs.OverprintFill }
			if attrs.Present["op"] { state.overprintFill = attrs.OverprintFill }
			if attrs.Present["OPM"] { state.overprintMode = attrs.OverprintMode }
			if attrs.Present["AIS"] { state.alphaIsShape = attrs.AlphaIsShape }
			if attrs.Present["TK"] { state.textKnockout = attrs.TextKnockout }
			if attrs.Present["RI"] { state.renderingIntent = attrs.RenderingIntent }
			if attrs.Present["FL"] { state.flatness = attrs.Flatness }
			if attrs.Present["SA"] { state.strokeAdjustment = attrs.StrokeAdjustment }
		default:
			continue
		}
		events = append(events, GraphicsStateEvent{
			Operator:operation.Name, Offset:operation.Offset, StackDepth:len(stack), CTM:state.ctm,
			LineWidth:state.lineWidth, LineCap:state.lineCap, LineJoin:state.lineJoin,
			MiterLimit:state.miterLimit, DashPattern:append([]float64(nil), state.dashPattern...),
			DashPhase:state.dashPhase, RenderingIntent:state.renderingIntent,
			Flatness:state.flatness, StrokeAdjustment:state.strokeAdjustment,
			StrokeAlpha:state.strokeAlpha, FillAlpha:state.fillAlpha, BlendModes:append([]string(nil), state.blendModes...),
			OverprintStroke:state.overprintStroke, OverprintFill:state.overprintFill, OverprintMode:state.overprintMode,
			AlphaIsShape:state.alphaIsShape, TextKnockout:state.textKnockout,
		})
	}
	if len(stack) != 0 { return nil, wrapError(ErrMalformedPDF, "graphics", "TracePageGraphicsState", fmt.Errorf("content ends with %d unbalanced graphics-state saves", len(stack))) }
	return events, nil
}

func graphicsError(operation ContentOperation, message string) error {
	return wrapError(ErrMalformedPDF, "graphics", "TracePageGraphicsState", fmt.Errorf("%s at byte %d", message, operation.Offset))
}

func requireNumbers(operation ContentOperation, values []float64, count int) error {
	if len(values) != count { return graphicsError(operation, fmt.Sprintf("%s requires %d numeric operands", operation.Name, count)) }
	for _, value := range values { if !finite(value) { return graphicsError(operation, fmt.Sprintf("%s operands must be finite numbers", operation.Name)) } }
	return nil
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func finiteMatrix(matrix geometry.Matrix) bool {
	values := [...]float64{matrix.A, matrix.B, matrix.C, matrix.D, matrix.E, matrix.F}
	for _, value := range values { if !finite(value) { return false } }
	return true
}


// traceFormGraphicsState interprets the line and CTM operators needed to
// attach stroke geometry to glyph events in a Form stream. ExtGState resource
// operators are deliberately not resolved here; Form-local /ExtGState support
// remains a separate capability.
func traceFormGraphicsState(operations []ContentOperation, initialCTM geometry.Matrix, maxDepth int) ([]GraphicsStateEvent, error) {
	if !finiteMatrix(initialCTM) { return nil, wrapError(ErrInvalidInput, "graphics", "TraceFormGraphicsState", fmt.Errorf("initial CTM must be finite")) }
	if maxDepth < 0 { return nil, wrapError(ErrInvalidInput, "graphics", "TraceFormGraphicsState", fmt.Errorf("graphics-state depth cannot be negative")) }
	if maxDepth == 0 { maxDepth = 256 }
	state := graphicsState{ctm: initialCTM, lineWidth: 1, miterLimit: 10, renderingIntent: "RelativeColorimetric", flatness: 1, strokeAlpha: 1, fillAlpha: 1, blendModes: []string{"Normal"}, textKnockout: true}
	stack := make([]graphicsState, 0)
	events := make([]GraphicsStateEvent, 0)
	for _, operation := range operations {
		values := make([]float64, len(operation.Operands))
		for i, operand := range operation.Operands {
			if operand.Kind != ContentNumber || !finite(operand.Number) { values[i] = math.NaN() } else { values[i] = operand.Number }
		}
		switch operation.Name {
		case "q":
			if len(values) != 0 { return nil, formGraphicsError(operation, "q must not have operands") }
			if len(stack) >= maxDepth { return nil, wrapError(ErrResourceLimit, "graphics", "TraceFormGraphicsState", fmt.Errorf("graphics-state stack exceeds limit %d at byte %d", maxDepth, operation.Offset)) }
			saved := state
			saved.dashPattern = append([]float64(nil), state.dashPattern...)
			stack = append(stack, saved)
		case "Q":
			if len(values) != 0 { return nil, formGraphicsError(operation, "Q must not have operands") }
			if len(stack) == 0 { return nil, formGraphicsError(operation, "graphics-state stack underflow") }
			state = stack[len(stack)-1]
			stack = stack[:len(stack)-1]
		case "cm":
			if err := requireNumbers(operation, values, 6); err != nil { return nil, err }
			next := state.ctm.Mul(geometry.Matrix{A:values[0], B:values[1], C:values[2], D:values[3], E:values[4], F:values[5]})
			if !finiteMatrix(next) { return nil, formGraphicsError(operation, "matrix concatenation overflows the current transformation matrix") }
			state.ctm = next
		case "w":
			if err := requireNumbers(operation, values, 1); err != nil { return nil, err }
			if values[0] < 0 { return nil, formGraphicsError(operation, "line width must be non-negative") }
			state.lineWidth = values[0]
		case "J", "j":
			if err := requireNumbers(operation, values, 1); err != nil { return nil, err }
			if values[0] < 0 || values[0] > 2 || math.Trunc(values[0]) != values[0] { return nil, formGraphicsError(operation, operation.Name+" must be 0, 1, or 2") }
			if operation.Name == "J" { state.lineCap = int(values[0]) } else { state.lineJoin = int(values[0]) }
		case "M":
			if err := requireNumbers(operation, values, 1); err != nil { return nil, err }
			if values[0] < 1 { return nil, formGraphicsError(operation, "miter limit must be at least 1") }
			state.miterLimit = values[0]
		case "d":
			if len(operation.Operands) != 2 || operation.Operands[0].Kind != ContentArray || operation.Operands[1].Kind != ContentNumber || !finite(operation.Operands[1].Number) || operation.Operands[1].Number < 0 {
				return nil, formGraphicsError(operation, "dash pattern requires an array and a finite non-negative phase")
			}
			pattern := make([]float64, len(operation.Operands[0].Array))
			for i, item := range operation.Operands[0].Array {
				if item.Kind != ContentNumber || !finite(item.Number) || item.Number < 0 { return nil, formGraphicsError(operation, "dash array entries must be finite non-negative numbers") }
				pattern[i] = item.Number
			}
			if err := validatePDFDashArray(pattern); err != nil { return nil, formGraphicsError(operation, err.Error()) }
			state.dashPattern, state.dashPhase = pattern, operation.Operands[1].Number
		default:
			continue
		}
		events = append(events, GraphicsStateEvent{Operator:operation.Name, Offset:operation.Offset, StackDepth:len(stack), CTM:state.ctm,
			LineWidth:state.lineWidth, LineCap:state.lineCap, LineJoin:state.lineJoin, MiterLimit:state.miterLimit,
			DashPattern:append([]float64(nil), state.dashPattern...), DashPhase:state.dashPhase})
	}
	if len(stack) != 0 { return nil, wrapError(ErrMalformedPDF, "graphics", "TraceFormGraphicsState", fmt.Errorf("Form content ends with %d unbalanced graphics-state saves", len(stack))) }
	return events, nil
}


func formGraphicsError(operation ContentOperation, message string) error {
	return wrapError(ErrMalformedPDF, "graphics", "TraceFormGraphicsState", fmt.Errorf("%s at byte %d", message, operation.Offset))
}
