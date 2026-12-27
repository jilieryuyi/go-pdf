package font

import (
	"encoding/binary"
	"fmt"
)

// TrueTypeHead contains the validated fields from the 54-byte 'head' table
// needed to interpret glyph outlines and font coordinate space.
type TrueTypeHead struct {
	UnitsPerEm      uint16
	XMin            int16
	YMin            int16
	XMax            int16
	YMax            int16
	IndexToLocFormat int16
}

// TrueTypeMaxp contains the glyph count and maximum profile values.
type TrueTypeMaxp struct {
	NumGlyphs uint16
}

// TrueTypeHhea contains horizontal header metrics.
type TrueTypeHhea struct {
	Ascender          int16
	Descender         int16
	LineGap           int16
	AdvanceWidthMax   uint16
	MinLeftSideBearing int16
	MinRightSideBearing int16
	XMaxExtent        int16
	CaretSlopeRise    int16
	CaretSlopeRun     int16
	NumberOfHMetrics  uint16
}

// TrueTypeGlyphMetric is one glyph's horizontal advance and left side bearing.
type TrueTypeGlyphMetric struct {
	AdvanceWidth    uint16
	LeftSideBearing int16
}

// TrueTypeMetrics is an immutable, compact view of the core horizontal
// TrueType metrics. The final long-metric advance is shared by remaining GIDs
// as specified by the hmtx table format.
type TrueTypeMetrics struct {
	Head   TrueTypeHead
	Maxp   TrueTypeMaxp
	Hhea   TrueTypeHhea
	long   []TrueTypeGlyphMetric
	bearings []int16
}

// ParseTrueTypeMetrics parses and cross-validates the TrueType 'head', 'maxp',
// 'hhea', and 'hmtx' tables. It reads only these bounded tables; glyph outline
// tables ('loca' and 'glyf') are handled by a separate parser.
func ParseTrueTypeMetrics(sfnt *SFNT) (*TrueTypeMetrics, error) {
	if sfnt == nil {
		return nil, fmt.Errorf("TrueType SFNT is nil")
	}
	if sfnt.Flavor() != 0x00010000 && sfnt.Flavor() != 0x74727565 {
		return nil, fmt.Errorf("TrueType metrics require a TrueType SFNT flavor")
	}
	headData, err := sfnt.ReadTable("head", 54)
	if err != nil {
		return nil, fmt.Errorf("read TrueType head: %w", err)
	}
	if len(headData) < 54 {
		return nil, fmt.Errorf("TrueType head table is shorter than 54 bytes")
	}
	if binary.BigEndian.Uint32(headData[12:16]) != 0x5F0F3CF5 {
		return nil, fmt.Errorf("TrueType head has an invalid magic number")
	}
	head := TrueTypeHead{
		UnitsPerEm: binary.BigEndian.Uint16(headData[18:20]),
		XMin: int16(binary.BigEndian.Uint16(headData[36:38])),
		YMin: int16(binary.BigEndian.Uint16(headData[38:40])),
		XMax: int16(binary.BigEndian.Uint16(headData[40:42])),
		YMax: int16(binary.BigEndian.Uint16(headData[42:44])),
		IndexToLocFormat: int16(binary.BigEndian.Uint16(headData[50:52])),
	}
	if head.UnitsPerEm < 16 || head.UnitsPerEm > 16384 {
		return nil, fmt.Errorf("TrueType head unitsPerEm %d is outside [16,16384]", head.UnitsPerEm)
	}
	if head.XMin > head.XMax || head.YMin > head.YMax {
		return nil, fmt.Errorf("TrueType head bounding box is inverted")
	}
	if head.IndexToLocFormat != 0 && head.IndexToLocFormat != 1 {
		return nil, fmt.Errorf("TrueType head indexToLocFormat %d is invalid", head.IndexToLocFormat)
	}

	maxpData, err := sfnt.ReadTable("maxp", 32)
	if err != nil {
		return nil, fmt.Errorf("read TrueType maxp: %w", err)
	}
	if len(maxpData) < 32 || binary.BigEndian.Uint32(maxpData[:4]) != 0x00010000 {
		return nil, fmt.Errorf("TrueType maxp must be a complete version 1.0 table")
	}
	maxp := TrueTypeMaxp{NumGlyphs: binary.BigEndian.Uint16(maxpData[4:6])}
	if maxp.NumGlyphs == 0 {
		return nil, fmt.Errorf("TrueType maxp declares zero glyphs")
	}

	hheaData, err := sfnt.ReadTable("hhea", 36)
	if err != nil {
		return nil, fmt.Errorf("read TrueType hhea: %w", err)
	}
	if len(hheaData) < 36 || binary.BigEndian.Uint32(hheaData[:4]) != 0x00010000 {
		return nil, fmt.Errorf("TrueType hhea must be a complete version 1.0 table")
	}
	hhea := TrueTypeHhea{
		Ascender: int16(binary.BigEndian.Uint16(hheaData[4:6])),
		Descender: int16(binary.BigEndian.Uint16(hheaData[6:8])),
		LineGap: int16(binary.BigEndian.Uint16(hheaData[8:10])),
		AdvanceWidthMax: binary.BigEndian.Uint16(hheaData[10:12]),
		MinLeftSideBearing: int16(binary.BigEndian.Uint16(hheaData[12:14])),
		MinRightSideBearing: int16(binary.BigEndian.Uint16(hheaData[14:16])),
		XMaxExtent: int16(binary.BigEndian.Uint16(hheaData[16:18])),
		CaretSlopeRise: int16(binary.BigEndian.Uint16(hheaData[18:20])),
		CaretSlopeRun: int16(binary.BigEndian.Uint16(hheaData[20:22])),
		NumberOfHMetrics: binary.BigEndian.Uint16(hheaData[34:36]),
	}
	if hhea.NumberOfHMetrics == 0 || hhea.NumberOfHMetrics > maxp.NumGlyphs {
		return nil, fmt.Errorf("TrueType hhea numberOfHMetrics %d is invalid for %d glyphs", hhea.NumberOfHMetrics, maxp.NumGlyphs)
	}

	longCount := int(hhea.NumberOfHMetrics)
	glyphCount := int(maxp.NumGlyphs)
	expectedHmtx := longCount*4 + (glyphCount-longCount)*2
	hmtxData, err := sfnt.ReadTable("hmtx", int64(expectedHmtx+3))
	if err != nil {
		return nil, fmt.Errorf("read TrueType hmtx: %w", err)
	}
	if len(hmtxData) < expectedHmtx {
		return nil, fmt.Errorf("TrueType hmtx table has %d bytes; need at least %d", len(hmtxData), expectedHmtx)
	}
	result := &TrueTypeMetrics{
		Head: head, Maxp: maxp, Hhea: hhea,
		long: make([]TrueTypeGlyphMetric, longCount),
		bearings: make([]int16, glyphCount-longCount),
	}
	for i := 0; i < longCount; i++ {
		offset := i * 4
		result.long[i] = TrueTypeGlyphMetric{
			AdvanceWidth: binary.BigEndian.Uint16(hmtxData[offset:offset+2]),
			LeftSideBearing: int16(binary.BigEndian.Uint16(hmtxData[offset+2:offset+4])),
		}
	}
	bearingOffset := longCount * 4
	for i := range result.bearings {
		offset := bearingOffset + i*2
		result.bearings[i] = int16(binary.BigEndian.Uint16(hmtxData[offset:offset+2]))
	}
	return result, nil
}

// GlyphMetric returns the horizontal metric for gid. For glyphs beyond
// numberOfHMetrics, the final long-metric advance width is reused.
func (m *TrueTypeMetrics) GlyphMetric(gid uint16) (TrueTypeGlyphMetric, bool) {
	if m == nil || int(gid) >= int(m.Maxp.NumGlyphs) || len(m.long) == 0 {
		return TrueTypeGlyphMetric{}, false
	}
	if int(gid) < len(m.long) {
		return m.long[gid], true
	}
	return TrueTypeGlyphMetric{
		AdvanceWidth: m.long[len(m.long)-1].AdvanceWidth,
		LeftSideBearing: m.bearings[int(gid)-len(m.long)],
	}, true
}
