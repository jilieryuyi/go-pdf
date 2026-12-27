package font

import (
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// SimpleFontWidths stores the 256 possible character widths of a PDF simple
// font. Unspecified codes use the font descriptor's MissingWidth or PDF's
// default of zero when no descriptor value is supplied.
type SimpleFontWidths struct {
	widths [256]float64
	present [256]bool
	defaultWidth float64
}

// ParseSimpleFontWidths parses /FirstChar, /LastChar, /Widths and optional
// FontDescriptor /MissingWidth values. Widths are in PDF text-space units.
// A missing /Widths array leaves all codes at MissingWidth (or zero).
func ParseSimpleFontWidths(firstChar, lastChar, widths, missingWidth syntax.Object) (*SimpleFontWidths, error) {
	defaultWidth := float64(0)
	if missingWidth != nil {
		value, ok := missingWidth.(syntax.Number)
		if !ok || !validSimpleFontWidth(float64(value)) {
			return nil, fmt.Errorf("simple font /MissingWidth must be a finite non-negative number")
		}
		defaultWidth = float64(value)
	}
	result := &SimpleFontWidths{defaultWidth: defaultWidth}
	if widths == nil {
		if firstChar != nil || lastChar != nil {
			return nil, fmt.Errorf("simple font /FirstChar and /LastChar require /Widths")
		}
		for i := range result.widths { result.widths[i] = defaultWidth }
		return result, nil
	}
	first, ok := simpleFontCode(firstChar)
	if !ok { return nil, fmt.Errorf("simple font /FirstChar must be an integer from 0 through 255") }
	last, ok := simpleFontCode(lastChar)
	if !ok { return nil, fmt.Errorf("simple font /LastChar must be an integer from 0 through 255") }
	if last < first { return nil, fmt.Errorf("simple font /LastChar %d precedes /FirstChar %d", last, first) }
	array, ok := widths.(syntax.Array)
	if !ok { return nil, fmt.Errorf("simple font /Widths must be an array") }
	expected := last-first+1
	if len(array) != expected {
		return nil, fmt.Errorf("simple font /Widths has %d entries; /FirstChar.. /LastChar requires %d", len(array), expected)
	}
	for i := range result.widths { result.widths[i] = defaultWidth }
	for i, item := range array {
		number, ok := item.(syntax.Number)
		if !ok || !validSimpleFontWidth(float64(number)) {
			return nil, fmt.Errorf("simple font /Widths entry %d must be a finite non-negative number", i)
		}
		code := first+i
		result.widths[code] = float64(number)
		result.present[code] = true
	}
	return result, nil
}

// Width returns the explicit width for code, or the configured MissingWidth.
func (w *SimpleFontWidths) Width(code byte) float64 {
	if w == nil { return 0 }
	return w.widths[code]
}

// HasWidth reports whether code was explicitly present in /Widths.
func (w *SimpleFontWidths) HasWidth(code byte) bool {
	return w != nil && w.present[code]
}

// DefaultWidth returns the descriptor's MissingWidth or zero when absent.
func (w *SimpleFontWidths) DefaultWidth() float64 {
	if w == nil { return 0 }
	return w.defaultWidth
}

func simpleFontCode(value syntax.Object) (int, bool) {
	number, ok := value.(syntax.Number)
	if !ok { return 0, false }
	v := float64(number)
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 255 || math.Trunc(v) != v { return 0, false }
	return int(v), true
}

func validSimpleFontWidth(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0
}
