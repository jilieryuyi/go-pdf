package syntax

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"strconv"
)

// XRefFileOptions bounds file-tail discovery, individual xref sections and
// revision-chain traversal.
type XRefFileOptions struct {
	Table       XRefOptions
	MaxTailBytes int64
	MaxSectionBytes int64
	MaxRevisions int
	MaxTotalEntries int
}

// LocateStartXRef finds the last startxref pointer in a bounded file tail.
// The returned offset is absolute from the beginning of the PDF file.
func LocateStartXRef(src io.ReaderAt, size int64, maxTailBytes int64) (uint64, error) {
	if src == nil || size <= 0 {
		return 0, fmt.Errorf("invalid PDF source or size")
	}
	if maxTailBytes <= 0 {
		maxTailBytes = 1 << 20
	}
	if maxTailBytes > size {
		maxTailBytes = size
	}
	if maxTailBytes > int64(^uint(0)>>1) {
		maxTailBytes = int64(^uint(0)>>1)
	}
	start := size - maxTailBytes
	buf := make([]byte, int(maxTailBytes))
	n, err := src.ReadAt(buf, start)
	if err != nil && err != io.EOF {
		return 0, fmt.Errorf("read PDF tail: %w", err)
	}
	if n < len(buf) && err == nil { return 0, io.ErrUnexpectedEOF }
	buf = buf[:n]
	marker := []byte("startxref")
	idx := bytes.LastIndex(buf, marker)
	if idx < 0 {
		return 0, fmt.Errorf("startxref not found in last %d bytes", maxTailBytes)
	}
	pos := idx + len(marker)
	for pos < len(buf) && isPDFWhitespace(buf[pos]) { pos++ }
	numStart := pos
	for pos < len(buf) && buf[pos] >= '0' && buf[pos] <= '9' { pos++ }
	if numStart == pos {
		return 0, fmt.Errorf("startxref has no decimal offset")
	}
	if pos < len(buf) && !isPDFWhitespace(buf[pos]) && !isPDFDelimiter(buf[pos]) {
		return 0, fmt.Errorf("invalid byte after startxref offset")
	}
	if bytes.Index(buf[pos:], []byte("%%EOF")) < 0 {
		return 0, fmt.Errorf("startxref is not followed by %%EOF")
	}
	offset, err := strconv.ParseUint(string(buf[numStart:pos]), 10, 64)
	if err != nil { return 0, fmt.Errorf("invalid startxref offset: %w", err) }
	if offset >= uint64(size) {
		return 0, fmt.Errorf("startxref offset %d is outside file size %d", offset, size)
	}
	return offset, nil
}

// ParseXRefAt reads one bounded classic xref section at an absolute file
// offset. It never reads the entire remainder of a potentially huge PDF.
func ParseXRefAt(src io.ReaderAt, size int64, offset uint64, opts XRefFileOptions) (XRefTable, error) {
	if src == nil || size <= 0 || offset >= uint64(size) || offset > math.MaxInt64 {
		return XRefTable{}, fmt.Errorf("invalid xref source offset")
	}
	if opts.MaxSectionBytes <= 0 { opts.MaxSectionBytes = 16 << 20 }
	if opts.MaxSectionBytes > int64(^uint(0)>>1) { opts.MaxSectionBytes = int64(^uint(0)>>1) }
	if offset > uint64(^uint(0)>>1) { return XRefTable{}, fmt.Errorf("xref offset exceeds platform integer range") }
	remaining := size - int64(offset)
	readSize := opts.MaxSectionBytes
	if remaining < readSize { readSize = remaining }
	buf := make([]byte, int(readSize))
	n, err := src.ReadAt(buf, int64(offset))
	if err != nil && err != io.EOF { return XRefTable{}, fmt.Errorf("read xref section: %w", err) }
	if n < len(buf) && err == nil { return XRefTable{}, io.ErrUnexpectedEOF }
	buf = buf[:n]
	lexer := NewLexer(buf, opts.Table.Parser.Lexer)
	first, firstErr := lexer.Next()
	if firstErr != nil { return XRefTable{}, fmt.Errorf("xref at offset %d: %w", offset, firstErr) }
	var table XRefTable
	if first.Kind == TokenKeyword && string(first.Raw) == "xref" {
		table, err = ParseXRefTable(buf, opts.Table)
	} else {
		table, err = ParseXRefStream(buf, opts.Table)
	}
	if err != nil {
		return XRefTable{}, fmt.Errorf("xref at offset %d: %w", offset, err)
	}
	// A classic trailer may point to a supplemental XRef stream in a
	// hybrid-reference file. The stream contributes entries that cannot be
	// represented by the classic table (notably type-2 compressed entries).
	if first.Kind == TokenKeyword && string(first.Raw) == "xref" {
		if raw, exists := table.Trailer["XRefStm"]; exists {
			token, tokenOK := table.TrailerIntegerTokens["XRefStm"]
			supplementOffset, parseErr := parseXRefUint64Token(token)
			if _, ok := raw.(Number); !ok || !tokenOK || parseErr != nil || supplementOffset >= uint64(size) {
				return XRefTable{}, fmt.Errorf("invalid trailer /XRefStm offset")
			}
			if supplementOffset == offset {
				return XRefTable{}, fmt.Errorf("hybrid /XRefStm points to its own xref table")
			}
			// /XRefStm must point directly to an XRef stream. Do not call
			// ParseXRefAt recursively here: nested classic tables could create
			// an attacker-controlled recursion chain.
			remaining := size - int64(supplementOffset)
			readSize := opts.MaxSectionBytes
			if remaining < readSize {
				readSize = remaining
			}
			supplementData := make([]byte, int(readSize))
			n, readErr := src.ReadAt(supplementData, int64(supplementOffset))
			if readErr != nil && readErr != io.EOF {
				return XRefTable{}, fmt.Errorf("read hybrid /XRefStm at %d: %w", supplementOffset, readErr)
			}
			if n < len(supplementData) && readErr == nil {
				return XRefTable{}, io.ErrUnexpectedEOF
			}
			supplement, err := ParseXRefStream(supplementData[:n], opts.Table)
			if err != nil {
				return XRefTable{}, fmt.Errorf("parse hybrid /XRefStm at %d: %w", supplementOffset, err)
			}
			// A hybrid-reference revision has one object-number namespace.
			// The classic trailer and its supplemental stream must therefore
			// agree on /Size; otherwise the supplement could introduce entries
			// outside the namespace advertised by the effective trailer.
			classicSizeToken, classicTokenOK := table.TrailerIntegerTokens["Size"]
			streamSizeToken, streamTokenOK := supplement.TrailerIntegerTokens["Size"]
			classicSize, classicErr := parseXRefUint32Token(classicSizeToken)
			streamSize, streamErr := parseXRefUint32Token(streamSizeToken)
			if _, classicHasSize := table.Trailer["Size"].(Number); !classicHasSize || !classicTokenOK || classicErr != nil || !streamTokenOK || streamErr != nil || classicSize != streamSize {
				return XRefTable{}, fmt.Errorf("hybrid /XRefStm /Size does not match classic trailer /Size")
			}
			for objectNumber := range supplement.Entries {
				if uint64(objectNumber) >= classicSize {
					return XRefTable{}, fmt.Errorf("hybrid /XRefStm object number %d exceeds classic trailer /Size %d", objectNumber, classicSize)
				}
			}
			maxEntries := opts.Table.MaxEntries
			if maxEntries <= 0 {
				maxEntries = 2_000_000
			}
			for objectNumber, entry := range supplement.Entries {
				if _, exists := table.Entries[objectNumber]; exists {
					continue
				}
				if len(table.Entries) >= maxEntries {
					return XRefTable{}, fmt.Errorf("%w: hybrid xref entry budget exceeds %d", ErrResourceLimit, maxEntries)
				}
				table.Entries[objectNumber] = entry
			}
		}
	}
	base := int(offset)
	maxInt := int(^uint(0) >> 1)
	if table.Offset > maxInt-base || (table.TrailerOffset != 0 && table.TrailerOffset > maxInt-base) {
		return XRefTable{}, fmt.Errorf("xref section offsets exceed platform integer range")
	}
	table.Offset += base
	// A zero TrailerOffset identifies an XRef stream, which has no classic
	// trailer keyword offset to translate.
	if table.TrailerOffset != 0 {
		table.TrailerOffset += base
	}
	return table, nil
}

// ParseXRefChain follows classic trailer /Prev links from newest to oldest.
// Newer entries and trailer keys take precedence over older revisions.
func ParseXRefChain(src io.ReaderAt, size int64, startOffset uint64, opts XRefFileOptions) (XRefTable, error) {
	if opts.MaxRevisions <= 0 { opts.MaxRevisions = 64 }
	if opts.MaxTotalEntries <= 0 { opts.MaxTotalEntries = 2_000_000 }
	// A revision cannot contribute more entries than the entire chain is
	// allowed to retain. Push the aggregate ceiling into each section parser
	// so oversized sections are rejected before their entry maps are built.
	if opts.Table.MaxEntries <= 0 || opts.Table.MaxEntries > opts.MaxTotalEntries {
		opts.Table.MaxEntries = opts.MaxTotalEntries
	}
	merged := XRefTable{Entries: make(map[uint32]XRefEntry), Trailer: make(Dictionary)}
	seen := make(map[uint64]bool)
	var current uint64 = startOffset
	for revision := 0; ; revision++ {
		if revision >= opts.MaxRevisions {
			return XRefTable{}, fmt.Errorf("%w: xref revision chain exceeds limit %d", ErrResourceLimit, opts.MaxRevisions)
		}
		if seen[current] { return XRefTable{}, fmt.Errorf("xref /Prev cycle at offset %d", current) }
		seen[current] = true
		table, err := ParseXRefAt(src, size, current, opts)
		if err != nil { return XRefTable{}, err }
		if revision == 0 {
			merged.Offset = table.Offset
			merged.TrailerOffset = table.TrailerOffset
		}
		for objectNumber, entry := range table.Entries {
			if _, exists := merged.Entries[objectNumber]; !exists {
				if len(merged.Entries) >= opts.MaxTotalEntries {
					return XRefTable{}, fmt.Errorf("%w: merged xref entry budget exceeds %d", ErrResourceLimit, opts.MaxTotalEntries)
				}
				merged.Entries[objectNumber] = entry
			}
		}
		for key, value := range table.Trailer {
			if _, exists := merged.Trailer[key]; !exists { merged.Trailer[key] = value }
		}
		if merged.TrailerIntegerTokens == nil { merged.TrailerIntegerTokens = make(map[string]Token) }
		for key, token := range table.TrailerIntegerTokens {
			if _, exists := merged.TrailerIntegerTokens[key]; !exists { merged.TrailerIntegerTokens[key] = token }
		}
		prev, exists := table.Trailer["Prev"]
		if !exists { break }
		token, tokenOK := table.TrailerIntegerTokens["Prev"]
		current, parseErr := parseXRefUint64Token(token)
		if _, ok := prev.(Number); !ok || !tokenOK || parseErr != nil || current > math.MaxInt64 {
			return XRefTable{}, fmt.Errorf("invalid trailer /Prev value")
		}
		if current >= uint64(size) { return XRefTable{}, fmt.Errorf("trailer /Prev offset %d is outside file", current) }
	}
	return merged, nil
}

// isPDFWhitespace implements the six PDF whitespace bytes.
func isPDFWhitespace(b byte) bool {
	switch b { case 0, 9, 10, 12, 13, 32: return true }
	return false
}

// isPDFDelimiter implements the PDF delimiter characters.
func isPDFDelimiter(b byte) bool {
	switch b { case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%': return true }
	return false
}


// ParseXRefFile locates startxref and parses the complete classic XRef revision
// chain using bounded ReaderAt windows.
func ParseXRefFile(src io.ReaderAt, size int64, opts XRefFileOptions) (XRefTable, error) {
	start, err := LocateStartXRef(src, size, opts.MaxTailBytes)
	if err != nil { return XRefTable{}, err }
	return ParseXRefChain(src, size, start, opts)
}
