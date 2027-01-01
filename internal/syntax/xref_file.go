package syntax

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
)

// XRefFileOptions bounds file-tail discovery, individual xref sections and
// revision-chain traversal.
type XRefFileOptions struct {
	Table                   XRefOptions
	MaxTailBytes            int64
	MaxSectionBytes         int64
	MaxRevisions            int
	MaxTotalEntries         int
	MaxTotalRevisionEntries int
}

// readXRefAt validates the ReaderAt count before callers use it for slicing or bounds checks.
func readXRefAt(src io.ReaderAt, buf []byte, offset int64) (int, error) {
	return readXRefAtContext(context.Background(), src, buf, offset)
}

func readXRefAtContext(ctx context.Context, src io.ReaderAt, buf []byte, offset int64) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	n, err := src.ReadAt(buf, offset)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return n, ctxErr
	}
	if n < 0 || n > len(buf) {
		return 0, fmt.Errorf("invalid PDF ReaderAt read count %d for buffer length %d", n, len(buf))
	}
	return n, err
}

// hasWhitespaceLinePrefix reports whether every byte between start and the
// preceding CR/LF (or the beginning of the file) is PDF whitespace. The
// backward scan is capped so a maliciously long line cannot cause unbounded
// I/O when the startxref marker lies at the beginning of the tail window.
func hasWhitespaceLinePrefix(src io.ReaderAt, start, maxScan int64) (bool, error) {
	return hasWhitespaceLinePrefixContext(context.Background(), src, start, maxScan)
}

func hasWhitespaceLinePrefixContext(ctx context.Context, src io.ReaderAt, start, maxScan int64) (bool, error) {
	const chunkSize = int64(4096)
	cursor := start
	remaining := maxScan
	for cursor > 0 && remaining > 0 {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		chunkLen := cursor
		if chunkLen > remaining {
			chunkLen = remaining
		}
		if chunkLen > chunkSize {
			chunkLen = chunkSize
		}
		chunk := make([]byte, int(chunkLen))
		readN, err := readXRefAtContext(ctx, src, chunk, cursor-chunkLen)
		if readN != len(chunk) {
			if err != nil && err != io.EOF {
				return false, err
			}
			return false, io.ErrUnexpectedEOF
		}
		for i := len(chunk) - 1; i >= 0; i-- {
			b := chunk[i]
			if b == '\r' || b == '\n' {
				return true, nil
			}
			if !isPDFWhitespace(b) {
				return false, nil
			}
		}
		cursor -= chunkLen
		remaining -= chunkLen
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return cursor == 0, nil
}

// LocateStartXRef finds the last startxref pointer in a bounded file tail.
// The returned offset is absolute from the beginning of the PDF file.
func LocateStartXRef(src io.ReaderAt, size int64, maxTailBytes int64) (uint64, error) {
	return LocateStartXRefContext(context.Background(), src, size, maxTailBytes)
}

// LocateStartXRefContext locates the terminal startxref pointer while observing
// cancellation during bounded tail reads and candidate validation.
func LocateStartXRefContext(ctx context.Context, src io.ReaderAt, size int64, maxTailBytes int64) (uint64, error) {
	if ctx == nil {
		return 0, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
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
		maxTailBytes = int64(^uint(0) >> 1)
	}
	start := size - maxTailBytes
	buf := make([]byte, int(maxTailBytes))
	n, err := readXRefAtContext(ctx, src, buf, start)
	if n < len(buf) {
		if err != nil && err != io.EOF {
			return 0, fmt.Errorf("read PDF tail: %w", err)
		}
		return 0, io.ErrUnexpectedEOF
	}
	buf = buf[:n]
	marker := []byte("startxref")
	searchEnd := len(buf)
	var candidateErr error
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		idx := bytes.LastIndex(buf[:searchEnd], marker)
		if idx < 0 {
			if candidateErr != nil {
				return 0, candidateErr
			}
			return 0, fmt.Errorf("startxref not found in last %d bytes", maxTailBytes)
		}
		searchEnd = idx
		// startxref is a line-level keyword, not an arbitrary substring. This
		// excludes matches embedded in another token or in a trailing comment.
		lineStart := bytes.LastIndexAny(buf[:idx], "\r\n") + 1
		linePrefixValid := true
		for _, b := range buf[lineStart:idx] {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			if !isPDFWhitespace(b) {
				linePrefixValid = false
				break
			}
		}
		if !linePrefixValid {
			continue
		}
		if idx > 0 && !isPDFWhitespace(buf[idx-1]) {
			continue
		}
		if lineStart == 0 && start > 0 {
			// The candidate's line begins before the bounded tail window. Verify
			// the complete preceding line prefix, even when whitespace from the
			// beginning of the window already precedes the marker.
			valid, prefixErr := hasWhitespaceLinePrefixContext(ctx, src, start, maxTailBytes)
			if prefixErr != nil {
				return 0, fmt.Errorf("read line prefix before PDF tail: %w", prefixErr)
			}
			if !valid {
				continue
			}
		}
		pos := idx + len(marker)
		if pos >= len(buf) || !isPDFWhitespace(buf[pos]) {
			candidateErr = fmt.Errorf("startxref keyword must be followed by whitespace")
			continue
		}
		for pos < len(buf) && isPDFWhitespace(buf[pos]) {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			pos++
		}
		numStart := pos
		if pos < len(buf) && buf[pos] == '+' {
			pos++
		}
		digitStart := pos
		for pos < len(buf) && buf[pos] >= '0' && buf[pos] <= '9' {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			pos++
		}
		if digitStart == pos {
			candidateErr = fmt.Errorf("startxref has no decimal offset")
			continue
		}
		numEnd := pos
		if pos < len(buf) && !isPDFWhitespace(buf[pos]) && !isPDFDelimiter(buf[pos]) {
			candidateErr = fmt.Errorf("invalid byte after startxref offset")
			continue
		}
		// %%EOF is the terminal marker comment for this startxref value.
		// Match it at the first non-whitespace byte after the offset rather
		// than searching arbitrary later bytes: a mention inside another
		// comment or stream payload must not validate a malformed candidate.
		for pos < len(buf) && isPDFWhitespace(buf[pos]) {
			pos++
		}
		if !bytes.HasPrefix(buf[pos:], []byte("%%EOF")) {
			candidateErr = fmt.Errorf("startxref is not followed by %%EOF")
			continue
		}
		eofEnd := pos + len("%%EOF")
		if eofEnd < len(buf) && !isPDFWhitespace(buf[eofEnd]) {
			candidateErr = fmt.Errorf("%%EOF marker must be followed by whitespace or end of file")
			continue
		}
		offset, err := parseXRefUint64Token(Token{Kind: TokenNumber, Raw: buf[numStart:numEnd]})
		if err != nil {
			candidateErr = fmt.Errorf("invalid startxref offset: %w", err)
			continue
		}
		if offset >= uint64(size) {
			candidateErr = fmt.Errorf("startxref offset %d is outside file size %d", offset, size)
			continue
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		return offset, nil
	}
}

func xrefStreamHasMatchingSelfEntry(entries map[uint32]XRefEntry, objectNumber uint32, generation uint16, offset uint64) bool {
	entry, exists := entries[objectNumber]
	return exists &&
		entry.Kind == XRefInUse &&
		entry.Offset == offset &&
		entry.Generation == generation
}

func parseXRefStreamObjectIdentity(data []byte, opts ParserOptions) (uint32, uint16, error) {
	return parseXRefStreamObjectIdentityContext(context.Background(), data, opts)
}

func parseXRefStreamObjectIdentityContext(ctx context.Context, data []byte, opts ParserOptions) (uint32, uint16, error) {
	if ctx == nil {
		return 0, 0, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	// The object header is part of the XRef stream's untrusted metadata too;
	// do not let this preliminary identity read use the general parser token cap.
	lexer := NewLexer(data, normalizeXRefParserOptions(opts).Lexer)
	objectToken, err := lexer.NextContext(ctx)
	if err != nil {
		return 0, 0, err
	}
	objectNumber, err := parseXRefUint32Token(objectToken)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid XRef stream object number: %w", err)
	}
	generationToken, err := lexer.NextContext(ctx)
	if err != nil {
		return 0, 0, err
	}
	generation, err := parseXRefUint32Token(generationToken)
	if err != nil || generation > math.MaxUint16 {
		return 0, 0, fmt.Errorf("invalid XRef stream object generation")
	}
	keyword, err := lexer.NextContext(ctx)
	if err != nil {
		return 0, 0, err
	}
	if keyword.Kind != TokenKeyword || string(keyword.Raw) != "obj" {
		return 0, 0, fmt.Errorf("expected obj keyword after XRef stream object header")
	}
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	return uint32(objectNumber), uint16(generation), nil
}

// ParseXRefAt reads one bounded classic xref section at an absolute file
// offset. It never reads the entire remainder of a potentially huge PDF.
func ParseXRefAt(src io.ReaderAt, size int64, offset uint64, opts XRefFileOptions) (XRefTable, error) {
	return ParseXRefAtContext(context.Background(), src, size, offset, opts)
}

// ParseXRefAtContext reads one bounded XRef section while observing cancellation.
func ParseXRefAtContext(ctx context.Context, src io.ReaderAt, size int64, offset uint64, opts XRefFileOptions) (XRefTable, error) {
	table, _, err := parseXRefAtWithEntryCountContext(ctx, src, size, offset, opts)
	return table, err
}

func parseXRefAtWithEntryCount(src io.ReaderAt, size int64, offset uint64, opts XRefFileOptions) (XRefTable, uint64, error) {
	return parseXRefAtWithEntryCountContext(context.Background(), src, size, offset, opts)
}

func parseXRefAtWithEntryCountContext(ctx context.Context, src io.ReaderAt, size int64, offset uint64, opts XRefFileOptions) (XRefTable, uint64, error) {
	return parseXRefAtWithBudgetsContext(ctx, src, size, offset, opts, math.MaxUint64)
}

// parseXRefAtWithBudgets keeps the public single-revision unique-entry budget
// independent from the optional cumulative raw-record budget used by chains.
func parseXRefAtWithBudgets(src io.ReaderAt, size int64, offset uint64, opts XRefFileOptions, maxRevisionRecords uint64) (XRefTable, uint64, error) {
	return parseXRefAtWithBudgetsContext(context.Background(), src, size, offset, opts, maxRevisionRecords)
}

func parseXRefAtWithBudgetsContext(ctx context.Context, src io.ReaderAt, size int64, offset uint64, opts XRefFileOptions, maxRevisionRecords uint64) (XRefTable, uint64, error) {
	if ctx == nil {
		return XRefTable{}, 0, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return XRefTable{}, 0, err
	}
	if src == nil || size <= 0 || offset >= uint64(size) || offset > math.MaxInt64 {
		return XRefTable{}, 0, fmt.Errorf("invalid xref source offset")
	}
	if opts.MaxSectionBytes <= 0 {
		opts.MaxSectionBytes = 16 << 20
	}
	if opts.MaxSectionBytes > int64(^uint(0)>>1) {
		opts.MaxSectionBytes = int64(^uint(0) >> 1)
	}
	if offset > uint64(^uint(0)>>1) {
		return XRefTable{}, 0, fmt.Errorf("xref offset exceeds platform integer range")
	}
	remaining := size - int64(offset)
	readSize := opts.MaxSectionBytes
	if remaining < readSize {
		readSize = remaining
	}
	buf := make([]byte, int(readSize))
	n, err := readXRefAtContext(ctx, src, buf, int64(offset))
	if n < len(buf) {
		if err != nil && err != io.EOF {
			return XRefTable{}, 0, fmt.Errorf("read xref section: %w", err)
		}
		return XRefTable{}, 0, io.ErrUnexpectedEOF
	}
	buf = buf[:n]
	// Classifying the section must use the same small lexical ceiling as the
	// XRef stream parser; otherwise an oversized object-number token is scanned
	// before ParseXRefStream gets a chance to normalize its parser options.
	lexer := NewLexer(buf, normalizeXRefParserOptions(opts.Table.Parser).Lexer)
	first, firstErr := lexer.NextContext(ctx)
	if firstErr != nil {
		return XRefTable{}, 0, fmt.Errorf("xref at offset %d: %w", offset, firstErr)
	}
	var table XRefTable
	if first.Kind == TokenKeyword && string(first.Raw) == "xref" {
		table, err = ParseXRefTableContext(ctx, buf, opts.Table)
	} else {
		table, err = ParseXRefStreamContext(ctx, buf, opts.Table)
	}
	if err != nil {
		return XRefTable{}, 0, fmt.Errorf("xref at offset %d: %w", offset, err)
	}
	parsedEntryCount := uint64(len(table.Entries))
	// File-level offsets (startxref and /Prev) must identify the first byte
	// of the XRef section, not merely whitespace or comments preceding it.
	// Keep the lower-level table/stream parsers permissive for standalone use.
	if table.Offset != 0 {
		return XRefTable{}, 0, fmt.Errorf("xref offset %d does not point to the section start (first token is %d bytes later)", offset, table.Offset)
	}
	// Validate active-object offsets before cross-checking an XRef stream's
	// self-entry. This preserves the more specific out-of-file diagnostic
	// when the stream's own entry is already outside the source file.
	if err := validateXRefEntryFileOffsetsContext(ctx, table.Entries, size); err != nil {
		return XRefTable{}, 0, err
	}
	if first.Kind != TokenKeyword || string(first.Raw) != "xref" {
		streamObjectNumber, streamGeneration, identityErr := parseXRefStreamObjectIdentityContext(ctx, buf, opts.Table.Parser)
		if identityErr != nil {
			return XRefTable{}, 0, fmt.Errorf("read XRef stream object identity at %d: %w", offset, identityErr)
		}
		if !xrefStreamHasMatchingSelfEntry(table.Entries, streamObjectNumber, streamGeneration, offset) {
			return XRefTable{}, 0, fmt.Errorf("XRef stream object %d has no matching in-use cross-reference entry", streamObjectNumber)
		}
	}
	// A classic trailer may point to a supplemental XRef stream in a
	// hybrid-reference file. The stream contributes entries that cannot be
	// represented by the classic table (notably type-2 compressed entries).
	if first.Kind == TokenKeyword && string(first.Raw) == "xref" {
		if raw, exists := table.Trailer["XRefStm"]; exists {
			token, tokenOK := table.TrailerIntegerTokens["XRefStm"]
			supplementOffset, tokenErr := parseXRefUint64Token(token)
			if _, ok := raw.(Number); !ok || !tokenOK || tokenErr != nil {
				return XRefTable{}, 0, fmt.Errorf("invalid trailer /XRefStm offset: must be an unsigned integer")
			}
			if supplementOffset >= uint64(size) {
				return XRefTable{}, 0, fmt.Errorf("trailer /XRefStm offset %d is outside file size %d", supplementOffset, size)
			}
			if supplementOffset == offset {
				return XRefTable{}, 0, fmt.Errorf("hybrid /XRefStm points to its own xref table")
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
			n, readErr := readXRefAtContext(ctx, src, supplementData, int64(supplementOffset))
			if n < len(supplementData) {
				if readErr != nil && readErr != io.EOF {
					return XRefTable{}, 0, fmt.Errorf("read hybrid /XRefStm at %d: %w", supplementOffset, readErr)
				}
				return XRefTable{}, 0, io.ErrUnexpectedEOF
			}
			// The classic table and supplemental stream are two sections of
			// one revision. Share the unique-object budget before decoding the
			// supplement so duplicate object numbers do not consume it twice.
			maxEntries := opts.Table.MaxEntries
			if maxEntries <= 0 {
				maxEntries = 2_000_000
			}
			supplementOpts := opts.Table
			supplementOpts.MaxEntries = maxEntries
			// Direct ParseXRefAt callers constrain the merged unique-object set,
			// not the raw sum of classic and supplemental records. Revision-chain
			// callers additionally pass the remaining cumulative record budget.
			maxSupplementRecordEntries := uint64(math.MaxUint64)
			if maxRevisionRecords != math.MaxUint64 {
				if parsedEntryCount > maxRevisionRecords {
					return XRefTable{}, 0, fmt.Errorf("%w: total xref revision entries exceed budget %d", ErrResourceLimit, maxRevisionRecords)
				}
				maxSupplementRecordEntries = maxRevisionRecords - parsedEntryCount
			}
			supplement, err := parseXRefStreamWithLimitsContext(ctx, supplementData[:n], supplementOpts, table.Entries, maxSupplementRecordEntries)
			if err != nil {
				return XRefTable{}, 0, fmt.Errorf("parse hybrid /XRefStm at %d: %w", supplementOffset, err)
			}
			parsedEntryCount += uint64(len(supplement.Entries))
			streamObjectNumber, streamGeneration, identityErr := parseXRefStreamObjectIdentityContext(ctx, supplementData[:n], opts.Table.Parser)
			if identityErr != nil {
				return XRefTable{}, 0, fmt.Errorf("read hybrid /XRefStm object identity at %d: %w", supplementOffset, identityErr)
			}
			if supplement.Offset != 0 {
				return XRefTable{}, 0, fmt.Errorf("hybrid /XRefStm offset %d does not point to the stream object start (object header is %d bytes later)", supplementOffset, supplement.Offset)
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
				return XRefTable{}, 0, fmt.Errorf("hybrid /XRefStm /Size does not match classic trailer /Size")
			}
			for objectNumber := range supplement.Entries {
				if err := ctx.Err(); err != nil {
					return XRefTable{}, 0, err
				}
				if uint64(objectNumber) >= classicSize {
					return XRefTable{}, 0, fmt.Errorf("hybrid /XRefStm object number %d exceeds classic trailer /Size %d", objectNumber, classicSize)
				}
			}
			for objectNumber, entry := range supplement.Entries {
				if err := ctx.Err(); err != nil {
					return XRefTable{}, 0, err
				}
				if _, exists := table.Entries[objectNumber]; exists {
					continue
				}
				if len(table.Entries) >= maxEntries {
					return XRefTable{}, 0, fmt.Errorf("%w: hybrid xref entry budget exceeds %d", ErrResourceLimit, maxEntries)
				}
				table.Entries[objectNumber] = entry
			}
			// Validate the effective merged entries before checking the
			// supplemental stream's self-entry. This preserves a precise
			// out-of-file offset error for a malformed effective entry, while
			// classic-table precedence still masks overridden supplement data.
			if err := validateXRefEntryFileOffsetsContext(ctx, table.Entries, size); err != nil {
				return XRefTable{}, 0, err
			}
			// A cross-reference stream is itself an indirect object. Its
			// effective entry must identify this exact stream object; in a
			// hybrid revision that entry may come from either the classic
			// table or the supplemental stream. Classic-table precedence is
			// preserved when both sections define the same object number.
			if !xrefStreamHasMatchingSelfEntry(table.Entries, streamObjectNumber, streamGeneration, supplementOffset) {
				return XRefTable{}, 0, fmt.Errorf("hybrid /XRefStm object %d has no matching in-use cross-reference entry", streamObjectNumber)
			}
		}
	}
	base := int(offset)
	maxInt := int(^uint(0) >> 1)
	if table.Offset > maxInt-base || (table.TrailerOffset != 0 && table.TrailerOffset > maxInt-base) {
		return XRefTable{}, 0, fmt.Errorf("xref section offsets exceed platform integer range")
	}
	table.Offset += base
	// A zero TrailerOffset identifies an XRef stream, which has no classic
	// trailer keyword offset to translate.
	if table.TrailerOffset != 0 {
		table.TrailerOffset += base
	}
	if err := ctx.Err(); err != nil {
		return XRefTable{}, 0, err
	}
	return table, parsedEntryCount, nil
}

// ParseXRefChain follows classic trailer /Prev links from newest to oldest.
// Newer entries and trailer keys take precedence over older revisions.
func ParseXRefChain(src io.ReaderAt, size int64, startOffset uint64, opts XRefFileOptions) (XRefTable, error) {
	return ParseXRefChainContext(context.Background(), src, size, startOffset, opts)
}

// ParseXRefChainContext follows /Prev links and observes cancellation while
// reading sections, merging revisions, and validating the effective free list.
func ParseXRefChainContext(ctx context.Context, src io.ReaderAt, size int64, startOffset uint64, opts XRefFileOptions) (XRefTable, error) {
	if ctx == nil {
		return XRefTable{}, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return XRefTable{}, err
	}
	if opts.MaxRevisions <= 0 {
		opts.MaxRevisions = 64
	}
	if opts.MaxTotalEntries <= 0 {
		opts.MaxTotalEntries = 2_000_000
	}
	if opts.MaxTotalRevisionEntries <= 0 {
		opts.MaxTotalRevisionEntries = 8_000_000
	}
	// A revision cannot contribute more unique object numbers than the
	// merged-entry ceiling. Push that limit into each section parser so an
	// oversized section is rejected before its entry map is built.
	if opts.Table.MaxEntries <= 0 || opts.Table.MaxEntries > opts.MaxTotalEntries {
		opts.Table.MaxEntries = opts.MaxTotalEntries
	}
	merged := XRefTable{Entries: make(map[uint32]XRefEntry), Trailer: make(Dictionary)}
	seen := make(map[uint64]bool)
	var current uint64 = startOffset
	var newerRevisionSize uint64
	hasNewerRevisionSize := false
	var totalRevisionEntries uint64
	for revision := 0; ; revision++ {
		if err := ctx.Err(); err != nil {
			return XRefTable{}, err
		}
		if revision >= opts.MaxRevisions {
			return XRefTable{}, fmt.Errorf("%w: xref revision chain exceeds limit %d", ErrResourceLimit, opts.MaxRevisions)
		}
		if seen[current] {
			return XRefTable{}, fmt.Errorf("xref /Prev cycle at offset %d", current)
		}
		seen[current] = true
		// Apply the remaining cumulative revision budget before parsing this
		// section. Otherwise a section can allocate and parse up to the much
		// larger unique-entry limit before the post-parse aggregate check fires.
		// A one-entry sentinel keeps zero remaining budget distinguishable from
		// the section parser's zero-means-default convention; the check below
		// rejects any non-empty result in that case.
		revisionOpts := opts
		remainingRevisionEntries := uint64(opts.MaxTotalRevisionEntries) - totalRevisionEntries
		if remainingRevisionEntries < uint64(revisionOpts.Table.MaxEntries) {
			if remainingRevisionEntries == 0 {
				revisionOpts.Table.MaxEntries = 1
			} else {
				revisionOpts.Table.MaxEntries = int(remainingRevisionEntries)
			}
		}
		revisionBudgetConstrained := remainingRevisionEntries < uint64(opts.Table.MaxEntries)
		table, parsedEntryCount, err := parseXRefAtWithBudgetsContext(ctx, src, size, current, revisionOpts, remainingRevisionEntries)
		if err != nil {
			if revisionBudgetConstrained && errors.Is(err, ErrResourceLimit) &&
				(strings.Contains(err.Error(), "entry budget") || strings.Contains(err.Error(), "record budget") || strings.Contains(err.Error(), "combined xref")) {
				return XRefTable{}, fmt.Errorf("%w: total xref revision entries exceed budget %d", ErrResourceLimit, opts.MaxTotalRevisionEntries)
			}
			return XRefTable{}, err
		}
		if parsedEntryCount > remainingRevisionEntries {
			return XRefTable{}, fmt.Errorf("%w: total xref revision entries exceed budget %d", ErrResourceLimit, opts.MaxTotalRevisionEntries)
		}
		totalRevisionEntries += parsedEntryCount
		// /Size is the object-number namespace boundary for each revision.
		// Incremental updates may grow it, but an older revision must never
		// advertise a larger namespace than the newer revision that supersedes it.
		rawSize, exists := table.Trailer["Size"]
		if !exists {
			return XRefTable{}, fmt.Errorf("xref revision at offset %d is missing required trailer /Size", current)
		}
		if _, ok := rawSize.(Number); !ok {
			return XRefTable{}, fmt.Errorf("invalid trailer /Size in xref revision at offset %d", current)
		}
		sizeToken, tokenOK := table.TrailerIntegerTokens["Size"]
		revisionSize, sizeErr := parseXRefUint32Token(sizeToken)
		if !tokenOK || sizeErr != nil {
			return XRefTable{}, fmt.Errorf("invalid trailer /Size in xref revision at offset %d", current)
		}
		if hasNewerRevisionSize && revisionSize > newerRevisionSize {
			return XRefTable{}, fmt.Errorf("older xref revision /Size %d exceeds newer revision /Size %d", revisionSize, newerRevisionSize)
		}
		newerRevisionSize = revisionSize
		hasNewerRevisionSize = true
		if revision == 0 {
			merged.Offset = table.Offset
			merged.TrailerOffset = table.TrailerOffset
		}
		for objectNumber, entry := range table.Entries {
			if err := ctx.Err(); err != nil {
				return XRefTable{}, err
			}
			if _, exists := merged.Entries[objectNumber]; !exists {
				if len(merged.Entries) >= opts.MaxTotalEntries {
					return XRefTable{}, fmt.Errorf("%w: merged xref entry budget exceeds %d", ErrResourceLimit, opts.MaxTotalEntries)
				}
				merged.Entries[objectNumber] = entry
			}
		}
		for key, value := range table.Trailer {
			if err := ctx.Err(); err != nil {
				return XRefTable{}, err
			}
			if _, exists := merged.Trailer[key]; !exists {
				merged.Trailer[key] = value
			}
		}
		if merged.TrailerIntegerTokens == nil {
			merged.TrailerIntegerTokens = make(map[string]Token)
		}
		for key, token := range table.TrailerIntegerTokens {
			if err := ctx.Err(); err != nil {
				return XRefTable{}, err
			}
			if _, exists := merged.TrailerIntegerTokens[key]; !exists {
				merged.TrailerIntegerTokens[key] = token
			}
		}
		prev, exists := table.Trailer["Prev"]
		if !exists {
			break
		}
		token, tokenOK := table.TrailerIntegerTokens["Prev"]
		previousOffset, tokenErr := parseXRefUint64Token(token)
		if _, ok := prev.(Number); !ok || !tokenOK || tokenErr != nil {
			return XRefTable{}, fmt.Errorf("invalid trailer /Prev offset: must be an unsigned integer")
		}
		if previousOffset >= uint64(size) {
			return XRefTable{}, fmt.Errorf("trailer /Prev offset %d is outside file size %d", previousOffset, size)
		}
		if previousOffset > current {
			return XRefTable{}, fmt.Errorf("xref /Prev offset %d must be earlier than current xref offset %d", previousOffset, current)
		}
		// An equal offset is handled by the next iteration's existing
		// revision-budget and visited-offset checks. This preserves their
		// established error precedence for self-referential /Prev chains.
		current = previousOffset
	}
	if err := validateXRefFreeListContext(ctx, merged.Entries); err != nil {
		return XRefTable{}, err
	}
	if err := ctx.Err(); err != nil {
		return XRefTable{}, err
	}
	return merged, nil
}

// validateXRefFreeList follows the free-object chain rooted at reserved object
// zero. It validates only links that the chain actually traverses: incremental
// revisions can introduce free tombstones without rewriting older free-list
// links, so requiring every free entry to be reachable would reject valid
// revision overlays handled by this parser.
func validateXRefFreeList(entries map[uint32]XRefEntry) error {
	return validateXRefFreeListContext(context.Background(), entries)
}

func validateXRefFreeListContext(ctx context.Context, entries map[uint32]XRefEntry) error {
	if ctx == nil {
		return fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	head, exists := entries[0]
	if !exists {
		return fmt.Errorf("xref free-list head object 0 is missing")
	}
	if head.Kind != XRefFree || head.Generation != math.MaxUint16 {
		return fmt.Errorf("xref free-list head object 0 must be free with generation %d", uint16(math.MaxUint16))
	}

	// At most len(entries)-1 distinct nonzero entries can be visited before
	// the chain terminates at object zero. Counting traversals detects every
	// possible cycle without allocating a second map proportional to the
	// attacker-controlled XRef entry count.
	current := head.Offset
	var traversed uint64
	for current != 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		if traversed >= uint64(len(entries)) {
			return fmt.Errorf("xref free-list cycle detected after %d links", traversed)
		}
		if current > math.MaxUint32 {
			return fmt.Errorf("xref free-list link %d exceeds object-number range", current)
		}
		number := uint32(current)
		entry, ok := entries[number]
		if !ok {
			return fmt.Errorf("xref free-list object %d has no cross-reference entry", number)
		}
		if entry.Kind != XRefFree {
			return fmt.Errorf("xref free-list object %d points to a non-free entry", number)
		}
		traversed++
		current = entry.Offset
	}
	return nil
}

// validateXRefEntryFileOffsets rejects active-object offsets that cannot
// address a byte in the source file. Free-entry offsets are object-number links,
// and compressed-entry fields identify object-stream members, so neither is a
// byte offset and neither is checked here.
func validateXRefEntryFileOffsets(entries map[uint32]XRefEntry, size int64) error {
	return validateXRefEntryFileOffsetsContext(context.Background(), entries, size)
}

func validateXRefEntryFileOffsetsContext(ctx context.Context, entries map[uint32]XRefEntry, size int64) error {
	if ctx == nil {
		return fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for objectNumber, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Kind == XRefInUse && entry.Offset >= uint64(size) {
			return fmt.Errorf("xref object %d offset %d is outside file size %d", objectNumber, entry.Offset, size)
		}
	}
	return nil
}

// isPDFWhitespace implements the six PDF whitespace bytes.
func isPDFWhitespace(b byte) bool {
	switch b {
	case 0, 9, 10, 12, 13, 32:
		return true
	}
	return false
}

// isPDFDelimiter implements the PDF delimiter characters.
func isPDFDelimiter(b byte) bool {
	switch b {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

// ParseXRefFile locates startxref and parses the complete classic XRef revision
// chain using bounded ReaderAt windows.
func ParseXRefFile(src io.ReaderAt, size int64, opts XRefFileOptions) (XRefTable, error) {
	return ParseXRefFileContext(context.Background(), src, size, opts)
}

// ParseXRefFileContext locates startxref and parses the revision chain while
// observing cancellation throughout the file-level workflow.
func ParseXRefFileContext(ctx context.Context, src io.ReaderAt, size int64, opts XRefFileOptions) (XRefTable, error) {
	if ctx == nil {
		return XRefTable{}, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return XRefTable{}, err
	}
	start, err := LocateStartXRefContext(ctx, src, size, opts.MaxTailBytes)
	if err != nil {
		return XRefTable{}, err
	}
	return ParseXRefChainContext(ctx, src, size, start, opts)
}
