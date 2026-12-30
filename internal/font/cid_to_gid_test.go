package font

import (
	"encoding/binary"
	"testing"
)

func TestParseCIDToGIDMapBigEndian(t *testing.T) {
	data := make([]byte, 6)
	binary.BigEndian.PutUint16(data[0:2], 0)
	binary.BigEndian.PutUint16(data[2:4], 513)
	binary.BigEndian.PutUint16(data[4:6], 65535)
	mapping, err := ParseCIDToGIDMap(data, 0)
	if err != nil {
		t.Fatal(err)
	}
	for cid, want := range []uint16{0, 513, 65535} {
		got, ok := mapping.GlyphID(uint32(cid))
		if !ok || got != want {
			t.Errorf("GlyphID(%d) = %d, %v; want %d, true", cid, got, ok, want)
		}
	}
	if mapping.Len() != 3 {
		t.Fatalf("Len() = %d; want 3", mapping.Len())
	}
	if _, ok := mapping.GlyphID(3); ok {
		t.Fatal("out-of-range CID unexpectedly mapped")
	}
}

func TestIdentityCIDToGIDMap(t *testing.T) {
	mapping := IdentityCIDToGIDMap()
	for _, cid := range []uint32{0, 1, 255, 65535} {
		got, ok := mapping.GlyphID(cid)
		if !ok || uint32(got) != cid {
			t.Errorf("GlyphID(%d) = %d, %v", cid, got, ok)
		}
	}
	if _, ok := mapping.GlyphID(65536); ok {
		t.Fatal("identity map accepted CID outside 16-bit GID range")
	}
	if mapping.Len() != 1<<16 {
		t.Fatalf("Len() = %d; want 65536", mapping.Len())
	}
}

func TestParseCIDToGIDMapRejectsMalformedAndOversizedStreams(t *testing.T) {
	if _, err := ParseCIDToGIDMap([]byte{0, 1, 2}, 0); err == nil {
		t.Fatal("expected odd-length stream error")
	}
	if _, err := ParseCIDToGIDMap(make([]byte, 4), 3); err == nil {
		t.Fatal("expected stream size limit error")
	}
	if mapping, err := ParseCIDToGIDMap(nil, 1); err != nil || mapping.Len() != 0 {
		t.Fatalf("empty map = %#v, %v; want empty map", mapping, err)
	}
	if gid, ok := (*CIDToGIDMap)(nil).GlyphID(0); ok || gid != 0 {
		t.Fatalf("nil map lookup = %d, %v; want absent", gid, ok)
	}
}
