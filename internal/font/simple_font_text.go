package font

// SimpleFontGlyph is the decoded interpretation of one byte in a simple-font
// text string. Width is expressed in PDF text-space units; Unicode is optional
// because PDF encodings do not guarantee a Unicode mapping for every code.
type SimpleFontGlyph struct {
	Code         byte
	Offset       int
	GlyphName    string
	HasGlyphName bool
	Unicode      string
	HasUnicode   bool
	GlyphID      uint16
	HasGlyphID   bool
	Width        float64
}

// DecodeCodes interprets each byte using the resource's effective Encoding
// and Widths tables. A ToUnicode mapping takes precedence over glyph-name
// fallback. The returned slice is newly allocated and does not alias codes.
func (r *SimpleFontResource) DecodeCodes(codes []byte, toUnicode *CMap) []SimpleFontGlyph {
	if r == nil || len(codes) == 0 {
		return nil
	}
	if toUnicode == nil {
		toUnicode = r.ToUnicode
	}
	glyphs := make([]SimpleFontGlyph, len(codes))
	for i, code := range codes {
		glyph := SimpleFontGlyph{Code: code, Offset: i}
		if r.Encoding != nil {
			glyph.GlyphName, glyph.HasGlyphName = r.Encoding.GlyphName(code)
			glyph.Unicode, glyph.HasUnicode = r.Encoding.LookupUnicode(code, toUnicode)
		}
		if r.TrueTypeProgram != nil && glyph.HasUnicode {
			runes := []rune(glyph.Unicode)
			if len(runes) == 1 {
				glyph.GlyphID, glyph.HasGlyphID = r.TrueTypeProgram.GlyphIDForUnicode(runes[0])
			}
		}
		if r.Widths != nil {
			glyph.Width = r.Widths.Width(code)
		}
		glyphs[i] = glyph
	}
	return glyphs
}
