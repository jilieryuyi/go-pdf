package syntax

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

type shortReadAt struct {
	data   []byte
	offset int64
}

func (r shortReadAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := bytes.NewReader(r.data).ReadAt(p, off)
	if off == r.offset && n > 0 {
		return n - 1, io.EOF
	}
	return n, err
}

type invalidXRefReadAt struct {
	count int
}

func (r invalidXRefReadAt) ReadAt([]byte, int64) (int, error) {
	return r.count, nil
}

type invalidXRefReadAtOffset struct {
	data      []byte
	offset    int64
	oversized bool
}

func (r invalidXRefReadAtOffset) ReadAt(p []byte, off int64) (int, error) {
	if off == r.offset {
		if r.oversized {
			return len(p) + 1, nil
		}
		return -1, nil
	}
	return bytes.NewReader(r.data).ReadAt(p, off)
}

func TestParseXRefStreamObjectIdentityBoundsObjectNumberToken(t *testing.T) {
	data := []byte(strings.Repeat("1", maxXRefTokenBytes+1) + " 0 obj\n")
	_, _, err := parseXRefStreamObjectIdentity(data, ParserOptions{})
	if err == nil || !strings.Contains(err.Error(), "token exceeds limit") {
		t.Fatalf("parseXRefStreamObjectIdentity() error = %v, want lexical token-limit rejection", err)
	}
}

func TestParseXRefAtBoundsXRefStreamObjectHeaderToken(t *testing.T) {
	data := []byte(strings.Repeat("1", maxXRefTokenBytes+1) + " 0 obj\n")
	_, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{})
	if err == nil || !strings.Contains(err.Error(), "token exceeds limit") {
		t.Fatalf("ParseXRefAt() error = %v, want lexical token-limit rejection", err)
	}
}

func TestXRefReaderAtRejectsInvalidReadCounts(t *testing.T) {
	for _, count := range []int{-1, 11} {
		t.Run(fmt.Sprintf("count_%d", count), func(t *testing.T) {
			want := fmt.Sprintf("invalid PDF ReaderAt read count %d", count)
			if _, err := LocateStartXRef(invalidXRefReadAt{count: count}, 10, 10); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("LocateStartXRef() error = %v, want invalid-count diagnostic %q", err, want)
			}
			if _, err := ParseXRefAt(invalidXRefReadAt{count: count}, 10, 0, XRefFileOptions{}); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("ParseXRefAt() error = %v, want invalid-count diagnostic %q", err, want)
			}
			if _, err := hasWhitespaceLinePrefix(invalidXRefReadAt{count: count}, 1, 1); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("hasWhitespaceLinePrefix() error = %v, want invalid-count diagnostic %q", err, want)
			}
		})
	}
}

func TestParseHybridXRefRejectsInvalidSupplementReaderCounts(t *testing.T) {
	for _, tc := range []struct {
		name      string
		oversized bool
	}{
		{name: "negative count"},
		{name: "count exceeds buffer", oversized: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			classic := "xref\n0 1\n0000000000 65535 f\n"
			placeholder := "trailer << /Size 4 /XRefStm 0000000000 >>\n"
			supplementOffset := len(classic) + len(placeholder)
			trailer := fmt.Sprintf("trailer << /Size 4 /XRefStm %010d >>\n", supplementOffset)
			data := []byte(classic + trailer)

			records := []byte{
				2, 0, 0, 0, 1, 0, 0,
				1, byte(supplementOffset >> 24), byte(supplementOffset >> 16),
				byte(supplementOffset >> 8), byte(supplementOffset), 0, 0,
			}
			stream := fmt.Sprintf(
				"3 0 obj\n<< /Type /XRef /Size 4 /W [1 4 2] /Index [2 2] /Length %d >>\nstream\n",
				len(records),
			)
			data = append(data, []byte(stream)...)
			data = append(data, records...)
			data = append(data, []byte("\nendstream\nendobj\n")...)

			reader := invalidXRefReadAtOffset{
				data:      data,
				offset:    int64(supplementOffset),
				oversized: tc.oversized,
			}
			_, err := ParseXRefAt(reader, int64(len(data)), 0, XRefFileOptions{})
			if err == nil || !strings.Contains(err.Error(), "invalid PDF ReaderAt read count") {
				t.Fatalf("ParseXRefAt() error = %v, want invalid supplement ReaderAt count rejection", err)
			}
		})
	}
}

func TestParseXRefChainRejectsInvalidPrevReaderCounts(t *testing.T) {
	for _, tc := range []struct {
		name      string
		oversized bool
	}{
		{name: "negative count"},
		{name: "count exceeds buffer", oversized: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := []byte("%PDF-1.7\n")
			previousOffset := len(prefix)
			previous := "xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n"
			data := append(prefix, []byte(previous)...)

			currentOffset := len(data)
			current := fmt.Sprintf(
				"xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev %d >>\n",
				previousOffset,
			)
			data = append(data, []byte(current)...)

			reader := invalidXRefReadAtOffset{
				data:      data,
				offset:    int64(previousOffset),
				oversized: tc.oversized,
			}
			_, err := ParseXRefChain(reader, int64(len(data)), uint64(currentOffset), XRefFileOptions{})
			if err == nil || !strings.Contains(err.Error(), "invalid PDF ReaderAt read count") {
				t.Fatalf("ParseXRefChain() error = %v, want invalid previous-revision ReaderAt count rejection", err)
			}
		})
	}
}

func TestLocateStartXRef(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	xrefOffset := len(prefix)
	body := append(prefix, []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")...)
	body = append(body, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", xrefOffset))...)
	got, err := LocateStartXRef(bytes.NewReader(body), int64(len(body)), 1024)
	if err != nil {
		t.Fatal(err)
	}
	if got != uint64(xrefOffset) {
		t.Fatalf("startxref = %d, want %d", got, xrefOffset)
	}
}

func TestLocateStartXRefUnsignedOffsetSigns(t *testing.T) {
	for _, tc := range []struct {
		name            string
		offset          string
		want            uint64
		wantError       bool
		wantErrorDetail string
	}{
		{name: "explicit positive zero", offset: "+0", want: 0},
		{name: "explicit positive offset", offset: "+12", want: 12},
		{name: "leading zeroes", offset: "+00012", want: 12},
		{name: "bare positive sign", offset: "+", wantError: true},
		{name: "repeated positive signs", offset: "++12", wantError: true},
		{name: "mixed signs", offset: "+-1", wantError: true},
		{name: "negative offset", offset: "-1", wantError: true},
		{name: "fractional offset", offset: "+1.0", wantError: true},
		{name: "suffix after offset", offset: "+12x", wantError: true},
		{name: "uint64 maximum reaches file-range validation", offset: "+18446744073709551615", wantError: true, wantErrorDetail: "outside file size"},
		{name: "uint64 overflow", offset: "+18446744073709551616", wantError: true, wantErrorDetail: "invalid startxref offset"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := fmt.Sprintf("startxref\n%s\n%%%%EOF\n", tc.offset)
			got, err := LocateStartXRef(strings.NewReader(data), int64(len(data)), 1024)
			if tc.wantError {
				if err == nil {
					t.Fatalf("LocateStartXRef() accepted offset %q", tc.offset)
				}
				if tc.wantErrorDetail != "" && !strings.Contains(err.Error(), tc.wantErrorDetail) {
					t.Fatalf("LocateStartXRef() error = %v, want detail %q", err, tc.wantErrorDetail)
				}
				return
			}
			if err != nil {
				t.Fatalf("LocateStartXRef() error = %v", err)
			}
			if got != tc.want {
				t.Fatalf("LocateStartXRef() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestLocateStartXRefChecksTailWindowPrefix(t *testing.T) {
	for _, tc := range []struct {
		name      string
		data      string
		wantError bool
	}{
		{name: "non-whitespace before marker at window boundary", data: "xstartxref\n0\n%%EOF\n", wantError: true},
		{name: "non-whitespace before whitespace-prefixed marker inside window", data: "x  startxref\n0\n%%EOF\n", wantError: true},
		{name: "whitespace before window", data: " startxref\n0\n%%EOF\n"},
		{name: "marker at beginning of file", data: "startxref\n0\n%%EOF\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			maxTailBytes := int64(len(tc.data))
			if tc.name != "marker at beginning of file" {
				maxTailBytes--
			}
			_, err := LocateStartXRef(strings.NewReader(tc.data), int64(len(tc.data)), maxTailBytes)
			if tc.wantError && err == nil {
				t.Fatal("accepted startxref embedded after a non-whitespace byte outside the tail window")
			}
			if !tc.wantError && err != nil {
				t.Fatalf("LocateStartXRef() error = %v", err)
			}
		})
	}
}

func TestLocateStartXRefRejectsShortTailBoundaryRead(t *testing.T) {
	data := []byte(" startxref\n0\n%%EOF\n")
	_, err := LocateStartXRef(shortReadAt{data: data, offset: 0}, int64(len(data)), int64(len(data)-1))
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short boundary read error = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestLocateStartXRefRejectsEmbeddedAndMalformedKeywords(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
	}{
		{name: "embedded in token", data: "xstartxref\n0\n%%EOF\n"},
		{name: "missing separator", data: "startxref0\n%%EOF\n"},
		{name: "inside comment", data: "% startxref\n0\n%%EOF\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LocateStartXRef(strings.NewReader(tc.data), int64(len(tc.data)), 1024); err == nil {
				t.Fatalf("accepted malformed startxref marker in %q", tc.data)
			}
		})
	}
}

func TestLocateStartXRefRequiresImmediateEOFMarker(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
	}{
		{name: "EOF text inside comment", data: "startxref\n0\n% unrelated text %%EOF\n"},
		{name: "EOF text later in file", data: "startxref\n0\n% comment\nordinary data %%EOF\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LocateStartXRef(strings.NewReader(tc.data), int64(len(tc.data)), 1024); err == nil {
				t.Fatalf("accepted startxref without an immediate %%EOF marker: %q", tc.data)
			}
		})
	}
}

func TestLocateStartXRefRequiresEOFMarkerBoundary(t *testing.T) {
	for _, tc := range []struct {
		name      string
		data      string
		wantError bool
	}{
		{name: "exact marker at end", data: "startxref\n0\n%%EOF"},
		{name: "marker followed by newline", data: "startxref\n0\n%%EOF\n"},
		{name: "marker followed by PDF whitespace", data: "startxref\n0\n%%EOF "},
		{name: "marker followed by token text", data: "startxref\n0\n%%EOFjunk", wantError: true},
		{name: "marker followed by delimiter", data: "startxref\n0\n%%EOF%", wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LocateStartXRef(strings.NewReader(tc.data), int64(len(tc.data)), 1024)
			if tc.wantError && err == nil {
				t.Fatalf("accepted malformed %%EOF boundary in %q", tc.data)
			}
			if !tc.wantError && err != nil {
				t.Fatalf("LocateStartXRef() error = %v", err)
			}
		})
	}
}

func TestLocateStartXRefFallsBackWhenLaterEOFBoundaryIsMalformed(t *testing.T) {
	const expected = 12
	data := fmt.Sprintf("startxref\n%d\n%%%%EOF\nstartxref\n0\n%%%%EOFjunk", expected)
	got, err := LocateStartXRef(strings.NewReader(data), int64(len(data)), 1024)
	if err != nil {
		t.Fatalf("LocateStartXRef() error = %v", err)
	}
	if got != expected {
		t.Fatalf("startxref = %d, want earlier valid offset %d", got, expected)
	}
}

func TestLocateStartXRefSkipsTrailingCommentDecoy(t *testing.T) {
	const expected = 12
	data := fmt.Sprintf("%%PDF-1.7\nstartxref\n%d\n%%%%EOF\n%% trailing comment mentions startxref\n999\n%%%%EOF\n", expected)
	got, err := LocateStartXRef(strings.NewReader(data), int64(len(data)), 1024)
	if err != nil {
		t.Fatal(err)
	}
	if got != expected {
		t.Fatalf("startxref = %d, want %d", got, expected)
	}
}

func TestLocateStartXRefRejectsShortReaderAt(t *testing.T) {
	data := []byte("startxref\n0\n%%EOF\n")
	_, err := LocateStartXRef(bytes.NewReader(data), int64(len(data)+1), 1024)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short tail read error = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestParseXRefAtBoundsClassicXRefMetadataTokens(t *testing.T) {
	oversized := strings.Repeat("1", maxXRefTokenBytes+1)
	data := []byte("xref\n" + oversized + " 1\n")
	_, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{})
	if err == nil || !strings.Contains(err.Error(), "token exceeds limit") {
		t.Fatalf("ParseXRefAt() error = %v, want lexical token-limit rejection", err)
	}
}

func TestParseXRefAtRejectsShortReaderAt(t *testing.T) {
	data := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")
	_, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)+1), 0, XRefFileOptions{})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short xref read error = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestParseXRefAtAndPrevChain(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldOffset := len(prefix)
	old := "xref\n0 2\n0000000000 65535 f\n0000000017 00000 n\ntrailer\n<< /Size 2 /Root 1 0 R >>\n"
	data := append(prefix, []byte(old)...)
	newOffset := len(data)
	newer := fmt.Sprintf("xref\n1 1\n0000000029 00001 n\ntrailer\n<< /Size 2 /Prev %d >>\n", oldOffset)
	data = append(data, []byte(newer)...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", newOffset))...)
	reader := bytes.NewReader(data)
	start, err := LocateStartXRef(reader, int64(len(data)), 1024)
	if err != nil {
		t.Fatal(err)
	}
	if start != uint64(newOffset) {
		t.Fatalf("startxref = %d, want %d", start, newOffset)
	}
	got, err := ParseXRefFile(reader, int64(len(data)), XRefFileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if e := got.Entries[1]; e.Offset != 29 || e.Generation != 1 {
		t.Fatalf("new revision did not override old entry: %#v", e)
	}
	if e := got.Entries[0]; e.Kind != XRefFree {
		t.Fatalf("older free entry missing: %#v", e)
	}
	if _, ok := got.Trailer["Root"].(Reference); !ok {
		t.Fatalf("older Root key not inherited: %#v", got.Trailer["Root"])
	}
	if got.Offset != newOffset {
		t.Fatalf("merged offset = %d, want %d", got.Offset, newOffset)
	}
}

func TestParseXRefAtRejectsOffsetsBeforeSectionStart(t *testing.T) {
	t.Run("classic table", func(t *testing.T) {
		data := []byte(" \nxref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")
		_, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{})
		if err == nil || !strings.Contains(err.Error(), "does not point to the section start") {
			t.Fatalf("classic leading-whitespace offset error = %v", err)
		}
	})

	t.Run("xref stream", func(t *testing.T) {
		records := []byte{0, 0, 255, 255}
		stream := fmt.Sprintf(" \n1 0 obj\n<< /Type /XRef /Size 2 /W [1 1 2] /Index [0 1] /Length %d >>\nstream\n", len(records))
		data := append([]byte(stream), records...)
		data = append(data, []byte("\nendstream\nendobj\n")...)
		_, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{})
		if err == nil || !strings.Contains(err.Error(), "does not point to the section start") {
			t.Fatalf("XRef stream leading-whitespace offset error = %v", err)
		}
	})

	t.Run("hybrid supplement", func(t *testing.T) {
		classic := "xref\n0 1\n0000000000 65535 f\n"
		placeholder := fmt.Sprintf("trailer << /Size 11 /XRefStm %010d >>\n", 0)
		supplementOffset := len(classic) + len(placeholder)
		trailer := fmt.Sprintf("trailer << /Size 11 /XRefStm %010d >>\n", supplementOffset)
		data := []byte(classic + trailer)
		records := []byte{2, 0, 0, 0, 10, 0, 0}
		stream := fmt.Sprintf(" 3 0 obj\n<< /Type /XRef /Size 11 /W [1 4 2] /Index [2 1] /Length %d >>\nstream\n", len(records))
		data = append(data, []byte(stream)...)
		data = append(data, records...)
		data = append(data, []byte("\nendstream\nendobj\n")...)
		_, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{})
		if err == nil || !strings.Contains(err.Error(), "hybrid /XRefStm offset") {
			t.Fatalf("hybrid leading-whitespace offset error = %v", err)
		}
	})
}

func TestParseHybridXRefSharesEntryBudgetBeforeDecodingSupplement(t *testing.T) {
	classic := "xref\n0 1\n0000000000 65535 f\n"
	placeholderTrailer := "trailer << /Size 11 /XRefStm 0000000000 >>\n"
	supplementOffset := len(classic) + len(placeholderTrailer)
	trailer := fmt.Sprintf("trailer << /Size 11 /XRefStm %010d >>\n", supplementOffset)
	data := []byte(classic + trailer)

	// The classic section consumes one entry. The supplemental stream
	// declares two more, but only contains one record. The shared two-entry
	// budget must reject its /Index before the truncated payload is decoded.
	records := []byte{2, 0, 0, 0, 10, 0, 0}
	stream := fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 11 /W [1 4 2] /Index [2 2] /Length %d >>\nstream\n", len(records))
	data = append(data, []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	_, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{
		Table: XRefOptions{MaxEntries: 2},
	})
	if !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("ParseXRefAt() hybrid section budget error = %v, want ErrResourceLimit before stream data-length validation", err)
	}
}

func TestParseHybridXRefSharedEntryBudgetAllowsExactLimit(t *testing.T) {
	classic := "xref\n0 1\n0000000000 65535 f\n"
	placeholderTrailer := "trailer << /Size 11 /XRefStm 0000000000 >>\n"
	supplementOffset := len(classic) + len(placeholderTrailer)
	trailer := fmt.Sprintf("trailer << /Size 11 /XRefStm %010d >>\n", supplementOffset)
	data := []byte(classic + trailer)

	// One classic entry plus two supplemental entries exactly consumes the
	// three-entry budget. The second supplemental entry is the stream's own
	// required in-use entry.
	records := []byte{
		2, 0, 0, 0, 10, 0, 0,
		1, byte(supplementOffset >> 24), byte(supplementOffset >> 16), byte(supplementOffset >> 8), byte(supplementOffset), 0, 0,
	}
	stream := fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 11 /W [1 4 2] /Index [2 2] /Length %d >>\nstream\n", len(records))
	data = append(data, []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	got, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{
		Table: XRefOptions{MaxEntries: 3},
	})
	if err != nil {
		t.Fatalf("ParseXRefAt() rejected exact hybrid section budget: %v", err)
	}
	if len(got.Entries) != 3 {
		t.Fatalf("merged hybrid entry count = %d, want 3", len(got.Entries))
	}
}

func TestParseHybridXRefClassicTrailerOverridesSupplementTrailer(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	classicTable := "xref\n0 1\n0000000000 65535 f\n"
	placeholderTrailer := "trailer << /Size 11 /Root 2 0 R /Info 3 0 R /XRefStm 0000000000 >>\n"
	streamOffset := len(prefix) + len(classicTable) + len(placeholderTrailer)
	trailer := fmt.Sprintf("trailer << /Size 11 /Root 2 0 R /Info 3 0 R /XRefStm %010d >>\n", streamOffset)
	data := append(prefix, []byte(classicTable+trailer)...)

	// The supplemental stream supplies entries, not replacement trailer
	// values: the classic trailer remains authoritative for shared keys.
	records := []byte{
		1, 0, 0, 0, 9, 0, 0,
		1, byte(streamOffset >> 24), byte(streamOffset >> 16), byte(streamOffset >> 8), byte(streamOffset), 0, 0,
	}
	stream := fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 11 /W [1 4 2] /Index [2 2] /Root 8 0 R /Info 9 0 R /Length %d >>\nstream\n", len(records))
	data = append(data, []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	got, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), uint64(len(prefix)), XRefFileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if root, ok := got.Trailer["Root"].(Reference); !ok || root.ObjectNumber != 2 {
		t.Fatalf("effective hybrid /Root = %#v; want classic trailer reference 2 0 R", got.Trailer["Root"])
	}
	if info, ok := got.Trailer["Info"].(Reference); !ok || info.ObjectNumber != 3 {
		t.Fatalf("effective hybrid /Info = %#v; want classic trailer reference 3 0 R", got.Trailer["Info"])
	}
	if entry, ok := got.Entries[2]; !ok || entry.Kind != XRefInUse || entry.Offset != 9 {
		t.Fatalf("supplemental XRef entry 2 = %#v, present=%v", entry, ok)
	}
}

func TestParseHybridXRefChainFollowsClassicPrev(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldOffset := len(prefix)
	old := "xref\n0 3\n0000000000 65535 f\n0000000009 00000 n\n0000000020 00000 n\ntrailer << /Size 4 /Root 1 0 R >>\n"
	data := append(prefix, []byte(old)...)

	classicOffset := len(data)
	classicTable := "xref\n0 2\n0000000000 65535 f\n0000000009 00001 n\n"
	placeholderTrailer := fmt.Sprintf("trailer\n<< /Size 11 /Prev %010d /XRefStm %010d >>\n", oldOffset, 0)
	streamOffset := len(data) + len(classicTable) + len(placeholderTrailer)
	trailer := fmt.Sprintf("trailer\n<< /Size 11 /Prev %010d /XRefStm %010d >>\n", oldOffset, streamOffset)
	data = append(data, []byte(classicTable+trailer)...)

	// The hybrid supplement replaces object 2 from the older revision with
	// a compressed entry and includes the supplemental XRef stream object.
	records := []byte{2, 0, 0, 0, 10, 0, 0, 1, byte(streamOffset >> 24), byte(streamOffset >> 16), byte(streamOffset >> 8), byte(streamOffset), 0, 0}
	// A conflicting /Prev in the supplemental stream must not replace
	// the authoritative classic trailer link for this hybrid revision.
	stream := fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 11 /W [1 4 2] /Index [2 2] /Prev %d /Length %d >>\nstream\n", classicOffset, len(records))
	data = append(data, []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", classicOffset))...)

	got, err := ParseXRefFile(bytes.NewReader(data), int64(len(data)), XRefFileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if entry, ok := got.Entries[1]; !ok || entry.Kind != XRefInUse || entry.Generation != 1 {
		t.Fatalf("new classic entry = %#v, present=%v; want generation 1", entry, ok)
	}
	if entry, ok := got.Entries[2]; !ok || entry.Kind != XRefCompressed || entry.ObjectStream != 10 || entry.ObjectStreamIndex != 0 {
		t.Fatalf("hybrid compressed override = %#v, present=%v", entry, ok)
	}
	if root, ok := got.Trailer["Root"].(Reference); !ok || root.ObjectNumber != 1 {
		t.Fatalf("inherited /Root = %#v", got.Trailer["Root"])
	}
	if got.Offset != classicOffset {
		t.Fatalf("merged offset = %d, want newest classic xref offset %d", got.Offset, classicOffset)
	}
}

func TestParseHybridXRefChainEnforcesAggregateEntryBudget(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldOffset := len(prefix)
	oldRevision := "xref\n4 1\n0000000022 00000 n\ntrailer << /Size 5 /Root 4 0 R >>\n"
	data := append(prefix, []byte(oldRevision)...)

	classicOffset := len(data)
	classicTable := "xref\n0 2\n0000000000 65535 f\n0000000009 00001 n\n"
	placeholderTrailer := fmt.Sprintf("trailer\n<< /Size 11 /Prev %010d /XRefStm %010d >>\n", oldOffset, 0)
	streamOffset := len(data) + len(classicTable) + len(placeholderTrailer)
	trailer := fmt.Sprintf("trailer\n<< /Size 11 /Prev %010d /XRefStm %010d >>\n", oldOffset, streamOffset)
	data = append(data, []byte(classicTable+trailer)...)

	// The current hybrid revision contributes objects 0-3. Its /Prev
	// revision contributes only object 4, so the chain needs five unique
	// slots even though neither individual revision exceeds four entries.
	records := []byte{
		2, 0, 0, 0, 10, 0, 0,
		1, byte(streamOffset >> 24), byte(streamOffset >> 16), byte(streamOffset >> 8), byte(streamOffset), 0, 0,
	}
	streamObject := fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 11 /W [1 4 2] /Index [2 2] /Length %d >>\nstream\n", len(records))
	data = append(data, []byte(streamObject)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", classicOffset))...)

	t.Run("exact aggregate unique-entry limit", func(t *testing.T) {
		got, err := ParseXRefFile(bytes.NewReader(data), int64(len(data)), XRefFileOptions{
			MaxRevisions:    2,
			MaxTotalEntries: 5,
		})
		if err != nil {
			t.Fatalf("ParseXRefFile at exact aggregate budget: %v", err)
		}
		if len(got.Entries) != 5 {
			t.Fatalf("merged entry count = %d, want 5 unique object numbers", len(got.Entries))
		}
		if entry := got.Entries[2]; entry.Kind != XRefCompressed || entry.ObjectStream != 10 {
			t.Fatalf("hybrid compressed entry was not retained: %#v", entry)
		}
		if entry := got.Entries[4]; entry.Kind != XRefInUse || entry.Offset != 22 {
			t.Fatalf("older revision entry 4 was not inherited: %#v", entry)
		}
		if root, ok := got.Trailer["Root"].(Reference); !ok || root.ObjectNumber != 4 {
			t.Fatalf("inherited /Root = %#v", got.Trailer["Root"])
		}
	})

	t.Run("aggregate unique-entry limit exceeded", func(t *testing.T) {
		_, err := ParseXRefFile(bytes.NewReader(data), int64(len(data)), XRefFileOptions{
			MaxRevisions:    2,
			MaxTotalEntries: 4,
		})
		if !errors.Is(err, ErrResourceLimit) {
			t.Fatalf("aggregate entry budget error = %v, want ErrResourceLimit", err)
		}
	})
}

func TestParseXRefChainRejectsPrevCycle(t *testing.T) {
	table := "xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev 0 >>\n"
	data := []byte(table + "startxref\n0\n%%EOF\n")
	if _, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{}); err == nil {
		t.Fatal("expected /Prev cycle error")
	}
}

func TestParseXRefChainRejectsForwardPrevOffset(t *testing.T) {
	data := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev 1 >>\n")
	_, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{})
	if err == nil || !strings.Contains(err.Error(), "/Prev offset 1 must be earlier than current xref offset 0") {
		t.Fatalf("forward /Prev error = %v, want backward-offset validation", err)
	}
}

func TestLocateStartXRefRejectsMissingAndOutOfRange(t *testing.T) {
	for _, src := range []string{
		"%PDF-1.7\n%%EOF",
		"startxref\n9999\n%%EOF",
		"startxref\nabc\n%%EOF",
	} {
		if _, err := LocateStartXRef(strings.NewReader(src), int64(len(src)), 1024); err == nil {
			t.Errorf("expected startxref error for %q", src)
		}
	}
}

func TestParseXRefChainRejectsShrinkingSizeAcrossRevisions(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldOffset := len(prefix)
	old := "xref\n0 3\n0000000000 65535 f\n0000000017 00000 n\n0000000029 00000 n\ntrailer << /Size 3 >>\n"
	data := append(prefix, []byte(old)...)
	newOffset := len(data)
	newer := fmt.Sprintf("xref\n1 1\n0000000017 00000 n\ntrailer << /Size 2 /Prev %d >>\n", oldOffset)
	data = append(data, []byte(newer)...)
	_, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(newOffset), XRefFileOptions{})
	if err == nil || !strings.Contains(err.Error(), "older xref revision /Size 3 exceeds newer revision /Size 2") {
		t.Fatalf("shrinking revision /Size error = %v", err)
	}
}

func TestParseXRefChainAllowsNonDecreasingSizeAcrossRevisions(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldOffset := len(prefix)
	old := "xref\n0 2\n0000000000 65535 f\n0000000017 00000 n\ntrailer << /Size 2 >>\n"
	data := append(prefix, []byte(old)...)
	newOffset := len(data)
	newer := fmt.Sprintf("xref\n2 1\n0000000029 00000 n\ntrailer << /Size 3 /Prev %d >>\n", oldOffset)
	data = append(data, []byte(newer)...)
	if _, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(newOffset), XRefFileOptions{}); err != nil {
		t.Fatalf("non-decreasing revision /Size rejected: %v", err)
	}
}

func TestParseXRefChainEnforcesAggregateEntryBudget(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldOffset := len(prefix)
	old := "xref\n0 2\n0000000000 65535 f\n0000000017 00000 n\ntrailer << /Size 2 >>\n"
	data := append(prefix, []byte(old)...)
	newOffset := len(data)
	newer := fmt.Sprintf("xref\n2 1\n0000000029 00000 n\ntrailer << /Size 3 /Prev %d >>\n", oldOffset)
	data = append(data, []byte(newer)...)
	if _, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(newOffset), XRefFileOptions{MaxTotalEntries: 2}); !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("aggregate xref error = %v, want ErrResourceLimit", err)
	}
}

func TestParseHybridXRefAddsCompressedEntries(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	classicOffset := len(prefix)
	classicTable := "xref\n0 2\n0000000000 65535 f\n0000000009 00000 n\n"
	// Keep the placeholder and actual /XRefStm fields at the same width so
	// the computed stream offset remains stable.
	placeholderTrailer := fmt.Sprintf("trailer\n<< /Size 11 /Root 1 0 R /XRefStm %010d >>\n", 0)
	streamOffset := len(prefix) + len(classicTable) + len(placeholderTrailer)
	trailer := fmt.Sprintf("trailer\n<< /Size 11 /Root 1 0 R /XRefStm %010d >>\n", streamOffset)
	data := append(prefix, []byte(classicTable+trailer)...)
	// Two seven-byte records: object 2 is compressed in object stream 10;
	// object 3 is the xref stream object itself.
	records := []byte{2, 0, 0, 0, 10, 0, 0, 1, byte(streamOffset >> 24), byte(streamOffset >> 16), byte(streamOffset >> 8), byte(streamOffset), 0, 0}
	streamObject := fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 11 /W [1 4 2] /Index [2 2] /Length %d >>\nstream\n", len(records))
	data = append(data, []byte(streamObject)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", classicOffset))...)

	got, err := ParseXRefFile(bytes.NewReader(data), int64(len(data)), XRefFileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	compressed, ok := got.Entries[2]
	if !ok || compressed.Kind != XRefCompressed || compressed.ObjectStream != 10 || compressed.ObjectStreamIndex != 0 {
		t.Fatalf("hybrid compressed entry = %#v, present=%v", compressed, ok)
	}
	xrefStream, ok := got.Entries[3]
	if !ok || xrefStream.Kind != XRefInUse || xrefStream.Offset != uint64(streamOffset) {
		t.Fatalf("hybrid xref stream entry = %#v, present=%v", xrefStream, ok)
	}
	if _, ok := got.Trailer["Root"].(Reference); !ok {
		t.Fatalf("classic trailer Root missing: %#v", got.Trailer["Root"])
	}
}

func TestParseHybridXRefEnforcesCombinedUniqueEntryBudget(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	classicTable := "xref\n0 2\n0000000000 65535 f\n0000000009 00000 n\n"
	placeholderTrailer := fmt.Sprintf("trailer\n<< /Size 11 /XRefStm %010d >>\n", 0)
	streamOffset := len(prefix) + len(classicTable) + len(placeholderTrailer)
	trailer := fmt.Sprintf("trailer\n<< /Size 11 /XRefStm %010d >>\n", streamOffset)
	data := append(prefix, []byte(classicTable+trailer)...)

	// Object 1 overlaps the classic table and must not consume another slot;
	// objects 2 and 3 extend the combined namespace (3 is the XRef stream).
	records := []byte{
		2, 0, 0, 0, 10, 0, 0,
		2, 0, 0, 0, 10, 0, 1,
		1, byte(streamOffset >> 24), byte(streamOffset >> 16), byte(streamOffset >> 8), byte(streamOffset), 0, 0,
	}
	streamObject := fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 11 /W [1 4 2] /Index [1 3] /Length %d >>\nstream\n", len(records))
	data = append(data, []byte(streamObject)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	t.Run("exact combined unique-entry limit", func(t *testing.T) {
		got, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), uint64(len(prefix)), XRefFileOptions{
			Table: XRefOptions{MaxEntries: 4},
		})
		if err != nil {
			t.Fatalf("ParseXRefAt at exact combined budget: %v", err)
		}
		if len(got.Entries) != 4 {
			t.Fatalf("combined entry count = %d, want 4 unique object numbers", len(got.Entries))
		}
		if entry := got.Entries[1]; entry.Kind != XRefInUse || entry.Offset != 9 {
			t.Fatalf("classic entry 1 did not take precedence over supplement: %#v", entry)
		}
	})

	t.Run("combined unique-entry limit exceeded", func(t *testing.T) {
		_, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), uint64(len(prefix)), XRefFileOptions{
			Table: XRefOptions{MaxEntries: 3},
		})
		if !errors.Is(err, ErrResourceLimit) {
			t.Fatalf("combined entry budget error = %v, want ErrResourceLimit", err)
		}
	})
}

func TestParseHybridXRefRejectsShortSupplementRead(t *testing.T) {
	classic := "xref\n0 1\n0000000000 65535 f\ntrailer << /Size 2 /XRefStm %010d >>\n"
	placeholder := fmt.Sprintf(classic, 0)
	supplementOffset := len(placeholder)
	classicData := []byte(fmt.Sprintf(classic, supplementOffset))
	records := []byte{1, byte(supplementOffset >> 24), byte(supplementOffset >> 16), byte(supplementOffset >> 8), byte(supplementOffset), 0, 0}
	stream := fmt.Sprintf("1 0 obj\n<< /Type /XRef /Size 2 /Index [1 1] /W [1 4 2] /Length %d >>\nstream\n", len(records))
	data := append(append([]byte(nil), classicData...), []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	reader := shortReadAt{data: data, offset: int64(supplementOffset)}
	_, err := ParseXRefAt(reader, int64(len(data)), 0, XRefFileOptions{
		MaxSectionBytes: int64(len(classicData)),
	})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short hybrid supplement read error = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestParseHybridXRefRejectsInvalidOffset(t *testing.T) {
	data := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /XRefStm 999 >>\n")
	if _, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{}); err == nil {
		t.Fatal("expected invalid /XRefStm offset error")
	}
}

func TestParseHybridXRefRequiresDirectStreamSupplement(t *testing.T) {
	prefix := []byte("xref\n0 1\n0000000000 65535 f\n")
	placeholder := "trailer << /Size 1 /XRefStm 0000000000 >>\n"
	offset := len(prefix) + len(placeholder)
	trailer := fmt.Sprintf("trailer << /Size 1 /XRefStm %010d >>\n", offset)
	data := append(append([]byte(nil), prefix...), []byte(trailer)...)
	// A second classic table is invalid as an /XRefStm target. In particular,
	// it must not be followed as another recursive hybrid section.
	data = append(data, []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")...)
	if _, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{}); err == nil {
		t.Fatal("expected non-stream /XRefStm target to be rejected")
	}
}

func TestParseHybridXRefRejectsMismatchedSize(t *testing.T) {
	prefix := []byte("xref\n0 1\n0000000000 65535 f\n")
	placeholder := "trailer << /Size 1 /XRefStm 0000000000 >>\n"
	offset := len(prefix) + len(placeholder)
	trailer := fmt.Sprintf("trailer << /Size 1 /XRefStm %010d >>\n", offset)
	data := append(append([]byte(nil), prefix...), []byte(trailer)...)
	// The supplement declares a larger namespace and includes object 1,
	// which is outside the classic trailer's /Size 1 namespace.
	records := []byte{1, 0, 0, 0, 42, 0, 0}
	stream := fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 2 /W [1 4 2] /Index [1 1] /Length %d >>\nstream\n", len(records))
	data = append(data, []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	if _, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{}); err == nil {
		t.Fatal("expected hybrid /Size mismatch to be rejected")
	}
}

func TestParseHybridXRefAcceptsMatchingSize(t *testing.T) {
	prefix := []byte("xref\n0 1\n0000000000 65535 f\n")
	placeholder := "trailer << /Size 2 /XRefStm 0000000000 >>\n"
	offset := len(prefix) + len(placeholder)
	trailer := fmt.Sprintf("trailer << /Size 2 /XRefStm %010d >>\n", offset)
	data := append(append([]byte(nil), prefix...), []byte(trailer)...)
	records := []byte{1, byte(offset >> 24), byte(offset >> 16), byte(offset >> 8), byte(offset), 0, 0}
	stream := fmt.Sprintf("1 0 obj\n<< /Type /XRef /Size 2 /W [1 4 2] /Index [1 1] /Length %d >>\nstream\n", len(records))
	data = append(data, []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	got, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if entry, ok := got.Entries[1]; !ok || entry.Kind != XRefInUse || entry.Offset != uint64(offset) {
		t.Fatalf("supplement entry = %#v, present=%v", entry, ok)
	}
	if _, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{
		Table: XRefOptions{MaxEntries: 1},
	}); !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("combined classic and supplemental entries error = %v, want ErrResourceLimit", err)
	}
}

func TestParseXRefChainEnforcesRevisionAndAggregateEntryBudgets(t *testing.T) {
	oldRevision := "xref\n1 1\n0000000000 00000 f\ntrailer << /Size 2 >>\n"
	oldOffset := 0
	newRevision := fmt.Sprintf("xref\n0 1\n0000000001 65535 f\ntrailer << /Size 2 /Prev %d >>\n", oldOffset)
	data := []byte(oldRevision + newRevision)
	newestOffset := uint64(len(oldRevision))

	t.Run("exact revision limit and unique-entry budget", func(t *testing.T) {
		got, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), newestOffset, XRefFileOptions{
			MaxRevisions:    2,
			MaxTotalEntries: 2,
		})
		if err != nil {
			t.Fatalf("ParseXRefChain at exact limits: %v", err)
		}
		if len(got.Entries) != 2 {
			t.Fatalf("merged entry count = %d, want 2", len(got.Entries))
		}
	})

	t.Run("revision limit", func(t *testing.T) {
		_, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), newestOffset, XRefFileOptions{
			MaxRevisions:    1,
			MaxTotalEntries: 2,
		})
		if !errors.Is(err, ErrResourceLimit) {
			t.Fatalf("revision-limit error = %v, want ErrResourceLimit", err)
		}
	})

	t.Run("aggregate unique-entry limit", func(t *testing.T) {
		_, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), newestOffset, XRefFileOptions{
			MaxRevisions:    2,
			MaxTotalEntries: 1,
		})
		if !errors.Is(err, ErrResourceLimit) {
			t.Fatalf("aggregate-entry-limit error = %v, want ErrResourceLimit", err)
		}
	})
}

func TestParseXRefChainAppliesRemainingRevisionBudgetBeforeReadingEntries(t *testing.T) {
	// The newest revision consumes one entry from a two-entry cumulative
	// budget. The older revision declares two entries but contains only one
	// record; the remaining one-entry budget must reject the declaration
	// before the parser attempts to read the missing second record.
	oldRevision := "xref\n0 2\n0000000000 65535 f\n"
	newestOffset := len(oldRevision)
	newRevision := "xref\n0 1\n0000000000 65535 f\ntrailer << /Size 2 /Prev 0 >>\n"
	data := []byte(oldRevision + newRevision)

	_, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(newestOffset), XRefFileOptions{
		MaxRevisions:            2,
		MaxTotalEntries:         2,
		MaxTotalRevisionEntries: 2,
	})
	if !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("ParseXRefChain() error = %v, want cumulative revision budget rejection before truncated-entry error", err)
	}
}

func TestParseXRefChainAppliesRemainingRevisionBudgetToXRefStream(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldOffset := len(prefix)
	oldRevision := []byte("xref\n0 2\n0000000000 65535 f\n0000000000 00000 n\ntrailer << /Size 2 >>\n")
	data := append(append([]byte(nil), prefix...), oldRevision...)

	newestOffset := len(data)
	records := []byte{
		0, 0, 0, 0, 0, 0xff, 0xff,
		1, byte(newestOffset >> 24), byte(newestOffset >> 16),
		byte(newestOffset >> 8), byte(newestOffset), 0, 0,
	}
	stream := fmt.Sprintf(
		"1 0 obj\n<< /Type /XRef /Size 2 /W [1 4 2] /Index [0 2] /Prev %d /Length %d >>\nstream\n",
		oldOffset,
		len(records),
	)
	data = append(data, []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	t.Run("remaining budget rejects older classic section", func(t *testing.T) {
		_, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(newestOffset), XRefFileOptions{
			MaxRevisions:            2,
			MaxTotalEntries:         2,
			MaxTotalRevisionEntries: 3,
		})
		if !errors.Is(err, ErrResourceLimit) {
			t.Fatalf("ParseXRefChain() error = %v, want cumulative revision budget rejection", err)
		}
	})

	t.Run("exact cumulative budget accepts overridden entries", func(t *testing.T) {
		got, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(newestOffset), XRefFileOptions{
			MaxRevisions:            2,
			MaxTotalEntries:         2,
			MaxTotalRevisionEntries: 4,
		})
		if err != nil {
			t.Fatalf("ParseXRefChain() at exact cumulative budget: %v", err)
		}
		if len(got.Entries) != 2 {
			t.Fatalf("merged entry count = %d, want 2 unique object numbers", len(got.Entries))
		}
	})
}

func TestParseXRefChainDoesNotDoubleCountOverriddenEntries(t *testing.T) {
	oldRevision := "xref\n0 2\n0000000000 65535 f\n0000000000 00000 n\ntrailer << /Size 2 >>\n"
	newRevision := fmt.Sprintf("xref\n1 1\n0000000001 00001 n\ntrailer << /Size 2 /Prev %d >>\n", 0)
	data := []byte(oldRevision + newRevision)
	newestOffset := uint64(len(oldRevision))

	got, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), newestOffset, XRefFileOptions{
		MaxRevisions:            2,
		MaxTotalEntries:         2,
		MaxTotalRevisionEntries: 3,
	})
	if err != nil {
		t.Fatalf("ParseXRefChain rejected overridden entry within unique-entry budget: %v", err)
	}
	if len(got.Entries) != 2 {
		t.Fatalf("merged entry count = %d, want 2 unique object numbers", len(got.Entries))
	}
	if entry := got.Entries[1]; entry.Offset != 1 || entry.Generation != 1 || entry.Kind != XRefInUse {
		t.Fatalf("newer revision did not override duplicate object 1: %#v", entry)
	}

	_, err = ParseXRefChain(bytes.NewReader(data), int64(len(data)), newestOffset, XRefFileOptions{
		MaxRevisions:            2,
		MaxTotalEntries:         2,
		MaxTotalRevisionEntries: 2,
	})
	if !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("ParseXRefChain() below the revision-entry work budget = %v, want ErrResourceLimit", err)
	}
}

func TestParseXRefChainAppliesAggregateBudgetBeforeReadingSectionEntries(t *testing.T) {
	// The declared subsection has two entries but the input only contains one.
	// A one-entry aggregate budget must reject the declaration before the
	// parser attempts to read the missing second record.
	data := []byte("xref\n0 2\n0000000000 65535 f\n")
	_, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{
		Table:           XRefOptions{MaxEntries: 100},
		MaxTotalEntries: 1,
	})
	if !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("xref chain error = %v, want ErrResourceLimit before truncated-entry error", err)
	}
}

func TestParseHybridXRefClassicFreeEntryTombstonesSupplement(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	classicOffset := len(prefix)
	classicTable := "xref\n0 3\n0000000000 65535 f\n0000000009 00000 n\n0000000000 00001 f\n"
	placeholderTrailer := fmt.Sprintf("trailer\n<< /Size 11 /XRefStm %010d >>\n", 0)
	streamOffset := len(prefix) + len(classicTable) + len(placeholderTrailer)
	trailer := fmt.Sprintf("trailer\n<< /Size 11 /XRefStm %010d >>\n", streamOffset)
	data := append(prefix, []byte(classicTable+trailer)...)

	// The classic table marks object 2 free in this revision, while the
	// supplement gives it a conflicting compressed-object entry. The
	// same-revision classic tombstone must remain authoritative.
	records := []byte{2, 0, 0, 0, 10, 0, 0, 1, byte(streamOffset >> 24), byte(streamOffset >> 16), byte(streamOffset >> 8), byte(streamOffset), 0, 0}
	streamObject := fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 11 /W [1 4 2] /Index [2 2] /Length %d >>\nstream\n", len(records))
	data = append(data, []byte(streamObject)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", classicOffset))...)

	got, err := ParseXRefFile(bytes.NewReader(data), int64(len(data)), XRefFileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := got.Entries[2]
	if !ok || entry.Kind != XRefFree || entry.Generation != 1 {
		t.Fatalf("hybrid tombstone = %#v, present=%v; want classic free entry generation 1", entry, ok)
	}
}

func TestParseHybridXRefClassicEntryTakesPrecedenceOverSupplement(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	classicOffset := len(prefix)
	classicTable := "xref\n0 3\n0000000000 65535 f\n0000000009 00000 n\n0000000042 00000 n\n"
	placeholderTrailer := fmt.Sprintf("trailer\n<< /Size 11 /XRefStm %010d >>\n", 0)
	streamOffset := len(prefix) + len(classicTable) + len(placeholderTrailer)
	trailer := fmt.Sprintf("trailer\n<< /Size 11 /XRefStm %010d >>\n", streamOffset)
	data := append(prefix, []byte(classicTable+trailer)...)

	// The supplement deliberately gives object 2 a conflicting type-2
	// entry. The classic table's in-use entry must remain authoritative.
	records := []byte{2, 0, 0, 0, 10, 0, 0, 1, byte(streamOffset >> 24), byte(streamOffset >> 16), byte(streamOffset >> 8), byte(streamOffset), 0, 0}
	streamObject := fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 11 /W [1 4 2] /Index [2 2] /Length %d >>\nstream\n", len(records))
	data = append(data, []byte(streamObject)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", classicOffset))...)

	got, err := ParseXRefFile(bytes.NewReader(data), int64(len(data)), XRefFileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := got.Entries[2]
	if !ok || entry.Kind != XRefInUse || entry.Offset != 42 || entry.Generation != 0 {
		t.Fatalf("hybrid duplicate entry = %#v, present=%v; want classic in-use entry at offset 42", entry, ok)
	}
}

func TestParseXRefTrailerOffsetsRejectUnsafeFloat64Integers(t *testing.T) {
	const unsafe = "9007199254740993" // rounds to 2^53 when parsed as float64

	t.Run("Prev", func(t *testing.T) {
		data := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev " + unsafe + " >>\n")
		if _, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{}); err == nil || !strings.Contains(err.Error(), "/Prev") {
			t.Fatalf("/Prev error = %v, want unsafe integer rejection", err)
		}
	})

	t.Run("XRefStm", func(t *testing.T) {
		data := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /XRefStm " + unsafe + " >>\n")
		if _, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{}); err == nil || !strings.Contains(err.Error(), "/XRefStm") {
			t.Fatalf("/XRefStm error = %v, want unsafe integer rejection", err)
		}
	})
}

func TestParseXRefTrailerOffsetRejectsFractionAndNegative(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value string
	}{
		{name: "fraction", value: "1.5"},
		{name: "negative", value: "-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev " + tc.value + " >>\n")
			if _, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{}); err == nil || !strings.Contains(err.Error(), "/Prev") {
				t.Fatalf("/Prev error = %v, want invalid trailer offset rejection", err)
			}
			data = []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /XRefStm " + tc.value + " >>\n")
			if _, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{}); err == nil || !strings.Contains(err.Error(), "/XRefStm") {
				t.Fatalf("/XRefStm error = %v, want invalid trailer offset rejection", err)
			}
		})
	}
}

func TestParseXRefChainNewerFreeEntryAndTrailerOverrideOlderRevision(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldOffset := len(prefix)
	old := "xref\n0 2\n0000000000 65535 f\n0000000017 00000 n\ntrailer << /Size 6 /Root 1 0 R /Info 3 0 R /Encrypt 4 0 R /ID [(old-a) (old-b)] >>\n"
	data := append(prefix, []byte(old)...)
	newOffset := len(data)
	newer := fmt.Sprintf("xref\n1 1\n0000000000 00001 f\ntrailer << /Size 6 /Root 2 0 R /Info 5 0 R /ID [(new-a) (new-b)] /Prev %d >>\n", oldOffset)
	data = append(data, []byte(newer)...)

	got, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(newOffset), XRefFileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := got.Entries[1]
	if !ok || entry.Kind != XRefFree || entry.Generation != 1 {
		t.Fatalf("newer free entry = %#v, present=%v; want free generation 1 tombstone", entry, ok)
	}
	root, ok := got.Trailer["Root"].(Reference)
	if !ok || root.ObjectNumber != 2 || root.Generation != 0 {
		t.Fatalf("effective /Root = %#v; want newest revision reference 2 0 R", got.Trailer["Root"])
	}
	if info, ok := got.Trailer["Info"].(Reference); !ok || info.ObjectNumber != 5 {
		t.Fatalf("effective /Info = %#v; want newest revision reference 5 0 R", got.Trailer["Info"])
	}
	if encrypt, ok := got.Trailer["Encrypt"].(Reference); !ok || encrypt.ObjectNumber != 4 {
		t.Fatalf("inherited /Encrypt = %#v; want older revision reference 4 0 R", got.Trailer["Encrypt"])
	}
	ids, ok := got.Trailer["ID"].(Array)
	if !ok || len(ids) != 2 || string(ids[0].(String)) != "new-a" || string(ids[1].(String)) != "new-b" {
		t.Fatalf("effective /ID = %#v; want newest revision identifier pair", got.Trailer["ID"])
	}
}

func TestParseXRefChainRejectsShrinkingSizeFromXRefStream(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldOffset := len(prefix)
	old := "xref\n0 2\n0000000000 65535 f\n0000000017 00000 n\ntrailer << /Size 4 >>\n"
	data := append(prefix, []byte(old)...)
	streamOffset := len(data)
	// The newest stream advertises /Size 3, while the older classic
	// revision advertises /Size 4. Its two entries cover objects 1 and 2.
	records := []byte{1, 0, 0, 0, 17, 0, 0, 1, byte(streamOffset >> 24), byte(streamOffset >> 16), byte(streamOffset >> 8), byte(streamOffset), 0, 0}
	stream := fmt.Sprintf("2 0 obj\n<< /Type /XRef /Size 3 /W [1 4 2] /Index [1 2] /Prev %d /Length %d >>\nstream\n", oldOffset, len(records))
	data = append(data, []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	_, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(streamOffset), XRefFileOptions{})
	if err == nil || !strings.Contains(err.Error(), "older xref revision /Size 4 exceeds newer revision /Size 3") {
		t.Fatalf("XRef stream revision /Size error = %v", err)
	}
}

func TestParseXRefChainRejectsSizeGrowthAfterIntermediateShrink(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldOffset := len(prefix)
	old := "xref\n0 1\n0000000000 65535 f\ntrailer << /Size 80 >>\n"
	data := append(prefix, []byte(old)...)

	middleOffset := len(data)
	middle := fmt.Sprintf("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 50 /Prev %d >>\n", oldOffset)
	data = append(data, []byte(middle)...)

	newestOffset := len(data)
	newest := fmt.Sprintf("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 100 /Prev %d >>\n", middleOffset)
	data = append(data, []byte(newest)...)

	_, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(newestOffset), XRefFileOptions{})
	if err == nil || !strings.Contains(err.Error(), "older xref revision /Size 80 exceeds newer revision /Size 50") {
		t.Fatalf("non-monotonic adjacent revision /Size error = %v", err)
	}
}

func TestParseXRefChainFollowsPrevFromXRefStream(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldOffset := len(prefix)
	old := "xref\n0 2\n0000000000 65535 f\n0000000017 00000 n\ntrailer << /Size 4 /Root 1 0 R >>\n"
	data := append(prefix, []byte(old)...)
	streamOffset := len(data)

	// The newest revision is an XRef stream. Its /Prev points to the classic
	// revision, and its /Index contributes object 2 plus the stream object 3.
	records := []byte{1, 0, 0, 0, 42, 0, 0, 1, byte(streamOffset >> 24), byte(streamOffset >> 16), byte(streamOffset >> 8), byte(streamOffset), 0, 0}
	stream := fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 4 /W [1 4 2] /Index [2 2] /Prev %d /Length %d >>\nstream\n", oldOffset, len(records))
	data = append(data, []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	got, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(streamOffset), XRefFileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if entry, ok := got.Entries[1]; !ok || entry.Kind != XRefInUse || entry.Offset != 17 {
		t.Fatalf("inherited classic entry = %#v, present=%v", entry, ok)
	}
	if entry, ok := got.Entries[2]; !ok || entry.Kind != XRefInUse || entry.Offset != 42 {
		t.Fatalf("new XRef stream entry = %#v, present=%v", entry, ok)
	}
	if root, ok := got.Trailer["Root"].(Reference); !ok || root.ObjectNumber != 1 {
		t.Fatalf("inherited /Root = %#v", got.Trailer["Root"])
	}
	if got.Offset != streamOffset {
		t.Fatalf("merged xref offset = %d, want newest stream offset %d", got.Offset, streamOffset)
	}
}

func TestClassicXRefRequiresReservedObjectZero(t *testing.T) {
	for _, tc := range []struct {
		name  string
		entry string
	}{
		{name: "in-use", entry: "0000000000 00000 n"},
		{name: "free generation below maximum", entry: "0000000000 00000 f"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte("xref\n0 1\n" + tc.entry + "\ntrailer << /Size 1 >>\n")
			if _, err := ParseXRefTable(data, XRefOptions{}); err == nil || !strings.Contains(err.Error(), "object 0") {
				t.Fatalf("object zero validation error = %v, want reserved-object rejection", err)
			}
		})
	}
}

func TestXRefStreamRequiresReservedObjectZero(t *testing.T) {
	for _, tc := range []struct {
		name   string
		record []byte
	}{
		{name: "in-use", record: []byte{1, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0}},
		{name: "free generation below maximum", record: []byte{0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := fmt.Sprintf("1 0 obj\n<< /Type /XRef /Size 2 /Index [0 2] /W [1 4 2] /Length %d >>\nstream\n", len(tc.record))
			data := append([]byte(stream), tc.record...)
			data = append(data, []byte("\nendstream\nendobj\n")...)
			if _, err := ParseXRefStream(data, XRefOptions{}); err == nil || !strings.Contains(err.Error(), "object 0") {
				t.Fatalf("object zero validation error = %v, want reserved-object rejection", err)
			}
		})
	}
}

func TestValidateXRefFreeList(t *testing.T) {
	valid := map[uint32]XRefEntry{
		0: {Kind: XRefFree, Offset: 1, Generation: ^uint16(0)},
		1: {Kind: XRefFree, Offset: 2, Generation: 0},
		2: {Kind: XRefFree, Offset: 0, Generation: 7},
		3: {Kind: XRefFree, Offset: 0, Generation: 4}, // Unlinked tombstone from a newer revision.
	}
	if err := validateXRefFreeList(valid); err != nil {
		t.Fatalf("valid free-list chain rejected: %v", err)
	}

	cases := []struct {
		name    string
		entries map[uint32]XRefEntry
		want    string
	}{
		{name: "missing target", entries: map[uint32]XRefEntry{0: {Kind: XRefFree, Offset: 4, Generation: ^uint16(0)}}, want: "has no cross-reference entry"},
		{name: "missing head", entries: map[uint32]XRefEntry{1: {Kind: XRefFree}}, want: "head object 0 is missing"},
		{name: "in-use target", entries: map[uint32]XRefEntry{0: {Kind: XRefFree, Offset: 4, Generation: ^uint16(0)}, 4: {Kind: XRefInUse}}, want: "non-free entry"},
		{name: "cycle", entries: map[uint32]XRefEntry{0: {Kind: XRefFree, Offset: 4, Generation: ^uint16(0)}, 4: {Kind: XRefFree, Offset: 5}, 5: {Kind: XRefFree, Offset: 4}}, want: "cycle"},
		{name: "out of range", entries: map[uint32]XRefEntry{0: {Kind: XRefFree, Offset: uint64(^uint32(0)) + 1, Generation: ^uint16(0)}}, want: "exceeds object-number range"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateXRefFreeList(tc.entries); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("free-list validation error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestParseXRefChainRequiresReservedObjectZero(t *testing.T) {
	data := []byte("xref\n1 1\n0000000000 00000 n\ntrailer << /Size 2 >>\n")
	_, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{})
	if err == nil || !strings.Contains(err.Error(), "object 0") {
		t.Fatalf("xref chain error = %v, want missing reserved object 0 rejection", err)
	}
}

func TestParseXRefAtRejectsObjectOffsetsOutsideFile(t *testing.T) {
	t.Run("classic table", func(t *testing.T) {
		data := []byte("xref\n0 2\n0000000000 65535 f\n9999999999 00000 n\ntrailer << /Size 2 >>\n")
		_, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{})
		if err == nil || !strings.Contains(err.Error(), "xref object 1 offset 9999999999") {
			t.Fatalf("classic xref error = %v, want out-of-file object offset", err)
		}
	})

	t.Run("xref stream", func(t *testing.T) {
		record := []byte{1, 0x3b, 0x9a, 0xca, 0xff, 0, 0}
		stream := fmt.Sprintf("1 0 obj\n<< /Type /XRef /Size 2 /Index [1 1] /W [1 4 2] /Length %d >>\nstream\n", len(record))
		data := append([]byte(stream), record...)
		data = append(data, []byte("\nendstream\nendobj\n")...)
		_, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{})
		if err == nil || !strings.Contains(err.Error(), "xref object 1 offset") {
			t.Fatalf("xref stream error = %v, want out-of-file object offset", err)
		}
	})
}

func TestParseXRefChainPreservesIntermediateFreeTombstone(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldOffset := len(prefix)
	old := "xref\n0 2\n0000000000 65535 f\n0000000009 00000 n\ntrailer << /Size 3 >>\n"
	data := append(prefix, []byte(old)...)

	middleOffset := len(data)
	middle := fmt.Sprintf("xref\n1 1\n0000000000 00001 f\ntrailer << /Size 3 /Prev %d >>\n", oldOffset)
	data = append(data, []byte(middle)...)

	newestOffset := len(data)
	// The newest revision does not mention object 1. Its unrelated object 2
	// entry must not cause traversal to skip the middle revision's tombstone.
	newest := fmt.Sprintf("xref\n2 1\n0000000009 00000 n\ntrailer << /Size 3 /Prev %d >>\n", middleOffset)
	data = append(data, []byte(newest)...)

	got, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(newestOffset), XRefFileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := got.Entries[1]
	if !ok || entry.Kind != XRefFree || entry.Generation != 1 {
		t.Fatalf("object 1 after three revisions = %#v, present=%v; want intermediate free tombstone", entry, ok)
	}
	if entry, ok := got.Entries[2]; !ok || entry.Kind != XRefInUse || entry.Offset != 9 {
		t.Fatalf("newest object 2 entry = %#v, present=%v", entry, ok)
	}
	if got.Offset != newestOffset {
		t.Fatalf("merged xref offset = %d, want newest offset %d", got.Offset, newestOffset)
	}
}

func TestParseHybridXRefSupplementOverridesOlderFreeTombstone(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldOffset := len(prefix)
	old := "xref\n0 3\n0000000000 65535 f\n0000000009 00000 n\n0000000020 00000 n\ntrailer << /Size 4 >>\n"
	data := append(prefix, []byte(old)...)

	middleOffset := len(data)
	middle := fmt.Sprintf("xref\n2 1\n0000000000 00001 f\ntrailer << /Size 4 /Prev %d >>\n", oldOffset)
	data = append(data, []byte(middle)...)

	newestOffset := len(data)
	classicTable := "xref\n0 1\n0000000000 65535 f\n"
	placeholderTrailer := fmt.Sprintf("trailer\n<< /Size 11 /Prev %010d /XRefStm %010d >>\n", middleOffset, 0)
	streamOffset := newestOffset + len(classicTable) + len(placeholderTrailer)
	trailer := fmt.Sprintf("trailer\n<< /Size 11 /Prev %010d /XRefStm %010d >>\n", middleOffset, streamOffset)
	data = append(data, []byte(classicTable+trailer)...)

	// The middle revision frees object 2. The newest classic table omits it,
	// so its same-revision supplement must be consulted before the older
	// tombstone and may define object 2 as compressed.
	records := []byte{2, 0, 0, 0, 10, 0, 0, 1, byte(streamOffset >> 24), byte(streamOffset >> 16), byte(streamOffset >> 8), byte(streamOffset), 0, 0}
	streamObject := fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 11 /W [1 4 2] /Index [2 2] /Length %d >>\nstream\n", len(records))
	data = append(data, []byte(streamObject)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", newestOffset))...)

	got, err := ParseXRefFile(bytes.NewReader(data), int64(len(data)), XRefFileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := got.Entries[2]
	if !ok || entry.Kind != XRefCompressed || entry.ObjectStream != 10 || entry.ObjectStreamIndex != 0 {
		t.Fatalf("object 2 after hybrid revision = %#v, present=%v; want newest compressed supplement entry", entry, ok)
	}
	if got.Offset != newestOffset {
		t.Fatalf("merged xref offset = %d, want newest classic offset %d", got.Offset, newestOffset)
	}
}

func TestParseHybridXRefRejectsSupplementOffsetOutsideFile(t *testing.T) {
	classic := "xref\n0 1\n0000000000 65535 f\n"
	placeholder := "trailer << /Size 3 /XRefStm 0000000000 >>\n"
	streamOffset := len(classic) + len(placeholder)
	trailer := fmt.Sprintf("trailer << /Size 3 /XRefStm %010d >>\n", streamOffset)
	data := append([]byte(classic), []byte(trailer)...)

	// Object 1 is supplied only by the hybrid stream. Its type-1 offset is
	// deliberately beyond EOF and must be checked after supplement merging.
	records := []byte{1, 0xff, 0xff, 0xff, 0x00, 0, 0, 1, byte(streamOffset >> 24), byte(streamOffset >> 16), byte(streamOffset >> 8), byte(streamOffset), 0, 0}
	stream := fmt.Sprintf("2 0 obj\n<< /Type /XRef /Size 3 /Index [1 2] /W [1 4 2] /Length %d >>\nstream\n", len(records))
	data = append(data, []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	_, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{})
	if err == nil || !strings.Contains(err.Error(), "outside file size") {
		t.Fatalf("hybrid supplemental active offset error = %v, want out-of-file offset rejection", err)
	}
}

func TestLocateStartXRefChecksEntireLinePrefixOutsideTailWindow(t *testing.T) {
	data := []byte("x startxref\n0\n%%EOF\n")
	// Begin the bounded tail exactly at "startxref". The immediately
	// preceding byte is whitespace, but the earlier "x" makes the keyword
	// an embedded token rather than a line-level keyword.
	maxTailBytes := int64(len(data) - len("x "))
	if _, err := LocateStartXRef(bytes.NewReader(data), int64(len(data)), maxTailBytes); err == nil {
		t.Fatal("accepted startxref after whitespace when the rest of its line prefix contains a non-whitespace byte")
	}
}

func TestLocateStartXRefScansLongTailWindowLinePrefixInChunks(t *testing.T) {
	data := []byte(strings.Repeat(" ", 20000) + "startxref\n0\n%%EOF\n")
	// The tail starts several KiB into the whitespace-only line prefix. The
	// backward validation must cross multiple fixed-size chunks to reach EOF.
	maxTailBytes := int64(len(data) - 5000)
	if _, err := LocateStartXRef(bytes.NewReader(data), int64(len(data)), maxTailBytes); err != nil {
		t.Fatalf("LocateStartXRef() rejected a long whitespace-only line prefix: %v", err)
	}
}

func TestLocateStartXRefBoundsLongLinePrefixScan(t *testing.T) {
	data := []byte("x" + strings.Repeat(" ", 20000) + "startxref\n0\n%%EOF\n")
	// The non-whitespace byte is farther back than the permitted prefix scan.
	// The locator must reject the candidate rather than scan without a bound.
	maxTailBytes := int64(10000)
	if _, err := LocateStartXRef(bytes.NewReader(data), int64(len(data)), maxTailBytes); err == nil {
		t.Fatal("accepted a candidate whose complete line prefix exceeds the bounded backward scan")
	}
}

func TestParseXRefChainRequiresSizeInEveryRevision(t *testing.T) {
	for _, tc := range []struct {
		name         string
		olderHasSize bool
		newerHasSize bool
		wantRevision string
	}{
		{name: "newest revision missing Size", olderHasSize: true, newerHasSize: false, wantRevision: "newest"},
		{name: "older revision missing Size", olderHasSize: false, newerHasSize: true, wantRevision: "older"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := []byte("%PDF-1.7\n")
			oldOffset := len(prefix)
			oldTrailer := "trailer <<"
			if tc.olderHasSize {
				oldTrailer += " /Size 1"
			}
			oldTrailer += " >>\n"
			old := "xref\n0 1\n0000000000 65535 f\n" + oldTrailer
			data := append(prefix, []byte(old)...)

			newOffset := len(data)
			newTrailer := "trailer <<"
			if tc.newerHasSize {
				newTrailer += " /Size 1"
			}
			newTrailer += fmt.Sprintf(" /Prev %d >>\n", oldOffset)
			newer := "xref\n0 1\n0000000000 65535 f\n" + newTrailer
			data = append(data, []byte(newer)...)

			_, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(newOffset), XRefFileOptions{})
			if err == nil || !strings.Contains(err.Error(), "missing required trailer /Size") {
				t.Fatalf("%s revision /Size error = %v, want missing /Size rejection", tc.wantRevision, err)
			}
		})
	}
}

// sparseXRefReaderAt models a sparse file: regions without stored bytes read
// back as zero-filled holes while the requested window is fully satisfied.
type sparseXRefReaderAt map[int64][]byte

func (r sparseXRefReaderAt) ReadAt(p []byte, off int64) (int, error) {
	for i := range p {
		p[i] = 0
	}
	for start, data := range r {
		if start >= off+int64(len(p)) || start+int64(len(data)) <= off {
			continue
		}
		from := int64(0)
		if off > start {
			from = off - start
		}
		to := int64(len(data))
		if off+int64(len(p))-start < to {
			to = off + int64(len(p)) - start
		}
		copy(p[start+from-off:], data[from:to])
	}
	return len(p), nil
}

func TestParseXRefChainPreservesPrevOffsetAboveFloat64Precision(t *testing.T) {
	const previousOffset uint64 = 9007199254740993
	previous := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")
	newestOffset := previousOffset + uint64(len(previous))
	newest := []byte(fmt.Sprintf("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev %d >>\n", previousOffset))
	size := int64(newestOffset) + int64(len(newest))
	reader := sparseXRefReaderAt{
		int64(previousOffset): previous,
		int64(newestOffset):   newest,
	}
	got, err := ParseXRefChain(reader, size, newestOffset, XRefFileOptions{})
	if err != nil {
		t.Fatalf("ParseXRefChain with exact /Prev offset: %v", err)
	}
	if _, ok := got.Entries[0]; !ok {
		t.Fatal("previous revision entry was not loaded")
	}
	prevToken, ok := got.TrailerIntegerTokens["Prev"]
	if !ok || string(prevToken.Raw) != fmt.Sprint(previousOffset) {
		t.Fatalf("merged /Prev token = %q, present=%v; want exact newest token %d", prevToken.Raw, ok, previousOffset)
	}
	sizeToken, ok := got.TrailerIntegerTokens["Size"]
	if !ok || string(sizeToken.Raw) != "1" {
		t.Fatalf("merged /Size token = %q, present=%v; want newest token 1", sizeToken.Raw, ok)
	}
}

func TestParseHybridXRefPreservesXRefStmOffsetAboveFloat64Precision(t *testing.T) {
	const supplementOffset uint64 = 9007199254740993
	classic := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 4 /XRefStm +9007199254740993 >>\n")
	records := []byte{
		1, 0, 0, 0, 0, 0, 0, 0, 42, 0, 0,
		1, 0, 32, 0, 0, 0, 0, 0, 1, 0, 0,
	}
	// The eight-byte offset field preserves the exact sparse-file offset,
	// which is deliberately larger than the exact-integer range of float64.
	supplement := []byte(fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 4 /W [1 8 2] /Index [1 1 3 1] /Length %d >>\nstream\n", len(records)))
	supplement = append(supplement, records...)
	supplement = append(supplement, []byte("\nendstream\nendobj")...)
	size := int64(supplementOffset) + int64(len(supplement))
	reader := sparseXRefReaderAt{
		0:                       classic,
		int64(supplementOffset): supplement,
	}
	got, err := ParseXRefAt(reader, size, 0, XRefFileOptions{})
	if err != nil {
		t.Fatalf("ParseXRefAt with exact /XRefStm offset: %v", err)
	}
	if entry, ok := got.Entries[1]; !ok || entry.Kind != XRefInUse || entry.Offset != 42 {
		t.Fatalf("supplement entry = %#v, present=%v", entry, ok)
	}
	if entry, ok := got.Entries[3]; !ok || entry.Kind != XRefInUse || entry.Offset != supplementOffset {
		t.Fatalf("supplement self-entry = %#v, present=%v; want exact offset %d", entry, ok, supplementOffset)
	}
}

func TestParseXRefChainAcceptsLeadingPlusOnPrevOffset(t *testing.T) {
	previous := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")
	newestOffset := uint64(len(previous))
	newest := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev +0 >>\n")
	data := append(append([]byte(nil), previous...), newest...)
	got, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), newestOffset, XRefFileOptions{})
	if err != nil {
		t.Fatalf("ParseXRefChain rejected positive signed /Prev: %v", err)
	}
	if _, ok := got.Entries[0]; !ok {
		t.Fatal("previous revision entry was not loaded")
	}
}

var errInjectedXRefRead = errors.New("injected xref reader failure")

type failingReadAt struct {
	data   []byte
	offset int64
	err    error
}

func (r failingReadAt) ReadAt(p []byte, off int64) (int, error) {
	if off == r.offset {
		return 0, r.err
	}
	return bytes.NewReader(r.data).ReadAt(p, off)
}

func TestLocateStartXRefPropagatesTailReadError(t *testing.T) {
	data := []byte("startxref\n0\n%%EOF\n")
	_, err := LocateStartXRef(failingReadAt{data: data, offset: 0, err: errInjectedXRefRead}, int64(len(data)), int64(len(data)))
	if !errors.Is(err, errInjectedXRefRead) {
		t.Fatalf("tail read error = %v, want injected reader error", err)
	}
}

func TestLocateStartXRefPropagatesLinePrefixReadError(t *testing.T) {
	data := []byte(" startxref\n0\n%%EOF\n")
	_, err := LocateStartXRef(failingReadAt{data: data, offset: 0, err: errInjectedXRefRead}, int64(len(data)), int64(len(data)-1))
	if !errors.Is(err, errInjectedXRefRead) {
		t.Fatalf("line-prefix read error = %v, want injected reader error", err)
	}
}

func TestParseXRefAtPropagatesSectionReadError(t *testing.T) {
	data := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")
	_, err := ParseXRefAt(failingReadAt{data: data, offset: 0, err: errInjectedXRefRead}, int64(len(data)), 0, XRefFileOptions{})
	if !errors.Is(err, errInjectedXRefRead) {
		t.Fatalf("xref section read error = %v, want injected reader error", err)
	}
}

func TestParseHybridXRefPropagatesSupplementReadError(t *testing.T) {
	classic := "xref\n0 1\n0000000000 65535 f\ntrailer << /Size 2 /XRefStm %010d >>\n"
	placeholder := fmt.Sprintf(classic, 0)
	supplementOffset := len(placeholder)
	classicData := []byte(fmt.Sprintf(classic, supplementOffset))
	records := []byte{1, 0, 0, 0, 0, 0, 0}
	stream := fmt.Sprintf("1 0 obj\n<< /Type /XRef /Size 2 /Index [1 1] /W [1 4 2] /Length %d >>\nstream\n", len(records))
	data := append(append([]byte(nil), classicData...), []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	reader := failingReadAt{data: data, offset: int64(supplementOffset), err: errInjectedXRefRead}
	_, err := ParseXRefAt(reader, int64(len(data)), 0, XRefFileOptions{MaxSectionBytes: int64(len(classicData))})
	if !errors.Is(err, errInjectedXRefRead) {
		t.Fatalf("hybrid supplement read error = %v, want injected reader error", err)
	}
}

func TestParseXRefFilePropagatesSectionReadError(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	xrefOffset := len(prefix)
	section := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")
	data := append(append([]byte(nil), prefix...), section...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", xrefOffset))...)

	reader := failingReadAt{data: data, offset: int64(xrefOffset), err: errInjectedXRefRead}
	_, err := ParseXRefFile(reader, int64(len(data)), XRefFileOptions{})
	if !errors.Is(err, errInjectedXRefRead) {
		t.Fatalf("ParseXRefFile section read error = %v, want injected reader error", err)
	}
}

func TestParseXRefChainPropagatesPrevReadError(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	previousOffset := len(prefix)
	previous := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")
	data := append(append([]byte(nil), prefix...), previous...)
	newestOffset := len(data)
	newest := []byte(fmt.Sprintf("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev %d >>\n", previousOffset))
	data = append(data, newest...)

	reader := failingReadAt{data: data, offset: int64(previousOffset), err: errInjectedXRefRead}
	_, err := ParseXRefChain(reader, int64(len(data)), uint64(newestOffset), XRefFileOptions{})
	if !errors.Is(err, errInjectedXRefRead) {
		t.Fatalf("previous revision read error = %v, want injected reader error", err)
	}
}

type partialFailingReadAt struct {
	data   []byte
	offset int64
	err    error
}

func (r partialFailingReadAt) ReadAt(p []byte, off int64) (int, error) {
	if off == r.offset {
		if len(p) > 0 && off >= 0 && off < int64(len(r.data)) {
			return copy(p[:1], r.data[off:off+1]), r.err
		}
		return 0, r.err
	}
	return bytes.NewReader(r.data).ReadAt(p, off)
}

type fullReadErrorReaderAt struct {
	data   []byte
	offset int64
	err    error
}

func (r fullReadErrorReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off == r.offset {
		if off < 0 || off > int64(len(r.data)) || len(p) > len(r.data)-int(off) {
			return 0, r.err
		}
		return copy(p, r.data[off:off+int64(len(p))]), r.err
	}
	return bytes.NewReader(r.data).ReadAt(p, off)
}

func TestParseXRefFilePreservesPartialSectionReadError(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	xrefOffset := len(prefix)
	section := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")
	data := append(append([]byte(nil), prefix...), section...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", xrefOffset))...)

	reader := partialFailingReadAt{data: data, offset: int64(xrefOffset), err: errInjectedXRefRead}
	_, err := ParseXRefFile(reader, int64(len(data)), XRefFileOptions{})
	if !errors.Is(err, errInjectedXRefRead) {
		t.Fatalf("ParseXRefFile partial section read error = %v, want injected reader error", err)
	}
}

func TestParseXRefChainPreservesPartialPrevReadError(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	previousOffset := len(prefix)
	previous := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")
	data := append(append([]byte(nil), prefix...), previous...)
	newestOffset := len(data)
	newest := []byte(fmt.Sprintf("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev %d >>\n", previousOffset))
	data = append(data, newest...)

	reader := partialFailingReadAt{data: data, offset: int64(previousOffset), err: errInjectedXRefRead}
	_, err := ParseXRefChain(reader, int64(len(data)), uint64(newestOffset), XRefFileOptions{})
	if !errors.Is(err, errInjectedXRefRead) {
		t.Fatalf("ParseXRefChain partial previous revision read error = %v, want injected reader error", err)
	}
}

func TestLocateStartXRefPreservesPartialTailReadError(t *testing.T) {
	data := []byte("startxref\n0\n%%EOF\n")
	reader := partialFailingReadAt{data: data, offset: 0, err: errInjectedXRefRead}
	_, err := LocateStartXRef(reader, int64(len(data)), int64(len(data)))
	if !errors.Is(err, errInjectedXRefRead) {
		t.Fatalf("LocateStartXRef partial tail read error = %v, want injected reader error", err)
	}
}

func TestParseHybridXRefPreservesPartialSupplementReadError(t *testing.T) {
	classic := "xref\n0 1\n0000000000 65535 f\ntrailer << /Size 2 /XRefStm %010d >>\n"
	placeholder := fmt.Sprintf(classic, 0)
	supplementOffset := len(placeholder)
	classicData := []byte(fmt.Sprintf(classic, supplementOffset))
	records := []byte{1, 0, 0, 0, 0, 0, 0}
	stream := fmt.Sprintf("1 0 obj\n<< /Type /XRef /Size 2 /Index [1 1] /W [1 4 2] /Length %d >>\nstream\n", len(records))
	data := append(append([]byte(nil), classicData...), []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	reader := partialFailingReadAt{data: data, offset: int64(supplementOffset), err: errInjectedXRefRead}
	_, err := ParseXRefAt(reader, int64(len(data)), 0, XRefFileOptions{MaxSectionBytes: int64(len(classicData))})
	if !errors.Is(err, errInjectedXRefRead) {
		t.Fatalf("hybrid /XRefStm partial read error = %v, want injected reader error", err)
	}
}

func TestLocateStartXRefPreservesPartialBackwardPrefixReadError(t *testing.T) {
	data := []byte("        startxref\n0\n%%EOF\n")
	tailStart := int64(len("        "))
	reader := partialFailingReadAt{data: data, offset: 0, err: errInjectedXRefRead}

	_, err := LocateStartXRef(reader, int64(len(data)), int64(len(data))-tailStart)
	if !errors.Is(err, errInjectedXRefRead) {
		t.Fatalf("LocateStartXRef partial backward prefix read error = %v, want injected reader error", err)
	}
}

func TestLocateStartXRefAcceptsFullTailReadWithError(t *testing.T) {
	data := []byte("startxref\n0\n%%EOF\n")
	reader := fullReadErrorReaderAt{data: data, offset: 0, err: errInjectedXRefRead}
	if offset, err := LocateStartXRef(reader, int64(len(data)), int64(len(data))); err != nil || offset != 0 {
		t.Fatalf("LocateStartXRef() = (%d, %v), want (0, nil) after a full read", offset, err)
	}
}

func TestLocateStartXRefAcceptsFullBackwardPrefixReadWithError(t *testing.T) {
	data := []byte("        startxref\n0\n%%EOF\n")
	tailStart := int64(len("        "))
	reader := fullReadErrorReaderAt{data: data, offset: 0, err: errInjectedXRefRead}
	if offset, err := LocateStartXRef(reader, int64(len(data)), int64(len(data))-tailStart); err != nil || offset != 0 {
		t.Fatalf("LocateStartXRef() = (%d, %v), want (0, nil) after a full prefix read", offset, err)
	}
}

func TestParseXRefAtAcceptsFullSectionReadWithError(t *testing.T) {
	data := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")
	reader := fullReadErrorReaderAt{data: data, offset: 0, err: errInjectedXRefRead}
	if _, err := ParseXRefAt(reader, int64(len(data)), 0, XRefFileOptions{}); err != nil {
		t.Fatalf("ParseXRefAt() returned error after a full section read: %v", err)
	}
}

func TestParseHybridXRefAcceptsFullSupplementReadWithError(t *testing.T) {
	classic := "xref\n0 1\n0000000000 65535 f\ntrailer << /Size 2 /XRefStm %010d >>\n"
	placeholder := fmt.Sprintf(classic, 0)
	supplementOffset := len(placeholder)
	classicData := []byte(fmt.Sprintf(classic, supplementOffset))
	supplementOffset32 := uint32(supplementOffset)
	records := []byte{1, byte(supplementOffset32 >> 24), byte(supplementOffset32 >> 16), byte(supplementOffset32 >> 8), byte(supplementOffset32), 0, 0}
	stream := fmt.Sprintf("1 0 obj\n<< /Type /XRef /Size 2 /Index [1 1] /W [1 4 2] /Length %d >>\nstream\n", len(records))
	data := append(append([]byte(nil), classicData...), []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	reader := fullReadErrorReaderAt{data: data, offset: int64(supplementOffset), err: errInjectedXRefRead}
	if _, err := ParseXRefAt(reader, int64(len(data)), 0, XRefFileOptions{MaxSectionBytes: int64(len(data))}); err != nil {
		t.Fatalf("ParseXRefAt() returned error after a full hybrid supplement read: %v", err)
	}
}

func TestValidateXRefFreeListDetectsCycleAfterLongPrefix(t *testing.T) {
	const count = 4096
	entries := make(map[uint32]XRefEntry, count+1)
	entries[0] = XRefEntry{Kind: XRefFree, Offset: 1, Generation: ^uint16(0)}
	for objectNumber := uint32(1); objectNumber < count; objectNumber++ {
		entries[objectNumber] = XRefEntry{Kind: XRefFree, Offset: uint64(objectNumber + 1)}
	}
	// The final link loops back into the chain after a long acyclic prefix.
	entries[count] = XRefEntry{Kind: XRefFree, Offset: uint64(count / 2)}

	if err := validateXRefFreeList(entries); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("long free-list cycle error = %v, want cycle rejection", err)
	}
}

func TestValidateXRefFreeListAcceptsLongTerminatingChain(t *testing.T) {
	const count = 4096
	entries := make(map[uint32]XRefEntry, count+1)
	entries[0] = XRefEntry{Kind: XRefFree, Offset: 1, Generation: ^uint16(0)}
	for objectNumber := uint32(1); objectNumber <= count; objectNumber++ {
		next := uint64(objectNumber + 1)
		if objectNumber == count {
			next = 0
		}
		entries[objectNumber] = XRefEntry{Kind: XRefFree, Offset: next}
	}
	if err := validateXRefFreeList(entries); err != nil {
		t.Fatalf("long terminating free-list chain rejected: %v", err)
	}
}

func TestParseXRefChainReusesFreedObjectAtIncrementedGeneration(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldObjectOffset := len(prefix)
	oldObject := []byte("1 0 obj\nnull\nendobj\n")
	data := append(append([]byte(nil), prefix...), oldObject...)

	oldXRefOffset := len(data)
	oldXRef := "xref\n0 2\n0000000000 65535 f\n" +
		fmt.Sprintf("%010d 00000 n\n", oldObjectOffset) +
		"trailer << /Size 2 >>\n"
	data = append(data, []byte(oldXRef)...)

	middleXRefOffset := len(data)
	middleXRef := fmt.Sprintf(
		"xref\n0 2\n0000000001 65535 f\n0000000000 00001 f\ntrailer << /Size 2 /Prev %d >>\n",
		oldXRefOffset,
	)
	data = append(data, []byte(middleXRef)...)

	newObjectOffset := len(data)
	newObject := []byte("1 1 obj\nnull\nendobj\n")
	data = append(data, newObject...)

	newestXRefOffset := len(data)
	newestXRef := fmt.Sprintf(
		"xref\n0 2\n0000000000 65535 f\n%010d 00001 n\ntrailer << /Size 2 /Prev %d >>\n",
		newObjectOffset,
		middleXRefOffset,
	)
	data = append(data, []byte(newestXRef)...)

	got, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(newestXRefOffset), XRefFileOptions{})
	if err != nil {
		t.Fatalf("ParseXRefChain() error = %v", err)
	}
	entry, ok := got.Entries[1]
	if !ok || entry.Kind != XRefInUse || entry.Generation != 1 || entry.Offset != uint64(newObjectOffset) {
		t.Fatalf("reused object entry = %#v, present=%v; want in-use generation 1 at %d", entry, ok, newObjectOffset)
	}

	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), got, ResolverOptions{})
	if err != nil {
		t.Fatalf("NewObjectResolver() error = %v", err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1, Generation: 0}); err == nil {
		t.Fatal("stale generation-0 reference resolved after object reuse")
	}
	resolved, err := resolver.Resolve(Reference{ObjectNumber: 1, Generation: 1})
	if err != nil {
		t.Fatalf("Resolve() for incremented generation: %v", err)
	}
	if resolved.ObjectNumber != 1 || resolved.Generation != 1 {
		t.Fatalf("resolved identity = %d %d, want 1 1", resolved.ObjectNumber, resolved.Generation)
	}
}

func TestParseXRefChainRejectsCompressedMemberWithFreedObjectStream(t *testing.T) {
	data := []byte("%PDF-1.7\n")
	objectStreamOffset := len(data)
	data = append(data, []byte("8 0 obj\nnull\nendobj\n")...)

	xrefStreamOffset := len(data)
	records := []byte{
		0, 0, 0, 0, 0, 0xff, 0xff, // object 0: free-list head
		2, 0, 0, 0, 8, 0, 0, // object 7: compressed in object stream 8, index 0
		1, byte(objectStreamOffset >> 24), byte(objectStreamOffset >> 16), byte(objectStreamOffset >> 8), byte(objectStreamOffset), 0, 0, // object 8: initially in use
		1, byte(xrefStreamOffset >> 24), byte(xrefStreamOffset >> 16), byte(xrefStreamOffset >> 8), byte(xrefStreamOffset), 0, 0, // object 9: xref stream
	}
	stream := fmt.Sprintf(
		"9 0 obj\n<< /Type /XRef /Size 10 /W [1 4 2] /Index [0 1 7 3] /Length %d >>\nstream\n",
		len(records),
	)
	data = append(data, []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	newestXRefOffset := len(data)
	newest := fmt.Sprintf(
		"xref\n8 1\n0000000000 00001 f\ntrailer << /Size 10 /Prev %d >>\n",
		xrefStreamOffset,
	)
	data = append(data, []byte(newest)...)

	merged, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(newestXRefOffset), XRefFileOptions{})
	if err != nil {
		t.Fatalf("ParseXRefChain() error = %v", err)
	}
	if entry := merged.Entries[7]; entry.Kind != XRefCompressed || entry.ObjectStream != 8 {
		t.Fatalf("compressed member entry = %#v; want object stream 8", entry)
	}
	if entry := merged.Entries[8]; entry.Kind != XRefFree || entry.Generation != 1 {
		t.Fatalf("newest object-stream container entry = %#v; want free generation 1", entry)
	}

	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), merged, ResolverOptions{})
	if err != nil {
		t.Fatalf("NewObjectResolver() error = %v", err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 7, Generation: 0}); err == nil || !strings.Contains(err.Error(), "object stream 8 is not a normal in-use object") {
		t.Fatalf("Resolve() for stale compressed member error = %v; want freed-container rejection", err)
	}
}

func TestParseHybridXRefRejectsMissingSupplementSelfEntry(t *testing.T) {
	classic := "xref\n0 1\n0000000000 65535 f\n"
	placeholder := "trailer << /Size 4 /XRefStm 0000000000 >>\n"
	supplementOffset := len(classic) + len(placeholder)
	trailer := fmt.Sprintf("trailer << /Size 4 /XRefStm %010d >>\n", supplementOffset)
	data := append([]byte(classic), []byte(trailer)...)

	// Object 1 is a compressed member, but object 3 (the XRef stream
	// itself) has no entry in either section.
	records := []byte{2, 0, 0, 0, 2, 0, 0}
	stream := fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 4 /Index [1 1] /W [1 4 2] /Length %d >>\nstream\n", len(records))
	data = append(data, []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	_, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{})
	if err == nil || !strings.Contains(err.Error(), "has no matching in-use cross-reference entry") {
		t.Fatalf("missing hybrid XRef stream self-entry error = %v", err)
	}
}

func TestParseHybridXRefAcceptsClassicTableSelfEntry(t *testing.T) {
	classicTemplate := "xref\n0 1\n0000000000 65535 f\n3 1\n0000000000 00000 n\n"
	placeholder := "trailer << /Size 4 /XRefStm 0000000000 >>\n"
	supplementOffset := len(classicTemplate) + len(placeholder)
	classic := fmt.Sprintf("xref\n0 1\n0000000000 65535 f\n3 1\n%010d 00000 n\n", supplementOffset)
	trailer := fmt.Sprintf("trailer << /Size 4 /XRefStm %010d >>\n", supplementOffset)
	data := append([]byte(classic), []byte(trailer)...)

	// The classic table indexes object 3 (the supplemental XRef stream).
	// The stream contributes object 2 and an out-of-file duplicate for
	// object 3; classic-table precedence must keep the valid classic entry.
	records := []byte{2, 0, 0, 0, 1, 0, 0, 1, 0x7f, 0xff, 0xff, 0xff, 0, 0}
	stream := fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 4 /Index [2 2] /W [1 4 2] /Length %d >>\nstream\n", len(records))
	data = append(data, []byte(stream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	got, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{})
	if err != nil {
		t.Fatalf("ParseXRefAt() with classic-table self-entry: %v", err)
	}
	if entry := got.Entries[3]; entry.Kind != XRefInUse || entry.Offset != uint64(supplementOffset) || entry.Generation != 0 {
		t.Fatalf("classic-table XRef stream self-entry = %#v; want in-use offset %d generation 0", entry, supplementOffset)
	}
	if entry := got.Entries[2]; entry.Kind != XRefCompressed || entry.ObjectStream != 1 {
		t.Fatalf("supplemental compressed entry = %#v; want object-stream 1", entry)
	}
}

func TestParseHybridXRefClassicSelfEntryTakesPrecedenceOverSupplement(t *testing.T) {
	tests := []struct {
		name      string
		offset    func(int) int
		wantError string
	}{
		{
			name: "mismatched classic entry masks valid supplement",
			offset: func(supplementOffset int) int {
				return supplementOffset + 1
			},
			wantError: "has no matching in-use cross-reference entry",
		},
		{
			name: "out-of-file classic entry is not repaired by supplement",
			offset: func(supplementOffset int) int {
				return supplementOffset + 10000
			},
			wantError: "outside file size",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			classicTemplate := "xref\n0 1\n0000000000 65535 f\n3 1\n0000000000 00000 n\n"
			placeholder := "trailer << /Size 4 /XRefStm 0000000000 >>\n"
			supplementOffset := len(classicTemplate) + len(placeholder)
			classic := fmt.Sprintf("xref\n0 1\n0000000000 65535 f\n3 1\n%010d 00000 n\n", tc.offset(supplementOffset))
			trailer := fmt.Sprintf("trailer << /Size 4 /XRefStm %010d >>\n", supplementOffset)
			data := append([]byte(classic), []byte(trailer)...)

			// The supplement provides a valid self-entry for object 3, but
			// the classic table's duplicate remains authoritative.
			records := []byte{
				2, 0, 0, 0, 1, 0, 0,
				1, byte(supplementOffset >> 24), byte(supplementOffset >> 16),
				byte(supplementOffset >> 8), byte(supplementOffset), 0, 0,
			}
			stream := fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 4 /Index [2 2] /W [1 4 2] /Length %d >>\nstream\n", len(records))
			data = append(data, []byte(stream)...)
			data = append(data, records...)
			data = append(data, []byte("\nendstream\nendobj\n")...)

			_, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{})
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("ParseXRefAt() error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

func TestParseHybridXRefRejectsMismatchedSupplementSelfEntry(t *testing.T) {
	tests := []struct {
		name        string
		entryType   byte
		offsetDelta int
		generation  uint16
		wantError   string
	}{
		{name: "wrong offset", entryType: 1, offsetDelta: 1, wantError: "has no matching in-use cross-reference entry"},
		{name: "wrong generation", entryType: 1, generation: 1, wantError: "has no matching in-use cross-reference entry"},
		{name: "free entry", entryType: 0, wantError: "has no matching in-use cross-reference entry"},
		{name: "out-of-file offset", entryType: 1, offsetDelta: 10000, wantError: "outside file size"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			classic := "xref\n0 1\n0000000000 65535 f\n"
			placeholder := "trailer << /Size 4 /XRefStm 0000000000 >>\n"
			supplementOffset := len(classic) + len(placeholder)
			trailer := fmt.Sprintf("trailer << /Size 4 /XRefStm %010d >>\n", supplementOffset)
			data := append([]byte(classic), []byte(trailer)...)

			var records []byte
			if tt.entryType == 1 {
				entryOffset := supplementOffset + tt.offsetDelta
				records = []byte{
					1,
					byte(entryOffset >> 24), byte(entryOffset >> 16),
					byte(entryOffset >> 8), byte(entryOffset),
					byte(tt.generation >> 8), byte(tt.generation),
				}
			} else {
				records = []byte{0, 0, 0, 0, 0, 0, 0}
			}
			stream := fmt.Sprintf("3 0 obj\n<< /Type /XRef /Size 4 /Index [3 1] /W [1 4 2] /Length %d >>\nstream\n", len(records))
			data = append(data, []byte(stream)...)
			data = append(data, records...)
			data = append(data, []byte("\nendstream\nendobj\n")...)

			_, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{})
			if err == nil || !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("mismatched hybrid XRef stream self-entry error = %v, want %q", err, tt.wantError)
			}
		})
	}
}

func TestParseXRefChainRejectsClassicEntryOutsideRevisionSize(t *testing.T) {
	data := []byte("%PDF-1.7\n")
	objectOffset := len(data)
	data = append(data, []byte("3 0 obj\nnull\nendobj\n")...)

	xrefOffset := len(data)
	xref := fmt.Sprintf(
		"xref\n0 1\n0000000000 65535 f\n3 1\n%010d 00000 n\ntrailer << /Size 2 >>\n",
		objectOffset,
	)
	data = append(data, []byte(xref)...)

	_, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(xrefOffset), XRefFileOptions{})
	if err == nil || !strings.Contains(err.Error(), "xref object number 3 exceeds trailer /Size 2") {
		t.Fatalf("ParseXRefChain() error = %v, want classic entry outside /Size rejection", err)
	}
}

func TestParseXRefChainCountsDuplicateHybridSectionEntriesAgainstRevisionBudget(t *testing.T) {
	placeholderClassic := "xref\n0 2\n0000000000 65535 f\n0000000000 00000 n\n"
	placeholderTrailer := fmt.Sprintf("trailer << /Size 2 /XRefStm %010d >>\n", 0)
	streamOffset := len(placeholderClassic) + len(placeholderTrailer)
	classic := fmt.Sprintf(
		"xref\n0 2\n0000000000 65535 f\n%010d 00000 n\n",
		streamOffset,
	)
	trailer := fmt.Sprintf("trailer << /Size 2 /XRefStm %010d >>\n", streamOffset)
	data := append([]byte(classic+trailer), []byte(
		"1 0 obj\n<< /Type /XRef /Size 2 /W [1 4 2] /Index [1 1] /Length 7 >>\nstream\n",
	)...)
	data = append(data, []byte{1, byte(streamOffset >> 24), byte(streamOffset >> 16), byte(streamOffset >> 8), byte(streamOffset), 0, 0}...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	// The classic table and supplemental stream both contain object 1. It is
	// one unique merged entry but two parsed records, so a two-record revision
	// budget must reject the three records parsed across both sections.
	_, err := ParseXRefChain(
		bytes.NewReader(data),
		int64(len(data)),
		0,
		XRefFileOptions{MaxTotalRevisionEntries: 2},
	)
	if !errors.Is(err, ErrResourceLimit) || !strings.Contains(err.Error(), "total xref revision entries exceed budget 2") {
		t.Fatalf("ParseXRefChain() error = %v, want cumulative hybrid-record budget rejection", err)
	}
}

func TestParseXRefChainAllowsExactHybridCumulativeRecordBudget(t *testing.T) {
	placeholderClassic := "xref\n0 2\n0000000000 65535 f\n0000000000 00000 n\n"
	placeholderTrailer := fmt.Sprintf("trailer << /Size 2 /XRefStm %010d >>\n", 0)
	streamOffset := len(placeholderClassic) + len(placeholderTrailer)
	classic := fmt.Sprintf(
		"xref\n0 2\n0000000000 65535 f\n%010d 00000 n\n",
		streamOffset,
	)
	trailer := fmt.Sprintf("trailer << /Size 2 /XRefStm %010d >>\n", streamOffset)
	data := append([]byte(classic+trailer), []byte(
		"1 0 obj\n<< /Type /XRef /Size 2 /W [1 4 2] /Index [1 1] /Length 7 >>\nstream\n",
	)...)
	data = append(data, []byte{1, byte(streamOffset >> 24), byte(streamOffset >> 16), byte(streamOffset >> 8), byte(streamOffset), 0, 0}...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	// The classic table contributes two records and the supplement contributes
	// one duplicate record. The revision-work budget counts all three records,
	// while the merged namespace still contains only two unique object numbers.
	got, err := ParseXRefChain(
		bytes.NewReader(data),
		int64(len(data)),
		0,
		XRefFileOptions{MaxTotalRevisionEntries: 3},
	)
	if err != nil {
		t.Fatalf("ParseXRefChain() at exact hybrid cumulative budget: %v", err)
	}
	if len(got.Entries) != 2 {
		t.Fatalf("merged hybrid entry count = %d, want 2 unique object numbers", len(got.Entries))
	}
	if entry := got.Entries[1]; entry.Kind != XRefInUse || entry.Offset != uint64(streamOffset) {
		t.Fatalf("classic self-entry precedence was not preserved: %#v", entry)
	}
}

func TestParseXRefChainPreflightsHybridCumulativeBudgetBeforeDecode(t *testing.T) {
	placeholderClassic := "xref\n0 2\n0000000000 65535 f\n0000000000 00000 n\n"
	placeholderTrailer := fmt.Sprintf("trailer << /Size 2 /XRefStm %010d >>\n", 0)
	streamOffset := len(placeholderClassic) + len(placeholderTrailer)
	classic := fmt.Sprintf(
		"xref\n0 2\n0000000000 65535 f\n%010d 00000 n\n",
		streamOffset,
	)
	trailer := fmt.Sprintf("trailer << /Size 2 /XRefStm %010d >>\n", streamOffset)
	raw := []byte("not a zlib stream")
	data := append([]byte(classic+trailer), []byte(fmt.Sprintf(
		"1 0 obj\n<< /Type /XRef /Size 2 /W [1 4 2] /Index [1 1] /Length %d /Filter /FlateDecode >>\nstream\n",
		len(raw),
	))...)
	data = append(data, raw...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	// The classic table has already consumed both records in the revision
	// budget. Reject the supplemental record before attempting Flate decoding.
	_, err := ParseXRefChain(
		bytes.NewReader(data),
		int64(len(data)),
		0,
		XRefFileOptions{MaxTotalRevisionEntries: 2},
	)
	if !errors.Is(err, ErrResourceLimit) || !strings.Contains(err.Error(), "total xref revision entries exceed budget 2") {
		t.Fatalf("ParseXRefChain() error = %v, want pre-decode cumulative budget rejection", err)
	}
	if strings.Contains(err.Error(), "open FlateDecode") || strings.Contains(err.Error(), "decode xref stream") {
		t.Fatalf("supplemental stream decoded before cumulative budget rejection: %v", err)
	}
}

func TestParseXRefChainBoundsTotalEntriesAcrossOverriddenRevisions(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldOffset := len(prefix)
	old := "xref\n0 2\n0000000000 65535 f\n0000000000 00000 n\ntrailer << /Size 2 >>\n"
	data := append(append([]byte(nil), prefix...), []byte(old)...)

	newOffset := len(data)
	newer := fmt.Sprintf(
		"xref\n0 2\n0000000000 65535 f\n0000000000 00000 n\ntrailer << /Size 2 /Prev %d >>\n",
		oldOffset,
	)
	data = append(data, []byte(newer)...)

	_, err := ParseXRefChain(
		bytes.NewReader(data),
		int64(len(data)),
		uint64(newOffset),
		XRefFileOptions{MaxTotalRevisionEntries: 3},
	)
	if !errors.Is(err, ErrResourceLimit) || !strings.Contains(err.Error(), "total xref revision entries exceed budget 3") {
		t.Fatalf("ParseXRefChain() error = %v, want aggregate revision-entry budget rejection", err)
	}
}

func FuzzParseXRefChainResourceBounds(f *testing.F) {
	f.Add([]byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n"), uint64(0))
	f.Add([]byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev 0 >>\n"), uint64(0))

	classic := "xref\n0 1\n0000000000 65535 f\n"
	placeholderTrailer := "trailer << /Size 3 /XRefStm 0000000000 >>\n"
	supplementOffset := len(classic) + len(placeholderTrailer)
	trailer := fmt.Sprintf("trailer << /Size 3 /XRefStm %010d >>\n", supplementOffset)
	hybrid := []byte(classic + trailer)
	stream := "2 0 obj\n<< /Type /XRef /Size 3 /W [1 4 2] /Index [2 1] /Length 7 >>\nstream\n"
	hybrid = append(hybrid, []byte(stream)...)
	hybrid = append(hybrid, []byte{1, byte(supplementOffset >> 24), byte(supplementOffset >> 16), byte(supplementOffset >> 8), byte(supplementOffset), 0, 0}...)
	hybrid = append(hybrid, []byte("\nendstream\nendobj\n")...)
	f.Add(hybrid, uint64(0))

	f.Fuzz(func(t *testing.T, data []byte, startOffset uint64) {
		// Bound fuzz input memory independently of the parser's own limits.
		if len(data) > 1<<20 {
			t.Skip()
		}

		got, err := ParseXRefChain(
			bytes.NewReader(data),
			int64(len(data)),
			startOffset,
			XRefFileOptions{
				MaxSectionBytes:         1 << 20,
				MaxRevisions:            8,
				MaxTotalEntries:         128,
				MaxTotalRevisionEntries: 256,
				Table:                   XRefOptions{MaxEntries: 128},
			},
		)
		if err != nil {
			return
		}
		if len(got.Entries) > 128 {
			t.Fatalf("successful parse retained %d xref entries, budget is 128", len(got.Entries))
		}
	})
}

func TestDetachXRefTrailerIntegerTokensCopiesRawBytes(t *testing.T) {
	section := make([]byte, 16<<20)
	copy(section[len(section)-3:], []byte("123"))
	table := XRefTable{
		TrailerIntegerTokens: map[string]Token{
			"Size": {Kind: TokenNumber, Raw: section[len(section)-3:]},
		},
	}

	detachXRefTrailerIntegerTokens(&table)
	token := table.TrailerIntegerTokens["Size"]
	if string(token.Raw) != "123" {
		t.Fatalf("detached token raw = %q, want 123", token.Raw)
	}
	if &token.Raw[0] == &section[len(section)-3] {
		t.Fatal("detached token still aliases the section buffer")
	}

	section[len(section)-3] = '9'
	if string(token.Raw) != "123" {
		t.Fatalf("detached token changed with section buffer: %q", token.Raw)
	}
}

func TestDetachXRefTrailerIntegerTokensHandlesNilAndEmpty(t *testing.T) {
	detachXRefTrailerIntegerTokens(nil)
	detachXRefTrailerIntegerTokens(&XRefTable{})
}

type cancelAfterReadAt struct {
	reader io.ReaderAt
	cancel context.CancelFunc
}

func (r *cancelAfterReadAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.reader.ReadAt(p, off)
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	return n, err
}

func TestXRefFileContextAPIsRejectCanceledAndNilContexts(t *testing.T) {
	data := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")
	reader := bytes.NewReader(data)
	for _, tc := range []struct {
		name string
		call func(context.Context) (XRefTable, error)
	}{
		{name: "ParseXRefAt", call: func(ctx context.Context) (XRefTable, error) {
			return ParseXRefAtContext(ctx, reader, int64(len(data)), 0, XRefFileOptions{})
		}},
		{name: "ParseXRefChain", call: func(ctx context.Context) (XRefTable, error) {
			return ParseXRefChainContext(ctx, reader, int64(len(data)), 0, XRefFileOptions{})
		}},
		{name: "ParseXRefFile", call: func(ctx context.Context) (XRefTable, error) {
			return ParseXRefFileContext(ctx, reader, int64(len(data)), XRefFileOptions{})
		}},
		{name: "LocateStartXRef", call: func(ctx context.Context) (XRefTable, error) {
			_, err := LocateStartXRefContext(ctx, reader, int64(len(data)), 1<<20)
			return XRefTable{}, err
		}},
	} {
		t.Run(tc.name+"/canceled", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			got, err := tc.call(ctx)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("call error = %v, want context.Canceled", err)
			}
			if got.Entries != nil || got.Trailer != nil || got.TrailerIntegerTokens != nil {
				t.Fatalf("canceled call returned partial table: %#v", got)
			}
		})
		t.Run(tc.name+"/nil", func(t *testing.T) {
			if _, err := tc.call(nil); err == nil || err.Error() != "nil context" {
				t.Fatalf("call error = %v, want nil context error", err)
			}
		})
	}
}

func TestParseXRefAtContextObservesCancellationAfterSourceRead(t *testing.T) {
	data := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := &cancelAfterReadAt{reader: bytes.NewReader(data), cancel: cancel}
	got, err := ParseXRefAtContext(ctx, src, int64(len(data)), 0, XRefFileOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseXRefAtContext() error = %v, want context.Canceled", err)
	}
	if got.Entries != nil || got.Trailer != nil {
		t.Fatalf("canceled read returned partial table: %#v", got)
	}
}

func TestLocateStartXRefContextObservesCancellationAfterSourceRead(t *testing.T) {
	data := []byte("%PDF-1.7\nstartxref\n0\n%%EOF\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := &cancelAfterReadAt{reader: bytes.NewReader(data), cancel: cancel}
	if _, err := LocateStartXRefContext(ctx, src, int64(len(data)), 1<<20); !errors.Is(err, context.Canceled) {
		t.Fatalf("LocateStartXRefContext() error = %v, want context.Canceled", err)
	}
}

func TestParseXRefChainContextObservesCancellationAfterSectionRead(t *testing.T) {
	data := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := &cancelAfterReadAt{reader: bytes.NewReader(data), cancel: cancel}
	got, err := ParseXRefChainContext(ctx, src, int64(len(data)), 0, XRefFileOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseXRefChainContext() error = %v, want context.Canceled", err)
	}
	if got.Entries != nil || got.Trailer != nil {
		t.Fatalf("canceled chain returned partial table: %#v", got)
	}
}

func TestParseXRefFileContextObservesCancellationAfterTailRead(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	xrefOffset := len(prefix)
	section := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")
	data := append(append([]byte(nil), prefix...), section...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", xrefOffset))...)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := &cancelAfterReadAt{reader: bytes.NewReader(data), cancel: cancel}
	got, err := ParseXRefFileContext(ctx, src, int64(len(data)), XRefFileOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseXRefFileContext() error = %v, want context.Canceled", err)
	}
	if got.Entries != nil || got.Trailer != nil {
		t.Fatalf("canceled file parse returned partial table: %#v", got)
	}
}


func TestParseXRefFileMixedThreeRevisionChainPreservesPrecedence(t *testing.T) {
	data := []byte("%PDF-1.7\n")
	appendObject := func(objectNumber uint32, body string) uint64 {
		offset := uint64(len(data))
		data = append(data, []byte(fmt.Sprintf("%d 0 obj\n%s\nendobj\n", objectNumber, body))...)
		return offset
	}
	appendXRefRecord := func(records []byte, kind byte, field1 uint32, field2 uint16) []byte {
		return append(records,
			kind,
			byte(field1>>24), byte(field1>>16), byte(field1>>8), byte(field1),
			byte(field2>>8), byte(field2),
		)
	}

	oldObjectOffset := appendObject(1, "101")
	oldXRefOffset := len(data)
	var oldRecords []byte
	oldRecords = appendXRefRecord(oldRecords, 0, 0, 65535)
	oldRecords = appendXRefRecord(oldRecords, 1, uint32(oldObjectOffset), 0)
	oldRecords = appendXRefRecord(oldRecords, 1, uint32(oldXRefOffset), 0)
	oldStream := fmt.Sprintf(
		"3 0 obj\n<< /Type /XRef /Size 4 /Root 1 0 R /W [1 4 2] /Index [0 1 1 1 3 1] /Length %d >>\nstream\n",
		len(oldRecords),
	)
	data = append(data, []byte(oldStream)...)
	data = append(data, oldRecords...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	middleObjectOffset := appendObject(4, "404")
	middleXRefOffset := len(data)
	middleTable := "xref\n0 1\n0000000000 65535 f\n4 1\n" +
		fmt.Sprintf("%010d 00000 n\n", middleObjectOffset)
	placeholderTrailer := fmt.Sprintf(
		"trailer << /Size 8 /Root 4 0 R /Prev %d /XRefStm %010d >>\n",
		oldXRefOffset, 0,
	)
	objectStream := "6 0 obj\n<< /Type /ObjStm /N 1 /First 4 /Length 7 >>\nstream\n5 0 505\nendstream\nendobj\n"
	objectStreamOffset := len(data) + len(middleTable) + len(placeholderTrailer)
	supplementOffset := objectStreamOffset + len(objectStream)
	middleTrailer := fmt.Sprintf(
		"trailer << /Size 8 /Root 4 0 R /Prev %d /XRefStm %010d >>\n",
		oldXRefOffset, supplementOffset,
	)
	data = append(data, []byte(middleTable+middleTrailer+objectStream)...)

	var supplementRecords []byte
	// Object 5 is compressed in object stream 6; object 7 is this XRef stream.
	supplementRecords = appendXRefRecord(supplementRecords, 2, 6, 0)
	supplementRecords = appendXRefRecord(supplementRecords, 1, uint32(objectStreamOffset), 0)
	supplementRecords = appendXRefRecord(supplementRecords, 1, uint32(supplementOffset), 0)
	supplementStream := fmt.Sprintf(
		"7 0 obj\n<< /Type /XRef /Size 8 /W [1 4 2] /Index [5 3] /Length %d >>\nstream\n",
		len(supplementRecords),
	)
	data = append(data, []byte(supplementStream)...)
	data = append(data, supplementRecords...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	newestObjectOffset := appendObject(8, "808")
	newestXRefOffset := len(data)
	newestTable := fmt.Sprintf(
		"xref\n8 1\n%010d 00000 n\ntrailer << /Size 9 /Root 8 0 R /Prev %d >>\n",
		newestObjectOffset, middleXRefOffset,
	)
	data = append(data, []byte(newestTable)...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", newestXRefOffset))...)

	got, err := ParseXRefFile(bytes.NewReader(data), int64(len(data)), XRefFileOptions{})
	if err != nil {
		t.Fatalf("ParseXRefFile() mixed three-revision chain error = %v", err)
	}
	root, ok := got.Trailer["Root"].(Reference)
	if !ok || root != (Reference{ObjectNumber: 8, Generation: 0}) {
		t.Fatalf("effective /Root = %#v, want newest revision 8 0 R", got.Trailer["Root"])
	}

	wantEntries := map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: oldObjectOffset, Generation: 0},
		4: {Kind: XRefInUse, Offset: middleObjectOffset, Generation: 0},
		5: {Kind: XRefCompressed, ObjectStream: 6, ObjectStreamIndex: 0},
		6: {Kind: XRefInUse, Offset: uint64(objectStreamOffset), Generation: 0},
		7: {Kind: XRefInUse, Offset: uint64(supplementOffset), Generation: 0},
		8: {Kind: XRefInUse, Offset: newestObjectOffset, Generation: 0},
	}
	for objectNumber, want := range wantEntries {
		if gotEntry, exists := got.Entries[objectNumber]; !exists || gotEntry != want {
			t.Errorf("merged entry %d = %#v, present=%v; want %#v", objectNumber, gotEntry, exists, want)
		}
	}

	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), got, ResolverOptions{})
	if err != nil {
		t.Fatalf("NewObjectResolver() error = %v", err)
	}
	for objectNumber, want := range map[uint32]Number{1: 101, 4: 404, 5: 505, 8: 808} {
		resolved, resolveErr := resolver.Resolve(Reference{ObjectNumber: objectNumber, Generation: 0})
		if resolveErr != nil {
			t.Errorf("Resolve(%d 0 R) error = %v", objectNumber, resolveErr)
			continue
		}
		if resolved.Value != want {
			t.Errorf("Resolve(%d 0 R) = %#v, want %v", objectNumber, resolved.Value, want)
		}
	}
}
