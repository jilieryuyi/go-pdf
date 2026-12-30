package display

import (
	"errors"
	"fmt"

	geometry "github.com/jilieryuyi/go-pdf/geometry"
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


// CommandIndicesForTile returns DisplayList indices whose individually
// transformed command bounds intersect tile's target-space pixel rectangle.
// index must have been built from the same immutable List snapshot using
// NewTargetSpatialIndex. The result is in original command order and is
// bounded by maxResults; exact path/clip visibility remains a backend task.
func CommandIndicesForTile(list *List, index *SpatialIndex, tile Tile, maxResults int) ([]int, error) {
	if list == nil || index == nil {
		return nil, fmt.Errorf("display list and target spatial index must not be nil")
	}
	if !index.targetSpace || index.source != list || index.commandCount != len(list.Commands) {
		return nil, fmt.Errorf("target spatial index does not match the display list snapshot")
	}
	if tile.X < 0 || tile.Y < 0 || tile.Width <= 0 || tile.Height <= 0 {
		return nil, fmt.Errorf("tile has invalid target rectangle")
	}
	maxInt := int(^uint(0) >> 1)
	if tile.X > maxInt-tile.Width || tile.Y > maxInt-tile.Height {
		return nil, fmt.Errorf("tile target rectangle overflows int")
	}
	viewport := geometry.Rect{
		Min: geometry.Point{X: float64(tile.X), Y: float64(tile.Y)},
		Max: geometry.Point{X: float64(tile.X + tile.Width), Y: float64(tile.Y + tile.Height)},
	}
	return index.QueryWithLimit(viewport, maxResults)
}
