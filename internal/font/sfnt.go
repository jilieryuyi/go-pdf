package font

import (
	"encoding/binary"
	"fmt"
	"io"
	"sort"
)

// SFNTOptions bounds directory parsing and individual table reads.
type SFNTOptions struct {
	// MaxTables limits the number of directory records. Values <= 0 use 4096.
	MaxTables int
	// MaxDirectoryBytes limits the header and table-directory bytes read.
	// Values <= 0 use 1 MiB.
	MaxDirectoryBytes int64
	// MaxTableBytes limits a single ReadTable allocation. Values <= 0 use 64 MiB.
	MaxTableBytes int64
	// MaxFontProgramBytes limits the owned copy made by ParseTrueTypeFontProgram.
	// Values <= 0 use 128 MiB. ParseSFNT itself remains zero-copy.
	MaxFontProgramBytes int64
}

const (
	defaultSFNTMaxTables         = 4096
	defaultSFNTMaxDirectoryBytes = 1 << 20
	defaultSFNTMaxTableBytes     = 64 << 20
)

// SFNTTable describes one table in an SFNT font. Its fields are immutable
// after ParseSFNT returns.
type SFNTTable struct {
	Tag      string
	Checksum uint32
	Offset   uint32
	Length   uint32
}

// SFNT is a bounded, random-access view of an SFNT font directory. It does not
// retain or copy the font file; table bytes are read only when requested.
type SFNT struct {
	source       io.ReaderAt
	size         int64
	flavor       uint32
	tables       []SFNTTable
	byTag        map[string]int
	maxTableSize int64
}

// ParseSFNT reads only the 12-byte SFNT header and its bounded table directory.
// Supported flavors are TrueType (0x00010000), legacy Apple True ('true'),
// legacy Type 1 ('typ1'), and OpenType/CFF ('OTTO'). TTC collections are
// rejected explicitly because their face-offset directory needs a separate
// collection-aware entry point.
func ParseSFNT(source io.ReaderAt, size int64, opts SFNTOptions) (*SFNT, error) {
	if source == nil {
		return nil, fmt.Errorf("SFNT source is nil")
	}
	if size < 12 {
		return nil, fmt.Errorf("SFNT file is shorter than its 12-byte header")
	}
	if opts.MaxTables <= 0 {
		opts.MaxTables = defaultSFNTMaxTables
	}
	if opts.MaxDirectoryBytes <= 0 {
		opts.MaxDirectoryBytes = defaultSFNTMaxDirectoryBytes
	}
	if opts.MaxTableBytes <= 0 {
		opts.MaxTableBytes = defaultSFNTMaxTableBytes
	}
	if opts.MaxTables > 65535 {
		opts.MaxTables = 65535
	}
	if opts.MaxDirectoryBytes < 12 {
		return nil, fmt.Errorf("SFNT directory byte limit %d is smaller than the header", opts.MaxDirectoryBytes)
	}

	var header [12]byte
	if err := readAtFull(source, header[:], 0); err != nil {
		return nil, fmt.Errorf("read SFNT header: %w", err)
	}
	flavor := binary.BigEndian.Uint32(header[0:4])
	switch flavor {
	case 0x00010000, 0x74727565, 0x74797031, 0x4F54544F: // 1.0, true, typ1, OTTO
	case 0x74746366: // ttcf
		return nil, fmt.Errorf("TrueType Collection (ttcf) requires collection-aware parsing")
	default:
		return nil, fmt.Errorf("unsupported SFNT flavor 0x%08x", flavor)
	}

	numTables := int(binary.BigEndian.Uint16(header[4:6]))
	if numTables == 0 {
		return nil, fmt.Errorf("SFNT directory contains no tables")
	}
	if numTables > opts.MaxTables {
		return nil, fmt.Errorf("SFNT table count %d exceeds limit %d", numTables, opts.MaxTables)
	}
	directoryBytes := int64(12) + int64(numTables)*16
	if directoryBytes > opts.MaxDirectoryBytes {
		return nil, fmt.Errorf("SFNT directory size %d exceeds limit %d", directoryBytes, opts.MaxDirectoryBytes)
	}
	if directoryBytes > size {
		return nil, fmt.Errorf("SFNT directory ends at %d beyond file size %d", directoryBytes, size)
	}

	records := make([]byte, int64(numTables)*16)
	if err := readAtFull(source, records, 12); err != nil {
		return nil, fmt.Errorf("read SFNT table directory: %w", err)
	}
	font := &SFNT{
		source: source, size: size, flavor: flavor,
		tables: make([]SFNTTable, 0, numTables),
		byTag: make(map[string]int, numTables),
		maxTableSize: opts.MaxTableBytes,
	}
	for i := 0; i < numTables; i++ {
		record := records[i*16 : (i+1)*16]
		tag := string(record[:4])
		if _, exists := font.byTag[tag]; exists {
			return nil, fmt.Errorf("SFNT directory contains duplicate table %q", tag)
		}
		table := SFNTTable{
			Tag: tag, Checksum: binary.BigEndian.Uint32(record[4:8]),
			Offset: binary.BigEndian.Uint32(record[8:12]),
			Length: binary.BigEndian.Uint32(record[12:16]),
		}
		end := uint64(table.Offset) + uint64(table.Length)
		if end > uint64(size) {
			return nil, fmt.Errorf("SFNT table %q range [%d,%d) exceeds file size %d", tag, table.Offset, end, size)
		}
		if table.Offset < uint32(directoryBytes) {
			return nil, fmt.Errorf("SFNT table %q overlaps the header or table directory", tag)
		}
		font.byTag[tag] = len(font.tables)
		font.tables = append(font.tables, table)
	}
	// Validate physical table ranges independently of the tag-sorted lookup
	// order. Non-empty tables must not overlap; otherwise two logical tables
	// could alias attacker-controlled bytes and produce inconsistent parsing.
	physical := append([]SFNTTable(nil), font.tables...)
	sort.Slice(physical, func(i, j int) bool {
		if physical[i].Offset == physical[j].Offset {
			return physical[i].Length < physical[j].Length
		}
		return physical[i].Offset < physical[j].Offset
	})
	var previousEnd uint64
	var previousTag string
	for i, table := range physical {
		if table.Length == 0 {
			continue
		}
		start := uint64(table.Offset)
		end := start + uint64(table.Length)
		if i > 0 && start < previousEnd {
			return nil, fmt.Errorf("SFNT table %q overlaps table %q", table.Tag, previousTag)
		}
		previousEnd = end
		previousTag = table.Tag
	}

	sort.Slice(font.tables, func(i, j int) bool {
		return font.tables[i].Tag < font.tables[j].Tag
	})
	// Rebuild the index after sorting so lookups remain deterministic.
	for i := range font.tables {
		font.byTag[font.tables[i].Tag] = i
	}
	return font, nil
}

// Flavor returns the four-byte SFNT flavor as its big-endian uint32 value.
func (f *SFNT) Flavor() uint32 {
	if f == nil {
		return 0
	}
	return f.flavor
}

// Tables returns a defensive copy of the sorted table directory.
func (f *SFNT) Tables() []SFNTTable {
	if f == nil {
		return nil
	}
	return append([]SFNTTable(nil), f.tables...)
}

// Table returns metadata for tag without reading its data.
func (f *SFNT) Table(tag string) (SFNTTable, bool) {
	if f == nil {
		return SFNTTable{}, false
	}
	index, ok := f.byTag[tag]
	if !ok {
		return SFNTTable{}, false
	}
	return f.tables[index], true
}

// ReadTable reads one table on demand. The allocation is bounded by the
// MaxTableBytes value supplied to ParseSFNT; callers may lower the per-call
// limit further. The returned slice is owned by the caller.
func (f *SFNT) ReadTable(tag string, maxBytes int64) ([]byte, error) {
	if f == nil {
		return nil, fmt.Errorf("SFNT is nil")
	}
	table, ok := f.Table(tag)
	if !ok {
		return nil, fmt.Errorf("SFNT table %q not found", tag)
	}
	limit := f.maxTableSize
	if maxBytes > 0 && maxBytes < limit {
		limit = maxBytes
	}
	if int64(table.Length) > limit {
		return nil, fmt.Errorf("SFNT table %q length %d exceeds read limit %d", tag, table.Length, limit)
	}
	allocationLength, err := checkedSFNTAllocationLength(int64(table.Length), int64(int(^uint(0)>>1)))
	if err != nil {
		return nil, fmt.Errorf("SFNT table %q: %w", tag, err)
	}
	data := make([]byte, allocationLength)
	if len(data) == 0 {
		return data, nil
	}
	if err := readAtFull(f.source, data, int64(table.Offset)); err != nil {
		return nil, fmt.Errorf("read SFNT table %q: %w", tag, err)
	}
	return data, nil
}

func readAtFull(source io.ReaderAt, dst []byte, offset int64) error {
	n, err := source.ReadAt(dst, offset)
	if n == len(dst) {
		return nil
	}
	if err == nil {
		err = io.ErrUnexpectedEOF
	}
	return err
}

// ReadTableRange reads a bounded subrange of one table without allocating the
// complete table. The returned bytes are owned by the caller.
func (f *SFNT) ReadTableRange(tag string, offset, length, maxBytes int64) ([]byte, error) {
	if f == nil {
		return nil, fmt.Errorf("SFNT is nil")
	}
	table, ok := f.Table(tag)
	if !ok {
		return nil, fmt.Errorf("SFNT table %q not found", tag)
	}
	if offset < 0 || length < 0 || offset > int64(table.Length) || length > int64(table.Length)-offset {
		return nil, fmt.Errorf("SFNT table %q range offset %d length %d is outside table length %d", tag, offset, length, table.Length)
	}
	limit := f.maxTableSize
	if maxBytes > 0 && maxBytes < limit {
		limit = maxBytes
	}
	if length > limit {
		return nil, fmt.Errorf("SFNT table %q range length %d exceeds read limit %d", tag, length, limit)
	}
	allocationLength, err := checkedSFNTAllocationLength(length, int64(int(^uint(0)>>1)))
	if err != nil {
		return nil, fmt.Errorf("SFNT table %q range: %w", tag, err)
	}
	data := make([]byte, allocationLength)
	if len(data) == 0 {
		return data, nil
	}
	if err := readAtFull(f.source, data, int64(table.Offset)+offset); err != nil {
		return nil, fmt.Errorf("read SFNT table %q range: %w", tag, err)
	}
	return data, nil
}

 
// checkedSFNTAllocationLength prevents int conversion from wrapping on 32-bit
// platforms when callers configure table budgets larger than the address space.
func checkedSFNTAllocationLength(length, maxInt int64) (int, error) {
	if length < 0 {
		return 0, fmt.Errorf("negative allocation length %d", length)
	}
	if maxInt < 0 || length > maxInt {
		return 0, fmt.Errorf("allocation length %d exceeds platform int limit %d", length, maxInt)
	}
	return int(length), nil
}
