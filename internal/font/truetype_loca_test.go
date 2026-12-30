package font

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func makeLocaFixture(format int16, locaData []byte, glyfLength uint32) ([]byte, *TrueTypeMetrics) {
	base := makeTrueTypeMetricFixture()
	baseSFNT, _ := ParseSFNT(bytes.NewReader(base), int64(len(base)), SFNTOptions{})
	metrics, _ := ParseTrueTypeMetrics(baseSFNT)
	tables := []struct {
		tag string
		data []byte
	}{
		{"head", make([]byte, 54)},
		{"maxp", make([]byte, 32)},
		{"hhea", make([]byte, 36)},
		{"hmtx", make([]byte, 12)},
		{"loca", locaData},
		{"glyf", make([]byte, glyfLength)},
	}
	binary.BigEndian.PutUint32(tables[0].data[12:16], 0x5F0F3CF5)
	binary.BigEndian.PutUint16(tables[0].data[18:20], 1000)
	binary.BigEndian.PutUint16(tables[0].data[50:52], uint16(format))
	binary.BigEndian.PutUint32(tables[1].data[:4], 0x00010000)
	binary.BigEndian.PutUint16(tables[1].data[4:6], 3)
	binary.BigEndian.PutUint16(tables[1].data[6:8], 2)
	binary.BigEndian.PutUint16(tables[1].data[8:10], 1)
	binary.BigEndian.PutUint16(tables[1].data[10:12], 2)
	binary.BigEndian.PutUint16(tables[1].data[12:14], 1)
	binary.BigEndian.PutUint16(tables[1].data[14:16], 2)
	binary.BigEndian.PutUint16(tables[1].data[26:28], 32)
	binary.BigEndian.PutUint16(tables[1].data[28:30], 4)
	binary.BigEndian.PutUint16(tables[1].data[30:32], 2)
	binary.BigEndian.PutUint32(tables[2].data[:4], 0x00010000)
	binary.BigEndian.PutUint16(tables[2].data[34:36], 2)
	binary.BigEndian.PutUint16(tables[3].data[0:2], 500)
	binary.BigEndian.PutUint16(tables[3].data[4:6], 600)
	directoryEnd := 12 + len(tables)*16
	total := directoryEnd
	records := make([]SFNTTable, len(tables))
	for i, table := range tables {
		records[i] = SFNTTable{Tag: table.tag, Offset: uint32(total), Length: uint32(len(table.data))}
		total += len(table.data)
	}
	data := make([]byte, total)
	binary.BigEndian.PutUint32(data[:4], 0x00010000)
	binary.BigEndian.PutUint16(data[4:6], uint16(len(tables)))
	for i, record := range records {
		pos := 12 + i*16
		copy(data[pos:pos+4], record.Tag)
		binary.BigEndian.PutUint32(data[pos+8:pos+12], record.Offset)
		binary.BigEndian.PutUint32(data[pos+12:pos+16], record.Length)
		copy(data[record.Offset:], tables[i].data)
	}
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		panic("invalid generated loca fixture: " + err.Error())
	}
	// Write format and loca bytes through the parsed table directory. This
	// keeps fixture construction independent of the table layout and catches
	// accidental offset drift when tables are added or reordered.
	headTable, ok := sfnt.Table("head")
	if !ok {
		panic("generated loca fixture has no head table")
	}
	locaTable, ok := sfnt.Table("loca")
	if !ok {
		panic("generated loca fixture has no loca table")
	}
	binary.BigEndian.PutUint16(data[headTable.Offset+50:headTable.Offset+52], uint16(format))
	copy(data[locaTable.Offset:locaTable.Offset+locaTable.Length], locaData)
	sfnt, err = ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		panic("invalid finalized loca fixture: " + err.Error())
	}
	metrics, err = ParseTrueTypeMetrics(sfnt)
	if err != nil {
		panic("invalid metrics in loca fixture: " + err.Error())
	}
	if metrics.Head.IndexToLocFormat != format {
		panic("generated loca fixture has incorrect indexToLocFormat")
	}
	return data, metrics
}

func TestParseTrueTypeLocaShortAndLongOffsets(t *testing.T) {
	tests := []struct {
		name string
		format int16
		loca []byte
		want [][2]uint32
	}{
		{"short", 0, []byte{0,0, 0,2, 0,2, 0,5}, [][2]uint32{{0,4},{4,4},{4,10}}},
		{"long", 1, []byte{0,0,0,0, 0,0,0,0, 0,0,0,4, 0,0,0,4}, [][2]uint32{{0,0},{0,4},{4,4}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data, metrics := makeLocaFixture(test.format, test.loca, 12)
			sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
			if err != nil { t.Fatal(err) }
			loca, err := ParseTrueTypeLoca(sfnt, metrics)
			if err != nil { t.Fatal(err) }
			if loca.GlyphCount() != 3 { t.Fatalf("GlyphCount = %d", loca.GlyphCount()) }
			for gid, want := range test.want {
				start, end, ok := loca.GlyphRange(uint16(gid))
				if !ok || start != want[0] || end != want[1] {
					t.Fatalf("GlyphRange(%d) = %d,%d,%v; want %v", gid, start, end, ok, want)
				}
			}
			if _, _, ok := loca.GlyphRange(3); ok { t.Fatal("out-of-range GID resolved") }
		})
	}
}

func TestParseTrueTypeLocaRejectsMalformedOffsets(t *testing.T) {
	tests := []struct { name string; format int16; loca []byte }{
		{"descending short", 0, []byte{0,4, 0,2, 0,2, 0,5}},
		{"descending long", 1, []byte{0,0,0,0, 0,0,0,8, 0,0,0,4, 0,0,0,10}},
		{"past glyf", 1, []byte{0,0,0,0, 0,0,0,4, 0,0,0,14, 0,0,0,14}},
		{"truncated", 1, []byte{0,0,0,0, 0,0,0,4}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data, metrics := makeLocaFixture(test.format, test.loca, 12)
			sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
			if err != nil { t.Fatal(err) }
			if _, err := ParseTrueTypeLoca(sfnt, metrics); err == nil {
				t.Fatal("expected malformed loca rejection")
			}
		})
	}
}

func TestTrueTypeLocaRejectsMissingTablesAndNilInputs(t *testing.T) {
	if _, err := ParseTrueTypeLoca(nil, nil); err == nil { t.Fatal("expected nil input rejection") }
	data, _ := makeLocaFixture(0, []byte{0,0,0,2,0,2,0,5}, 12)
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil { t.Fatal(err) }
	if _, err := ParseTrueTypeLoca(sfnt, nil); err == nil { t.Fatal("expected nil metrics rejection") }
}
