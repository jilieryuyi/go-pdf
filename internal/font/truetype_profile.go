package font

import (
	"encoding/binary"
	"fmt"
)

// ValidateTrueTypeGlyphProfile checks decoded simple-glyph maxima and direct
// composite component maxima against the resource declarations in maxp 1.0.
// Composite expansion is intentionally not implied: expanded composite point,
// contour, and recursion-depth maxima require component graph resolution.
func ValidateTrueTypeGlyphProfile(sfnt *SFNT, metrics *TrueTypeMetrics, loca *TrueTypeLoca) error {
	if sfnt == nil || metrics == nil || loca == nil {
		return fmt.Errorf("TrueType glyph profile validation requires SFNT, metrics, and loca")
	}
	if loca.GlyphCount() != metrics.Maxp.NumGlyphs {
		return fmt.Errorf("TrueType loca glyph count %d does not match maxp glyph count %d", loca.GlyphCount(), metrics.Maxp.NumGlyphs)
	}
	maxp := metrics.Maxp
	for gid := uint16(0); gid < maxp.NumGlyphs; gid++ {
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
		var header [2]byte
		if err := readTrueTypeGlyphHeader(sfnt, start, header[:]); err != nil {
			return fmt.Errorf("read TrueType glyph %d contour type: %w", gid, err)
		}
		contours := int16(binary.BigEndian.Uint16(header[:]))
		if contours == -1 {
			if maxp.MaxComponentElements == 0 {
				return fmt.Errorf("TrueType composite glyph %d has components but maxp maxComponentElements is zero", gid)
			}
			composite, err := ParseTrueTypeCompositeGlyph(sfnt, loca, gid, TrueTypeCompositeOptions{
				MaxComponents: int(maxp.MaxComponentElements),
				MaxInstructionBytes: int(maxp.MaxSizeOfInstructions),
			})
			if err != nil {
				return fmt.Errorf("parse composite glyph %d: %w", gid, err)
			}
			if len(composite.Components) > int(maxp.MaxComponentElements) {
				return fmt.Errorf("TrueType composite glyph %d has %d components; maxp maxComponentElements is %d",
					gid, len(composite.Components), maxp.MaxComponentElements)
			}
			if len(composite.Instructions) > int(maxp.MaxSizeOfInstructions) {
				return fmt.Errorf("TrueType composite glyph %d has %d instruction bytes; maxp maxSizeOfInstructions is %d",
					gid, len(composite.Instructions), maxp.MaxSizeOfInstructions)
			}
			continue
		}
		if contours < 0 {
			return fmt.Errorf("TrueType glyph %d has invalid contour count %d", gid, contours)
		}
		if uint16(contours) > maxp.MaxContours {
			return fmt.Errorf("TrueType simple glyph %d has %d contours; maxp maxContours is %d",
				gid, contours, maxp.MaxContours)
		}
		if contours > 0 && maxp.MaxPoints == 0 {
			return fmt.Errorf("TrueType simple glyph %d has contours but maxp maxPoints is zero", gid)
		}
		glyph, err := ParseTrueTypeGlyph(sfnt, loca, gid, TrueTypeGlyphOptions{
			MaxPoints: int(maxp.MaxPoints),
			MaxContours: int(maxp.MaxContours),
			MaxInstructionBytes: int(maxp.MaxSizeOfInstructions),
		})
		if err != nil {
			return fmt.Errorf("parse simple glyph %d: %w", gid, err)
		}
		if len(glyph.Points) > int(maxp.MaxPoints) {
			return fmt.Errorf("TrueType simple glyph %d has %d points; maxp maxPoints is %d",
				gid, len(glyph.Points), maxp.MaxPoints)
		}
		if len(glyph.ContourEnds) > int(maxp.MaxContours) {
			return fmt.Errorf("TrueType simple glyph %d has %d contours; maxp maxContours is %d",
				gid, len(glyph.ContourEnds), maxp.MaxContours)
		}
		if len(glyph.Instructions) > int(maxp.MaxSizeOfInstructions) {
			return fmt.Errorf("TrueType simple glyph %d has %d instruction bytes; maxp maxSizeOfInstructions is %d",
				gid, len(glyph.Instructions), maxp.MaxSizeOfInstructions)
		}
	}
	return nil
}

func readTrueTypeGlyphHeader(sfnt *SFNT, offset uint32, dst []byte) error {
	data, err := sfnt.ReadTableRange("glyf", int64(offset), int64(len(dst)), int64(len(dst)))
	if err != nil {
		return err
	}
	copy(dst, data)
	return nil
}
