package font

import (
	"encoding/binary"
	"fmt"
)

// CIDToGIDMap maps character identifiers to glyph indices in a CIDFont.
// A nil stream is not represented here: use IdentityCIDToGIDMap for the PDF
// name /Identity, or ParseCIDToGIDMap for a stream value.
type CIDToGIDMap struct {
	identity bool
	gids     []uint16
}

// IdentityCIDToGIDMap creates the predefined identity mapping. Since a GID in
// a TrueType font is a 16-bit index, CIDs above 65535 are not representable.
func IdentityCIDToGIDMap() *CIDToGIDMap {
	return &CIDToGIDMap{identity: true}
}

// ParseCIDToGIDMap parses the big-endian two-byte GID array stored in a
// CIDToGIDMap stream. maxBytes bounds both the input and retained table;
// non-positive values select a conservative 16 MiB default.
func ParseCIDToGIDMap(data []byte, maxBytes int) (*CIDToGIDMap, error) {
	if maxBytes <= 0 {
		maxBytes = 16 << 20
	}
	if len(data) > maxBytes {
		return nil, fmt.Errorf("CIDToGIDMap stream exceeds limit %d", maxBytes)
	}
	if len(data)%2 != 0 {
		return nil, fmt.Errorf("CIDToGIDMap stream has odd byte length")
	}
	gids := make([]uint16, len(data)/2)
	for i := range gids {
		gids[i] = binary.BigEndian.Uint16(data[i*2 : i*2+2])
	}
	return &CIDToGIDMap{gids: gids}, nil
}

// GlyphID returns the GID for cid. For stream maps, a CID outside the
// explicitly supplied table is reported as absent instead of being silently
// mapped to glyph zero.
func (m *CIDToGIDMap) GlyphID(cid uint32) (uint16, bool) {
	if m == nil {
		return 0, false
	}
	if m.identity {
		if cid > 65535 {
			return 0, false
		}
		return uint16(cid), true
	}
	if uint64(cid) >= uint64(len(m.gids)) {
		return 0, false
	}
	return m.gids[int(cid)], true
}

// Len reports the number of explicitly stored CID entries. Identity maps
// have the full 16-bit address space.
func (m *CIDToGIDMap) Len() int {
	if m == nil {
		return 0
	}
	if m.identity {
		return 1 << 16
	}
	return len(m.gids)
}
