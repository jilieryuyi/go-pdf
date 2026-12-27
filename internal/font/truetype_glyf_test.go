package font

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func simpleGlyphFixture() []byte {
	data := make([]byte, 20)
	binary.BigEndian.PutUint16(data[0:2], 1) // one contour
	binary.BigEndian.PutUint16(data[2:4], 0)
	binary.BigEndian.PutUint16(data[4:6], 0)
	binary.BigEndian.PutUint16(data[6:8], 10)
	binary.BigEndian.PutUint16(data[8:10], 10)
	binary.BigEndian.PutUint16(data[10:12], 1) // final point index
	binary.BigEndian.PutUint16(data[12:14], 0) // no instructions
	data[14], data[15] = 0x31, 0x01 // on-curve zero delta, on-curve word deltas
	binary.BigEndian.PutUint16(data[16:18], 10)
	binary.BigEndian.PutUint16(data[18:20], 10)
	return data
}

func writeGlyphTableFixture(t *testing.T, data, glyph []byte) {
	t.Helper()
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil { t.Fatal(err) }
	table, ok := sfnt.Table("glyf")
	if !ok { t.Fatal("glyf table missing from fixture") }
	if uint64(len(glyph)) > uint64(table.Length) { t.Fatalf("glyph fixture has %d bytes; glyf table has %d", len(glyph), table.Length) }
	copy(data[table.Offset:table.Offset+uint32(len(glyph))], glyph)
}

func parseSimpleGlyphFixture(t *testing.T, glyph []byte, opts TrueTypeGlyphOptions) (*TrueTypeGlyph, *SFNT, *TrueTypeLoca) {
	t.Helper()
	locaBytes := []byte{0, 0, 0, 10, 0, 10, 0, 10} // GID 0 spans 20 bytes; GID 1 and 2 are empty.
	data, metrics := makeLocaFixture(0, locaBytes, 20)
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil { t.Fatal(err) }
	glyfTable, _ := sfnt.Table("glyf")
	copy(data[glyfTable.Offset:glyfTable.Offset+uint32(len(glyph))], glyph)
	sfnt, err = ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil { t.Fatal(err) }
	loca, err := ParseTrueTypeLoca(sfnt, metrics)
	if err != nil { t.Fatal(err) }
	parsed, err := ParseTrueTypeGlyph(sfnt, loca, 0, opts)
	if err != nil { t.Fatal(err) }
	return parsed, sfnt, loca
}

func TestParseTrueTypeSimpleGlyphCoordinates(t *testing.T) {
	glyph, sfnt, loca := parseSimpleGlyphFixture(t, simpleGlyphFixture(), TrueTypeGlyphOptions{})
	if glyph.NumberOfContours != 1 || len(glyph.ContourEnds) != 1 || glyph.ContourEnds[0] != 1 {
		t.Fatalf("unexpected contour metadata: %+v", glyph)
	}
	if len(glyph.Points) != 2 {
		t.Fatalf("got %d points; want 2", len(glyph.Points))
	}
	want := []TrueTypeGlyphPoint{{X: 0, Y: 0, OnCurve: true}, {X: 10, Y: 10, OnCurve: true}}
	for i := range want {
		if glyph.Points[i] != want[i] { t.Fatalf("point %d = %+v; want %+v", i, glyph.Points[i], want[i]) }
	}
	empty, err := ParseTrueTypeGlyph(sfnt, loca, 1, TrueTypeGlyphOptions{})
	if err != nil || len(empty.Points) != 0 { t.Fatalf("empty glyph parse = %+v, %v", empty, err) }
}


func TestParseTrueTypeGlyphShortVectorsAndRepeatedFlags(t *testing.T) {
	glyphData := make([]byte, 26)
	binary.BigEndian.PutUint16(glyphData[0:2], 1)
	binary.BigEndian.PutUint16(glyphData[6:8], 10)
	binary.BigEndian.PutUint16(glyphData[8:10], 10)
	binary.BigEndian.PutUint16(glyphData[10:12], 2)
	binary.BigEndian.PutUint16(glyphData[12:14], 0)
	// The final point is off-curve; 0x24 sets Y-short and positive Y without the on-curve bit.
	glyphData[14], glyphData[15], glyphData[16] = 0x1B, 1, 0x24
	glyphData[17], glyphData[18] = 5, 5
	binary.BigEndian.PutUint16(glyphData[19:21], uint16(65533)) // X delta -3
	binary.BigEndian.PutUint16(glyphData[21:23], 0)
	binary.BigEndian.PutUint16(glyphData[23:25], 0)
	glyphData[25] = 4 // positive short Y delta

	data, metrics := makeLocaFixture(0, []byte{0,0,0,13,0,13,0,13}, 26)
	writeGlyphTableFixture(t, data, glyphData)
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil { t.Fatal(err) }
	loca, err := ParseTrueTypeLoca(sfnt, metrics)
	if err != nil { t.Fatal(err) }
	parsed, err := ParseTrueTypeGlyph(sfnt, loca, 0, TrueTypeGlyphOptions{})
	if err != nil { t.Fatal(err) }
	want := []TrueTypeGlyphPoint{
		{X: 5, Y: 0, OnCurve: true},
		{X: 10, Y: 0, OnCurve: true},
		{X: 7, Y: 4, OnCurve: false},
	}
	if len(parsed.Points) != len(want) { t.Fatalf("got %d points; want %d", len(parsed.Points), len(want)) }
	for i := range want {
		if parsed.Points[i] != want[i] { t.Fatalf("point %d = %+v; want %+v", i, parsed.Points[i], want[i]) }
	}
}



func TestParseTrueTypeGlyphRejectsPointsOutsideDeclaredBounds(t *testing.T) {
	glyphData := simpleGlyphFixture()
	binary.BigEndian.PutUint16(glyphData[6:8], 9) // decoded point reaches X=10
	data, metrics := makeLocaFixture(0, []byte{0, 0, 0, 10, 0, 10, 0, 10}, 20)
	writeGlyphTableFixture(t, data, glyphData)
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		t.Fatal(err)
	}
	loca, err := ParseTrueTypeLoca(sfnt, metrics)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseTrueTypeGlyph(sfnt, loca, 0, TrueTypeGlyphOptions{}); err == nil {
		t.Fatal("expected glyph point outside declared bounding box to be rejected")
	}
}

func TestParseTrueTypeGlyphPaddingBytes(t *testing.T) {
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
			glyphLength := len(simpleGlyphFixture()) + len(tc.padding)
			if glyphLength%2 != 0 {
				// Short loca stores offsets in two-byte units.
				tc.padding = append(tc.padding, 0)
				glyphLength++
			}
			locaBytes := []byte{
				0, 0, 0, byte(glyphLength / 2),
				0, 0, 0, byte(glyphLength / 2),
				0, 0, 0, byte(glyphLength / 2),
				0, 0, 0, byte(glyphLength / 2),
			}
			data, metrics := makeLocaFixture(1, locaBytes, glyphLength)
			glyphWithPadding := append(simpleGlyphFixture(), tc.padding...)
			writeGlyphTableFixture(t, data, glyphWithPadding)
			sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
			if err != nil {
				t.Fatal(err)
			}
			loca, err := ParseTrueTypeLoca(sfnt, metrics)
			if err != nil {
				t.Fatal(err)
			}
			_, err = ParseTrueTypeGlyph(sfnt, loca, 0, TrueTypeGlyphOptions{})
			if (err != nil) != tc.wantErr {
				t.Fatalf("ParseTrueTypeGlyph error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestParseTrueTypeGlyphRejectsMalformedSimpleGlyph(t *testing.T) {
	tests := []struct { name string; edit func([]byte) }{
		{"inverted bounds", func(b []byte) { binary.BigEndian.PutUint16(b[6:8], 0xFFFF) }},
		{"inconsistent point count", func(b []byte) { binary.BigEndian.PutUint16(b[10:12], 0) }},
		{"truncated instructions", func(b []byte) { binary.BigEndian.PutUint16(b[12:14], 5) }},
		{"reserved point flag", func(b []byte) { b[14] = 0xC1 }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data, metrics := makeLocaFixture(0, []byte{0,0,0,10,0,10,0,10}, 20)
			glyphData := simpleGlyphFixture()
			test.edit(glyphData)
			writeGlyphTableFixture(t, data, glyphData)
			sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
			if err != nil { t.Fatal(err) }
			loca, err := ParseTrueTypeLoca(sfnt, metrics)
			if err != nil { t.Fatal(err) }
			if _, err := ParseTrueTypeGlyph(sfnt, loca, 0, TrueTypeGlyphOptions{}); err == nil {
				t.Fatal("expected malformed glyph rejection")
			}
		})
	}
}


func TestParseTrueTypeGlyphRejectsTruncatedCoordinate(t *testing.T) {
	// Short loca stores half-offsets: GID 0 spans 18 bytes while the
	// glyph header and coordinate payload require the full 20-byte fixture.
	data, metrics := makeLocaFixture(0, []byte{0, 0, 0, 9, 0, 10, 0, 10}, 20)
	writeGlyphTableFixture(t, data, simpleGlyphFixture())
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		t.Fatal(err)
	}
	parsedLoca, parseErr := ParseTrueTypeLoca(sfnt, metrics)
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	start, end, ok := parsedLoca.GlyphRange(0)
	if !ok || start != 0 || end != 18 {
		t.Fatalf("truncated fixture glyph range = %d,%d,%v; want 0,18,true", start, end, ok)
	}
	if _, err := ParseTrueTypeGlyph(sfnt, parsedLoca, 0, TrueTypeGlyphOptions{}); err == nil {
		t.Fatal("expected truncated coordinate rejection")
	}
}

func TestParseTrueTypeGlyphRejectsCompositeAndBudgets(t *testing.T) {
	data, metrics := makeLocaFixture(0, []byte{0,0,0,10,0,10,0,10}, 20)
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		t.Fatal(err)
	}
	glyfTable, ok := sfnt.Table("glyf")
	if !ok {
		t.Fatal("glyf table missing from fixture")
	}
	composite := make([]byte, 20)
	binary.BigEndian.PutUint16(composite[:2], 0xFFFF)
	copy(data[glyfTable.Offset:glyfTable.Offset+20], composite)
	sfnt, err = ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		t.Fatal(err)
	}
	loca, err := ParseTrueTypeLoca(sfnt, metrics)
	if err != nil { t.Fatal(err) }
	if _, err := ParseTrueTypeGlyph(sfnt, loca, 0, TrueTypeGlyphOptions{}); err == nil { t.Fatal("expected composite glyph to be deferred") }

	data, metrics = makeLocaFixture(0, []byte{0,0,0,10,0,10,0,10}, 20)
	// Resolve the table offset from the parsed directory instead of duplicating
	// the fixture's table-layout arithmetic.
	sfnt, err = ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil { t.Fatal(err) }
	glyfTable, ok = sfnt.Table("glyf")
	if !ok { t.Fatal("glyf table missing from fixture") }
	copy(data[glyfTable.Offset:glyfTable.Offset+20], simpleGlyphFixture())
	sfnt, err = ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil { t.Fatal(err) }
	loca, err = ParseTrueTypeLoca(sfnt, metrics)
	if err != nil { t.Fatal(err) }
	if _, err := ParseTrueTypeGlyph(sfnt, loca, 0, TrueTypeGlyphOptions{MaxPoints: 1}); err == nil { t.Fatal("expected point budget rejection") }
	if _, err := ParseTrueTypeGlyph(sfnt, loca, 0, TrueTypeGlyphOptions{MaxGlyphBytes: 10}); err == nil { t.Fatal("expected glyph byte budget rejection") }
}

func TestSFNTReadTableRangeBounds(t *testing.T) {
	data, _ := makeLocaFixture(0, []byte{0,0,0,10,0,10,0,10}, 20)
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil { t.Fatal(err) }
	part, err := sfnt.ReadTableRange("glyf", 2, 4, 4)
	if err != nil || len(part) != 4 { t.Fatalf("range read = %v, %v", part, err) }
	if _, err := sfnt.ReadTableRange("glyf", -1, 1, 4); err == nil { t.Fatal("expected negative offset rejection") }
	if _, err := sfnt.ReadTableRange("glyf", 19, 2, 4); err == nil { t.Fatal("expected out-of-range rejection") }
}
