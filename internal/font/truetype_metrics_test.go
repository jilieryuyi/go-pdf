package font

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func makeTrueTypeMetricFixture() []byte {
	tables := []struct {
		tag string
		data []byte
	}{
		{"head", make([]byte, 54)},
		{"maxp", make([]byte, 32)},
		{"hhea", make([]byte, 36)},
		{"hmtx", make([]byte, 14)},
	}
	binary.BigEndian.PutUint32(tables[0].data[12:16], 0x5F0F3CF5)
	binary.BigEndian.PutUint16(tables[0].data[18:20], 1000)
	binary.BigEndian.PutUint16(tables[0].data[36:38], uint16(int16(-20)))
	binary.BigEndian.PutUint16(tables[0].data[38:40], uint16(int16(-200)))
	binary.BigEndian.PutUint16(tables[0].data[40:42], 900)
	binary.BigEndian.PutUint16(tables[0].data[42:44], 800)
	binary.BigEndian.PutUint16(tables[0].data[50:52], 0)
	binary.BigEndian.PutUint32(tables[1].data[:4], 0x00010000)
	binary.BigEndian.PutUint16(tables[1].data[4:6], 3)
	binary.BigEndian.PutUint32(tables[2].data[:4], 0x00010000)
	binary.BigEndian.PutUint16(tables[2].data[4:6], 800)
	binary.BigEndian.PutUint16(tables[2].data[6:8], uint16(int16(-200)))
	binary.BigEndian.PutUint16(tables[2].data[34:36], 2)
	// GID 0: advance 500, bearing -10; GID 1: advance 600, bearing 20.
	binary.BigEndian.PutUint16(tables[3].data[0:2], 500)
	binary.BigEndian.PutUint16(tables[3].data[2:4], uint16(int16(-10)))
	binary.BigEndian.PutUint16(tables[3].data[4:6], 600)
	binary.BigEndian.PutUint16(tables[3].data[6:8], 20)
	// GID 2 reuses the final advance width (600), with its own bearing.
	binary.BigEndian.PutUint16(tables[3].data[8:10], uint16(int16(-30)))
	binary.BigEndian.PutUint16(tables[3].data[10:12], 40)
	// The fixture intentionally leaves a trailing byte to verify extra data is ignored.
	tables[3].data[12] = 0xAA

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
		{"bad head magic", func(data []byte) { binary.BigEndian.PutUint32(data[12+16+12:12+16+16], 0) }},
		{"invalid units per em", func(data []byte) { binary.BigEndian.PutUint16(data[12+16+18:12+16+20], 1) }},
		{"inverted bounding box", func(data []byte) { binary.BigEndian.PutUint16(data[12+16+40:12+16+42], uint16(int16(-30))) }},
		{"invalid loca format", func(data []byte) { binary.BigEndian.PutUint16(data[12+16+50:12+16+52], 2) }},
		{"zero glyph count", func(data []byte) { binary.BigEndian.PutUint16(data[12+16+16+4:12+16+16+6], 0) }},
		{"invalid hmetric count", func(data []byte) { binary.BigEndian.PutUint16(data[12+16+32+34:12+16+32+36], 4) }},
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

func TestParseTrueTypeMetricsRejectsTruncatedHmtx(t *testing.T) {
	data := makeTrueTypeMetricFixture()
	// hmtx directory record is the fourth record (offset/length fields).
	binary.BigEndian.PutUint32(data[12+3*16+12:12+3*16+16], 11)
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseTrueTypeMetrics(sfnt); err == nil {
		t.Fatal("expected truncated hmtx rejection")
	}
}
