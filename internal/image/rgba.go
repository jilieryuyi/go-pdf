package image

import "github.com/jilieryuyi/go-pdf/internal/syntax"

// RGBAOptions combines compressed-input/sample decoding limits with the
// independent allocation limit for the final RGBA pixel buffer.
type RGBAOptions struct {
	Decode DecodeOptions
	Pixels PixelOptions
}

// DecodeInlineRGBA decodes supported inline-image stream filters, validates
// the packed sample layout, and converts the result to row-major RGBA8.
// The returned pixel slice is caller-owned.
func DecodeInlineRGBA(dictionary syntax.Dictionary, encoded []byte, opts RGBAOptions) (InlineSpec, []byte, error) {
	spec, samples, err := DecodeInlineSamples(dictionary, encoded, opts.Decode)
	if err != nil {
		return InlineSpec{}, nil, err
	}
	pixels, err := ConvertInlineSamples(spec, dictionary, samples, opts.Pixels)
	if err != nil {
		return InlineSpec{}, nil, err
	}
	return spec, pixels, nil
}
