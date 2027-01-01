package pdf

import (
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/font"
)
// TracePageText interprets PDF text-state and text-positioning operators for
// page fonts. It emits decoded glyphs with user-space positions; it does not
// claim to resolve font outlines or paint glyphs.
func (d *Document) TracePageText(pageIndex int, opts PageTextOptions) ([]TextGlyphEvent, error) {
	if d == nil {
		return nil, nilDocumentError("text", "TracePageText")
	}
	operations, err := d.ParsePageContents(pageIndex, opts.Content)
	if err != nil { return nil, err }
	graphicsEvents, err := d.TracePageGraphicsState(pageIndex, opts.Content)
	if err != nil { return nil, err }
	return d.traceTextOperations(operations, opts, geometry.Identity(),
		func(name string) (*font.Type0FontResource, error) { return d.PageType0Font(pageIndex, name, opts.Font) },
		func(name string) (*font.SimpleFontResource, error) { return d.PageSimpleFont(pageIndex, name, opts.SimpleFont) },
		graphicsEvents, "TracePageText")
}


// PageTextOptions controls page content parsing, Type 0 font assembly, and
// the maximum number of emitted glyph records.
type PageTextOptions struct {
	Content ContentParseOptions
	Font PageType0FontOptions
	SimpleFont PageSimpleFontOptions
	MaxGlyphs int
}

// TextGlyphEvent describes one shown glyph in the source content stream's user space.
// Advance is the glyph's text displacement transformed by the current text matrix.
type TextGlyphEvent struct {
	// SimpleGlyph is populated for 8-bit simple-font text; Glyph remains the Type 0 record.
	SimpleGlyph font.SimpleFontGlyph
	HasSimpleGlyph bool
	FontResource string
	FontSize float64
	Glyph font.Type0Glyph
	Origin geometry.Point
	GlyphOrigin geometry.Point
	Advance geometry.Point
	CTM geometry.Matrix
	DeviceOrigin geometry.Point
	DeviceGlyphOrigin geometry.Point
	DeviceAdvance geometry.Point
	TextMatrix geometry.Matrix
	WritingMode int
	HorizontalScale float64
	RenderingMode int
	// TextObjectID groups glyphs between BT and ET. TextObjectEndOffset is
	// the ET operator offset at which accumulated text clipping takes effect.
	TextObjectID int
	TextObjectEndOffset int
	StrokeWidth float64
	LineCap int
	LineJoin int
	MiterLimit float64
	DashPattern []float64
	DashPhase float64
	Offset int
}

// TraceFormText interprets text operators in a parsed Form XObject using the
// Form's effective font resources. Glyph positions are returned in the Form's
// local text coordinates; CTM and Device* fields include callerCTM and the
// Form /Matrix. Graphics-state stroke style is not resolved by this API.
func (d *Document) TraceFormText(form *FormXObject, callerCTM geometry.Matrix, opts PageTextOptions) ([]TextGlyphEvent, error) {
	if form == nil { return nil, wrapError(ErrInvalidInput, "text", "TraceFormText", fmt.Errorf("nil Form XObject")) }
	if d == nil {
		return nil, nilDocumentError("text", "TraceFormText")
	}
	if !finiteMatrix(callerCTM) || !finiteMatrix(form.Matrix) {
		return nil, wrapError(ErrInvalidInput, "text", "TraceFormText", fmt.Errorf("caller and Form matrices must be finite"))
	}
	if form.owner != d {
		return nil, wrapError(ErrInvalidInput, "text", "TraceFormText", fmt.Errorf("Form XObject does not belong to this document"))
	}
	d.mu.RLock()
	closed, hasPDFState := d.closed, d.pdfState != nil
	d.mu.RUnlock()
	if closed {
		return nil, &Error{Code: ErrClosed, Stage: "text", Op: "TraceFormText", Offset: -1, Object: -1, Page: -1}
	}
	if !hasPDFState {
		return nil, wrapError(ErrInvalidInput, "text", "TraceFormText", fmt.Errorf("document was opened without OpenPDF"))
	}
	initialCTM := callerCTM.Mul(form.Matrix)
	if !finiteMatrix(initialCTM) {
		return nil, wrapError(ErrMalformedPDF, "text", "TraceFormText", fmt.Errorf("caller and Form matrix composition overflows"))
	}
	graphicsEvents, err := traceFormGraphicsState(form.Operations, initialCTM, opts.Content.MaxGraphicsStateDepth)
	if err != nil { return nil, err }
	events, err := d.traceTextOperations(form.Operations, opts, initialCTM,
		func(name string) (*font.Type0FontResource, error) { return d.FormType0Font(form, name, opts.Font) },
		func(name string) (*font.SimpleFontResource, error) { return d.FormSimpleFont(form, name, opts.SimpleFont) },
		graphicsEvents, "TraceFormText")
	if err != nil { return nil, err }
	return events, nil
}

func (d *Document) traceTextOperations(operations []ContentOperation, opts PageTextOptions, initialCTM geometry.Matrix,
	resolveType0 func(string) (*font.Type0FontResource, error),
	resolveSimple func(string) (*font.SimpleFontResource, error),
	graphicsEvents []GraphicsStateEvent, traceOp string) ([]TextGlyphEvent, error) {
	if opts.MaxGlyphs < 0 {
		return nil, wrapError(ErrInvalidInput, "text", traceOp, fmt.Errorf("glyph limit cannot be negative"))
	}
	maxGlyphs := opts.MaxGlyphs
	if maxGlyphs == 0 { maxGlyphs = 1 << 20 }
	if !finiteMatrix(initialCTM) {
		return nil, wrapError(ErrInvalidInput, "text", traceOp, fmt.Errorf("initial text CTM must be finite"))
	}

	var events []TextGlyphEvent
	// A page may select the same resource repeatedly across BT/ET objects.
	// Font dictionaries and embedded programs are immutable after assembly,
	// so reuse each resolved Type 0 runtime font for this trace operation.
	fontCache := make(map[string]*font.Type0Font)
	simpleFontCache := make(map[string]*font.SimpleFontResource)
	state := pageTextState{horizontalScale: 1, ctm: initialCTM, textMatrix: geometry.Identity(), lineMatrix: geometry.Identity(), traceOp: traceOp}
	maxStack := opts.Content.MaxGraphicsStateDepth
	if maxStack < 0 { return nil, wrapError(ErrInvalidInput, "text", traceOp, fmt.Errorf("graphics-state depth cannot be negative")) }
	if maxStack == 0 { maxStack = 256 }
	stack := make([]pageTextGraphicsState, 0)
	inText := false
	nextTextObjectID := 0
	textObjectStartEvent := 0
	for _, op := range operations {
		switch op.Name {
		case "q":
			if len(op.Operands) != 0 { return nil, textTraceError(op, traceOp, "q must not have operands") }
			if len(stack) >= maxStack { return nil, textTraceError(op, traceOp, fmt.Sprintf("graphics-state stack exceeds limit %d", maxStack)) }
			stack = append(stack, state.graphicsSnapshot())
		case "Q":
			if len(op.Operands) != 0 { return nil, textTraceError(op, traceOp, "Q must not have operands") }
			if len(stack) == 0 { return nil, textTraceError(op, traceOp, "graphics-state stack underflow") }
			state.restoreGraphicsSnapshot(stack[len(stack)-1])
			stack = stack[:len(stack)-1]
		case "cm":
			values, err := textNumbersForTrace(op, 6, traceOp)
			if err != nil { return nil, err }
			matrix := geometry.Matrix{A:values[0], B:values[1], C:values[2], D:values[3], E:values[4], F:values[5]}
			state.ctm = state.ctm.Mul(matrix)
			if !finiteMatrix(state.ctm) { return nil, textTraceError(op, traceOp, "current transformation matrix overflows") }
		case "BT":
			if len(op.Operands) != 0 { return nil, textTraceError(op, traceOp, "BT must not have operands") }
			if inText { return nil, textTraceError(op, traceOp, "nested BT text object") }
			inText = true
			nextTextObjectID++
			state.textObjectID = nextTextObjectID
			textObjectStartEvent = len(events)
			state.textMatrix, state.lineMatrix = geometry.Identity(), geometry.Identity()
		case "ET":
			if len(op.Operands) != 0 { return nil, textTraceError(op, traceOp, "ET must not have operands") }
			if !inText { return nil, textTraceError(op, traceOp, "ET without BT") }
			markTextObjectEnd(events, textObjectStartEvent, op.Offset)
			inText = false
		case "Tf":
			if !inText { return nil, textTraceError(op, traceOp, "Tf outside a text object") }
			if len(op.Operands) != 2 || op.Operands[0].Kind != ContentName || op.Operands[1].Kind != ContentNumber {
				return nil, textTraceError(op, traceOp, "Tf requires a font resource name and numeric size")
			}
			size := op.Operands[1].Number
			if !finite(size) { return nil, textTraceError(op, traceOp, "font size must be finite") }
			name := string(op.Operands[0].Bytes)
			resolved, ok := fontCache[name]
			if ok {
				state.fontName, state.font, state.simpleFont, state.fontSize = name, resolved, nil, size
				break
			}
			if simple, exists := simpleFontCache[name]; exists {
				state.fontName, state.font, state.simpleFont, state.fontSize = name, nil, simple, size
				break
			}
			if resource, type0Err := resolveType0(name); type0Err == nil {
				resolved = resource.Font
				fontCache[name] = resolved
				state.fontName, state.font, state.simpleFont, state.fontSize = name, resolved, nil, size
				break
			}
			simple, simpleErr := resolveSimple(name)
			if simpleErr != nil {
				return nil, textTraceError(op, traceOp, fmt.Sprintf("font /%s is neither a supported Type 0 nor simple font: %v", name, simpleErr))
			}
			simpleFontCache[name] = simple
			state.fontName, state.font, state.simpleFont, state.fontSize = name, nil, simple, size
		case "Tc", "Tw", "Tz", "TL", "Ts", "Tr":
			if !inText { return nil, textTraceError(op, traceOp, op.Name+" outside a text object") }
			if len(op.Operands) != 1 || op.Operands[0].Kind != ContentNumber || !finite(op.Operands[0].Number) {
				return nil, textTraceError(op, traceOp, op.Name+" requires one finite numeric operand")
			}
			value := op.Operands[0].Number
			switch op.Name {
			case "Tc": state.charSpace = value
			case "Tw": state.wordSpace = value
			case "Tz":
				state.horizontalScale = value / 100
			case "TL": state.leading = value
			case "Ts": state.rise = value
			case "Tr":
				if value < 0 || value > 7 || math.Trunc(value) != value { return nil, textTraceError(op, traceOp, "text rendering mode must be an integer from 0 through 7") }
				state.renderingMode = int(value)
			}
		case "Tm":
			if !inText { return nil, textTraceError(op, traceOp, "Tm outside a text object") }
			values, err := textNumbersForTrace(op, 6, traceOp); if err != nil { return nil, err }
			matrix := geometry.Matrix{A:values[0], B:values[1], C:values[2], D:values[3], E:values[4], F:values[5]}
			state.textMatrix, state.lineMatrix = matrix, matrix
		case "Td", "TD":
			if !inText { return nil, textTraceError(op, traceOp, op.Name+" outside a text object") }
			values, err := textNumbersForTrace(op, 2, traceOp); if err != nil { return nil, err }
			if op.Name == "TD" { state.leading = -values[1] }
			state.lineMatrix = state.lineMatrix.Mul(geometry.Matrix{A:1, D:1, E:values[0], F:values[1]})
			if !finiteMatrix(state.lineMatrix) { return nil, textTraceError(op, traceOp, "text line matrix overflows") }
			state.textMatrix = state.lineMatrix
		case "T*":
			if !inText { return nil, textTraceError(op, traceOp, "T* outside a text object") }
			if len(op.Operands) != 0 { return nil, textTraceError(op, traceOp, "T* must not have operands") }
			state.lineMatrix = state.lineMatrix.Mul(geometry.Matrix{A:1, D:1, F:-state.leading})
			if !finiteMatrix(state.lineMatrix) { return nil, textTraceError(op, traceOp, "text line matrix overflows") }
			state.textMatrix = state.lineMatrix
		case "Tj":
			if !inText { return nil, textTraceError(op, traceOp, "Tj outside a text object") }
			if len(op.Operands) != 1 || op.Operands[0].Kind != ContentString { return nil, textTraceError(op, traceOp, "Tj requires one string") }
			if err := appendPageTextGlyphs(&events, &state, op, op.Operands[0].Bytes, maxGlyphs); err != nil { return nil, err }
		case "'":
			if !inText { return nil, textTraceError(op, traceOp, "' outside a text object") }
			if len(op.Operands) != 1 || op.Operands[0].Kind != ContentString { return nil, textTraceError(op, traceOp, "' requires one string") }
			state.lineMatrix = state.lineMatrix.Mul(geometry.Matrix{A:1, D:1, F:-state.leading})
			if !finiteMatrix(state.lineMatrix) { return nil, textTraceError(op, traceOp, "text line matrix overflows") }
			state.textMatrix = state.lineMatrix
			if err := appendPageTextGlyphs(&events, &state, op, op.Operands[0].Bytes, maxGlyphs); err != nil { return nil, err }
		case "\"":
			if !inText { return nil, textTraceError(op, traceOp, "\" outside a text object") }
			if len(op.Operands) != 3 || op.Operands[0].Kind != ContentNumber || op.Operands[1].Kind != ContentNumber || op.Operands[2].Kind != ContentString {
				return nil, textTraceError(op, traceOp, "\" requires word spacing, character spacing, and a string")
			}
			if !finite(op.Operands[0].Number) || !finite(op.Operands[1].Number) {
				return nil, textTraceError(op, traceOp, "\" spacing operands must be finite")
			}
			state.wordSpace = op.Operands[0].Number
			state.charSpace = op.Operands[1].Number
			state.lineMatrix = state.lineMatrix.Mul(geometry.Matrix{A:1, D:1, F:-state.leading})
			if !finiteMatrix(state.lineMatrix) { return nil, textTraceError(op, traceOp, "text line matrix overflows") }
			state.textMatrix = state.lineMatrix
			if err := appendPageTextGlyphs(&events, &state, op, op.Operands[2].Bytes, maxGlyphs); err != nil { return nil, err }
		case "TJ":
			if !inText { return nil, textTraceError(op, traceOp, "TJ outside a text object") }
			if len(op.Operands) != 1 || op.Operands[0].Kind != ContentArray { return nil, textTraceError(op, traceOp, "TJ requires one array") }
			for _, item := range op.Operands[0].Array {
				switch item.Kind {
				case ContentString:
					if err := appendPageTextGlyphs(&events, &state, op, item.Bytes, maxGlyphs); err != nil { return nil, err }
				case ContentNumber:
					if !finite(item.Number) { return nil, textTraceError(op, traceOp, "TJ adjustment must be finite") }
					if state.font == nil && state.simpleFont == nil { return nil, textTraceError(op, traceOp, "TJ adjustment requires a selected font") }
					adjustment := -item.Number / 1000 * state.fontSize
					if state.font != nil && state.font.IsVertical() {
						state.textMatrix = state.textMatrix.Mul(geometry.Matrix{A:1, D:1, F:adjustment})
					} else {
						state.textMatrix = state.textMatrix.Mul(geometry.Matrix{A:1, D:1, E:adjustment*state.horizontalScale})
					}
					if !finiteMatrix(state.textMatrix) { return nil, textTraceError(op, traceOp, "TJ adjustment overflows text matrix") }
				default:
					return nil, textTraceError(op, traceOp, "TJ array may contain only strings and numbers")
				}
			}
		}
	}
	if inText { return nil, wrapError(ErrMalformedPDF, "text", traceOp, fmt.Errorf("content ends before ET")) }
	if len(stack) != 0 { return nil, wrapError(ErrMalformedPDF, "text", traceOp, fmt.Errorf("content ends with %d unbalanced graphics-state saves", len(stack))) }
	attachTextGlyphGraphicsState(events, graphicsEvents)
	return events, nil
}

// attachTextGlyphGraphicsState associates each shown glyph with the most
// recent graphics-state snapshot preceding its text-show operator. The
// graphics-state trace already resolves q/Q and ExtGState inheritance.
func attachTextGlyphGraphicsState(events []TextGlyphEvent, states []GraphicsStateEvent) {
	lineWidth, lineCap, lineJoin, miterLimit := 1.0, 0, 0, 10.0
	var dash []float64
	var dashPhase float64
	stateIndex := 0
	for i := range events {
		for stateIndex < len(states) && states[stateIndex].Offset <= events[i].Offset {
			state := states[stateIndex]
			lineWidth, lineCap, lineJoin, miterLimit = state.LineWidth, state.LineCap, state.LineJoin, state.MiterLimit
			dash = state.DashPattern
			dashPhase = state.DashPhase
			stateIndex++
		}
		events[i].StrokeWidth = lineWidth
		events[i].LineCap = lineCap
		events[i].LineJoin = lineJoin
		events[i].MiterLimit = miterLimit
		events[i].DashPattern = append([]float64(nil), dash...)
		events[i].DashPhase = dashPhase
	}
}

type pageTextGraphicsState struct {
	fontName string
	font *font.Type0Font
	simpleFont *font.SimpleFontResource
	fontSize float64
	charSpace float64
	wordSpace float64
	horizontalScale float64
	leading float64
	rise float64
	renderingMode int
	ctm geometry.Matrix
}

type pageTextState struct {
	traceOp string
	fontName string
	font *font.Type0Font
	simpleFont *font.SimpleFontResource
	fontSize float64
	charSpace float64
	wordSpace float64
	horizontalScale float64
	leading float64
	rise float64
	renderingMode int
	textObjectID int
	ctm geometry.Matrix
	textMatrix geometry.Matrix
	lineMatrix geometry.Matrix
}


func (state *pageTextState) graphicsSnapshot() pageTextGraphicsState {
	return pageTextGraphicsState{
		fontName: state.fontName, font: state.font, simpleFont: state.simpleFont, fontSize: state.fontSize,
		charSpace: state.charSpace, wordSpace: state.wordSpace,
		horizontalScale: state.horizontalScale, leading: state.leading,
		rise: state.rise, renderingMode: state.renderingMode, ctm: state.ctm,
	}
}

func (state *pageTextState) restoreGraphicsSnapshot(saved pageTextGraphicsState) {
	state.fontName, state.font, state.simpleFont, state.fontSize = saved.fontName, saved.font, saved.simpleFont, saved.fontSize
	state.charSpace, state.wordSpace = saved.charSpace, saved.wordSpace
	state.horizontalScale, state.leading = saved.horizontalScale, saved.leading
	state.rise, state.renderingMode = saved.rise, saved.renderingMode
	state.ctm = saved.ctm
}

func markTextObjectEnd(events []TextGlyphEvent, startEvent, endOffset int) {
	if startEvent < 0 { startEvent = 0 }
	if startEvent > len(events) { return }
	for i := startEvent; i < len(events); i++ {
		events[i].TextObjectEndOffset = endOffset
	}
}

func appendPageTextGlyphs(events *[]TextGlyphEvent, state *pageTextState, op ContentOperation, data []byte, max int) error {
	if state.traceOp == "" { state.traceOp = "TracePageText" }
	if state.font == nil && state.simpleFont == nil {
		return textTraceError(op, state.traceOp, "text showing requires a selected font")
	}
	for offset := 0; offset < len(data); {
		if len(*events) >= max {
			return textTraceError(op, state.traceOp, fmt.Sprintf("glyph event limit exceeds %d", max))
		}
		var glyph font.Type0Glyph
		var simpleGlyph font.SimpleFontGlyph
		var hasSimpleGlyph bool
		consumed := 1
		var dx, dy float64
		writingMode := 0
		glyphOrigin := state.textMatrix.Transform(geometry.Point{Y: state.rise})
		if state.font != nil {
			var ok bool
			glyph, consumed, ok = state.font.ReadGlyph(data[offset:])
			if !ok || consumed <= 0 {
				return textTraceError(op, state.traceOp, fmt.Sprintf("cannot decode character code at string byte %d", offset))
			}
			writingMode = state.font.WritingMode()
			if state.font.IsVertical() {
				dy = glyph.Vertical.AdvanceY/1000*state.fontSize + state.charSpace
				if len(glyph.Code) == 1 && glyph.Code[0] == 0x20 { dy += state.wordSpace }
				glyphOrigin = state.textMatrix.Transform(geometry.Point{
					X: glyph.Vertical.OriginX/1000*state.fontSize*state.horizontalScale,
					Y: glyph.Vertical.OriginY/1000*state.fontSize + state.rise,
				})
			} else {
				dx = (glyph.Width/1000*state.fontSize + state.charSpace) * state.horizontalScale
				if len(glyph.Code) == 1 && glyph.Code[0] == 0x20 { dx += state.wordSpace * state.horizontalScale }
			}
		} else {
			code := data[offset]
			decoded := state.simpleFont.DecodeCodes(data[offset:offset+1], state.simpleFont.ToUnicode)
			if len(decoded) != 1 {
				return textTraceError(op, state.traceOp, "simple-font character decoding failed")
			}
			simpleGlyph = decoded[0]
			simpleGlyph.Offset = offset
			hasSimpleGlyph = true
			dx = (simpleGlyph.Width/1000*state.fontSize + state.charSpace) * state.horizontalScale
			if code == 0x20 { dx += state.wordSpace * state.horizontalScale }
		}
		if !finite(dx) || !finite(dy) {
			return textTraceError(op, state.traceOp, "glyph advance is not finite")
		}
		origin := state.textMatrix.Transform(geometry.Point{Y: state.rise})
		if state.font == nil { glyphOrigin = origin }
		next := state.textMatrix.Transform(geometry.Point{X: dx, Y: dy})
		advance := geometry.Point{
			X: state.textMatrix.A*dx + state.textMatrix.C*dy,
			Y: state.textMatrix.B*dx + state.textMatrix.D*dy,
		}
		deviceOrigin := state.ctm.Transform(origin)
		deviceGlyphOrigin := state.ctm.Transform(glyphOrigin)
		deviceAdvance := geometry.Point{X: state.ctm.A*advance.X + state.ctm.C*advance.Y, Y: state.ctm.B*advance.X + state.ctm.D*advance.Y}
		if !finitePoint(origin) || !finitePoint(glyphOrigin) || !finitePoint(advance) || !finitePoint(next) || !finitePoint(deviceOrigin) || !finitePoint(deviceGlyphOrigin) || !finitePoint(deviceAdvance) {
			return textTraceError(op, state.traceOp, "glyph position or advance is not finite")
		}
		*events = append(*events, TextGlyphEvent{
			FontResource: state.fontName, FontSize: state.fontSize, Glyph: glyph,
			SimpleGlyph: simpleGlyph, HasSimpleGlyph: hasSimpleGlyph,
			Origin: origin, GlyphOrigin: glyphOrigin, Advance: advance, CTM: state.ctm,
			DeviceOrigin: deviceOrigin, DeviceGlyphOrigin: deviceGlyphOrigin, DeviceAdvance: deviceAdvance, TextMatrix: state.textMatrix,
			WritingMode: writingMode, HorizontalScale: state.horizontalScale, RenderingMode: state.renderingMode,
			TextObjectID: state.textObjectID, Offset: op.Offset,
		})
		state.textMatrix = state.textMatrix.Mul(geometry.Matrix{A: 1, D: 1, E: dx, F: dy})
		if !finiteMatrix(state.textMatrix) { return textTraceError(op, state.traceOp, "glyph advance overflows text matrix") }
		offset += consumed
	}
	return nil
}

func textNumbersForTrace(op ContentOperation, count int, traceOp string) ([]float64, error) {
	if len(op.Operands) != count { return nil, textTraceError(op, traceOp, fmt.Sprintf("%s requires %d numeric operands", op.Name, count)) }
	values := make([]float64, count)
	for i, operand := range op.Operands {
		if operand.Kind != ContentNumber || !finite(operand.Number) { return nil, textTraceError(op, traceOp, op.Name+" operands must be finite numbers") }
		values[i] = operand.Number
	}
	return values, nil
}

func pageTextError(op ContentOperation, message string) error {
	return textTraceError(op, "TracePageText", message)
}

func textTraceError(op ContentOperation, traceOp, message string) error {
	return wrapError(ErrMalformedPDF, "text", traceOp, fmt.Errorf("%s at byte %d", message, op.Offset))
}

