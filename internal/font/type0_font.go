package font

import "fmt"

// CIDFontMetrics unifies the horizontal and vertical metric tables of one
// descendant CIDFont. Either table may be absent; absent tables use PDF
// defaults through their respective accessors.
type CIDFontMetrics struct {
	horizontal *CIDFontWidths
	vertical   *CIDFontVerticalMetrics
}

// NewCIDFontMetrics creates the immutable metric view for a descendant font.
// Nil horizontal or vertical tables select the PDF defaults.
func NewCIDFontMetrics(horizontal *CIDFontWidths, vertical *CIDFontVerticalMetrics) *CIDFontMetrics {
	return &CIDFontMetrics{horizontal: horizontal, vertical: vertical}
}

// HorizontalWidth returns the CID's horizontal displacement, defaulting to 1000.
func (m *CIDFontMetrics) HorizontalWidth(cid uint32) float64 {
	if m == nil || m.horizontal == nil {
		return 1000
	}
	return m.horizontal.Width(cid)
}

// VerticalMetric returns the CID's vertical displacement and origin, defaulting
// to the PDF /DW2 values when no explicit vertical table is present.
func (m *CIDFontMetrics) VerticalMetric(cid uint32) CIDVerticalMetric {
	if m == nil || m.vertical == nil {
		return CIDVerticalMetric{AdvanceY: -1000, OriginY: 880}
	}
	return m.vertical.Metric(cid)
}

// IsVertical reports whether the Encoding CMap selects vertical writing.
func (m *CIDFontCMap) IsVertical() bool {
	return m != nil && m.encoding != nil && m.encoding.IsVertical()
}

// WritingMode returns 0 for horizontal and 1 for vertical writing.
func (m *CIDFontCMap) WritingMode() int {
	if m == nil || m.encoding == nil {
		return 0
	}
	return m.encoding.WritingMode()
}

// Type0Font is an assembled, immutable runtime view of a Type 0 font's
// character mapping and one descendant CIDFont's metrics. GID mapping is
// optional because CIDFontType0 outlines do not use a TrueType CIDToGIDMap.
type Type0Font struct {
	characters *CIDFontCMap
	metrics    *CIDFontMetrics
	gidMap     *CIDToGIDMap
}

// Type0Glyph contains the source-code mapping and metrics needed by text layout.
// GID is meaningful only when HasGID is true.
type Type0Glyph struct {
	Code       []byte
	CID        uint32
	GID        uint16
	HasGID     bool
	Unicode    string
	HasUnicode bool
	Width      float64
	Vertical   CIDVerticalMetric
}

// NewType0Font assembles resolved font primitives into one Type 0 runtime model.
// Encoding must be a valid CMap; metrics are required as an explicit model
// (use NewCIDFontMetrics(nil, nil) for PDF defaults). gidMap may be nil for
// CIDFontType0 or when outlines are resolved by another font backend.
func NewType0Font(characters *CIDFontCMap, metrics *CIDFontMetrics, gidMap *CIDToGIDMap) (*Type0Font, error) {
	if characters == nil {
		return nil, fmt.Errorf("Type 0 font requires a character CMap")
	}
	if metrics == nil {
		return nil, fmt.Errorf("Type 0 font requires CIDFont metrics")
	}
	return &Type0Font{characters: characters, metrics: metrics, gidMap: gidMap}, nil
}

// IsVertical reports the writing mode inherited from the Encoding CMap.
func (f *Type0Font) IsVertical() bool {
	return f != nil && f.characters != nil && f.characters.IsVertical()
}

// WritingMode returns 0 for horizontal and 1 for vertical text.
func (f *Type0Font) WritingMode() int {
	if f == nil || f.characters == nil { return 0 }
	return f.characters.WritingMode()
}

// ReadGlyph resolves one source code into CID, optional GID and Unicode, and
// both horizontal and vertical metrics. Missing GID mapping does not prevent
// text extraction or metric lookup.
func (f *Type0Font) ReadGlyph(data []byte) (Type0Glyph, int, bool) {
	if f == nil || f.characters == nil || f.metrics == nil {
		return Type0Glyph{}, 0, false
	}
	character, consumed, ok := f.characters.ReadGlyph(data)
	if !ok {
		return Type0Glyph{}, 0, false
	}
	glyph := Type0Glyph{
		Code: character.Code, CID: character.CID,
		Unicode: character.Unicode, HasUnicode: character.HasUnicode,
		Width: f.metrics.HorizontalWidth(character.CID),
		Vertical: f.metrics.VerticalMetric(character.CID),
	}
	if f.gidMap != nil {
		glyph.GID, glyph.HasGID = f.gidMap.GlyphID(character.CID)
	}
	return glyph, consumed, true
}


// Type0PDFGlyph joins a resolved Type 0 character with its TrueType outline
// and PDF text-space displacement values converted to user-space units.
type Type0PDFGlyph struct {
	Glyph Type0Glyph
	Outline *TrueTypePDFGlyph
	AdvanceX float64
	AdvanceY float64
	VerticalOriginX float64
	VerticalOriginY float64
}

// ResolveTrueTypeGlyph resolves one encoded Type 0 character through CID and
// GID mapping, expands its precise TrueType outline (including USE_MY_METRICS),
// and converts it to PDF user space. PDF CID widths remain authoritative for
// text displacement; the embedded TrueType hmtx metric supplies the outline's
// left side bearing. The returned consumed count identifies the source-code
// prefix even when later outline resolution fails.
func (f *Type0Font) ResolveTrueTypeGlyph(
	data []byte,
	sfnt *SFNT,
	loca *TrueTypeLoca,
	outlineMetrics *TrueTypeMetrics,
	fontSize float64,
	baseline TrueTypePathPoint,
	opts TrueTypeGlyphExpansionOptions,
) (Type0PDFGlyph, int, error) {
	if f == nil {
		return Type0PDFGlyph{}, 0, fmt.Errorf("Type 0 font is nil")
	}
	if sfnt == nil || loca == nil || outlineMetrics == nil {
		return Type0PDFGlyph{}, 0, fmt.Errorf("Type 0 TrueType resolution requires SFNT, loca, and outline metrics")
	}
	if !isFiniteTrueType(fontSize) {
		return Type0PDFGlyph{}, 0, fmt.Errorf("Type 0 font size is not finite")
	}
	glyph, consumed, ok := f.ReadGlyph(data)
	if !ok {
		return Type0PDFGlyph{}, 0, fmt.Errorf("Type 0 source code cannot be resolved to a character and GID")
	}
	if !glyph.HasGID {
		return Type0PDFGlyph{}, consumed, fmt.Errorf("Type 0 CID %d has no TrueType GID mapping", glyph.CID)
	}
	precise, metric, err := ExpandTrueTypeGlyphPreciseWithMetrics(sfnt, loca, outlineMetrics, glyph.GID, opts)
	if err != nil {
		return Type0PDFGlyph{}, consumed, fmt.Errorf("expand Type 0 CID %d GID %d: %w", glyph.CID, glyph.GID, err)
	}
	outline, err := TrueTypePreciseGlyphToPDF(precise, metric, outlineMetrics.Head.UnitsPerEm, fontSize, baseline)
	if err != nil {
		return Type0PDFGlyph{}, consumed, fmt.Errorf("convert Type 0 CID %d GID %d outline: %w", glyph.CID, glyph.GID, err)
	}
	widthScale := fontSize / 1000
	var advanceX, advanceY, originX, originY float64
	if f.IsVertical() {
		// In vertical writing mode /W2 and /DW2 define the displacement
		// (0, w1y) and the vertical origin. Horizontal /W metrics do not
		// participate in text positioning for this glyph.
		advanceY = glyph.Vertical.AdvanceY * widthScale
		originX = glyph.Vertical.OriginX * widthScale
		originY = glyph.Vertical.OriginY * widthScale
	} else {
		// Horizontal writing uses /W and /DW: (w0, 0). The default
		// vertical metrics remain on Type0Glyph for inspection, but must
		// not move the horizontal text position.
		advanceX = glyph.Width * widthScale
	}
	if !isFiniteTrueType(advanceX) || !isFiniteTrueType(advanceY) ||
		!isFiniteTrueType(originX) || !isFiniteTrueType(originY) {
		return Type0PDFGlyph{}, consumed, fmt.Errorf("Type 0 CID %d metric conversion produced a non-finite value", glyph.CID)
	}
	// PDF /W and /DW define horizontal displacement; /W2 and /DW2 define
	// vertical displacement. Never substitute the embedded hmtx advance.
	outline.AdvanceWidth = advanceX
	return Type0PDFGlyph{
		Glyph: glyph,
		Outline: outline,
		AdvanceX: advanceX,
		AdvanceY: advanceY,
		VerticalOriginX: originX,
		VerticalOriginY: originY,
	}, consumed, nil
}
