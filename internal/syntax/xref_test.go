package syntax

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestParseClassicXRefTable(t *testing.T) {
	src := []byte("xref\n0 3\n0000000000 65535 f\n0000000017 00000 n\n0000000081 00002 n\ntrailer\n<< /Size 3 /Root 1 0 R >>\n")
	got, err := ParseXRefTable(src, XRefOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Entries) != 3 {
		t.Fatalf("entry count = %d", len(got.Entries))
	}
	if e := got.Entries[0]; e.Kind != XRefFree || e.Generation != 65535 {
		t.Fatalf("free entry = %#v", e)
	}
	if e := got.Entries[1]; e.Kind != XRefInUse || e.Offset != 17 {
		t.Fatalf("object 1 entry = %#v", e)
	}
	if e := got.Entries[2]; e.Kind != XRefInUse || e.Offset != 81 || e.Generation != 2 {
		t.Fatalf("object 2 entry = %#v", e)
	}
	if got.Trailer["Size"] != Number(3) {
		t.Fatalf("trailer Size = %#v", got.Trailer["Size"])
	}
	if ref, ok := got.Trailer["Root"].(Reference); !ok || ref.ObjectNumber != 1 {
		t.Fatalf("trailer Root = %#v", got.Trailer["Root"])
	}
}

func TestParseClassicXRefPreservesUint64OffsetPrecision(t *testing.T) {
	for _, tc := range []struct {
		name    string
		offset  string
		want    uint64
		wantErr bool
	}{
		{name: "above float64 exact integer range", offset: "9007199254740993", want: 9007199254740993},
		{name: "maximum uint64", offset: "18446744073709551615", want: ^uint64(0)},
		{name: "uint64 overflow", offset: "18446744073709551616", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte("xref\n1 1\n" + tc.offset + " 00000 n\ntrailer << /Size 2 >>")
			got, err := ParseXRefTable(src, XRefOptions{})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseXRefTable accepted offset %s beyond uint64", tc.offset)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseXRefTable rejected offset %s: %v", tc.offset, err)
			}
			if got.Entries[1].Offset != tc.want {
				t.Fatalf("offset = %d, want exact decimal value %d", got.Entries[1].Offset, tc.want)
			}
		})
	}
}

func TestParseClassicXRefRejectsFractionalEntryIntegers(t *testing.T) {
	for _, tc := range []struct {
		name, offset, generation string
	}{
		{name: "fractional offset", offset: "1.00000000000000001", generation: "00000"},
		{name: "fractional offset rounded to integer", offset: "9007199254740993.00000000001", generation: "00000"},
		{name: "fractional generation", offset: "1", generation: "1.00000000000000001"},
		{name: "fractional generation rounded to maximum", offset: "1", generation: "65535.00000000001"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte("xref\n1 1\n" + tc.offset + " " + tc.generation + " n\ntrailer << /Size 2 >>")
			if _, err := ParseXRefTable(src, XRefOptions{}); err == nil {
				t.Fatalf("ParseXRefTable accepted fractional entry fields: offset=%q generation=%q", tc.offset, tc.generation)
			}
		})
	}
}

func TestParseXRefRejectsMalformedTables(t *testing.T) {
	cases := []string{
		"notxref",
		"xref\n0 1\n0000000000 65535 x\ntrailer << >>",
		"xref\n0 1\n0000000000 65536 f\ntrailer << >>",
		"xref\n4294967295 2\n0000000000 00000 n\n0000000001 00000 n\ntrailer << >>",
		"xref\n0 2\n0000000000 65535 f\ntrailer << >>",
		"xref\n0 1\n0000000000 65535 f\ntrailer [1 2]",
	}
	for _, src := range cases {
		if _, err := ParseXRefTable([]byte(src), XRefOptions{}); err == nil {
			t.Errorf("expected xref parse error for %q", src)
		}
	}
}

func TestParseXRefEnforcesEntryBudget(t *testing.T) {
	src := []byte("xref\n0 2\n0000000000 65535 f\n0000000001 00000 n\ntrailer << /Size 2 >>")
	if _, err := ParseXRefTable(src, XRefOptions{MaxEntries: 1}); err == nil {
		t.Fatal("expected xref entry budget error")
	}
}

func TestNormalizeXRefParserOptionsBoundsEncodedStreamBytes(t *testing.T) {
	if got := normalizeXRefParserOptions(ParserOptions{}).MaxStreamBytes; got != maxXRefStreamEncodedBytes {
		t.Fatalf("default MaxStreamBytes = %d, want %d", got, maxXRefStreamEncodedBytes)
	}
	if got := normalizeXRefParserOptions(ParserOptions{MaxStreamBytes: maxXRefStreamEncodedBytes + 1}).MaxStreamBytes; got != maxXRefStreamEncodedBytes {
		t.Fatalf("oversized MaxStreamBytes = %d, want cap %d", got, maxXRefStreamEncodedBytes)
	}
	if got := normalizeXRefParserOptions(ParserOptions{MaxStreamBytes: 1024}).MaxStreamBytes; got != 1024 {
		t.Fatalf("explicit lower MaxStreamBytes = %d, want 1024", got)
	}
	if got := normalizeXRefParserOptions(ParserOptions{}).Lexer.MaxTokenBytes; got != maxXRefTokenBytes {
		t.Fatalf("default MaxTokenBytes = %d, want %d", got, maxXRefTokenBytes)
	}
	if got := normalizeXRefParserOptions(ParserOptions{Lexer: LexerOptions{MaxTokenBytes: maxXRefTokenBytes + 1}}).Lexer.MaxTokenBytes; got != maxXRefTokenBytes {
		t.Fatalf("oversized MaxTokenBytes = %d, want cap %d", got, maxXRefTokenBytes)
	}
	if got := normalizeXRefParserOptions(ParserOptions{Lexer: LexerOptions{MaxTokenBytes: 64}}).Lexer.MaxTokenBytes; got != 64 {
		t.Fatalf("explicit lower MaxTokenBytes = %d, want 64", got)
	}
}

func TestParseXRefStreamRejectsOversizedNumericMetadataToken(t *testing.T) {
	oversizedSize := strings.Repeat("0", 1<<20)
	src := []byte("1 0 obj << /Type /XRef /Size " + oversizedSize + " /W [1 0 0] /Length 0 >> stream\n\nendstream endobj")
	if _, err := ParseXRefStream(src, XRefOptions{}); err == nil || !strings.Contains(err.Error(), "token exceeds limit") {
		t.Fatalf("ParseXRefStream() error = %v, want bounded-token rejection", err)
	}
}

func TestParseXRefStreamAcceptsSingleEntryFilterAndDecodeParmsArrays(t *testing.T) {
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write([]byte{0, 255, 255}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	encoded := compressed.Bytes()
	src := []byte(fmt.Sprintf(
		"1 0 obj << /Type /XRef /Size 1 /W [1 0 2] /Filter [/FlateDecode] /DecodeParms [ << /Predictor 1 >> ] /Length %d >> stream\n",
		len(encoded),
	))
	src = append(src, encoded...)
	src = append(src, []byte("\nendstream endobj")...)
	got, err := ParseXRefStream(src, XRefOptions{})
	if err != nil {
		t.Fatalf("parse single-entry filter and DecodeParms arrays: %v", err)
	}
	if entry := got.Entries[0]; entry.Kind != XRefFree || entry.Generation != 65535 {
		t.Fatalf("entry 0 = %#v, want reserved free entry", entry)
	}
}

func TestParseXRefStreamRejectsInvalidSingleFilterArrays(t *testing.T) {
	for _, tc := range []struct {
		name, filter, params, want string
	}{
		{name: "multiple filters", filter: "[/FlateDecode /FlateDecode]", want: "single /FlateDecode filter"},
		{name: "parameter array length mismatch", filter: "[/FlateDecode]", params: "[null null]", want: "DecodeParms array must contain one entry"},
		{name: "invalid parameter array entry", filter: "[/FlateDecode]", params: "[true]", want: "DecodeParms array entry must be a dictionary or null"},
		{name: "rounded fractional array Predictor", filter: "[/FlateDecode]", params: "[<< /Predictor 1.00000000000000001 >>]", want: "predictors other than integer 1 are unsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := ""
			if tc.params != "" {
				params = " /DecodeParms " + tc.params
			}
			src := []byte(fmt.Sprintf(
				"1 0 obj << /Type /XRef /Size 1 /W [1 0 2] /Filter %s%s /Length 0 >> stream\n\nendstream endobj",
				tc.filter, params,
			))
			_, err := ParseXRefStream(src, XRefOptions{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("parse error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestParseXRefStreamRejectsOutOfRangeFreeListPointers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		next  uint32
		size  int
		index string
	}{
		{name: "next object equals size", next: 1, size: 1},
		{name: "next object exceeds size", next: 2, size: 2, index: "[1 1]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte{0, byte(tc.next >> 24), byte(tc.next >> 16), byte(tc.next >> 8), byte(tc.next), 0xff, 0xff}
			index := ""
			if tc.index != "" {
				index = " /Index " + tc.index
			}
			src := []byte(fmt.Sprintf("1 0 obj << /Type /XRef /Size %d%s /W [1 4 2] /Length %d >> stream\n", tc.size, index, len(raw)))
			src = append(src, raw...)
			src = append(src, []byte("\nendstream endobj")...)
			if _, err := ParseXRefStream(src, XRefOptions{}); err == nil || !strings.Contains(err.Error(), "free-list next object") {
				t.Fatalf("ParseXRefStream error = %v, want out-of-range free-list pointer rejection", err)
			}
		})
	}
}

func TestParseXRefTableBoundsMetadataTokens(t *testing.T) {
	oversized := strings.Repeat("1", maxXRefTokenBytes+1)
	data := []byte("xref\n" + oversized + " 1\n")
	_, err := ParseXRefTable(data, XRefOptions{})
	if err == nil || !strings.Contains(err.Error(), "token exceeds limit") {
		t.Fatalf("ParseXRefTable() error = %v, want lexical token-limit rejection", err)
	}
}

func TestParseXRefTableRejectsOutOfRangeFreeListPointers(t *testing.T) {
	for _, tc := range []struct {
		name, next, size string
		want             string
	}{
		{name: "next object equals size", next: "1", size: "1", want: "exceeds trailer /Size"},
		{name: "next object exceeds uint32 without size", next: "4294967296", want: "exceeds uint32 object-number range"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			size := ""
			if tc.size != "" {
				size = " /Size " + tc.size
			}
			src := []byte("xref\n0 1\n" + tc.next + " 65535 f\ntrailer <<" + size + " >>")
			if _, err := ParseXRefTable(src, XRefOptions{}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseXRefTable error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestParseXRefPublicParsersDetachTrailerIntegerTokens(t *testing.T) {
	t.Run("classic table", func(t *testing.T) {
		src := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")
		table, err := ParseXRefTable(src, XRefOptions{})
		if err != nil {
			t.Fatalf("ParseXRefTable() error = %v", err)
		}
		token := table.TrailerIntegerTokens["Size"]
		if string(token.Raw) != "1" {
			t.Fatalf("Size token = %q, want 1", token.Raw)
		}
		if &token.Raw[0] == &src[bytes.Index(src, []byte("/Size 1"))+6] {
			t.Fatal("classic trailer token still aliases caller input")
		}
		src[bytes.Index(src, []byte("/Size 1"))+6] = '9'
		if string(token.Raw) != "1" {
			t.Fatalf("classic detached token changed with caller input: %q", token.Raw)
		}
	})

	t.Run("xref stream", func(t *testing.T) {
		records := []byte{0, 0, 0, 0, 0, 255, 255, 1, 0, 0, 0, 1, 0, 0}
		src := []byte(fmt.Sprintf("1 0 obj\n<< /Type /XRef /Size 2 /W [1 4 2] /Length %d >>\nstream\n", len(records)))
		src = append(src, records...)
		src = append(src, []byte("\nendstream\nendobj")...)
		table, err := ParseXRefStream(src, XRefOptions{})
		if err != nil {
			t.Fatalf("ParseXRefStream() error = %v", err)
		}
		token := table.TrailerIntegerTokens["Size"]
		if string(token.Raw) != "2" {
			t.Fatalf("Size token = %q, want 2", token.Raw)
		}
		if &token.Raw[0] == &src[bytes.Index(src, []byte("/Size 2"))+6] {
			t.Fatal("XRef stream trailer token still aliases caller input")
		}
		src[bytes.Index(src, []byte("/Size 2"))+6] = '9'
		if string(token.Raw) != "2" {
			t.Fatalf("XRef stream detached token changed with caller input: %q", token.Raw)
		}
	})
}

func TestParseXRefPublicParsersCompactTrailerObjectStorage(t *testing.T) {
	var assertCompacted func(*testing.T, Object)
	assertCompacted = func(t *testing.T, object Object) {
		t.Helper()
		switch value := object.(type) {
		case Name:
			if cap(value) != len(value) {
				t.Fatalf("trailer Name capacity = %d, want exact length %d", cap(value), len(value))
			}
		case String:
			if cap(value) != len(value) {
				t.Fatalf("trailer String capacity = %d, want exact length %d", cap(value), len(value))
			}
		case Array:
			if cap(value) != len(value) {
				t.Fatalf("trailer Array capacity = %d, want exact length %d", cap(value), len(value))
			}
			for _, item := range value {
				assertCompacted(t, item)
			}
		case Dictionary:
			for _, item := range value {
				assertCompacted(t, item)
			}
		}
	}

	t.Run("classic table nested trailer values", func(t *testing.T) {
		prefix := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /CustomName /Example /ID [<010203> << /NestedName /DeepName /NestedString (abc) >>] >>\n")
		src := append(prefix, bytes.Repeat([]byte("% retained-window-padding\n"), 1024)...)
		table, err := ParseXRefTable(src, XRefOptions{})
		if err != nil {
			t.Fatalf("ParseXRefTable() error = %v", err)
		}
		assertCompacted(t, table.Trailer["CustomName"])
		assertCompacted(t, table.Trailer["ID"])
		id := table.Trailer["ID"].(Array)
		nested := id[1].(Dictionary)
		name := nested["NestedName"].(Name)
		str := nested["NestedString"].(String)
		if string(name) != "DeepName" || string(str) != "abc" {
			t.Fatalf("nested trailer values changed: name=%q string=%q", name, str)
		}
		src[bytes.Index(src, []byte("DeepName"))] = 'X'
		src[bytes.Index(src, []byte("(abc)"))+1] = 'X'
		if string(name) != "DeepName" || string(str) != "abc" {
			t.Fatalf("trailer values still alias input: name=%q string=%q", name, str)
		}
	})

	t.Run("xref stream nested trailer values", func(t *testing.T) {
		records := []byte{0, 0, 0, 0, 0, 255, 255, 1, 0, 0, 0, 1, 0, 0}
		prefix := []byte(fmt.Sprintf("1 0 obj << /Type /XRef /Size 2 /W [1 4 2] /CustomName /Example /ID [<010203> << /NestedName /DeepName /NestedString (abc) >>] /Length %d >> stream\n", len(records)))
		src := append(prefix, records...)
		src = append(src, []byte("\nendstream endobj\n")...)
		src = append(src, bytes.Repeat([]byte("% retained-window-padding\n"), 1024)...)
		table, err := ParseXRefStream(src, XRefOptions{})
		if err != nil {
			t.Fatalf("ParseXRefStream() error = %v", err)
		}
		assertCompacted(t, table.Trailer["CustomName"])
		assertCompacted(t, table.Trailer["ID"])
		id := table.Trailer["ID"].(Array)
		nested := id[1].(Dictionary)
		name := nested["NestedName"].(Name)
		str := nested["NestedString"].(String)
		src[bytes.Index(src, []byte("DeepName"))] = 'X'
		src[bytes.Index(src, []byte("(abc)"))+1] = 'X'
		if string(name) != "DeepName" || string(str) != "abc" {
			t.Fatalf("trailer values still alias input: name=%q string=%q", name, str)
		}
	})
}

func TestParseXRefStreamBasic(t *testing.T) {
	raw := []byte{0, 0, 0, 0, 0, 255, 255, 1, 0, 0, 0, 123, 0, 0, 2, 0, 0, 0, 5, 0, 1}
	src := []byte(fmt.Sprintf("9 0 obj\n<< /Type /XRef /Size 6 /Index [0 3] /W [1 4 2] /Root 1 0 R /Length %d >>\nstream\n", len(raw)))
	src = append(src, raw...)
	src = append(src, []byte("\nendstream\nendobj")...)
	got, err := ParseXRefStream(src, XRefOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Entries[0].Kind != XRefFree || got.Entries[0].Generation != 65535 {
		t.Fatalf("entry0=%#v", got.Entries[0])
	}
	if entry := got.Entries[1]; entry.Kind != XRefInUse || entry.Offset != 123 {
		t.Fatalf("entry1=%#v", entry)
	}
	if entry := got.Entries[2]; entry.Kind != XRefCompressed || entry.ObjectStream != 5 || entry.ObjectStreamIndex != 1 {
		t.Fatalf("entry2=%#v", entry)
	}
	if _, ok := got.Trailer["Root"].(Reference); !ok {
		t.Fatalf("Root=%#v", got.Trailer["Root"])
	}
}

func TestParseXRefStreamFlateDecode(t *testing.T) {
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	_, _ = writer.Write([]byte{0, 0, 0, 0, 0, 255, 255, 1, 0, 0, 0, 0, 0, 0})
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	raw := compressed.Bytes()
	src := []byte(fmt.Sprintf("1 0 obj << /Type /XRef /Size 2 /W [1 4 2] /Length %d /Filter /FlateDecode >> stream\n", len(raw)))
	src = append(src, raw...)
	src = append(src, []byte("\nendstream endobj")...)
	got, err := ParseXRefStream(src, XRefOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if entry := got.Entries[0]; entry.Kind != XRefFree || entry.Generation != 65535 {
		t.Fatalf("reserved entry=%#v", entry)
	}
	if entry := got.Entries[1]; entry.Kind != XRefInUse || entry.Offset != 0 {
		t.Fatalf("stream object entry=%#v", entry)
	}
}

func TestParseXRefStreamRejectsShortFlateDecodedPayload(t *testing.T) {
	// The declared /Index and /W require seven bytes, but the valid zlib
	// member expands to only six. A successful checksum must not make a
	// truncated logical XRef record acceptable.
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write([]byte{1, 0, 0, 0, 42, 0}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	encoded := compressed.Bytes()
	src := []byte(fmt.Sprintf(
		"4 0 obj << /Type /XRef /Size 1 /W [1 4 2] /Length %d /Filter /FlateDecode >> stream\n",
		len(encoded),
	))
	src = append(src, encoded...)
	src = append(src, []byte("\nendstream endobj")...)
	_, err := ParseXRefStream(src, XRefOptions{})
	if err == nil || !strings.Contains(err.Error(), "xref stream data length mismatch") {
		t.Fatalf("ParseXRefStream() error = %v, want decoded data length mismatch", err)
	}
}

func TestParseXRefStreamRejectsTrailingFlateBytes(t *testing.T) {
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	// Use a valid object-zero free record so parsing reaches the trailing
	// compressed-data check instead of failing XRef entry validation first.
	if _, err := writer.Write([]byte{0, 0, 0, 0, 0, 255, 255}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	encoded := append(append([]byte(nil), compressed.Bytes()...), []byte("TAIL")...)
	src := []byte(fmt.Sprintf("4 0 obj << /Type /XRef /Size 1 /W [1 4 2] /Length %d /Filter /FlateDecode >> stream\n", len(encoded)))
	src = append(src, encoded...)
	src = append(src, []byte("\nendstream endobj")...)
	_, err := ParseXRefStream(src, XRefOptions{})
	if err == nil || !strings.Contains(err.Error(), "trailing bytes after FlateDecode") {
		t.Fatalf("parse error = %v, want trailing FlateDecode bytes error", err)
	}
}

func TestParseXRefStreamRejectsCorruptFlateChecksum(t *testing.T) {
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write([]byte{1, 0, 0, 0, 42, 0, 0}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	encoded := append([]byte(nil), compressed.Bytes()...)
	encoded[len(encoded)-1] ^= 0xff
	src := []byte(fmt.Sprintf("4 0 obj << /Type /XRef /Size 1 /W [1 4 2] /Length %d /Filter /FlateDecode >> stream\n", len(encoded)))
	src = append(src, encoded...)
	src = append(src, []byte("\nendstream endobj")...)
	if _, err := ParseXRefStream(src, XRefOptions{}); err == nil || !strings.Contains(err.Error(), "decode xref stream") {
		t.Fatalf("parse error = %v, want Flate checksum/decode error", err)
	}
}

func TestParseXRefAtRecognizesXRefStream(t *testing.T) {
	raw := []byte{0, 0, 0, 0, 0, 255, 255, 1, 0, 0, 0, 9, 0, 0}
	prefix := []byte("%PDF-1.7\n")
	offset := len(prefix)
	src := []byte(fmt.Sprintf("1 0 obj << /Type /XRef /Size 2 /W [1 4 2] /Length %d >> stream\n", len(raw)))
	src = append(src, raw...)
	src = append(src, []byte("\nendstream endobj")...)
	data := append(prefix, src...)
	got, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), uint64(offset), XRefFileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if entry := got.Entries[0]; entry.Kind != XRefFree || entry.Generation != 65535 {
		t.Fatalf("reserved entry=%#v", entry)
	}
	if entry := got.Entries[1]; entry.Kind != XRefInUse || entry.Offset != uint64(offset) {
		t.Fatalf("stream object entry=%#v", entry)
	}
	if got.Offset != offset {
		t.Fatalf("xref offset=%d, want %d", got.Offset, offset)
	}
}

func TestParseXRefAtRequiresXRefStreamSelfEntry(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	offset := uint32(len(prefix))
	reservedObjectZero := []byte{0, 0, 0, 0, 0, 0xff, 0xff}
	makeInUseEntry := func(entryOffset uint32, generation uint16) []byte {
		return []byte{
			1,
			byte(entryOffset >> 24),
			byte(entryOffset >> 16),
			byte(entryOffset >> 8),
			byte(entryOffset),
			byte(generation >> 8),
			byte(generation),
		}
	}
	tests := []struct {
		name  string
		index string
		entry []byte
	}{
		{
			name:  "missing self entry",
			index: "[0 1]",
			entry: reservedObjectZero,
		},
		{
			name:  "self entry points elsewhere",
			index: "[0 2]",
			entry: append(append([]byte(nil), reservedObjectZero...), makeInUseEntry(offset+1, 0)...),
		},
		{
			name:  "self entry generation mismatch",
			index: "[0 2]",
			entry: append(append([]byte(nil), reservedObjectZero...), makeInUseEntry(offset, 1)...),
		},
		{
			name:  "self entry is free",
			index: "[0 2]",
			entry: append(append([]byte(nil), reservedObjectZero...), []byte{0, 0, 0, 0, 0, 0, 0}...),
		},
		{
			name:  "self entry is compressed",
			index: "[0 2]",
			entry: append(append([]byte(nil), reservedObjectZero...), []byte{2, 0, 0, 0, 1, 0, 0}...),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte(fmt.Sprintf(
				"1 0 obj << /Type /XRef /Size 2 /W [1 4 2] /Index %s /Length %d >> stream\n",
				tc.index, len(tc.entry),
			))
			src = append(src, tc.entry...)
			src = append(src, []byte("\nendstream endobj")...)
			data := append(append([]byte(nil), prefix...), src...)
			_, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), uint64(offset), XRefFileOptions{})
			if err == nil || !strings.Contains(err.Error(), "XRef stream object 1 has no matching in-use cross-reference entry") {
				t.Fatalf("ParseXRefAt error = %v, want missing or mismatched self-entry error", err)
			}
		})
	}
}

func TestXRefBudgetErrorsPreserveResourceLimit(t *testing.T) {
	t.Run("classic entries", func(t *testing.T) {
		src := []byte("xref\n0 2\n0000000000 65535 f\n0000000001 00000 n\ntrailer << /Size 2 >>")
		_, err := ParseXRefTable(src, XRefOptions{MaxEntries: 1})
		if !errors.Is(err, ErrResourceLimit) {
			t.Fatalf("classic xref error = %v, want ErrResourceLimit", err)
		}
	})
	t.Run("stream entries", func(t *testing.T) {
		raw := []byte{1, 0, 0, 0, 42, 0, 0, 1, 0, 0, 0, 43, 0, 0}
		src := []byte(fmt.Sprintf("4 0 obj << /Type /XRef /Size 2 /W [1 4 2] /Length %d >> stream\n", len(raw)))
		src = append(src, raw...)
		src = append(src, []byte("\nendstream endobj")...)
		_, err := ParseXRefStream(src, XRefOptions{MaxEntries: 1})
		if !errors.Is(err, ErrResourceLimit) {
			t.Fatalf("xref stream error = %v, want ErrResourceLimit", err)
		}
	})
	t.Run("revision chain", func(t *testing.T) {
		data := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev 0 >>\n")
		_, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{MaxRevisions: 1})
		if !errors.Is(err, ErrResourceLimit) {
			t.Fatalf("revision chain error = %v, want ErrResourceLimit", err)
		}
	})
}

func TestParseXRefStreamPreflightsEntryBudgetBeforeDecode(t *testing.T) {
	// Invalid Flate bytes ensure an oversized declared /Index is rejected
	// before the parser attempts to decode the stream payload.
	raw := []byte("not a zlib stream")
	src := []byte(fmt.Sprintf(
		"4 0 obj << /Type /XRef /Size 2 /W [1 4 2] /Index [0 2] /Length %d /Filter /FlateDecode >> stream\n",
		len(raw),
	))
	src = append(src, raw...)
	src = append(src, []byte("\nendstream endobj")...)

	_, err := ParseXRefStream(src, XRefOptions{MaxEntries: 1})
	if !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("ParseXRefStream() error = %v, want pre-decode ErrResourceLimit", err)
	}
	if strings.Contains(err.Error(), "open FlateDecode") || strings.Contains(err.Error(), "decode xref stream") {
		t.Fatalf("stream was decoded before entry budget rejection: %v", err)
	}
}

func TestParseXRefStreamRejectsOverlappingIndexRanges(t *testing.T) {
	// /Index declares object 0 twice. Without duplicate detection, the second
	// record silently overwrites the first in the resulting entry map.
	raw := []byte{
		1, 0, 0, 0, 42, 0, 0,
		0, 0, 0, 0, 0, 0, 0,
	}
	src := []byte(fmt.Sprintf("4 0 obj << /Type /XRef /Size 1 /W [1 4 2] /Index [0 1 0 1] /Length %d >> stream\n", len(raw)))
	src = append(src, raw...)
	src = append(src, []byte("\nendstream endobj")...)
	if _, err := ParseXRefStream(src, XRefOptions{}); err == nil {
		t.Fatal("expected overlapping /Index ranges to be rejected")
	}
}

func TestParseXRefStreamPreflightsOverlappingIndexBeforeDecode(t *testing.T) {
	// Invalid Flate bytes ensure that the overlap diagnostic wins only when
	// /Index metadata is rejected before stream decoding is attempted.
	raw := []byte("not a zlib stream")
	src := []byte(fmt.Sprintf("4 0 obj << /Type /XRef /Size 1 /W [1 4 2] /Index [0 1 0 1] /Length %d /Filter /FlateDecode >> stream\n", len(raw)))
	src = append(src, raw...)
	src = append(src, []byte("\nendstream endobj")...)
	_, err := ParseXRefStream(src, XRefOptions{})
	if err == nil || !strings.Contains(err.Error(), "overlapping xref stream /Index ranges") {
		t.Fatalf("parse error = %v, want pre-decode overlapping /Index error", err)
	}
}

func TestParseXRefStreamRejectsIndexBeyondSize(t *testing.T) {
	raw := []byte{1, 0, 0, 0, 42, 0, 0}
	src := []byte(fmt.Sprintf("4 0 obj << /Type /XRef /Size 1 /W [1 4 2] /Index [1 1] /Length %d >> stream\n", len(raw)))
	src = append(src, raw...)
	src = append(src, []byte("\nendstream endobj")...)
	if _, err := ParseXRefStream(src, XRefOptions{}); err == nil {
		t.Fatal("expected /Index range beyond /Size to be rejected")
	}
}

func TestParseXRefTableRejectsEntriesBeyondTrailerSize(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "first object outside empty namespace",
			src:  "xref\n0 1\n0000000000 65535 f\ntrailer << /Size 0 >>",
		},
		{
			name: "subsection starts at size",
			src:  "xref\n0 1\n0000000000 65535 f\n1 1\n0000000001 00000 n\ntrailer << /Size 1 >>",
		},
		{
			name: "invalid fractional size",
			src:  "xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1.5 >>",
		},
		{
			name: "fractional size rounded to integer",
			src:  "xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1.00000000000000001 >>",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseXRefTable([]byte(tc.src), XRefOptions{}); err == nil {
				t.Fatal("expected classic xref /Size validation error")
			}
		})
	}
}

func TestParseXRefTableAcceptsEntriesWithinTrailerSize(t *testing.T) {
	src := []byte("xref\n0 2\n0000000000 65535 f\n0000000001 00000 n\ntrailer << /Size 2 >>")
	got, err := ParseXRefTable(src, XRefOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Entries) != 2 {
		t.Fatalf("entry count = %d, want 2", len(got.Entries))
	}
}

func TestParseXRefStreamBoundsFlateDecodedCapacity(t *testing.T) {
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write(bytes.Repeat([]byte{0x41}, 25)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	raw := compressed.Bytes()
	src := []byte(fmt.Sprintf("4 0 obj << /Type /XRef /Size 1 /W [1 4 2] /Length %d /Filter /FlateDecode >> stream\n", len(raw)))
	src = append(src, raw...)
	src = append(src, []byte("\nendstream endobj")...)
	_, err := ParseXRefStream(src, XRefOptions{MaxEntries: 1})
	if !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("decoded xref stream error = %v, want ErrResourceLimit", err)
	}
}

func TestParseXRefStreamRejectsDecodeParmsWithoutFilter(t *testing.T) {
	raw := []byte{1, 0, 0, 0, 42, 0, 0}
	src := []byte(fmt.Sprintf("4 0 obj << /Type /XRef /Size 1 /W [1 4 2] /Length %d /DecodeParms << /Predictor 1 >> >> stream\n", len(raw)))
	src = append(src, raw...)
	src = append(src, []byte("\nendstream endobj")...)
	_, err := ParseXRefStream(src, XRefOptions{})
	if err == nil || !strings.Contains(err.Error(), "/DecodeParms requires a /Filter") {
		t.Fatalf("parse error = %v, want DecodeParms/Filter pairing error", err)
	}
}

func TestParseXRefStreamRejectsReservedObjectZeroAsObjectStream(t *testing.T) {
	// Object 1 is compressed, but its type-2 entry claims reserved object 0
	// as the containing object stream. Object 0 can never be an /ObjStm.
	raw := []byte{2, 0, 0, 0, 0, 0, 0}
	src := []byte(fmt.Sprintf("4 0 obj << /Type /XRef /Size 2 /Index [1 1] /W [1 4 2] /Length %d >> stream\n", len(raw)))
	src = append(src, raw...)
	src = append(src, []byte("\nendstream endobj")...)
	_, err := ParseXRefStream(src, XRefOptions{})
	if err == nil || !strings.Contains(err.Error(), "reserved object 0") {
		t.Fatalf("parse error = %v, want reserved object-stream number error", err)
	}
}

func TestXRefUnsignedIntegerTokenSignBoundaries(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		max      uint64
		want     uint64
		wantOK   bool
		want32OK bool
		want64OK bool
	}{
		{name: "plus zero", raw: "+0", max: uint64(^uint32(0)), want: 0, wantOK: true, want32OK: true, want64OK: true},
		{name: "plus maximum uint32", raw: "+4294967295", max: uint64(^uint32(0)), want: uint64(^uint32(0)), wantOK: true, want32OK: true, want64OK: true},
		{name: "plus exceeds uint32", raw: "+4294967296", max: uint64(^uint32(0)), want64OK: true},
		{name: "bare plus", raw: "+", max: ^uint64(0)},
		{name: "double plus", raw: "++1", max: ^uint64(0)},
		{name: "plus negative", raw: "+-1", max: ^uint64(0)},
		{name: "plus fraction", raw: "+1.0", max: ^uint64(0)},
		{name: "negative zero", raw: "-0", max: ^uint64(0)},
		{name: "uint64 overflow", raw: "+18446744073709551616", max: ^uint64(0)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			token := Token{Kind: TokenNumber, Raw: []byte(tc.raw)}
			got, ok := exactUnsignedIntegerToken(token, tc.max)
			if ok != tc.wantOK || (ok && got != tc.want) {
				t.Fatalf("exactUnsignedIntegerToken(%q) = (%d, %v), want (%d, %v)", tc.raw, got, ok, tc.want, tc.wantOK)
			}
			_, err32 := parseXRefUint32Token(token)
			_, err64 := parseXRefUint64Token(token)
			if (err32 == nil) != tc.want32OK {
				t.Fatalf("parseXRefUint32Token(%q) error = %v, want success %v", tc.raw, err32, tc.want32OK)
			}
			if (err64 == nil) != tc.want64OK {
				t.Fatalf("parseXRefUint64Token(%q) error = %v, want success %v", tc.raw, err64, tc.want64OK)
			}
		})
	}
}

func TestXRefUnsignedIntegerTokenRejectsOversizedDecimalSpellings(t *testing.T) {
	raw := strings.Repeat("0", 1<<20)
	token := Token{Kind: TokenNumber, Raw: []byte(raw)}
	if isXRefIntegerToken(token) {
		t.Fatal("isXRefIntegerToken accepted a 1 MiB decimal spelling")
	}
	if _, ok := exactUnsignedIntegerToken(token, ^uint64(0)); ok {
		t.Fatal("exactUnsignedIntegerToken accepted a 1 MiB decimal spelling")
	}
	if _, err := parseXRefUint32Token(token); err == nil {
		t.Fatal("parseXRefUint32Token accepted a 1 MiB decimal spelling")
	}
	if _, err := parseXRefUint64Token(token); err == nil {
		t.Fatal("parseXRefUint64Token accepted a 1 MiB decimal spelling")
	}
}

func TestParseClassicXRefRejectsOversizedOffsetSpelling(t *testing.T) {
	// Keep this token within the XRef lexer budget so the decimal-width
	// validator, rather than the earlier lexical budget, rejects it.
	offset := strings.Repeat("0", 21)
	src := []byte("xref\n1 1\n" + offset + " 00000 n\ntrailer << /Size 2 >>")
	if _, err := ParseXRefTable(src, XRefOptions{}); err == nil || !strings.Contains(err.Error(), "decimal token exceeds uint64 width") {
		t.Fatalf("ParseXRefTable() error = %v, want oversized decimal-width rejection", err)
	}
}

func TestParseClassicXRefRejectsOffsetTokenBeyondXRefLimit(t *testing.T) {
	offset := strings.Repeat("0", maxXRefTokenBytes+1)
	src := []byte("xref\n1 1\n" + offset + " 00000 n\ntrailer << /Size 2 >>")
	for _, parse := range []struct {
		name string
		fn   func([]byte) error
	}{
		{name: "table", fn: func(data []byte) error { _, err := ParseXRefTable(data, XRefOptions{}); return err }},
		{name: "file", fn: func(data []byte) error {
			_, err := ParseXRefAt(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{})
			return err
		}},
	} {
		t.Run(parse.name, func(t *testing.T) {
			err := parse.fn(src)
			if err == nil || !strings.Contains(err.Error(), "token exceeds limit") {
				t.Fatalf("parse error = %v, want XRef lexical token-limit rejection", err)
			}
		})
	}
}

func TestParseXRefAcceptsLeadingPlusOnUnsignedIntegerTokens(t *testing.T) {
	t.Run("classic subsection and trailer size", func(t *testing.T) {
		src := []byte("xref\n+0 +1\n0000000000 65535 f\ntrailer << /Size +1 >>")
		got, err := ParseXRefTable(src, XRefOptions{})
		if err != nil {
			t.Fatalf("ParseXRefTable rejected positive signed integers: %v", err)
		}
		if len(got.Entries) != 1 || got.Trailer["Size"] != Number(1) {
			t.Fatalf("parsed table = %#v", got)
		}
	})
	t.Run("xref stream arrays and size", func(t *testing.T) {
		raw := []byte{0, 0, 0, 0, 0, 255, 255}
		src := []byte(fmt.Sprintf("1 0 obj << /Type /XRef /Size +1 /W [+1 +4 +2] /Index [+0 +1] /Length %d >> stream\n", len(raw)))
		src = append(src, raw...)
		src = append(src, []byte("\nendstream endobj")...)
		if _, err := ParseXRefStream(src, XRefOptions{}); err != nil {
			t.Fatalf("ParseXRefStream rejected positive signed integers: %v", err)
		}
	})
}

func TestParseClassicXRefSubsectionIntegersUseExactDecimalValues(t *testing.T) {
	for _, tc := range []struct {
		name    string
		header  string
		wantErr bool
	}{
		{name: "maximum uint32 start", header: "4294967295 0", wantErr: false},
		{name: "start exceeds uint32", header: "4294967296 0", wantErr: true},
		{name: "count exceeds uint32", header: "0 4294967296", wantErr: true},
		{name: "fractional start", header: "1.0 0", wantErr: true},
		{name: "negative count", header: "0 -1", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte("xref\n" + tc.header + "\ntrailer << /Size 1 >>")
			_, err := ParseXRefTable(src, XRefOptions{MaxEntries: 1})
			if tc.wantErr && err == nil {
				t.Fatalf("ParseXRefTable accepted subsection header %q", tc.header)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("ParseXRefTable rejected subsection header %q: %v", tc.header, err)
			}
		})
	}
}

func TestParseXRefStreamPredictorIgnoresNestedArrayDictionary(t *testing.T) {
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write([]byte{0, 0, 0, 0, 0, 255, 255}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	encoded := compressed.Bytes()
	src := []byte(fmt.Sprintf("4 0 obj << /Type /XRef /Size 1 /W [1 4 2] /Length %d /Filter /FlateDecode /DecodeParms << /Predictor 1 /Other [<< /Predictor 2 >>] >> >> stream\n", len(encoded)))
	src = append(src, encoded...)
	src = append(src, []byte("\nendstream endobj")...)
	if _, err := ParseXRefStream(src, XRefOptions{}); err != nil {
		t.Fatalf("ParseXRefStream rejected direct Predictor 1 due to an unrelated nested dictionary: %v", err)
	}
}

func TestParseXRefStreamRejectsFractionalPredictorRoundedToOne(t *testing.T) {
	for _, tc := range []struct {
		name      string
		predictor string
		wantErr   bool
	}{
		{name: "integer one", predictor: "1", wantErr: false},
		{name: "positive integer one", predictor: "+1", wantErr: false},
		{name: "zero", predictor: "0", wantErr: true},
		{name: "unsupported integer", predictor: "2", wantErr: true},
		{name: "negative integer", predictor: "-1", wantErr: true},
		{name: "integral decimal notation", predictor: "1.0", wantErr: true},
		{name: "fraction rounds to one", predictor: "1.00000000000000001", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var compressed bytes.Buffer
			writer := zlib.NewWriter(&compressed)
			if _, err := writer.Write([]byte{0, 0, 0, 0, 0, 255, 255}); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			encoded := compressed.Bytes()
			src := []byte(fmt.Sprintf("4 0 obj << /Type /XRef /Size 1 /W [1 4 2] /Length %d /Filter /FlateDecode /DecodeParms << /Predictor %s >> >> stream\n", len(encoded), tc.predictor))
			src = append(src, encoded...)
			src = append(src, []byte("\nendstream endobj")...)
			_, err := ParseXRefStream(src, XRefOptions{})
			if tc.wantErr && (err == nil || !strings.Contains(err.Error(), "integer 1")) {
				t.Fatalf("ParseXRefStream error = %v, want exact integer Predictor rejection", err)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("ParseXRefStream rejected integer Predictor 1: %v", err)
			}
		})
	}
}

func TestParseXRefStreamBoundsDecodedBytesToDeclaredRecords(t *testing.T) {
	for _, filtered := range []bool{false, true} {
		name := "unfiltered"
		if filtered {
			name = "FlateDecode"
		}
		t.Run(name, func(t *testing.T) {
			// One XRef record with /W [1 4 2] requires exactly seven
			// decoded bytes. A much larger payload must be rejected at that
			// boundary instead of using the document-wide entry allowance.
			payload := bytes.Repeat([]byte{0}, 1<<20)
			encoded := payload
			filter := ""
			if filtered {
				var compressed bytes.Buffer
				writer := zlib.NewWriter(&compressed)
				if _, err := writer.Write(payload); err != nil {
					t.Fatal(err)
				}
				if err := writer.Close(); err != nil {
					t.Fatal(err)
				}
				encoded = compressed.Bytes()
				filter = " /Filter /FlateDecode"
			}

			src := []byte(fmt.Sprintf(
				"1 0 obj << /Type /XRef /Size 1 /Index [0 1] /W [1 4 2]%s /Length %d >> stream\n",
				filter,
				len(encoded),
			))
			src = append(src, encoded...)
			src = append(src, []byte("\nendstream endobj")...)

			_, err := ParseXRefStream(src, XRefOptions{})
			if !errors.Is(err, ErrResourceLimit) {
				t.Fatalf("ParseXRefStream() error = %v, want ErrResourceLimit for decoded payload above seven bytes", err)
			}
		})
	}
}

func TestParseXRefContextRejectsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	classic := []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>")
	stream := []byte("1 0 obj << /Type /XRef /Size 1 /W [1 4 2] /Length 7 >> stream\n")
	stream = append(stream, []byte{0, 0, 0, 0, 0, 255, 255}...)
	stream = append(stream, []byte("\nendstream endobj")...)

	for _, tc := range []struct {
		name  string
		parse func() (XRefTable, error)
	}{
		{name: "classic table", parse: func() (XRefTable, error) {
			return ParseXRefTableContext(ctx, classic, XRefOptions{})
		}},
		{name: "xref stream", parse: func() (XRefTable, error) {
			return ParseXRefStreamContext(ctx, stream, XRefOptions{})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.parse()
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("parse error = %v, want context.Canceled", err)
			}
			if got.Entries != nil || got.Trailer != nil || got.TrailerIntegerTokens != nil {
				t.Fatalf("canceled parse returned partial XRefTable: %#v", got)
			}
		})
	}
}

func TestParseXRefContextRejectsNilContext(t *testing.T) {
	for _, parse := range []struct {
		name string
		fn   func() (XRefTable, error)
	}{
		{name: "classic table", fn: func() (XRefTable, error) {
			return ParseXRefTableContext(nil, nil, XRefOptions{})
		}},
		{name: "xref stream", fn: func() (XRefTable, error) {
			return ParseXRefStreamContext(nil, nil, XRefOptions{})
		}},
	} {
		t.Run(parse.name, func(t *testing.T) {
			if _, err := parse.fn(); err == nil || err.Error() != "nil context" {
				t.Fatalf("parse error = %v, want nil context error", err)
			}
		})
	}
}

func TestXRefContextReaderStopsAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	reader := &contextReader{ctx: ctx, reader: bytes.NewReader([]byte("payload"))}
	cancel()
	buffer := make([]byte, 7)
	if n, err := reader.Read(buffer); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("Read() = (%d, %v), want (0, context.Canceled)", n, err)
	}
}

type cancelAfterReadXRefReader struct {
	reader io.Reader
	cancel context.CancelFunc
}

func (r *cancelAfterReadXRefReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if n > 0 && r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	return n, err
}

func TestReadXRefStreamBoundedContextObservesCancellationBetweenChunks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	payload := bytes.Repeat([]byte{0x41}, 2*(32<<10))
	reader := &cancelAfterReadXRefReader{reader: bytes.NewReader(payload), cancel: cancel}
	if _, err := readXRefStreamBoundedContext(ctx, reader, maxXRefStreamDecodedBytes); !errors.Is(err, context.Canceled) {
		t.Fatalf("bounded read error = %v, want context.Canceled", err)
	}
}
