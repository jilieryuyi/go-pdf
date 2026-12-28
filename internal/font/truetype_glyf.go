package font

import (
	"encoding/binary"
	"errors"
	"fmt"
)

var errTrueTypeCompositeGlyph = errors.New("TrueType composite glyph")

const (
	defaultTrueTypeMaxGlyphBytes = 16 << 20
	defaultTrueTypeMaxPoints = 1 << 20
	defaultTrueTypeMaxContours = 1 << 16
	defaultTrueTypeMaxInstructions = 1 << 20
)

// TrueTypeGlyphOptions bounds decoding work for one glyph. Non-positive
// values select conservative defaults.
type TrueTypeGlyphOptions struct {
	MaxGlyphBytes int
	MaxPoints int
	MaxContours int
	MaxInstructionBytes int
}

// TrueTypeGlyphPoint is one decoded point in font design units.
type TrueTypeGlyphPoint struct {
	X int16
	Y int16
	OnCurve bool
}

// TrueTypeGlyph is a decoded simple glyph. ContourEnds stores the inclusive
// final point index of each contour. Composite glyphs are identified but not
// expanded by this parser.
type TrueTypeGlyph struct {
	NumberOfContours int16
	XMin int16
	YMin int16
	XMax int16
	YMax int16
	Points []TrueTypeGlyphPoint
	ContourEnds []uint16
	Instructions []byte
	Composite bool
}

// trueTypeSimpleGlyphPointCount reads only the glyph header and contour
// endpoint array. Composite expansion uses this preflight to charge the
// tree-wide point budget before allocating decoded point/flag/coordinate slices.
func trueTypeSimpleGlyphPointCount(sfnt *SFNT, loca *TrueTypeLoca, gid uint16, opts TrueTypeGlyphOptions) (pointCount int, composite bool, err error) {
	if sfnt == nil || loca == nil {
		return 0, false, fmt.Errorf("TrueType glyph point preflight requires SFNT and loca")
	}
	if opts.MaxGlyphBytes <= 0 {
		opts.MaxGlyphBytes = defaultTrueTypeMaxGlyphBytes
	}
	if opts.MaxPoints <= 0 {
		opts.MaxPoints = defaultTrueTypeMaxPoints
	}
	if opts.MaxContours <= 0 {
		opts.MaxContours = defaultTrueTypeMaxContours
	}
	start, end, ok := loca.GlyphRange(gid)
	if !ok {
		return 0, false, fmt.Errorf("TrueType glyph ID %d is out of range", gid)
	}
	if start == end {
		return 0, false, nil
	}
	length := int64(end - start)
	if length < 10 || length > int64(opts.MaxGlyphBytes) {
		return 0, false, fmt.Errorf("TrueType glyph %d length %d is outside allowed range", gid, length)
	}
	header, err := sfnt.ReadTableRange("glyf", int64(start), 10, int64(opts.MaxGlyphBytes))
	if err != nil {
		return 0, false, fmt.Errorf("read TrueType glyph %d header: %w", gid, err)
	}
	contours := int16(binary.BigEndian.Uint16(header[:2]))
	if contours == -1 {
		return 0, true, nil
	}
	if contours < 0 {
		return 0, false, fmt.Errorf("TrueType glyph %d has invalid contour count %d", gid, contours)
	}
	if int(contours) > opts.MaxContours {
		return 0, false, fmt.Errorf("TrueType glyph %d contour count %d exceeds limit %d", gid, contours, opts.MaxContours)
	}
	endpointBytes := int64(contours) * 2
	if endpointBytes > length-10 {
		return 0, false, fmt.Errorf("TrueType glyph %d contour endpoints are truncated", gid)
	}
	if contours == 0 {
		return 0, false, nil
	}
	endpoints, err := sfnt.ReadTableRange("glyf", int64(start)+10, endpointBytes, int64(opts.MaxGlyphBytes))
	if err != nil {
		return 0, false, fmt.Errorf("read TrueType glyph %d contour endpoints: %w", gid, err)
	}
	var previous uint16
	for i := 0; i < int(contours); i++ {
		endpoint := binary.BigEndian.Uint16(endpoints[i*2 : i*2+2])
		if i > 0 && endpoint <= previous {
			return 0, false, fmt.Errorf("TrueType glyph %d contour endpoints are not strictly increasing", gid)
		}
		previous = endpoint
	}
	pointCount = int(previous) + 1
	if pointCount > opts.MaxPoints {
		return 0, false, fmt.Errorf("TrueType glyph %d point count %d exceeds limit %d", gid, pointCount, opts.MaxPoints)
	}
	return pointCount, false, nil
}

// ParseTrueTypeGlyph reads and decodes one simple glyph using the validated
// loca index. Composite glyphs return an explicit unsupported error until
// component resolution is implemented.
func ParseTrueTypeGlyph(sfnt *SFNT, loca *TrueTypeLoca, gid uint16, opts TrueTypeGlyphOptions) (*TrueTypeGlyph, error) {
	if sfnt == nil || loca == nil {
		return nil, fmt.Errorf("TrueType glyph parsing requires SFNT and loca")
	}
	start, end, ok := loca.GlyphRange(gid)
	if !ok {
		return nil, fmt.Errorf("TrueType glyph ID %d is out of range", gid)
	}
	if start == end {
		return &TrueTypeGlyph{}, nil
	}
	if opts.MaxGlyphBytes <= 0 { opts.MaxGlyphBytes = defaultTrueTypeMaxGlyphBytes }
	if opts.MaxPoints <= 0 { opts.MaxPoints = defaultTrueTypeMaxPoints }
	if opts.MaxContours <= 0 { opts.MaxContours = defaultTrueTypeMaxContours }
	if opts.MaxInstructionBytes <= 0 { opts.MaxInstructionBytes = defaultTrueTypeMaxInstructions }
	length := int64(end - start)
	if length < 10 || length > int64(opts.MaxGlyphBytes) {
		return nil, fmt.Errorf("TrueType glyph %d length %d is outside allowed range", gid, length)
	}
	data, err := sfnt.ReadTableRange("glyf", int64(start), length, int64(opts.MaxGlyphBytes))
	if err != nil {
		return nil, fmt.Errorf("read TrueType glyph %d: %w", gid, err)
	}
	contourCount := int16(binary.BigEndian.Uint16(data[0:2]))
	glyph := &TrueTypeGlyph{
		NumberOfContours: contourCount,
		XMin: int16(binary.BigEndian.Uint16(data[2:4])),
		YMin: int16(binary.BigEndian.Uint16(data[4:6])),
		XMax: int16(binary.BigEndian.Uint16(data[6:8])),
		YMax: int16(binary.BigEndian.Uint16(data[8:10])),
	}
	if glyph.XMin > glyph.XMax || glyph.YMin > glyph.YMax {
		return nil, fmt.Errorf("TrueType glyph %d has an inverted bounding box", gid)
	}
	if contourCount < -1 {
		return nil, fmt.Errorf("TrueType glyph %d has invalid contour count %d", gid, contourCount)
	}
	if contourCount == -1 {
		glyph.Composite = true
		return nil, fmt.Errorf("%w %d is not yet supported", errTrueTypeCompositeGlyph, gid)
	}
	if int(contourCount) > opts.MaxContours {
		return nil, fmt.Errorf("TrueType glyph %d contour count %d exceeds limit %d", gid, contourCount, opts.MaxContours)
	}
	cursor := 10
	contours := int(contourCount)
	if contours > (len(data)-cursor)/2 {
		return nil, fmt.Errorf("TrueType glyph %d contour endpoints are truncated", gid)
	}
	glyph.ContourEnds = make([]uint16, contours)
	pointCount := 0
	var previousEnd uint16
	for i := 0; i < contours; i++ {
		endPoint := binary.BigEndian.Uint16(data[cursor:cursor+2])
		cursor += 2
		if i > 0 && endPoint <= previousEnd {
			return nil, fmt.Errorf("TrueType glyph %d contour endpoints are not strictly increasing", gid)
		}
		glyph.ContourEnds[i] = endPoint
		previousEnd = endPoint
		pointCount = int(endPoint) + 1
	}
	if pointCount > opts.MaxPoints {
		return nil, fmt.Errorf("TrueType glyph %d point count %d exceeds limit %d", gid, pointCount, opts.MaxPoints)
	}
	if cursor+2 > len(data) {
		return nil, fmt.Errorf("TrueType glyph %d instruction length is truncated", gid)
	}
	instructionLength := int(binary.BigEndian.Uint16(data[cursor:cursor+2]))
	cursor += 2
	if instructionLength > opts.MaxInstructionBytes || instructionLength > len(data)-cursor {
		return nil, fmt.Errorf("TrueType glyph %d instruction data length %d is invalid", gid, instructionLength)
	}
	glyph.Instructions = append([]byte(nil), data[cursor:cursor+instructionLength]...)
	cursor += instructionLength
	if pointCount == 0 {
		if err := validateTrueTypeGlyphPadding(data, cursor, gid); err != nil {
			return nil, err
		}
		return glyph, nil
	}

	flags := make([]byte, pointCount)
	for i := 0; i < pointCount; {
		if cursor >= len(data) {
			return nil, fmt.Errorf("TrueType glyph %d point flags are truncated", gid)
		}
		flag := data[cursor]
		cursor++
		if flag&0xC0 != 0 {
			return nil, fmt.Errorf("TrueType glyph %d point flag contains reserved bits", gid)
		}
		flags[i] = flag
		i++
		if flag&0x08 != 0 {
			if cursor >= len(data) {
				return nil, fmt.Errorf("TrueType glyph %d repeat flag is truncated", gid)
			}
			repeat := int(data[cursor])
			cursor++
			if repeat > pointCount-i {
				return nil, fmt.Errorf("TrueType glyph %d point flag repeat exceeds point count", gid)
			}
			for j := 0; j < repeat; j++ {
				flags[i] = flag &^ 0x08
				i++
			}
		}
	}
	x, err := decodeTrueTypeCoordinates(data, &cursor, flags, 0x02, 0x10, opts.MaxPoints)
	if err != nil { return nil, fmt.Errorf("decode TrueType glyph %d X coordinates: %w", gid, err) }
	y, err := decodeTrueTypeCoordinates(data, &cursor, flags, 0x04, 0x20, opts.MaxPoints)
	if err != nil { return nil, fmt.Errorf("decode TrueType glyph %d Y coordinates: %w", gid, err) }
	if err := validateTrueTypeGlyphPadding(data, cursor, gid); err != nil {
		return nil, err
	}
	glyph.Points = make([]TrueTypeGlyphPoint, pointCount)
	var currentX, currentY int64
	for i := 0; i < pointCount; i++ {
		currentX += int64(x[i])
		currentY += int64(y[i])
		if currentX < -32768 || currentX > 32767 || currentY < -32768 || currentY > 32767 {
			return nil, fmt.Errorf("TrueType glyph %d coordinate accumulation overflows at point %d", gid, i)
		}
		if currentX < int64(glyph.XMin) || currentX > int64(glyph.XMax) ||
			currentY < int64(glyph.YMin) || currentY > int64(glyph.YMax) {
			return nil, fmt.Errorf("TrueType glyph %d point %d lies outside its declared bounding box", gid, i)
		}
		glyph.Points[i] = TrueTypeGlyphPoint{X: int16(currentX), Y: int16(currentY), OnCurve: flags[i]&0x01 != 0}
	}
	return glyph, nil
}

func decodeTrueTypeCoordinates(data []byte, cursor *int, flags []byte, shortMask, sameMask byte, maxPoints int) ([]int32, error) {
	if len(flags) > maxPoints {
		return nil, fmt.Errorf("point count exceeds coordinate decoder limit")
	}
	deltas := make([]int32, len(flags))
	for i, flag := range flags {
		if flag&shortMask != 0 {
			if *cursor >= len(data) { return nil, fmt.Errorf("short coordinate is truncated") }
			value := int32(data[*cursor])
			(*cursor)++
			if flag&sameMask == 0 { value = -value }
			deltas[i] = value
			continue
		}
		if flag&sameMask != 0 {
			continue
		}
		if *cursor+2 > len(data) { return nil, fmt.Errorf("word coordinate is truncated") }
		deltas[i] = int32(int16(binary.BigEndian.Uint16(data[*cursor:*cursor+2])))
		*cursor += 2
	}
	return deltas, nil
}

func validateTrueTypeGlyphPadding(data []byte, cursor int, gid uint16) error {
	remaining := len(data) - cursor
	// TrueType glyf records may be padded with zero bytes to a 4-byte
	// boundary. The loca range includes this padding, so up to three bytes
	// can follow the logical glyph payload.
	if remaining > 3 {
		return fmt.Errorf("TrueType glyph %d has %d unexpected trailing bytes", gid, remaining)
	}
	for i := cursor; i < len(data); i++ {
		if data[i] != 0 {
			return fmt.Errorf("TrueType glyph %d has non-zero padding byte at offset %d", gid, i-cursor)
		}
	}
	return nil
}
