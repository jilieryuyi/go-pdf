package font

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func compositeGlyphFixture(flags uint16, componentGID uint16, args []byte, transform []int16, instructions []byte) []byte {
	data := make([]byte, 10)
	binary.BigEndian.PutUint16(data[:2], 0xFFFF)
	binary.BigEndian.PutUint16(data[6:8], 100)
	binary.BigEndian.PutUint16(data[8:10], 100)
	var record [4]byte
	binary.BigEndian.PutUint16(record[:2], flags)
	binary.BigEndian.PutUint16(record[2:], componentGID)
	data = append(data, record[:]...)
	data = append(data, args...)
	for _, value := range transform {
		var raw [2]byte
		binary.BigEndian.PutUint16(raw[:], uint16(value))
		data = append(data, raw[:]...)
	}
	if flags&trueTypeCompositeHaveInstructions != 0 {
		var length [2]byte
		binary.BigEndian.PutUint16(length[:], uint16(len(instructions)))
		data = append(data, length[:]...)
		data = append(data, instructions...)
	}
	return data
}

func parseCompositeFixture(t *testing.T, glyphData []byte, opts TrueTypeCompositeOptions) (*TrueTypeCompositeGlyph, error) {
	t.Helper()
	// The fixture has three glyphs; only glyph zero is composite.
	offset := len(glyphData) / 2
	locaData := make([]byte, 8)
	binary.BigEndian.PutUint16(locaData[2:4], uint16(offset))
	binary.BigEndian.PutUint16(locaData[4:6], uint16(offset))
	binary.BigEndian.PutUint16(locaData[6:8], uint16(offset))
	data, metrics := makeLocaFixture(0, locaData, uint32(len(glyphData)))
	glyfOffset := uint32(12 + 6*16 + 54 + 32 + 36 + 12 + 8)
	copy(data[glyfOffset:glyfOffset+uint32(len(glyphData))], glyphData)
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil { t.Fatal(err) }
	loca, err := ParseTrueTypeLoca(sfnt, metrics)
	if err != nil { t.Fatal(err) }
	return ParseTrueTypeCompositeGlyph(sfnt, loca, 0, opts)
}

func TestParseTrueTypeCompositeGlyphXYAndTransform(t *testing.T) {
	glyph := compositeGlyphFixture(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeHaveXYScale,
		2,
		[]byte{0xFF, 0xFE, 0x00, 0x03},
		[]int16{8192, -4096},
		nil,
	)
	parsed, err := parseCompositeFixture(t, glyph, TrueTypeCompositeOptions{})
	if err != nil { t.Fatal(err) }
	if len(parsed.Components) != 1 { t.Fatalf("got %d components", len(parsed.Components)) }
	component := parsed.Components[0]
	if component.GlyphID != 2 || component.Arg1 != -2 || component.Arg2 != 3 || !component.ArgsAreXY {
		t.Fatalf("unexpected component arguments: %+v", component)
	}
	if component.XX != 0.5 || component.YY != -0.25 || component.XY != 0 || component.YX != 0 {
		t.Fatalf("unexpected component transform: %+v", component)
	}
}

func TestParseTrueTypeCompositeGlyphPointArgumentsAndMatrix(t *testing.T) {
	glyph := compositeGlyphFixture(
		trueTypeCompositeHaveMatrix,
		2,
		[]byte{4, 9},
		[]int16{16384, 4096, -2048, 8192},
		nil,
	)
	parsed, err := parseCompositeFixture(t, glyph, TrueTypeCompositeOptions{})
	if err != nil { t.Fatal(err) }
	component := parsed.Components[0]
	if component.ArgsAreXY || component.ParentPoint != 4 || component.ComponentPoint != 9 {
		t.Fatalf("unexpected point arguments: %+v", component)
	}
	if component.XX != 1 || component.XY != 0.25 || component.YX != -0.125 || component.YY != 0.5 {
		t.Fatalf("unexpected 2x2 transform: %+v", component)
	}
}

func TestParseTrueTypeCompositeGlyphInstructionsAndLimits(t *testing.T) {
	glyph := compositeGlyphFixture(
		trueTypeCompositeArgsXY|trueTypeCompositeHaveInstructions,
		1,
		[]byte{2, 3},
		nil,
		[]byte{0xAA, 0xBB},
	)
	parsed, err := parseCompositeFixture(t, glyph, TrueTypeCompositeOptions{})
	if err != nil { t.Fatal(err) }
	if len(parsed.Instructions) != 2 || parsed.Instructions[0] != 0xAA {
		t.Fatalf("unexpected instructions: %v", parsed.Instructions)
	}
	if _, err := parseCompositeFixture(t, glyph, TrueTypeCompositeOptions{MaxComponents: 0}); err != nil {
		t.Fatalf("default component limit rejected one component: %v", err)
	}
	if _, err := parseCompositeFixture(t, glyph, TrueTypeCompositeOptions{MaxInstructionBytes: 1}); err == nil {
		t.Fatal("expected instruction budget rejection")
	}
}

func TestParseTrueTypeCompositeGlyphRejectsMalformedRecords(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		opts TrueTypeCompositeOptions
	}{
		{name: "truncated component header", data: append(make([]byte, 10), 1, 2)},
		{name: "truncated arguments", data: compositeGlyphFixture(trueTypeCompositeArgWords, 1, []byte{0}, nil, nil)},
		{name: "conflicting transforms", data: compositeGlyphFixture(trueTypeCompositeHaveScale|trueTypeCompositeHaveMatrix, 1, []byte{0, 0}, nil, nil)},
		{name: "reserved flags", data: compositeGlyphFixture(0x4000, 1, []byte{0, 0}, nil, nil)},
		{name: "component limit", data: compositeGlyphFixture(trueTypeCompositeMore, 1, []byte{0, 0}, nil, nil)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			opts := test.opts
			if test.name == "component limit" { opts.MaxComponents = 1 }
			if _, err := parseCompositeFixture(t, test.data, opts); err == nil {
				t.Fatal("expected malformed composite glyph rejection")
			}
		})
	}
}


func parseCompositeFixtureWithLongLoca(t *testing.T, glyphData []byte) (*TrueTypeCompositeGlyph, error) {
	t.Helper()
	if uint64(len(glyphData)) > uint64(^uint32(0)) {
		t.Fatal("composite fixture exceeds uint32")
	}
	locaData := make([]byte, 16)
	for i := 1; i < 4; i++ {
		binary.BigEndian.PutUint32(locaData[i*4:i*4+4], uint32(len(glyphData)))
	}
	data, metrics := makeLocaFixture(1, locaData, uint32(len(glyphData)))
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		t.Fatal(err)
	}
	glyfTable, ok := sfnt.Table("glyf")
	if !ok {
		t.Fatal("glyf table missing from fixture")
	}
	copy(data[glyfTable.Offset:glyfTable.Offset+uint32(len(glyphData))], glyphData)
	sfnt, err = ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		t.Fatal(err)
	}
	loca, err := ParseTrueTypeLoca(sfnt, metrics)
	if err != nil {
		t.Fatal(err)
	}
	return ParseTrueTypeCompositeGlyph(sfnt, loca, 0, TrueTypeCompositeOptions{})
}

func TestParseTrueTypeCompositeGlyphPaddingBytes(t *testing.T) {
	base := compositeGlyphFixture(0, 1, []byte{0, 0}, nil, nil)
	for _, tc := range []struct {
		name string
		padding []byte
		wantErr bool
	}{
		{name: "one zero alignment byte", padding: []byte{0}},
		{name: "two zero alignment bytes", padding: []byte{0, 0}},
		{name: "three zero alignment bytes", padding: []byte{0, 0, 0}},
		{name: "non-zero alignment byte", padding: []byte{0, 0x7F}, wantErr: true},
		{name: "more than three trailing bytes", padding: []byte{0, 0, 0, 0}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			glyphData := append(append([]byte(nil), base...), tc.padding...)
			_, err := parseCompositeFixtureWithLongLoca(t, glyphData)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ParseTrueTypeCompositeGlyph error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}


func TestParseTrueTypeCompositeGlyphOffsetFlags(t *testing.T) {
	for _, tc := range []struct {
		name string
		flags uint16
		want uint16
		wantErr bool
	}{
		{name: "scaled", flags: trueTypeCompositeScaledOffset, want: trueTypeCompositeScaledOffset},
		{name: "unscaled", flags: trueTypeCompositeUnscaledOffset, want: trueTypeCompositeUnscaledOffset},
		{name: "neither uses default", flags: 0, want: 0},
		{name: "both are invalid", flags: trueTypeCompositeScaledOffset | trueTypeCompositeUnscaledOffset, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			glyph := compositeGlyphFixture(tc.flags|trueTypeCompositeArgsXY, 1, []byte{4, 5}, nil, nil)
			parsed, err := parseCompositeFixture(t, glyph, TrueTypeCompositeOptions{})
			if tc.wantErr {
				if err == nil { t.Fatal("expected conflicting offset flags to be rejected") }
				return
			}
			if err != nil { t.Fatal(err) }
			if got := parsed.Components[0].Flags & (trueTypeCompositeScaledOffset | trueTypeCompositeUnscaledOffset); got != tc.want {
				t.Fatalf("offset flags = %#x, want %#x", got, tc.want)
			}
		})
	}
}

func TestParseTrueTypeCompositeGlyphRejectsInstructionsBeforeFinalComponent(t *testing.T) {
	first := compositeGlyphFixture(
		trueTypeCompositeArgsXY|trueTypeCompositeMore|trueTypeCompositeHaveInstructions,
		1,
		[]byte{0, 0},
		nil,
		[]byte{0xAA},
	)
	second := compositeGlyphFixture(trueTypeCompositeArgsXY, 2, []byte{0, 0}, nil, nil)
	glyph := append(first, second[10:]...)
	if _, err := parseCompositeFixture(t, glyph, TrueTypeCompositeOptions{}); err == nil {
		t.Fatal("expected WE_HAVE_INSTRUCTIONS on a non-final component to be rejected")
	}
}

func TestParseTrueTypeCompositeGlyphRejectsMultipleUseMyMetricsComponents(t *testing.T) {
	first := compositeGlyphFixture(trueTypeCompositeArgsXY|trueTypeCompositeMore|trueTypeCompositeUseMyMetrics, 1, []byte{0, 0}, nil, nil)
	second := compositeGlyphFixture(trueTypeCompositeArgsXY|trueTypeCompositeUseMyMetrics, 2, []byte{0, 0}, nil, nil)
	glyph := append(first, second[10:]...)
	if _, err := parseCompositeFixture(t, glyph, TrueTypeCompositeOptions{}); err == nil {
		t.Fatal("expected multiple USE_MY_METRICS components to be rejected by the composite parser")
	}
}
