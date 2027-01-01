package pdf

import (
	"context"
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/geometry"
)

// PathSegmentKind identifies a PDF path construction command.
type PathSegmentKind uint8

const (
	PathMove PathSegmentKind = iota + 1
	PathLine
	PathCurve
	PathClose
)

// PathSegment stores coordinates after applying the CTM active when the
// corresponding PDF path operator was encountered.
type PathSegment struct {
	Kind PathSegmentKind
	Points [3]geometry.Point
}

// StrokeStyle is the page-space line state applied when a path is painted.
type StrokeStyle struct {
	Width float64
	Cap int
	Join int
	MiterLimit float64
	Dash []float64
	DashPhase float64
}

func cloneStrokeStyle(style StrokeStyle) StrokeStyle {
	style.Dash = append([]float64(nil), style.Dash...)
	return style
}

// cloneFloat64Context detaches a retained numeric slice in bounded chunks.
func cloneFloat64Context(ctx context.Context, values []float64) ([]float64, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "path", "cloneFloat64Context", fmt.Errorf("nil context"))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([]float64, len(values))
	const chunkSize = 256
	for start := 0; start < len(values); {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := start + chunkSize
		if end > len(values) {
			end = len(values)
		}
		copy(out[start:end], values[start:end])
		start = end
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// cloneStrokeStyleContext preserves scalar state while detaching its dash
// pattern with cancellation checks during large copies.
func cloneStrokeStyleContext(ctx context.Context, style StrokeStyle) (StrokeStyle, error) {
	dash, err := cloneFloat64Context(ctx, style.Dash)
	if err != nil {
		return StrokeStyle{}, err
	}
	style.Dash = dash
	return style, nil
}

// PathPaint records one completed path and its painting/clipping semantics.
type PathPaint struct {
	Segments []PathSegment
	Stroke bool
	Fill bool
	EvenOdd bool
	Clip bool
	ClipEvenOdd bool
	ActiveClips []PathClipRegion
	StrokeStyle StrokeStyle
	Operator string
	Offset int
}

// PathClipRegion is one member of the cumulative clipping intersection.
type PathClipRegion struct {
	Segments []PathSegment
	EvenOdd bool
}

func clonePathClipRegionDescriptors(regions []PathClipRegion) []PathClipRegion {
	out := make([]PathClipRegion, len(regions))
	copy(out, regions)
	return out
}

// clonePathClipRegionDescriptorsContext detaches the descriptor slice without
// copying immutable geometry buffers, checking cancellation between chunks.
func clonePathClipRegionDescriptorsContext(ctx context.Context, regions []PathClipRegion) ([]PathClipRegion, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "path", "clonePathClipRegionDescriptorsContext", fmt.Errorf("nil context"))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([]PathClipRegion, len(regions))
	const chunkSize = 256
	for start := 0; start < len(regions); {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := start + chunkSize
		if end > len(regions) {
			end = len(regions)
		}
		copy(out[start:end], regions[start:end])
		start = end
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func cloneClipRegions(regions []PathClipRegion) []PathClipRegion {
	out := make([]PathClipRegion, len(regions))
	for i, region := range regions {
		out[i] = PathClipRegion{Segments: append([]PathSegment(nil), region.Segments...), EvenOdd: region.EvenOdd}
	}
	return out
}

// clonePathSegmentsContext copies retained path geometry in bounded chunks so
// cancellation is observed during large ownership transfers.
func clonePathSegmentsContext(ctx context.Context, segments []PathSegment) ([]PathSegment, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "path", "clonePathSegmentsContext", fmt.Errorf("nil context"))
	}
	out := make([]PathSegment, len(segments))
	const chunkSize = 256
	for start := 0; start < len(segments); start += chunkSize {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := start + chunkSize
		if end > len(segments) {
			end = len(segments)
		}
		copy(out[start:end], segments[start:end])
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// cloneClipRegionsContext copies clip descriptors and their owned geometry,
// checking cancellation between regions and within large segment buffers.
func cloneClipRegionsContext(ctx context.Context, regions []PathClipRegion) ([]PathClipRegion, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "path", "cloneClipRegionsContext", fmt.Errorf("nil context"))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([]PathClipRegion, len(regions))
	for i, region := range regions {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		segments, err := clonePathSegmentsContext(ctx, region.Segments)
		if err != nil {
			return nil, err
		}
		out[i] = PathClipRegion{Segments: segments, EvenOdd: region.EvenOdd}
	}
	return out, nil
}

// TracePagePaths interprets PDF path construction, painting, and clipping
// operators. Coordinates are transformed into default user space at creation
// time. This is a semantic trace, not a rasterizer or clipping boolean engine.
func (d *Document) TracePagePaths(pageIndex int, opts ContentParseOptions) ([]PathPaint, error) {
	operations, err := d.ParsePageContents(pageIndex, opts)
	if err != nil { return nil, err }
	return tracePathOperations(operations, opts.MaxGraphicsStateDepth)
}

func tracePathOperations(operations []ContentOperation, maxDepth int) ([]PathPaint, error) {
	return tracePathOperationsWithState(operations, maxDepth, geometry.Identity(), nil)
}

// tracePathOperationsWithState starts a content stream with the caller's CTM
// and inherited clip intersection. The initial clip is part of the baseline
// graphics state and therefore survives every balanced q/Q pair.
func tracePathOperationsWithState(operations []ContentOperation, maxDepth int, initialCTM geometry.Matrix, initialClips []PathClipRegion) ([]PathPaint, error) {
	return tracePathOperationsWithStateAndLedger(operations, maxDepth, initialCTM, initialClips, nil)
}

// tracePathOperationsWithStateAndLedger charges independently owned path,
// clip, and dash buffers to the traversal-wide ledger before allocating them.
// On success, only returned PathPaint-owned buffers remain charged to caller.
type pathTraceSavedState struct {
	ctm geometry.Matrix
	clips []PathClipRegion
	clipDescriptors int
	stroke StrokeStyle
}

// popPathTraceSavedState transfers the top snapshot to the active state and
// clears its backing-array slot so truncated stack capacity cannot pin stale
// clip descriptors or Dash Pattern buffers after Q restores the state.
func popPathTraceSavedState(stack []pathTraceSavedState) ([]pathTraceSavedState, pathTraceSavedState) {
	if len(stack) == 0 {
		return stack, pathTraceSavedState{}
	}
	index := len(stack) - 1
	saved := stack[index]
	stack[index] = pathTraceSavedState{}
	return stack[:index], saved
}

func tracePathOperationsWithStateAndLedger(operations []ContentOperation, maxDepth int, initialCTM geometry.Matrix, initialClips []PathClipRegion, ledger *pathClipGeometryLedger) ([]PathPaint, error) {
	return tracePathOperationsWithStateAndLedgerContext(context.Background(), operations, maxDepth, initialCTM, initialClips, ledger)
}

// tracePathOperationsWithStateAndLedgerContext is the cancellable path interpreter.
// It checks cancellation between operations and operands while preserving the
// shared geometry-ledger rollback behavior of the context-free API.
func tracePathOperationsWithStateAndLedgerContext(ctx context.Context, operations []ContentOperation, maxDepth int, initialCTM geometry.Matrix, initialClips []PathClipRegion, ledger *pathClipGeometryLedger) ([]PathPaint, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "path", "TracePagePaths", fmt.Errorf("nil context"))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ledgerCharged, paintCharged := 0, 0
	ledgerDescriptorCharged, paintDescriptorCharged := 0, 0
	ledgerDashCharged, paintDashCharged := 0, 0
	completed := false
	defer func() {
		if ledger == nil {
			return
		}
		if completed {
			ledger.releaseResources(ledgerCharged-paintCharged, ledgerDescriptorCharged-paintDescriptorCharged)
			ledger.releaseDashEntries(ledgerDashCharged - paintDashCharged)
		} else {
			ledger.releaseResources(ledgerCharged, ledgerDescriptorCharged)
			ledger.releaseDashEntries(ledgerDashCharged)
		}
	}()
	reserve := func(segments int) bool {
		if ledger == nil {
			return true
		}
		if !ledger.reserve(segments) {
			return false
		}
		ledgerCharged += segments
		return true
	}
	reserveDescriptors := func(descriptors int) bool {
		if ledger == nil {
			return true
		}
		if !ledger.reserveResources(0, descriptors) {
			return false
		}
		ledgerDescriptorCharged += descriptors
		return true
	}
	releaseDescriptors := func(descriptors int) {
		if ledger == nil || descriptors == 0 {
			return
		}
		ledger.releaseResources(0, descriptors)
		ledgerDescriptorCharged -= descriptors
	}
	reserveDashEntries := func(entries int) bool {
		if ledger == nil {
			return true
		}
		if !ledger.reserveDashEntries(entries) {
			return false
		}
		ledgerDashCharged += entries
		return true
	}
	releaseDashEntries := func(entries int) {
		if ledger == nil || entries == 0 {
			return
		}
		ledger.releaseDashEntries(entries)
		ledgerDashCharged -= entries
	}
	if !finiteMatrix(initialCTM) {
		return nil, wrapError(ErrInvalidInput, "path", "TracePagePaths", fmt.Errorf("initial CTM must be finite"))
	}
	if maxDepth == 0 { maxDepth = 256 }
	if maxDepth < 0 { return nil, wrapError(ErrInvalidInput, "path", "TracePagePaths", fmt.Errorf("graphics-state depth cannot be negative")) }
	ctm := initialCTM
	stack := make([]pathTraceSavedState, 0)
	initialClipSegments, initialFits := pathClipRegionSegmentCount(initialClips)
	if !initialFits {
		return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("initial clip geometry exceeds budget %d", pathClipTrackerGeometryBudget))
	}
	if !reserve(initialClipSegments) {
		return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("recursive initial clip geometry exceeds shared budget %d", pathClipTrackerGeometryBudget))
	}
	retainedGeometrySegments := initialClipSegments
	retainedClipDescriptors := len(initialClips)
	if retainedClipDescriptors > pathClipTrackerDescriptorBudget {
		return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("initial clip descriptors exceed budget %d", pathClipTrackerDescriptorBudget))
	}
	activeClipDescriptors := len(initialClips)
	if !reserveDescriptors(activeClipDescriptors) {
		return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("recursive initial clip descriptors exceed shared budget %d", pathClipTrackerDescriptorBudget))
	}
	activeClips, cloneErr := cloneClipRegionsContext(ctx, initialClips)
	if cloneErr != nil {
		return nil, cloneErr
	}
	strokeStyle := StrokeStyle{Width: 1, MiterLimit: 10}
	// Counts independently owned dash entries in the active state, saved
	// q snapshots, and returned paint records.
	retainedDashEntries := 0
	segments := make([]PathSegment, 0)
	appendSegments := func(op ContentOperation, additions ...PathSegment) error {
		if len(additions) > pathClipTrackerGeometryBudget-retainedGeometrySegments ||
			len(segments) > pathClipTrackerGeometryBudget-retainedGeometrySegments-len(additions) {
			return wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("in-progress path geometry exceeds budget %d at byte %d", pathClipTrackerGeometryBudget, op.Offset))
		}
		if !reserve(len(additions)) {
			return wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("recursive in-progress path geometry exceeds shared budget %d at byte %d", pathClipTrackerGeometryBudget, op.Offset))
		}
		segments = append(segments, additions...)
		return nil
	}
	var current, subpath geometry.Point
	hasCurrent, hasSubpath := false, false
	pendingClip, pendingEvenOdd := false, false
	paints := make([]PathPaint, 0)
	paintClipSegments := 0
	for _, op := range operations {
		if err := ctx.Err(); err != nil { return nil, err }
		nums := make([]float64, len(op.Operands))
		for i, operand := range op.Operands {
			if err := ctx.Err(); err != nil { return nil, err }
			if operand.Kind != ContentNumber || !finite(operand.Number) { nums[i] = math.NaN() } else { nums[i] = operand.Number }
		}
		switch op.Name {
		case "q":
			if len(nums)!=0 { return nil,pathError(op,"q must not have operands") }
			if len(stack)>=maxDepth{return nil,pathError(op,fmt.Sprintf("graphics-state stack exceeds limit %d",maxDepth))}
			if len(stack) >= pathClipTrackerStateStackBudget {
				return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("graphics-state stack exceeds resource budget %d at byte %d", pathClipTrackerStateStackBudget, op.Offset))
			}
			if len(strokeStyle.Dash) > pathClipTrackerDashEntryBudget-retainedDashEntries {
				return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("saved dash state exceeds entry budget %d", pathClipTrackerDashEntryBudget))
			}
			if !reserveDashEntries(len(strokeStyle.Dash)) {
				return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("recursive saved dash state exceeds shared entry budget %d", pathClipTrackerDashEntryBudget))
			}
			retainedDashEntries += len(strokeStyle.Dash)
			if activeClipDescriptors > pathClipTrackerDescriptorBudget-retainedClipDescriptors {
				return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("saved clip descriptors exceed budget %d at byte %d", pathClipTrackerDescriptorBudget, op.Offset))
			}
			retainedClipDescriptors += activeClipDescriptors
			if !reserveDescriptors(activeClipDescriptors) {
				return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("recursive saved clip descriptors exceed shared budget %d at byte %d", pathClipTrackerDescriptorBudget, op.Offset))
			}
			clipSnapshot, cloneErr := clonePathClipRegionDescriptorsContext(ctx, activeClips)
			if cloneErr != nil {
				return nil, cloneErr
			}
			strokeSnapshot, cloneErr := cloneStrokeStyleContext(ctx, strokeStyle)
			if cloneErr != nil {
				return nil, cloneErr
			}
			stack = append(stack, pathTraceSavedState{ctm: ctm, clips: clipSnapshot, clipDescriptors: activeClipDescriptors, stroke: strokeSnapshot})
		case "Q":
			if len(nums) != 0 {
				return nil, pathError(op, "Q must not have operands")
			}
			if len(stack) == 0 {
				return nil, pathError(op, "graphics-state stack underflow")
			}
			var saved pathTraceSavedState
			stack, saved = popPathTraceSavedState(stack)
			currentClipSegments, currentFits := pathClipRegionSegmentCount(activeClips)
			savedClipSegments, savedFits := pathClipRegionSegmentCount(saved.clips)
			if !currentFits || !savedFits || savedClipSegments > currentClipSegments {
				return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("clip geometry accounting is inconsistent at byte %d", op.Offset))
			}
			// q saves clip descriptors but shares their immutable Segment buffers.
			// Q discards only clips appended after that save, so return those
			// buffers to both the local peak counter and the traversal ledger.
			releasedClipSegments := currentClipSegments - savedClipSegments
			if releasedClipSegments > retainedGeometrySegments ||
				(ledger != nil && releasedClipSegments > ledgerCharged) {
				return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("released clip geometry exceeds retained accounting at byte %d", op.Offset))
			}
			if ledger != nil && releasedClipSegments > 0 {
				ledger.release(releasedClipSegments)
				ledgerCharged -= releasedClipSegments
			}
			retainedGeometrySegments -= releasedClipSegments
			ctm = saved.ctm
			retainedClipDescriptors -= activeClipDescriptors
			releaseDescriptors(activeClipDescriptors)
			activeClips = saved.clips
			activeClipDescriptors = saved.clipDescriptors
			// Transfer the saved dash slice into the active state instead of
			// cloning it; release the previous active state's accounting.
			retainedDashEntries -= len(strokeStyle.Dash)
			releaseDashEntries(len(strokeStyle.Dash))
			strokeStyle = saved.stroke
		case "w":
			if err:=requireNumbers(op,nums,1);err!=nil{return nil,err}
			if nums[0]<0{return nil,pathError(op,"line width cannot be negative")}
			strokeStyle.Width=nums[0]
			if !finite(strokeStyle.Width){return nil,pathError(op,"transformed line width is not finite")}
		case "J":
			if err:=requireNumbers(op,nums,1);err!=nil{return nil,err}
			if math.Trunc(nums[0])!=nums[0]||nums[0]<0||nums[0]>2{return nil,pathError(op,"line cap must be 0, 1, or 2")}
			strokeStyle.Cap=int(nums[0])
		case "j":
			if err:=requireNumbers(op,nums,1);err!=nil{return nil,err}
			if math.Trunc(nums[0])!=nums[0]||nums[0]<0||nums[0]>2{return nil,pathError(op,"line join must be 0, 1, or 2")}
			strokeStyle.Join=int(nums[0])
		case "M":
			if err:=requireNumbers(op,nums,1);err!=nil{return nil,err}
			if nums[0]<1{return nil,pathError(op,"miter limit must be at least 1")}
			strokeStyle.MiterLimit=nums[0]
		case "d":
			if len(op.Operands) != 2 || op.Operands[0].Kind != ContentArray || op.Operands[1].Kind != ContentNumber {
				return nil, pathError(op, "dash operator requires an array and phase")
			}
			values := op.Operands[0].Array
			phase := op.Operands[1].Number
			if !finite(phase) || phase < 0 {
				return nil, pathError(op, "dash phase must be finite and non-negative")
			}
			// Check the allocation ceiling before validating or traversing every
			// entry. Oversized attacker-controlled arrays must fail as a resource
			// limit even when their length is also syntactically invalid.
			if len(values) > pathClipTrackerDashEntryBudget-retainedDashEntries {
				return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("dash replacement peak exceeds entry budget %d", pathClipTrackerDashEntryBudget))
			}
			if len(values)%2 != 0 {
				return nil, pathError(op, "dash pattern must contain an even number of entries")
			}
			allZero := len(values) > 0
			for _, value := range values {
				if err := ctx.Err(); err != nil { return nil, err }
				if value.Kind != ContentNumber || !finite(value.Number) || value.Number < 0 {
					return nil, pathError(op, "dash entries must be finite non-negative numbers")
				}
				if value.Number != 0 {
					allZero = false
				}
			}
			if allZero {
				return nil, pathError(op, "dash pattern cannot contain only zeros")
			}
			// The old active pattern remains live while the replacement is
			// allocated. Reserve the full new slice before allocating it.
			if !reserveDashEntries(len(values)) {
				return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("recursive dash replacement exceeds shared entry budget %d", pathClipTrackerDashEntryBudget))
			}
			pattern := make([]float64, len(values))
			for i, value := range values {
				if err := ctx.Err(); err != nil { return nil, err }
				pattern[i] = value.Number
			}
			oldEntries := len(strokeStyle.Dash)
			strokeStyle.Dash = pattern
			strokeStyle.DashPhase = phase
			retainedDashEntries += len(values)
			retainedDashEntries -= oldEntries
			releaseDashEntries(oldEntries)
		case "cm":
			if err:=requireNumbers(op,nums,6);err!=nil{return nil,err}
			next:=ctm.Mul(geometry.Matrix{A:nums[0],B:nums[1],C:nums[2],D:nums[3],E:nums[4],F:nums[5]})
			if !finiteMatrix(next){return nil,pathError(op,"CTM overflow")}
			ctm=next
		case "m":
			if err:=requireNumbers(op,nums,2);err!=nil{return nil,err}
			p:=ctm.Transform(geometry.Point{X:nums[0],Y:nums[1]})
			if !finitePoint(p){return nil,pathError(op,"transformed point is not finite")}
			if err := appendSegments(op, PathSegment{Kind: PathMove, Points: [3]geometry.Point{p}}); err != nil { return nil, err }
			current,subpath=p,p;hasCurrent,hasSubpath=true,true
		case "l":
			if err:=requireNumbers(op,nums,2);err!=nil{return nil,err}
			if !hasCurrent{return nil,pathError(op,"l requires a current point")}
			p:=ctm.Transform(geometry.Point{X:nums[0],Y:nums[1]});if !finitePoint(p){return nil,pathError(op,"transformed point is not finite")}
			if err := appendSegments(op, PathSegment{Kind: PathLine, Points: [3]geometry.Point{p}}); err != nil { return nil, err };current=p
		case "c","v","y":
			count:=6;if op.Name!="c"{count=4}
			if err:=requireNumbers(op,nums,count);err!=nil{return nil,err}
			if !hasCurrent{return nil,pathError(op,op.Name+" requires a current point")}
			var p1,p2,p3 geometry.Point
			switch op.Name {
			case "c":
				p1=ctm.Transform(geometry.Point{X:nums[0],Y:nums[1]});p2=ctm.Transform(geometry.Point{X:nums[2],Y:nums[3]});p3=ctm.Transform(geometry.Point{X:nums[4],Y:nums[5]})
			case "v":
				p1=current;p2=ctm.Transform(geometry.Point{X:nums[0],Y:nums[1]});p3=ctm.Transform(geometry.Point{X:nums[2],Y:nums[3]})
			default:
				p1=ctm.Transform(geometry.Point{X:nums[0],Y:nums[1]});p3=ctm.Transform(geometry.Point{X:nums[2],Y:nums[3]});p2=p3
			}
			if !finitePoint(p1)||!finitePoint(p2)||!finitePoint(p3){return nil,pathError(op,"transformed curve point is not finite")}
			if err := appendSegments(op, PathSegment{Kind: PathCurve, Points: [3]geometry.Point{p1,p2,p3}}); err != nil { return nil, err };current=p3
		case "h":
			if len(nums)!=0{return nil,pathError(op,"h must not have operands")}
			if !hasSubpath{return nil,pathError(op,"h requires an open subpath")}
			if err := appendSegments(op, PathSegment{Kind: PathClose}); err != nil { return nil, err };current=subpath;hasCurrent=true
		case "re":
			if err:=requireNumbers(op,nums,4);err!=nil{return nil,err}
			x,y,w,h:=nums[0],nums[1],nums[2],nums[3]
			p0:=ctm.Transform(geometry.Point{X:x,Y:y});p1:=ctm.Transform(geometry.Point{X:x+w,Y:y});p2:=ctm.Transform(geometry.Point{X:x+w,Y:y+h});p3:=ctm.Transform(geometry.Point{X:x,Y:y+h})
			if !finitePoint(p0)||!finitePoint(p1)||!finitePoint(p2)||!finitePoint(p3){return nil,pathError(op,"transformed rectangle is not finite")}
			if err := appendSegments(op, PathSegment{Kind: PathMove, Points: [3]geometry.Point{p0}}, PathSegment{Kind: PathLine, Points: [3]geometry.Point{p1}}, PathSegment{Kind: PathLine, Points: [3]geometry.Point{p2}}, PathSegment{Kind: PathLine, Points: [3]geometry.Point{p3}}, PathSegment{Kind: PathClose}); err != nil { return nil, err }
			current,subpath=p0,p0;hasCurrent,hasSubpath=true,true
		case "W","W*":
			if len(nums)!=0{return nil,pathError(op,op.Name+" must not have operands")}
			pendingClip=true;pendingEvenOdd=op.Name=="W*"
		case "S","s","f","F","f*","B","B*","b","b*","n":
			if len(nums)!=0{return nil,pathError(op,op.Name+" must not have operands")}
			if op.Name=="s"||op.Name=="b"||op.Name=="b*"{if !hasSubpath{return nil,pathError(op,"close-paint operator requires a subpath")};if err := appendSegments(op, PathSegment{Kind: PathClose}); err != nil { return nil, err };current=subpath}
			stroke:=op.Name=="S"||op.Name=="s"||op.Name=="B"||op.Name=="B*"||op.Name=="b"||op.Name=="b*"
			fill:=op.Name=="f"||op.Name=="F"||op.Name=="f*"||op.Name=="B"||op.Name=="B*"||op.Name=="b"||op.Name=="b*"
			evenOdd:=op.Name=="f*"||op.Name=="B*"||op.Name=="b*"
			// A clip path takes effect at the end of the path. For trace
			// consumers, include the first clip in its own baseline snapshot;
			// later clip paths are recorded against the previously active
			// intersection and only then extend it.
			// Read the active descriptor slice directly. cloneClipRegions below
			// creates the one independently owned Paint snapshot; a shallow
			// intermediate copy would duplicate the descriptor array without
			// extending its lifetime or providing isolation.
			clipsForPaint := activeClips
			var firstClip PathClipRegion
			if pendingClip && len(clipsForPaint) == 0 {
				firstClip = PathClipRegion{Segments: segments, EvenOdd: pendingEvenOdd}
				clipsForPaint = []PathClipRegion{firstClip}
			}
			// Bound all retained paint snapshots before allocating their deep copies.
			clipSegments, fits := pathClipRegionSegmentCount(clipsForPaint)
			if !fits || clipSegments > pathClipTrackerGeometryBudget-paintClipSegments {
				return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("paint clip snapshots exceed geometry budget %d", pathClipTrackerGeometryBudget))
			}
			paintClipSegments += clipSegments
			paintGeometry := clipSegments + len(segments)
			if pendingClip {
				paintGeometry += len(segments) // active clipping state retains its own copy.
			}
			if len(segments) > pathClipTrackerGeometryBudget-retainedGeometrySegments ||
				paintGeometry > pathClipTrackerGeometryBudget-retainedGeometrySegments-len(segments) {
				return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("retained path geometry exceeds budget %d", pathClipTrackerGeometryBudget))
			}
			retainedGeometrySegments += paintGeometry
			if len(segments) > 0 || pendingClip {
				if len(clipsForPaint) > pathClipTrackerDescriptorBudget-retainedClipDescriptors {
					return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("retained paint clip descriptors exceed budget %d at byte %d", pathClipTrackerDescriptorBudget, op.Offset))
				}
				retainedClipDescriptors += len(clipsForPaint)
				if !reserveDescriptors(len(clipsForPaint)) {
					return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("recursive retained paint clip descriptors exceed shared budget %d at byte %d", pathClipTrackerDescriptorBudget, op.Offset))
				}
				paintDescriptorCharged += len(clipsForPaint)
				if !reserve(clipSegments + len(segments)) {
					return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("recursive retained paint geometry exceeds shared budget %d at byte %d", pathClipTrackerGeometryBudget, op.Offset))
				}
				paintCharged += clipSegments + len(segments)
				if pendingClip && !reserve(len(segments)) {
					return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("recursive active clip geometry exceeds shared budget %d at byte %d", pathClipTrackerGeometryBudget, op.Offset))
				}
				clonedClips, cloneErr := cloneClipRegionsContext(ctx, clipsForPaint)
				if cloneErr != nil {
					return nil, cloneErr
				}
				clipsForPaint = clonedClips
				paintSegments, cloneErr := clonePathSegmentsContext(ctx, segments)
				if cloneErr != nil {
					return nil, cloneErr
				}
				if len(strokeStyle.Dash) > pathClipTrackerDashEntryBudget-retainedDashEntries {
					return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("retained paint dash state exceeds entry budget %d", pathClipTrackerDashEntryBudget))
				}
				if !reserveDashEntries(len(strokeStyle.Dash)) {
					return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("recursive retained paint dash state exceeds shared entry budget %d", pathClipTrackerDashEntryBudget))
				}
				retainedDashEntries += len(strokeStyle.Dash)
				paintDashCharged += len(strokeStyle.Dash)
				paintStrokeStyle, cloneErr := cloneStrokeStyleContext(ctx, strokeStyle)
				if cloneErr != nil {
					return nil, cloneErr
				}
				scale:=matrixMaxScale(ctm)
				paintStrokeStyle.Width*=scale
				paintStrokeStyle.DashPhase*=scale
				for i := range paintStrokeStyle.Dash {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					paintStrokeStyle.Dash[i] *= scale
				}
				if !finite(paintStrokeStyle.Width) || !finite(paintStrokeStyle.DashPhase) {
					return nil, pathError(op, "transformed stroke state is not finite")
				}
				for _, value := range paintStrokeStyle.Dash {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					if !finite(value) {
						return nil, pathError(op, "transformed dash value is not finite")
					}
				}
				paints=append(paints,PathPaint{
					Segments:paintSegments,Stroke:stroke,Fill:fill,
					EvenOdd:evenOdd,Clip:pendingClip,ClipEvenOdd:pendingEvenOdd,
					ActiveClips:clipsForPaint,StrokeStyle:paintStrokeStyle,
					Operator:op.Name,Offset:op.Offset,
				})
			}
			if pendingClip {
				// Charge the replacement descriptor array while the previous
				// active array is still live, then retire the previous array.
				newDescriptorCount := len(activeClips) + 1
				if newDescriptorCount > pathClipTrackerDescriptorBudget-retainedClipDescriptors {
					return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("active clip descriptors exceed budget %d at byte %d", pathClipTrackerDescriptorBudget, op.Offset))
				}
				if !reserveDescriptors(newDescriptorCount) {
					return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("recursive active clip descriptors exceed shared budget %d at byte %d", pathClipTrackerDescriptorBudget, op.Offset))
				}
				activeClipSegments, cloneErr := clonePathSegmentsContext(ctx, segments)
				if cloneErr != nil {
					return nil, cloneErr
				}
				nextClips := make([]PathClipRegion, newDescriptorCount)
				copy(nextClips, activeClips)
				nextClips[len(activeClips)] = PathClipRegion{Segments: activeClipSegments, EvenOdd: pendingEvenOdd}
				retainedClipDescriptors += newDescriptorCount
				retainedClipDescriptors -= activeClipDescriptors
				releaseDescriptors(activeClipDescriptors)
				activeClipDescriptors = newDescriptorCount
				activeClips = nextClips
			}
			if len(segments) > 0 && ledger != nil {
				// The local peak preflight accounts for the in-progress path
				// separately via len(segments), while retainedGeometrySegments
				// tracks only independently retained snapshots and active clips.
				// Retire only the temporary shared-ledger path reservation here.
				if len(segments) > ledgerCharged {
					return nil, wrapError(ErrResourceLimit, "path", "TracePagePaths", fmt.Errorf("painted path geometry exceeds shared accounting at byte %d", op.Offset))
				}
				ledger.release(len(segments))
				ledgerCharged -= len(segments)
			}
			segments=segments[:0];hasCurrent,hasSubpath=false,false;pendingClip,pendingEvenOdd=false,false
		}
	}
	if err := ctx.Err(); err != nil { return nil, err }
	if len(stack)!=0{return nil,wrapError(ErrMalformedPDF,"path","TracePagePaths",fmt.Errorf("content ends with %d unbalanced graphics-state saves",len(stack)))}
	if len(segments)!=0||pendingClip{return nil,wrapError(ErrMalformedPDF,"path","TracePagePaths",fmt.Errorf("content ends with an unpainted path"))}
	completed = true
	return paints,nil
}

// pathPaintGeometryDescriptorCount counts independently owned clip descriptors
// retained by returned PathPaint records, saturating on integer overflow.
func pathPaintGeometryDescriptorCount(paints []PathPaint) int {
	count := 0
	for i := range paints {
		count = saturatingSegmentCountAdd(count, len(paints[i].ActiveClips))
	}
	return count
}

// pathPaintGeometrySegmentCount counts geometry independently owned by the
// returned PathPaint records, saturating on integer overflow.
func pathPaintGeometrySegmentCount(paints []PathPaint) int {
	count := 0
	for i := range paints {
		count = saturatingSegmentCountAdd(count, len(paints[i].Segments))
		clips, fits := pathClipRegionSegmentCount(paints[i].ActiveClips)
		if !fits {
			return int(^uint(0) >> 1)
		}
		count = saturatingSegmentCountAdd(count, clips)
	}
	return count
}

// pathPaintDashEntryCount counts independently owned dash values retained by
// returned PathPaint stroke styles, saturating on integer overflow.
func pathPaintDashEntryCount(paints []PathPaint) int {
	count := 0
	for i := range paints {
		count = saturatingSegmentCountAdd(count, len(paints[i].StrokeStyle.Dash))
	}
	return count
}

func pathError(op ContentOperation,message string) error {
	return wrapError(ErrMalformedPDF,"path","TracePagePaths",fmt.Errorf("%s at byte %d",message,op.Offset))
}
func finitePoint(p geometry.Point)bool{return finite(p.X)&&finite(p.Y)}

func matrixMaxScale(m geometry.Matrix) float64 {
	a:=m.A*m.A+m.B*m.B
	b:=m.C*m.C+m.D*m.D
	c:=m.A*m.C+m.B*m.D
	trace:=a+b
	discriminant:=math.Sqrt(math.Max(0,(a-b)*(a-b)+4*c*c))
	return math.Sqrt(math.Max(0,(trace+discriminant)/2))
}
