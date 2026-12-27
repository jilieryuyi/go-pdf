package font

import "testing"

func TestCIDFontCMapReadsMixedCodeLengths(t *testing.T) {
	encoding, err := ParseCMap([]byte(`2 begincodespacerange
<00> <7f>
<8100> <81ff>
endcodespacerange
2 begincidchar
<41> 7
<8142> 300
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
<8142> <D83DDE00>
endbfchar`), CMapOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mapping, err := NewCIDFontCMap(encoding, toUnicode)
	if err != nil {
		t.Fatal(err)
	}

	glyph, n, ok := mapping.ReadGlyph([]byte{0x81, 0x42, 0x41})
	if !ok || n != 2 || glyph.CID != 300 || glyph.Code[0] != 0x81 || glyph.Unicode != "😀" || !glyph.HasUnicode {
		t.Fatalf("ReadGlyph(long) = %#v, %d, %v", glyph, n, ok)
	}
	glyph, n, ok = mapping.ReadGlyph([]byte{0x41, 0x81, 0x42})
	if !ok || n != 1 || glyph.CID != 7 || glyph.Unicode != "A" || !glyph.HasUnicode {
		t.Fatalf("ReadGlyph(short) = %#v, %d, %v", glyph, n, ok)
	}
}

func TestCIDFontCMapDoesNotInferUnicodeFromCID(t *testing.T) {
	encoding, err := ParseCMap([]byte(`1 begincodespacerange <00> <ff> endcodespacerange
1 begincidchar <41> 65 endcidchar`), CMapOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mapping, err := NewCIDFontCMap(encoding, nil)
	if err != nil {
		t.Fatal(err)
	}
	glyph, n, ok := mapping.ReadGlyph([]byte{'A'})
	if !ok || n != 1 || glyph.CID != 65 || glyph.HasUnicode || glyph.Unicode != "" {
		t.Fatalf("ReadGlyph = %#v, %d, %v; CID must not be treated as Unicode", glyph, n, ok)
	}
}

func TestCIDFontCMapDecodeIsBoundedAndStopsOnUnmappedCode(t *testing.T) {
	encoding, err := ParseCMap([]byte(`1 begincodespacerange <00> <ff> endcodespacerange
1 begincidchar <41> 9 endcidchar`), CMapOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mapping, err := NewCIDFontCMap(encoding, nil)
	if err != nil {
		t.Fatal(err)
	}
	glyphs, consumed := mapping.Decode([]byte{'A', 'B', 'A'}, 1)
	if len(glyphs) != 1 || consumed != 1 || glyphs[0].CID != 9 {
		t.Fatalf("Decode(max=1) = %#v, %d", glyphs, consumed)
	}
	glyphs, consumed = mapping.Decode([]byte{'A', 'B', 'A'}, 10)
	if len(glyphs) != 1 || consumed != 1 {
		t.Fatalf("Decode(unmapped middle) = %#v, %d; want valid prefix only", glyphs, consumed)
	}
	if glyphs, consumed = mapping.Decode([]byte{'A', 'A'}, 0); len(glyphs) != 0 || consumed != 0 {
		t.Fatalf("Decode(max=0) = %#v, %d", glyphs, consumed)
	}
}

func TestNewCIDFontCMapRejectsMissingCIDMapping(t *testing.T) {
	encoding, err := ParseCMap([]byte(`1 begincodespacerange <00> <ff> endcodespacerange`), CMapOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewCIDFontCMap(encoding, nil); err == nil {
		t.Fatal("expected missing CID mapping error")
	}
	if _, err := NewCIDFontCMap(nil, nil); err == nil {
		t.Fatal("expected missing encoding error")
	}
}

func TestCIDFontCMapUsesCIDAndToUnicodeRanges(t *testing.T) {
	encoding, err := ParseCMap([]byte(`1 begincodespacerange <8100> <81ff> endcodespacerange
1 begincidrange <8101> <8103> 41 endcidrange`), CMapOptions{})
	if err != nil {
		t.Fatal(err)
	}
	toUnicode, err := ParseCMap([]byte(`1 begincodespacerange <8100> <81ff> endcodespacerange
1 beginbfrange <8101> <8103> <0061> endbfrange`), CMapOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mapping, err := NewCIDFontCMap(encoding, toUnicode)
	if err != nil {
		t.Fatal(err)
	}
	glyphs, consumed := mapping.Decode([]byte{0x81, 0x01, 0x81, 0x02, 0x81, 0x03}, 8)
	if consumed != 6 || len(glyphs) != 3 {
		t.Fatalf("Decode = %d bytes, %d glyphs; want 6 bytes, 3 glyphs", consumed, len(glyphs))
	}
	for i, glyph := range glyphs {
		// cidrange's final operand is the CID assigned to the first source code.
		wantCID := uint32(41 + i)
		if glyph.CID != wantCID || glyph.Unicode != string(rune('a'+i)) || !glyph.HasUnicode {
			t.Errorf("glyph %d = %#v; want CID %d and Unicode %q", i, glyph, wantCID, string(rune('a'+i)))
		}
	}
}

func TestCIDFontCMapRejectsIncompleteSourceCode(t *testing.T) {
	encoding, err := ParseCMap([]byte(`1 begincodespacerange <8100> <81ff> endcodespacerange
1 begincidchar <8101> 5 endcidchar`), CMapOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mapping, err := NewCIDFontCMap(encoding, nil)
	if err != nil {
		t.Fatal(err)
	}
	if glyph, consumed, ok := mapping.ReadGlyph([]byte{0x81}); ok || consumed != 0 || glyph.CID != 0 {
		t.Fatalf("incomplete ReadGlyph = %#v, %d, %v", glyph, consumed, ok)
	}
}
