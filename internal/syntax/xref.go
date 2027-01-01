package syntax

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
)

// XRefEntryKind describes a classic cross-reference table record.
type XRefEntryKind uint8

const (
	XRefFree XRefEntryKind = iota
	XRefInUse
	XRefCompressed
)

// XRefEntry locates an indirect object in the source file.
type XRefEntry struct {
	Kind              XRefEntryKind
	Offset            uint64
	Generation        uint16
	ObjectStream      uint32
	ObjectStreamIndex uint32
}

// XRefTable is one traditional (non-stream) cross-reference section.
type XRefTable struct {
	Entries              map[uint32]XRefEntry
	Trailer              Dictionary
	TrailerIntegerTokens map[string]Token
	Offset               int
	TrailerOffset        int
}

type XRefOptions struct {
	Parser     ParserOptions
	MaxEntries int
}

const maxXRefStreamEncodedBytes = (64 << 20) + (64 << 10)
const maxXRefStreamDecodedBytes int64 = 64 << 20

// XRef dictionaries contain small structural tokens and bounded scalar
// metadata. Keep lexical conversions far below the general parser limit.
const maxXRefTokenBytes = 1024

// exactUnsignedIntegerToken parses a raw PDF integer token without float64 rounding.
func exactUnsignedIntegerToken(token Token, maximum uint64) (uint64, bool) {
	if token.Kind != TokenNumber || len(token.Raw) == 0 {
		return 0, false
	}
	raw := token.Raw
	if len(raw) > 0 && raw[0] == '+' {
		raw = raw[1:]
	}
	if len(raw) == 0 || len(raw) > len(strconv.FormatUint(maximum, 10)) {
		return 0, false
	}
	value, err := strconv.ParseUint(string(raw), 10, 64)
	if err != nil || value > maximum {
		return 0, false
	}
	return value, true
}

// detachXRefTrailerIntegerTokens gives returned trailer metadata independent
// ownership of its bounded raw integer spellings. Parser tokens otherwise
// retain their complete input section through a short Raw subslice.
func detachXRefTrailerIntegerTokens(table *XRefTable) {
	if table == nil || len(table.TrailerIntegerTokens) == 0 {
		return
	}
	detachTokenMapRaw(table.TrailerIntegerTokens)
}

// compactXRefTrailerObjects removes excess retained capacity from parsed
// trailer values. The lexer grows decoded Name/String buffers geometrically,
// and parser-built Arrays and Dictionaries can retain storage beyond their
// visible contents; rebuild them so retained metadata tracks useful content.
func compactXRefTrailerObjects(table *XRefTable) {
	if table == nil || table.Trailer == nil {
		return
	}
	for key, value := range table.Trailer {
		table.Trailer[key] = compactXRefObject(value)
	}
}

func detachXRefTrailerIntegerTokensContext(ctx context.Context, table *XRefTable) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if table == nil || len(table.TrailerIntegerTokens) == 0 {
		return nil
	}
	return detachTokenMapRawContext(ctx, table.TrailerIntegerTokens)
}

func compactXRefTrailerObjectsContext(ctx context.Context, table *XRefTable) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if table == nil || table.Trailer == nil {
		return nil
	}
	for key, value := range table.Trailer {
		if err := ctx.Err(); err != nil {
			return err
		}
		compacted, err := compactXRefObjectContext(ctx, value)
		if err != nil {
			return err
		}
		table.Trailer[key] = compacted
	}
	return ctx.Err()
}

func compactXRefObjectContext(ctx context.Context, object Object) (Object, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch value := object.(type) {
	case Name:
		if value == nil {
			return Name(nil), nil
		}
		copied, err := copyBytesContext(ctx, value)
		return Name(copied), err
	case String:
		if value == nil {
			return String(nil), nil
		}
		copied, err := copyBytesContext(ctx, value)
		return String(copied), err
	case Array:
		if value == nil {
			return Array(nil), nil
		}
		copied := make(Array, len(value))
		for i, item := range value {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			compacted, err := compactXRefObjectContext(ctx, item)
			if err != nil {
				return nil, err
			}
			copied[i] = compacted
		}
		return copied, ctx.Err()
	case Dictionary:
		if value == nil {
			return Dictionary(nil), nil
		}
		copied := make(Dictionary, len(value))
		for key, item := range value {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			compacted, err := compactXRefObjectContext(ctx, item)
			if err != nil {
				return nil, err
			}
			copied[key] = compacted
		}
		return copied, ctx.Err()
	default:
		return object, nil
	}
}

func compactXRefObject(object Object) Object {
	switch value := object.(type) {
	case Name:
		if value == nil {
			return Name(nil)
		}
		copied := make(Name, len(value))
		copy(copied, value)
		return copied
	case String:
		if value == nil {
			return String(nil)
		}
		copied := make(String, len(value))
		copy(copied, value)
		return copied
	case Array:
		if value == nil {
			return Array(nil)
		}
		copied := make(Array, len(value))
		for i, item := range value {
			copied[i] = compactXRefObject(item)
		}
		return copied
	case Dictionary:
		if value == nil {
			return Dictionary(nil)
		}
		copied := make(Dictionary, len(value))
		for key, item := range value {
			copied[key] = compactXRefObject(item)
		}
		return copied
	default:
		return object
	}
}

// normalizeXRefParserOptions keeps XRef stream input bounded before the
// indirect-object parser copies its declared stream payload. The extra 64 KiB
// accommodates normal DEFLATE framing overhead at the maximum decoded budget.
func normalizeXRefParserOptions(opts ParserOptions) ParserOptions {
	if opts.MaxStreamBytes <= 0 || opts.MaxStreamBytes > maxXRefStreamEncodedBytes {
		opts.MaxStreamBytes = maxXRefStreamEncodedBytes
	}
	if opts.Lexer.MaxTokenBytes <= 0 || opts.Lexer.MaxTokenBytes > maxXRefTokenBytes {
		opts.Lexer.MaxTokenBytes = maxXRefTokenBytes
	}
	return opts
}

// ParseXRefStream parses an indirect /Type /XRef stream object. It supports
// direct /Length, no filter or one /FlateDecode filter, and Predictor 1.
func ParseXRefStream(data []byte, opts XRefOptions) (XRefTable, error) {
	return ParseXRefStreamContext(context.Background(), data, opts)
}

// ParseXRefStreamContext parses an XRef stream and observes cancellation
// during object parsing, decompression, entry materialization, and detachment.
func ParseXRefStreamContext(ctx context.Context, data []byte, opts XRefOptions) (XRefTable, error) {
	if ctx == nil {
		return XRefTable{}, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return XRefTable{}, err
	}
	table, err := parseXRefStreamWithExistingContext(ctx, data, opts, nil)
	if err != nil {
		return XRefTable{}, err
	}
	if err := detachXRefTrailerIntegerTokensContext(ctx, &table); err != nil {
		return XRefTable{}, err
	}
	if err := compactXRefTrailerObjectsContext(ctx, &table); err != nil {
		return XRefTable{}, err
	}
	if err := ctx.Err(); err != nil {
		return XRefTable{}, err
	}
	return table, nil
}

// parseXRefStreamWithExisting applies MaxEntries to the combined unique
// object-number set. Existing classic-table entries do not consume the budget
// a second time, but the full supplemental record count remains bounded.
func parseXRefStreamWithExisting(data []byte, opts XRefOptions, existing map[uint32]XRefEntry) (XRefTable, error) {
	return parseXRefStreamWithExistingContext(context.Background(), data, opts, existing)
}

func parseXRefStreamWithExistingContext(ctx context.Context, data []byte, opts XRefOptions, existing map[uint32]XRefEntry) (XRefTable, error) {
	return parseXRefStreamWithLimitsContext(ctx, data, opts, existing, math.MaxUint64)
}

// parseXRefStreamWithLimits separates the unique merged-entry ceiling from the
// maximum number of records this stream may contribute to its revision.
func parseXRefStreamWithLimits(data []byte, opts XRefOptions, existing map[uint32]XRefEntry, maxRecordEntries uint64) (XRefTable, error) {
	return parseXRefStreamWithLimitsContext(context.Background(), data, opts, existing, maxRecordEntries)
}

func parseXRefStreamWithLimitsContext(ctx context.Context, data []byte, opts XRefOptions, existing map[uint32]XRefEntry, maxRecordEntries uint64) (XRefTable, error) {
	if ctx == nil {
		return XRefTable{}, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return XRefTable{}, err
	}
	if opts.MaxEntries <= 0 {
		opts.MaxEntries = 2_000_000
	}
	if maxRecordEntries == math.MaxUint64 {
		maxRecordEntries = uint64(opts.MaxEntries)
	}
	obj, err := ParseIndirectObjectPrefixContext(ctx, data, normalizeXRefParserOptions(opts.Parser))
	if err != nil {
		return XRefTable{}, fmt.Errorf("parse xref stream: %w", err)
	}
	stream, ok := obj.Value.(Stream)
	if !ok {
		return XRefTable{}, fmt.Errorf("startxref object is not a stream")
	}
	typ, ok := stream.Dictionary["Type"].(Name)
	if !ok || !bytes.Equal(typ, []byte("XRef")) {
		return XRefTable{}, fmt.Errorf("indirect stream is not /Type /XRef")
	}
	widths, ok := stream.Dictionary["W"].(Array)
	if !ok || len(widths) != 3 {
		return XRefTable{}, fmt.Errorf("xref stream /W must contain three integers")
	}
	var w [3]int
	totalWidth := 0
	widthTokens := stream.ArrayIntegerTokens["W"]
	for i, value := range widths {
		if err := ctx.Err(); err != nil {
			return XRefTable{}, err
		}
		number, ok := value.(Number)
		exact, tokenOK := uint64(0), false
		if i < len(widthTokens) {
			exact, tokenOK = exactUnsignedIntegerToken(widthTokens[i], 8)
		}
		if !ok || !tokenOK || number < 0 || math.Trunc(float64(number)) != float64(number) || number > 8 || uint64(number) != exact {
			return XRefTable{}, fmt.Errorf("invalid xref stream /W[%d]", i)
		}
		w[i] = int(exact)
		totalWidth += w[i]
	}
	if totalWidth == 0 {
		return XRefTable{}, fmt.Errorf("xref stream /W cannot be all zero")
	}
	size, ok := stream.Dictionary["Size"].(Number)
	sizeToken, tokenOK := stream.IntegerTokens["Size"]
	exactSize, exactOK := exactUnsignedIntegerToken(sizeToken, math.MaxUint32)
	if !ok || !tokenOK || !exactOK || size < 0 || math.Trunc(float64(size)) != float64(size) || size > math.MaxUint32 || uint64(size) != exactSize {
		return XRefTable{}, fmt.Errorf("invalid xref stream /Size")
	}
	index := []uint64{0, uint64(size)}
	if raw, exists := stream.Dictionary["Index"]; exists {
		values, ok := raw.(Array)
		if !ok || len(values) == 0 || len(values)%2 != 0 {
			return XRefTable{}, fmt.Errorf("invalid xref stream /Index")
		}
		index = make([]uint64, len(values))
		indexTokens := stream.ArrayIntegerTokens["Index"]
		for i, value := range values {
			if err := ctx.Err(); err != nil {
				return XRefTable{}, err
			}
			number, ok := value.(Number)
			exact, tokenOK := uint64(0), false
			if i < len(indexTokens) {
				exact, tokenOK = exactUnsignedIntegerToken(indexTokens[i], math.MaxUint32)
			}
			if !ok || !tokenOK || number < 0 || math.Trunc(float64(number)) != float64(number) || number > math.MaxUint32 || uint64(number) != exact {
				return XRefTable{}, fmt.Errorf("invalid xref stream /Index[%d]", i)
			}
			index[i] = exact
		}
	}
	// Validate the declared object-number ranges before decoding the stream.
	// Duplicate detection during materialization remains as a defensive check,
	// but malformed /Index metadata must not force Flate work first.
	type indexRange struct {
		start uint64
		end   uint64
	}
	ranges := make([]indexRange, 0, len(index)/2)
	entryCount := uint64(0)
	for i := 0; i < len(index); i += 2 {
		if err := ctx.Err(); err != nil {
			return XRefTable{}, err
		}
		rangeEnd := index[i] + index[i+1]
		if rangeEnd > uint64(math.MaxUint32)+1 {
			return XRefTable{}, fmt.Errorf("xref stream Index range overflow")
		}
		if rangeEnd > uint64(size) {
			return XRefTable{}, fmt.Errorf("xref stream Index range [%d,%d) exceeds /Size %d", index[i], rangeEnd, uint64(size))
		}
		entryCount += index[i+1]
		if entryCount > maxRecordEntries {
			return XRefTable{}, fmt.Errorf("%w: xref stream record budget exceeds %d", ErrResourceLimit, maxRecordEntries)
		}
		if index[i+1] != 0 {
			ranges = append(ranges, indexRange{start: index[i], end: rangeEnd})
		}
	}
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].start == ranges[j].start {
			return ranges[i].end < ranges[j].end
		}
		return ranges[i].start < ranges[j].start
	})
	for i := 1; i < len(ranges); i++ {
		if ranges[i].start < ranges[i-1].end {
			return XRefTable{}, fmt.Errorf("overlapping xref stream /Index ranges [%d,%d) and [%d,%d)", ranges[i-1].start, ranges[i-1].end, ranges[i].start, ranges[i].end)
		}
	}
	if err := ctx.Err(); err != nil {
		return XRefTable{}, err
	}
	remainingUniqueBudget := opts.MaxEntries - len(existing)
	if remainingUniqueBudget < 0 {
		return XRefTable{}, fmt.Errorf("%w: combined xref entry budget exceeds %d", ErrResourceLimit, opts.MaxEntries)
	}
	var newEntryCount uint64
	for _, indexRange := range ranges {
		for objectNumber := indexRange.start; objectNumber < indexRange.end; objectNumber++ {
			if objectNumber&1023 == 0 {
				if err := ctx.Err(); err != nil {
					return XRefTable{}, err
				}
			}
			if _, alreadyPresent := existing[uint32(objectNumber)]; alreadyPresent {
				continue
			}
			newEntryCount++
			if newEntryCount > uint64(remainingUniqueBudget) {
				return XRefTable{}, fmt.Errorf("%w: combined xref entry budget exceeds %d", ErrResourceLimit, opts.MaxEntries)
			}
		}
	}
	if entryCount > uint64(maxXRefStreamDecodedBytes)/uint64(totalWidth) {
		return XRefTable{}, fmt.Errorf("%w: xref stream decoded data budget exceeds %d bytes", ErrResourceLimit, maxXRefStreamDecodedBytes)
	}
	expectedDecodedBytes := int64(entryCount * uint64(totalWidth))
	decoded, err := decodeXRefStreamDataContext(ctx, stream, expectedDecodedBytes)
	if err != nil {
		return XRefTable{}, err
	}
	if entryCount > uint64(len(decoded))/uint64(totalWidth) || entryCount*uint64(totalWidth) != uint64(len(decoded)) {
		return XRefTable{}, fmt.Errorf("xref stream data length mismatch")
	}
	result := XRefTable{
		Entries:              make(map[uint32]XRefEntry, int(entryCount)),
		Trailer:              make(Dictionary),
		TrailerIntegerTokens: stream.IntegerTokens,
		Offset:               obj.Offset,
	}
	for key, value := range stream.Dictionary {
		switch key {
		case "Type", "W", "Index", "Length", "Filter", "DecodeParms":
			continue
		}
		result.Trailer[key] = value
	}
	position := 0
	for pair := 0; pair < len(index); pair += 2 {
		if err := ctx.Err(); err != nil {
			return XRefTable{}, err
		}
		for item := uint64(0); item < index[pair+1]; item++ {
			if item&1023 == 0 {
				if err := ctx.Err(); err != nil {
					return XRefTable{}, err
				}
			}
			fields := [3]uint64{}
			for field := 0; field < 3; field++ {
				if w[field] == 0 {
					if field == 0 {
						fields[field] = 1
					}
					continue
				}
				for b := 0; b < w[field]; b++ {
					fields[field] = fields[field]<<8 | uint64(decoded[position])
					position++
				}
			}
			entry := XRefEntry{}
			switch fields[0] {
			case 0:
				if fields[1] > math.MaxUint32 || fields[1] >= uint64(size) {
					return XRefTable{}, fmt.Errorf("free-list next object %d exceeds xref stream /Size %d", fields[1], uint64(size))
				}
				if fields[2] > math.MaxUint16 {
					return XRefTable{}, fmt.Errorf("free generation overflow")
				}
				entry = XRefEntry{Kind: XRefFree, Offset: fields[1], Generation: uint16(fields[2])}
			case 1:
				if fields[2] > math.MaxUint16 {
					return XRefTable{}, fmt.Errorf("generation overflow")
				}
				entry = XRefEntry{Kind: XRefInUse, Offset: fields[1], Generation: uint16(fields[2])}
			case 2:
				if fields[1] == 0 {
					return XRefTable{}, fmt.Errorf("compressed entry references reserved object 0 as its object stream")
				}
				if fields[1] >= uint64(size) {
					return XRefTable{}, fmt.Errorf("compressed entry object-stream number %d exceeds xref stream /Size %d", fields[1], uint64(size))
				}
				if fields[1] > math.MaxUint32 || fields[2] > math.MaxUint32 {
					return XRefTable{}, fmt.Errorf("compressed entry overflow")
				}
				entry = XRefEntry{Kind: XRefCompressed, ObjectStream: uint32(fields[1]), ObjectStreamIndex: uint32(fields[2])}
			default:
				return XRefTable{}, fmt.Errorf("unsupported xref entry type %d", fields[0])
			}
			objectNumber := uint32(index[pair] + item)
			if objectNumber == 0 && (entry.Kind != XRefFree || entry.Generation != math.MaxUint16) {
				return XRefTable{}, fmt.Errorf("xref stream object 0 must be free with generation %d", uint16(math.MaxUint16))
			}
			if _, exists := result.Entries[objectNumber]; exists {
				return XRefTable{}, fmt.Errorf("duplicate xref stream object number %d", objectNumber)
			}
			result.Entries[objectNumber] = entry
		}
	}
	if err := ctx.Err(); err != nil {
		return XRefTable{}, err
	}
	return result, nil
}

func decodeXRefStreamData(stream Stream, maxDecodedBytes int64) ([]byte, error) {
	return decodeXRefStreamDataContext(context.Background(), stream, maxDecodedBytes)
}

func decodeXRefStreamDataContext(ctx context.Context, stream Stream, maxDecodedBytes int64) ([]byte, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if maxDecodedBytes < 0 || maxDecodedBytes > maxXRefStreamDecodedBytes {
		return nil, fmt.Errorf("%w: invalid xref stream decoded data budget %d", ErrResourceLimit, maxDecodedBytes)
	}
	filter, exists := stream.Dictionary["Filter"]
	if !exists {
		if _, hasParams := stream.Dictionary["DecodeParms"]; hasParams {
			return nil, fmt.Errorf("xref stream /DecodeParms requires a /Filter")
		}
		if int64(len(stream.Data)) > maxDecodedBytes {
			return nil, fmt.Errorf("%w: xref stream exceeds decoded data budget %d", ErrResourceLimit, maxDecodedBytes)
		}
		// The parsed stream already owns an immutable byte slice for this
		// decode operation. Reuse it rather than duplicating up to the full
		// decoded-data allowance in memory.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return stream.Data, nil
	}
	var filterName Name
	switch value := filter.(type) {
	case Name:
		filterName = value
	case Array:
		if len(value) != 1 {
			return nil, fmt.Errorf("xref stream supports only a single /FlateDecode filter")
		}
		var ok bool
		filterName, ok = value[0].(Name)
		if !ok {
			return nil, fmt.Errorf("xref stream /Filter array must contain /FlateDecode")
		}
	default:
		return nil, fmt.Errorf("xref stream supports only a single /FlateDecode filter")
	}
	if !bytes.Equal(filterName, []byte("FlateDecode")) {
		return nil, fmt.Errorf("xref stream supports only a single /FlateDecode filter")
	}
	if params, exists := stream.Dictionary["DecodeParms"]; exists {
		var dict Dictionary
		switch value := params.(type) {
		case Dictionary:
			dict = value
		case Array:
			if len(value) != 1 {
				return nil, fmt.Errorf("xref stream /DecodeParms array must contain one entry")
			}
			switch entry := value[0].(type) {
			case Dictionary:
				dict = entry
			case Null:
				// Null means that the sole filter has no non-default parameters.
			default:
				return nil, fmt.Errorf("xref stream /DecodeParms array entry must be a dictionary or null")
			}
		case Null:
			// A null parameter value is equivalent to omitted default parameters.
		default:
			return nil, fmt.Errorf("xref DecodeParms must be a dictionary or one-entry array")
		}
		if dict != nil {
			if predictor, exists := dict["Predictor"]; exists {
				number, ok := predictor.(Number)
				token, tokenOK := stream.NestedIntegerTokens["DecodeParms.Predictor"]
				exact, exactOK := exactUnsignedIntegerToken(token, 1)
				if !ok || !tokenOK || !exactOK || number != 1 || exact != 1 {
					return nil, fmt.Errorf("xref stream predictors other than integer 1 are unsupported")
				}
			}
		}
	}
	encoded := bytes.NewReader(stream.Data)
	reader, err := zlib.NewReader(&contextReader{ctx: ctx, reader: encoded})
	if err != nil {
		return nil, fmt.Errorf("open FlateDecode xref stream: %w", err)
	}
	decoded, readErr := readXRefStreamBoundedContext(ctx, reader, maxDecodedBytes)
	closeErr := reader.Close()
	if readErr != nil {
		return nil, fmt.Errorf("decode xref stream: %w", readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close FlateDecode xref stream: %w", closeErr)
	}
	if encoded.Len() != 0 {
		return nil, fmt.Errorf("xref stream contains %d trailing bytes after FlateDecode data", encoded.Len())
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return decoded, nil
}

// ParseXRefTable parses a traditional xref table beginning at data's first
// non-whitespace token. XRef streams and /Prev chaining are handled separately.
func ParseXRefTable(data []byte, opts XRefOptions) (XRefTable, error) {
	return ParseXRefTableContext(context.Background(), data, opts)
}

// ParseXRefTableContext parses a classic XRef table while observing cancellation
// during tokenization, entry traversal, trailer parsing, and detachment.
func ParseXRefTableContext(ctx context.Context, data []byte, opts XRefOptions) (XRefTable, error) {
	if ctx == nil {
		return XRefTable{}, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return XRefTable{}, err
	}
	// Classic XRef subsections and their trailer contain untrusted metadata
	// too. Apply the same token ceiling used by XRef stream dictionaries.
	opts.Parser = normalizeXRefParserOptions(opts.Parser)
	if opts.MaxEntries <= 0 {
		opts.MaxEntries = 2_000_000
	}
	lexer := NewLexer(data, opts.Parser.Lexer)
	first, err := lexer.NextContext(ctx)
	if err != nil {
		return XRefTable{}, err
	}
	if first.Kind != TokenKeyword || !bytes.Equal(first.Raw, []byte("xref")) {
		return XRefTable{}, fmt.Errorf("expected xref keyword at byte %d", first.Offset)
	}
	result := XRefTable{Entries: make(map[uint32]XRefEntry), Offset: first.Offset}
	for {
		tok, err := lexer.NextContext(ctx)
		if err != nil {
			return XRefTable{}, err
		}
		if tok.Kind == TokenKeyword && bytes.Equal(tok.Raw, []byte("trailer")) {
			result.TrailerOffset = tok.Offset
			parser := NewParser(data[tok.End:], opts.Parser)
			parser.ctx = ctx
			value, parseErr := parser.parse(0)
			if parseErr != nil {
				return XRefTable{}, fmt.Errorf("trailer at byte %d: %w", tok.Offset, parseErr)
			}
			trailer, ok := value.(Dictionary)
			if !ok {
				return XRefTable{}, fmt.Errorf("trailer at byte %d must be a dictionary", tok.Offset)
			}
			result.Trailer = trailer
			result.TrailerIntegerTokens = parser.topLevelIntegerTokens
			// When /Size is present, every classic-table object number must
			// belong to the declared cross-reference namespace. Keep the key
			// optional here for compatibility with callers parsing partial
			// table fragments, but reject malformed values and out-of-range
			// subsection records.
			if rawSize, exists := trailer["Size"]; exists {
				size, ok := rawSize.(Number)
				sizeToken, tokenOK := result.TrailerIntegerTokens["Size"]
				exactSize, exactOK := exactUnsignedIntegerToken(sizeToken, math.MaxUint32)
				if !ok || !tokenOK || !exactOK || size < 0 || math.Trunc(float64(size)) != float64(size) || size > math.MaxUint32 || uint64(size) != exactSize {
					return XRefTable{}, fmt.Errorf("invalid trailer /Size")
				}
				for objectNumber := range result.Entries {
					if err := ctx.Err(); err != nil {
						return XRefTable{}, err
					}
					if uint64(objectNumber) >= uint64(size) {
						return XRefTable{}, fmt.Errorf("xref object number %d exceeds trailer /Size %d", objectNumber, uint64(size))
					}
				}
				for objectNumber, entry := range result.Entries {
					if err := ctx.Err(); err != nil {
						return XRefTable{}, err
					}
					if entry.Kind == XRefFree && entry.Offset >= uint64(size) {
						return XRefTable{}, fmt.Errorf("xref free-list next object %d for object %d exceeds trailer /Size %d", entry.Offset, objectNumber, uint64(size))
					}
				}
			}
			if err := detachXRefTrailerIntegerTokensContext(ctx, &result); err != nil {
				return XRefTable{}, err
			}
			if err := compactXRefTrailerObjectsContext(ctx, &result); err != nil {
				return XRefTable{}, err
			}
			if err := ctx.Err(); err != nil {
				return XRefTable{}, err
			}
			return result, nil
		}
		startObject, parseErr := parseXRefUint32Token(tok)
		if parseErr != nil {
			return XRefTable{}, fmt.Errorf("expected xref subsection start or trailer at byte %d: %w", tok.Offset, parseErr)
		}
		countToken, err := lexer.NextContext(ctx)
		if err != nil {
			return XRefTable{}, err
		}
		count, parseErr := parseXRefUint32Token(countToken)
		if parseErr != nil {
			return XRefTable{}, fmt.Errorf("invalid xref subsection count at byte %d: %w", countToken.Offset, parseErr)
		}
		if count > uint64(opts.MaxEntries) {
			return XRefTable{}, fmt.Errorf("%w: xref subsection count exceeds entry budget %d", ErrResourceLimit, opts.MaxEntries)
		}
		if startObject+count > uint64(math.MaxUint32)+1 {
			return XRefTable{}, fmt.Errorf("xref subsection object range overflows uint32 at byte %d", tok.Offset)
		}
		if uint64(len(result.Entries))+count > uint64(opts.MaxEntries) {
			return XRefTable{}, fmt.Errorf("%w: xref entry budget exceeds %d", ErrResourceLimit, opts.MaxEntries)
		}
		for i := uint64(0); i < count; i++ {
			if i&1023 == 0 {
				if err := ctx.Err(); err != nil {
					return XRefTable{}, err
				}
			}
			offsetToken, e := lexer.NextContext(ctx)
			if e != nil {
				return XRefTable{}, e
			}
			generationToken, e := lexer.NextContext(ctx)
			if e != nil {
				return XRefTable{}, e
			}
			statusToken, e := lexer.NextContext(ctx)
			if e != nil {
				return XRefTable{}, e
			}
			offsetRaw := offsetToken.Raw
			if len(offsetRaw) > 0 && offsetRaw[0] == '+' {
				offsetRaw = offsetRaw[1:]
			}
			// Reject oversized spellings before integer classification scans
			// the token or consults its float64 representation.
			if offsetToken.Kind != TokenNumber || len(offsetRaw) == 0 || len(offsetRaw) > 20 {
				return XRefTable{}, fmt.Errorf("invalid xref offset at byte %d: decimal token exceeds uint64 width", offsetToken.Offset)
			}
			offsetInteger, integerErr := isIntegerTokenContext(ctx, offsetToken)
			if integerErr != nil {
				return XRefTable{}, integerErr
			}
			if !offsetInteger || offsetToken.Number < 0 {
				return XRefTable{}, fmt.Errorf("invalid xref offset at byte %d", offsetToken.Offset)
			}
			offset, e := strconv.ParseUint(string(offsetRaw), 10, 64)
			if e != nil {
				return XRefTable{}, fmt.Errorf("invalid xref offset at byte %d: %w", offsetToken.Offset, e)
			}
			if bytes.Equal(statusToken.Raw, []byte("f")) && offset > math.MaxUint32 {
				return XRefTable{}, fmt.Errorf("free-list next object %d exceeds uint32 object-number range", offset)
			}
			generationInteger, integerErr := isIntegerTokenContext(ctx, generationToken)
			if integerErr != nil {
				return XRefTable{}, integerErr
			}
			if !generationInteger || generationToken.Number < 0 || generationToken.Number > math.MaxUint16 {
				return XRefTable{}, fmt.Errorf("invalid xref generation at byte %d", generationToken.Offset)
			}
			entry := XRefEntry{Offset: offset, Generation: uint16(generationToken.Number)}
			if statusToken.Kind != TokenKeyword {
				return XRefTable{}, fmt.Errorf("invalid xref entry status at byte %d", statusToken.Offset)
			}
			switch {
			case bytes.Equal(statusToken.Raw, []byte("n")):
				entry.Kind = XRefInUse
			case bytes.Equal(statusToken.Raw, []byte("f")):
				entry.Kind = XRefFree
			default:
				return XRefTable{}, fmt.Errorf("invalid xref entry status at byte %d", statusToken.Offset)
			}
			objectNumber := uint32(startObject + i)
			if objectNumber == 0 && (entry.Kind != XRefFree || entry.Generation != math.MaxUint16) {
				return XRefTable{}, fmt.Errorf("classic xref object 0 must be free with generation %d", uint16(math.MaxUint16))
			}
			if _, exists := result.Entries[objectNumber]; exists {
				return XRefTable{}, fmt.Errorf("duplicate xref object number %d", objectNumber)
			}
			result.Entries[objectNumber] = entry
		}
	}
}

// contextReader checks cancellation between bounded reads performed by the
// stream decoder. The underlying PDF stream is already resident in memory, but
// decompression must still stop promptly when the caller cancels.
type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.reader.Read(p)
	if ctxErr := r.ctx.Err(); ctxErr != nil {
		return n, ctxErr
	}
	return n, err
}

// ReadByte makes contextReader an io.ByteReader so zlib/flate can consume
 // exactly the compressed member without a bufio.Reader reading ahead into
 // trailing bytes. That preserves the decoder's ability to reject bytes
 // after the zlib checksum.
func (r *contextReader) ReadByte() (byte, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	var value byte
	var err error
	if reader, ok := r.reader.(io.ByteReader); ok {
		value, err = reader.ReadByte()
	} else {
		var buffer [1]byte
		_, err = io.ReadFull(r.reader, buffer[:])
		value = buffer[0]
	}
	if ctxErr := r.ctx.Err(); ctxErr != nil {
		return 0, ctxErr
	}
	return value, err
}

func readXRefStreamBoundedContext(ctx context.Context, reader io.Reader, maxBytes int64) ([]byte, error) {
	if maxBytes < 0 || maxBytes > maxXRefStreamDecodedBytes {
		return nil, fmt.Errorf("%w: invalid xref stream decoded data budget %d", ErrResourceLimit, maxBytes)
	}
	const chunkSize = 32 << 10
	buffer := make([]byte, chunkSize)
	decoded := make([]byte, 0, min(int64(chunkSize), maxBytes))
	emptyReads := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := reader.Read(buffer)
		if n > 0 {
			emptyReads = 0
			if int64(len(decoded))+int64(n) > maxBytes {
				return nil, fmt.Errorf("%w: xref stream exceeds decoded data budget %d", ErrResourceLimit, maxBytes)
			}
			decoded = append(decoded, buffer[:n]...)
		}
		if err != nil {
			if err == io.EOF {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return nil, ctxErr
				}
				return decoded, nil
			}
			return nil, err
		}
		if n == 0 {
			emptyReads++
			if emptyReads >= 100 {
				return nil, io.ErrNoProgress
			}
		}
	}
}

// isXRefIntegerToken retains the classic xref parser's context-free token
// validation. Context-aware table parsing uses isIntegerTokenContext instead.
func isXRefIntegerToken(tok Token) bool {
	if tok.Kind != TokenNumber {
		return false
	}
	raw := tok.Raw
	if len(raw) > 0 && raw[0] == '+' {
		raw = raw[1:]
	}
	return len(raw) > 0 && len(raw) <= 20 && math.Trunc(tok.Number) == tok.Number && bytes.IndexByte(raw, '.') < 0
}

// parseXRefUint32Token parses an unsigned integer from its original decimal
// token bytes. The float64 value is deliberately not used for conversion:
// large integer tokens may already have lost precision by that point.
func parseXRefUint32Token(tok Token) (uint64, error) {
	if tok.Kind != TokenNumber || len(tok.Raw) == 0 || len(tok.Raw) > 11 {
		return 0, fmt.Errorf("expected an unsigned integer token")
	}
	raw := tok.Raw
	if raw[0] == '+' {
		raw = raw[1:]
	}
	if len(raw) == 0 || len(raw) > 10 || bytes.IndexByte(raw, '.') >= 0 {
		return 0, fmt.Errorf("unsigned 32-bit integer token exceeds decimal width")
	}
	value, err := strconv.ParseUint(string(raw), 10, 32)
	if err != nil {
		return 0, fmt.Errorf("unsigned 32-bit integer out of range: %w", err)
	}
	return value, nil
}

func parseXRefUint64Token(tok Token) (uint64, error) {
	if tok.Kind != TokenNumber || len(tok.Raw) == 0 || len(tok.Raw) > 21 || tok.Raw[0] == '-' {
		return 0, fmt.Errorf("expected an unsigned integer token")
	}
	raw := tok.Raw
	if raw[0] == '+' {
		raw = raw[1:]
	}
	if len(raw) == 0 || len(raw) > 20 || bytes.IndexByte(raw, '.') >= 0 {
		return 0, fmt.Errorf("unsigned 64-bit integer token exceeds decimal width")
	}
	value, err := strconv.ParseUint(string(raw), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("unsigned 64-bit integer out of range: %w", err)
	}
	return value, nil
}
