package display

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRenderTilesRunsEveryTileWithBoundedBuffers(t *testing.T) {
	tiles := []Tile{{Index:0, Width:4, Height:4}, {Index:1, Width:4, Height:4}, {Index:2, Width:2, Height:2}, {Index:3, Width:1, Height:1}}
	var active, peak atomic.Int32
	var mu sync.Mutex
	seen := make([]int, 0, len(tiles))
	err := RenderTiles(context.Background(), tiles, TileRenderOptions{MaxWorkers:4, MaxBufferBytes:128, BytesPerPixel:4},
		func(ctx context.Context, tile Tile, buffer []byte) error {
			if len(buffer) != tile.Width*tile.Height*4 { t.Errorf("tile %d buffer length=%d", tile.Index, len(buffer)) }
			now := active.Add(1)
			for {
				old := peak.Load()
				if now <= old || peak.CompareAndSwap(old, now) { break }
			}
			time.Sleep(5*time.Millisecond)
			active.Add(-1)
			mu.Lock(); seen = append(seen, tile.Index); mu.Unlock()
			return nil
		})
	if err != nil { t.Fatal(err) }
	if peak.Load() > 2 { t.Fatalf("peak workers=%d, want <=2 from 128-byte budget", peak.Load()) }
	if len(seen) != len(tiles) { t.Fatalf("rendered %v, want %d tiles", seen, len(tiles)) }
}

func TestRenderTilesPropagatesErrorAndStopsDispatch(t *testing.T) {
	tiles := make([]Tile, 100)
	for i := range tiles { tiles[i] = Tile{Index:i, Width:1, Height:1} }
	wantErr := errors.New("renderer failed")
	var calls atomic.Int32
	err := RenderTiles(context.Background(), tiles, TileRenderOptions{MaxWorkers:1, MaxBufferBytes:4, BytesPerPixel:4},
		func(ctx context.Context, tile Tile, _ []byte) error {
			calls.Add(1)
			if tile.Index == 0 { return wantErr }
			return nil
		})
	if !errors.Is(err, wantErr) { t.Fatalf("RenderTiles() error=%v, want %v", err, wantErr) }
	if calls.Load() != 1 { t.Fatalf("callback calls=%d, want 1 after first failure", calls.Load()) }
}

func TestRenderTilesHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := RenderTiles(ctx, []Tile{{Index:0, Width:1, Height:1}}, TileRenderOptions{}, func(context.Context, Tile, []byte) error {
		t.Fatal("callback invoked after cancellation")
		return nil
	})
	if !errors.Is(err, context.Canceled) { t.Fatalf("RenderTiles() error=%v, want context.Canceled", err) }
}

func TestRenderTilesRejectsInsufficientBufferBudget(t *testing.T) {
	err := RenderTiles(context.Background(), []Tile{{Index:7, Width:4, Height:4}},
		TileRenderOptions{MaxBufferBytes:63, BytesPerPixel:4}, func(context.Context, Tile, []byte) error { return nil })
	if !errors.Is(err, ErrTileRenderResourceLimit) { t.Fatalf("error=%v, want ErrTileRenderResourceLimit", err) }
}

func TestRenderTilesRejectsOverflowAndInvalidTiles(t *testing.T) {
	maxInt := int(^uint(0)>>1)
	cases := [][]Tile{
		{{Index:1, Width:0, Height:1}},
		{{Index:2, Width:maxInt, Height:2}},
		{{Index:3, X:-1, Width:1, Height:1}},
		{{Index:4, Y:-1, Width:1, Height:1}},
		{{Index:5, X:maxInt, Width:1, Height:1}},
		{{Index:6, Y:maxInt, Width:1, Height:1}},
	}
	for _, tiles := range cases {
		err := RenderTiles(context.Background(), tiles, TileRenderOptions{}, func(context.Context, Tile, []byte) error { return nil })
		if err == nil { t.Fatalf("invalid tiles %v accepted", tiles) }
	}
}

func TestRenderTilesEmptyAndRejectsNilCallback(t *testing.T) {
	if err := RenderTiles(context.Background(), nil, TileRenderOptions{}, nil); err == nil { t.Fatal("nil callback accepted") }
	called := false
	if err := RenderTiles(context.Background(), nil, TileRenderOptions{}, func(context.Context, Tile, []byte) error { called=true; return nil }); err != nil { t.Fatal(err) }
	if called { t.Fatal("callback invoked for empty tile list") }
}

func TestRenderTilesClearsReusedWorkerBuffers(t *testing.T) {
	tiles := []Tile{{Index: 0, Width: 2, Height: 1}, {Index: 1, Width: 2, Height: 1}}
	err := RenderTiles(context.Background(), tiles, TileRenderOptions{MaxWorkers: 1, MaxBufferBytes: 16, BytesPerPixel: 4},
		func(_ context.Context, tile Tile, buffer []byte) error {
			if cap(buffer) != len(buffer) {
				return errors.New("tile buffer capacity exposes storage outside the tile")
			}
			for i, b := range buffer {
				if b != 0 {
					return errors.New("tile buffer was not zero initialized")
				}
				_ = i
			}
			if tile.Index == 0 {
				for i := range buffer { buffer[i] = 0xff }
			}
			return nil
		})
	if err != nil { t.Fatal(err) }
}

func TestRenderTilesCancelsRunningCallbacks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- RenderTiles(ctx, []Tile{
			{Index: 0, Width: 1, Height: 1},
			{Index: 1, Width: 1, Height: 1},
		}, TileRenderOptions{MaxWorkers: 1, MaxBufferBytes: 4, BytesPerPixel: 4},
			func(ctx context.Context, _ Tile, _ []byte) error {
				close(started)
				<-ctx.Done()
				return ctx.Err()
			})
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("render callback did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("RenderTiles() error=%v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("RenderTiles did not return after callback observed cancellation")
	}
}


func TestRenderTilesCapsWorkersToAvailableTiles(t *testing.T) {
	tiles := []Tile{
		{Index: 0, Width: 1, Height: 1},
		{Index: 1, Width: 1, Height: 1},
	}
	started := make(chan struct{}, len(tiles))
	release := make(chan struct{})
	done := make(chan error, 1)

	go func() {
		done <- RenderTiles(context.Background(), tiles, TileRenderOptions{
			MaxWorkers: 1 << 20, MaxBufferBytes: 8, BytesPerPixel: 4,
		}, func(context.Context, Tile, []byte) error {
			started <- struct{}{}
			<-release
			return nil
		})
	}()

	for range tiles {
		select {
		case <-started:
		case <-time.After(time.Second):
			close(release)
			t.Fatal("renderer did not start one callback per available tile")
		}
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("RenderTiles did not finish after callbacks were released")
	}
}
