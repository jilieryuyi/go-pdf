package font

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func makeGlyphProfileFixture(t *testing.T, glyph []byte, maxpOffset int, maxpValue uint16) (*SFNT, *TrueTypeMetrics, *TrueTypeLoca) {
	t.Helper()
	if len(glyph)%2 != 0 {
		glyph = append(append([]byte(nil), glyph...), 0)
	}
	glyphHalfwords := uint16(len(glyph) / 2)
	locaData := []byte{0, 0, 0, byte(glyphHalfwords), 0, byte(glyphHalfwords), 0, byte(glyphHalfwords)}
	data, _ := makeLocaFixture(0, locaData, uint32(len(glyph)))
	writeGlyphTableFixture(t, data, glyph)
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		t.Fatal(err)
	}
	maxpTable, ok := sfnt.Table("maxp")
	if !ok {
		t.Fatal("maxp table missing")
	}
	binary.BigEndian.PutUint16(data[int(maxpTable.Offset)+maxpOffset:int(maxpTable.Offset)+maxpOffset+2], maxpValue)
	sfnt, err = ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		t.Fatal(err)
	}
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil {
		t.Fatal(err)
	}
	loca, err := ParseTrueTypeLoca(sfnt, metrics)
	if err != nil {
		t.Fatal(err)
	}
	return sfnt, metrics, loca
}

func TestValidateTrueTypeGlyphProfileRejectsSimpleGlyphMaxima(t *testing.T) {
	for _, tc := range []struct {
		name string
		offset int
		value uint16
	}{
		{name: "maxPoints", offset: 6, value: 1},
		{name: "maxContours", offset: 8, value: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sfnt, metrics, loca := makeGlyphProfileFixture(t, simpleGlyphFixture(), tc.offset, tc.value)
			if err := ValidateTrueTypeGlyphProfile(sfnt, metrics, loca); err == nil {
				t.Fatalf("expected actual simple-glyph %s to exceed maxp value %d", tc.name, tc.value)
			}
		})
	}
}

func TestValidateTrueTypeGlyphProfileRejectsCompositeComponentMaximum(t *testing.T) {
	glyph := compositeGlyphFixture(0, 1, []byte{0, 0}, nil, nil)
	sfnt, metrics, loca := makeGlyphProfileFixture(t, glyph, 28, 0)
	if err := ValidateTrueTypeGlyphProfile(sfnt, metrics, loca); err == nil {
		t.Fatal("expected composite component count to exceed maxp maxComponentElements")
	}
}

func TestValidateTrueTypeGlyphProfileAcceptsDeclaredMaxima(t *testing.T) {
	sfnt, metrics, loca := makeGlyphProfileFixture(t, simpleGlyphFixture(), 6, 2)
	if err := ValidateTrueTypeGlyphProfile(sfnt, metrics, loca); err != nil {
		t.Fatalf("glyph data within maxp maxima rejected: %v", err)
	}
}
