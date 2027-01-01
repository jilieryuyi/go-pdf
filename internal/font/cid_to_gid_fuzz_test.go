package font

import (
	"encoding/binary"
	"testing"
)

// FuzzCIDToGIDMap validates the bounded big-endian CID-to-GID table parser
// against arbitrary byte streams and checks every successful lookup against
// the source bytes. It also exercises odd-length rejection and out-of-range
// CID behavior without allocating beyond the supplied fuzz input.
func FuzzCIDToGIDMap(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0x00, 0x01})
	f.Add([]byte{0x12, 0x34, 0xab, 0xcd})
	f.Add([]byte{0xff})

	f.Fuzz(func(t *testing.T, data []byte) {
		original := append([]byte(nil), data...)
		limit := len(data)
		if limit == 0 {
			limit = 1
		}
		mapping, err := ParseCIDToGIDMap(data, limit)
		if len(data)%2 != 0 {
			if err == nil {
				t.Fatal("odd-length CIDToGIDMap stream was accepted")
			}
		} else {
			if err != nil {
				t.Fatalf("even-length CIDToGIDMap stream rejected: %v", err)
			}
			if mapping == nil || mapping.Len() != len(data)/2 {
				t.Fatalf("mapping length = %v; want %d entries", mapping, len(data)/2)
			}
			for cid := 0; cid < len(data)/2; cid++ {
				got, ok := mapping.GlyphID(uint32(cid))
				want := binary.BigEndian.Uint16(data[cid*2 : cid*2+2])
				if !ok || got != want {
					t.Fatalf("CID %d maps to (%d,%v); want (%d,true)", cid, got, ok, want)
				}
			}
			if _, ok := mapping.GlyphID(uint32(len(data) / 2)); ok {
				t.Fatal("CID immediately beyond the map was reported present")
			}
		}
		if len(data) > 0 {
			if _, err := ParseCIDToGIDMap(data, len(data)-1); err == nil {
				t.Fatal("map larger than its explicit byte budget was accepted")
			}
		}
		for i := range original {
			if data[i] != original[i] {
				t.Fatalf("parser mutated source byte %d", i)
			}
		}
	})
}
