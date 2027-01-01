// Package image validates PDF image dictionaries, decodes supported stream filters,
// and computes bounded sample layouts. Pixel conversion and image codecs are separate.
package image

import (
	"fmt"
	"math"
	"strconv"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// InlineOptions bounds the dimensions and uncompressed sample layout of an inline image.
type InlineOptions struct {
	MaxPixels int64
	MaxSampleBytes int64
}

// InlineSpec is the validated, codec-independent description of an inline image.
// SampleBytes is the expected packed sample size before codec decoding; it is not
// a promise about compressed input size or a decoded codec's peak memory use.
type InlineSpec struct {
	Width int
	Height int
	BitsPerComponent int
	Components int
	ColorSpace string
	ImageMask bool
	RowBytes int64
	SampleBytes int64
}

// InspectInlineImage validates the core dimensions, color space, and sample layout
// in a parsed BI dictionary. It accepts standard inline-image key abbreviations.
// Only DeviceGray, DeviceRGB, DeviceCMYK, and Indexed color spaces are recognized;
// other spaces fail explicitly instead of being guessed.
func InspectInlineImage(dictionary syntax.Dictionary, opts InlineOptions) (InlineSpec, error) {
	if opts.MaxPixels <= 0 { opts.MaxPixels = 100_000_000 }
	if opts.MaxSampleBytes <= 0 { opts.MaxSampleBytes = 512 << 20 }
	values := make(map[string]syntax.Object, len(dictionary))
	for key, value := range dictionary {
		canonical, ok := inlineKey(key)
		if !ok { canonical = key }
		if _, exists := values[canonical]; exists {
			return InlineSpec{}, fmt.Errorf("duplicate inline image key %q after abbreviation normalization", canonical)
		}
		values[canonical] = value
	}
	width, err := positiveInteger(values["Width"], "Width")
	if err != nil { return InlineSpec{}, err }
	height, err := positiveInteger(values["Height"], "Height")
	if err != nil { return InlineSpec{}, err }
	if int64(width) > opts.MaxPixels/int64(height) {
		return InlineSpec{}, fmt.Errorf("inline image pixel count exceeds limit %d", opts.MaxPixels)
	}
	mask := false
	if raw, exists := values["ImageMask"]; exists {
		value, ok := raw.(syntax.Boolean)
		if !ok { return InlineSpec{}, fmt.Errorf("ImageMask must be a boolean") }
		mask = bool(value)
	}
	bits := 8
	if raw, exists := values["BitsPerComponent"]; exists {
		bits, err = positiveInteger(raw, "BitsPerComponent")
		if err != nil { return InlineSpec{}, err }
	}
	if !mask {
		if _, exists := values["BitsPerComponent"]; !exists { return InlineSpec{}, fmt.Errorf("BitsPerComponent is required unless ImageMask is true") }
		if _, exists := values["ColorSpace"]; !exists { return InlineSpec{}, fmt.Errorf("ColorSpace is required unless ImageMask is true") }
	}
	if mask {
		if _, exists := values["BitsPerComponent"]; exists && bits != 1 {
			return InlineSpec{}, fmt.Errorf("image mask BitsPerComponent must be 1")
		}
		bits = 1
	}
	if bits != 1 && bits != 2 && bits != 4 && bits != 8 && bits != 16 {
		return InlineSpec{}, fmt.Errorf("unsupported BitsPerComponent %d", bits)
	}
	space := "DeviceGray"
	components := 1
	if raw, exists := values["ColorSpace"]; exists && !mask {
		space, components, err = inlineColorSpace(raw)
		if err != nil { return InlineSpec{}, err }
	}
	if mask {
		if _, exists := values["ColorSpace"]; exists { return InlineSpec{}, fmt.Errorf("ImageMask must not specify ColorSpace") }
	}
	if space == "Indexed" && bits == 16 { return InlineSpec{}, fmt.Errorf("Indexed images do not support 16-bit samples") }
	maxInt64 := int64(^uint64(0) >> 1)
	if int64(width) > maxInt64/int64(components)/int64(bits) {
		return InlineSpec{}, fmt.Errorf("inline image row size overflows")
	}
	rowBits := int64(width)*int64(components)*int64(bits)
	rowBytes := rowBits/8
	if rowBits%8 != 0 { rowBytes++ }
	if rowBytes > maxInt64/int64(height) {
		return InlineSpec{}, fmt.Errorf("inline image sample size overflows")
	}
	sampleBytes := rowBytes*int64(height)
	if sampleBytes > opts.MaxSampleBytes {
		return InlineSpec{}, fmt.Errorf("inline image sample bytes %d exceed limit %d", sampleBytes, opts.MaxSampleBytes)
	}
	return InlineSpec{
		Width: width, Height: height, BitsPerComponent: bits, Components: components,
		ColorSpace: space, ImageMask: mask, RowBytes: rowBytes, SampleBytes: sampleBytes,
	}, nil
}

func positiveInteger(value syntax.Object, field string) (int, error) {
	number, ok := value.(syntax.Number)
	if !ok { return 0, fmt.Errorf("inline image %s must be a number", field) }
	f := float64(number)
	if math.IsNaN(f) || math.IsInf(f, 0) || f < 1 || math.Trunc(f) != f || f >= math.Ldexp(1, strconv.IntSize-1) {
		return 0, fmt.Errorf("inline image %s must be a positive platform-sized integer", field)
	}
	return int(f), nil
}

func inlineKey(key string) (string, bool) {
	switch key {
	case "W": return "Width", true
	case "H": return "Height", true
	case "BPC": return "BitsPerComponent", true
	case "CS": return "ColorSpace", true
	case "IM": return "ImageMask", true
	case "F": return "Filter", true
	case "D": return "Decode", true
	case "DP": return "DecodeParms", true
	default: return key, false
	}
}

func inlineColorSpace(value syntax.Object) (string, int, error) {
	name, ok := value.(syntax.Name)
	if ok {
		return deviceColorSpace(string(name))
	}
	array, ok := value.(syntax.Array)
	if !ok || len(array) != 4 {
		return "", 0, fmt.Errorf("unsupported inline image ColorSpace type %T", value)
	}
	family, ok := array[0].(syntax.Name)
	if !ok { return "", 0, fmt.Errorf("inline image ColorSpace array must start with a name") }
	if string(family) != "Indexed" && string(family) != "I" {
		return "", 0, fmt.Errorf("unsupported inline image color space family %q", family)
	}
	base, ok := array[1].(syntax.Name)
	if !ok { return "", 0, fmt.Errorf("Indexed color space base must be a name") }
	hivalNumber, ok := array[2].(syntax.Number)
	if !ok || math.IsNaN(float64(hivalNumber)) || math.IsInf(float64(hivalNumber), 0) || float64(hivalNumber) < 0 || float64(hivalNumber) > 255 || math.Trunc(float64(hivalNumber)) != float64(hivalNumber) {
		return "", 0, fmt.Errorf("Indexed hival must be an integer from 0 through 255")
	}
	lookup, ok := array[3].(syntax.String)
	if !ok { return "", 0, fmt.Errorf("Indexed lookup must be a string") }
	_, baseComponents, err := deviceColorSpace(string(base))
	if err != nil { return "", 0, fmt.Errorf("Indexed base: %w", err) }
	requiredLookupBytes := (int(float64(hivalNumber)) + 1) * baseComponents
	if len(lookup) < requiredLookupBytes {
		return "", 0, fmt.Errorf("Indexed lookup has %d bytes, need at least %d", len(lookup), requiredLookupBytes)
	}
	return "Indexed", 1, nil
}

func deviceColorSpace(name string) (string, int, error) {
	switch name {
	case "DeviceGray", "G": return "DeviceGray", 1, nil
	case "DeviceRGB", "RGB": return "DeviceRGB", 3, nil
	case "DeviceCMYK", "CMYK": return "DeviceCMYK", 4, nil
	default: return "", 0, fmt.Errorf("unsupported inline image color space %q", name)
	}
}
