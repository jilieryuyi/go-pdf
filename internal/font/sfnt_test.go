package font

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
)

func makeTestSFNT(flavor uint32, records ...SFNTTable) []byte {
	directoryEnd := 12 + len(records)*16
	size := directoryEnd
	for _, record := range records {
		end := int(record.Offset) + int(record.Length)
		if end > size {
			size = end
		}
	}
	data := make([]byte, size)
	binary.BigEndian.PutUint32(data[0:4], flavor)
	binary.BigEndian.PutUint16(data[4:6], uint16(len(records)))
	for i, record := range records {
		offset := 12 + i*16
		copy(data[offset:offset+4], record.Tag)
		binary.BigEndian.PutUint32(data[offset+4:offset+8], record.Checksum)
		binary.BigEndian.PutUint32(data[offset+8:offset+12], record.Offset)
		binary.BigEndian.PutUint32(data[offset+12:offset+16], record.Length)
		for j := uint32(0); j < record.Length; j++ {
			data[int(record.Offset+j)] = byte(j + 1)
		}
	}
	return data
}

func TestParseSFNTReadsTableOnDemand(t *testing.T) {
	data := makeTestSFNT(0x00010000, SFNTTable{Tag: "head", Checksum: 7, Offset: 28, Length: 4})
	font, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		t.Fatal(err)
	}
	table, ok := font.Table("head")
	if !ok || table.Checksum != 7 || table.Offset != 28 || table.Length != 4 {
		t.Fatalf("Table(head) = %+v, %v", table, ok)
	}
	got, err := font.ReadTable("head", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte{1, 2, 3, 4}) {
		t.Fatalf("ReadTable(head) = %v", got)
	}
	got[0] = 99
	again, err := font.ReadTable("head", 0)
	if err != nil || again[0] != 1 {
		t.Fatalf("table reads must return independent buffers: %v, %v", again, err)
	}
}

func TestParseSFNTRejectsInvalidDirectoryAndBounds(t *testing.T) {
	valid := makeTestSFNT(0x00010000, SFNTTable{Tag: "head", Offset: 28, Length: 4})
	tests := []struct {
		name string
		data []byte
		opts SFNTOptions
	}{
		{name: "short header", data: []byte("short")},
		{name: "unsupported flavor", data: makeTestSFNT(0x12345678, SFNTTable{Tag: "head", Offset: 28, Length: 4})},
		{name: "collection requires dedicated parser", data: makeTestSFNT(0x74746366, SFNTTable{Tag: "head", Offset: 28, Length: 4})},
		{name: "directory budget", data: valid, opts: SFNTOptions{MaxDirectoryBytes: 12}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := ParseSFNT(bytes.NewReader(test.data), int64(len(test.data)), test.opts); err == nil {
				t.Fatal("expected parse error")
			}
		})
	}

	font, err := ParseSFNT(bytes.NewReader(valid), int64(len(valid)), SFNTOptions{MaxTableBytes: 3})
	if err != nil {
		t.Fatalf("directory parsing should remain lazy for oversized tables: %v", err)
	}
	if _, err := font.ReadTable("head", 0); err == nil {
		t.Fatal("expected table read budget rejection")
	}
}

func TestParseSFNTRejectsDuplicateTagsAndOutOfRangeTables(t *testing.T) {
	duplicate := makeTestSFNT(0x00010000,
		SFNTTable{Tag: "head", Offset: 44, Length: 1},
		SFNTTable{Tag: "head", Offset: 45, Length: 1},
	)
	if _, err := ParseSFNT(bytes.NewReader(duplicate), int64(len(duplicate)), SFNTOptions{}); err == nil {
		t.Fatal("expected duplicate tag rejection")
	}

	outOfRange := makeTestSFNT(0x00010000, SFNTTable{Tag: "head", Offset: 28, Length: 4})
	binary.BigEndian.PutUint32(outOfRange[24:28], 0xfffffff0)
	if _, err := ParseSFNT(bytes.NewReader(outOfRange), int64(len(outOfRange)), SFNTOptions{}); err == nil {
		t.Fatal("expected out-of-range table rejection")
	}
}

func TestParseSFNTRejectsTableOverlappingDirectory(t *testing.T) {
	data := makeTestSFNT(0x00010000, SFNTTable{Tag: "head", Offset: 12, Length: 4})
	if _, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{}); err == nil {
		t.Fatal("expected directory overlap rejection")
	}
}

type shortReaderAt struct{ data []byte }

func (r shortReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= int64(len(r.data)) {
		return 0, io.EOF
	}
	n := copy(p, r.data[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func TestParseSFNTPropagatesShortRead(t *testing.T) {
	data := makeTestSFNT(0x00010000, SFNTTable{Tag: "head", Offset: 28, Length: 4})
	if _, err := ParseSFNT(shortReaderAt{data: data[:8]}, 32, SFNTOptions{}); err == nil {
		t.Fatal("expected short header read error")
	}
	font, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil {
		t.Fatal(err)
	}
	font.source = shortReaderAt{data: data[:29]}
	if _, err := font.ReadTable("head", 0); err == nil {
		t.Fatal("expected short table read error")
	}
}

 
func TestCheckedSFNTAllocationLength(t *testing.T) {
	if got, err := checkedSFNTAllocationLength(123, 1<<31-1); err != nil || got != 123 {
		t.Fatalf("checked allocation length = %d, %v; want 123, nil", got, err)
	}
	if _, err := checkedSFNTAllocationLength(1<<31, 1<<31-1); err == nil {
		t.Fatal("expected allocation larger than platform int limit to fail")
	}
	if _, err := checkedSFNTAllocationLength(-1, 1<<31-1); err == nil {
		t.Fatal("expected negative allocation length to fail")
	}
}

 
func TestParseSFNTRejectsOverlappingTableRanges(t *testing.T) {
	tests := []struct {
		name string
		records []SFNTTable
	}{
		{
			name: "partial overlap",
			records: []SFNTTable{
				{Tag: "head", Offset: 44, Length: 8},
				{Tag: "maxp", Offset: 48, Length: 8},
			},
		},
		{
			name: "same non-empty range",
			records: []SFNTTable{
				{Tag: "head", Offset: 44, Length: 4},
				{Tag: "maxp", Offset: 44, Length: 4},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data := makeTestSFNT(0x00010000, test.records...)
			if _, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{}); err == nil {
				t.Fatal("expected overlapping table ranges to be rejected")
			}
		})
	}
}

func TestParseSFNTAllowsAdjacentAndEmptyTableRanges(t *testing.T) {
	data := makeTestSFNT(0x00010000,
		SFNTTable{Tag: "head", Offset: 60, Length: 4},
		SFNTTable{Tag: "maxp", Offset: 64, Length: 4},
		SFNTTable{Tag: "name", Offset: 68, Length: 0},
	)
	if _, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{}); err != nil {
		t.Fatalf("adjacent and empty table ranges should be valid: %v", err)
	}
}
