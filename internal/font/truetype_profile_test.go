package font

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func makeGlyphProfileFixture(t *testing.T, glyph []byte, maxpOffset int, maxpValue uint16) ([]byte, *SFNT, *TrueTypeMetrics, *TrueTypeLoca) {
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
	headTable, ok := sfnt.Table("head")
	if !ok {
		t.Fatal("head table missing")
	}
	binary.BigEndian.PutUint16(data[int(headTable.Offset)+40:int(headTable.Offset)+42], 10)
	binary.BigEndian.PutUint16(data[int(headTable.Offset)+42:int(headTable.Offset)+44], 10)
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
	return data, sfnt, metrics, loca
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
			_, sfnt, metrics, loca := makeGlyphProfileFixture(t, simpleGlyphFixture(), tc.offset, tc.value)
			if err := ValidateTrueTypeGlyphProfile(sfnt, metrics, loca); err == nil {
				t.Fatalf("expected actual simple-glyph %s to exceed maxp value %d", tc.name, tc.value)
			}
		})
	}
}

func TestValidateTrueTypeGlyphProfileRejectsCompositeComponentMaximum(t *testing.T) {
	glyph := compositeGlyphFixture(0, 1, []byte{0, 0}, nil, nil)
	_, sfnt, metrics, loca := makeGlyphProfileFixture(t, glyph, 28, 0)
	if err := ValidateTrueTypeGlyphProfile(sfnt, metrics, loca); err == nil {
		t.Fatal("expected composite component count to exceed maxp maxComponentElements")
	}
}

func TestValidateTrueTypeGlyphProfileRejectsInstructionMaximum(t *testing.T) {
	glyph := simpleGlyphFixture()
	withInstructions := make([]byte, len(glyph)+2)
	copy(withInstructions[:14], glyph[:14])
	binary.BigEndian.PutUint16(withInstructions[12:14], 2)
	withInstructions[14], withInstructions[15] = 0xAA, 0xBB
	copy(withInstructions[16:], glyph[14:])
	_, sfnt, metrics, loca := makeGlyphProfileFixture(t, withInstructions, 26, 1)
	if err := ValidateTrueTypeGlyphProfile(sfnt, metrics, loca); err == nil {
		t.Fatal("expected simple glyph instruction bytes to exceed maxp maxSizeOfInstructions")
	}

	composite := compositeGlyphFixture(
		trueTypeCompositeArgsXY|trueTypeCompositeHaveInstructions,
		1,
		[]byte{0, 0},
		nil,
		[]byte{0xAA, 0xBB},
	)
	_, sfnt, metrics, loca = makeGlyphProfileFixture(t, composite, 26, 1)
	if err := ValidateTrueTypeGlyphProfile(sfnt, metrics, loca); err == nil {
		t.Fatal("expected composite glyph instruction bytes to exceed maxp maxSizeOfInstructions")
	}
}

func TestValidateTrueTypeGlyphProfileAcceptsDeclaredMaxima(t *testing.T) {
	_, sfnt, metrics, loca := makeGlyphProfileFixture(t, simpleGlyphFixture(), 6, 2)
	if err := ValidateTrueTypeGlyphProfile(sfnt, metrics, loca); err != nil {
		t.Fatalf("glyph data within maxp maxima rejected: %v", err)
	}
}


func TestParseTrueTypeFontProgramRejectsUnderstatedGlyphProfile(t *testing.T) {
	data, _, _, _ := makeGlyphProfileFixture(t, simpleGlyphFixture(), 6, 1)
	if _, err := ParseTrueTypeFontProgram(data, SFNTOptions{}); err == nil {
		t.Fatal("expected embedded font with understated maxp maxPoints to be rejected")
	}
}


func TestValidateTrueTypeGlyphProfileRejectsCompositeCycle(t *testing.T) {
	glyph := compositeGlyphFixture(0, 0, []byte{0, 0}, nil, nil)
	_, sfnt, metrics, loca := makeGlyphProfileFixture(t, glyph, 28, 4)
	if err := ValidateTrueTypeGlyphProfile(sfnt, metrics, loca); err == nil {
		t.Fatal("expected self-referencing composite glyph cycle to be rejected")
	}
}

func TestValidateTrueTypeGlyphProfileRejectsCompositeDepthUnderstatement(t *testing.T) {
	glyph := compositeGlyphFixture(0, 1, []byte{0, 0}, nil, nil)
	_, sfnt, metrics, loca := makeGlyphProfileFixture(t, glyph, 30, 0)
	if err := ValidateTrueTypeGlyphProfile(sfnt, metrics, loca); err == nil {
		t.Fatal("expected composite depth to exceed maxp maxComponentDepth")
	}
}


func makeCompositeExpansionFixture(t *testing.T, maxpOffset int, maxpValue uint16) (*SFNT, *TrueTypeMetrics, *TrueTypeLoca) {
	t.Helper()
	simple := simpleGlyphFixture()
	composite := compositeGlyphFixture(0, 0, []byte{0, 0}, nil, nil)
	if len(simple)%2 != 0 || len(composite)%2 != 0 {
		t.Fatal("glyph fixtures must be word aligned")
	}
	firstEnd := uint16(len(simple) / 2)
	secondEnd := firstEnd + uint16(len(composite)/2)
	locaData := make([]byte, 8)
	for i, offset := range []uint16{0, firstEnd, secondEnd, secondEnd} {
		binary.BigEndian.PutUint16(locaData[i*2:i*2+2], offset)
	}
	data, _ := makeLocaFixture(0, locaData, uint32(len(simple)+len(composite)))
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		t.Fatal(err)
	}
	glyfTable, _ := sfnt.Table("glyf")
	copy(data[glyfTable.Offset:], append(append([]byte(nil), simple...), composite...))
	headTable, _ := sfnt.Table("head")
	binary.BigEndian.PutUint16(data[int(headTable.Offset)+40:int(headTable.Offset)+42], 100)
	binary.BigEndian.PutUint16(data[int(headTable.Offset)+42:int(headTable.Offset)+44], 100)
	maxpTable, _ := sfnt.Table("maxp")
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

func TestValidateTrueTypeGlyphProfileRejectsExpandedCompositePointMaximum(t *testing.T) {
	sfnt, metrics, loca := makeCompositeExpansionFixture(t, 10, 1)
	if err := ValidateTrueTypeGlyphProfile(sfnt, metrics, loca); err == nil {
		t.Fatal("expected expanded composite points to exceed maxp maxCompositePoints")
	}
}

func TestValidateTrueTypeGlyphProfileRejectsExpandedCompositeContourMaximum(t *testing.T) {
	sfnt, metrics, loca := makeCompositeExpansionFixture(t, 12, 0)
	if err := ValidateTrueTypeGlyphProfile(sfnt, metrics, loca); err == nil {
		t.Fatal("expected expanded composite contours to exceed maxp maxCompositeContours")
	}
}


func TestValidateTrueTypeGlyphProfileAcceptsCompositeWithinExpandedMaxima(t *testing.T) {
	sfnt, metrics, loca := makeCompositeExpansionFixture(t, 10, 2)
	if err := ValidateTrueTypeGlyphProfile(sfnt, metrics, loca); err != nil {
		t.Fatalf("composite outline within maxp maxima rejected: %v", err)
	}
}

func TestValidateTrueTypeCompositeExpansionEnforcesAggregateReferenceBudget(t *testing.T) {
	sfnt, metrics, loca := makeCompositeExpansionFixture(t, 10, 2)
	if err := validateTrueTypeCompositeExpansionWithBudget(sfnt, metrics, loca, 0); err == nil {
		t.Fatal("expected aggregate component-reference budget to reject the first graph edge")
	}
	if err := validateTrueTypeCompositeExpansionWithBudget(sfnt, metrics, loca, 1); err != nil {
		t.Fatalf("exact aggregate component-reference budget rejected: %v", err)
	}
}

func TestValidateTrueTypeCompositeExpansionRejectsNegativeReferenceBudget(t *testing.T) {
	sfnt, metrics, loca := makeCompositeExpansionFixture(t, 10, 2)
	if err := validateTrueTypeCompositeExpansionWithBudget(sfnt, metrics, loca, -1); err == nil {
		t.Fatal("expected negative aggregate component-reference budget to be rejected")
	}
}
