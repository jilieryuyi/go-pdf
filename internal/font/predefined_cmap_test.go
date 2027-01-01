package font

import "testing"

func TestParsePredefinedIdentityCMaps(t *testing.T) {
	for _, tc := range []struct {
		name     string
		vertical bool
	}{
		{name: "Identity-H"},
		{name: "Identity-V", vertical: true},
	} {
		predefined, err := ParsePredefinedCMap(tc.name)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if predefined == nil || predefined.CMap == nil {
			t.Fatalf("%s: missing CMap", tc.name)
		}
		if predefined.Vertical != tc.vertical {
			t.Errorf("%s: Vertical = %v, want %v", tc.name, predefined.Vertical, tc.vertical)
		}
		wantMode := 0
		if tc.vertical {
			wantMode = 1
		}
		if got := predefined.CMap.WritingMode(); got != wantMode {
			t.Errorf("%s: CMap WritingMode() = %d, want %d", tc.name, got, wantMode)
		}
		if got := predefined.CMap.Name(); got != tc.name {
			t.Errorf("%s: CMap name = %q", tc.name, got)
		}
		for _, code := range [][]byte{{0x00, 0x00}, {0x00, 0x41}, {0x12, 0x34}, {0xff, 0xff}} {
			cid, ok := predefined.CMap.LookupCID(code)
			want := uint32(code[0])<<8 | uint32(code[1])
			if !ok || cid != want {
				t.Errorf("%s: LookupCID(%x) = %d,%v; want %d,true", tc.name, code, cid, ok, want)
			}
		}
		if _, ok := predefined.CMap.LookupCID([]byte{0x41}); ok {
			t.Errorf("%s: accepted a one-byte source code", tc.name)
		}
	}
}

func TestPredefinedIdentityCMapIntegratesWithType0Decoder(t *testing.T) {
	predefined, err := ParsePredefinedCMap("Identity-H")
	if err != nil {
		t.Fatal(err)
	}
	encoding, err := NewCIDFontCMap(predefined.CMap, nil)
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := NewCIDFontTextDecoder(encoding, IdentityCIDToGIDMap())
	if err != nil {
		t.Fatal(err)
	}
	glyph, consumed, ok := decoder.ReadGlyph([]byte{0x01, 0x23, 0x45})
	if !ok || consumed != 2 || glyph.CID != 0x0123 || glyph.GID != 0x0123 || glyph.HasUnicode {
		t.Fatalf("ReadGlyph = %#v, %d, %v", glyph, consumed, ok)
	}
}

func TestParsePredefinedCMapRejectsUnknownNames(t *testing.T) {
	for _, name := range []string{"", "Identity", "Identity-HV", "UniJIS-UTF16-H"} {
		if _, err := ParsePredefinedCMap(name); err == nil {
			t.Errorf("ParsePredefinedCMap(%q) unexpectedly succeeded", name)
		}
	}
}
