package syntax

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"io"
	"math"
)

// ObjectStreamOptions bounds decompression and member parsing for an /ObjStm.
type ObjectStreamOptions struct {
	Parser          ParserOptions
	MaxObjects      int
	MaxDecodedBytes int64
}

// normalizeObjectStreamOptions applies safe defaults before any metadata
// validation, including callers that invoke the preflight helper directly.
const (
	maxObjectStreamMembers                 = 1 << 20
	maxObjectStreamHeaderTokenBytes         = 128
)

func normalizeObjectStreamOptions(opts ObjectStreamOptions) ObjectStreamOptions {
	if opts.MaxObjects <= 0 {
		opts.MaxObjects = 100000
	}
	// Caller configuration may lower the member limit, but must not remove
	// the absolute ceiling on header-index and duplicate-detection memory.
	if opts.MaxObjects > maxObjectStreamMembers {
		opts.MaxObjects = maxObjectStreamMembers
	}
	if opts.MaxDecodedBytes <= 0 {
		opts.MaxDecodedBytes = 64 << 20
	}
	return opts
}

// parseObjectStream extracts one member and verifies its xref index and object number.
func parseObjectStream(stream Stream, expectedNumber uint32, expectedIndex uint32, opts ObjectStreamOptions) (Object, error) {
	opts = normalizeObjectStreamOptions(opts)
	if _, _, err := validateObjectStreamMetadata(stream, expectedIndex, opts); err != nil {
		return nil, err
	}
	decoded, err := decodeObjectStreamData(stream, opts.MaxDecodedBytes)
	if err != nil {
		return nil, err
	}
	return parseObjectStreamDecoded(stream, decoded, expectedNumber, expectedIndex, opts)
}

// validateObjectStreamMetadata rejects invalid /ObjStm declarations before
// allocating decoded stream data. The decoded /First boundary is checked later.
func validateObjectStreamMetadata(stream Stream, expectedIndex uint32, opts ObjectStreamOptions) (uint64, uint64, error) {
	opts = normalizeObjectStreamOptions(opts)
	typ, ok := stream.Dictionary["Type"].(Name)
	if !ok || !bytes.Equal(typ, []byte("ObjStm")) {
		return 0, 0, fmt.Errorf("object stream must have /Type /ObjStm")
	}
	n, ok := objectStreamInteger(stream, "N")
	if !ok || n == 0 {
		return 0, 0, fmt.Errorf("invalid object stream /N")
	}
	if n > uint64(opts.MaxObjects) {
		return 0, 0, fmt.Errorf("%w: object stream /N %d exceeds object budget %d", ErrResourceLimit, n, opts.MaxObjects)
	}
	first, ok := objectStreamInteger(stream, "First")
	if !ok {
		return 0, 0, fmt.Errorf("invalid object stream /First")
	}
	if uint64(expectedIndex) >= n {
		return 0, 0, fmt.Errorf("object stream index %d exceeds /N %d", expectedIndex, n)
	}
	// Each member needs at least two one-byte integer tokens and a separator.
	// Reject impossible declarations before decompression or per-member work.
	if n > (first+1)/4 {
		return 0, 0, fmt.Errorf("object stream /N %d cannot fit in /First %d bytes", n, first)
	}
	return n, first, nil
}

func parseObjectStreamDecoded(stream Stream, decoded []byte, expectedNumber uint32, expectedIndex uint32, opts ObjectStreamOptions) (Object, error) {
	return parseObjectStreamDecodedContext(context.Background(), stream, decoded, expectedNumber, expectedIndex, opts)
}

// objectStreamHeader is an immutable index into one decoded /ObjStm payload.
// Its two uint32 slices retain at most 8 bytes per declared member; /N is
// bounded by ObjectStreamOptions.MaxObjects before either slice is allocated.
type objectStreamHeader struct {
	first       uint64
	dataLength  uint64
	numbers     []uint32
	offsets     []uint32
}

// parseObjectStreamHeaderContext validates and indexes every /ObjStm header
// pair once. The returned index is safe for concurrent read-only use.
func parseObjectStreamHeaderContext(ctx context.Context, stream Stream, decoded []byte, opts ObjectStreamOptions) (*objectStreamHeader, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	opts = normalizeObjectStreamOptions(opts)
	n, first, err := validateObjectStreamMetadata(stream, 0, opts)
	if err != nil {
		return nil, err
	}
	if int64(len(decoded)) > opts.MaxDecodedBytes {
		return nil, fmt.Errorf("%w: decoded object stream exceeds %d-byte budget", ErrResourceLimit, opts.MaxDecodedBytes)
	}
	if first > uint64(len(decoded)) {
		return nil, fmt.Errorf("object stream /First exceeds decoded data")
	}
	// Metadata validation is deliberately allocation-free. Recheck cancellation
	// after it and immediately before allocating the bounded header indexes.
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	index := &objectStreamHeader{
		first:      first,
		dataLength: uint64(len(decoded)) - first,
		numbers:    make([]uint32, int(n)),
		offsets:    make([]uint32, int(n)),
	}
	// Header entries are unsigned 32-bit integers. Keep their lexical token
	// spelling small even when a caller configures a much larger general
	// parser token limit: strconv.ParseFloat converts numeric token bytes to a
	// string, so an attacker-controlled run of leading zeroes could otherwise
	// add a large transient allocation outside the retained-index budget.
	lexerOptions := opts.Parser.Lexer
	if lexerOptions.MaxTokenBytes <= 0 || lexerOptions.MaxTokenBytes > maxObjectStreamHeaderTokenBytes {
		lexerOptions.MaxTokenBytes = maxObjectStreamHeaderTokenBytes
	}
	headerLexer := NewLexer(decoded[:int(first)], lexerOptions)
	seenNumbers := make(map[uint32]struct{})
	var previousOffset uint64
	for i := uint64(0); i < n; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		numberToken, err := headerLexer.NextContext(ctx)
		if err != nil {
			return nil, fmt.Errorf("object stream header number %d: %w", i, err)
		}
		offsetToken, err := headerLexer.NextContext(ctx)
		if err != nil {
			return nil, fmt.Errorf("object stream header offset %d: %w", i, err)
		}
		numberValue, numberOK := exactUnsignedIntegerToken(numberToken, math.MaxUint32)
		if !numberOK || numberValue == 0 || numberToken.Number <= 0 || uint64(numberToken.Number) != numberValue {
			return nil, fmt.Errorf("invalid object stream member number at index %d", i)
		}
		offsetValue, offsetOK := exactUnsignedIntegerToken(offsetToken, math.MaxUint32)
		if !offsetOK || uint64(offsetToken.Number) != offsetValue {
			return nil, fmt.Errorf("invalid object stream member offset at index %d", i)
		}
		number := uint32(numberValue)
		if _, exists := seenNumbers[number]; exists {
			return nil, fmt.Errorf("duplicate object number %d in object stream header", number)
		}
		seenNumbers[number] = struct{}{}

		if i == 0 && offsetValue != 0 {
			return nil, fmt.Errorf("first object stream member offset must be zero")
		}
		if i > 0 && offsetValue <= previousOffset {
			return nil, fmt.Errorf("object stream member offsets are not strictly increasing")
		}
		if offsetValue >= index.dataLength {
			return nil, fmt.Errorf("object stream member offset does not identify a non-empty data range")
		}
		index.numbers[int(i)] = number
		index.offsets[int(i)] = uint32(offsetValue)
		previousOffset = offsetValue
	}
	trailing, err := headerLexer.NextContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("object stream header trailer: %w", err)
	}
	if trailing.Kind != TokenEOF {
		return nil, fmt.Errorf("object stream header contains more than /N pairs")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return index, nil
}

// parseObjectStreamMemberContext parses one member using a previously
// validated immutable header index.
func parseObjectStreamMemberContext(ctx context.Context, decoded []byte, header *objectStreamHeader, expectedNumber uint32, expectedIndex uint32, opts ObjectStreamOptions) (Object, error) {
	return parseObjectStreamMemberWithAllocationLeaseContext(ctx, decoded, header, expectedNumber, expectedIndex, opts, nil)
}

func parseObjectStreamMemberWithAllocationLeaseContext(ctx context.Context, decoded []byte, header *objectStreamHeader, expectedNumber uint32, expectedIndex uint32, opts ObjectStreamOptions, lease *parserAllocationLease) (Object, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if header == nil || uint64(expectedIndex) >= uint64(len(header.numbers)) {
		return nil, fmt.Errorf("object stream index %d exceeds indexed header", expectedIndex)
	}
	if header.first > uint64(len(decoded)) || header.dataLength != uint64(len(decoded))-header.first {
		return nil, fmt.Errorf("object stream header index does not match decoded data")
	}
	if header.numbers[int(expectedIndex)] != expectedNumber {
		return nil, fmt.Errorf("object stream index %d contains object %d, want %d", expectedIndex, header.numbers[int(expectedIndex)], expectedNumber)
	}
	start := header.first + uint64(header.offsets[int(expectedIndex)])
	end := uint64(len(decoded))
	if uint64(expectedIndex)+1 < uint64(len(header.offsets)) {
		end = header.first + uint64(header.offsets[int(expectedIndex)+1])
	}
	if start >= end || end > uint64(len(decoded)) {
		return nil, fmt.Errorf("invalid object stream member range")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	value, err := parseObjectContextWithAllocationLease(ctx, decoded[int(start):int(end)], normalizeObjectStreamOptions(opts).Parser, lease)
	if err != nil {
		return nil, fmt.Errorf("parse compressed object %d: %w", expectedNumber, err)
	}
	// ParseObjectContext checks cancellation before returning its value. Check
	// once more at this layer so cancellation during the wrapper's finalization
	// cannot publish a completed compressed member.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return value, nil
}

// parseObjectStreamDecodedContext checks cancellation while validating the
// bounded object-stream header and immediately before parsing the selected member.
func parseObjectStreamDecodedContext(ctx context.Context, stream Stream, decoded []byte, expectedNumber uint32, expectedIndex uint32, opts ObjectStreamOptions) (Object, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	opts = normalizeObjectStreamOptions(opts)
	if _, _, err := validateObjectStreamMetadata(stream, expectedIndex, opts); err != nil {
		return nil, err
	}
	header, err := parseObjectStreamHeaderContext(ctx, stream, decoded, opts)
	if err != nil {
		return nil, err
	}
	return parseObjectStreamMemberContext(ctx, decoded, header, expectedNumber, expectedIndex, opts)
}

func objectStreamInteger(stream Stream, key string) (uint64, bool) {
	value, ok := stream.Dictionary[key].(Number)
	if !ok || value < 0 || math.Trunc(float64(value)) != float64(value) || float64(value) > float64(math.MaxUint32) {
		return 0, false
	}
	if stream.IntegerTokens != nil {
		token, exists := stream.IntegerTokens[key]
		if !exists {
			return 0, false
		}
		exact, exactOK := exactUnsignedIntegerToken(token, math.MaxUint32)
		if !exactOK || uint64(value) != exact {
			return 0, false
		}
		return exact, true
	}
	// A nil token map is reserved for Stream values assembled by callers,
	// which have no original PDF spelling to validate.
	return uint64(value), true
}

func decodeObjectStreamData(stream Stream, maxBytes int64) ([]byte, error) {
	return decodeObjectStreamDataContext(context.Background(), stream, maxBytes)
}

// decodeObjectStreamDataContext decodes an object stream while observing
// cancellation between bounded output reads.
func decodeObjectStreamDataContext(ctx context.Context, stream Stream, maxBytes int64) ([]byte, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if maxBytes < 0 || maxBytes > int64(^uint(0)>>1) {
		return nil, fmt.Errorf("invalid decoded object stream budget %d", maxBytes)
	}
	filter, exists := stream.Dictionary["Filter"]
	params, hasParams := stream.Dictionary["DecodeParms"]
	if !exists {
		if hasParams {
			return nil, fmt.Errorf("object stream /DecodeParms requires a /Filter")
		}
		if int64(len(stream.Data)) > maxBytes {
			return nil, fmt.Errorf("%w: object stream exceeds decoded byte budget %d", ErrResourceLimit, maxBytes)
		}
		// Unfiltered streams are returned directly. Observe cancellation after
		// all filter and byte-budget validation, immediately before exposing data.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return stream.Data, nil
	}
	var name Name
	switch value := filter.(type) {
	case Name:
		name = value
	case Array:
		// /Filter permits an array even when it contains only one filter.
		// Supporting exactly one entry preserves the single-filter boundary.
		if len(value) != 1 {
			return nil, fmt.Errorf("object stream supports only a single /FlateDecode filter")
		}
		var ok bool
		name, ok = value[0].(Name)
		if !ok {
			return nil, fmt.Errorf("object stream /Filter array must contain /FlateDecode")
		}
	default:
		return nil, fmt.Errorf("object stream supports only a single /FlateDecode filter")
	}
	if !bytes.Equal(name, []byte("FlateDecode")) {
		return nil, fmt.Errorf("object stream supports only a single /FlateDecode filter")
	}
	if hasParams {
		var dict Dictionary
		switch value := params.(type) {
		case Dictionary:
			dict = value
		case Array:
			// Some producers retain array form when /Filter is an array of
			// one item. Its sole parameter entry must match that filter.
			if len(value) != 1 {
				return nil, fmt.Errorf("object stream /DecodeParms array must contain one entry")
			}
			switch entry := value[0].(type) {
			case Dictionary:
				dict = entry
			case Null:
				// Null means that the sole filter has no non-default parameters.
			default:
				return nil, fmt.Errorf("object stream /DecodeParms array entry must be a dictionary or null")
			}
		case Null:
			// A null parameter value is equivalent to omitted default parameters.
		default:
			return nil, fmt.Errorf("object stream /DecodeParms must be a dictionary or one-entry array")
		}
		if dict != nil {
			if _, exists := dict["EarlyChange"]; exists {
				return nil, fmt.Errorf("object stream /DecodeParms /EarlyChange requires LZWDecode")
			}
			if predictor, exists := dict["Predictor"]; exists {
				number, ok := predictor.(Number)
				if !ok || number != 1 {
					return nil, fmt.Errorf("object stream predictors other than 1 are unsupported")
				}
				// Parsed PDF streams retain the original nested numeric token.
				// Check it as well as the float64 value so a fractional spelling
				// that rounds to 1 cannot bypass the supported-predictor boundary.
				if stream.IntegerTokens != nil {
					token, exists := stream.NestedIntegerTokens["DecodeParms.Predictor"]
					exact, exactOK := exactUnsignedIntegerToken(token, 1)
					if !exists || !exactOK || exact != 1 {
						return nil, fmt.Errorf("object stream /DecodeParms /Predictor must be the exact integer 1")
					}
				}
			}
		}
	}
	// Filter and parameter validation above is allocation-free. Recheck
	// cancellation immediately before initializing the decompressor state.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	encoded := bytes.NewReader(stream.Data)
	reader, err := zlib.NewReader(encoded)
	// Decoder initialization can fail while the caller is being canceled.
	// Cancellation observed after that call takes precedence over its format
	// error, just as it does after decoder reads and finalization.
	if ctxErr := ctx.Err(); ctxErr != nil {
		if reader != nil {
			_ = reader.Close()
		}
		return nil, ctxErr
	}
	if err != nil {
		return nil, fmt.Errorf("open object stream FlateDecode: %w", err)
	}

	decoded, readErr := readObjectStreamBoundedContext(ctx, reader, maxBytes)
	closeErr := reader.Close()
	// Closing the decoder is part of finalization. Cancellation may arrive
	// while Close runs, including when decoding already produced an error.
	// Observe it before publishing either the read or close diagnostic.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if readErr != nil {
		return nil, fmt.Errorf("decode object stream: %w", readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close object stream FlateDecode: %w", closeErr)
	}
	if encoded.Len() != 0 {
		return nil, fmt.Errorf("object stream contains %d trailing bytes after FlateDecode data", encoded.Len())
	}
	// Decoder shutdown and trailing-data validation happen after the bounded
	// reader's final read checkpoint. Do not publish decoded bytes if the
	// caller canceled during that finalization window.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return decoded, nil
}

// readObjectStreamBounded grows the retained output geometrically while never
// reserving capacity beyond the decoded-byte budget. io.ReadAll may grow its
// backing array beyond the reader limit, which would make the configured
// decoded-byte ceiling an inaccurate memory bound.
func readObjectStreamBounded(reader io.Reader, maxBytes int64) ([]byte, error) {
	return readObjectStreamBoundedContext(context.Background(), reader, maxBytes)
}

func readObjectStreamBoundedContext(ctx context.Context, reader io.Reader, maxBytes int64) ([]byte, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	if maxBytes < 0 || maxBytes > int64(^uint(0)>>1) {
		return nil, fmt.Errorf("invalid decoded object stream budget %d", maxBytes)
	}
	const chunkSize = 32 << 10
	capacity := maxBytes
	if capacity > chunkSize {
		capacity = chunkSize
	}
	// The initial output buffer is allocated before the first reader call.
	// Observe cancellation after validating the budget and immediately before
	// reserving that bounded capacity.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	decoded := make([]byte, 0, int(capacity))
	var chunk [chunkSize]byte
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		readBuffer := chunk[:]
		remaining := maxBytes - int64(len(decoded))
		if remaining < int64(len(readBuffer)) {
			// Read at most one byte beyond the remaining allowance. This
			// detects overflow without asking decompressors to materialize a
			// full chunk of output that the caller cannot retain.
			readBuffer = readBuffer[:int(remaining)+1]
		}
		n, readErr := reader.Read(readBuffer)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if n < 0 || n > len(readBuffer) {
			return nil, fmt.Errorf("invalid decoded object stream read count %d for buffer length %d", n, len(readBuffer))
		}
		if n > 0 {
			if int64(len(decoded)) > maxBytes-int64(n) {
				return nil, fmt.Errorf("%w: decoded object stream exceeds %d-byte budget", ErrResourceLimit, maxBytes)
			}
			required := len(decoded) + n
			if required > cap(decoded) {
				// A successful read can make the retained output exceed its
				// current capacity. Recheck immediately before the growth
				// allocation because this copy may be as large as the byte budget.
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				next := cap(decoded) * 2
				if next < required {
					next = required
				}
				if int64(next) > maxBytes {
					next = int(maxBytes)
				}
				grown := make([]byte, len(decoded), next)
				for offset := 0; offset < len(decoded); {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					chunkSize := len(decoded) - offset
					if chunkSize > 16<<10 {
						chunkSize = 16 << 10
					}
					end := offset + chunkSize
					copy(grown[offset:end], decoded[offset:end])
					offset = end
				}
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				decoded = grown
			}
			decoded = append(decoded, chunk[:n]...)
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if readErr == io.EOF {
			return decoded, nil
		}
		if readErr != nil {
			return nil, readErr
		}
		if n == 0 {
			return nil, io.ErrNoProgress
		}
	}
}
