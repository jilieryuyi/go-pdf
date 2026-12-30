package display

import (
	"fmt"

	"github.com/jilieryuyi/go-pdf/geometry"
)

// RasterizePathStrokeRGBA rasterizes a solid path stroke and composites its
// paint into a caller-owned straight-alpha RGBA tile. dst must contain exactly
// four bytes per tile pixel; mask must contain one coverage byte per pixel.
// No additional full-tile buffer is allocated.
func RasterizePathStrokeRGBA(dst, mask []byte, path *Path, transform geometry.Matrix, tile Tile, options StrokeRasterOptions, paint RGBAColor) error {
	if tile.Width<=0 || tile.Height<=0 { return fmt.Errorf("tile dimensions must be positive") }
	maxInt:=int(^uint(0)>>1)
	if tile.Width>maxInt/tile.Height { return fmt.Errorf("tile pixel count overflows int") }
	pixels:=tile.Width*tile.Height
	if pixels>maxInt/4 { return fmt.Errorf("RGBA tile buffer size overflows int") }
	if len(mask)!=pixels { return fmt.Errorf("stroke mask length %d does not match tile pixel count %d",len(mask),pixels) }
	if len(dst)!=pixels*4 { return fmt.Errorf("RGBA destination length %d does not match tile size %d",len(dst),pixels*4) }
	if err:=RasterizePathStrokeMask(path,transform,tile,options,mask);err!=nil{return err}
	return CompositeFillMaskRGBA(dst,mask,paint)
}
