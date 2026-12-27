package display

import (
	"errors"
	"reflect"
	"testing"
)

func TestPlanTilesPartitionsTargetInRowMajorOrder(t *testing.T) {
	got, err := PlanTiles(1000, 700, TileOptions{TileWidth: 400, TileHeight: 300})
	if err != nil { t.Fatal(err) }
	want := []Tile{
		{Index:0, X:0, Y:0, Width:400, Height:300},
		{Index:1, X:400, Y:0, Width:400, Height:300},
		{Index:2, X:800, Y:0, Width:200, Height:300},
		{Index:3, X:0, Y:300, Width:400, Height:300},
		{Index:4, X:400, Y:300, Width:400, Height:300},
		{Index:5, X:800, Y:300, Width:200, Height:300},
		{Index:6, X:0, Y:600, Width:400, Height:100},
		{Index:7, X:400, Y:600, Width:400, Height:100},
		{Index:8, X:800, Y:600, Width:200, Height:100},
	}
	if !reflect.DeepEqual(got, want) { t.Fatalf("PlanTiles()=%+v, want %+v", got, want) }
}

func TestPlanTilesDefaultsAndSmallTarget(t *testing.T) {
	got, err := PlanTiles(64, 32, TileOptions{})
	if err != nil { t.Fatal(err) }
	want := []Tile{{Index:0, X:0, Y:0, Width:64, Height:32}}
	if !reflect.DeepEqual(got, want) { t.Fatalf("PlanTiles()=%+v, want %+v", got, want) }
}

func TestPlanTilesRejectsInvalidDimensions(t *testing.T) {
	for _, dimensions := range [][2]int{{0,1},{1,0},{-1,4},{4,-1}} {
		if got, err := PlanTiles(dimensions[0], dimensions[1], TileOptions{}); err == nil || got != nil {
			t.Fatalf("PlanTiles(%d,%d)=(%v,%v), want nil and error", dimensions[0], dimensions[1], got, err)
		}
	}
}

func TestPlanTilesEnforcesTilePixelBudget(t *testing.T) {
	_, err := PlanTiles(100, 100, TileOptions{TileWidth:20, TileHeight:20, MaxTilePixels:399})
	if !errors.Is(err, ErrTilePlanResourceLimit) { t.Fatalf("tile pixel budget error=%v", err) }
	got, err := PlanTiles(100, 100, TileOptions{TileWidth:20, TileHeight:20, MaxTilePixels:400})
	if err != nil || len(got) != 25 { t.Fatalf("exact tile pixel budget: tiles=%d, err=%v", len(got), err) }
}

func TestPlanTilesEnforcesTileCountBeforeAllocation(t *testing.T) {
	_, err := PlanTiles(1000, 1000, TileOptions{TileWidth:100, TileHeight:100, MaxTiles:99})
	if !errors.Is(err, ErrTilePlanResourceLimit) { t.Fatalf("tile count budget error=%v", err) }
	got, err := PlanTiles(1000, 1000, TileOptions{TileWidth:100, TileHeight:100, MaxTiles:100})
	if err != nil || len(got) != 100 { t.Fatalf("exact tile count budget: tiles=%d, err=%v", len(got), err) }
}

func TestPlanTilesRejectsImpossiblePixelBudgetWithoutOverflow(t *testing.T) {
	_, err := PlanTiles(int(^uint(0)>>1), int(^uint(0)>>1), TileOptions{
		TileWidth: int(^uint(0)>>1), TileHeight: int(^uint(0)>>1),
		MaxTiles: 1, MaxTilePixels: int(^uint(0)>>1),
	})
	if !errors.Is(err, ErrTilePlanResourceLimit) { t.Fatalf("overflowing tile dimensions error=%v", err) }
}
