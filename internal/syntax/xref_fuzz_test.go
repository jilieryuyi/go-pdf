package syntax

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func FuzzParseXRefTable(f *testing.F) {
	f.Add([]byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>"))
	f.Add([]byte("xref\n0 2\n0000000000 65535 f\n0000000017 00000 n\ntrailer << /Size 2 >>"))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = ParseXRefTable(data, XRefOptions{MaxEntries: 4096, Parser: ParserOptions{
			MaxDepth: 32, MaxObjects: 8192, MaxArrayElements: 4096, MaxDictEntries: 4096,
			Lexer: LexerOptions{MaxTokenBytes: 1 << 16},
		}})
	})
}

type xrefFileFuzzSeed struct {
	name                string
	data                []byte
	wantSuccess         bool
	wantEntry           bool
	wantEntryNumber     uint32
	wantEntryKind       XRefEntryKind
	wantEntryGeneration uint16
	wantEntryOffset     uint64
	wantTableOffset     int
	wantErrorContains   string
}

// xrefFileFuzzSeeds is shared by the fuzz target and a deterministic test.
// Keeping expected outcomes here ensures every seed is a meaningful parser
// input rather than merely a corpus item that the fuzz engine can load.
func xrefThreeRevisionOverlaySeed() ([]byte, int) {
	data := []byte("%PDF-1.7\n")
	oldOffset := len(data)
	data = append(data, []byte("xref\n0 2\n0000000000 65535 f\n0000000009 00000 n\ntrailer << /Size 3 >>\n")...)

	middleOffset := len(data)
	middle := fmt.Sprintf(
		"xref\n0 2\n0000000001 65535 f\n0000000000 00001 f\ntrailer << /Size 3 /Prev %d >>\n",
		oldOffset,
	)
	data = append(data, []byte(middle)...)

	newestOffset := len(data)
	newest := fmt.Sprintf(
		"xref\n0 1\n0000000001 65535 f\n2 1\n0000000009 00000 n\ntrailer << /Size 3 /Prev %d >>\nstartxref\n%d\n%%%%EOF",
		middleOffset, newestOffset,
	)
	data = append(data, []byte(newest)...)
	return data, newestOffset
}

func xrefShrinkingSizeChainSeed() ([]byte, int) {
	data := []byte("%PDF-1.7\n")
	oldOffset := len(data)
	data = append(data, []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 3 >>\n")...)
	newestOffset := len(data)
	newest := fmt.Sprintf(
		"xref\n0 1\n0000000000 65535 f\ntrailer << /Size 2 /Prev %d >>\nstartxref\n%d\n%%%%EOF",
		oldOffset, newestOffset,
	)
	data = append(data, []byte(newest)...)
	return data, newestOffset
}

func xrefFileFuzzSeeds() []xrefFileFuzzSeed {
	classic := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\nstartxref\n0\n%%EOF")

	// A complete two-entry XRef stream: object zero is the free-list head,
	// and object one (the stream itself) is an in-use entry at byte offset zero.
	xrefRecords := []byte{
		0, 0, 0, 0, 0, 0xff, 0xff,
		1, 0, 0, 0, 0, 0, 0,
	}
	xrefStream := []byte(fmt.Sprintf(
		"1 0 obj\n<< /Type /XRef /Size 2 /W [1 4 2] /Index [0 2] /Length %d >>\nstream\n",
		len(xrefRecords),
	))
	xrefStream = append(xrefStream, xrefRecords...)
	xrefStream = append(xrefStream, []byte("\nendstream\nendobj\nstartxref\n0\n%%EOF")...)

	classicLeadingWhitespacePrefix := "%PDF-1.7\n"
	classicLeadingWhitespaceOffset := len(classicLeadingWhitespacePrefix)
	classicLeadingWhitespace := []byte(classicLeadingWhitespacePrefix + " \nxref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")
	classicLeadingWhitespace = append(classicLeadingWhitespace, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF", classicLeadingWhitespaceOffset))...)

	streamLeadingWhitespaceRecords := []byte{
		0, 0, 0, 0, 0, 0xff, 0xff,
		1, 0, 0, 0, 0, 0, 0,
	}
	streamLeadingWhitespace := []byte(fmt.Sprintf(
		" \n1 0 obj\n<< /Type /XRef /Size 2 /W [1 4 2] /Index [0 2] /Length %d >>\nstream\n",
		len(streamLeadingWhitespaceRecords),
	))
	streamLeadingWhitespace = append(streamLeadingWhitespace, streamLeadingWhitespaceRecords...)
	streamLeadingWhitespace = append(streamLeadingWhitespace, []byte("\nendstream\nendobj\nstartxref\n0\n%%EOF")...)

	oldRevision := "xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n"
	newOffset := len(oldRevision)
	incremental := oldRevision + fmt.Sprintf(
		"xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev 0 >>\nstartxref\n%d\n%%%%EOF",
		newOffset,
	)

	classicTable := "xref\n0 1\n0000000000 65535 f\n"
	placeholder := fmt.Sprintf("trailer << /Size 2 /XRefStm %010d >>\n", 0)
	supplementOffset := len(classicTable) + len(placeholder)
	trailer := fmt.Sprintf("trailer << /Size 2 /XRefStm %010d >>\n", supplementOffset)
	supplementRecords := []byte{
		1,
		byte(supplementOffset >> 24),
		byte(supplementOffset >> 16),
		byte(supplementOffset >> 8),
		byte(supplementOffset),
		0, 0,
	}
	supplement := fmt.Sprintf(
		"1 0 obj\n<< /Type /XRef /Size 2 /W [1 4 2] /Index [1 1] /Length %d >>\nstream\n",
		len(supplementRecords),
	)
	hybrid := []byte(classicTable + trailer + supplement)
	hybrid = append(hybrid, supplementRecords...)
	hybrid = append(hybrid, []byte("\nendstream\nendobj\nstartxref\n0\n%%EOF")...)

	// Keep malformed variants of the valid hybrid fixture in the shared
	// deterministic/fuzz corpus so the supplemental stream's namespace
	// metadata is exercised end to end.
	hybridMismatchedSize := bytes.Replace(
		append([]byte(nil), hybrid...),
		[]byte("/Size 2 /W"),
		[]byte("/Size 3 /W"),
		1,
	)
	hybridOutOfRangeEntry := bytes.Replace(
		append([]byte(nil), hybrid...),
		[]byte("/Index [1 1]"),
		[]byte("/Index [2 1]"),
		1,
	)

	hybridLeadingWhitespaceTable := "xref\n0 1\n0000000000 65535 f\n"
	hybridLeadingWhitespacePlaceholder := fmt.Sprintf("trailer << /Size 2 /XRefStm %010d >>\n", 0)
	hybridLeadingWhitespaceOffset := len(hybridLeadingWhitespaceTable) + len(hybridLeadingWhitespacePlaceholder)
	hybridLeadingWhitespaceTrailer := fmt.Sprintf("trailer << /Size 2 /XRefStm %010d >>\n", hybridLeadingWhitespaceOffset)
	hybridLeadingWhitespace := []byte(hybridLeadingWhitespaceTable + hybridLeadingWhitespaceTrailer + " \n")
	hybridLeadingWhitespaceRecords := []byte{1, 0, 0, 0, 0, 0, 0}
	hybridLeadingWhitespaceStream := fmt.Sprintf(
		"1 0 obj\n<< /Type /XRef /Size 2 /W [1 4 2] /Index [1 1] /Length %d >>\nstream\n",
		len(hybridLeadingWhitespaceRecords),
	)
	hybridLeadingWhitespace = append(hybridLeadingWhitespace, []byte(hybridLeadingWhitespaceStream)...)
	hybridLeadingWhitespace = append(hybridLeadingWhitespace, hybridLeadingWhitespaceRecords...)
	hybridLeadingWhitespace = append(hybridLeadingWhitespace, []byte("\nendstream\nendobj\nstartxref\n0\n%%EOF")...)

	hybridRevision, hybridObjectOffset, hybridRevisionXRefOffset := hybridRevisionFixture(false)
	hybridTableOverride, _, hybridTableXRefOffset := hybridRevisionFixture(true)

	threeRevision, threeRevisionOffset := xrefThreeRevisionOverlaySeed()
	shrinkingSize, _ := xrefShrinkingSizeChainSeed()

	return []xrefFileFuzzSeed{
		{name: "classic table", data: classic, wantSuccess: true},
		{name: "xref stream", data: xrefStream, wantSuccess: true, wantEntry: true, wantEntryNumber: 1, wantEntryKind: XRefInUse},
		{name: "incremental Prev chain", data: []byte(incremental), wantSuccess: true, wantTableOffset: newOffset},
		{name: "hybrid supplement", data: hybrid, wantSuccess: true, wantEntry: true, wantEntryNumber: 1, wantEntryKind: XRefInUse, wantEntryOffset: uint64(supplementOffset)},
		{name: "hybrid supplement mismatched Size", data: hybridMismatchedSize, wantErrorContains: "hybrid /XRefStm /Size does not match classic trailer /Size"},
		{name: "hybrid supplement entry exceeds Size", data: hybridOutOfRangeEntry, wantErrorContains: "hybrid /XRefStm object number 2 exceeds classic trailer /Size 2"},
		{name: "hybrid supplement across Prev revisions", data: hybridRevision, wantSuccess: true, wantEntry: true, wantEntryNumber: 7, wantEntryKind: XRefInUse, wantEntryOffset: uint64(hybridObjectOffset), wantTableOffset: hybridRevisionXRefOffset},
		{name: "hybrid classic table precedence", data: hybridTableOverride, wantSuccess: true, wantEntry: true, wantEntryNumber: 7, wantEntryKind: XRefFree, wantEntryGeneration: 1, wantTableOffset: hybridTableXRefOffset},
		{name: "three-revision sparse overlay", data: threeRevision, wantSuccess: true, wantEntry: true, wantEntryNumber: 1, wantEntryKind: XRefFree, wantEntryGeneration: 1, wantTableOffset: threeRevisionOffset},
		{name: "older revision exceeds newer Size", data: shrinkingSize, wantErrorContains: "older xref revision /Size 3 exceeds newer revision /Size 2"},
		{name: "classic startxref points to leading whitespace", data: classicLeadingWhitespace, wantErrorContains: "does not point to the section start"},
		{name: "XRef stream startxref points to leading whitespace", data: streamLeadingWhitespace, wantErrorContains: "does not point to the section start"},
		{name: "hybrid XRefStm points to leading whitespace", data: hybridLeadingWhitespace, wantErrorContains: "hybrid /XRefStm offset"},
		{name: "missing startxref marker", data: []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>"), wantErrorContains: "startxref not found"},
		{name: "self-referential Prev", data: []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev 0 >>\nstartxref\n0\n%%EOF"), wantErrorContains: "xref /Prev cycle"},
		{name: "forward Prev offset", data: []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev 1 >>\nstartxref\n0\n%%EOF"), wantErrorContains: "must be earlier than current xref offset"},
		{name: "self-referential XRefStm", data: []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /XRefStm 0 >>\nstartxref\n0\n%%EOF"), wantErrorContains: "hybrid /XRefStm points to its own xref table"},
		{name: "out-of-file XRefStm offset", data: []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /XRefStm 999999 >>\nstartxref\n0\n%%EOF"), wantErrorContains: "outside file size"},
		{name: "negative Prev offset", data: []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev -1 >>\nstartxref\n0\n%%EOF"), wantErrorContains: "invalid trailer /Prev offset: must be an unsigned integer"},
		{name: "fractional Prev offset", data: []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev 0.5 >>\nstartxref\n0\n%%EOF"), wantErrorContains: "invalid trailer /Prev offset: must be an unsigned integer"},
		{name: "overflow Prev offset", data: []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev 18446744073709551616 >>\nstartxref\n0\n%%EOF"), wantErrorContains: "invalid trailer /Prev offset: must be an unsigned integer"},
		{name: "negative XRefStm offset", data: []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /XRefStm -1 >>\nstartxref\n0\n%%EOF"), wantErrorContains: "invalid trailer /XRefStm offset: must be an unsigned integer"},
		{name: "fractional XRefStm offset", data: []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /XRefStm 0.5 >>\nstartxref\n0\n%%EOF"), wantErrorContains: "invalid trailer /XRefStm offset: must be an unsigned integer"},
		{name: "overflow XRefStm offset", data: []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /XRefStm 18446744073709551616 >>\nstartxref\n0\n%%EOF"), wantErrorContains: "invalid trailer /XRefStm offset: must be an unsigned integer"},
	}
}

func xrefFileFuzzOptions() XRefFileOptions {
	return XRefFileOptions{
		MaxTailBytes:    64 << 10,
		MaxSectionBytes: 64 << 10,
		MaxRevisions:    16,
		MaxTotalEntries: 4096,
		Table: XRefOptions{
			MaxEntries: 4096,
			Parser: ParserOptions{
				MaxDepth:         32,
				MaxObjects:       8192,
				MaxArrayElements: 4096,
				MaxDictEntries:   4096,
				Lexer: LexerOptions{
					MaxTokenBytes: 1 << 16,
				},
			},
		},
	}
}

func TestParseXRefFileFuzzSeeds(t *testing.T) {
	for _, seed := range xrefFileFuzzSeeds() {
		t.Run(seed.name, func(t *testing.T) {
			got, err := ParseXRefFile(bytes.NewReader(seed.data), int64(len(seed.data)), xrefFileFuzzOptions())
			if seed.wantSuccess {
				if err != nil {
					t.Fatalf("ParseXRefFile() error = %v, want success", err)
				}
			} else {
				if err == nil {
					t.Fatal("ParseXRefFile() succeeded, want malformed seed rejection")
				}
				if seed.wantErrorContains != "" && !strings.Contains(err.Error(), seed.wantErrorContains) {
					t.Fatalf("ParseXRefFile() error = %v, want it to contain %q", err, seed.wantErrorContains)
				}
				return
			}
			if got.Offset != seed.wantTableOffset {
				t.Fatalf("merged XRef offset = %d, want %d", got.Offset, seed.wantTableOffset)
			}
			if seed.wantEntry {
				entry, ok := got.Entries[seed.wantEntryNumber]
				if !ok || entry.Kind != seed.wantEntryKind || entry.Generation != seed.wantEntryGeneration || entry.Offset != seed.wantEntryOffset {
					t.Fatalf("object %d entry = %#v, present=%v; want kind %d generation %d offset %d", seed.wantEntryNumber, entry, ok, seed.wantEntryKind, seed.wantEntryGeneration, seed.wantEntryOffset)
				}
			}
		})
	}
}

// FuzzParseXRefFile exercises the complete file-level XRef path, including
// startxref discovery, classic tables, XRef streams, hybrid supplements and
// incremental /Prev traversal. All parser budgets remain deliberately small
// so malformed inputs cannot turn the fuzz target into an unbounded workload.
func FuzzParseXRefFile(f *testing.F) {
	for _, seed := range xrefFileFuzzSeeds() {
		f.Add(seed.data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			t.Skip()
		}
		_, _ = ParseXRefFile(bytes.NewReader(data), int64(len(data)), xrefFileFuzzOptions())
	})
}
