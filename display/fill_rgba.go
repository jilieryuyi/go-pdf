package display

import (\n\t"fmt"\n\n\t"github.com/jilieryuyi/go-pdf/geometry"\n)

// RasterizePathFillRGBA rasterizes one path's fill coverage and composites its
// solid RGBA paint into a tightly packed tile buffer. dst must contain exactly
// tile.Width*tile.Height*4 bytes and mask exactly tile.Width*tile.Height bytes.
// Both buffers are caller-owned; no full-tile scratch allocation is performed.
//
// The operation validates both buffer sizes before rasterization. If coverage
// rasterization fails, dst remains unchanged. Once rasterization succeeds,
// CompositeFillMaskRGBA applies straight-alpha source-over compositing.
// mask and dst must not overlap in memory.
func RasterizePathFillRGBA(dst, mask []byte, path *Path, transform geometry.Matrix, tile Tile, options FillRasterOptions, paint RGBAColor) error {
	if tile.Width <= 0 || tile.Height <= 0 {
		return fmt.Errorf("tile dimensions must be positive")
	}
	maxInt := int(^uint(0) >> 1)
	if tile.Width > maxInt/tile.Height {
		return fmt.Errorf("tile pixel count overflows int")
	}
	pixels := tile.Width * tile.Height
	if pixels > maxInt/4 {
		return fmt.Errorf("RGBA tile buffer size overflows int")
	}
	if len(mask) != pixels {
		return fmt.Errorf("fill mask length %d does not match tile pixel count %d", len(mask), pixels)
	}
	if len(dst) != pixels*4 {
		return fmt.Errorf("RGBA destination length %d does not match tile size %d", len(dst), pixels*4)
	}
	if err := RasterizePathFillMask(path, transform, tile, options, mask); err != nil {
		return err
	}
	return CompositeFillMaskRGBA(dst, mask, paint)
}
