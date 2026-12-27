package font

import (
	"fmt"
	"math"
	"strings"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// EncodingDifference replaces consecutive glyph names beginning at FirstCode.
// It models one integer followed by one or more names in a PDF Differences array.
type EncodingDifference struct {
	FirstCode  byte
	GlyphNames []string
}

// SimpleEncoding is an immutable 8-bit encoding vector after applying
// Differences. Its fixed-size storage avoids a mutable lookup map.
type SimpleEncoding struct {
	glyphNames [256]string
}

// NewSimpleEncoding copies a predefined encoding and applies Differences in
// order. Later difference runs intentionally override earlier assignments.
func NewSimpleEncoding(base Encoding, differences []EncodingDifference) (*SimpleEncoding, error) {
	var table *[256]string
	switch base {
	case Standard:
		table = &standardEncoding
	case WinAnsi:
		table = &winAnsiEncoding
	case MacRoman:
		table = &macRomanEncoding
	case MacExpert:
		table = &macExpertEncoding
	case Expert:
		table = &expertEncoding
	case Symbol:
		table = &symbolEncoding
	case ZapfDingbats:
		table = &zapfDingbatsEncoding
	default:
		return nil, fmt.Errorf("unsupported simple font encoding %d", base)
	}

	result := &SimpleEncoding{glyphNames: *table}
	for runIndex, run := range differences {
		if len(run.GlyphNames) == 0 {
			return nil, fmt.Errorf("encoding difference run %d is empty", runIndex)
		}
		if len(run.GlyphNames) > 256-int(run.FirstCode) {
			return nil, fmt.Errorf("encoding difference run %d exceeds code 255", runIndex)
		}
		for i, name := range run.GlyphNames {
			if name == "" || len(name) > 127 || strings.IndexByte(name, 0) >= 0 {
				return nil, fmt.Errorf("encoding difference run %d contains an invalid glyph name", runIndex)
			}
			result.glyphNames[int(run.FirstCode)+i] = name
		}
	}
	return result, nil
}

// GlyphName returns the effective glyph name for an 8-bit character code.
func (e *SimpleEncoding) GlyphName(code byte) (string, bool) {
	if e == nil {
		return "", false
	}
	name := e.glyphNames[code]
	return name, name != ""
}

// LookupUnicode resolves a one-byte character code. A matching ToUnicode
// CMap entry takes precedence; otherwise the effective glyph name is resolved
// through the Adobe-style Glyph Name table.
func (e *SimpleEncoding) LookupUnicode(code byte, toUnicode *CMap) (string, bool) {
	if e == nil {
		return "", false
	}
	if toUnicode != nil {
		if value, ok := toUnicode.LookupUnicode([]byte{code}); ok {
			return value, true
		}
	}
	name, ok := e.GlyphName(code)
	if !ok {
		return "", false
	}
	return GlyphNameToUnicode(name)
}

 
// ParseSimpleEncoding parses a PDF simple-font /Encoding value. A name selects
// a predefined encoding; a dictionary selects BaseEncoding and applies its
// Differences array. defaultBase is used when the PDF dictionary omits
// /BaseEncoding. Indirect references must be resolved by the document layer
// before calling this function.
func ParseSimpleEncoding(value syntax.Object, defaultBase Encoding) (*SimpleEncoding, error) {
	base := defaultBase
	var differences []EncodingDifference

	switch encoding := value.(type) {
	case nil:
		// A missing /Encoding uses the caller's font-subtype-specific default.
	case syntax.Name:
		var err error
		base, err = parseSimpleEncodingName(string(encoding))
		if err != nil { return nil, err }
	case syntax.Dictionary:
		if rawBase, exists := encoding["BaseEncoding"]; exists {
			name, ok := rawBase.(syntax.Name)
			if !ok { return nil, fmt.Errorf("simple font /BaseEncoding must be a name, got %T", rawBase) }
			var err error
			base, err = parseSimpleEncodingName(string(name))
			if err != nil { return nil, err }
		}
		if rawDifferences, exists := encoding["Differences"]; exists {
			array, ok := rawDifferences.(syntax.Array)
			if !ok { return nil, fmt.Errorf("simple font /Differences must be an array, got %T", rawDifferences) }
			code := -1
			expectGlyphName := false
			for index, entry := range array {
				switch typed := entry.(type) {
				case syntax.Number:
					if expectGlyphName { return nil, fmt.Errorf("simple font /Differences item %d resets a code before the previous code has a glyph name", index) }
					if math.Trunc(float64(typed)) != float64(typed) || typed < 0 || typed > 255 {
						return nil, fmt.Errorf("simple font /Differences item %d has invalid character code %v", index, typed)
					}
					code = int(typed)
					expectGlyphName = true
				case syntax.Name:
					if code < 0 { return nil, fmt.Errorf("simple font /Differences item %d has a glyph name before a character code", index) }
					if code > 255 { return nil, fmt.Errorf("simple font /Differences item %d exceeds character code 255", index) }
					if len(differences) == 0 || int(differences[len(differences)-1].FirstCode)+len(differences[len(differences)-1].GlyphNames) != code {
						differences = append(differences, EncodingDifference{FirstCode: byte(code)})
					}
					differences[len(differences)-1].GlyphNames = append(differences[len(differences)-1].GlyphNames, string(typed))
					code++
					expectGlyphName = false
				default:
					return nil, fmt.Errorf("simple font /Differences item %d must be a number or name, got %T", index, typed)
				}
			}
			if expectGlyphName { return nil, fmt.Errorf("simple font /Differences ends with a character code that has no glyph name") }
		}
	default:
		return nil, fmt.Errorf("simple font /Encoding must be a name or dictionary, got %T", value)
	}
	return NewSimpleEncoding(base, differences)
}

func parseSimpleEncodingName(name string) (Encoding, error) {
	switch name {
	case "StandardEncoding": return Standard, nil
	case "WinAnsiEncoding": return WinAnsi, nil
	case "MacRomanEncoding": return MacRoman, nil
	case "MacExpertEncoding": return MacExpert, nil
	case "ExpertEncoding": return Expert, nil
	case "Symbol": return Symbol, nil
	case "ZapfDingbats": return ZapfDingbats, nil
	default: return 0, fmt.Errorf("unsupported simple font encoding /%s", name)
	}
}
