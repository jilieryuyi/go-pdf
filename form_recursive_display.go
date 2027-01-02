package pdf

import (
	"context"
	"errors"
	"fmt"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

type formDisplayEvent struct {
	offset     int
	command    *display.Command
	invocation *FormXObjectInvocation
}

// nextFormDisplayEvent advances two content-ordered streams without allocating
// a merged event slice. Commands win ties, matching stable-sort behavior.
func nextFormDisplayEvent(commands []display.Command, invocations []FormXObjectInvocation, commandIndex, invocationIndex int) (formDisplayEvent, int, int) {
	if invocationIndex >= len(invocations) ||
		(commandIndex < len(commands) && commands[commandIndex].ContentOffset <= invocations[invocationIndex].Offset) {
		return formDisplayEvent{
			offset: commands[commandIndex].ContentOffset,
			command: &commands[commandIndex],
		}, commandIndex + 1, invocationIndex
	}
	return formDisplayEvent{
		offset: invocations[invocationIndex].Offset,
		invocation: &invocations[invocationIndex],
	}, commandIndex, invocationIndex + 1
}

// mergeFormPathDisplayEventsContext merges the two operation-ordered streams
// without an uninterruptible O(n log n) sort. Equal offsets retain the prior
// stable-sort order: path commands precede Do invocations.
func mergeFormPathDisplayEventsContext(ctx context.Context, commands []display.Command, invocations []FormXObjectInvocation) ([]formDisplayEvent, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "display", "mergeFormPathDisplayEvents", fmt.Errorf("nil context"))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	events := make([]formDisplayEvent, 0, len(commands)+len(invocations))
	commandIndex, invocationIndex := 0, 0
	for commandIndex < len(commands) || invocationIndex < len(invocations) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		event, nextCommandIndex, nextInvocationIndex := nextFormDisplayEvent(commands, invocations, commandIndex, invocationIndex)
		events = append(events, event)
		commandIndex, invocationIndex = nextCommandIndex, nextInvocationIndex
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return events, nil
}

func (f *FormXObject) tracePathsWithClips(callerCTM geometry.Matrix, inherited []PathClipRegion, maxGraphicsStateDepth int) ([]PathPaint, error) {
	return f.tracePathsWithClipsAndLedger(callerCTM, inherited, maxGraphicsStateDepth, nil)
}

func (f *FormXObject) tracePathsWithClipsAndLedger(callerCTM geometry.Matrix, inherited []PathClipRegion, maxGraphicsStateDepth int, ledger *pathClipGeometryLedger) ([]PathPaint, error) {
	initialCTM, err := f.pathTraceInitialCTM(callerCTM, maxGraphicsStateDepth)
	if err != nil {
		return nil, err
	}
	bboxClip, err := formBBoxPathClip(f, callerCTM)
	if err != nil {
		return nil, err
	}
	clips, err := pathClipRegionReferencesWithLedger(inherited, bboxClip, ledger)
	if err != nil { return nil, err }
	defer ledger.releaseResources(len(bboxClip.Segments), len(clips))
	return f.tracePathsWithPreparedInitialClips(initialCTM, clips, maxGraphicsStateDepth, ledger)
}

// tracePathsWithInitialClipsAndLedger traces a Form using an already prepared
// baseline clip set. Recursive display builders use this after constructing
// the invocation BBox once, so path tracing and the clip tracker share the
// same immutable source descriptors while retaining their own owned copies.
func (f *FormXObject) tracePathsWithInitialClipsAndLedger(callerCTM geometry.Matrix, initialClips []PathClipRegion, maxGraphicsStateDepth int, ledger *pathClipGeometryLedger) ([]PathPaint, error) {
	return f.tracePathsWithInitialClipsAndLedgerContext(context.Background(), callerCTM, initialClips, maxGraphicsStateDepth, ledger)
}

func (f *FormXObject) tracePathsWithInitialClipsAndLedgerContext(ctx context.Context, callerCTM geometry.Matrix, initialClips []PathClipRegion, maxGraphicsStateDepth int, ledger *pathClipGeometryLedger) ([]PathPaint, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("nil context"))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	initialCTM, err := f.pathTraceInitialCTM(callerCTM, maxGraphicsStateDepth)
	if err != nil {
		return nil, err
	}
	return f.tracePathsWithPreparedInitialClipsContext(ctx, initialCTM, initialClips, maxGraphicsStateDepth, ledger)
}

func (f *FormXObject) pathTraceInitialCTM(callerCTM geometry.Matrix, maxGraphicsStateDepth int) (geometry.Matrix, error) {
	if f == nil {
		return geometry.Matrix{}, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("nil Form XObject"))
	}
	if !finiteFormMatrix(callerCTM) || !finiteFormMatrix(f.Matrix) {
		return geometry.Matrix{}, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("caller and Form matrices must be finite"))
	}
	if !finiteRect(f.BBox) {
		return geometry.Matrix{}, wrapError(ErrMalformedPDF, "form", "TracePaths", fmt.Errorf("Form BBox must be finite and ordered"))
	}
	if maxGraphicsStateDepth < 0 {
		return geometry.Matrix{}, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("graphics-state depth cannot be negative"))
	}
	initialCTM := callerCTM.Mul(f.Matrix)
	if !finiteFormMatrix(initialCTM) {
		return geometry.Matrix{}, wrapError(ErrMalformedPDF, "form", "TracePaths", fmt.Errorf("caller and Form matrix composition overflows"))
	}
	return initialCTM, nil
}

func (f *FormXObject) tracePathsWithPreparedInitialClips(initialCTM geometry.Matrix, clips []PathClipRegion, maxGraphicsStateDepth int, ledger *pathClipGeometryLedger) ([]PathPaint, error) {
	return f.tracePathsWithPreparedInitialClipsContext(context.Background(), initialCTM, clips, maxGraphicsStateDepth, ledger)
}

func (f *FormXObject) tracePathsWithPreparedInitialClipsContext(ctx context.Context, initialCTM geometry.Matrix, clips []PathClipRegion, maxGraphicsStateDepth int, ledger *pathClipGeometryLedger) ([]PathPaint, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("nil context"))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if maxGraphicsStateDepth == 0 {
		maxGraphicsStateDepth = 256
	}
	if maxGraphicsStateDepth < 0 {
		return nil, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("graphics-state depth cannot be negative"))
	}
	initialSegments, fits := pathClipRegionSegmentCount(clips)
	if !fits || initialSegments > pathClipTrackerGeometryBudget {
		return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("initial clipping geometry exceeds segment budget %d", pathClipTrackerGeometryBudget))
	}
	return tracePathOperationsWithStateAndLedgerContext(ctx, f.Operations, maxGraphicsStateDepth, initialCTM, clips, ledger)
}

// formBBoxPathClip returns the invocation-time Form /BBox as a page-user-space
// clipping region. The caller transform and Form matrix are composed once.
func formBBoxPathClip(form *FormXObject, caller geometry.Matrix) (PathClipRegion, error) {
	if form == nil || !finiteFormMatrix(caller) || !finiteFormMatrix(form.Matrix) || !finiteRect(form.BBox) {
		return PathClipRegion{}, wrapError(ErrMalformedPDF, "form", "TracePaths", fmt.Errorf("invalid Form BBox clip"))
	}
	transform := caller.Mul(form.Matrix)
	if !finiteFormMatrix(transform) {
		return PathClipRegion{}, wrapError(ErrMalformedPDF, "form", "TracePaths", fmt.Errorf("Form BBox clip transform overflows"))
	}
	points := []geometry.Point{
		transform.Transform(form.BBox.Min),
		transform.Transform(geometry.Point{X: form.BBox.Max.X, Y: form.BBox.Min.Y}),
		transform.Transform(form.BBox.Max),
		transform.Transform(geometry.Point{X: form.BBox.Min.X, Y: form.BBox.Max.Y}),
	}
	segments := []PathSegment{{Kind: PathMove, Points: [3]geometry.Point{points[0]}}}
	for _, point := range points[1:] {
		segments = append(segments, PathSegment{Kind: PathLine, Points: [3]geometry.Point{point}})
	}
	segments = append(segments, PathSegment{Kind: PathClose})
	for _, point := range points {
		if !finitePoint(point) {
			return PathClipRegion{}, wrapError(ErrMalformedPDF, "form", "TracePaths", fmt.Errorf("transformed Form BBox is non-finite"))
		}
	}
	return PathClipRegion{Segments: segments}, nil
}

// pathClipStateTracker incrementally replays one Form's graphics-state and
// clipping events. Callers visit Do operators in content order, so each
// operation and paint event is consumed at most once per Form.
const pathClipTrackerGeometryBudget = 1 << 16

// pathClipTrackerDashEntryBudget bounds live dash-pattern values across a
// recursive page/Form traversal, independently of path geometry and clips.
const pathClipTrackerDashEntryBudget = 1 << 16

// pathClipTrackerDescriptorBudget independently bounds live Region descriptors,
// including empty regions that carry no Segment geometry.
const pathClipTrackerDescriptorBudget = 1 << 16

// pathClipTrackerStateStackBudget bounds q/Q frames even when saved states
// contain no clipping geometry or dash entries.
const pathClipTrackerStateStackBudget = 1 << 16

const (
	defaultFormTraversalDepth = 32
	defaultFormTraversalObjects = 10000
	maxFormTraversalDepth = 256
	maxFormTraversalObjects = 1 << 16
)

// normalizeFormTraversalLimits keeps recursive Form expansion bounded even
// when callers request limits above the engine's absolute traversal ceilings.
func normalizeFormTraversalLimits(maxDepth, maxObjects int) (int, int, error) {
	if maxDepth < 0 || maxObjects < 0 {
		return 0, 0, fmt.Errorf("Form tree limits cannot be negative")
	}
	if maxDepth == 0 {
		maxDepth = defaultFormTraversalDepth
	} else if maxDepth > maxFormTraversalDepth {
		maxDepth = maxFormTraversalDepth
	}
	if maxObjects == 0 {
		maxObjects = defaultFormTraversalObjects
	} else if maxObjects > maxFormTraversalObjects {
		maxObjects = maxFormTraversalObjects
	}
	return maxDepth, maxObjects, nil
}

// pathClipGeometryLedger applies independent peak-live ceilings for path
// geometry, clip descriptors, and dash entries across a recursive traversal.
type pathClipGeometryLedger struct {
	used int
	usedDescriptors int
	usedDashEntries int
}

func (ledger *pathClipGeometryLedger) reserveResources(segments, descriptors int) bool {
	if ledger == nil || segments < 0 || descriptors < 0 ||
		ledger.used < 0 || ledger.used > pathClipTrackerGeometryBudget ||
		ledger.usedDescriptors < 0 || ledger.usedDescriptors > pathClipTrackerDescriptorBudget {
		return false
	}
	if segments > pathClipTrackerGeometryBudget-ledger.used ||
		descriptors > pathClipTrackerDescriptorBudget-ledger.usedDescriptors {
		return false
	}
	ledger.used += segments
	ledger.usedDescriptors += descriptors
	return true
}

func (ledger *pathClipGeometryLedger) releaseResources(segments, descriptors int) {
	if ledger == nil || segments < 0 || descriptors < 0 ||
		segments > ledger.used || descriptors > ledger.usedDescriptors {
		return
	}
	ledger.used -= segments
	ledger.usedDescriptors -= descriptors
}

func (ledger *pathClipGeometryLedger) reserve(segments int) bool {
	return ledger.reserveResources(segments, 0)
}

func (ledger *pathClipGeometryLedger) release(segments int) {
	ledger.releaseResources(segments, 0)
}

func (ledger *pathClipGeometryLedger) reserveDashEntries(entries int) bool {
	if ledger == nil || entries < 0 || ledger.usedDashEntries < 0 ||
		ledger.usedDashEntries > pathClipTrackerDashEntryBudget ||
		entries > pathClipTrackerDashEntryBudget-ledger.usedDashEntries {
		return false
	}
	ledger.usedDashEntries += entries
	return true
}

func (ledger *pathClipGeometryLedger) releaseDashEntries(entries int) {
	if ledger == nil || entries < 0 || entries > ledger.usedDashEntries {
		return
	}
	ledger.usedDashEntries -= entries
}

type pathClipStateTracker struct {
	ctx context.Context
	operations []ContentOperation
	paints []PathPaint
	operationIndex int
	paintIndex int
	maxDepth int
	active []PathClipRegion
	stack [][]PathClipRegion
	retainedSegments int
	retainedDescriptors int
	snapshotSegments int
	snapshotDescriptors int
	snapshotCharges map[*PathClipRegion]pathClipSnapshotCharge
	lastOffset int
	hasOffset bool
	ledger *pathClipGeometryLedger
	closed bool
}

type pathClipSnapshotCharge struct { segments, descriptors int }

// pathClipRegionReferencesWith combines clip-region descriptors without
// cloning their segment buffers. The tracker validates the aggregate geometry
// budget before it makes its one owned deep copy.
func pathClipRegionReferencesWith(regions []PathClipRegion, extra PathClipRegion) []PathClipRegion {
	combined, err := pathClipRegionReferencesWithLedger(regions, extra, nil)
	if err != nil { return nil }
	return combined
}

func pathClipRegionReferencesWithLedger(regions []PathClipRegion, extra PathClipRegion, ledger *pathClipGeometryLedger) ([]PathClipRegion, error) {
	if len(regions) >= pathClipTrackerDescriptorBudget { return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("combined clipping descriptors exceed budget %d", pathClipTrackerDescriptorBudget)) }
	descriptorCount := len(regions) + 1
	if len(extra.Segments) > pathClipTrackerGeometryBudget { return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("Form BBox clipping geometry exceeds segment budget %d", pathClipTrackerGeometryBudget)) }
	if ledger != nil && !ledger.reserveResources(len(extra.Segments), descriptorCount) { return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("recursive combined clipping resources exceed budget")) }
	combined := make([]PathClipRegion, descriptorCount)
	copy(combined, regions)
	combined[len(regions)] = extra
	return combined, nil
}

func pathClipRegionSegmentCount(regions []PathClipRegion) (int, bool) {
	total := 0
	for _, region := range regions {
		if len(region.Segments) > pathClipTrackerGeometryBudget-total {
			return 0, false
		}
		total += len(region.Segments)
	}
	return total, true
}

// pathClipTrackerGeometryFits checks the peak live geometry charge without
// overflowing: active source geometry, retained q/Q snapshots, previously
// returned snapshots, and the allocation about to be cloned must all fit.
func pathClipTrackerGeometryFits(active, retained, snapshots, additional int) bool {
	if active < 0 || retained < 0 || snapshots < 0 || additional < 0 {
		return false
	}
	used := active
	if retained > pathClipTrackerGeometryBudget-used {
		return false
	}
	used += retained
	if snapshots > pathClipTrackerGeometryBudget-used {
		return false
	}
	used += snapshots
	return additional <= pathClipTrackerGeometryBudget-used
}

// displayListFromPathsWithinGeometryBudget converts paths one at a time so
// a Form with many individually-small paths cannot allocate an unbounded
// temporary DisplayList before the recursive aggregate budget is checked.
func displayListFromPathsWithinGeometryBudget(paths []PathPaint, tolerance float64, maxSegmentsPerPath, aggregateLimit int, ledger *pathClipGeometryLedger) (*display.List, int, error) {
	return displayListFromPathsWithinGeometryBudgetContext(context.Background(), paths, tolerance, maxSegmentsPerPath, aggregateLimit, ledger)
}

func displayListFromPathsWithinGeometryBudgetContext(ctx context.Context, paths []PathPaint, tolerance float64, maxSegmentsPerPath, aggregateLimit int, ledger *pathClipGeometryLedger) (*display.List, int, error) {
	return displayListFromPathsWithinGeometryBudgetWithTransformContext(ctx, paths, tolerance, maxSegmentsPerPath, aggregateLimit, geometry.Identity(), ledger)
}

func displayListFromPathsWithinGeometryBudgetWithTransform(paths []PathPaint, tolerance float64, maxSegmentsPerPath, aggregateLimit int, transform geometry.Matrix, ledger *pathClipGeometryLedger) (*display.List, int, error) {
	return displayListFromPathsWithinGeometryBudgetWithTransformContext(context.Background(), paths, tolerance, maxSegmentsPerPath, aggregateLimit, transform, ledger)
}

func displayListFromPathsWithinGeometryBudgetWithTransformContext(ctx context.Context, paths []PathPaint, tolerance float64, maxSegmentsPerPath, aggregateLimit int, transform geometry.Matrix, ledger *pathClipGeometryLedger) (*display.List, int, error) {
	return displayListFromPathsWithinGeometryBudgetWithTransformAndOperationContext(ctx, paths, tolerance, maxSegmentsPerPath, aggregateLimit, transform, ledger, "BuildPageFormPathDisplayList")
}

func displayListFromPathsWithinGeometryBudgetWithTransformAndOperation(paths []PathPaint, tolerance float64, maxSegmentsPerPath, aggregateLimit int, transform geometry.Matrix, ledger *pathClipGeometryLedger, operation string) (*display.List, int, error) {
	return displayListFromPathsWithinGeometryBudgetWithTransformAndOperationContext(context.Background(), paths, tolerance, maxSegmentsPerPath, aggregateLimit, transform, ledger, operation)
}

func displayListFromPathsWithinGeometryBudgetWithTransformAndOperationContext(ctx context.Context, paths []PathPaint, tolerance float64, maxSegmentsPerPath, aggregateLimit int, transform geometry.Matrix, ledger *pathClipGeometryLedger, operation string) (*display.List, int, error) {
	return displayListFromPathsWithinGeometryBudgetWithTransformAndOperationAndPaintFilterContext(ctx, paths, tolerance, maxSegmentsPerPath, aggregateLimit, transform, ledger, operation, true)
}

// skipUnpainted is true for recursive Form emission, which keeps clip-only and
// no-op paths in its tracker rather than in the returned DisplayList.
func displayListFromPathsWithinGeometryBudgetWithTransformAndOperationAndPaintFilter(paths []PathPaint, tolerance float64, maxSegmentsPerPath, aggregateLimit int, transform geometry.Matrix, ledger *pathClipGeometryLedger, operation string, skipUnpainted bool) (*display.List, int, error) {
	return displayListFromPathsWithinGeometryBudgetWithTransformAndOperationAndPaintFilterContext(context.Background(), paths, tolerance, maxSegmentsPerPath, aggregateLimit, transform, ledger, operation, skipUnpainted)
}

func displayListFromPathsWithinGeometryBudgetWithTransformAndOperationAndPaintFilterContext(ctx context.Context, paths []PathPaint, tolerance float64, maxSegmentsPerPath, aggregateLimit int, transform geometry.Matrix, ledger *pathClipGeometryLedger, operation string, skipUnpainted bool) (*display.List, int, error) {
	if ctx == nil { return nil, 0, wrapError(ErrInvalidInput, "display", operation, fmt.Errorf("nil context")) }
	if err := ctx.Err(); err != nil { return nil, 0, err }
	if err := validateDisplayListFlattenOptions(tolerance, maxSegmentsPerPath, operation); err != nil {
		return nil, 0, err
	}
	if aggregateLimit < 0 {
		return nil, 0, wrapError(ErrInvalidInput, "display", operation, fmt.Errorf("aggregate geometry limit cannot be negative"))
	}
	perPathLimit := maxSegmentsPerPath
	if perPathLimit == 0 {
		perPathLimit = 1 << 16
	}
	list := &display.List{}
	used := 0
	retainedDashEntries := 0
	completed := false
	defer func() {
		if !completed && ledger != nil {
			ledger.releaseDashEntries(retainedDashEntries)
		}
	}()
	for index, path := range paths {
		if err := ctx.Err(); err != nil { return nil, 0, err }
		// Recursive Form emission retains only painted commands. The
		// combined page builder can opt into the lower-level page converter's
		// historical no-op-path behavior instead.
		if !path.Fill && !path.Stroke && (skipUnpainted || path.Clip) {
			continue
		}
		remaining := aggregateLimit - used
		if remaining <= 0 {
			return nil, 0, wrapError(ErrResourceLimit, "display", operation, fmt.Errorf("paths exceed aggregate segment limit %d at path %d", aggregateLimit, index))
		}
		limit := perPathLimit
		if remaining < limit {
			limit = remaining
		}
		// The output DisplayList owns a separate DashPattern copy. Charge it
		// before conversion and keep that charge for the lifetime of the
		// returned traversal list, including while nested Forms are visited.
		dashEntries := len(path.StrokeStyle.Dash)
		if ledger != nil {
			if !ledger.reserveDashEntries(dashEntries) {
				return nil, 0, wrapError(ErrResourceLimit, "display", operation, fmt.Errorf("recursive DisplayList dash patterns exceed entry budget %d", pathClipTrackerDashEntryBudget))
			}
			// Include the in-progress conversion in deferred rollback. A
			// conversion error must not leave its pre-allocation reservation
			// charged to the shared traversal ledger.
			retainedDashEntries += dashEntries
		}
		converted, err := displayListFromPathsWithTransformContext(ctx, []PathPaint{path}, tolerance, limit, transform)
		if err != nil {
			return nil, 0, err
		}
		if len(converted.Commands) == 0 && ledger != nil {
			ledger.releaseDashEntries(dashEntries)
			retainedDashEntries -= dashEntries
		}
		for _, command := range converted.Commands {
			if err := ctx.Err(); err != nil { return nil, 0, err }
			segments := formDisplayCommandSegmentCount(&command)
			if !formDisplayGeometryBudgetFits(used, segments, aggregateLimit) {
				return nil, 0, wrapError(ErrResourceLimit, "display", operation, fmt.Errorf("paths exceed aggregate segment limit %d at path %d", aggregateLimit, index))
			}
			used += segments
			list.Append(command)
		}
	}
	completed = true
	return list, used, nil
}

func newPathClipStateTracker(operations []ContentOperation, paints []PathPaint, maxDepth int, initial []PathClipRegion) (*pathClipStateTracker, error) {
	return newPathClipStateTrackerContext(context.Background(), operations, paints, maxDepth, initial)
}

func newPathClipStateTrackerContext(ctx context.Context, operations []ContentOperation, paints []PathPaint, maxDepth int, initial []PathClipRegion) (*pathClipStateTracker, error) {
	return newPathClipStateTrackerWithLedgerContext(ctx, operations, paints, maxDepth, initial, nil)
}

func newPathClipStateTrackerWithLedger(operations []ContentOperation, paints []PathPaint, maxDepth int, initial []PathClipRegion, ledger *pathClipGeometryLedger) (*pathClipStateTracker, error) {
	return newPathClipStateTrackerWithLedgerContext(context.Background(), operations, paints, maxDepth, initial, ledger)
}

func newPathClipStateTrackerWithLedgerContext(ctx context.Context, operations []ContentOperation, paints []PathPaint, maxDepth int, initial []PathClipRegion, ledger *pathClipGeometryLedger) (*pathClipStateTracker, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("nil context"))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if maxDepth == 0 {
		maxDepth = 256
	}
	if maxDepth < 0 {
		return nil, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("graphics-state depth cannot be negative"))
	}
	initialSegments, fits := pathClipRegionSegmentCount(initial)
	if !fits || initialSegments > pathClipTrackerGeometryBudget {
		return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("initial clipping geometry exceeds segment budget %d", pathClipTrackerGeometryBudget))
	}
	if ledger == nil {
		ledger = &pathClipGeometryLedger{}
	}
	if len(initial) > pathClipTrackerDescriptorBudget {
		return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("initial clipping descriptors exceed budget %d", pathClipTrackerDescriptorBudget))
	}
	if !ledger.reserveResources(initialSegments, len(initial)) {
		return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("recursive initial clipping resources exceed budget"))
	}
	active, cloneErr := cloneClipRegionsContext(ctx, initial)
	if cloneErr != nil {
		ledger.releaseResources(initialSegments, len(initial))
		return nil, cloneErr
	}
	if err := ctx.Err(); err != nil {
		ledger.releaseResources(initialSegments, len(initial))
		return nil, err
	}
	return &pathClipStateTracker{
		ctx: ctx,
		operations: operations,
		paints: paints,
		maxDepth: maxDepth,
		active: active,
		stack: make([][]PathClipRegion, 0),
		ledger: ledger,
	}, nil
}

// Close releases this tracker's active and q/Q-saved geometry. Returned
// snapshots remain charged until their owner calls ReleaseSnapshot.
func (tracker *pathClipStateTracker) Close() {
	if tracker == nil || tracker.closed {
		return
	}
	activeSegments, fits := pathClipRegionSegmentCount(tracker.active)
	if !fits {
		activeSegments = pathClipTrackerGeometryBudget
	}
	tracker.ledger.releaseResources(activeSegments+tracker.retainedSegments, len(tracker.active)+tracker.retainedDescriptors)
	clear(tracker.active)
	tracker.active = nil
	clear(tracker.stack)
	tracker.stack = nil
	// A closed tracker must not pin the parsed operation stream or traced
	// path geometry. Outstanding snapshots remain caller-owned, so preserve
	// only their release records until the final ReleaseSnapshot call.
	tracker.operations = nil
	tracker.paints = nil
	if len(tracker.snapshotCharges) == 0 {
		tracker.snapshotCharges = nil
	}
	tracker.retainedSegments = 0
	tracker.retainedDescriptors = 0
	tracker.closed = true
}

func (tracker *pathClipStateTracker) appendActiveClip(region PathClipRegion, offset int) error {
	activeSegments, fits := pathClipRegionSegmentCount(tracker.active)
	if !fits || !pathClipTrackerGeometryFits(activeSegments, tracker.retainedSegments, tracker.snapshotSegments, len(region.Segments)) {
		return wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("active clipping geometry exceeds segment budget %d at byte %d", pathClipTrackerGeometryBudget, offset))
	}
	oldCount := len(tracker.active)
	newCount := oldCount + 1
	if oldCount+tracker.retainedDescriptors+tracker.snapshotDescriptors+newCount > pathClipTrackerDescriptorBudget {
		return wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("active clipping descriptors exceed budget %d at byte %d", pathClipTrackerDescriptorBudget, offset))
	}
	if err := tracker.ctx.Err(); err != nil {
		return err
	}
	if !tracker.ledger.reserveResources(len(region.Segments), newCount) {
		return wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("recursive active clipping resources exceed budget at byte %d", offset))
	}
	reserved := true
	defer func() {
		if reserved {
			tracker.ledger.releaseResources(len(region.Segments), newCount)
		}
	}()
	segments, err := clonePathSegmentsContext(tracker.ctx, region.Segments)
	if err != nil {
		return err
	}
	next := make([]PathClipRegion, newCount)
	copy(next, tracker.active)
	if err := tracker.ctx.Err(); err != nil {
		return err
	}
	next[newCount-1] = PathClipRegion{Segments: segments, EvenOdd: region.EvenOdd}
	if err := tracker.ctx.Err(); err != nil {
		return err
	}
	tracker.ledger.releaseResources(0, oldCount)
	tracker.active = next
	reserved = false
	return nil
}

// SnapshotAt returns the clipping state immediately before the operator at
// offset. Offsets must be nondecreasing; the returned snapshot owns its data.
func (tracker *pathClipStateTracker) SnapshotAt(offset int) ([]PathClipRegion, error) {
	if tracker == nil {
		return nil, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("nil clipping-state tracker"))
	}
	if tracker.closed {
		return nil, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("clipping-state tracker is closed"))
	}
	if tracker.hasOffset && offset < tracker.lastOffset {
		return nil, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("clipping-state offsets must be nondecreasing"))
	}
	if err := tracker.ctx.Err(); err != nil {
		return nil, err
	}
	for tracker.operationIndex < len(tracker.operations) {
		if err := tracker.ctx.Err(); err != nil {
			return nil, err
		}
		operation := tracker.operations[tracker.operationIndex]
		if operation.Offset >= offset {
			break
		}
		// A completed clipping path whose paint operator precedes this
		// graphics-state operator must become active before q saves the
		// current state (or Q restores it). Equal offsets are handled below,
		// after the operator, preserving the existing operator-boundary rule.
		for tracker.paintIndex < len(tracker.paints) && tracker.paints[tracker.paintIndex].Offset < operation.Offset {
			if err := tracker.ctx.Err(); err != nil {
				return nil, err
			}
			paint := tracker.paints[tracker.paintIndex]
			if paint.Clip {
				if err := tracker.appendActiveClip(PathClipRegion{Segments: paint.Segments, EvenOdd: paint.ClipEvenOdd}, paint.Offset); err != nil {
					return nil, err
				}
			}
			tracker.paintIndex++
		}
		switch operation.Name {
		case "q":
			if len(tracker.stack) >= tracker.maxDepth {
				return nil, pathError(operation, fmt.Sprintf("graphics-state stack exceeds limit %d", tracker.maxDepth))
			}
			if len(tracker.stack) >= pathClipTrackerStateStackBudget {
				return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("graphics-state stack exceeds resource budget %d at byte %d", pathClipTrackerStateStackBudget, operation.Offset))
			}
			activeSegments, fits := pathClipRegionSegmentCount(tracker.active)
			if !fits || !pathClipTrackerGeometryFits(activeSegments, tracker.retainedSegments, tracker.snapshotSegments, activeSegments) {
				return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("saved clipping snapshots exceed segment budget %d at byte %d", pathClipTrackerGeometryBudget, operation.Offset))
			}
			activeDescriptors := len(tracker.active)
			if activeDescriptors*2+tracker.retainedDescriptors+tracker.snapshotDescriptors > pathClipTrackerDescriptorBudget {
				return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("saved clipping descriptors exceed budget %d at byte %d", pathClipTrackerDescriptorBudget, operation.Offset))
			}
			if !tracker.ledger.reserveResources(activeSegments, activeDescriptors) {
				return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("recursive saved clipping resources exceed budget at byte %d", operation.Offset))
			}
			saved, cloneErr := cloneClipRegionsContext(tracker.ctx, tracker.active)
			if cloneErr != nil {
				tracker.ledger.releaseResources(activeSegments, activeDescriptors)
				return nil, cloneErr
			}
			tracker.stack = append(tracker.stack, saved)
			tracker.retainedSegments += activeSegments
			tracker.retainedDescriptors += activeDescriptors
		case "Q":
			if len(tracker.stack) == 0 {
				return nil, pathError(operation, "graphics-state stack underflow")
			}
			// Q transfers the saved snapshot back to active state. The saved
			// copy stops being a retained snapshot, while the previous active
			// geometry is discarded; only other outstanding q snapshots remain
			// charged after this transfer.
			savedIndex := len(tracker.stack) - 1
			saved := tracker.stack[savedIndex]
			savedSegments, fits := pathClipRegionSegmentCount(saved)
			if !fits || savedSegments > tracker.retainedSegments {
				return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("saved clipping geometry accounting is inconsistent at byte %d", operation.Offset))
			}
			currentSegments, currentFits := pathClipRegionSegmentCount(tracker.active)
			if !currentFits {
				return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("active clipping geometry accounting is inconsistent at byte %d", operation.Offset))
			}
			savedDescriptors := len(saved)
			if savedDescriptors > tracker.retainedDescriptors {
				return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("saved clipping descriptor accounting is inconsistent at byte %d", operation.Offset))
			}
			currentDescriptors := len(tracker.active)
			tracker.retainedSegments -= savedSegments
			tracker.retainedDescriptors -= savedDescriptors
			tracker.stack[savedIndex] = nil
			tracker.stack = tracker.stack[:savedIndex]
			tracker.active = saved
			tracker.ledger.releaseResources(currentSegments, currentDescriptors)
		}
		for tracker.paintIndex < len(tracker.paints) && tracker.paints[tracker.paintIndex].Offset <= operation.Offset {
			if err := tracker.ctx.Err(); err != nil {
				return nil, err
			}
			paint := tracker.paints[tracker.paintIndex]
			if paint.Offset == operation.Offset && paint.Clip {
				if err := tracker.appendActiveClip(PathClipRegion{Segments: paint.Segments, EvenOdd: paint.ClipEvenOdd}, paint.Offset); err != nil {
					return nil, err
				}
			}
			tracker.paintIndex++
		}
		tracker.operationIndex++
	}
	// A clip paint may occur after the last graphics-state operator before
	// the requested snapshot offset. Consume those paints too; otherwise a
	// snapshot between operators would omit already-completed clipping paths.
	for tracker.paintIndex < len(tracker.paints) && tracker.paints[tracker.paintIndex].Offset < offset {
		if err := tracker.ctx.Err(); err != nil {
			return nil, err
		}
		paint := tracker.paints[tracker.paintIndex]
		if paint.Clip {
			if err := tracker.appendActiveClip(PathClipRegion{Segments: paint.Segments, EvenOdd: paint.ClipEvenOdd}, paint.Offset); err != nil {
					return nil, err
				}
		}
		tracker.paintIndex++
	}
	activeSegments, fits := pathClipRegionSegmentCount(tracker.active)
	if !fits || !pathClipTrackerGeometryFits(activeSegments, tracker.retainedSegments, tracker.snapshotSegments, activeSegments) {
		return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("outstanding clipping snapshots exceed segment budget %d at byte %d (active=%d retained=%d snapshots=%d)", pathClipTrackerGeometryBudget, offset, activeSegments, tracker.retainedSegments, tracker.snapshotSegments))
	}
	activeDescriptors := len(tracker.active)
	if activeDescriptors*2+tracker.retainedDescriptors+tracker.snapshotDescriptors > pathClipTrackerDescriptorBudget {
		return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("outstanding clipping snapshots exceed descriptor budget %d at byte %d", pathClipTrackerDescriptorBudget, offset))
	}
	if !tracker.ledger.reserveResources(activeSegments, activeDescriptors) {
		return nil, wrapError(ErrResourceLimit, "form", "TracePaths", fmt.Errorf("recursive outstanding clipping resources exceed budget at byte %d", offset))
	}
	snapshot, cloneErr := cloneClipRegionsContext(tracker.ctx, tracker.active)
	if cloneErr != nil {
		tracker.ledger.releaseResources(activeSegments, activeDescriptors)
		return nil, cloneErr
	}
	if err := tracker.ctx.Err(); err != nil {
		tracker.ledger.releaseResources(activeSegments, activeDescriptors)
		return nil, err
	}
	if len(snapshot) > 0 {
		if tracker.snapshotCharges == nil {
			tracker.snapshotCharges = make(map[*PathClipRegion]pathClipSnapshotCharge)
		}
		tracker.snapshotCharges[&snapshot[0]] = pathClipSnapshotCharge{segments: activeSegments, descriptors: activeDescriptors}
	}
	tracker.snapshotSegments += activeSegments
	tracker.snapshotDescriptors += activeDescriptors
	tracker.lastOffset = offset
	tracker.hasOffset = true
	return snapshot, nil
}

// ReleaseSnapshot releases the tracker's accounting for a snapshot returned by
// SnapshotAt. Call it when the caller and any child traversal no longer retain
// that snapshot. The snapshot itself remains caller-owned and is not mutated.
func (tracker *pathClipStateTracker) ReleaseSnapshot(snapshot []PathClipRegion) {
	if tracker == nil || len(snapshot) == 0 || tracker.snapshotCharges == nil {
		return
	}
	key := &snapshot[0]
	charge, ok := tracker.snapshotCharges[key]
	if !ok {
		return
	}
	delete(tracker.snapshotCharges, key)
	if tracker.closed && len(tracker.snapshotCharges) == 0 {
		tracker.snapshotCharges = nil
	}
	tracker.snapshotSegments -= charge.segments
	tracker.snapshotDescriptors -= charge.descriptors
	tracker.ledger.releaseResources(charge.segments, charge.descriptors)
	if tracker.snapshotSegments < 0 {
		tracker.snapshotSegments = 0
	}
	if tracker.snapshotDescriptors < 0 {
		tracker.snapshotDescriptors = 0
	}
}

// pathClipStateAtOffset replays q/Q and completed clipping paths up to (but
// excluding) the supplied operator offset. It remains the one-shot helper for
// callers that do not need multiple snapshots from the same Form.
func pathClipStateAtOffset(operations []ContentOperation, paints []PathPaint, offset, maxDepth int, initial []PathClipRegion) ([]PathClipRegion, error) {
	tracker, err := newPathClipStateTracker(operations, paints, maxDepth, initial)
	if err != nil {
		return nil, err
	}
	defer tracker.Close()
	return tracker.SnapshotAt(offset)
}

// displayClipRegionsFromPathClips is the non-cancellable compatibility wrapper.
func displayClipRegionsFromPathClips(regions []PathClipRegion, tolerance float64, maxSegments int) ([]display.ClipRegion, error) {
	return displayClipRegionsFromPathClipsContext(context.Background(), regions, tolerance, maxSegments)
}

// displayClipRegionsFromPathClipsContext flattens and detaches inherited PDF
// clips while observing cancellation throughout both geometry generation and
// the retained point-buffer copy.
func displayClipRegionsFromPathClipsContext(ctx context.Context, regions []PathClipRegion, tolerance float64, maxSegments int) ([]display.ClipRegion, error) {
	if ctx == nil { return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormImageDisplayList", fmt.Errorf("nil context")) }
	if err := ctx.Err(); err != nil { return nil, err }
	if maxSegments <= 0 { return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormImageDisplayList", fmt.Errorf("clip segment limit must be positive")) }
	out := make([]display.ClipRegion, 0, len(regions))
	used := 0
	for i, region := range regions {
		if err := ctx.Err(); err != nil { return nil, err }
		remaining := maxSegments - used
		if remaining <= 0 { return nil, wrapError(ErrResourceLimit, "display", "BuildPageFormImageDisplayList", fmt.Errorf("inherited clips exceed segment limit %d", maxSegments)) }
		flat, err := (PathPaint{Segments: region.Segments, Fill: true}).FlattenContext(ctx, tolerance, remaining)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) { return nil, err }
			kind := ErrInvalidInput
			if IsCode(err, ErrResourceLimit) { kind = ErrResourceLimit }
			return nil, wrapError(kind, "display", "BuildPageFormImageDisplayList", fmt.Errorf("inherited clip %d: %w", i, err))
		}
		count := flattenedSegmentCount(flat)
		if count > remaining { return nil, wrapError(ErrResourceLimit, "display", "BuildPageFormImageDisplayList", fmt.Errorf("inherited clip %d exceeds remaining segment limit %d", i, remaining)) }
		used += count
		contours := make([]display.Contour, 0, len(flat.Contours))
		for _, contour := range flat.Contours {
			if err := ctx.Err(); err != nil { return nil, err }
			points, err := copyGeometryPointsContext(ctx, contour.Points)
			if err != nil { return nil, err }
			for _, point := range points {
				if err := ctx.Err(); err != nil { return nil, err }
				if !finitePoint(point) { return nil, wrapError(ErrMalformedPDF, "display", "BuildPageFormImageDisplayList", fmt.Errorf("inherited clip %d contains a non-finite point", i)) }
			}
			contours = append(contours, display.Contour{Points: points, Closed: true})
		}
		out = append(out, display.ClipRegion{Contours: contours, EvenOdd: region.EvenOdd})
	}
	if err := ctx.Err(); err != nil { return nil, err }
	return out, nil
}

// BuildPageFormPathDisplayListContext recursively emits vector paths from
// page-invoked Form XObjects and nested child Forms, preserving Do/path order.
// It deliberately omits Image XObjects and text. ContentOffset values remain
// local to their source stream; list order is the authoritative paint order.
func (d *Document) buildPageFormPathDisplayListContext(ctx context.Context, pageIndex int, opts ContentParseOptions, tolerance float64, maxSegmentsPerPath, maxDepth, maxObjects int, inheritPageClips bool) (*display.List, error) {
	return d.buildPageFormPathDisplayListContextWithInitialDashEntries(ctx, pageIndex, opts, tolerance, maxSegmentsPerPath, maxDepth, maxObjects, inheritPageClips, 0)
}

func (d *Document) buildPageFormPathDisplayListContextWithInitialDashEntries(ctx context.Context, pageIndex int, opts ContentParseOptions, tolerance float64, maxSegmentsPerPath, maxDepth, maxObjects int, inheritPageClips bool, initialDashEntries int) (*display.List, error) {
	if initialDashEntries < 0 || initialDashEntries > pathClipTrackerDashEntryBudget {
		return nil, wrapError(ErrResourceLimit, "display", "BuildPageFormPathDisplayList", fmt.Errorf("initial recursive dash entries exceed budget %d", pathClipTrackerDashEntryBudget))
	}
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormPathDisplayList", fmt.Errorf("nil context"))
	}
	if d == nil {
		return nil, nilDocumentError("display", "BuildPageFormPathDisplayList")
	}
	maxDepth, maxObjects, err := normalizeFormTraversalLimits(maxDepth, maxObjects)
	if err != nil { return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormPathDisplayList", err) }
	// Reject pre-canceled requests before parsing and recheck immediately
	// after the context-aware page invocation trace.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	roots, err := d.TracePageImageXObjectInvocationsContext(ctx, pageIndex, opts)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	// Parse page caller state before taking the document read lock and before
	// acquiring this traversal's task slot; ParsePageContents owns both.
	clipLedger := &pathClipGeometryLedger{usedDashEntries: initialDashEntries}
	var pageClipTracker *pathClipStateTracker
	if inheritPageClips {
		// Check cancellation on both sides of page parsing and clip-state
		// preparation so interruption is not delayed by clip replay.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pageOperations, err := d.ParsePageContentsContext(ctx, pageIndex, opts)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err != nil {
			return nil, err
		}
		pagePaths, err := tracePathOperationsWithStateAndLedgerContext(ctx, pageOperations, opts.MaxGraphicsStateDepth, geometry.Identity(), nil, clipLedger)
		if err != nil {
			return nil, err
		}
		defer func() {
			clipLedger.releaseResources(pathPaintGeometrySegmentCount(pagePaths), pathPaintGeometryDescriptorCount(pagePaths))
			clipLedger.releaseDashEntries(pathPaintDashEntryCount(pagePaths))
		}()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pageClipTracker, err = newPathClipStateTrackerWithLedgerContext(ctx, pageOperations, pagePaths, opts.MaxGraphicsStateDepth, nil, clipLedger)
		if err != nil {
			return nil, err
		}
		defer pageClipTracker.Close()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	releaseTask, err := d.budget.AcquireTask(ctx)
	if err != nil { return nil, err }
	defer releaseTask()

	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		return nil, &Error{Code: ErrClosed, Stage: "display", Op: "BuildPageFormPathDisplayList", Offset: -1, Object: -1, Page: pageIndex}
	}
	if d.pdfState == nil {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormPathDisplayList", fmt.Errorf("document was opened without OpenPDF"))
	}
	if pageIndex < 0 || pageIndex >= len(d.pdfState.pageResources) {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormPathDisplayList", fmt.Errorf("page index %d out of range", pageIndex))
	}
	maxDecoded := opts.MaxDecodedBytes
	if maxDecoded < 0 { return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormPathDisplayList", fmt.Errorf("decoded-byte budget cannot be negative")) }
	if maxDecoded == 0 { maxDecoded = 64 << 20 }
	usedDecoded, objectCount := int64(0), 0
	visited := make(map[syntax.Reference]bool)
	out := &display.List{}
	// All recursively expanded Form paths share one retained-geometry ceiling;
	// a per-path flatten limit alone would let sibling Forms multiply memory.
	geometryLimit := effectiveCombinedDisplayListSegmentBudget(maxSegmentsPerPath)
	usedGeometrySegments := 0

	var walk func(*FormXObject, syntax.Reference, geometry.Matrix, []PathClipRegion, int, int, []int) error
	walk = func(form *FormXObject, ref syntax.Reference, caller geometry.Matrix, inherited []PathClipRegion, depth, rootOffset int, orderPrefix []int) error {
		if err := ctx.Err(); err != nil { return err }
		if depth > maxDepth { return wrapError(ErrResourceLimit, "display", "BuildPageFormPathDisplayList", fmt.Errorf("Form depth exceeds limit %d", maxDepth)) }
		if visited[ref] { return wrapError(ErrMalformedPDF, "form", "BuildPageFormPathDisplayList", fmt.Errorf("cyclic Form reference %d %d R", ref.ObjectNumber, ref.Generation)) }
		visited[ref] = true
		defer delete(visited, ref)
		objectCount++
		if objectCount > maxObjects { return wrapError(ErrResourceLimit, "display", "BuildPageFormPathDisplayList", fmt.Errorf("Form object count exceeds limit %d", maxObjects)) }
		usedDecoded, err = consumeFormDecodedByteBudget(usedDecoded, int64(form.DecodedBytes), maxDecoded, "BuildPageFormPathDisplayList")
		if err != nil { return err }

		formBBox, err := formBBoxPathClip(form, caller)
		if err != nil { return err }
		formInitialClips, err := pathClipRegionReferencesWithLedger(inherited, formBBox, clipLedger)
		if err != nil { return err }
		releaseInitialClips := func() { clipLedger.releaseResources(len(formBBox.Segments), len(formInitialClips)) }
		paths, err := form.tracePathsWithInitialClipsAndLedgerContext(ctx, caller, formInitialClips, opts.MaxGraphicsStateDepth, clipLedger)
		if err != nil { releaseInitialClips(); return err }
		defer func() {
			clipLedger.releaseResources(pathPaintGeometrySegmentCount(paths), pathPaintGeometryDescriptorCount(paths))
			clipLedger.releaseDashEntries(pathPaintDashEntryCount(paths))
		}()
		clipTracker, err := newPathClipStateTrackerWithLedgerContext(ctx, form.Operations, paths, opts.MaxGraphicsStateDepth, formInitialClips, clipLedger)
		if err != nil { releaseInitialClips(); return err }
		releaseInitialClips()
		defer clipTracker.Close()
		local, localGeometrySegments, err := displayListFromPathsWithinGeometryBudgetContext(ctx, paths, tolerance, maxSegmentsPerPath, geometryLimit-usedGeometrySegments, clipLedger)
		if err != nil { return err }
		// Reserve this Form's complete local output before descending into child
		// Forms; those child commands coexist with these retained parent paths.
		usedGeometrySegments += localGeometrySegments
		invocations, err := form.traceInvocationsWithinBudgetContext(ctx, caller, opts.MaxGraphicsStateDepth, formInvocationRecordBudget)
		if err != nil { return err }

		// Both streams preserve source-operation order. Merge them lazily so
		// recursive Forms do not allocate a second slice proportional to all
		// local commands and XObject invocations.
		commandIndex, invocationIndex := 0, 0
		for commandIndex < len(local.Commands) || invocationIndex < len(invocations) {
			if err := ctx.Err(); err != nil { return err }
			item, nextCommandIndex, nextInvocationIndex := nextFormDisplayEvent(local.Commands, invocations, commandIndex, invocationIndex)
			commandIndex, invocationIndex = nextCommandIndex, nextInvocationIndex
			if item.command != nil {
				// Keep the recursive emitter defensive: clipping-only paths
				// establish state for later Do operators but are never paints.
				// The generic path-to-display converter applies the same rule;
				// enforcing it here prevents non-painting commands from entering
				// the merged Form PaintOrder stream.
				if item.command.Path != nil && !item.command.Path.Fill && !item.command.Path.Stroke {
					continue
				}
				command := *item.command
				// Keep the page invocation offset for page-level graphics-state
				// replay and store the complete Form-local ancestry separately.
				command.ContentOffset = rootOffset
				command.PaintOrder = appendPaintOrder(orderPrefix, item.offset)
				command.PreserveActiveClips = true
				// List.Append transfers the command's slice ownership by value.
				// Clear the temporary local slot immediately so the local list does
				// not keep a second reference to the same flattened geometry.
				out.Append(command)
				*item.command = display.Command{}
				continue
			}
			childRef, err := resolveFormXObjectReferenceContext(ctx, d.pdfState.objects, form.resources, item.invocation.ResourceName)
			if err != nil { return err }
			indirect, err := d.pdfState.objects.ResolveContext(ctx, childRef)
			if err != nil { return classifyOpenPDFParseError("form-object", "BuildPageFormPathDisplayList", err) }
			stream, ok := indirect.Value.(syntax.Stream)
			if !ok { return wrapError(ErrMalformedPDF, "form-object", "BuildPageFormPathDisplayList", fmt.Errorf("XObject /%s is not a stream", item.invocation.ResourceName)) }
			subtype, ok := stream.Dictionary["Subtype"].(syntax.Name)
			if !ok { return wrapError(ErrMalformedPDF, "form-object", "BuildPageFormPathDisplayList", fmt.Errorf("XObject /%s has no valid subtype", item.invocation.ResourceName)) }
			if string(subtype) != "Form" { continue }
			if depth >= maxDepth { return wrapError(ErrResourceLimit, "display", "BuildPageFormPathDisplayList", fmt.Errorf("Form nesting exceeds limit %d", maxDepth)) }
			if visited[childRef] { return wrapError(ErrMalformedPDF, "form", "BuildPageFormPathDisplayList", fmt.Errorf("cyclic Form reference %d %d R", childRef.ObjectNumber, childRef.Generation)) }
			if objectCount >= maxObjects { return wrapError(ErrResourceLimit, "display", "BuildPageFormPathDisplayList", fmt.Errorf("Form object count exceeds limit %d", maxObjects)) }
			remaining := maxDecoded-usedDecoded
			if remaining <= 0 { return wrapError(ErrResourceLimit, "display", "BuildPageFormPathDisplayList", fmt.Errorf("Form tree exhausted decoded-byte budget %d", maxDecoded)) }
			childOpts := opts
			childOpts.MaxDecodedBytes = remaining
			child, err := d.parseFormXObjectValue(ctx, indirect.Value, form.resources, item.invocation.ResourceName, childOpts, "BuildPageFormPathDisplayList")
			if err != nil { return err }
			childInherited, err := clipTracker.SnapshotAt(item.invocation.Offset)
			if err != nil { return err }
			childErr := walk(child, childRef, item.invocation.CTM, childInherited, depth+1, rootOffset, appendPaintOrder(orderPrefix, item.invocation.Offset))
			clipTracker.ReleaseSnapshot(childInherited)
			if childErr != nil { return childErr }
		}
		return nil
	}

	for _, root := range roots {
		if err := ctx.Err(); err != nil { return nil, err }
		ref, err := resolveFormXObjectReferenceContext(ctx, d.pdfState.objects, d.pdfState.pageResources[pageIndex], root.ResourceName)
		if err != nil { return nil, err }
		indirect, err := d.pdfState.objects.ResolveContext(ctx, ref)
		if err != nil { return nil, classifyOpenPDFParseError("form-object", "BuildPageFormPathDisplayList", err) }
		stream, ok := indirect.Value.(syntax.Stream)
		if !ok { return nil, wrapError(ErrMalformedPDF, "form-object", "BuildPageFormPathDisplayList", fmt.Errorf("XObject /%s is not a stream", root.ResourceName)) }
		subtype, ok := stream.Dictionary["Subtype"].(syntax.Name)
		if !ok { return nil, wrapError(ErrMalformedPDF, "form-object", "BuildPageFormPathDisplayList", fmt.Errorf("XObject /%s has no valid subtype", root.ResourceName)) }
		if string(subtype) != "Form" { continue }
		if objectCount >= maxObjects { return nil, wrapError(ErrResourceLimit, "display", "BuildPageFormPathDisplayList", fmt.Errorf("Form object count exceeds limit %d", maxObjects)) }
		if visited[ref] { return nil, wrapError(ErrMalformedPDF, "form", "BuildPageFormPathDisplayList", fmt.Errorf("cyclic Form reference %d %d R", ref.ObjectNumber, ref.Generation)) }
		rootOpts := opts
		if remaining := maxDecoded-usedDecoded; rootOpts.MaxDecodedBytes == 0 || int64(rootOpts.MaxDecodedBytes) > remaining {
			if remaining <= 0 { return nil, wrapError(ErrResourceLimit, "display", "BuildPageFormPathDisplayList", fmt.Errorf("Form tree exhausted decoded-byte budget %d", maxDecoded)) }
			rootOpts.MaxDecodedBytes = remaining
		}
		child, err := d.parseFormXObjectValue(ctx, indirect.Value, d.pdfState.pageResources[pageIndex], root.ResourceName, rootOpts, "BuildPageFormPathDisplayList")
		if err != nil { return nil, err }
		// Page-level clipping is the caller graphics state for every root
		// Form invocation. Snapshot it at the Do operator so clips established
		// later in the page stream cannot leak backward, and q/Q restoration is
		// replayed independently for each sibling invocation.
		var pageInherited []PathClipRegion
		if inheritPageClips {
			pageInherited, err = pageClipTracker.SnapshotAt(root.Offset)
			if err != nil { return nil, err }
		}
		walkErr := walk(child, ref, root.CTM, pageInherited, 1, root.Offset, []int{root.Offset})
		if inheritPageClips { pageClipTracker.ReleaseSnapshot(pageInherited) }
		if walkErr != nil { return nil, walkErr }
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// BuildPageFormPathDisplayListContext recursively emits Form paths with
// the caller page's active clipping state captured at each root Do operator.
func (d *Document) BuildPageFormPathDisplayListContext(ctx context.Context, pageIndex int, opts ContentParseOptions, tolerance float64, maxSegmentsPerPath, maxDepth, maxObjects int) (*display.List, error) {
	return d.buildPageFormPathDisplayListContext(ctx, pageIndex, opts, tolerance, maxSegmentsPerPath, maxDepth, maxObjects, true)
}

// BuildPageFormPathDisplayListForDisplayContext emits recursive Form paths
// with the checked page user-to-display transform attached to each command.
// Path geometry and active clips remain in page user space.
func (d *Document) buildPageFormPathDisplayListForDisplayContext(ctx context.Context, pageIndex int, opts ContentParseOptions, tolerance float64, maxSegmentsPerPath, maxDepth, maxObjects int, inheritPageClips bool) (*display.List, error) {
	if ctx == nil { return nil, wrapError(ErrInvalidInput, "display", "BuildPageFormPathDisplayListForDisplay", fmt.Errorf("nil context")) }
	if d == nil { return nil, nilDocumentError("display", "BuildPageFormPathDisplayListForDisplay") }
	if err := ctx.Err(); err != nil { return nil, err }
	page, err := d.Page(pageIndex)
	if err != nil { return nil, err }
	transform, err := page.UserToDisplayMatrixChecked()
	if err != nil { return nil, wrapError(ErrMalformedPDF, "display", "BuildPageFormPathDisplayListForDisplay", err) }
	list, err := d.buildPageFormPathDisplayListContext(ctx, pageIndex, opts, tolerance, maxSegmentsPerPath, maxDepth, maxObjects, inheritPageClips)
	if err != nil { return nil, err }
	for i := range list.Commands {
		if err := ctx.Err(); err != nil { return nil, err }
		list.Commands[i].Transform = transform
	}
	if err := ctx.Err(); err != nil { return nil, err }
	return list, nil
}

// BuildPageFormPathDisplayListForDisplayContext is the public display-space
// builder and includes page-level caller clipping at each Form invocation.
func (d *Document) BuildPageFormPathDisplayListForDisplayContext(ctx context.Context, pageIndex int, opts ContentParseOptions, tolerance float64, maxSegmentsPerPath, maxDepth, maxObjects int) (*display.List, error) {
	return d.buildPageFormPathDisplayListForDisplayContext(ctx, pageIndex, opts, tolerance, maxSegmentsPerPath, maxDepth, maxObjects, true)
}

// BuildPageFormPathDisplayListForDisplay is the non-cancellable display-space wrapper.
func (d *Document) BuildPageFormPathDisplayListForDisplay(pageIndex int, opts ContentParseOptions, tolerance float64, maxSegmentsPerPath, maxDepth, maxObjects int) (*display.List, error) {
	return d.BuildPageFormPathDisplayListForDisplayContext(context.Background(), pageIndex, opts, tolerance, maxSegmentsPerPath, maxDepth, maxObjects)
}

// BuildPageFormPathDisplayList is the non-cancellable convenience wrapper.
func (d *Document) BuildPageFormPathDisplayList(pageIndex int, opts ContentParseOptions, tolerance float64, maxSegmentsPerPath, maxDepth, maxObjects int) (*display.List, error) {
	return d.BuildPageFormPathDisplayListContext(context.Background(), pageIndex, opts, tolerance, maxSegmentsPerPath, maxDepth, maxObjects)
}

func formBBoxClip(form *FormXObject, caller geometry.Matrix) (PathClipRegion, error) {
	if form == nil || !finiteFormMatrix(caller) || !finiteFormMatrix(form.Matrix) || !finiteRect(form.BBox) {
		return PathClipRegion{}, wrapError(ErrMalformedPDF, "form", "formBBoxClip", fmt.Errorf("invalid Form clip geometry"))
	}
	transform := caller.Mul(form.Matrix)
	if !finiteFormMatrix(transform) { return PathClipRegion{}, wrapError(ErrMalformedPDF, "form", "formBBoxClip", fmt.Errorf("Form clip transform overflows")) }
	points := []geometry.Point{
		transform.Transform(form.BBox.Min),
		transform.Transform(geometry.Point{X: form.BBox.Max.X, Y: form.BBox.Min.Y}),
		transform.Transform(form.BBox.Max),
		transform.Transform(geometry.Point{X: form.BBox.Min.X, Y: form.BBox.Max.Y}),
	}
	for _, point := range points { if !finitePoint(point) { return PathClipRegion{}, wrapError(ErrMalformedPDF, "form", "formBBoxClip", fmt.Errorf("Form clip point is non-finite")) } }
	return PathClipRegion{Segments: []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{points[0]}},
		{Kind: PathLine, Points: [3]geometry.Point{points[1]}},
		{Kind: PathLine, Points: [3]geometry.Point{points[2]}},
		{Kind: PathLine, Points: [3]geometry.Point{points[3]}},
		{Kind: PathClose},
	}}, nil
}


// formDisplayCommandSegmentCount counts path geometry and all clip geometry
// retained by one recursively emitted Form command, saturating on overflow.
func formDisplayCommandSegmentCount(command *display.Command) int {
	if command == nil {
		return 0
	}
	count := 0
	if command.Path != nil {
		count = displayContourSegmentCount(command.Path.Contours)
		count = saturatingSegmentCountAdd(count, displayClipRegionsSegmentCount(command.Path.ActiveClips))
	}
	return count
}


func formDisplayGeometryBudgetFits(used, added, limit int) bool {
	if used < 0 || added < 0 || limit < 0 || used > limit {
		return false
	}
	return added <= limit-used
}


// formDisplayGeometryBudgetFits checks a cumulative retained-geometry budget
// without adding potentially overflowing integer values.
