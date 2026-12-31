package pdf

import (
	"context"
	"errors"
	"testing"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/font"
)

func TestDisplayBuildersRejectNilDocument(t *testing.T) {
	var doc *Document
	ctx := context.Background()
	builders := []struct {
		name string
		build func() error
	}{
		{"page image", func() error { _, err := doc.BuildPageImageDisplayListContext(ctx, 0, ContentParseOptions{}, ImageXObjectOptions{}); return err }},
		{"page image display-space", func() error { _, err := doc.BuildPageImageDisplayListForDisplay(0, ContentParseOptions{}, ImageXObjectOptions{}); return err }},
		{"Form image", func() error { _, err := doc.BuildPageFormImageDisplayListContext(ctx, 0, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16); return err }},
		{"Form image display-space", func() error { _, err := doc.BuildPageFormImageDisplayListForDisplayContext(ctx, 0, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16); return err }},
		{"Form path", func() error { _, err := doc.BuildPageFormPathDisplayListContext(ctx, 0, ContentParseOptions{}, 0.1, 64, 8, 16); return err }},
		{"Form path display-space", func() error { _, err := doc.BuildPageFormPathDisplayListForDisplayContext(ctx, 0, ContentParseOptions{}, 0.1, 64, 8, 16); return err }},
		{"Form text", func() error { _, err := doc.buildPageFormTextDisplayListContext(ctx, 0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 64, geometry.Identity(), 8, 16); return err }},
	}
	for _, tc := range builders {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.build(); !IsCode(err, ErrInvalidInput) {
				t.Fatalf("error = %v, want ErrInvalidInput", err)
			}
		})
	}
}


func TestPageAndFormDisplayBuildersRejectNilDocument(t *testing.T) {
	var doc *Document
	builders := []struct {
		name string
		build func() error
	}{
		{"page paths", func() error { _, err := doc.BuildPageDisplayList(0, ContentParseOptions{}, 0.1, 64); return err }},
		{"page paths display-space", func() error { _, err := doc.BuildPageDisplayListForDisplay(0, ContentParseOptions{}, 0.1, 64); return err }},
		{"combined", func() error { _, err := doc.BuildPageCombinedDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 64); return err }},
		{"combined display-space", func() error { _, err := doc.BuildPageCombinedDisplayListForDisplay(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 64); return err }},
		{"page text", func() error { _, err := doc.BuildPageTextDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 64); return err }},
		{"page text display-space", func() error { _, err := doc.BuildPageTextDisplayListForDisplay(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 64); return err }},
		{"Form text", func() error { _, err := doc.BuildFormTextDisplayList(&FormXObject{}, geometry.Identity(), PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 64); return err }},
	}
	for _, tc := range builders {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.build(); !IsCode(err, ErrInvalidInput) {
				t.Fatalf("error = %v, want ErrInvalidInput", err)
			}
		})
	}
}

func TestPageDisplayBuildersValidateOptionsBeforeNilDocument(t *testing.T) {
	var doc *Document
	if _, err := doc.BuildPageDisplayList(0, ContentParseOptions{}, 0, 64); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("invalid flatten options error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.BuildPageCombinedDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0, 64); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("invalid combined options error = %v, want ErrInvalidInput", err)
	}
}


func TestDisplayListDashEntryCountIncludesPathAndGlyphPatterns(t *testing.T) {
	list := &display.List{Commands: []display.Command{
		{Kind: display.KindPath, Path: &display.Path{DashPattern: []float64{1, 2}}},
		{Kind: display.KindText, Glyph: &display.Glyph{DashPattern: []float64{3, 4, 5}}},
		{Kind: display.KindText, Glyph: &display.Glyph{}},
	}}
	if got := displayListDashEntryCount(list); got != 5 {
		t.Fatalf("combined retained dash entries = %d, want 5", got)
	}
	if got := displayListGlyphDashEntryCount(list); got != 3 {
		t.Fatalf("retained glyph dash entries = %d, want 3", got)
	}
}

func TestReserveTextGlyphEventDashEntriesUsesSharedBudget(t *testing.T) {
	events := []TextGlyphEvent{
		{DashPattern: []float64{1, 2}},
		{DashPattern: []float64{3}},
	}
	ledger := &pathClipGeometryLedger{usedDashEntries: pathClipTrackerDashEntryBudget - 3}
	entries, err := reserveTextGlyphEventDashEntries(events, ledger, "TestTextDashBudget")
	if err != nil {
		t.Fatalf("reserve exact remaining text event dash budget: %v", err)
	}
	if entries != 3 || ledger.usedDashEntries != pathClipTrackerDashEntryBudget {
		t.Fatalf("reserved entries=%d, ledger=%d; want 3 and exact budget %d", entries, ledger.usedDashEntries, pathClipTrackerDashEntryBudget)
	}
	ledger.releaseDashEntries(entries)
	if ledger.usedDashEntries != pathClipTrackerDashEntryBudget-3 {
		t.Fatalf("released event dash ledger = %d, want %d", ledger.usedDashEntries, pathClipTrackerDashEntryBudget-3)
	}

	ledger.usedDashEntries = pathClipTrackerDashEntryBudget - 2
	before := ledger.usedDashEntries
	if _, err := reserveTextGlyphEventDashEntries(events, ledger, "TestTextDashBudget"); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("one-over text event dash reservation error = %v, want ErrResourceLimit", err)
	}
	if ledger.usedDashEntries != before {
		t.Fatalf("failed text event reservation changed ledger to %d, want %d", ledger.usedDashEntries, before)
	}
}


func TestReserveTextGlyphDashEntriesUsesSharedBudget(t *testing.T) {
	ledger := &pathClipGeometryLedger{usedDashEntries: pathClipTrackerDashEntryBudget - 4}
	if err := reserveTextGlyphDashEntries(ledger, 4, "TestGlyphDashBudget"); err != nil {
		t.Fatalf("reserve exact remaining glyph dash budget: %v", err)
	}
	if ledger.usedDashEntries != pathClipTrackerDashEntryBudget {
		t.Fatalf("glyph dash ledger = %d, want %d", ledger.usedDashEntries, pathClipTrackerDashEntryBudget)
	}
	ledger.releaseDashEntries(4)
	if ledger.usedDashEntries != pathClipTrackerDashEntryBudget-4 {
		t.Fatalf("released glyph dash ledger = %d, want %d", ledger.usedDashEntries, pathClipTrackerDashEntryBudget-4)
	}

	ledger.usedDashEntries = pathClipTrackerDashEntryBudget - 3
	before := ledger.usedDashEntries
	if err := reserveTextGlyphDashEntries(ledger, 4, "TestGlyphDashBudget"); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("one-over glyph dash reservation error = %v, want ErrResourceLimit", err)
	}
	if ledger.usedDashEntries != before {
		t.Fatalf("failed glyph dash reservation changed ledger to %d, want %d", ledger.usedDashEntries, before)
	}
	if err := reserveTextGlyphDashEntries(ledger, -1, "TestGlyphDashBudget"); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("negative glyph dash reservation error = %v, want ErrInvalidInput", err)
	}
}


func TestReserveDisplayListDashEntriesUsesSharedBudget(t *testing.T) {
	list := &display.List{Commands: []display.Command{
		{Kind: display.KindPath, Path: &display.Path{DashPattern: []float64{1, 2}}},
		{Kind: display.KindText, Glyph: &display.Glyph{DashPattern: []float64{3}}},
	}}
	ledger := &pathClipGeometryLedger{usedDashEntries: pathClipTrackerDashEntryBudget - 3}
	if err := reserveDisplayListDashEntries(list, ledger, "TestCombinedDashBudget"); err != nil {
		t.Fatalf("reserve exact remaining component output dash budget: %v", err)
	}
	if ledger.usedDashEntries != pathClipTrackerDashEntryBudget {
		t.Fatalf("component output dash ledger = %d, want %d", ledger.usedDashEntries, pathClipTrackerDashEntryBudget)
	}
	ledger.releaseDashEntries(3)
	if ledger.usedDashEntries != pathClipTrackerDashEntryBudget-3 {
		t.Fatalf("released component output dash ledger = %d, want %d", ledger.usedDashEntries, pathClipTrackerDashEntryBudget-3)
	}

	ledger.usedDashEntries = pathClipTrackerDashEntryBudget - 2
	before := ledger.usedDashEntries
	if err := reserveDisplayListDashEntries(list, ledger, "TestCombinedDashBudget"); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("one-over component output reservation error = %v, want ErrResourceLimit", err)
	}
	if ledger.usedDashEntries != before {
		t.Fatalf("failed component output reservation changed ledger to %d, want %d", ledger.usedDashEntries, before)
	}
}


func TestRemainingCombinedDisplayListSegmentBudget(t *testing.T) {
	pathList := &display.List{Commands: []display.Command{{
		Kind: display.KindPath,
		Path: &display.Path{Contours: []display.Contour{{Points: []geometry.Point{
			{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1},
		}}}},
	}}}
	glyphList := &display.List{Commands: []display.Command{{
		Kind: display.KindText,
		Glyph: &display.Glyph{Segments: []display.GlyphSegment{{}, {}}},
	}}}

	remaining, err := remainingCombinedDisplayListSegmentBudget(5, pathList, glyphList)
	if err != nil {
		t.Fatalf("remaining combined geometry budget: %v", err)
	}
	if remaining != 1 {
		t.Fatalf("remaining combined geometry budget = %d, want 1", remaining)
	}
	if got := combinedDisplayListBudgetArgument(remaining); got != 1 {
		t.Fatalf("nonzero budget argument = %d, want 1", got)
	}
	if got := combinedDisplayListBudgetArgument(0); got != 1 {
		t.Fatalf("zero budget sentinel = %d, want 1", got)
	}

	if _, err := remainingCombinedDisplayListSegmentBudget(3, pathList, glyphList); err == nil {
		t.Fatal("expected over-budget retained components to be rejected")
	}
	if _, err := remainingCombinedDisplayListSegmentBudget(-1); err == nil {
		t.Fatal("expected negative combined geometry limit to be rejected")
	}
	if remaining, err := remainingCombinedDisplayListSegmentBudget(0); err != nil || remaining != 0 {
		t.Fatalf("empty components at zero budget = (%d, %v), want (0, nil)", remaining, err)
	}
}


func TestApplyCombinedClipStateSharesActiveAndSnapshotGeometryBudget(t *testing.T) {
	pagePaths := []PathPaint{{
		Offset: 1,
		Clip:   true,
		Segments: []PathSegment{
			{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
			{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 0}}},
			{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 10}}},
			{Kind: PathLine, Points: [3]geometry.Point{{X: 0, Y: 10}}},
			{Kind: PathClose},
		},
	}}
	newCommands := func() []display.Command {
		return []display.Command{{Kind: display.KindImage, ContentOffset: 2}}
	}

	commands := newCommands()
	if err := applyCombinedClipState(commands, nil, pagePaths, 0, 7); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("one-under active-plus-snapshot budget error = %v, want ErrResourceLimit", err)
	}

	commands = newCommands()
	if err := applyCombinedClipState(commands, nil, pagePaths, 0, 8); err != nil {
		t.Fatalf("exact active-plus-snapshot budget: %v", err)
	}
	if got := displayClipRegionsSegmentCount(commands[0].ActiveClips); got != 4 {
		t.Fatalf("command clip segments = %d, want 4", got)
	}
}

func TestCopyGeometryPointsContextCancelsWithoutReturningPartialCopy(t *testing.T) {
	points := make([]geometry.Point, 512)
	for i := range points { points[i] = geometry.Point{X: float64(i), Y: float64(i * 2)} }
	ctx := &cancelAtFormPathErrContext{Context: context.Background(), cancelAt: 12}
	copied, err := copyGeometryPointsContext(ctx, points)
	if !errors.Is(err, context.Canceled) { t.Fatalf("copy error = %v, want context.Canceled", err) }
	if copied != nil { t.Fatalf("canceled copy returned %d points; want nil", len(copied)) }
	if ctx.calls != 12 { t.Fatalf("context Err calls = %d, want 12", ctx.calls) }
}
func TestDisplayListPathDashCopyObservesCancellation(t *testing.T) {
	segments := []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 0}}},
	}
	dash := make([]float64, 1024)
	for i := range dash { dash[i] = 1 }
	ctx := &cancelAtFormPathErrContext{Context: context.Background(), cancelAt: 20}
	list, err := displayListFromPathsWithTransformContext(ctx, []PathPaint{{
		Segments: segments, Stroke: true, StrokeStyle: StrokeStyle{Width: 1, Dash: dash},
	}}, 0.1, 32, geometry.Identity())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("DisplayList conversion error = %v, want context.Canceled", err)
	}
	if list != nil {
		t.Fatalf("canceled DisplayList conversion returned %d commands", len(list.Commands))
	}
	if ctx.calls != 20 {
		t.Fatalf("context Err calls = %d, want cancellation during dash copy at 20", ctx.calls)
	}
}

type displayListCancelOnErrContext struct {
	context.Context
	calls    int
	cancelAt int
}

func (ctx *displayListCancelOnErrContext) Err() error {
	ctx.calls++
	if ctx.calls >= ctx.cancelAt {
		return context.Canceled
	}
	return ctx.Context.Err()
}

func TestDisplayListPathConversionChecksCancellationBeforeReturn(t *testing.T) {
	ctx := &displayListCancelOnErrContext{Context: context.Background(), cancelAt: 2}
	list, err := displayListFromPathsWithTransformContext(ctx, nil, 0.1, 32, geometry.Identity())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("empty DisplayList conversion error = %v, want context.Canceled", err)
	}
	if list != nil {
		t.Fatalf("canceled empty conversion returned a non-nil list: %#v", list)
	}
	if ctx.calls != 2 {
		t.Fatalf("context Err calls = %d, want 2 (entry and completion)", ctx.calls)
	}
}

func TestInitialDisplayCommandCapacity(t *testing.T) {
	for _, tc := range []struct {
		input int
		want  int
	}{
		{input: -1, want: 0},
		{input: 0, want: 0},
		{input: 64, want: 64},
		{input: 256, want: 256},
		{input: 257, want: 256},
		{input: 1 << 20, want: 256},
	} {
		if got := initialDisplayCommandCapacity(tc.input); got != tc.want {
			t.Errorf("initialDisplayCommandCapacity(%d) = %d, want %d", tc.input, got, tc.want)
		}
	}
}

func TestDisplayListInitialCommandCapacityIsBounded(t *testing.T) {
	for _, pathCount := range []int{64, 1024} {
		paths := make([]PathPaint, pathCount)
		list, err := displayListFromPathsWithTransformContext(
			context.Background(), paths, 0.1, 32, geometry.Identity(),
		)
		if err != nil {
			t.Fatalf("convert %d empty paths: %v", pathCount, err)
		}
		if list == nil || len(list.Commands) != 0 {
			t.Fatalf("convert %d empty paths returned %#v, want an empty list", pathCount, list)
		}
		wantCapacity := pathCount
		if wantCapacity > 256 {
			wantCapacity = 256
		}
		if got := cap(list.Commands); got != wantCapacity {
			t.Fatalf("initial command capacity for %d paths = %d, want %d", pathCount, got, wantCapacity)
		}
	}
}
