package font

import "fmt"

// CIDFontCMap combines a Type 0 font's Encoding CMap with its optional
// ToUnicode CMap. It deliberately does not infer Unicode from a CID: CIDs are
// font-specific glyph identifiers, not Unicode scalar values.
type CIDFontCMap struct {
	encoding  *CMap
	toUnicode *CMap
}

// CIDGlyph is one decoded source character from a Type 0 font string.
type CIDGlyph struct {
	Code       []byte
	CID        uint32
	Unicode    string
	HasUnicode bool
}

// NewCIDFontCMap creates a bounded, read-only Type 0 character mapping.
// The encoding CMap must define codespaces and at least one CID mapping.
// ToUnicode is optional; when present, it is queried using the original
// source code, never the mapped CID.
func NewCIDFontCMap(encoding, toUnicode *CMap) (*CIDFontCMap, error) {
	if encoding == nil {
		return nil, fmt.Errorf("Type 0 font requires an encoding CMap")
	}
	if len(encoding.CodeSpaces()) == 0 {
		return nil, fmt.Errorf("Type 0 encoding CMap has no codespaces")
	}
	if len(encoding.cids) == 0 && len(encoding.cidRanges) == 0 {
		return nil, fmt.Errorf("Type 0 encoding CMap has no CID mappings")
	}
	if toUnicode != nil && len(toUnicode.CodeSpaces()) == 0 {
		return nil, fmt.Errorf("ToUnicode CMap has no codespaces")
	}
	return &CIDFontCMap{encoding: encoding, toUnicode: toUnicode}, nil
}

// ReadGlyph decodes the first character code in data. The longest matching
// encoding codespace wins. A code without a CID mapping is rejected rather
// than silently interpreted as CID 0.
func (m *CIDFontCMap) ReadGlyph(data []byte) (CIDGlyph, int, bool) {
	if m == nil || len(data) == 0 {
		return CIDGlyph{}, 0, false
	}
	code, consumed, ok := m.encoding.ReadCode(data)
	if !ok {
		return CIDGlyph{}, 0, false
	}
	cid, ok := m.encoding.LookupCID(code)
	if !ok {
		return CIDGlyph{}, 0, false
	}
	glyph := CIDGlyph{Code: code, CID: cid}
	if m.toUnicode != nil {
		glyph.Unicode, glyph.HasUnicode = m.toUnicode.LookupUnicode(code)
	}
	return glyph, consumed, true
}

// Decode reads at most maxGlyphs source characters. It stops at the first
// invalid or unmapped code and returns the successfully decoded prefix.
// The caller controls allocation through maxGlyphs; no partial result is
// returned as an error because malformed trailing input is common at stream
// boundaries and can be handled by the caller.
func (m *CIDFontCMap) Decode(data []byte, maxGlyphs int) ([]CIDGlyph, int) {
	if m == nil || maxGlyphs <= 0 || len(data) == 0 {
		return nil, 0
	}
	out := make([]CIDGlyph, 0, min(maxGlyphs, len(data)))
	consumed := 0
	for consumed < len(data) && len(out) < maxGlyphs {
		glyph, n, ok := m.ReadGlyph(data[consumed:])
		if !ok || n <= 0 {
			break
		}
		out = append(out, glyph)
		consumed += n
	}
	return out, consumed
}
