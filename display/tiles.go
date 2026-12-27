package display

import (
	"errors"
	"fmt"
)

// DefaultTileWidth and DefaultTileHeight bound the dimensions of a planned
// render tile when callers do not provide explicit values.
const (
	DefaultTileWidth = 512
	DefaultTileHeight = 512
	DefaultMaxRenderTiles = 1 << 16
	DefaultMaxTilePixels = 4 << 20
)

// ErrTilePlanResourceLimit reports that a tile plan exceeds a configured
// tile-count or per-tile pixel ceiling.
var ErrTilePlanResourceLimit = errors.New("render tile plan resource limit exceeded")

// TileOptions controls bounded decomposition of a raster target into tiles.
// Non-positive fields select their documented defaults.
type TileOptions struct {
	TileWidth int
	TileHeight int
	MaxTiles int
	MaxTilePixels int
}

// Tile describes one non-overlapping pixel rectangle in a raster target.
// X and Y are zero-based pixel offsets from the target's top-left corner.
type Tile struct {
	Index int
	X int
	Y int
	Width int
	Height int
}

// PlanTiles partitions a positive raster target into row-major tiles.
// It does not allocate pixel buffers; each planned tile is bounded by
// MaxTilePixels and the total plan is bounded by MaxTiles.
func PlanTiles(width, height int, options TileOptions) ([]Tile, error) {
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("render target dimensions must be positive")
	}
	tileWidth := options.TileWidth
	if tileWidth <= 0 { tileWidth = DefaultTileWidth }
	tileHeight := options.TileHeight
	if tileHeight <= 0 { tileHeight = DefaultTileHeight }
	maxTiles := options.MaxTiles
	if maxTiles <= 0 { maxTiles = DefaultMaxRenderTiles }
	maxTilePixels := options.MaxTilePixels
	if maxTilePixels <= 0 { maxTilePixels = DefaultMaxTilePixels }

	effectiveWidth := min(width, tileWidth)
	effectiveHeight := min(height, tileHeight)
	if effectiveWidth > maxTilePixels/effectiveHeight {
		return nil, fmt.Errorf("%w: tile dimensions %dx%d exceed %d pixels",
			ErrTilePlanResourceLimit, effectiveWidth, effectiveHeight, maxTilePixels)
	}

	columns := 1 + (width-1)/tileWidth
	rows := 1 + (height-1)/tileHeight
	if columns > maxTiles/rows {
		return nil, fmt.Errorf("%w: target requires more than %d tiles",
			ErrTilePlanResourceLimit, maxTiles)
	}
	count := columns * rows
	tiles := make([]Tile, 0, count)
	index := 0
	for y := 0; y < height; {
		h := min(tileHeight, height-y)
		for x := 0; x < width; {
			w := min(tileWidth, width-x)
			tiles = append(tiles, Tile{Index: index, X: x, Y: y, Width: w, Height: h})
			index++
			x += w
		}
		y += h
	}
	return tiles, nil
}
