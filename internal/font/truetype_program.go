package font

import (
	"bytes"
	"fmt"
)

const defaultTrueTypeMaxFontProgramBytes int64 = 128 << 20

// TrueTypeFontProgram is a validated embedded TrueType outline program.
// Data is retained so the SFNT's ReaderAt remains valid for lazy table reads.
type TrueTypeFontProgram struct {
	data []byte
	SFNT *SFNT
	Metrics *TrueTypeMetrics
	Loca *TrueTypeLoca
	CMap *TrueTypeCMap
}

// ParseTrueTypeFontProgram validates an embedded FontFile2 payload and builds
// the bounded SFNT, horizontal-metric, and loca indexes required for glyph
// outline expansion. The input is copied so callers may safely reuse it.
func ParseTrueTypeFontProgram(data []byte, opts SFNTOptions) (*TrueTypeFontProgram, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("embedded TrueType font program is empty")
	}
	maxProgramBytes := opts.MaxFontProgramBytes
	if maxProgramBytes <= 0 {
		maxProgramBytes = defaultTrueTypeMaxFontProgramBytes
	}
	if int64(len(data)) > maxProgramBytes {
		return nil, fmt.Errorf("embedded TrueType font program length %d exceeds limit %d", len(data), maxProgramBytes)
	}
	owned := append([]byte(nil), data...)
	sfnt, err := ParseSFNT(bytes.NewReader(owned), int64(len(owned)), opts)
	if err != nil { return nil, fmt.Errorf("parse embedded TrueType SFNT: %w", err) }
	if sfnt.Flavor() != 0x00010000 && sfnt.Flavor() != 0x74727565 {
		return nil, fmt.Errorf("embedded FontFile2 must contain a TrueType outline SFNT")
	}
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil { return nil, fmt.Errorf("parse embedded TrueType metrics: %w", err) }
	loca, err := ParseTrueTypeLoca(sfnt, metrics)
	if err != nil { return nil, fmt.Errorf("parse embedded TrueType loca: %w", err) }
	if err := ValidateTrueTypeGlyphBounds(sfnt, metrics, loca); err != nil {
		return nil, fmt.Errorf("validate embedded TrueType glyph bounds: %w", err)
	}
	if err := ValidateTrueTypeGlyphProfile(sfnt, metrics, loca); err != nil {
		return nil, fmt.Errorf("validate embedded TrueType glyph profile: %w", err)
	}
	var cmap *TrueTypeCMap
	if _, hasCMap := sfnt.Table("cmap"); hasCMap {
		cmap, err = ParseTrueTypeCMap(sfnt)
		if err != nil {
			return nil, fmt.Errorf("parse embedded TrueType cmap: %w", err)
		}
	}
	return &TrueTypeFontProgram{data: owned, SFNT: sfnt, Metrics: metrics, Loca: loca, CMap: cmap}, nil
}


// Bytes returns a defensive copy of the retained embedded font program.
func (p *TrueTypeFontProgram) Bytes() []byte {
	if p == nil { return nil }
	return append([]byte(nil), p.data...)
}


// GlyphIDForUnicode resolves a Unicode scalar value through the embedded
// font's cmap. A missing cmap or unmapped scalar returns false.
func (p *TrueTypeFontProgram) GlyphIDForUnicode(value rune) (uint16, bool) {
	if p == nil || p.CMap == nil { return 0, false }
	return p.CMap.GlyphID(value)
}
