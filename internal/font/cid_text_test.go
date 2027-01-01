package font

import (
	"encoding/binary"
	"testing"
)

func TestCIDFontTextDecoderResolvesCodeCIDGIDAndUnicode(t *testing.T) {
	encoding, err := ParseCMap([]byte(`2 begincodespacerange
<00> <7f>
<8100> <81ff>
endcodespacerange
2 begincidchar
<41> 2
<8101> 1
endcidchar`), CMapOptions{})
	if err != nil {
		t.Fatal(err)
	}
	toUnicode, err := ParseCMap([]byte(`2 begincodespacerange
<00> <7f>
<8100> <81ff>
endcodespacerange
2 beginbfchar
<41> <0041>
<8101> <03A9>
endbfchar`), CMapOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cmap, err := NewCIDFontCMap(encoding, toUnicode)
	if err != nil {
		t.Fatal(err)
	}
	stream := make([]byte, 6)
	binary.BigEndian.PutUint16(stream[2:4], 17)
	binary.BigEndian.PutUint16(stream[4:6], 23)
	gidMap, err := ParseCIDToGIDMap(stream, 64)
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := NewCIDFontTextDecoder(cmap, gidMap)
	if err != nil {
		t.Fatal(err)
	}
	glyph, n, ok := decoder.ReadGlyph([]byte{0x81, 0x01, 0x41})
	if !ok || n != 2 || glyph.CID != 1 || glyph.GID != 17 || glyph.Unicode != "Ω" || !glyph.HasUnicode {
		t.Fatalf("ReadGlyph = %#v, %d, %v", glyph, n, ok)
	}
	glyph, n, ok = decoder.ReadGlyph([]byte{0x41})
	if !ok || n != 1 || glyph.CID != 2 || glyph.GID != 23 || glyph.Unicode != "A" || !glyph.HasUnicode {
		t.Fatalf("ReadGlyph(simple) = %#v, %d, %v", glyph, n, ok)
	}
}

func TestCIDFontTextDecoderMissingGIDStopsPrefix(t *testing.T) {
	encoding, err := ParseCMap([]byte(`1 begincodespacerange <00> <ff> endcodespacerange
2 begincidchar
<41> 0
<42> 3
endcidchar`), CMapOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cmap, err := NewCIDFontCMap(encoding, nil)
	if err != nil {
		t.Fatal(err)
	}
	gidMap, err := ParseCIDToGIDMap([]byte{0, 9}, 8)
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := NewCIDFontTextDecoder(cmap, gidMap)
	if err != nil {
		t.Fatal(err)
	}
	glyphs, consumed := decoder.Decode([]byte{'A', 'B', 'A'}, 10)
	if len(glyphs) != 1 || consumed != 1 || glyphs[0].GID != 9 || glyphs[0].HasUnicode {
		t.Fatalf("Decode = %#v, %d; want first glyph only", glyphs, consumed)
	}
}

func TestNewCIDFontTextDecoderRequiresBothMappings(t *testing.T) {
	if _, err := NewCIDFontTextDecoder(nil, IdentityCIDToGIDMap()); err == nil {
		t.Fatal("expected missing CMap error")
	}
	encoding, err := ParseCMap([]byte(`1 begincodespacerange <00> <ff> endcodespacerange
1 begincidchar <41> 1 endcidchar`), CMapOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cmap, err := NewCIDFontCMap(encoding, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewCIDFontTextDecoder(cmap, nil); err == nil {
		t.Fatal("expected missing GID map error")
	}
}
