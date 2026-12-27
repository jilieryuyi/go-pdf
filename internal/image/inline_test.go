package image

import (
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
		"CS": syntax.Array{syntax.Name("Indexed"), syntax.Name("DeviceRGB"), syntax.Number(15), syntax.String{0, 1, 2}},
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
		{"indexed 16-bit", syntax.Dictionary{"W": syntax.Number(1), "H": syntax.Number(1), "BPC": syntax.Number(16), "CS": syntax.Array{syntax.Name("Indexed"), syntax.Name("DeviceRGB"), syntax.Number(1), syntax.String{0, 1, 2, 3, 4, 5}}}, InlineOptions{}},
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
