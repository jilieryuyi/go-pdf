package syntax

import (
	"bytes"
	"compress/zlib"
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

// parseObjectStream extracts one member and verifies its xref index and object number.
func parseObjectStream(stream Stream, expectedNumber uint32, expectedIndex uint32, opts ObjectStreamOptions) (Object, error) {
	if opts.MaxObjects <= 0 { opts.MaxObjects = 100000 }
	if opts.MaxDecodedBytes <= 0 { opts.MaxDecodedBytes = 64 << 20 }
	decoded, err := decodeObjectStreamData(stream, opts.MaxDecodedBytes)
	if err != nil { return nil, err }
	return parseObjectStreamDecoded(stream, decoded, expectedNumber, expectedIndex, opts)
}

func parseObjectStreamDecoded(stream Stream, decoded []byte, expectedNumber uint32, expectedIndex uint32, opts ObjectStreamOptions) (Object, error) {
	if opts.MaxObjects <= 0 {
		opts.MaxObjects = 100000
	}
	if opts.MaxDecodedBytes <= 0 {
		opts.MaxDecodedBytes = 64 << 20
	}
	typ, ok := stream.Dictionary["Type"].(Name)
	if !ok || !bytes.Equal(typ, []byte("ObjStm")) {
		return nil, fmt.Errorf("object stream must have /Type /ObjStm")
	}
	n, ok := objectStreamInteger(stream.Dictionary, "N")
	if !ok || n == 0 || n > uint64(opts.MaxObjects) {
		return nil, fmt.Errorf("invalid object stream /N or object budget exceeded")
	}
	first, ok := objectStreamInteger(stream.Dictionary, "First")
	if !ok {
		return nil, fmt.Errorf("invalid object stream /First")
	}
	if int64(len(decoded)) > opts.MaxDecodedBytes { return nil, fmt.Errorf("decoded object stream exceeds %d-byte budget", opts.MaxDecodedBytes) }
	if first > uint64(len(decoded)) {
		return nil, fmt.Errorf("object stream /First exceeds decoded data")
	}

	header := NewLexer(decoded[:int(first)], opts.Parser.Lexer)
	numbers := make([]uint32, int(n))
	offsets := make([]uint64, int(n))
	seenNumbers := make(map[uint32]struct{}, int(n))
	for i := 0; i < int(n); i++ {
		numberToken, err := header.Next()
		if err != nil {
			return nil, fmt.Errorf("object stream header number %d: %w", i, err)
		}
		offsetToken, err := header.Next()
		if err != nil {
			return nil, fmt.Errorf("object stream header offset %d: %w", i, err)
		}
		if !isIntegerToken(numberToken) || numberToken.Number <= 0 || numberToken.Number > math.MaxUint32 {
			return nil, fmt.Errorf("invalid object stream member number at index %d", i)
		}
		if !isIntegerToken(offsetToken) || offsetToken.Number < 0 || offsetToken.Number > float64(math.MaxUint32) {
			return nil, fmt.Errorf("invalid object stream member offset at index %d", i)
		}
		numbers[i] = uint32(numberToken.Number)
		if _, exists := seenNumbers[numbers[i]]; exists {
			return nil, fmt.Errorf("duplicate object number %d in object stream header", numbers[i])
		}
		seenNumbers[numbers[i]] = struct{}{}
		offsets[i] = uint64(offsetToken.Number)
		if i == 0 && offsets[i] != 0 {
			return nil, fmt.Errorf("first object stream member offset must be zero")
		}
		if i > 0 && offsets[i] <= offsets[i-1] {
			return nil, fmt.Errorf("object stream member offsets are not strictly increasing")
		}
		if offsets[i] > uint64(len(decoded))-first {
			return nil, fmt.Errorf("object stream member offset exceeds decoded data")
		}
	}
	trailing, err := header.Next()
	if err != nil {
		return nil, fmt.Errorf("object stream header trailer: %w", err)
	}
	if trailing.Kind != TokenEOF {
		return nil, fmt.Errorf("object stream header contains more than /N pairs")
	}
	if expectedIndex >= uint32(n) {
		return nil, fmt.Errorf("object stream index %d exceeds /N %d", expectedIndex, n)
	}
	index := int(expectedIndex)
	if numbers[index] != expectedNumber {
		return nil, fmt.Errorf("object stream index %d contains object %d, want %d", index, numbers[index], expectedNumber)
	}

	start := first + offsets[index]
	end := uint64(len(decoded))
	if index+1 < len(offsets) {
		end = first + offsets[index+1]
	}
	if start >= end || end > uint64(len(decoded)) {
		return nil, fmt.Errorf("invalid object stream member range")
	}
	value, err := ParseObject(decoded[int(start):int(end)], opts.Parser)
	if err != nil {
		return nil, fmt.Errorf("parse compressed object %d: %w", expectedNumber, err)
	}
	return value, nil
}

func objectStreamInteger(dict Dictionary, key string) (uint64, bool) {
	value, ok := dict[key].(Number)
	if !ok || value < 0 || math.Trunc(float64(value)) != float64(value) || float64(value) > float64(math.MaxUint32) {
		return 0, false
	}
	return uint64(value), true
}

func decodeObjectStreamData(stream Stream, maxBytes int64) ([]byte, error) {
	filter, exists := stream.Dictionary["Filter"]
	if !exists {
		if int64(len(stream.Data)) > maxBytes {
			return nil, fmt.Errorf("object stream exceeds decoded byte budget")
		}
		return stream.Data, nil
	}
	name, ok := filter.(Name)
	if !ok || !bytes.Equal(name, []byte("FlateDecode")) {
		return nil, fmt.Errorf("object stream supports only a single /FlateDecode filter")
	}
	if params, exists := stream.Dictionary["DecodeParms"]; exists {
		dict, ok := params.(Dictionary)
		if !ok {
			return nil, fmt.Errorf("object stream /DecodeParms must be a dictionary")
		}
		if predictor, exists := dict["Predictor"]; exists {
			number, ok := predictor.(Number)
			if !ok || number != 1 {
				return nil, fmt.Errorf("object stream predictors other than 1 are unsupported")
			}
		}
	}
	reader, err := zlib.NewReader(bytes.NewReader(stream.Data))
	if err != nil {
		return nil, fmt.Errorf("open object stream FlateDecode: %w", err)
	}
	defer reader.Close()

	decoded, err := readObjectStreamBounded(reader, maxBytes)
	if err != nil {
		return nil, fmt.Errorf("decode object stream: %w", err)
	}
	return decoded, nil
}

// readObjectStreamBounded grows the retained output geometrically while never
// reserving capacity beyond the decoded-byte budget. io.ReadAll may grow its
// backing array beyond the reader limit, which would make the configured
// decoded-byte ceiling an inaccurate memory bound.
func readObjectStreamBounded(reader io.Reader, maxBytes int64) ([]byte, error) {
	if maxBytes < 0 || maxBytes > int64(^uint(0)>>1) {
		return nil, fmt.Errorf("invalid decoded object stream budget %d", maxBytes)
	}
	const chunkSize = 32 << 10
	capacity := maxBytes
	if capacity > chunkSize {
		capacity = chunkSize
	}
	decoded := make([]byte, 0, int(capacity))
	var chunk [chunkSize]byte
	for {
		n, readErr := reader.Read(chunk[:])
		if n > 0 {
			if int64(len(decoded)) > maxBytes-int64(n) {
				return nil, fmt.Errorf("decoded object stream exceeds %d-byte budget", maxBytes)
			}
			required := len(decoded) + n
			if required > cap(decoded) {
				next := cap(decoded) * 2
				if next < required {
					next = required
				}
				if int64(next) > maxBytes {
					next = int(maxBytes)
				}
				grown := make([]byte, len(decoded), next)
				copy(grown, decoded)
				decoded = grown
			}
			decoded = append(decoded, chunk[:n]...)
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
