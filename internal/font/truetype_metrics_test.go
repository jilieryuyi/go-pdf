package font

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func putSignedFixture16(
	dst []byte,
	value int16,
) {
	binary.BigEndian.PutUint16(dst, uint16(value))
}

func makeTrueTypeMetricFixture() []byte {
	tables := []struct {
		tag string
		data []byte
	}{
		{"head", make([]byte, 54)},
		{"maxp", make([]byte, 32)},
		{"hhea", make([]byte, 36)},
		{"hmtx", make([]byte, 12)},
	}
	binary.BigEndian.PutUint32(tables[0].data[12:16], 0x5F0F3CF5)
	binary.BigEndian.PutUint16(tables[0].data[18:20], 1000)
	putSignedFixture16(tables[0].data[36:38], -20)
	putSignedFixture16(tables[0].data[38:40], -200)
	binary.BigEndian.PutUint16(tables[0].data[40:42], 900)
	binary.BigEndian.PutUint16(tables[0].data[42:44], 800)
	binary.BigEndian.PutUint16(tables[0].data[50:52], 0)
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
	binary.BigEndian.PutUint16(tables[2].data[4:6], 800)
	putSignedFixture16(tables[2].data[6:8], -200)
	binary.BigEndian.PutUint16(tables[2].data[34:36], 2)
	// GID 0: advance 500, bearing -10; GID 1: advance 600, bearing 20.
	binary.BigEndian.PutUint16(tables[3].data[0:2], 500)
	putSignedFixture16(tables[3].data[2:4], -10)
	binary.BigEndian.PutUint16(tables[3].data[4:6], 600)
	binary.BigEndian.PutUint16(tables[3].data[6:8], 20)
	// GID 2 reuses the final advance width (600), with its own bearing.
	putSignedFixture16(tables[3].data[8:10], -30)
	binary.BigEndian.PutUint16(tables[3].data[10:12], 40)
	// The fixture includes two bytes of table alignment padding.
	tables[3].data[10] = 0xAA
	tables[3].data[11] = 0xBB

	directoryEnd := 12 + len(tables)*16
	offset := directoryEnd
	records := make([]SFNTTable, len(tables))
	for i, table := range tables {
		records[i] = SFNTTable{Tag: table.tag, Offset: uint32(offset), Length: uint32(len(table.data))}
		offset += len(table.data)
	}
	data := make([]byte, offset)
	binary.BigEndian.PutUint32(data[:4], 0x00010000)
	binary.BigEndian.PutUint16(data[4:6], uint16(len(tables)))
	for i, record := range records {
		pos := 12 + i*16
		copy(data[pos:pos+4], record.Tag)
		binary.BigEndian.PutUint32(data[pos+8:pos+12], record.Offset)
		binary.BigEndian.PutUint32(data[pos+12:pos+16], record.Length)
		copy(data[record.Offset:], tables[i].data)
	}
	return data
}

func TestParseTrueTypeMetricsAndSharedAdvance(t *testing.T) {
	data := makeTrueTypeMetricFixture()
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		t.Fatal(err)
	}
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil {
		t.Fatal(err)
	}
	if metrics.Head.UnitsPerEm != 1000 || metrics.Head.IndexToLocFormat != 0 {
		t.Fatalf("unexpected head: %+v", metrics.Head)
	}
	if metrics.Maxp.MaxPoints != 2 || metrics.Maxp.MaxContours != 1 || metrics.Maxp.MaxZones != 2 || metrics.Maxp.MaxComponentElements != 4 || metrics.Maxp.MaxComponentDepth != 2 {
		t.Fatalf("maxp profile fields were not decoded: %+v", metrics.Maxp)
	}
	if metrics.Maxp.NumGlyphs != 3 || metrics.Hhea.NumberOfHMetrics != 2 {
		t.Fatalf("unexpected glyph counts: maxp=%+v hhea=%+v", metrics.Maxp, metrics.Hhea)
	}
	want := []TrueTypeGlyphMetric{
		{AdvanceWidth: 500, LeftSideBearing: -10},
		{AdvanceWidth: 600, LeftSideBearing: 20},
		{AdvanceWidth: 600, LeftSideBearing: -30},
	}
	for gid, expected := range want {
		got, ok := metrics.GlyphMetric(uint16(gid))
		if !ok || got != expected {
			t.Fatalf("GlyphMetric(%d) = %+v, %v; want %+v", gid, got, ok, expected)
		}
	}
	if _, ok := metrics.GlyphMetric(3); ok {
		t.Fatal("out-of-range GID must not resolve")
	}
}

func TestParseTrueTypeMetricsRejectsMalformedTables(t *testing.T) {
	tests := []struct {
		name string
		edit func([]byte)
	}{
		{"bad head magic", func(data []byte) { binary.BigEndian.PutUint32(data[76+12:76+16], 0) }},
		{"invalid units per em", func(data []byte) { binary.BigEndian.PutUint16(data[76+18:76+20], 1) }},
		{"inverted bounding box", func(data []byte) { putSignedFixture16(data[76+40:76+42], -30) }},
		{"invalid loca format", func(data []byte) { binary.BigEndian.PutUint16(data[76+50:76+52], 2) }},
		{"zero glyph count", func(data []byte) { binary.BigEndian.PutUint16(data[130+4:130+6], 0) }},
		{"invalid max zones", func(data []byte) { binary.BigEndian.PutUint16(data[130+14:130+16], 3) }},
		{"invalid hmetric count", func(data []byte) { binary.BigEndian.PutUint16(data[162+34:162+36], 4) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data := makeTrueTypeMetricFixture()
			test.edit(data)
			sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ParseTrueTypeMetrics(sfnt); err == nil {
				t.Fatal("expected malformed TrueType metrics rejection")
			}
		})
	}
}

func TestParseTrueTypeMetricsReadsOnlyRequiredHmtxBytes(t *testing.T) {
	data := makeTrueTypeMetricFixture()
	// The directory length includes an opaque suffix; only required metrics are read.
	oldLength := binary.BigEndian.Uint32(data[12+3*16+12 : 12+3*16+16])
	binary.BigEndian.PutUint32(data[12+3*16+12:12+3*16+16], oldLength+4)
	data = append(data, 0xDE, 0xAD, 0xBE, 0xEF)
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		t.Fatal(err)
	}
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil {
		t.Fatalf("trailing table bytes must not affect bounded hmtx metrics read: %v", err)
	}
	if got, ok := metrics.GlyphMetric(2); !ok || got.LeftSideBearing != -30 {
		t.Fatalf("final glyph metric = %+v, %v", got, ok)
	}
}

func TestParseTrueTypeMetricsRejectsTruncatedHmtx(t *testing.T) {
	data := makeTrueTypeMetricFixture()
	// hmtx directory record is the fourth record (offset/length fields).
	binary.BigEndian.PutUint32(data[12+3*16+12:12+3*16+16], 9)
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseTrueTypeMetrics(sfnt); err == nil {
		t.Fatal("expected truncated hmtx rejection")
	}
}
