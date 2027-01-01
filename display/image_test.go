package display

import (
	"bytes"
	"context"
	"errors"
	"math"
	"math/rand"
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func TestNewRGBAImageCopiesPixelStorage(t *testing.T) {
	input := []byte{10,20,30,255}
	image, err := NewRGBAImage(1, 1, input)
	if err != nil { t.Fatal(err) }
	input[0] = 99
	dst := []byte{0,0,0,0}
	if err := RasterizeImageRGBA(dst, image, geometry.Identity(), Tile{Width:1, Height:1}); err != nil { t.Fatal(err) }
	if !bytes.Equal(dst, []byte{10,20,30,255}) { t.Fatalf("pixels=%v, source mutation leaked", dst) }
	if image.Width() != 1 || image.Height() != 1 { t.Fatalf("image size=%dx%d", image.Width(), image.Height()) }
}

func TestRasterizeImageRGBAHonorsTileOffsetAndAffineTransform(t *testing.T) {
	image, err := NewRGBAImage(2, 1, []byte{255,0,0,255, 0,255,0,255})
	if err != nil { t.Fatal(err) }
	// Image pixels are doubled in target space and translated by (1,0).
	transform := geometry.Matrix{A:2, D:2, E:1}
	dst := make([]byte, 3*4)
	if err := RasterizeImageRGBA(dst, image, transform, Tile{X:1, Y:0, Width:3, Height:1}); err != nil { t.Fatal(err) }
	want := []byte{255,0,0,255, 255,0,0,255, 0,255,0,255}
	if !bytes.Equal(dst, want) { t.Fatalf("pixels=%v, want %v", dst, want) }
}

func TestRasterizeImageRGBACompositesStraightAlpha(t *testing.T) {
	image, err := NewRGBAImage(1, 1, []byte{255,0,0,128})
	if err != nil { t.Fatal(err) }
	dst := []byte{0,0,255,255}
	if err := RasterizeImageRGBA(dst, image, geometry.Identity(), Tile{Width:1, Height:1}); err != nil { t.Fatal(err) }
	if !bytes.Equal(dst, []byte{128,0,127,255}) { t.Fatalf("source-over pixel=%v", dst) }
}

func TestRasterizeImageRGBALeavesOutsidePixelsUnchanged(t *testing.T) {
	image, err := NewRGBAImage(1, 1, []byte{1,2,3,255})
	if err != nil { t.Fatal(err) }
	dst := []byte{9,8,7,6, 5,4,3,2}
	if err := RasterizeImageRGBA(dst, image, geometry.Identity(), Tile{X:1, Y:0, Width:2, Height:1}); err != nil { t.Fatal(err) }
	if !bytes.Equal(dst, []byte{9,8,7,6, 5,4,3,2}) { t.Fatalf("outside pixels changed: %v", dst) }
}

func TestRasterizeImageRGBARejectsInvalidInputsWithoutMutation(t *testing.T) {
	image, err := NewRGBAImage(1, 1, []byte{1,2,3,255})
	if err != nil { t.Fatal(err) }
	dst := []byte{7,7,7,7}
	if err := RasterizeImageRGBA(dst, image, geometry.Matrix{}, Tile{Width:1, Height:1}); err == nil { t.Fatal("singular transform accepted") }
	if !bytes.Equal(dst, []byte{7,7,7,7}) { t.Fatalf("destination changed on validation error: %v", dst) }
	if _, err := NewRGBAImage(1, 1, []byte{1,2,3}); err == nil { t.Fatal("short image data accepted") }
	if _, err := NewRGBAImage(0, 1, nil); err == nil { t.Fatal("zero image width accepted") }
	if err := RasterizeImageRGBA(dst[:3], image, geometry.Identity(), Tile{Width:1, Height:1}); err == nil { t.Fatal("short destination accepted") }
}

func TestDisplayCommandCarriesImage(t *testing.T) {
	image, err := NewRGBAImage(1, 1, []byte{1,2,3,255})
	if err != nil { t.Fatal(err) }
	list := &List{}
	list.Append(Command{Kind:KindImage, Bounds:geometry.Rect{Min:geometry.Point{}, Max:geometry.Point{X:1,Y:1}}, Transform:geometry.Identity(), Image:image})
	if list.Len() != 1 || list.Commands[0].Kind != KindImage || list.Commands[0].Image != image {
		t.Fatal("image command was not retained")
	}
}

func TestRasterizeImageCommandRGBA(t *testing.T) {
	image, err := NewRGBAImage(1, 1, []byte{20,40,60,255})
	if err != nil { t.Fatal(err) }
	command := Command{Kind:KindImage, Image:image, Transform:geometry.Identity()}
	dst := make([]byte, 4)
	if err := RasterizeImageCommandRGBA(dst, command, Tile{Width:1, Height:1}); err != nil { t.Fatal(err) }
	if !bytes.Equal(dst, []byte{20,40,60,255}) { t.Fatalf("command pixels=%v", dst) }
	if err := RasterizeImageCommandRGBA(dst, Command{Kind:KindPath}, Tile{Width:1, Height:1}); err == nil { t.Fatal("non-image command accepted") }
}

func FuzzRasterizeImageRGBA(f *testing.F) {
	f.Add(uint8(1), uint8(1), []byte{10,20,30,255})
	f.Add(uint8(2), uint8(1), []byte{255,0,0,255,0,255,0,128})
	f.Fuzz(func(t *testing.T, width, height uint8, pixels []byte) {
		if width == 0 || width > 16 || height == 0 || height > 16 || len(pixels) > 1024 { t.Skip() }
		want := int(width)*int(height)*4
		if len(pixels) != want { t.Skip() }
		image, err := NewRGBAImage(int(width), int(height), pixels)
		if err != nil { t.Fatal(err) }
		dst := make([]byte, want)
		if err := RasterizeImageRGBA(dst, image, geometry.Identity(), Tile{Width:int(width), Height:int(height)}); err != nil { t.Fatal(err) }
		if !bytes.Equal(dst, pixels) { t.Fatalf("identity raster changed pixels: got %v want %v", dst, pixels) }
	})
}

func TestNewRGBAImageWithOptionsEnforcesCopyBudget(t *testing.T) {
	pixels := []byte{1, 2, 3, 255}
	if _, err := NewRGBAImageWithOptions(1, 1, pixels, RGBAImageOptions{MaxBytes: 3}); err == nil {
		t.Fatal("image exceeding the defensive-copy budget was accepted")
	}
	image, err := NewRGBAImageWithOptions(1, 1, pixels, RGBAImageOptions{MaxBytes: 4})
	if err != nil {
		t.Fatalf("image at exact byte budget was rejected: %v", err)
	}
	if image.Width() != 1 || image.Height() != 1 {
		t.Fatalf("image dimensions = %dx%d", image.Width(), image.Height())
	}
}


func TestRasterizeImageCommandRGBAHonorsActiveClip(t *testing.T) {
	image, err := NewRGBAImage(2, 1, []byte{255, 0, 0, 255, 0, 255, 0, 255})
	if err != nil { t.Fatal(err) }
	clip := ClipRegion{Contours: []Contour{{Points: []geometry.Point{
		{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1},
	}, Closed: true}}}
	command := Command{
		Kind: KindImage, Image: image, Transform: geometry.Identity(),
		ClipTransform: geometry.Identity(), ActiveClips: []ClipRegion{clip},
	}
	dst := make([]byte, 8)
	if err := RasterizeImageCommandRGBA(dst, command, Tile{Width: 2, Height: 1}); err != nil { t.Fatal(err) }
	if !bytes.Equal(dst, []byte{255, 0, 0, 255, 0, 0, 0, 0}) {
		t.Fatalf("clipped image pixels = %v", dst)
	}
}


func TestNewRGBAImageFromOwnedPixelsTransfersStorage(t *testing.T) {
	input := []byte{10, 20, 30, 255}
	image, err := NewRGBAImageFromOwnedPixels(1, 1, input, RGBAImageOptions{MaxBytes: 4})
	if err != nil { t.Fatal(err) }
	if &image.pixels[0] != &input[0] { t.Fatal("owned constructor allocated a second pixel buffer") }
	if image.Width() != 1 || image.Height() != 1 { t.Fatalf("image dimensions = %dx%d", image.Width(), image.Height()) }
}

func TestNewRGBAImageFromOwnedPixelsValidatesBeforeTransfer(t *testing.T) {
	input := []byte{1, 2, 3}
	if _, err := NewRGBAImageFromOwnedPixels(1, 1, input, RGBAImageOptions{}); err == nil { t.Fatal("short pixel storage accepted") }
	if input[0] != 1 { t.Fatal("input unexpectedly changed on validation failure") }
}


func TestNewRGBAImageFromOwnedPixelsCompactsOversizedBackingArray(t *testing.T) {
	backing := make([]byte, 64)
	copy(backing, []byte{10, 20, 30, 255})
	input := backing[:4]
	image, err := NewRGBAImageFromOwnedPixels(1, 1, input, RGBAImageOptions{MaxBytes: 4})
	if err != nil {
		t.Fatal(err)
	}
	if &image.pixels[0] == &input[0] {
		t.Fatal("owned constructor retained an oversized backing array")
	}
	backing[0] = 99
	if image.pixels[0] != 10 {
		t.Fatalf("image retained caller backing storage: first pixel byte = %d", image.pixels[0])
	}
	if cap(image.pixels) > len(image.pixels) {
		t.Fatalf("retained pixel capacity = %d, length = %d", cap(image.pixels), len(image.pixels))
	}
}


func TestNewRGBAImageFromOwnedPixelsRequiresDedicatedAllocation(t *testing.T) {
	backing := make([]byte, 64)
	input := backing[:4:4]
	image, err := NewRGBAImageFromOwnedPixels(1, 1, input, RGBAImageOptions{MaxBytes: 4})
	if err != nil {
		t.Fatal(err)
	}
	// A restricted-capacity slice still aliases its full backing allocation.
	// This documents why the ownership-transfer API requires dedicated input.
	if &image.pixels[0] != &backing[0] {
		t.Fatal("expected ownership transfer to preserve the supplied allocation")
	}
	if cap(image.pixels) != len(image.pixels) {
		t.Fatalf("visible capacity = %d, want %d", cap(image.pixels), len(image.pixels))
	}
}


func TestRasterizeImageRGBAWithClipsPrecomputesIntersectionAndFillRules(t *testing.T) {
	image, err := NewRGBAImage(3, 1, []byte{
		255, 0, 0, 255,
		0, 255, 0, 255,
		0, 0, 255, 255,
	})
	if err != nil {
		t.Fatal(err)
	}
	rect := func(x0, x1 float64) Contour {
		return Contour{Closed: true, Points: []geometry.Point{
			{X: x0, Y: 0}, {X: x1, Y: 0}, {X: x1, Y: 1}, {X: x0, Y: 1},
		}}
	}
	clips := []ClipRegion{
		{
			Contours: []Contour{rect(0, 3), rect(1, 2)},
			EvenOdd: true,
		},
		{
			Contours: []Contour{rect(0, 3)},
		},
	}
	dst := make([]byte, 3*4)
	if err := RasterizeImageRGBAWithClips(dst, image, geometry.Identity(), Tile{Width: 3, Height: 1}, clips, geometry.Identity()); err != nil {
		t.Fatal(err)
	}
	want := []byte{
		255, 0, 0, 255,
		0, 0, 0, 0,
		0, 0, 255, 255,
	}
	if !bytes.Equal(dst, want) {
		t.Fatalf("clipped pixels = %v, want %v", dst, want)
	}
}

func BenchmarkRasterizeImageRGBAWithClips(b *testing.B) {
	pixels := make([]byte, 128*128*4)
	for i := 3; i < len(pixels); i += 4 {
		pixels[i] = 255
	}
	image, err := NewRGBAImage(128, 128, pixels)
	if err != nil {
		b.Fatal(err)
	}
	clip := ClipRegion{Contours: []Contour{{
		Closed: true,
		Points: []geometry.Point{{X: 8, Y: 8}, {X: 120, Y: 8}, {X: 120, Y: 120}, {X: 8, Y: 120}},
	}}}
	dst := make([]byte, len(pixels))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := RasterizeImageRGBAWithClips(dst, image, geometry.Identity(), Tile{Width: 128, Height: 128}, []ClipRegion{clip}, geometry.Identity()); err != nil {
			b.Fatal(err)
		}
	}
}


func TestRasterizeImageRGBAWithClipsAdvancesAffineSamplesAcrossRows(t *testing.T) {
	pixels := []byte{
		255, 0, 0, 255, 0, 255, 0, 255,
		0, 0, 255, 255, 255, 255, 0, 255,
	}
	image, err := NewRGBAImage(2, 2, pixels)
	if err != nil {
		t.Fatal(err)
	}
	// The clip transform doubles user-space coordinates, so the inverse
	// clip sample advances by 0.5 in both axes for each target pixel.
	clip := ClipRegion{Contours: []Contour{{
		Closed: true,
		Points: []geometry.Point{{X: 0, Y: 0}, {X: 0.5, Y: 0}, {X: 0.5, Y: 1}, {X: 0, Y: 1}},
	}}}
	dst := make([]byte, len(pixels))
	if err := RasterizeImageRGBAWithClips(
		dst, image, geometry.Identity(), Tile{Width: 2, Height: 2},
		[]ClipRegion{clip}, geometry.Matrix{A: 2, D: 2},
	); err != nil {
		t.Fatal(err)
	}
	want := []byte{
		255, 0, 0, 255, 0, 0, 0, 0,
		0, 0, 255, 255, 0, 0, 0, 0,
	}
	if !bytes.Equal(dst, want) {
		t.Fatalf("affine clipped pixels = %v, want %v", dst, want)
	}
}


func TestRasterizeImageRGBARestrictsWorkToTransformedImageBounds(t *testing.T) {
	image, err := NewRGBAImage(2, 1, []byte{
		255, 0, 0, 255,
		0, 255, 0, 255,
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("disjoint image leaves tile unchanged", func(t *testing.T) {
		dst := bytes.Repeat([]byte{7, 8, 9, 10}, 16)
		before := append([]byte(nil), dst...)
		if err := RasterizeImageRGBA(dst, image, geometry.Matrix{A: 1, D: 1, E: 1000}, Tile{Width: 4, Height: 4}); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(dst, before) {
			t.Fatalf("disjoint image changed destination: got %v want %v", dst, before)
		}
	})

	t.Run("rotated image matches direct inverse sampling", func(t *testing.T) {
		transform := geometry.Matrix{A: 0, B: 1, C: -1, D: 0, E: 2, F: 0}
		tile := Tile{Width: 3, Height: 3}
		dst := bytes.Repeat([]byte{11, 12, 13, 14}, tile.Width*tile.Height)
		want := append([]byte(nil), dst...)
		inverse, ok := transform.Inverse()
		if !ok {
			t.Fatal("test transform is not invertible")
		}
		for y := 0; y < tile.Height; y++ {
			for x := 0; x < tile.Width; x++ {
				source := inverse.Transform(geometry.Point{X: float64(x) + 0.5, Y: float64(y) + 0.5})
				if source.X < 0 || source.Y < 0 || source.X >= float64(image.width) || source.Y >= float64(image.height) {
					continue
				}
				sx, sy := int(math.Floor(source.X)), int(math.Floor(source.Y))
				offset := (y*tile.Width + x) * 4
				compositePixelOver(want[offset:offset+4], image.pixels[(sy*image.width+sx)*4:(sy*image.width+sx+1)*4])
			}
		}
		if err := RasterizeImageRGBA(dst, image, transform, tile); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(dst, want) {
			t.Fatalf("rotated raster = %v, want direct inverse result %v", dst, want)
		}
	})
}


func TestImageTileSampleBoundsAreConservativeAcrossAffineTransforms(t *testing.T) {
	image := &RGBAImage{width: 3, height: 2}
	tile := Tile{X: 3, Y: 5, Width: 17, Height: 13}
	transforms := []struct {
		name string
		matrix geometry.Matrix
	}{
		{"fractional scale and translation", geometry.Matrix{A: 1.25, D: 0.75, E: 4.2, F: 5.1}},
		{"rotation", geometry.Matrix{A: 0.8, B: 0.6, C: -0.6, D: 0.8, E: 8, F: 6}},
		{"shear", geometry.Matrix{A: 1, B: 0.35, C: -0.4, D: 1, E: 6, F: 7}},
		{"reflection", geometry.Matrix{A: -1, D: 1, E: 12, F: 6}},
		{"negative scale", geometry.Matrix{A: -1.5, D: -0.75, E: 12, F: 12}},
		{"rotation and shear", geometry.Matrix{A: 0.7, B: 0.9, C: -0.3, D: 1.1, E: 7, F: 5}},
	}
	for _, tc := range transforms {
		t.Run(tc.name, func(t *testing.T) {
			x0, y0, x1, y1, err := imageTileSampleBounds(image, tc.matrix, tile)
			if err != nil {
				t.Fatal(err)
			}
			if x0 < 0 || y0 < 0 || x1 > tile.Width || y1 > tile.Height || x0 > x1 || y0 > y1 {
				t.Fatalf("invalid sample bounds (%d,%d)-(%d,%d)", x0, y0, x1, y1)
			}
			inverse, ok := tc.matrix.Inverse()
			if !ok {
				t.Fatal("test transform is singular")
			}
			for y := 0; y < tile.Height; y++ {
				for x := 0; x < tile.Width; x++ {
					target := geometry.Point{X: float64(tile.X+x) + 0.5, Y: float64(tile.Y+y) + 0.5}
					source := inverse.Transform(target)
					if source.X >= 0 && source.Y >= 0 && source.X < float64(image.width) && source.Y < float64(image.height) {
						if x < x0 || x >= x1 || y < y0 || y >= y1 {
							t.Fatalf("bounds omitted covered pixel (%d,%d), inverse sample=%+v, range=(%d,%d)-(%d,%d)", x, y, source, x0, y0, x1, y1)
						}
					}
				}
			}
		})
	}
}

func TestImageTileSampleBoundsRejectsNonFiniteTransformedCorners(t *testing.T) {
	image := &RGBAImage{width: 1, height: 1}
	_, _, _, _, err := imageTileSampleBounds(image, geometry.Matrix{A: math.Inf(1), D: 1}, Tile{Width: 2, Height: 2})
	if err == nil {
		t.Fatal("accepted non-finite transformed image bounds")
	}
}

func BenchmarkRasterizeSmallImageInLargeTile(b *testing.B) {
	image, err := NewRGBAImage(16, 16, bytes.Repeat([]byte{30, 60, 90, 255}, 16*16))
	if err != nil {
		b.Fatal(err)
	}
	const size = 512
	dst := make([]byte, size*size*4)
	transform := geometry.Matrix{A: 1, D: 1, E: 240, F: 240}
	tile := Tile{Width: size, Height: size}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := RasterizeImageRGBA(dst, image, transform, tile); err != nil {
			b.Fatal(err)
		}
	}
}


func TestImageTileSampleBoundsRandomizedAffineCoverage(t *testing.T) {
	rng := rand.New(rand.NewSource(20261228))
	for iteration := 0; iteration < 500; iteration++ {
		imageWidth, imageHeight := 1+rng.Intn(12), 1+rng.Intn(12)
		image := &RGBAImage{width: imageWidth, height: imageHeight}
		a := rng.Float64()*4 - 2
		b := rng.Float64()*4 - 2
		c := rng.Float64()*4 - 2
		d := rng.Float64()*4 - 2
		// Keep the determinant away from zero so inverse sampling is stable.
		if math.Abs(a*d-b*c) < 0.2 {
			d += 1.5
		}
		transform := geometry.Matrix{
			A: a, B: b, C: c, D: d,
			E: rng.Float64()*80 - 40,
			F: rng.Float64()*80 - 40,
		}
		tile := Tile{
			X: rng.Intn(31), Y: rng.Intn(31),
			Width: 1 + rng.Intn(24), Height: 1 + rng.Intn(24),
		}
		x0, y0, x1, y1, err := imageTileSampleBounds(image, transform, tile)
		if err != nil {
			t.Fatalf("iteration %d: bounds error: %v", iteration, err)
		}
		inverse, ok := transform.Inverse()
		if !ok {
			t.Fatalf("iteration %d: generated singular transform", iteration)
		}
		for y := 0; y < tile.Height; y++ {
			for x := 0; x < tile.Width; x++ {
				target := geometry.Point{X: float64(tile.X+x) + 0.5, Y: float64(tile.Y+y) + 0.5}
				source := inverse.Transform(target)
				if source.X >= 0 && source.Y >= 0 &&
					source.X < float64(imageWidth) && source.Y < float64(imageHeight) {
					if x < x0 || x >= x1 || y < y0 || y >= y1 {
						t.Fatalf("iteration %d omitted covered pixel (%d,%d): source=%+v bounds=(%d,%d)-(%d,%d) transform=%+v",
							iteration, x, y, source, x0, y0, x1, y1, transform)
					}
				}
			}
		}
	}
}


type cancelAfterImageContextChecks struct {
	context.Context
	calls int
	cancelAt int
}

func (c *cancelAfterImageContextChecks) Err() error {
	c.calls++
	if c.calls >= c.cancelAt {
		return context.Canceled
	}
	return nil
}

func TestNewRGBAImageFromOwnedPixelsContextCancelsDuringCompaction(t *testing.T) {
	backing := make([]byte, (96<<10)+64)
	for i := range backing {
		backing[i] = byte(i)
	}
	input := backing[:96<<10]
	ctx := &cancelAfterImageContextChecks{Context: context.Background(), cancelAt: 4}
	image, err := NewRGBAImageFromOwnedPixelsContext(ctx, (96<<10)/4, 1, input, RGBAImageOptions{MaxBytes: len(input)})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("constructor error = %v after %d checks, want context.Canceled", err, ctx.calls)
	}
	if image != nil {
		t.Fatal("canceled constructor returned an image")
	}
	if len(input) != 96<<10 || input[0] != 0 {
		t.Fatal("canceled constructor changed caller-owned pixels")
	}
}

func TestNewRGBAImageFromOwnedPixelsContextHonorsPreCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	image, err := NewRGBAImageFromOwnedPixelsContext(ctx, 1, 1, []byte{1, 2, 3, 4}, RGBAImageOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("constructor error = %v, want context.Canceled", err)
	}
	if image != nil {
		t.Fatal("pre-canceled constructor returned an image")
	}
}
