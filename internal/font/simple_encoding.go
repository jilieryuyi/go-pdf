package font

import (
	"fmt"
	"strings"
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
