package content

import (
	"bytes"
	"context"
	"compress/zlib"
	"encoding/ascii85"
	"errors"
	"fmt"
	"io"
)

// ErrDecodedByteLimit identifies a decoded stream that exceeds its output budget.
var ErrDecodedByteLimit = errors.New("decoded-byte budget exceeded")

// Filter describes one PDF stream filter and its optional predictor parameters.
type Filter struct {
	Name string
	Predictor int
	Colors int
	Columns int
	BitsPerComponent int
	// EarlyChange overrides the PDF default (1) when non-nil; only 0 or 1 is valid.
	EarlyChange *int
}

// Decode applies a supported PDF filter chain with a strict decoded-byte budget.
// Supported filters are FlateDecode, LZWDecode, RunLengthDecode, ASCIIHexDecode, and ASCII85Decode.
func Decode(data []byte, filters []Filter, maxOutputBytes int64) ([]byte, error) {
	return DecodeWithBudget(data, filters, maxOutputBytes, nil)
}

// DecodeWithBudget additionally accounts decoded intermediate buffers through
// reserve. The lease for each stage is held while that buffer is live in the
// filter chain and released when the next stage replaces it. The final result
// is caller-owned, so its lease is released before this function returns.
func DecodeWithBudget(data []byte, filters []Filter, maxOutputBytes int64, reserve func(int64) (func(), error)) ([]byte, error) {
	decoded, release, err := DecodeWithBudgetLease(data, filters, maxOutputBytes, reserve)
	if release != nil { release() }
	return decoded, err
}

// DecodeWithBudgetLease transfers the final decoded-buffer lease to the caller.
// The caller must invoke the returned release function when the decoded slice
// is no longer live. Intermediate filter and predictor buffers remain scoped
// to this call and are released as soon as they are replaced.
func DecodeWithBudgetLease(data []byte, filters []Filter, maxOutputBytes int64, reserve func(int64) (func(), error)) ([]byte, func(), error) {
	return DecodeWithBudgetLeaseContext(context.Background(), data, filters, maxOutputBytes, reserve)
}

// DecodeWithBudgetLeaseContext decodes a PDF filter chain while observing ctx.
// Intermediate and final decoded-buffer leases retain the same ownership rules
// as DecodeWithBudgetLease; all leases are released when cancellation aborts.
func DecodeWithBudgetLeaseContext(ctx context.Context, data []byte, filters []Filter, maxOutputBytes int64, reserve func(int64) (func(), error)) ([]byte, func(), error) {
	if ctx == nil { return nil, nil, fmt.Errorf("nil context") }
	if err := ctx.Err(); err != nil { return nil, nil, err }
	if maxOutputBytes <= 0 { return nil, nil, fmt.Errorf("decoded-byte budget must be positive") }
	if len(filters) == 0 {
		if int64(len(data)) > maxOutputBytes { return nil, nil, fmt.Errorf("%w: input exceeds decoded-byte budget %d", ErrDecodedByteLimit, maxOutputBytes) }
		release, err := reserveDecodedBuffer(reserve, int64(len(data)))
		if err != nil { return nil, nil, err }
		keepLease := false
		defer func() { if !keepLease && release != nil { release() } }()
		decoded := make([]byte, len(data))
		for offset := 0; offset < len(data); {
			if err := ctx.Err(); err != nil { return nil, nil, err }
			end := offset + 32*1024
			if end > len(data) { end = len(data) }
			copy(decoded[offset:end], data[offset:end])
			offset = end
		}
		keepLease = true
		return decoded, release, nil
	}
	current := data
	var currentRelease func()
	keepFinalLease := false
	defer func() { if !keepFinalLease && currentRelease != nil { currentRelease() } }()
	for index, filter := range filters {
		if err := ctx.Err(); err != nil { return nil, nil, err }
		if err := validateFilterParameters(filter); err != nil {
			return nil, nil, fmt.Errorf("filter %d %s: %w", index, filter.Name, err)
		}
		var decoded []byte
		var stageRelease func()
		var err error
		switch filter.Name {
		case "FlateDecode", "Fl":
			reader, openErr := zlib.NewReader(bytes.NewReader(current))
			if openErr != nil { return nil, nil, fmt.Errorf("filter %d FlateDecode: %w", index, openErr) }
			decoded, stageRelease, err = readBoundedWithBudgetContext(ctx, reader, maxOutputBytes, reserve)
			func() {
				keepStageLease := false
				defer func() {
					if !keepStageLease && stageRelease != nil {
						release := stageRelease
						stageRelease = nil
						release()
					}
				}()
				closeErr := reader.Close()
				if contextErr := ctx.Err(); contextErr != nil {
					err = contextErr
				} else if err == nil {
					err = closeErr
				}
				keepStageLease = err == nil
			}()
		case "ASCIIHexDecode", "AHx":
			decoded, stageRelease, err = decodeReservedBufferContext(ctx, filter, current, maxOutputBytes, reserve, decodeASCIIHexContext)
		case "ASCII85Decode", "A85":
			decoded, stageRelease, err = decodeReservedBufferContext(ctx, filter, current, maxOutputBytes, reserve, decodeASCII85Context)
		case "RunLengthDecode", "RL":
			decoded, stageRelease, err = decodeRunLengthWithBudgetContext(ctx, current, maxOutputBytes, reserve)
		case "LZWDecode", "LZW":
			earlyChange := 1
			if filter.EarlyChange != nil { earlyChange = *filter.EarlyChange }
			var reader *lzwReader
			reader, err = newLZWReader(ctx, current, earlyChange)
			if err == nil { decoded, stageRelease, err = readBoundedWithBudgetContext(ctx, reader, maxOutputBytes, reserve) }
		default:
			return nil, nil, fmt.Errorf("unsupported PDF stream filter %q", filter.Name)
		}
		if err != nil {
			if stageRelease != nil { stageRelease() }
			return nil, nil, fmt.Errorf("filter %d %s: %w", index, filter.Name, err)
		}
		previousRelease := currentRelease
		current, currentRelease = decoded, stageRelease
		if previousRelease != nil { previousRelease() }
		if filter.Predictor > 1 {
			// PNG and TIFF predictor output cannot exceed the input byte count.
			// Reserve before allocating the second, simultaneously-live buffer.
			predicted, predictorRelease, predictorErr := func() ([]byte, func(), error) {
				predictorRelease, reserveErr := reserveDecodedBuffer(reserve, int64(len(current)))
				if reserveErr != nil { return nil, nil, reserveErr }
				keepLease := false
				defer func() { if !keepLease && predictorRelease != nil { predictorRelease() } }()
				predicted, predictorErr := applyPredictorContext(ctx, current, filter)
				if predictorErr != nil { return nil, nil, predictorErr }
				if int64(len(predicted)) > maxOutputBytes {
					return nil, nil, fmt.Errorf("predicted data exceeds decoded-byte budget %d", maxOutputBytes)
				}
				keepLease = true
				return predicted, predictorRelease, nil
			}()
			if predictorErr != nil { return nil, nil, fmt.Errorf("filter %d predictor: %w", index, predictorErr) }
			previousRelease := currentRelease
			current, currentRelease = predicted, predictorRelease
			if previousRelease != nil { previousRelease() }
		}
	}
	if int64(len(current)) > maxOutputBytes { return nil, nil, fmt.Errorf("decoded data exceeds byte budget %d", maxOutputBytes) }
	if err := ctx.Err(); err != nil {
		if currentRelease != nil {
			release := currentRelease
			currentRelease = nil
			release()
		}
		return nil, nil, err
	}
	result, release := current, currentRelease
	currentRelease = nil
	keepFinalLease = true
	return result, release, nil
}


// validateFilterParameters rejects predictor/filter combinations that PDF does
// not define before the filter can consume input or reserve output memory.
func validateFilterParameters(filter Filter) error {
	if err := validatePredictor(filter.Predictor); err != nil {
		return err
	}
	if filter.EarlyChange != nil {
		switch filter.Name {
		case "LZWDecode", "LZW":
			if *filter.EarlyChange != 0 && *filter.EarlyChange != 1 {
				return fmt.Errorf("LZW EarlyChange must be 0 or 1, got %d", *filter.EarlyChange)
			}
		default:
			return fmt.Errorf("EarlyChange is only supported with LZWDecode, got %q", filter.Name)
		}
	}
	if filter.Predictor > 1 {
		switch filter.Name {
		case "FlateDecode", "Fl", "LZWDecode", "LZW":
			// TIFF and PNG predictors are defined for Flate and LZW streams.
		default:
			return fmt.Errorf("predictor is only supported with FlateDecode or LZWDecode, got %q", filter.Name)
		}
	}
	return nil
}

// validatePredictor accepts the PDF default (zero, treated as 1), None,
// TIFF, and PNG predictors. Rejecting other values before decoding prevents
// invalid negative or reserved values from silently bypassing predictor logic.
func validatePredictor(predictor int) error {
	switch predictor {
	case 0, 1, 2, 10, 11, 12, 13, 14, 15:
		return nil
	default:
		return fmt.Errorf("unsupported Predictor %d", predictor)
	}
}

// readBoundedWithBudget grows the Flate output incrementally. Each new
// backing array is reserved before allocation while the old array's lease is
// still held, accounting for the temporary copy overlap during growth.
func readBoundedWithBudget(reader io.Reader, limit int64, reserve func(int64) (func(), error)) ([]byte, func(), error) {
	return readBoundedWithBudgetContext(context.Background(), reader, limit, reserve)
}

func readBoundedWithBudgetContext(ctx context.Context, reader io.Reader, limit int64, reserve func(int64) (func(), error)) ([]byte, func(), error) {
	maxInt := int64(int(^uint(0) >> 1))
	if limit <= 0 || limit >= maxInt {
		return nil, nil, fmt.Errorf("decoded-byte budget is outside platform allocation limits")
	}
	maxBytes := limit + 1
	var data []byte
	var release func()
	cleanup := func() { if release != nil { current := release; release = nil; current() } }
	keepLease := false
	defer func() { if !keepLease { cleanup() } }()
	var chunk [32 * 1024]byte
	for int64(len(data)) < maxBytes {
		if err := ctx.Err(); err != nil { cleanup(); return nil, nil, err }
		remaining := maxBytes-int64(len(data))
		readSize := len(chunk)
		if remaining < int64(readSize) { readSize = int(remaining) }
		n, readErr := reader.Read(chunk[:readSize])
		if n > 0 {
			needed := len(data)+n
			if needed > cap(data) {
				newCap := needed
				if cap(data) > 0 && cap(data) <= int(^uint(0)>>1)/2 {
					newCap = cap(data)*2
					if newCap < needed { newCap = needed }
				}
				if int64(newCap) > maxBytes { newCap = int(maxBytes) }
				nextRelease, reserveErr := reserveDecodedBuffer(reserve, int64(newCap))
				if reserveErr != nil { cleanup(); return nil, nil, reserveErr }
				next := make([]byte, len(data), newCap)
				copy(next, data)
				previousRelease := release
				data, release = next, nextRelease
				if previousRelease != nil { previousRelease() }
			}
			data = append(data, chunk[:n]...)
			if int64(len(data)) > limit { cleanup(); return nil, nil, fmt.Errorf("decoded data exceeds byte budget %d", limit) }
		}
		if readErr != nil {
			if readErr == io.EOF { keepLease = true; return data, release, nil }
			cleanup()
			return nil, nil, readErr
		}
		if n == 0 { cleanup(); return nil, nil, io.ErrNoProgress }
	}
	cleanup()
	return nil, nil, fmt.Errorf("decoded data exceeds byte budget %d", limit)
}

func filterOutputReservation(filter Filter, input []byte, limit int64) int64 {
	reservation, _ := filterOutputReservationContext(context.Background(), filter, input, limit)
	return reservation
}

func filterOutputReservationContext(ctx context.Context, filter Filter, input []byte, limit int64) (int64, error) {
	if ctx == nil { return 0, fmt.Errorf("nil context") }
	if err := ctx.Err(); err != nil { return 0, err }
	if limit <= 0 { return 0, nil }
	switch filter.Name {
	case "ASCIIHexDecode", "AHx":
		capacity, err := asciiHexOutputCapacityContext(ctx, input)
		if err != nil { return 0, err }
		if capacity > limit { return limit + 1, nil }
		return capacity, nil
	case "ASCII85Decode", "A85":
		payload := input
		if terminator, _, err := ascii85TerminatorContext(ctx, input); err == nil {
			payload = input[:terminator]
		} else if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return 0, err
		}
		capacity, err := ascii85OutputCapacityContext(ctx, payload)
		if err != nil { return 0, err }
		if capacity > limit { capacity = limit }
		return capacity, nil
	default:
		return 0, nil
	}
}

func reserveDecodedBuffer(reserve func(int64) (func(), error), size int64) (func(), error) {
	if reserve == nil || size == 0 { return nil, nil }
	release, err := reserve(size)
	if err != nil {
		if release != nil {
			current := release
			release = nil
			current()
		}
		return nil, err
	}
	if release == nil { return nil, fmt.Errorf("decoded buffer reservation returned nil release function") }
	return release, nil
}

func decodeReservedBufferContext(ctx context.Context, filter Filter, input []byte, limit int64, reserve func(int64) (func(), error), decode func(context.Context, []byte, int64) ([]byte, error)) ([]byte, func(), error) {
	reservation, err := filterOutputReservationContext(ctx, filter, input, limit)
	if err != nil {
		return nil, nil, err
	}
	release, err := reserveDecodedBuffer(reserve, reservation)
	if err != nil {
		return nil, nil, err
	}
	keepLease := false
	defer func() {
		if !keepLease && release != nil {
			current := release
			release = nil
			current()
		}
	}()
	decoded, err := decode(ctx, input, limit)
	if err != nil {
		return nil, nil, err
	}
	keepLease = true
	return decoded, release, nil
}

// decodeRunLengthWithBudget validates the complete packet stream before allocating.
// The validation pass computes the exact output size, so malformed or oversized
// streams fail without growing an attacker-controlled output buffer.
func decodeRunLengthWithBudget(data []byte, limit int64, reserve func(int64) (func(), error)) ([]byte, func(), error) {
	return decodeRunLengthWithBudgetContext(context.Background(), data, limit, reserve)
}

func decodeRunLengthWithBudgetContext(ctx context.Context, data []byte, limit int64, reserve func(int64) (func(), error)) ([]byte, func(), error) {
	var outputSize int64
	ended := false
	for offset := 0; offset < len(data); {
		if err := ctx.Err(); err != nil { return nil, nil, err }
		control := data[offset]
		offset++
		switch {
		case control == 128:
			ended = true
		case control <= 127:
			count := int64(control) + 1
			if count > int64(len(data)-offset) {
				return nil, nil, fmt.Errorf("literal run declares %d bytes with only %d remaining", count, len(data)-offset)
			}
			if count > limit-outputSize {
				return nil, nil, fmt.Errorf("decoded data exceeds byte budget %d", limit)
			}
			outputSize += count
			offset += int(count)
		default:
			if offset >= len(data) {
				return nil, nil, fmt.Errorf("repeat run is missing its value byte")
			}
			count := 257 - int64(control)
			if count > limit-outputSize {
				return nil, nil, fmt.Errorf("decoded data exceeds byte budget %d", limit)
			}
			outputSize += count
			offset++
		}
		if ended { break }
	}
	if !ended { return nil, nil, fmt.Errorf("RunLength stream is missing EOD marker") }
	if outputSize > int64(int(^uint(0)>>1)) {
		return nil, nil, fmt.Errorf("decoded data exceeds platform allocation limits")
	}
	release, err := reserveDecodedBuffer(reserve, outputSize)
	if err != nil { return nil, nil, err }
	keepLease := false
	defer func() { if !keepLease && release != nil { release() } }()
	out := make([]byte, 0, int(outputSize))
	for offset := 0; offset < len(data); {
		if err := ctx.Err(); err != nil { return nil, nil, err }
		control := data[offset]
		offset++
		switch {
		case control == 128:
			keepLease = true
			return out, release, nil
		case control <= 127:
			count := int(control) + 1
			out = append(out, data[offset:offset+count]...)
			offset += count
		default:
			value := data[offset]
			offset++
			count := 257 - int(control)
			for i := 0; i < count; i++ { out = append(out, value) }
		}
	}
	return nil, nil, fmt.Errorf("RunLength stream is missing EOD marker")
}

func decodeASCIIHex(data []byte, limit int64) ([]byte, error) { return decodeASCIIHexContext(context.Background(), data, limit) }

func decodeASCIIHexContext(ctx context.Context, data []byte, limit int64) ([]byte, error) {
	capacity, err := asciiHexOutputCapacityContext(ctx, data)
	if err != nil { return nil, err }
	if capacity > limit {
		capacity = limit
	}
	out := make([]byte, 0, int(capacity))
	high := -1
	terminator := -1
	for index, b := range data {
		if index&0x3fff == 0 { if err := ctx.Err(); err != nil { return nil, err } }
		if b == '>' { terminator = index; break }
		if b == 0 || b == 9 || b == 10 || b == 12 || b == 13 || b == 32 { continue }
		v, ok := hexNibble(b)
		if !ok { return nil, fmt.Errorf("invalid ASCIIHex byte 0x%02x", b) }
		if high < 0 { high = int(v); continue }
		out = append(out, byte(high<<4|int(v)))
		high = -1
		if int64(len(out)) > limit { return nil, fmt.Errorf("decoded data exceeds byte budget %d", limit) }
	}
	if terminator < 0 { return nil, fmt.Errorf("ASCIIHex stream is missing > terminator") }
	for i, b := range data[terminator+1:] {
		if i&0x3fff == 0 { if err := ctx.Err(); err != nil { return nil, err } }
		if b != 0 && b != 9 && b != 10 && b != 12 && b != 13 && b != 32 {
			return nil, fmt.Errorf("non-whitespace data after ASCIIHex terminator")
		}
	}
	if high >= 0 { out = append(out, byte(high<<4)) }
	if int64(len(out)) > limit { return nil, fmt.Errorf("decoded data exceeds byte budget %d", limit) }
	return out, nil
}

// asciiHexOutputCapacity counts encoded nibbles before EOD, excluding PDF
// whitespace. Each pair produces one byte and an odd final nibble produces
// one byte with a zero low nibble.
func asciiHexOutputCapacity(input []byte) int64 {
	capacity, _ := asciiHexOutputCapacityContext(context.Background(), input)
	return capacity
}

func asciiHexOutputCapacityContext(ctx context.Context, input []byte) (int64, error) {
	var nibbles int64
	for index, b := range input {
		if index&0x3fff == 0 { if err := ctx.Err(); err != nil { return 0, err } }
		if b == '>' { break }
		switch b {
		case 0, '\t', '\n', '\f', '\r', ' ':
			continue
		default:
			nibbles++
		}
	}
	return nibbles/2 + nibbles%2, nil
}

func hexNibble(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9': return b-'0', true
	case b >= 'a' && b <= 'f': return b-'a'+10, true
	case b >= 'A' && b <= 'F': return b-'A'+10, true
	default: return 0, false
	}
}

// ascii85OutputCapacity computes a safe output upper bound, including the
// four-byte "z" shorthand. A shorthand token terminates the current tuple,
// so ordinary encoded runs are bounded independently on either side of it.
func ascii85OutputCapacity(payload []byte) int64 {
	capacity, _ := ascii85OutputCapacityContext(context.Background(), payload)
	return capacity
}

func ascii85OutputCapacityContext(ctx context.Context, payload []byte) (int64, error) {
	maxInt := int64(int(^uint(0) >> 1))
	var capacity, run int64
	add := func(n int64) {
		if n > maxInt-capacity { capacity = maxInt } else { capacity += n }
	}
	flushRun := func() {
		add((run / 5) * 4)
		remainder := run % 5
		if remainder > 1 { add(remainder - 1) }
		run = 0
	}
	for index, b := range payload {
		if index&0x3fff == 0 { if err := ctx.Err(); err != nil { return 0, err } }
		switch b {
		case 0, 9, 10, 12, 13, 32:
			continue
		case 'z':
			flushRun()
			add(4)
		default:
			run++
		}
	}
	flushRun()
	return capacity, nil
}

// isASCII85Whitespace matches the PDF white-space characters, including NUL.
func isASCII85Whitespace(b byte) bool {
	switch b {
	case 0, '\t', '\n', '\f', '\r', ' ':
		return true
	default:
		return false
	}
}

// ascii85Terminator finds the EOD marker after ignoring PDF whitespace.
// The returned payload excludes the marker; trailing bytes must be whitespace.
func ascii85Terminator(data []byte) (int, int, error) {
	return ascii85TerminatorContext(context.Background(), data)
}

func ascii85TerminatorContext(ctx context.Context, data []byte) (int, int, error) {
	for i := 0; i < len(data); i++ {
		if i&0x3fff == 0 { if err := ctx.Err(); err != nil { return 0, 0, err } }
		if data[i] != '~' { continue }
		j := i + 1
		for j < len(data) && isASCII85Whitespace(data[j]) {
			if j&0x3fff == 0 { if err := ctx.Err(); err != nil { return 0, 0, err } }
			j++
		}
		if j >= len(data) || data[j] != '>' { return 0, 0, fmt.Errorf("invalid ASCII85 EOD marker") }
		return i, j + 1, nil
	}
	return 0, 0, fmt.Errorf("ASCII85 stream is missing ~> terminator")
}

// decodeASCII85 decodes one tuple at a time. The standard library decoder
// requires four bytes of destination space even for a partial final tuple;
// a fixed scratch buffer avoids inflating the budgeted output allocation.
func decodeASCII85(data []byte, limit int64) ([]byte, error) { return decodeASCII85Context(context.Background(), data, limit) }

func decodeASCII85Context(ctx context.Context, data []byte, limit int64) ([]byte, error) {
	terminator, trailingStart, err := ascii85TerminatorContext(ctx, data)
	if err != nil {
		return nil, err
	}
	for i, b := range data[trailingStart:] {
		if i&0x3fff == 0 { if err := ctx.Err(); err != nil { return nil, err } }
		if !isASCII85Whitespace(b) {
			return nil, fmt.Errorf("non-whitespace data after ASCII85 terminator")
		}
	}
	payload := data[:terminator]
	capacity, err := ascii85OutputCapacityContext(ctx, payload)
	if err != nil { return nil, err }
	if capacity > limit {
		return nil, fmt.Errorf("%w: ASCII85 output exceeds decoded-byte budget %d", ErrDecodedByteLimit, limit)
	}
	out := make([]byte, 0, int(capacity))
	var scratch [4]byte
	var tuple [5]byte
	tupleLen := 0
	decodeTuple := func(encoded []byte, flush bool) error {
		written, consumed, err := ascii85.Decode(scratch[:], encoded, flush)
		if err != nil { return err }
		if consumed != len(encoded) { return fmt.Errorf("ASCII85 decoder left %d input bytes unconsumed", len(encoded)-consumed) }
		if int64(len(out))+int64(written) > limit {
			return fmt.Errorf("%w: ASCII85 output exceeds decoded-byte budget %d", ErrDecodedByteLimit, limit)
		}
		out = append(out, scratch[:written]...)
		return nil
	}
	for i, b := range payload {
		if i&0x3fff == 0 { if err := ctx.Err(); err != nil { return nil, err } }
		if isASCII85Whitespace(b) { continue }
		if b == 'z' && tupleLen == 0 {
			if err := decodeTuple([]byte{'z'}, false); err != nil { return nil, err }
			continue
		}
		tuple[tupleLen] = b
		tupleLen++
		if tupleLen == len(tuple) {
			if err := decodeTuple(tuple[:], false); err != nil { return nil, err }
			tupleLen = 0
		}
	}
	if tupleLen > 0 {
		if err := decodeTuple(tuple[:tupleLen], true); err != nil { return nil, err }
	}
	return out, nil
}

func applyPredictor(data []byte, filter Filter) ([]byte, error) { return applyPredictorContext(context.Background(), data, filter) }

func applyPredictorContext(ctx context.Context, data []byte, filter Filter) ([]byte, error) {
	predictor := filter.Predictor
	colors, columns, bits := filter.Colors, filter.Columns, filter.BitsPerComponent
	if colors == 0 { colors = 1 }
	if columns == 0 { columns = 1 }
	if bits == 0 { bits = 8 }
	if colors < 1 || columns < 1 { return nil, fmt.Errorf("Colors and Columns must be positive") }
	if bits != 1 && bits != 2 && bits != 4 && bits != 8 && bits != 16 { return nil, fmt.Errorf("unsupported BitsPerComponent %d", bits) }
	maxInt64 := int64(^uint64(0) >> 1)
	maxInt := int64(int(^uint(0) >> 1))
	if int64(colors) > maxInt64/int64(columns) || int64(colors)*int64(columns) > maxInt64/int64(bits) {
		return nil, fmt.Errorf("predictor row dimensions overflow")
	}
	samples := int64(colors)*int64(columns)
	rowBits := samples*int64(bits)
	if rowBits > maxInt || samples > maxInt {
		return nil, fmt.Errorf("predictor row dimensions exceed platform limits")
	}
	if predictor == 2 { return decodeTIFFPredictorContext(ctx, data, colors, columns, bits) }
	if predictor < 10 || predictor > 15 { return nil, fmt.Errorf("unsupported Predictor %d", predictor) }
	rowBytes64 := rowBits/8
	if rowBits%8 != 0 { rowBytes64++ }
	if rowBytes64 <= 0 || rowBytes64 > int64(len(data))+1 { return nil, fmt.Errorf("invalid PNG predictor row size %d", rowBytes64) }
	rowBytes := int(rowBytes64)
	bytesPerPixel64 := int64(colors)*int64(bits)/8
	if (int64(colors)*int64(bits))%8 != 0 { bytesPerPixel64++ }
	bytesPerPixel := int(bytesPerPixel64)
	if bytesPerPixel < 1 { bytesPerPixel = 1 }
	prefix := 0
	if predictor == 15 { prefix = 1 }
	if rowBytes > int(^uint(0)>>1)-prefix { return nil, fmt.Errorf("PNG predictor row size overflows platform int") }
	if (rowBytes+prefix) == 0 || len(data)%(rowBytes+prefix) != 0 { return nil, fmt.Errorf("PNG predictor data length is not a whole number of rows") }
	rows := len(data)/(rowBytes+prefix)
	// The output can be as large as the decoded input. Observe cancellation
	// immediately before reserving that second, simultaneously-live buffer.
	if err := ctx.Err(); err != nil { return nil, err }
	out := make([]byte, rows*rowBytes)
	for row := 0; row < rows; row++ {
		if err := ctx.Err(); err != nil { return nil, err }
		source := data[row*(rowBytes+prefix):(row+1)*(rowBytes+prefix)]
		target := out[row*rowBytes:(row+1)*rowBytes]
		kind := predictor-10
		if predictor == 15 {
			kind = int(source[0])
			source = source[1:]
			if kind < 0 || kind > 4 { return nil, fmt.Errorf("invalid PNG row filter %d", kind) }
		}
		for i, value := range source {
			if i&0x3fff == 0 { if err := ctx.Err(); err != nil { return nil, err } }
			var left, up, upperLeft byte
			if i >= bytesPerPixel { left = target[i-bytesPerPixel] }
			if row > 0 { up = out[(row-1)*rowBytes+i]; if i >= bytesPerPixel { upperLeft = out[(row-1)*rowBytes+i-bytesPerPixel] } }
			switch kind {
			case 0: target[i] = value
			case 1: target[i] = value + left
			case 2: target[i] = value + up
			case 3: target[i] = value + byte((int(left)+int(up))/2)
			case 4: target[i] = value + paeth(left, up, upperLeft)
			default: return nil, fmt.Errorf("unsupported PNG row filter %d", kind)
			}
		}
	}
	return out, nil
}

func paeth(a, b, c byte) byte {
	p := int(a)+int(b)-int(c)
	pa, pb, pc := absInt(p-int(a)), absInt(p-int(b)), absInt(p-int(c))
	if pa <= pb && pa <= pc { return a }
	if pb <= pc { return b }
	return c
}

func absInt(value int) int { if value < 0 { return -value }; return value }

func decodeTIFFPredictor(data []byte, colors, columns, bits int) ([]byte, error) { return decodeTIFFPredictorContext(context.Background(), data, colors, columns, bits) }

func decodeTIFFPredictorContext(ctx context.Context, data []byte, colors, columns, bits int) ([]byte, error) {
	if colors <= 0 || columns <= 0 {
		return nil, fmt.Errorf("TIFF predictor Colors and Columns must be positive")
	}
	if bits != 1 && bits != 2 && bits != 4 && bits != 8 && bits != 16 {
		return nil, fmt.Errorf("unsupported TIFF predictor BitsPerComponent %d", bits)
	}
	maxInt64 := int64(^uint64(0) >> 1)
	maxInt := int64(int(^uint(0) >> 1))
	if int64(colors) > maxInt64/int64(columns) {
		return nil, fmt.Errorf("TIFF predictor row dimensions overflow")
	}
	samples := int64(colors) * int64(columns)
	if samples > maxInt64/int64(bits) {
		return nil, fmt.Errorf("TIFF predictor row dimensions overflow")
	}
	rowBits := samples * int64(bits)
	// Packed-sample bit offsets are computed with platform int arithmetic.
	// Keep the complete row bit count representable before converting samples
	// to int or indexing individual packed samples.
	if rowBits > maxInt {
		return nil, fmt.Errorf("TIFF predictor row size exceeds platform limits")
	}
	rowBytes64 := rowBits / 8
	if rowBits%8 != 0 { rowBytes64++ }
	if rowBytes64 <= 0 || rowBytes64 > maxInt {
		return nil, fmt.Errorf("TIFF predictor row size exceeds platform limits")
	}
	if rowBytes64 > int64(len(data)) { return nil, fmt.Errorf("invalid TIFF predictor row size") }
	rowBytes := int(rowBytes64)
	if len(data)%rowBytes != 0 { return nil, fmt.Errorf("TIFF predictor data length is not a whole number of rows") }
	// The predictor output duplicates the full decoded stage; cancellation
	// must be observed before allocating this potentially large buffer.
	if err := ctx.Err(); err != nil { return nil, err }
	out := make([]byte, len(data))
	for offset := 0; offset < len(data); {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		chunkSize := len(data) - offset
		if chunkSize > 16*1024 {
			chunkSize = 16*1024
		}
		end := offset + chunkSize
		copy(out[offset:end], data[offset:end])
		offset = end
	}
	mask := (1<<bits)-1
	samplesPerRow := int(int64(colors)*int64(columns))
	for rowStart := 0; rowStart < len(out); rowStart += rowBytes {
		if err := ctx.Err(); err != nil { return nil, err }
		for sample := colors; sample < samplesPerRow; sample++ {
			if sample&0x3fff == 0 { if err := ctx.Err(); err != nil { return nil, err } }
			current := readPackedSample(out[rowStart:rowStart+rowBytes], sample, bits)
			left := readPackedSample(out[rowStart:rowStart+rowBytes], sample-colors, bits)
			writePackedSample(out[rowStart:rowStart+rowBytes], sample, bits, (current+left)&mask)
		}
	}
	return out, nil
}

func readPackedSample(row []byte, sample, bits int) int {
	bitOffset := sample*bits
	value := 0
	for bit := 0; bit < bits; bit++ {
		position := bitOffset+bit
		value = value<<1 | int((row[position/8]>>(7-position%8))&1)
	}
	return value
}

func writePackedSample(row []byte, sample, bits, value int) {
	bitOffset := sample*bits
	for bit := 0; bit < bits; bit++ {
		position := bitOffset+bit
		mask := byte(1 << (7-position%8))
		if (value>>(bits-1-bit))&1 != 0 { row[position/8] |= mask } else { row[position/8] &^= mask }
	}
}
