package display

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
)

const (
	DefaultMaxRenderWorkers = 4
	DefaultMaxRenderBufferBytes = 64 << 20
	DefaultRenderBytesPerPixel = 4
)

// ErrTileRenderResourceLimit reports that the configured worker/buffer budget
// cannot safely accommodate even one tile.
var ErrTileRenderResourceLimit = errors.New("render tile worker resource limit exceeded")

// TileRenderOptions bounds concurrent tile workers and their aggregate
// temporary pixel buffers. Non-positive fields select defaults.
type TileRenderOptions struct {
	MaxWorkers int
	MaxBufferBytes int
	BytesPerPixel int
}

// TileRenderFunc renders one tile into a zeroed, worker-local buffer.
// The buffer length and capacity are tile.Width*tile.Height*BytesPerPixel.
// The backing storage may be reused by the same worker for later tiles, so the
// callback must not retain the buffer after returning.
type TileRenderFunc func(context.Context, Tile, []byte) error

// RenderTiles executes tile rendering with bounded concurrency and aggregate
// backing-buffer memory. Each worker allocates one largest-tile scratch buffer
// and reuses it, clearing the active slice before every callback. The largest
// tile determines a conservative worker ceiling, ensuring the total scratch
// allocations fit MaxBufferBytes without relying on garbage-collector timing.
// Worker count is also capped by the number of tiles, avoiding idle goroutines
// and scratch buffers when callers configure more workers than available work.
// Every tile's target-space rectangle and buffer size are validated before
// workers start. On the first callback error or context cancellation, no new
// work is dispatched; already-running callbacks receive the canceled context.
func RenderTiles(ctx context.Context, tiles []Tile, options TileRenderOptions, render TileRenderFunc) error {
	if ctx == nil { return fmt.Errorf("render context must not be nil") }
	if render == nil { return fmt.Errorf("tile render callback must not be nil") }
	if err := ctx.Err(); err != nil { return err }
	if len(tiles) == 0 { return nil }

	maxWorkers := options.MaxWorkers
	if maxWorkers <= 0 { maxWorkers = min(DefaultMaxRenderWorkers, runtime.GOMAXPROCS(0)) }
	maxBufferBytes := options.MaxBufferBytes
	if maxBufferBytes <= 0 { maxBufferBytes = DefaultMaxRenderBufferBytes }
	bytesPerPixel := options.BytesPerPixel
	if bytesPerPixel <= 0 { bytesPerPixel = DefaultRenderBytesPerPixel }
	if maxWorkers <= 0 || maxBufferBytes <= 0 || bytesPerPixel <= 0 {
		return fmt.Errorf("%w: worker, buffer, and pixel sizes must be positive", ErrTileRenderResourceLimit)
	}

	maxTileBytes := 0
	for _, tile := range tiles {
		if tile.Width <= 0 || tile.Height <= 0 {
			return fmt.Errorf("tile %d has non-positive dimensions %dx%d", tile.Index, tile.Width, tile.Height)
		}
		maxInt := int(^uint(0) >> 1)
		if tile.X < 0 || tile.Y < 0 || tile.X > maxInt-tile.Width || tile.Y > maxInt-tile.Height {
			return fmt.Errorf("tile %d has invalid or overflowing target rectangle", tile.Index)
		}
		if tile.Width > maxInt/tile.Height {
			return fmt.Errorf("%w: tile %d pixel count overflows int", ErrTileRenderResourceLimit, tile.Index)
		}
		pixels := tile.Width * tile.Height
		if pixels > maxInt/bytesPerPixel {
			return fmt.Errorf("%w: tile %d buffer size overflows int", ErrTileRenderResourceLimit, tile.Index)
		}
		bufferBytes := pixels * bytesPerPixel
		if bufferBytes > maxTileBytes { maxTileBytes = bufferBytes }
	}
	if maxTileBytes > maxBufferBytes {
		return fmt.Errorf("%w: largest tile needs %d bytes, budget is %d",
			ErrTileRenderResourceLimit, maxTileBytes, maxBufferBytes)
	}
	workers := min(maxWorkers, len(tiles), maxBufferBytes/maxTileBytes)
	if workers < 1 {
		return fmt.Errorf("%w: no worker fits the buffer budget", ErrTileRenderResourceLimit)
	}

	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan Tile)
	var wg sync.WaitGroup
	var firstErr error
	var errOnce sync.Once
	worker := func() {
		defer wg.Done()
		// Keep exactly one largest-tile buffer per worker. Reusing this storage
		// makes the configured aggregate buffer ceiling an allocation bound,
		// rather than merely a bound on buffers currently referenced by callbacks.
		scratch := make([]byte, maxTileBytes)
		for {
			select {
			case <-workCtx.Done():
				return
			case tile, ok := <-jobs:
				if !ok { return }
				if workCtx.Err() != nil { return }
				size := tile.Width * tile.Height * bytesPerPixel
				buffer := scratch[:size:size]
				clear(buffer)
				err := render(workCtx, tile, buffer)
				if err != nil {
					errOnce.Do(func() { firstErr = fmt.Errorf("render tile %d: %w", tile.Index, err); cancel() })
					return
				}
			}
		}
	}
	wg.Add(workers)
	for i := 0; i < workers; i++ { go worker() }
dispatch:
	for _, tile := range tiles {
		select {
		case <-workCtx.Done():
			break dispatch
		case jobs <- tile:
		}
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil { return firstErr }
	if err := ctx.Err(); err != nil { return err }
	return nil
}
