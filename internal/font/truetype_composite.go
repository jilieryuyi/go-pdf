package font

import (
	"encoding/binary"
	"fmt"
)

// TrueTypeCompositeOptions bounds the number of component records parsed
// from one composite glyph. Non-positive values use the default limit.
type TrueTypeCompositeOptions struct {
	MaxGlyphBytes int
	MaxComponents int
	MaxInstructionBytes int
}

const (
	trueTypeCompositeArgWords = 0x0001
	trueTypeCompositeArgsXY = 0x0002
	trueTypeCompositeRoundXY = 0x0004
	trueTypeCompositeHaveScale = 0x0008
	trueTypeCompositeMore = 0x0020
	trueTypeCompositeHaveXYScale = 0x0040
	trueTypeCompositeHaveMatrix = 0x0080
	trueTypeCompositeHaveInstructions = 0x0100
	trueTypeCompositeUseMyMetrics = 0x0200
	trueTypeCompositeOverlap = 0x0400
	trueTypeCompositeScaledOffset = 0x0800
	trueTypeCompositeUnscaledOffset = 0x1000
)

const (
	defaultTrueTypeMaxComponents = 1 << 14
)

// TrueTypeCompositeComponent describes one component reference and its
// placement transform. Arguments are signed XY offsets when ArgsAreXY is
// true, and unsigned parent/child point indices otherwise.
type TrueTypeCompositeComponent struct {
	GlyphID uint16
	Flags uint16
	ArgsAreXY bool
	Arg1 int16
	Arg2 int16
	ParentPoint uint16
	ComponentPoint uint16
	XX float64
	XY float64
	YX float64
	YY float64
}

// TrueTypeCompositeGlyph contains validated component records and optional
// composite instructions. It does not yet expand component outlines.
type TrueTypeCompositeGlyph struct {
	XMin int16
	YMin int16
	XMax int16
	YMax int16
	Components []TrueTypeCompositeComponent
	Instructions []byte
}

// ParseTrueTypeCompositeGlyph parses the component records of a composite
// glyph without recursively expanding them.
func ParseTrueTypeCompositeGlyph(sfnt *SFNT, loca *TrueTypeLoca, gid uint16, opts TrueTypeCompositeOptions) (*TrueTypeCompositeGlyph, error) {
	if sfnt == nil || loca == nil {
		return nil, fmt.Errorf("TrueType composite parsing requires SFNT and loca")
	}
	if opts.MaxGlyphBytes <= 0 {
		opts.MaxGlyphBytes = defaultTrueTypeMaxGlyphBytes
	}
	if opts.MaxComponents <= 0 {
		opts.MaxComponents = defaultTrueTypeMaxComponents
	}
	if opts.MaxInstructionBytes <= 0 {
		opts.MaxInstructionBytes = defaultTrueTypeMaxInstructions
	}
	start, end, ok := loca.GlyphRange(gid)
	if !ok {
		return nil, fmt.Errorf("TrueType composite glyph ID %d is out of range", gid)
	}
	length := int64(end - start)
	if length < 10 || length > int64(opts.MaxGlyphBytes) {
		return nil, fmt.Errorf("TrueType composite glyph %d length %d is outside allowed range", gid, length)
	}
	data, err := sfnt.ReadTableRange("glyf", int64(start), length, int64(opts.MaxGlyphBytes))
	if err != nil {
		return nil, fmt.Errorf("read TrueType composite glyph %d: %w", gid, err)
	}
	if int16(binary.BigEndian.Uint16(data[:2])) != -1 {
		return nil, fmt.Errorf("TrueType glyph %d is not composite", gid)
	}
	result := &TrueTypeCompositeGlyph{
		XMin: int16(binary.BigEndian.Uint16(data[2:4])),
		YMin: int16(binary.BigEndian.Uint16(data[4:6])),
		XMax: int16(binary.BigEndian.Uint16(data[6:8])),
		YMax: int16(binary.BigEndian.Uint16(data[8:10])),
	}
	if result.XMin > result.XMax || result.YMin > result.YMax {
		return nil, fmt.Errorf("TrueType composite glyph %d has an inverted bounding box", gid)
	}
	cursor := 10
	more := true
	hasInstructions := false
	hasMyMetrics := false
	for more {
		if len(result.Components) >= opts.MaxComponents {
			return nil, fmt.Errorf("TrueType composite glyph %d exceeds component limit %d", gid, opts.MaxComponents)
		}
		if cursor+4 > len(data) {
			return nil, fmt.Errorf("TrueType composite glyph %d component header is truncated", gid)
		}
		flags := binary.BigEndian.Uint16(data[cursor : cursor+2])
		componentGID := binary.BigEndian.Uint16(data[cursor+2 : cursor+4])
		cursor += 4
		if flags&0xE010 != 0 {
			return nil, fmt.Errorf("TrueType composite glyph %d has reserved component flags %#x", gid, flags)
		}
		if _, _, validGID := loca.GlyphRange(componentGID); !validGID {
			return nil, fmt.Errorf("TrueType composite glyph %d references out-of-range component GID %d", gid, componentGID)
		}
		transformFlags := flags & (trueTypeCompositeHaveScale | trueTypeCompositeHaveXYScale | trueTypeCompositeHaveMatrix)
		if transformFlags != 0 && transformFlags&(transformFlags-1) != 0 {
			return nil, fmt.Errorf("TrueType composite glyph %d component has conflicting transform flags", gid)
		}
		if flags&trueTypeCompositeScaledOffset != 0 && flags&trueTypeCompositeUnscaledOffset != 0 {
			return nil, fmt.Errorf("TrueType composite glyph %d component has conflicting offset flags", gid)
		}
		component := TrueTypeCompositeComponent{
			GlyphID: componentGID,
			Flags: flags,
			ArgsAreXY: flags&trueTypeCompositeArgsXY != 0,
			XX: 1,
			YY: 1,
		}
		if flags&trueTypeCompositeArgWords != 0 {
			if cursor+4 > len(data) {
				return nil, fmt.Errorf("TrueType composite glyph %d word arguments are truncated", gid)
			}
			if component.ArgsAreXY {
				component.Arg1 = int16(binary.BigEndian.Uint16(data[cursor : cursor+2]))
				component.Arg2 = int16(binary.BigEndian.Uint16(data[cursor+2 : cursor+4]))
			} else {
				component.ParentPoint = binary.BigEndian.Uint16(data[cursor : cursor+2])
				component.ComponentPoint = binary.BigEndian.Uint16(data[cursor+2 : cursor+4])
			}
			cursor += 4
		} else {
			if cursor+2 > len(data) {
				return nil, fmt.Errorf("TrueType composite glyph %d byte arguments are truncated", gid)
			}
			if component.ArgsAreXY {
				component.Arg1 = int16(int8(data[cursor]))
				component.Arg2 = int16(int8(data[cursor+1]))
			} else {
				component.ParentPoint = uint16(data[cursor])
				component.ComponentPoint = uint16(data[cursor+1])
			}
			cursor += 2
		}
		readF2Dot14 := func() (float64, error) {
			if cursor+2 > len(data) {
				return 0, fmt.Errorf("transform data is truncated")
			}
			value := float64(int16(binary.BigEndian.Uint16(data[cursor:cursor+2]))) / 16384
			cursor += 2
			return value, nil
		}
		switch transformFlags {
		case trueTypeCompositeHaveScale:
			component.XX, err = readF2Dot14()
			if err == nil {
				component.YY = component.XX
			}
		case trueTypeCompositeHaveXYScale:
			component.XX, err = readF2Dot14()
			if err == nil {
				component.YY, err = readF2Dot14()
			}
		case trueTypeCompositeHaveMatrix:
			component.XX, err = readF2Dot14()
			if err == nil { component.XY, err = readF2Dot14() }
			if err == nil { component.YX, err = readF2Dot14() }
			if err == nil { component.YY, err = readF2Dot14() }
		}
		if err != nil {
			return nil, fmt.Errorf("TrueType composite glyph %d component transform: %w", gid, err)
		}
		if flags&trueTypeCompositeUseMyMetrics != 0 {
			if hasMyMetrics {
				return nil, fmt.Errorf("TrueType composite glyph %d has multiple USE_MY_METRICS components", gid)
			}
			hasMyMetrics = true
		}
		result.Components = append(result.Components, component)
		more = flags&trueTypeCompositeMore != 0
		if flags&trueTypeCompositeHaveInstructions != 0 && more {
			return nil, fmt.Errorf("TrueType composite glyph %d sets WE_HAVE_INSTRUCTIONS before its final component", gid)
		}
		hasInstructions = hasInstructions || flags&trueTypeCompositeHaveInstructions != 0
	}
	if hasInstructions {
		if cursor+2 > len(data) {
			return nil, fmt.Errorf("TrueType composite glyph %d instruction length is truncated", gid)
		}
		instructionLength := int(binary.BigEndian.Uint16(data[cursor : cursor+2]))
		cursor += 2
		if instructionLength > opts.MaxInstructionBytes || instructionLength > len(data)-cursor {
			return nil, fmt.Errorf("TrueType composite glyph %d instruction length %d is invalid", gid, instructionLength)
		}
		result.Instructions = append([]byte(nil), data[cursor:cursor+instructionLength]...)
		cursor += instructionLength
	}
	if err := validateTrueTypeGlyphPadding(data, cursor, gid); err != nil {
		return nil, err
	}
	return result, nil
}
