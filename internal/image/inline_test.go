package image

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"testing"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func TestInspectInlineImageAbbreviatedRGB(t *testing.T) {
	spec, err := InspectInlineImage(syntax.Dictionary{
		"W": syntax.Number(2), "H": syntax.Number(3),
		"BPC": syntax.Number(8), "CS": syntax.Name("RGB"),
	}, InlineOptions{})
	if err != nil { t.Fatal(err) }
	if spec.Width != 2 || spec.Height != 3 || spec.Components != 3 || spec.RowBytes != 6 || spec.SampleBytes != 18 || spec.ColorSpace != "DeviceRGB" {
		t.Fatalf("unexpected inline image spec: %+v", spec)
	}
}

func TestInspectInlineImagePackedRowsAndMask(t *testing.T) {
	spec, err := InspectInlineImage(syntax.Dictionary{
		"Width": syntax.Number(9), "Height": syntax.Number(2),
		"BitsPerComponent": syntax.Number(1), "ColorSpace": syntax.Name("DeviceGray"),
	}, InlineOptions{})
	if err != nil { t.Fatal(err) }
	if spec.RowBytes != 2 || spec.SampleBytes != 4 { t.Fatalf("packed sample layout = %+v", spec) }

	mask, err := InspectInlineImage(syntax.Dictionary{
		"W": syntax.Number(9), "H": syntax.Number(2), "IM": syntax.Boolean(true),
	}, InlineOptions{})
	if err != nil { t.Fatal(err) }
	if !mask.ImageMask || mask.BitsPerComponent != 1 || mask.ColorSpace != "DeviceGray" || mask.SampleBytes != 4 {
		t.Fatalf("mask spec = %+v", mask)
	}
}

func TestInspectInlineImageIndexedColorSpace(t *testing.T) {
	spec, err := InspectInlineImage(syntax.Dictionary{
		"W": syntax.Number(4), "H": syntax.Number(1), "BPC": syntax.Number(4),
		"CS": syntax.Array{syntax.Name("Indexed"), syntax.Name("DeviceRGB"), syntax.Number(15), syntax.String(make([]byte, 48))},
	}, InlineOptions{})
	if err != nil { t.Fatal(err) }
	if spec.ColorSpace != "Indexed" || spec.Components != 1 || spec.RowBytes != 2 {
		t.Fatalf("indexed spec = %+v", spec)
	}
}

func TestInspectInlineImageRejectsMalformedAndOverBudgetValues(t *testing.T) {
	tests := []struct {
		name string
		dict syntax.Dictionary
		opts InlineOptions
	}{
		{"missing width", syntax.Dictionary{"H": syntax.Number(1)}, InlineOptions{}},
		{"missing bits", syntax.Dictionary{"W": syntax.Number(1), "H": syntax.Number(1), "CS": syntax.Name("G")}, InlineOptions{}},
		{"missing colorspace", syntax.Dictionary{"W": syntax.Number(1), "H": syntax.Number(1), "BPC": syntax.Number(8)}, InlineOptions{}},
		{"indexed 16-bit", syntax.Dictionary{"W": syntax.Number(1), "H": syntax.Number(1), "BPC": syntax.Number(16), "CS": syntax.Array{syntax.Name("Indexed"), syntax.Name("DeviceRGB"), syntax.Number(1), syntax.String(make([]byte, 6))}}, InlineOptions{}},
		{"fractional width", syntax.Dictionary{"W": syntax.Number(1.5), "H": syntax.Number(1)}, InlineOptions{}},
		{"negative width", syntax.Dictionary{"W": syntax.Number(-1), "H": syntax.Number(1)}, InlineOptions{}},
		{"unsupported bits", syntax.Dictionary{"W": syntax.Number(1), "H": syntax.Number(1), "BPC": syntax.Number(3)}, InlineOptions{}},
		{"unsupported color space", syntax.Dictionary{"W": syntax.Number(1), "H": syntax.Number(1), "CS": syntax.Name("Separation")}, InlineOptions{}},
		{"pixel budget", syntax.Dictionary{"W": syntax.Number(11), "H": syntax.Number(10)}, InlineOptions{MaxPixels: 100}},
		{"sample budget", syntax.Dictionary{"W": syntax.Number(10), "H": syntax.Number(10), "BPC": syntax.Number(8), "CS": syntax.Name("RGB")}, InlineOptions{MaxSampleBytes: 299}},
		{"mask with colorspace", syntax.Dictionary{"W": syntax.Number(1), "H": syntax.Number(1), "IM": syntax.Boolean(true), "CS": syntax.Name("G")}, InlineOptions{}},
		{"mask with invalid bits", syntax.Dictionary{"W": syntax.Number(1), "H": syntax.Number(1), "IM": syntax.Boolean(true), "BPC": syntax.Number(8)}, InlineOptions{}},
		{"alias collision", syntax.Dictionary{"W": syntax.Number(1), "Width": syntax.Number(1), "H": syntax.Number(1)}, InlineOptions{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := InspectInlineImage(tt.dict, tt.opts); err == nil { t.Fatal("expected validation error") }
		})
	}
}

func FuzzInspectInlineImage(f *testing.F) {
	f.Add(uint16(1), uint16(1), uint8(8), uint8(3))
	f.Add(uint16(4096), uint16(4096), uint8(16), uint8(4))
	f.Add(uint16(0), uint16(2), uint8(1), uint8(1))
	f.Fuzz(func(t *testing.T, width, height uint16, bits, components uint8) {
		spaces := []string{"DeviceGray", "DeviceRGB", "DeviceCMYK"}
		space := spaces[int(components)%len(spaces)]
		_, _ = InspectInlineImage(syntax.Dictionary{
			"Width": syntax.Number(width), "Height": syntax.Number(height),
			"BitsPerComponent": syntax.Number(bits), "ColorSpace": syntax.Name(space),
		}, InlineOptions{MaxPixels: 1<<20, MaxSampleBytes: 8<<20})
	})
}

func TestParseInlineFiltersAliasesAndDecodeParms(t *testing.T) {
	filters, err := ParseInlineFilters(syntax.Dictionary{
		"F": syntax.Array{syntax.Name("Fl"), syntax.Name("AHx")},
		"DP": syntax.Array{
			syntax.Dictionary{"Predictor": syntax.Number(11), "Colors": syntax.Number(3), "Columns": syntax.Number(1), "BitsPerComponent": syntax.Number(8)},
			syntax.Null{},
		},
	})
	if err != nil { t.Fatal(err) }
	if len(filters) != 2 || filters[0].Name != "FlateDecode" || filters[1].Name != "ASCIIHexDecode" {
		t.Fatalf("filters = %+v", filters)
	}
	if filters[0].Predictor != 11 || filters[0].Colors != 3 || filters[0].Columns != 1 || filters[0].BitsPerComponent != 8 {
		t.Fatalf("DecodeParms not applied: %+v", filters[0])
	}
}

func TestParseInlineFiltersRejectsMismatchedAndInvalidParameters(t *testing.T) {
	tests := []syntax.Dictionary{
		{"F": syntax.Array{syntax.Name("Fl"), syntax.Name("AHx")}, "DP": syntax.Array{syntax.Null{}}},
		{"F": syntax.Name("DCTDecode")},
		{"F": syntax.Name("Fl"), "DP": syntax.Dictionary{"EarlyChange": syntax.Number(2)}},
		{"F": syntax.Name("Fl"), "DP": syntax.Dictionary{"Unknown": syntax.Number(1)}},
		{"F": syntax.Name("Fl"), "DP": syntax.Dictionary{"Predictor": syntax.Number(3)}},
		{"F": syntax.Name("Fl"), "DP": syntax.Dictionary{"Colors": syntax.Number(0)}},
		{"F": syntax.Name("AHx"), "DP": syntax.Dictionary{"Columns": syntax.Number(1)}},
		{"F": syntax.Array{syntax.Name("Fl"), syntax.Number(3)}},
	}
	for i, dictionary := range tests {
		t.Run(fmt.Sprintf("case-%d", i), func(t *testing.T) {
			if _, err := ParseInlineFilters(dictionary); err == nil { t.Fatal("expected error") }
		})
	}
}

func TestParseInlineFiltersRejectsDecodeParmsWithoutFilter(t *testing.T) {
	for _, key := range []string{"DecodeParms", "DP"} {
		t.Run(key, func(t *testing.T) {
			if _, err := ParseInlineFilters(syntax.Dictionary{
				key: syntax.Dictionary{"Predictor": syntax.Number(1)},
			}); err == nil {
				t.Fatal("expected DecodeParms without Filter to be rejected")
			}
		})
	}
}

func TestParseInlineFiltersAllowsNullDecodeParmsWithoutFilter(t *testing.T) {
	filters, err := ParseInlineFilters(syntax.Dictionary{"DP": syntax.Null{}})
	if err != nil { t.Fatal(err) }
	if len(filters) != 0 { t.Fatalf("filters = %#v, want none", filters) }
}

func TestDecodeInlineSamplesFlateAndPNGDecodeParms(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	// PNG Sub predictor stores differences from the previous pixel. The first
	// RGB pixel is literal; the following two RGB pixels have zero deltas.
	_, _ = writer.Write([]byte{10, 20, 30, 0, 0, 0, 0, 0, 0})
	if err := writer.Close(); err != nil { t.Fatal(err) }
	dictionary := syntax.Dictionary{
		"W": syntax.Number(3), "H": syntax.Number(1), "BPC": syntax.Number(8), "CS": syntax.Name("RGB"),
		"F": syntax.Name("Fl"), "DP": syntax.Dictionary{
			"Predictor": syntax.Number(11), "Colors": syntax.Number(3), "Columns": syntax.Number(3), "BitsPerComponent": syntax.Number(8),
		},
	}
	filters, err := ParseInlineFilters(dictionary)
	if err != nil { t.Fatal(err) }
	if len(filters) != 1 || filters[0].Predictor != 11 || filters[0].Colors != 3 || filters[0].Columns != 3 || filters[0].BitsPerComponent != 8 {
		t.Fatalf("parsed predictor parameters = %#v", filters)
	}
	var reserved int64
	spec, samples, err := DecodeInlineSamples(dictionary, encoded.Bytes(), DecodeOptions{ReserveDecodedBytes: func(size int64) (func(), error) {
		reserved += size
		return func() { reserved -= size }, nil
	}})
	if err != nil { t.Fatal(err) }
	if reserved != 0 { t.Fatalf("decoded buffer budget leaked %d bytes", reserved) }
	if spec.SampleBytes != 9 || !bytes.Equal(samples, []byte{10, 20, 30, 10, 20, 30, 10, 20, 30}) {
		t.Fatalf("spec=%+v samples=%v", spec, samples)
	}
}

func TestDecodeInlineSamplesChecksDecodedLengthAndEncodedBudget(t *testing.T) {
	dictionary := syntax.Dictionary{"W": syntax.Number(2), "H": syntax.Number(1), "BPC": syntax.Number(8), "CS": syntax.Name("G")}
	if _, _, err := DecodeInlineSamples(dictionary, []byte{1}, DecodeOptions{}); err == nil {
		t.Fatal("expected decoded sample length mismatch")
	}
	if _, _, err := DecodeInlineSamples(dictionary, []byte{1, 2}, DecodeOptions{MaxEncodedBytes: 1}); err == nil {
		t.Fatal("expected encoded byte budget error")
	}
}

func FuzzParseInlineFilters(f *testing.F) {
	f.Add("Fl", "AHx", uint8(11))
	f.Add("LZW", "RL", uint8(2))
	f.Fuzz(func(t *testing.T, first, second string, predictor uint8) {
		if len(first) > 32 || len(second) > 32 { t.Skip() }
		_, _ = ParseInlineFilters(syntax.Dictionary{
			"Filter": syntax.Array{syntax.Name(first), syntax.Name(second)},
			"DecodeParms": syntax.Array{syntax.Dictionary{"Predictor": syntax.Number(predictor)}, syntax.Null{}},
		})
	})
}
