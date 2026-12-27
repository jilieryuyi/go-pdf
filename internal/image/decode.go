package image

import (
	"fmt"
	"math"
	"strconv"

	"github.com/jilieryuyi/go-pdf/internal/content"
	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// DecodeOptions bounds compressed input and decoded image samples.
type DecodeOptions struct {
	Inline InlineOptions
	MaxEncodedBytes int64
	// ReserveDecodedBytes accounts temporary filter and predictor buffers.
	// The callback must return a release function for every successful reservation.
	ReserveDecodedBytes func(int64) (func(), error)
}

// ParseInlineFilters converts an inline-image Filter/DecodeParms pair into the
// existing content-stream filter representation. It does not resolve indirect
// references or named resource aliases.
func ParseInlineFilters(dictionary syntax.Dictionary) ([]content.Filter, error) {
	values := make(map[string]syntax.Object, len(dictionary))
	for key, value := range dictionary {
		canonical, ok := inlineKey(key)
		if !ok { canonical = key }
		if _, exists := values[canonical]; exists {
			return nil, fmt.Errorf("duplicate inline image key %q after abbreviation normalization", canonical)
		}
		values[canonical] = value
	}
	filterValue, hasFilter := values["Filter"]
	paramsValue, hasParams := values["DecodeParms"]
	if !hasFilter {
		if hasParams {
			switch value := paramsValue.(type) {
			case syntax.Null:
				// A null DecodeParms value is a no-op when there is no filter.
			case syntax.Dictionary, syntax.Array:
				return nil, fmt.Errorf("inline image DecodeParms requires a Filter")
			default:
				return nil, fmt.Errorf("inline image DecodeParms must be a dictionary, null, or array")
			}
		}
		return nil, nil
	}
	var names []syntax.Name
	switch value := filterValue.(type) {
	case syntax.Name:
		names = []syntax.Name{value}
	case syntax.Array:
		if len(value) == 0 { return nil, fmt.Errorf("inline image Filter array must not be empty") }
		for index, item := range value {
			name, ok := item.(syntax.Name)
			if !ok { return nil, fmt.Errorf("inline image Filter[%d] must be a name", index) }
			names = append(names, name)
		}
	default:
		return nil, fmt.Errorf("inline image Filter must be a name or array of names")
	}
	filters := make([]content.Filter, len(names))
	for index, name := range names {
		canonical, err := canonicalFilter(string(name))
		if err != nil { return nil, fmt.Errorf("inline image Filter[%d]: %w", index, err) }
		filters[index].Name = canonical
	}
	if !hasParams { return filters, nil }
	params := make([]syntax.Object, len(filters))
	switch value := paramsValue.(type) {
	case syntax.Null:
		return filters, nil
	case syntax.Dictionary:
		if len(filters) == 0 {
			return nil, fmt.Errorf("inline image DecodeParms requires a Filter")
		}
		params[0] = value
	case syntax.Array:
		if len(value) != len(filters) {
			return nil, fmt.Errorf("inline image DecodeParms has %d entries for %d filters", len(value), len(filters))
		}
		copy(params, value)
	default:
		return nil, fmt.Errorf("inline image DecodeParms must be a dictionary, null, or array")
	}
	for index, raw := range params {
		if raw == nil { continue }
		if _, ok := raw.(syntax.Null); ok { continue }
		dict, ok := raw.(syntax.Dictionary)
		if !ok { return nil, fmt.Errorf("inline image DecodeParms[%d] must be a dictionary or null", index) }
		if err := applyDecodeParameters(&filters[index], dict); err != nil {
			return nil, fmt.Errorf("inline image DecodeParms[%d]: %w", index, err)
		}
	}
	return filters, nil
}

// DecodeInlineSamples validates the inline image dictionary, applies its
// supported filter chain under byte limits, and verifies the decoded packed
// sample length against the declared dimensions.
func DecodeInlineSamples(dictionary syntax.Dictionary, encoded []byte, opts DecodeOptions) (InlineSpec, []byte, error) {
	if opts.MaxEncodedBytes <= 0 { opts.MaxEncodedBytes = 64 << 20 }
	if int64(len(encoded)) > opts.MaxEncodedBytes {
		return InlineSpec{}, nil, fmt.Errorf("inline image encoded bytes %d exceed limit %d", len(encoded), opts.MaxEncodedBytes)
	}
	spec, err := InspectInlineImage(dictionary, opts.Inline)
	if err != nil { return InlineSpec{}, nil, err }
	filters, err := ParseInlineFilters(dictionary)
	if err != nil { return InlineSpec{}, nil, err }
	samples, err := content.DecodeWithBudget(encoded, filters, spec.SampleBytes, opts.ReserveDecodedBytes)
	if err != nil { return InlineSpec{}, nil, fmt.Errorf("decode inline image samples: %w", err) }
	if int64(len(samples)) != spec.SampleBytes {
		return InlineSpec{}, nil, fmt.Errorf("decoded inline image has %d sample bytes, expected %d", len(samples), spec.SampleBytes)
	}
	return spec, samples, nil
}

func canonicalFilter(name string) (string, error) {
	switch name {
	case "FlateDecode", "Fl": return "FlateDecode", nil
	case "LZWDecode", "LZW": return "LZWDecode", nil
	case "RunLengthDecode", "RL": return "RunLengthDecode", nil
	case "ASCIIHexDecode", "AHx": return "ASCIIHexDecode", nil
	case "ASCII85Decode", "A85": return "ASCII85Decode", nil
	default: return "", fmt.Errorf("unsupported inline image filter %q", name)
	}
}

func applyDecodeParameters(filter *content.Filter, dictionary syntax.Dictionary) error {
	for key, raw := range dictionary {
		var target *int
		switch key {
		case "Predictor":
			if filter.Name != "FlateDecode" && filter.Name != "LZWDecode" { return fmt.Errorf("Predictor parameters require FlateDecode or LZWDecode") }
			target = &filter.Predictor
		case "Colors":
			if filter.Name != "FlateDecode" && filter.Name != "LZWDecode" { return fmt.Errorf("Colors requires FlateDecode or LZWDecode") }
			target = &filter.Colors
		case "Columns":
			if filter.Name != "FlateDecode" && filter.Name != "LZWDecode" { return fmt.Errorf("Columns requires FlateDecode or LZWDecode") }
			target = &filter.Columns
		case "BitsPerComponent":
			if filter.Name != "FlateDecode" && filter.Name != "LZWDecode" { return fmt.Errorf("BitsPerComponent requires FlateDecode or LZWDecode") }
			target = &filter.BitsPerComponent
		case "EarlyChange":
			value, err := nonnegativeParameter(raw, key)
			if err != nil { return err }
			if value != 0 && value != 1 { return fmt.Errorf("EarlyChange must be 0 or 1") }
			filter.EarlyChange = &value
		default:
			return fmt.Errorf("unsupported DecodeParms key %q", key)
		}
		if target != nil {
			value, err := nonnegativeParameter(raw, key)
			if err != nil { return err }
			if key == "Predictor" && value != 1 && value != 2 && (value < 10 || value > 15) { return fmt.Errorf("unsupported Predictor %d", value) }
			if (key == "Colors" || key == "Columns") && value < 1 { return fmt.Errorf("%s must be positive", key) }
			if key == "BitsPerComponent" && value != 1 && value != 2 && value != 4 && value != 8 && value != 16 { return fmt.Errorf("unsupported BitsPerComponent %d", value) }
			*target = value
		}
	}
	return nil
}

func nonnegativeParameter(value syntax.Object, field string) (int, error) {
	number, ok := value.(syntax.Number)
	if !ok { return 0, fmt.Errorf("%s must be a number", field) }
	f := float64(number)
	if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f != math.Trunc(f) || f >= math.Ldexp(1, strconv.IntSize-1) {
		return 0, fmt.Errorf("%s must be a nonnegative platform-sized integer", field)
	}
	return int(f), nil
}

