package image

import (
	"bytes"
	"testing"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func TestConvertInlineSamplesDeviceGrayAndDecode(t *testing.T) {
	dict := syntax.Dictionary{"W": syntax.Number(2), "H": syntax.Number(1), "BPC": syntax.Number(8), "CS": syntax.Name("G")}
	spec, err := InspectInlineImage(dict, InlineOptions{})
	if err != nil { t.Fatal(err) }
	pixels, err := ConvertInlineSamples(spec, dict, []byte{0, 255}, PixelOptions{})
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(pixels, []byte{0, 0, 0, 255, 255, 255, 255, 255}) { t.Fatalf("gray pixels = %v", pixels) }

	dict["Decode"] = syntax.Array{syntax.Number(1), syntax.Number(0)}
	pixels, err = ConvertInlineSamples(spec, dict, []byte{0, 255}, PixelOptions{})
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(pixels, []byte{255, 255, 255, 255, 0, 0, 0, 255}) { t.Fatalf("decoded gray pixels = %v", pixels) }
}

func TestConvertInlineSamplesRGBAndPackedRows(t *testing.T) {
	rgb := syntax.Dictionary{"W": syntax.Number(1), "H": syntax.Number(1), "BPC": syntax.Number(8), "CS": syntax.Name("RGB")}
	spec, err := InspectInlineImage(rgb, InlineOptions{})
	if err != nil { t.Fatal(err) }
	pixels, err := ConvertInlineSamples(spec, rgb, []byte{12, 34, 56}, PixelOptions{})
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(pixels, []byte{12, 34, 56, 255}) { t.Fatalf("RGB pixels = %v", pixels) }

	gray := syntax.Dictionary{"W": syntax.Number(3), "H": syntax.Number(1), "BPC": syntax.Number(1), "CS": syntax.Name("G")}
	spec, err = InspectInlineImage(gray, InlineOptions{})
	if err != nil { t.Fatal(err) }
	pixels, err = ConvertInlineSamples(spec, gray, []byte{0xa0}, PixelOptions{})
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(pixels, []byte{255,255,255,255, 0,0,0,255, 255,255,255,255}) { t.Fatalf("packed pixels = %v", pixels) }
}

func TestConvertInlineSamplesIndexedPalette(t *testing.T) {
	dict := syntax.Dictionary{
		"W": syntax.Number(2), "H": syntax.Number(1), "BPC": syntax.Number(1),
		"CS": syntax.Array{syntax.Name("Indexed"), syntax.Name("DeviceRGB"), syntax.Number(1), syntax.String([]byte{255,0,0, 0,255,0})},
	}
	spec, err := InspectInlineImage(dict, InlineOptions{})
	if err != nil { t.Fatal(err) }
	pixels, err := ConvertInlineSamples(spec, dict, []byte{0x40}, PixelOptions{})
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(pixels, []byte{255,0,0,255, 0,255,0,255}) { t.Fatalf("Indexed pixels = %v", pixels) }
}

func TestConvertInlineSamplesRejectsInvalidLengthDecodeAndBudget(t *testing.T) {
	dict := syntax.Dictionary{"W": syntax.Number(1), "H": syntax.Number(1), "BPC": syntax.Number(8), "CS": syntax.Name("G")}
	spec, err := InspectInlineImage(dict, InlineOptions{})
	if err != nil { t.Fatal(err) }
	if _, err := ConvertInlineSamples(spec, dict, nil, PixelOptions{}); err == nil { t.Fatal("expected sample length error") }
	if _, err := ConvertInlineSamples(spec, dict, []byte{1}, PixelOptions{MaxPixelBytes: 3}); err == nil { t.Fatal("expected output budget error") }
	dict["Decode"] = syntax.Array{syntax.Number(0)}
	if _, err := ConvertInlineSamples(spec, dict, []byte{1}, PixelOptions{}); err == nil { t.Fatal("expected malformed Decode error") }
}

func TestConvertInlineSamplesRejectsImageMaskWithoutPaintColor(t *testing.T) {
	dict := syntax.Dictionary{"W": syntax.Number(1), "H": syntax.Number(1), "IM": syntax.Boolean(true)}
	spec, err := InspectInlineImage(dict, InlineOptions{})
	if err != nil { t.Fatal(err) }
	if _, err := ConvertInlineSamples(spec, dict, []byte{0}, PixelOptions{}); err == nil { t.Fatal("expected image-mask paint color error") }
}
