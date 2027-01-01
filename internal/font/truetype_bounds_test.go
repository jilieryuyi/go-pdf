package font

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func makeGlyphBoundsFixture(t *testing.T, headBounds [4]int16) ([]byte, *SFNT, *TrueTypeMetrics, *TrueTypeLoca) {
	t.Helper()
	data, _ := makeLocaFixture(0, []byte{0, 0, 0, 10, 0, 10, 0, 10}, 20)
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		t.Fatal(err)
	}
	headTable, ok := sfnt.Table("head")
	if !ok {
		t.Fatal("head table missing")
	}
	for i, value := range headBounds {
		binary.BigEndian.PutUint16(data[int(headTable.Offset)+36+i*2:int(headTable.Offset)+38+i*2], uint16(value))
	}
	writeGlyphTableFixture(t, data, simpleGlyphFixture())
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
	return data, sfnt, metrics, loca
}

func TestValidateTrueTypeGlyphBounds(t *testing.T) {
	_, sfnt, metrics, loca := makeGlyphBoundsFixture(t, [4]int16{0, 0, 10, 10})
	if err := ValidateTrueTypeGlyphBounds(sfnt, metrics, loca); err != nil {
		t.Fatalf("glyph bounds inside head bounds should pass: %v", err)
	}

	_, sfnt, metrics, loca = makeGlyphBoundsFixture(t, [4]int16{0, 0, 9, 10})
	if err := ValidateTrueTypeGlyphBounds(sfnt, metrics, loca); err == nil {
		t.Fatal("expected glyph extending past head xMax to be rejected")
	}

	_, sfnt, metrics, loca = makeGlyphBoundsFixture(t, [4]int16{1, 0, 10, 10})
	if err := ValidateTrueTypeGlyphBounds(sfnt, metrics, loca); err == nil {
		t.Fatal("expected glyph extending before head xMin to be rejected")
	}
}

func TestValidateTrueTypeGlyphBoundsRejectsTruncatedHeader(t *testing.T) {
	data, _ := makeLocaFixture(0, []byte{0, 0, 0, 4, 0, 4, 0, 4}, 8)
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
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
	if err := ValidateTrueTypeGlyphBounds(sfnt, metrics, loca); err == nil {
		t.Fatal("expected truncated non-empty glyph header rejection")
	}
}
