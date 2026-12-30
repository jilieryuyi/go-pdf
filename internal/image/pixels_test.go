package image

import (
	"bytes"
	"context"
	"testing"
	"time"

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

func TestConvertInlineSamplesIndexedDefaultDecodeUsesFullSampleRange(t *testing.T) {
	dict := syntax.Dictionary{
		"W": syntax.Number(3), "H": syntax.Number(1), "BPC": syntax.Number(8),
		"CS": syntax.Array{syntax.Name("Indexed"), syntax.Name("DeviceRGB"), syntax.Number(1), syntax.String([]byte{
			10, 20, 30,
			40, 50, 60,
		})},
	}
	spec, err := InspectInlineImage(dict, InlineOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pixels, err := ConvertInlineSamples(spec, dict, []byte{0, 1, 255}, PixelOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{
		10, 20, 30, 255,
		40, 50, 60, 255,
		40, 50, 60, 255,
	}
	if !bytes.Equal(pixels, want) {
		t.Fatalf("Indexed pixels with default Decode = %v, want %v", pixels, want)
	}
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

func TestConvertInlineSamplesRejectsForgedComponentLayout(t *testing.T) {
	dict := syntax.Dictionary{"W": syntax.Number(1), "H": syntax.Number(1), "BPC": syntax.Number(8), "CS": syntax.Name("RGB")}
	spec, err := InspectInlineImage(dict, InlineOptions{})
	if err != nil { t.Fatal(err) }
	spec.Components = 1
	if _, err := ConvertInlineSamples(spec, dict, []byte{1, 2, 3}, PixelOptions{}); err == nil {
		t.Fatal("expected component layout validation error")
	}
}

func FuzzConvertInlineSamples(f *testing.F) {
	f.Add(uint8(2), uint8(1), uint8(8), []byte{0, 127})
	f.Add(uint8(9), uint8(2), uint8(1), []byte{0xff, 0x80, 0x00, 0x00})
	f.Add(uint8(3), uint8(2), uint8(4), []byte{0x12, 0x30, 0x45, 0x60})
	f.Fuzz(func(t *testing.T, width, height, bits uint8, samples []byte) {
		if width == 0 || width > 32 || height == 0 || height > 32 || len(samples) > 4096 { t.Skip() }
		if bits != 1 && bits != 2 && bits != 4 && bits != 8 && bits != 16 { t.Skip() }
		dict := syntax.Dictionary{"W": syntax.Number(width), "H": syntax.Number(height), "BPC": syntax.Number(bits), "CS": syntax.Name("G")}
		spec, err := InspectInlineImage(dict, InlineOptions{MaxPixels: 1024, MaxSampleBytes: 4096})
		if err != nil { t.Fatal(err) }
		_, _ = ConvertInlineSamples(spec, dict, samples, PixelOptions{MaxPixelBytes: 4096})
	})
}

func TestConvertInlineSamplesCMYKAndSixteenBit(t *testing.T) {
	cmyk := syntax.Dictionary{"W": syntax.Number(1), "H": syntax.Number(1), "BPC": syntax.Number(8), "CS": syntax.Name("CMYK")}
	spec, err := InspectInlineImage(cmyk, InlineOptions{})
	if err != nil { t.Fatal(err) }
	pixels, err := ConvertInlineSamples(spec, cmyk, []byte{0, 0, 0, 255}, PixelOptions{})
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(pixels, []byte{0, 0, 0, 255}) { t.Fatalf("CMYK black pixels = %v", pixels) }

	gray16 := syntax.Dictionary{"W": syntax.Number(2), "H": syntax.Number(1), "BPC": syntax.Number(16), "CS": syntax.Name("G")}
	spec, err = InspectInlineImage(gray16, InlineOptions{})
	if err != nil { t.Fatal(err) }
	pixels, err = ConvertInlineSamples(spec, gray16, []byte{0x12, 0x34, 0xff, 0xff}, PixelOptions{})
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(pixels, []byte{0x12,0x12,0x12,255, 255,255,255,255}) { t.Fatalf("16-bit gray pixels = %v", pixels) }
}

func TestDecodeInlineRGBAEndToEnd(t *testing.T) {
	dictionary := syntax.Dictionary{
		"W": syntax.Number(2), "H": syntax.Number(1), "BPC": syntax.Number(8),
		"CS": syntax.Name("G"),
	}
	spec, pixels, err := DecodeInlineRGBA(dictionary, []byte{0, 200}, RGBAOptions{})
	if err != nil { t.Fatal(err) }
	if spec.Width != 2 || spec.Height != 1 { t.Fatalf("spec dimensions = %dx%d", spec.Width, spec.Height) }
	if !bytes.Equal(pixels, []byte{0,0,0,255, 200,200,200,255}) { t.Fatalf("RGBA pixels = %v", pixels) }
	if _, _, err := DecodeInlineRGBA(dictionary, []byte{0, 200}, RGBAOptions{Pixels: PixelOptions{MaxPixelBytes: 7}}); err == nil {
		t.Fatal("expected RGBA output budget error")
	}
}

func TestConvertInlineSamplesContextRejectsCancellation(t *testing.T) {
	dict := syntax.Dictionary{"W": syntax.Number(1), "H": syntax.Number(1), "BPC": syntax.Number(8), "CS": syntax.Name("G")}
	spec, err := InspectInlineImage(dict, InlineOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ConvertInlineSamplesContext(ctx, spec, dict, []byte{127}, PixelOptions{}); err != context.Canceled {
		t.Fatalf("conversion error = %v, want context.Canceled", err)
	}
	if _, err := ConvertInlineSamplesContext(nil, spec, dict, []byte{127}, PixelOptions{}); err == nil {
		t.Fatal("expected nil context to be rejected")
	}
}

type cancelAfterErrChecksContext struct {
	checks int
	cancelAt int
}

func (c *cancelAfterErrChecksContext) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *cancelAfterErrChecksContext) Done() <-chan struct{} { return nil }
func (c *cancelAfterErrChecksContext) Err() error {
	c.checks++
	if c.checks >= c.cancelAt {
		return context.Canceled
	}
	return nil
}
func (c *cancelAfterErrChecksContext) Value(any) any { return nil }

func TestConvertInlineSamplesContextStopsDuringConversion(t *testing.T) {
	dict := syntax.Dictionary{"W": syntax.Number(8), "H": syntax.Number(2), "BPC": syntax.Number(8), "CS": syntax.Name("G")}
	spec, err := InspectInlineImage(dict, InlineOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := &cancelAfterErrChecksContext{cancelAt: 3}
	pixels, err := ConvertInlineSamplesContext(ctx, spec, dict, make([]byte, 16), PixelOptions{})
	if err != context.Canceled {
		t.Fatalf("conversion error = %v, want context.Canceled", err)
	}
	if pixels != nil {
		t.Fatalf("pixels = %d bytes, want nil after cancellation", len(pixels))
	}
	if ctx.checks != 3 {
		t.Fatalf("context checked %d times, want cancellation at third checkpoint", ctx.checks)
	}
}
