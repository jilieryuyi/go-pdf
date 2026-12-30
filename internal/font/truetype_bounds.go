package font

import (
	"encoding/binary"
	"fmt"
)

// ValidateTrueTypeGlyphBounds checks that every non-empty glyph header's
// bounding box is contained by the font-wide bounding box in the head table.
// Composite glyph headers are included without requiring component expansion.
func ValidateTrueTypeGlyphBounds(sfnt *SFNT, metrics *TrueTypeMetrics, loca *TrueTypeLoca) error {
	if sfnt == nil || metrics == nil || loca == nil {
		return fmt.Errorf("TrueType glyph bounds validation requires SFNT, metrics, and loca")
	}
	if loca.GlyphCount() != metrics.Maxp.NumGlyphs {
		return fmt.Errorf("TrueType loca glyph count %d does not match maxp glyph count %d", loca.GlyphCount(), metrics.Maxp.NumGlyphs)
	}
	head := metrics.Head
	for gid := uint16(0); gid < metrics.Maxp.NumGlyphs; gid++ {
		start, end, ok := loca.GlyphRange(gid)
		if !ok {
			return fmt.Errorf("TrueType glyph %d has no loca range", gid)
		}
		if start == end {
			continue
		}
		if end-start < 10 {
			return fmt.Errorf("TrueType glyph %d header is truncated: %d bytes", gid, end-start)
		}
		header, err := sfnt.ReadTableRange("glyf", int64(start), 10, 10)
		if err != nil {
			return fmt.Errorf("read TrueType glyph %d bounds: %w", gid, err)
		}
		xMin := int16(binary.BigEndian.Uint16(header[2:4]))
		yMin := int16(binary.BigEndian.Uint16(header[4:6]))
		xMax := int16(binary.BigEndian.Uint16(header[6:8]))
		yMax := int16(binary.BigEndian.Uint16(header[8:10]))
		if xMin > xMax || yMin > yMax {
			return fmt.Errorf("TrueType glyph %d has an inverted bounding box", gid)
		}
		if xMin < head.XMin || yMin < head.YMin || xMax > head.XMax || yMax > head.YMax {
			return fmt.Errorf("TrueType glyph %d bounds [%d,%d,%d,%d] exceed head bounds [%d,%d,%d,%d]",
				gid, xMin, yMin, xMax, yMax, head.XMin, head.YMin, head.XMax, head.YMax)
		}
	}
	return nil
}
