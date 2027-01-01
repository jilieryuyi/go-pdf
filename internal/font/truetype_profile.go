package font

import (
	"encoding/binary"
	"fmt"
)

// ValidateTrueTypeGlyphProfile checks decoded simple-glyph maxima, direct
// composite component maxima, and recursively expanded composite outlines
// against the resource declarations in maxp 1.0.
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
	// Resolve the component graph after validating every direct glyph record.
	// A small hard ceiling keeps hostile maxp declarations from driving deep
	// recursive calls even when the font claims an enormous component depth.
	if err := validateTrueTypeCompositeExpansion(sfnt, metrics, loca); err != nil {
		return err
	}
	return nil
}

const maxTrueTypeCompositeExpansionDepth = 64

// maxTrueTypeCompositeComponentReferences bounds aggregate graph-edge work
// across the font, independently of the per-glyph maxp component limit.
const maxTrueTypeCompositeComponentReferences = 1 << 20

type trueTypeExpandedGlyphCounts struct {
	points int
	contours int
	depth int
}

func validateTrueTypeCompositeExpansion(sfnt *SFNT, metrics *TrueTypeMetrics, loca *TrueTypeLoca) error {
	return validateTrueTypeCompositeExpansionWithBudget(sfnt, metrics, loca, maxTrueTypeCompositeComponentReferences)
}

func validateTrueTypeCompositeExpansionWithBudget(sfnt *SFNT, metrics *TrueTypeMetrics, loca *TrueTypeLoca, maxComponentReferences int) error {
	if maxComponentReferences < 0 {
		return fmt.Errorf("TrueType composite component-reference budget must not be negative")
	}
	maxp := metrics.Maxp
	componentReferences := 0
	memo := make(map[uint16]trueTypeExpandedGlyphCounts, maxp.NumGlyphs)
	visiting := make(map[uint16]bool, maxp.NumGlyphs)
	var expand func(uint16, int) (trueTypeExpandedGlyphCounts, error)
	expand = func(gid uint16, depth int) (trueTypeExpandedGlyphCounts, error) {
		if visiting[gid] {
			return trueTypeExpandedGlyphCounts{}, fmt.Errorf("TrueType composite glyph graph contains a cycle at GID %d", gid)
		}
		if cached, ok := memo[gid]; ok {
			return cached, nil
		}
		if depth > maxTrueTypeCompositeExpansionDepth {
			return trueTypeExpandedGlyphCounts{}, fmt.Errorf("TrueType composite glyph expansion exceeds hard depth limit %d", maxTrueTypeCompositeExpansionDepth)
		}
		start, end, ok := loca.GlyphRange(gid)
		if !ok {
			return trueTypeExpandedGlyphCounts{}, fmt.Errorf("TrueType component GID %d is out of range", gid)
		}
		if start == end {
			empty := trueTypeExpandedGlyphCounts{}
			memo[gid] = empty
			return empty, nil
		}
		var header [2]byte
		if err := readTrueTypeGlyphHeader(sfnt, start, header[:]); err != nil {
			return trueTypeExpandedGlyphCounts{}, fmt.Errorf("read glyph %d during composite expansion: %w", gid, err)
		}
		contours := int16(binary.BigEndian.Uint16(header[:]))
		if contours != -1 {
			glyph, err := ParseTrueTypeGlyph(sfnt, loca, gid, TrueTypeGlyphOptions{
				MaxPoints: int(maxp.MaxPoints),
				MaxContours: int(maxp.MaxContours),
				MaxInstructionBytes: int(maxp.MaxSizeOfInstructions),
			})
			if err != nil {
				return trueTypeExpandedGlyphCounts{}, fmt.Errorf("decode component glyph %d: %w", gid, err)
			}
			counts := trueTypeExpandedGlyphCounts{points: len(glyph.Points), contours: len(glyph.ContourEnds)}
			memo[gid] = counts
			return counts, nil
		}
		visiting[gid] = true
		defer delete(visiting, gid)
		composite, err := ParseTrueTypeCompositeGlyph(sfnt, loca, gid, TrueTypeCompositeOptions{
			MaxComponents: int(maxp.MaxComponentElements),
			MaxInstructionBytes: int(maxp.MaxSizeOfInstructions),
		})
		if err != nil {
			return trueTypeExpandedGlyphCounts{}, fmt.Errorf("parse composite glyph %d during expansion: %w", gid, err)
		}
		total := trueTypeExpandedGlyphCounts{}
		for _, component := range composite.Components {
			if componentReferences >= maxComponentReferences {
				return trueTypeExpandedGlyphCounts{}, fmt.Errorf("TrueType composite graph exceeds aggregate component-reference budget %d", maxComponentReferences)
			}
			componentReferences++
			child, err := expand(component.GlyphID, depth+1)
			if err != nil {
				return trueTypeExpandedGlyphCounts{}, fmt.Errorf("expand component GID %d of composite GID %d: %w", component.GlyphID, gid, err)
			}
			total.points += child.points
			total.contours += child.contours
			if total.points > int(maxp.MaxCompositePoints) {
				return trueTypeExpandedGlyphCounts{}, fmt.Errorf("TrueType composite glyph %d expands to %d points; maxp maxCompositePoints is %d", gid, total.points, maxp.MaxCompositePoints)
			}
			if total.contours > int(maxp.MaxCompositeContours) {
				return trueTypeExpandedGlyphCounts{}, fmt.Errorf("TrueType composite glyph %d expands to %d contours; maxp maxCompositeContours is %d", gid, total.contours, maxp.MaxCompositeContours)
			}
			if child.depth+1 > total.depth {
				total.depth = child.depth+1
			}
		}
		if total.depth > int(maxp.MaxComponentDepth) {
			return trueTypeExpandedGlyphCounts{}, fmt.Errorf("TrueType composite glyph %d has component depth %d; maxp maxComponentDepth is %d", gid, total.depth, maxp.MaxComponentDepth)
		}
		if total.depth > maxTrueTypeCompositeExpansionDepth {
			return trueTypeExpandedGlyphCounts{}, fmt.Errorf("TrueType composite glyph %d exceeds hard component depth limit %d", gid, maxTrueTypeCompositeExpansionDepth)
		}
		memo[gid] = total
		return total, nil
	}
	for gid := uint16(0); gid < maxp.NumGlyphs; gid++ {
		start, end, ok := loca.GlyphRange(gid)
		if !ok || start == end {
			continue
		}
		var header [2]byte
		if err := readTrueTypeGlyphHeader(sfnt, start, header[:]); err != nil {
			return fmt.Errorf("read glyph %d for composite graph validation: %w", gid, err)
		}
		if int16(binary.BigEndian.Uint16(header[:])) != -1 {
			continue
		}
		if _, err := expand(gid, 1); err != nil {
			return err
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
