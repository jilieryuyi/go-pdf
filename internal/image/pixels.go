package image

import (
	"context"
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// PixelOptions bounds the RGBA output allocation.
type PixelOptions struct {
	MaxPixelBytes int64
}

// ConvertInlineSamples expands packed inline-image samples into row-major RGBA8.
// It supports DeviceGray, DeviceRGB, DeviceCMYK, and Indexed images. Image masks
// are deliberately rejected because their paint color belongs to the graphics state.
func ConvertInlineSamples(spec InlineSpec, dictionary syntax.Dictionary, samples []byte, opts PixelOptions) ([]byte, error) {
	return ConvertInlineSamplesContext(context.Background(), spec, dictionary, samples, opts)
}

// ConvertInlineSamplesContext is the cancellable variant of ConvertInlineSamples.
// It checks cancellation before allocation, between rows, and periodically while
// processing very wide rows.
func ConvertInlineSamplesContext(ctx context.Context, spec InlineSpec, dictionary syntax.Dictionary, samples []byte, opts PixelOptions) ([]byte, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil image conversion context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if spec.ImageMask {
		return nil, fmt.Errorf("image-mask samples require graphics-state paint color")
	}
	if spec.Width <= 0 || spec.Height <= 0 || spec.BitsPerComponent != 1 && spec.BitsPerComponent != 2 && spec.BitsPerComponent != 4 && spec.BitsPerComponent != 8 && spec.BitsPerComponent != 16 {
		return nil, fmt.Errorf("invalid inline image sample specification")
	}
	expectedComponents := 0
	switch spec.ColorSpace {
	case "DeviceGray": expectedComponents = 1
	case "DeviceRGB": expectedComponents = 3
	case "DeviceCMYK": expectedComponents = 4
	case "Indexed": expectedComponents = 1
	default: return nil, fmt.Errorf("unsupported inline image pixel color space %q", spec.ColorSpace)
	}
	if spec.Components != expectedComponents {
		return nil, fmt.Errorf("inline image component count %d does not match %s", spec.Components, spec.ColorSpace)
	}
	maxPixelInt64 := int64(^uint64(0) >> 1)
	if int64(spec.Width) > maxPixelInt64/int64(expectedComponents)/int64(spec.BitsPerComponent) { return nil, fmt.Errorf("inline image row size overflows") }
	rowBits := int64(spec.Width) * int64(expectedComponents) * int64(spec.BitsPerComponent)
	expectedRowBytes := rowBits / 8
	if rowBits%8 != 0 { expectedRowBytes++ }
	if spec.RowBytes != expectedRowBytes || spec.SampleBytes < 0 || int64(len(samples)) != spec.SampleBytes || int64(spec.Height) > math.MaxInt64/spec.RowBytes || spec.RowBytes*int64(spec.Height) != spec.SampleBytes {
		return nil, fmt.Errorf("inline image sample length does not match specification")
	}
	if opts.MaxPixelBytes <= 0 {
		opts.MaxPixelBytes = 512 << 20
	}

	if int64(spec.Width) > maxPixelInt64/int64(spec.Height) { return nil, fmt.Errorf("inline image pixel count overflows") }
	pixelCount := int64(spec.Width) * int64(spec.Height)
	maxInt := int64(int(^uint(0) >> 1))
	if pixelCount > maxPixelInt64/4 || pixelCount*4 > maxInt || pixelCount*4 > opts.MaxPixelBytes {
		return nil, fmt.Errorf("inline image RGBA output exceeds byte limit %d", opts.MaxPixelBytes)
	}
	decode, err := inlineDecodeArray(dictionary, spec)
	if err != nil {
		return nil, err
	}
	var palette []byte
	var paletteComponents int
	if spec.ColorSpace == "Indexed" {
		palette, paletteComponents, err = indexedPalette(dictionary)
		if err != nil {
			return nil, err
		}
	}
	out := make([]byte, int(pixelCount*4))
	maxSample := float64((uint32(1) << uint(spec.BitsPerComponent)) - 1)
	if spec.BitsPerComponent == 16 {
		maxSample = 65535
	}
	for y := 0; y < spec.Height; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row := samples[int64(y)*spec.RowBytes : int64(y+1)*spec.RowBytes]
		for x := 0; x < spec.Width; x++ {
			if x&4095 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			var rgba [4]byte
			rgba[3] = 255
			switch spec.ColorSpace {
			case "Indexed":
				raw, readErr := packedSample(row, x, 0, 1, spec.BitsPerComponent)
				if readErr != nil { return nil, readErr }
				indexValue := decode[0] + float64(raw)/maxSample*(decode[1]-decode[0])
				index := int(math.Round(indexValue))
				maxIndex := len(palette)/paletteComponents - 1
				if index < 0 { index = 0 }; if index > maxIndex { index = maxIndex }
				base := index * paletteComponents
				switch paletteComponents {
				case 1: rgba[0], rgba[1], rgba[2] = palette[base], palette[base], palette[base]
				case 3: copy(rgba[:3], palette[base:base+3])
				case 4:
					c, m, yy, k := float64(palette[base])/255, float64(palette[base+1])/255, float64(palette[base+2])/255, float64(palette[base+3])/255
					rgba[0] = unitByte(1-math.Min(1,c+k)); rgba[1] = unitByte(1-math.Min(1,m+k)); rgba[2] = unitByte(1-math.Min(1,yy+k))
				}
			case "DeviceGray", "DeviceRGB", "DeviceCMYK":
				var values [4]float64
				for component := 0; component < spec.Components; component++ {
					raw, readErr := packedSample(row, x, component, spec.Components, spec.BitsPerComponent)
					if readErr != nil { return nil, readErr }
					values[component] = decode[component*2] + float64(raw)/maxSample*(decode[component*2+1]-decode[component*2])
				}
				switch spec.ColorSpace {
				case "DeviceGray":
					v := unitByte(values[0]); rgba[0], rgba[1], rgba[2] = v, v, v
				case "DeviceRGB":
					rgba[0], rgba[1], rgba[2] = unitByte(values[0]), unitByte(values[1]), unitByte(values[2])
				case "DeviceCMYK":
					c, m, yy, k := clampUnit(values[0]), clampUnit(values[1]), clampUnit(values[2]), clampUnit(values[3])
					rgba[0] = unitByte(1-math.Min(1,c+k)); rgba[1] = unitByte(1-math.Min(1,m+k)); rgba[2] = unitByte(1-math.Min(1,yy+k))
				}
			default:
				return nil, fmt.Errorf("unsupported inline image pixel color space %q", spec.ColorSpace)
			}
			offset := (y*spec.Width+x)*4
			copy(out[offset:offset+4], rgba[:])
		}
	}
	return out, nil
}

func inlineDecodeArray(dictionary syntax.Dictionary, spec InlineSpec) ([]float64, error) {
	var value syntax.Object
	for key, item := range dictionary {
		canonical, _ := inlineKey(key)
		if canonical == "Decode" { value = item }
	}
	components := spec.Components
	if spec.ColorSpace == "Indexed" { components = 1 }
	defaultMax := 1.0
	if spec.ColorSpace == "Indexed" {
		defaultMax = float64((uint32(1) << uint(spec.BitsPerComponent)) - 1)
		if spec.BitsPerComponent == 16 { defaultMax = 65535 }
		for key, raw := range dictionary {
			canonical, _ := inlineKey(key)
			if canonical != "ColorSpace" { continue }
			if colorArray, ok := raw.(syntax.Array); ok && len(colorArray) == 4 {
				if hival, ok := colorArray[2].(syntax.Number); ok { defaultMax = float64(hival) }
			}
		}
	}
	if value == nil {
		result := make([]float64, components*2)
		for i := 0; i < components; i++ { result[i*2+1] = defaultMax }
		return result, nil
	}
	array, ok := value.(syntax.Array)
	if !ok || len(array) != components*2 { return nil, fmt.Errorf("inline image Decode must contain %d numbers", components*2) }
	result := make([]float64, len(array))
	for i, item := range array {
		number, ok := item.(syntax.Number)
		if !ok || math.IsNaN(float64(number)) || math.IsInf(float64(number), 0) { return nil, fmt.Errorf("inline image Decode[%d] must be finite number", i) }
		result[i] = float64(number)
	}
	return result, nil
}

func indexedPalette(dictionary syntax.Dictionary) ([]byte, int, error) {
	for key, value := range dictionary {
		canonical, _ := inlineKey(key)
		if canonical != "ColorSpace" { continue }
		array, ok := value.(syntax.Array)
		if !ok || len(array) != 4 { break }
		base, ok := array[1].(syntax.Name); if !ok { break }
		_, components, err := deviceColorSpace(string(base)); if err != nil { return nil, 0, err }
		hival, ok := array[2].(syntax.Number); if !ok || hival < 0 || hival > 255 || math.Trunc(float64(hival)) != float64(hival) { break }
		lookup, ok := array[3].(syntax.String); if !ok { break }
		needed := (int(hival)+1)*components
		if len(lookup) < needed { return nil, 0, fmt.Errorf("Indexed lookup has %d bytes, need %d", len(lookup), needed) }
		return []byte(lookup[:needed]), components, nil
	}
	return nil, 0, fmt.Errorf("Indexed image is missing a valid palette")
}

func packedSample(row []byte, pixel, component, components, bits int) (uint32, error) {
	sampleIndex := int64(pixel)*int64(components)+int64(component)
	bitOffset := sampleIndex*int64(bits)
	if bitOffset < 0 || bitOffset+int64(bits) > int64(len(row))*8 { return 0, fmt.Errorf("packed inline image sample is outside row bounds") }
	if bits == 16 {
		offset := int(bitOffset / 8)
		return uint32(row[offset])<<8 | uint32(row[offset+1]), nil
	}
	value := uint32(0)
	for i := 0; i < bits; i++ {
		position := bitOffset+int64(i)
		value = value<<1 | uint32((row[position/8]>>(7-uint(position%8)))&1)
	}
	return value, nil
}

func clampUnit(value float64) float64 {
	if value < 0 { return 0 }; if value > 1 { return 1 }; return value
}

func unitByte(value float64) byte {
	return byte(math.Round(clampUnit(value)*255))
}
