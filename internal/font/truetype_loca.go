package font

import (
	"encoding/binary"
	"fmt"
)

// TrueTypeLoca stores validated byte offsets into the companion glyf table.
// Offsets are immutable after parsing and are indexed by glyph ID boundaries.
type TrueTypeLoca struct {
	offsets  []uint32
	glyfSize uint32
}

// ParseTrueTypeLoca parses the 'loca' table using validated head/maxp metadata.
// It requires the companion 'glyf' table and verifies every offset is
// monotonic and within that table. The final offset may be smaller than the
// glyf table length because trailing padding is permitted.
func ParseTrueTypeLoca(sfnt *SFNT, metrics *TrueTypeMetrics) (*TrueTypeLoca, error) {
	if sfnt == nil || metrics == nil {
		return nil, fmt.Errorf("TrueType loca requires SFNT and metrics")
	}
	if sfnt.Flavor() != 0x00010000 && sfnt.Flavor() != 0x74727565 {
		return nil, fmt.Errorf("TrueType loca requires a TrueType SFNT flavor")
	}
	locaTable, ok := sfnt.Table("loca")
	if !ok {
		return nil, fmt.Errorf("TrueType loca table is missing")
	}
	glyfTable, ok := sfnt.Table("glyf")
	if !ok {
		return nil, fmt.Errorf("TrueType glyf table is missing")
	}
	entrySize := uint32(2)
	if metrics.Head.IndexToLocFormat == 1 {
		entrySize = 4
	}
	count := uint64(metrics.Maxp.NumGlyphs) + 1
	expected := count * uint64(entrySize)
	if expected > uint64(^uint(0)>>1) || uint64(locaTable.Length) < expected {
		return nil, fmt.Errorf("TrueType loca table has %d bytes; need at least %d", locaTable.Length, expected)
	}
	data, err := sfnt.ReadTableRange("loca", 0, int64(expected), int64(expected))
	if err != nil {
		return nil, fmt.Errorf("read TrueType loca: %w", err)
	}
	offsets := make([]uint32, int(count))
	var previous uint32
	for i := range offsets {
		var current uint32
		if entrySize == 2 {
			current = uint32(binary.BigEndian.Uint16(data[i*2:i*2+2])) * 2
		} else {
			current = binary.BigEndian.Uint32(data[i*4:i*4+4])
		}
		if current < previous {
			return nil, fmt.Errorf("TrueType loca offsets descend at boundary %d: %d < %d", i, current, previous)
		}
		if current > glyfTable.Length {
			return nil, fmt.Errorf("TrueType loca offset %d at boundary %d exceeds glyf length %d", current, i, glyfTable.Length)
		}
		offsets[i] = current
		previous = current
	}
	return &TrueTypeLoca{offsets: offsets, glyfSize: glyfTable.Length}, nil
}

// GlyphRange returns the half-open byte range of a glyph in the glyf table.
// Equal start and end offsets represent an empty glyph.
func (l *TrueTypeLoca) GlyphRange(gid uint16) (start, end uint32, ok bool) {
	if l == nil || int(gid)+1 >= len(l.offsets) {
		return 0, 0, false
	}
	return l.offsets[gid], l.offsets[int(gid)+1], true
}

// GlyphCount returns the number of glyphs represented by this loca table.
func (l *TrueTypeLoca) GlyphCount() uint16 {
	if l == nil || len(l.offsets) == 0 {
		return 0
	}
	return uint16(len(l.offsets) - 1)
}
