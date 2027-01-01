package display

import (
	"context"
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/geometry"
)

// DefaultMaxRGBAImageBytes bounds the defensive copy made by NewRGBAImage.
const DefaultMaxRGBAImageBytes = 512 << 20

// RGBAImageOptions bounds immutable image storage.
type RGBAImageOptions struct {
	MaxBytes int
}

// RGBAImage is an immutable, tightly packed, straight-alpha RGBA8 image.
// Its pixel storage is private and is copied by NewRGBAImage.
type RGBAImage struct {
	width int
	height int
	pixels []byte
}

// NewRGBAImage validates and takes a defensive copy using the default byte budget.
func NewRGBAImage(width, height int, pixels []byte) (*RGBAImage, error) {
	return NewRGBAImageWithOptions(width, height, pixels, RGBAImageOptions{})
}

// NewRGBAImageWithOptions validates and copies RGBA8 pixels within MaxBytes.
func NewRGBAImageWithOptions(width, height int, pixels []byte, options RGBAImageOptions) (*RGBAImage, error) {
	return newRGBAImage(width, height, pixels, options, true)
}

// NewRGBAImageFromOwnedPixels transfers ownership of pixels into an immutable
// RGBAImage without making a second full-size allocation. The caller must pass
// a dedicated pixel allocation, not a subslice of a larger backing array (even
// if a full-slice expression restricts its capacity), and must not read or
// modify that allocation after a successful call. Go slice metadata cannot
// reveal a backing allocation's size when its capacity has been restricted.
// On error, ownership remains with the caller. This is intended for builders
// that have just decoded a private pixel buffer and can relinquish it.
func NewRGBAImageFromOwnedPixels(width, height int, pixels []byte, options RGBAImageOptions) (*RGBAImage, error) {
	return NewRGBAImageFromOwnedPixelsContext(context.Background(), width, height, pixels, options)
}

// NewRGBAImageFromOwnedPixelsContext transfers a dedicated pixel allocation
// into an immutable image, observing cancellation if the input must be
// compacted because its capacity exceeds its visible length. On error,
// ownership remains with the caller.
func NewRGBAImageFromOwnedPixelsContext(ctx context.Context, width, height int, pixels []byte, options RGBAImageOptions) (*RGBAImage, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	return newRGBAImageContext(ctx, width, height, pixels, options, false)
}

func newRGBAImage(width, height int, pixels []byte, options RGBAImageOptions, copyPixels bool) (*RGBAImage, error) {
	return newRGBAImageContext(context.Background(), width, height, pixels, options, copyPixels)
}

func newRGBAImageContext(ctx context.Context, width, height int, pixels []byte, options RGBAImageOptions, copyPixels bool) (*RGBAImage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("image dimensions must be positive")
	}
	maxInt := int(^uint(0) >> 1)
	if width > maxInt/height || width*height > maxInt/4 {
		return nil, fmt.Errorf("image RGBA size overflows int")
	}
	want := width * height * 4
	if len(pixels) != want {
		return nil, fmt.Errorf("RGBA image length %d does not match %dx%d (%d bytes)", len(pixels), width, height, want)
	}
	maxBytes := options.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxRGBAImageBytes
	}
	if want > maxBytes {
		return nil, fmt.Errorf("RGBA image needs %d bytes, budget is %d", want, maxBytes)
	}
	// A short view can retain a much larger backing array. Compact such
	// inputs before ownership transfer so MaxBytes also bounds retained
	// pixel storage rather than only the visible slice length.
	if copyPixels || cap(pixels) != len(pixels) {
		compacted := make([]byte, len(pixels))
		const chunkSize = 32 << 10
		for start := 0; start < len(pixels); start += chunkSize {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			end := start + chunkSize
			if end > len(pixels) {
				end = len(pixels)
			}
			copy(compacted[start:end], pixels[start:end])
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pixels = compacted
	}
	return &RGBAImage{width: width, height: height, pixels: pixels}, nil
}

func (i *RGBAImage) Width() int {
	if i == nil { return 0 }
	return i.width
}

func (i *RGBAImage) Height() int {
	if i == nil { return 0 }
	return i.height
}

// RasterizeImageRGBA draws an image into a tile. transform maps image-edge
// coordinates [0,width]x[0,height] into target pixel coordinates. Sampling is
// nearest-neighbor at target pixel centers; pixels outside the transformed
// image are left unchanged. The destination is straight-alpha RGBA8.
func RasterizeImageRGBA(dst []byte, image *RGBAImage, transform geometry.Matrix, tile Tile) error {
	return rasterizeImageRGBA(dst, image, transform, tile, nil, geometry.Identity())
}

// RasterizeImageRGBAWithClips rasterizes an image while enforcing clipping
// regions expressed in user space. clipTransform maps user space to target
// pixels; transform maps image pixel edges to target pixels.
func RasterizeImageRGBAWithClips(dst []byte, image *RGBAImage, transform geometry.Matrix, tile Tile, clips []ClipRegion, clipTransform geometry.Matrix) error {
	return rasterizeImageRGBA(dst, image, transform, tile, clips, clipTransform)
}

func rasterizeImageRGBA(dst []byte, image *RGBAImage, transform geometry.Matrix, tile Tile, clips []ClipRegion, clipTransform geometry.Matrix) error {
	if image == nil || image.width <= 0 || image.height <= 0 || len(image.pixels) != image.width*image.height*4 {
		return fmt.Errorf("invalid RGBA image")
	}
	if tile.X < 0 || tile.Y < 0 || tile.Width <= 0 || tile.Height <= 0 {
		return fmt.Errorf("tile has invalid target rectangle")
	}
	maxInt := int(^uint(0) >> 1)
	if tile.X > maxInt-tile.Width || tile.Y > maxInt-tile.Height || tile.Width > maxInt/tile.Height || tile.Width*tile.Height > maxInt/4 {
		return fmt.Errorf("tile dimensions overflow")
	}
	pixelCount := tile.Width * tile.Height
	if len(dst) != pixelCount*4 {
		return fmt.Errorf("RGBA destination length %d does not match tile (%d bytes)", len(dst), pixelCount*4)
	}
	inverse, ok := transform.Inverse()
	if !ok {
		return fmt.Errorf("image-to-target transform is not invertible")
	}
	// Validate the extreme sample centers before mutating dst. Affine
	// coordinates are bounded by these corners over the rectangular tile.
	corners := [...]geometry.Point{
		{X: float64(tile.X)+0.5, Y: float64(tile.Y)+0.5},
		{X: float64(tile.X+tile.Width)-0.5, Y: float64(tile.Y)+0.5},
		{X: float64(tile.X+tile.Width)-0.5, Y: float64(tile.Y+tile.Height)-0.5},
		{X: float64(tile.X)+0.5, Y: float64(tile.Y+tile.Height)-0.5},
	}
	for _, corner := range corners {
		source := inverse.Transform(corner)
		if math.IsNaN(source.X) || math.IsNaN(source.Y) || math.IsInf(source.X, 0) || math.IsInf(source.Y, 0) {
			return fmt.Errorf("inverse image transform produces non-finite tile coordinates")
		}
	}
	var inverseClip geometry.Matrix
	var clipPolygons [][][]geometry.Point
	var clipRules []geometry.FillRule
	if len(clips) != 0 {
		var ok bool
		inverseClip, ok = clipTransform.Inverse()
		if !ok { return fmt.Errorf("clip transform is not invertible") }
		clipCorners := [...]geometry.Point{
			{X: float64(tile.X)+0.5, Y: float64(tile.Y)+0.5},
			{X: float64(tile.X+tile.Width)-0.5, Y: float64(tile.Y)+0.5},
			{X: float64(tile.X+tile.Width)-0.5, Y: float64(tile.Y+tile.Height)-0.5},
			{X: float64(tile.X)+0.5, Y: float64(tile.Y+tile.Height)-0.5},
		}
		for _, corner := range clipCorners {
			user := inverseClip.Transform(corner)
			if math.IsNaN(user.X) || math.IsNaN(user.Y) || math.IsInf(user.X, 0) || math.IsInf(user.Y, 0) {
				return fmt.Errorf("inverse clip transform produces non-finite tile coordinates")
			}
		}
		// Convert immutable clip contours once per command, not once per pixel.
		// polygonContours allocates a slice view for each region; doing this in
		// the inner raster loop made clipped image rendering allocate O(pixels).
		clipPolygons = make([][][]geometry.Point, len(clips))
		clipRules = make([]geometry.FillRule, len(clips))
		for i, clip := range clips {
			clipPolygons[i] = polygonContours(clip.Contours)
			clipRules[i] = pathFillRule(clip.EvenOdd)
		}
	}
	// The transformed image rectangle is a conservative target-space
	// envelope. Restrict raster work to its intersection with this tile;
	// inverse sampling below remains the exact coverage test for rotated or
	// sheared images.
	x0, y0, x1, y1, err := imageTileSampleBounds(image, transform, tile)
	if err != nil {
		return err
	}
	if x0 >= x1 || y0 >= y1 {
		return nil
	}
	firstTarget := geometry.Point{X: float64(tile.X+x0) + 0.5, Y: float64(tile.Y+y0) + 0.5}
	imageRowStart := inverse.Transform(firstTarget)
	clipRowStart := geometry.Point{}
	if len(clips) != 0 {
		clipRowStart = inverseClip.Transform(firstTarget)
	}
	for y := y0; y < y1; y++ {
		source := imageRowStart
		userPoint := clipRowStart
		for x := x0; x < x1; x++ {
			visible := true
			if len(clips) != 0 {
				for i := range clipPolygons {
					if !geometry.ContainsPath(clipPolygons[i], userPoint, clipRules[i]) {
						visible = false
						break
					}
				}
			}
			if math.IsNaN(source.X) || math.IsNaN(source.Y) || math.IsInf(source.X, 0) || math.IsInf(source.Y, 0) {
				return fmt.Errorf("inverse image transform produced non-finite coordinate")
			}
			if visible && source.X >= 0 && source.Y >= 0 && source.X < float64(image.width) && source.Y < float64(image.height) {
				sx, sy := int(math.Floor(source.X)), int(math.Floor(source.Y))
				sourceOffset := (sy*image.width+sx)*4
				targetOffset := (y*tile.Width+x)*4
				compositePixelOver(dst[targetOffset:targetOffset+4], image.pixels[sourceOffset:sourceOffset+4])
			}
			// Both inverse transforms are affine. Advance by their x-column
			// instead of rebuilding the target point and multiplying each
			// matrix for every pixel in the row.
			source.X += inverse.A
			source.Y += inverse.B
			if len(clips) != 0 {
				userPoint.X += inverseClip.A
				userPoint.Y += inverseClip.B
			}
		}
		imageRowStart.X += inverse.C
		imageRowStart.Y += inverse.D
		if len(clips) != 0 {
			clipRowStart.X += inverseClip.C
			clipRowStart.Y += inverseClip.D
		}
	}
	return nil
}


// imageTileSampleBounds returns a conservative range of tile-local pixel
// indices whose centers may intersect the transformed image's axis-aligned
// envelope. The one-pixel expansion absorbs floating-point boundary rounding;
// inverse sampling remains authoritative for actual image coverage.
func imageTileSampleBounds(image *RGBAImage, transform geometry.Matrix, tile Tile) (x0, y0, x1, y1 int, err error) {
	corners := [...]geometry.Point{
		{X: 0, Y: 0},
		{X: float64(image.width), Y: 0},
		{X: float64(image.width), Y: float64(image.height)},
		{X: 0, Y: float64(image.height)},
	}
	first := transform.Transform(corners[0])
	if !finiteImagePoint(first) {
		return 0, 0, 0, 0, fmt.Errorf("transformed image bounds are not finite")
	}
	minX, maxX := first.X, first.X
	minY, maxY := first.Y, first.Y
	for _, corner := range corners[1:] {
		point := transform.Transform(corner)
		if !finiteImagePoint(point) {
			return 0, 0, 0, 0, fmt.Errorf("transformed image bounds are not finite")
		}
		if point.X < minX { minX = point.X }
		if point.X > maxX { maxX = point.X }
		if point.Y < minY { minY = point.Y }
		if point.Y > maxY { maxY = point.Y }
	}
	lowerX := math.Floor(minX-float64(tile.X)-0.5)-1
	upperX := math.Ceil(maxX-float64(tile.X)-0.5)+1
	lowerY := math.Floor(minY-float64(tile.Y)-0.5)-1
	upperY := math.Ceil(maxY-float64(tile.Y)-0.5)+1
	lowerX = math.Max(0, math.Min(float64(tile.Width), lowerX))
	upperX = math.Max(0, math.Min(float64(tile.Width), upperX))
	lowerY = math.Max(0, math.Min(float64(tile.Height), lowerY))
	upperY = math.Max(0, math.Min(float64(tile.Height), upperY))
	return int(lowerX), int(lowerY), int(upperX), int(upperY), nil
}

func finiteImagePoint(point geometry.Point) bool {
	return !math.IsNaN(point.X) && !math.IsNaN(point.Y) &&
		!math.IsInf(point.X, 0) && !math.IsInf(point.Y, 0)
}

func compositePixelOver(dst, source []byte) {
	sa := uint32(source[3])
	if sa == 0 { return }
	if sa == 255 {
		copy(dst, source)
		return
	}
	da := uint32(dst[3])
	inverse := uint32(255)-sa
	alphaNumerator := sa*255+da*inverse
	for channel := 0; channel < 3; channel++ {
		numerator := uint32(source[channel])*sa*255+uint32(dst[channel])*da*inverse
		dst[channel] = uint8((numerator+alphaNumerator/2)/alphaNumerator)
	}
	dst[3] = uint8((alphaNumerator+127)/255)
}


// RasterizeImageCommandRGBA rasterizes the image carried by a KindImage
// display command using that command's image-to-target transform.
func RasterizeImageCommandRGBA(dst []byte, command Command, tile Tile) error {
	if command.Kind != KindImage {
		return fmt.Errorf("display command kind %d is not an image", command.Kind)
	}
	if command.Image == nil {
		return fmt.Errorf("image display command has no image data")
	}
	return RasterizeImageRGBAWithClips(dst, command.Image, command.Transform, tile, command.ActiveClips, command.ClipTransform)
}
