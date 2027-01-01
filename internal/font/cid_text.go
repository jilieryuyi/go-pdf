package font

import "fmt"

// CIDFontTextDecoder joins source-code decoding, CID assignment, GID lookup,
// and optional ToUnicode extraction without collapsing their namespaces.
type CIDFontTextDecoder struct {
	cmap   *CIDFontCMap
	gidMap *CIDToGIDMap
}

// CIDFontTextGlyph is one fully resolved Type 0 character. Unicode is
// optional: a valid glyph may still be rendered when ToUnicode has no entry.
type CIDFontTextGlyph struct {
	Code       []byte
	CID        uint32
	GID        uint16
	Unicode    string
	HasUnicode bool
}

// NewCIDFontTextDecoder combines the two immutable mapping stages.
func NewCIDFontTextDecoder(cmap *CIDFontCMap, gidMap *CIDToGIDMap) (*CIDFontTextDecoder, error) {
	if cmap == nil {
		return nil, fmt.Errorf("Type 0 font requires a character CMap")
	}
	if gidMap == nil {
		return nil, fmt.Errorf("Type 0 font requires a CIDToGIDMap")
	}
	return &CIDFontTextDecoder{cmap: cmap, gidMap: gidMap}, nil
}

// ReadGlyph resolves the first source character to CID and GID, and carries
// through Unicode only when the original source code has a ToUnicode entry.
func (d *CIDFontTextDecoder) ReadGlyph(data []byte) (CIDFontTextGlyph, int, bool) {
	if d == nil {
		return CIDFontTextGlyph{}, 0, false
	}
	character, consumed, ok := d.cmap.ReadGlyph(data)
	if !ok {
		return CIDFontTextGlyph{}, 0, false
	}
	gid, ok := d.gidMap.GlyphID(character.CID)
	if !ok {
		return CIDFontTextGlyph{}, 0, false
	}
	return CIDFontTextGlyph{
		Code:       character.Code,
		CID:        character.CID,
		GID:        gid,
		Unicode:    character.Unicode,
		HasUnicode: character.HasUnicode,
	}, consumed, true
}

// Decode resolves at most maxGlyphs characters and returns only the
// successfully resolved prefix. Missing CID or GID mappings stop the decode.
func (d *CIDFontTextDecoder) Decode(data []byte, maxGlyphs int) ([]CIDFontTextGlyph, int) {
	if d == nil || maxGlyphs <= 0 || len(data) == 0 {
		return nil, 0
	}
	out := make([]CIDFontTextGlyph, 0, min(maxGlyphs, len(data)))
	consumed := 0
	for consumed < len(data) && len(out) < maxGlyphs {
		glyph, n, ok := d.ReadGlyph(data[consumed:])
		if !ok || n <= 0 {
			break
		}
		out = append(out, glyph)
		consumed += n
	}
	return out, consumed
}
