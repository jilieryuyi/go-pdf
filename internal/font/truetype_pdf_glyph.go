package font

import (
	"fmt"
)

// TrueTypePDFGlyph is a glyph outline and its horizontal metrics expressed in
// PDF user-space units. Path coordinates are translated to the supplied
// baseline origin. The outline and metrics use the same font-size / units-per-em
// scale factor.
type TrueTypePDFGlyph struct {
	Path *TrueTypePath
	AdvanceWidth float64
	LeftSideBearing float64
}

// TrueTypePreciseGlyphToPDF converts a decoded high-precision TrueType glyph
// and its resolved horizontal metric into PDF user space. TrueType design
// coordinates and the default PDF user space are both y-up, so no implicit
// vertical flip is applied. A negative fontSize is permitted and mirrors the
// glyph; zero fontSize produces a degenerate but valid zero-sized glyph.
func TrueTypePreciseGlyphToPDF(
	glyph *TrueTypePreciseGlyph,
	metric TrueTypeGlyphMetric,
	unitsPerEm uint16,
	fontSize float64,
	baseline TrueTypePathPoint,
) (*TrueTypePDFGlyph, error) {
	if glyph == nil {
		return nil, fmt.Errorf("TrueType PDF conversion requires a glyph")
	}
	if unitsPerEm < 16 || unitsPerEm > 16384 {
		return nil, fmt.Errorf("TrueType unitsPerEm %d is outside [16,16384]", unitsPerEm)
	}
	if !isFiniteTrueType(fontSize) {
		return nil, fmt.Errorf("TrueType PDF font size is not finite")
	}
	if !isFiniteTrueType(baseline.X) || !isFiniteTrueType(baseline.Y) {
		return nil, fmt.Errorf("TrueType PDF baseline origin is not finite")
	}
	scale := fontSize / float64(unitsPerEm)
	if !isFiniteTrueType(scale) {
		return nil, fmt.Errorf("TrueType PDF scale is not finite")
	}
	path, err := TrueTypePreciseGlyphPath(glyph)
	if err != nil {
		return nil, fmt.Errorf("convert TrueType outline: %w", err)
	}
	path, err = path.Transform(TrueTypePathTransform{
		A: scale, D: scale, E: baseline.X, F: baseline.Y,
	})
	if err != nil {
		return nil, fmt.Errorf("transform TrueType outline to PDF user space: %w", err)
	}
	advanceWidth := float64(metric.AdvanceWidth) * scale
	leftSideBearing := float64(metric.LeftSideBearing) * scale
	if !isFiniteTrueType(advanceWidth) || !isFiniteTrueType(leftSideBearing) {
		return nil, fmt.Errorf("TrueType PDF horizontal metric conversion produced a non-finite value")
	}
	return &TrueTypePDFGlyph{
		Path: path,
		AdvanceWidth: advanceWidth,
		LeftSideBearing: leftSideBearing,
	}, nil
}


// GlyphToPDF expands one glyph ID, resolves its effective horizontal metric,
// and converts its outline into PDF user-space coordinates. Composite glyphs
// are expanded with the same bounded precise-coordinate path used by the
// lower-level outline APIs.
func (p *TrueTypeFontProgram) GlyphToPDF(
	gid uint16,
	fontSize float64,
	baseline TrueTypePathPoint,
	opts TrueTypeGlyphExpansionOptions,
) (*TrueTypePDFGlyph, error) {
	if p == nil || p.SFNT == nil || p.Loca == nil || p.Metrics == nil {
		return nil, fmt.Errorf("TrueType PDF glyph resolution requires a complete font program")
	}
	glyph, metric, err := ExpandTrueTypeGlyphPreciseWithMetrics(p.SFNT, p.Loca, p.Metrics, gid, opts)
	if err != nil {
		return nil, fmt.Errorf("expand TrueType glyph %d: %w", gid, err)
	}
	result, err := TrueTypePreciseGlyphToPDF(glyph, metric, p.Metrics.Head.UnitsPerEm, fontSize, baseline)
	if err != nil {
		return nil, fmt.Errorf("convert TrueType glyph %d to PDF: %w", gid, err)
	}
	return result, nil
}
