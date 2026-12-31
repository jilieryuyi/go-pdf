package pdf

import (
	"context"
	"errors"
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func pathOp(name string, values ...ContentValue) ContentOperation { return ContentOperation{Name:name,Operands:values} }
func pathNum(n float64) ContentValue { return ContentValue{Kind:ContentNumber,Number:n} }

func pathDashOp(values ...float64) ContentOperation {
	entries := make([]ContentValue, len(values))
	for i, value := range values {
		entries[i] = pathNum(value)
	}
	return ContentOperation{Name: "d", Operands: []ContentValue{
		{Kind: ContentArray, Array: entries},
		pathNum(0),
	}}
}

func TestTracePathOperationsChargesReturnedPaintGeometryToSharedLedger(t *testing.T) {
	operations := []ContentOperation{
		pathOp("m", pathNum(0), pathNum(0)),
		pathOp("l", pathNum(1), pathNum(0)),
		pathOp("l", pathNum(1), pathNum(1)),
		pathOp("f"),
	}
	const pathSegments = 3
	// During painting, the interpreter's in-progress path and the returned
	// PathPaint deep copy coexist. The shared ledger must admit that peak.
	const childPeakSegments = 2 * pathSegments

	t.Run("exact aggregate peak limit", func(t *testing.T) {
		ledger := &pathClipGeometryLedger{}
		parentSegments := pathClipTrackerGeometryBudget - childPeakSegments
		if !ledger.reserve(parentSegments) {
			t.Fatal("failed to reserve parent traversal geometry")
		}
		paints, err := tracePathOperationsWithStateAndLedger(operations, 8, geometry.Identity(), nil, ledger)
		if err != nil {
			t.Fatalf("child path at exact aggregate limit: %v", err)
		}
		if got := pathPaintGeometrySegmentCount(paints); got != pathSegments {
			t.Fatalf("returned PathPaint geometry = %d, want %d", got, pathSegments)
		}
		if want := parentSegments + pathSegments; ledger.used != want {
			t.Fatalf("retained aggregate charge = %d, want parent + returned paint geometry %d", ledger.used, want)
		}
		ledger.release(pathPaintGeometrySegmentCount(paints))
		ledger.release(parentSegments)
		if ledger.used != 0 {
			t.Fatalf("aggregate charge after releasing child and parent = %d, want 0", ledger.used)
		}
	})

	t.Run("sibling reuse after release", func(t *testing.T) {
		ledger := &pathClipGeometryLedger{}
		for sibling := 0; sibling < 2; sibling++ {
			paints, err := tracePathOperationsWithStateAndLedger(operations, 8, geometry.Identity(), nil, ledger)
			if err != nil {
				t.Fatalf("sibling %d trace: %v", sibling, err)
			}
			if ledger.used != pathSegments {
				t.Fatalf("sibling %d aggregate charge = %d, want %d", sibling, ledger.used, pathSegments)
			}
			ledger.release(pathPaintGeometrySegmentCount(paints))
			if ledger.used != 0 {
				t.Fatalf("sibling %d release left aggregate charge %d", sibling, ledger.used)
			}
		}
	})

	t.Run("malformed later path rolls back prior paints", func(t *testing.T) {
		ledger := &pathClipGeometryLedger{}
		malformed := append(append([]ContentOperation(nil), operations...), pathOp("l", pathNum(2), pathNum(2)))
		if _, err := tracePathOperationsWithStateAndLedger(malformed, 8, geometry.Identity(), nil, ledger); err == nil {
			t.Fatal("expected malformed trailing path error")
		}
		if ledger.used != 0 {
			t.Fatalf("failed trace leaked aggregate charge %d, want 0", ledger.used)
		}
	})

	t.Run("one over aggregate peak limit", func(t *testing.T) {
		ledger := &pathClipGeometryLedger{}
		parentSegments := pathClipTrackerGeometryBudget - childPeakSegments + 1
		if !ledger.reserve(parentSegments) {
			t.Fatal("failed to reserve parent traversal geometry")
		}
		if _, err := tracePathOperationsWithStateAndLedger(operations, 8, geometry.Identity(), nil, ledger); !IsCode(err, ErrResourceLimit) {
			t.Fatalf("child path one segment over aggregate limit error = %v, want ErrResourceLimit", err)
		}
		if ledger.used != parentSegments {
			t.Fatalf("failed child trace changed parent charge to %d, want %d", ledger.used, parentSegments)
		}
		ledger.release(parentSegments)
		if ledger.used != 0 {
			t.Fatalf("aggregate charge after failed child cleanup = %d, want 0", ledger.used)
		}
	})
}

func TestTracePathOperationsChargesActiveClipSnapshotsToSharedLedger(t *testing.T) {
	operations := []ContentOperation{
		pathOp("re", pathNum(0), pathNum(0), pathNum(10), pathNum(10)),
		pathOp("W"),
		pathOp("n"),
		pathOp("m", pathNum(1), pathNum(1)),
		pathOp("l", pathNum(2), pathNum(2)),
		pathOp("f"),
	}
	ledger := &pathClipGeometryLedger{}
	paints, err := tracePathOperationsWithStateAndLedger(operations, 8, geometry.Identity(), nil, ledger)
	if err != nil {
		t.Fatal(err)
	}
	want := pathPaintGeometrySegmentCount(paints)
	if want <= 0 {
		t.Fatalf("expected retained path and clip geometry, got %d", want)
	}
	if ledger.used != want {
		t.Fatalf("shared charge = %d, want returned PathPaint path and clip copies %d", ledger.used, want)
	}
	ledger.release(want)
	if ledger.used != 0 {
		t.Fatalf("shared charge after releasing PathPaint records = %d, want 0", ledger.used)
	}
}

func TestTracePathOperationsChargesClipDescriptorsToSharedLedger(t *testing.T) {
	operations := []ContentOperation{
		pathOp("re", pathNum(0), pathNum(0), pathNum(10), pathNum(10)),
		pathOp("W"),
		pathOp("n"),
		pathOp("re", pathNum(1), pathNum(1), pathNum(2), pathNum(2)),
		pathOp("f"),
	}
	ledger := &pathClipGeometryLedger{}
	paints, err := tracePathOperationsWithStateAndLedger(operations, 8, geometry.Identity(), nil, ledger)
	if err != nil {
		t.Fatal(err)
	}
	want := pathPaintGeometryDescriptorCount(paints)
	if want != 2 {
		t.Fatalf("retained paint descriptors = %d, want 2", want)
	}
	if ledger.usedDescriptors != want {
		t.Fatalf("shared descriptor charge = %d, want returned PathPaint descriptors %d", ledger.usedDescriptors, want)
	}
	ledger.releaseResources(pathPaintGeometrySegmentCount(paints), want)
	if ledger.usedDescriptors != 0 {
		t.Fatalf("descriptor charge after releasing PathPaint records = %d, want 0", ledger.usedDescriptors)
	}
}

func TestTracePathOperationsDescriptorReservationRollsBackOnFailure(t *testing.T) {
	ledger := &pathClipGeometryLedger{}
	parentDescriptors := pathClipTrackerDescriptorBudget - 1
	if !ledger.reserveResources(0, parentDescriptors) {
		t.Fatal("failed to reserve parent descriptors")
	}
	initial := []PathClipRegion{{}}
	if _, err := tracePathOperationsWithStateAndLedger([]ContentOperation{pathOp("q")}, 8, geometry.Identity(), initial, ledger); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("q snapshot over shared descriptor budget error = %v, want ErrResourceLimit", err)
	}
	if ledger.usedDescriptors != parentDescriptors {
		t.Fatalf("failed trace changed parent descriptor charge to %d, want %d", ledger.usedDescriptors, parentDescriptors)
	}
	ledger.releaseResources(0, parentDescriptors)
	if ledger.usedDescriptors != 0 {
		t.Fatalf("parent descriptor charge after cleanup = %d, want 0", ledger.usedDescriptors)
	}
}

func TestTracePathOperationsBoundsEmptyClipDescriptors(t *testing.T) {
	ops := make([]ContentOperation, 0, 800)
	for i := 0; i < 400; i++ {
		ops = append(ops, pathOp("W"), pathOp("n"))
	}
	_, err := tracePathOperations(ops, 8)
	if err == nil {
		t.Fatal("expected empty clip descriptor growth to exceed its independent budget")
	}
	if !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("error = %v, want ErrResourceLimit", err)
	}
}

func TestTracePathOperationsPaintClipSnapshotsOwnIndependentDescriptors(t *testing.T) {
	ops := []ContentOperation{
		pathOp("re", pathNum(0), pathNum(0), pathNum(10), pathNum(10)),
		pathOp("W"),
		pathOp("n"),
		pathOp("re", pathNum(1), pathNum(1), pathNum(2), pathNum(2)),
		pathOp("f"),
		pathOp("re", pathNum(3), pathNum(3), pathNum(2), pathNum(2)),
		pathOp("f"),
	}
	paints, err := tracePathOperations(ops, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(paints) != 3 {
		t.Fatalf("paint count = %d, want 3", len(paints))
	}
	first, second := paints[1].ActiveClips, paints[2].ActiveClips
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("clip snapshot lengths = %d and %d, want 1 each", len(first), len(second))
	}
	if &first[0] == &second[0] {
		t.Fatal("distinct paints share the same clip descriptor array")
	}
	if len(first[0].Segments) != 5 || len(second[0].Segments) != 5 {
		t.Fatalf("clip segment lengths = %d and %d, want 5 each", len(first[0].Segments), len(second[0].Segments))
	}
	if &first[0].Segments[0] == &second[0].Segments[0] {
		t.Fatal("distinct paints share the same clip segment buffer")
	}
	first[0].EvenOdd = true
	first[0].Segments[0].Points[0].X = 99
	if second[0].EvenOdd || second[0].Segments[0].Points[0].X == 99 {
		t.Fatal("mutating one paint snapshot changed another paint snapshot")
	}
}

func TestTracePathOperationsBuildsAndPaintsCurves(t *testing.T) {
	ops:=[]ContentOperation{pathOp("m",pathNum(1),pathNum(2)),pathOp("c",pathNum(3),pathNum(4),pathNum(5),pathNum(6),pathNum(7),pathNum(8)),pathOp("v",pathNum(9),pathNum(10),pathNum(11),pathNum(12)),pathOp("y",pathNum(13),pathNum(14),pathNum(15),pathNum(16)),pathOp("S")}
	got,err:=tracePathOperations(ops,0);if err!=nil{t.Fatal(err)}
	if len(got)!=1||!got[0].Stroke||got[0].Fill||len(got[0].Segments)!=4{t.Fatalf("unexpected path result: %#v",got)}
	curve:=got[0].Segments[2]
	if curve.Points[0]!=(geometry.Point{X:7,Y:8})||curve.Points[2]!=(geometry.Point{X:11,Y:12}){t.Fatalf("v curve points: %#v",curve)}
	last:=got[0].Segments[3]
	if last.Points[1]!=(geometry.Point{X:15,Y:16})||last.Points[2]!=(geometry.Point{X:15,Y:16}){t.Fatalf("y curve points: %#v",last)}
}

func TestTracePathOperationsRectangleFillAndClip(t *testing.T) {
	ops:=[]ContentOperation{pathOp("re",pathNum(2),pathNum(3),pathNum(10),pathNum(20)),pathOp("W*"),pathOp("B*")}
	got,err:=tracePathOperations(ops,0);if err!=nil{t.Fatal(err)}
	if len(got)!=1{t.Fatalf("paint count = %d",len(got))}
	p:=got[0]
	if !p.Stroke||!p.Fill||!p.EvenOdd||!p.Clip||!p.ClipEvenOdd{t.Fatalf("paint flags: %#v",p)}
	if len(p.Segments)!=5||p.Segments[0].Points[0]!=(geometry.Point{X:2,Y:3})||p.Segments[2].Points[0]!=(geometry.Point{X:12,Y:23}){t.Fatalf("rectangle segments: %#v",p.Segments)}
}

func TestTracePathOperationsAppliesCTMAtConstructionTime(t *testing.T) {
	ops:=[]ContentOperation{pathOp("cm",pathNum(2),pathNum(0),pathNum(0),pathNum(3),pathNum(5),pathNum(7)),pathOp("m",pathNum(1),pathNum(2)),pathOp("l",pathNum(3),pathNum(4)),pathOp("f")}
	got,err:=tracePathOperations(ops,0);if err!=nil{t.Fatal(err)}
	if got[0].Segments[0].Points[0]!=(geometry.Point{X:7,Y:13})||got[0].Segments[1].Points[0]!=(geometry.Point{X:11,Y:19}){t.Fatalf("transformed path: %#v",got[0].Segments)}
}

func TestTracePathOperationsRejectsMalformedAndUnboundedInput(t *testing.T) {
	tests:=[]struct{name string;ops []ContentOperation;depth int}{
		{"line without current point",[]ContentOperation{pathOp("l",pathNum(1),pathNum(2))},0},
		{"wrong cubic arity",[]ContentOperation{pathOp("m",pathNum(0),pathNum(0)),pathOp("c",pathNum(1))},0},
		{"stack underflow",[]ContentOperation{pathOp("Q")},0},
		{"stack budget",[]ContentOperation{pathOp("q"),pathOp("q")},1},
		{"unpainted path",[]ContentOperation{pathOp("m",pathNum(0),pathNum(0))},0},
		{"unbalanced save",[]ContentOperation{pathOp("q")},0},
	}
	for _,tt:=range tests{t.Run(tt.name,func(t *testing.T){if _,err:=tracePathOperations(tt.ops,tt.depth);err==nil{t.Fatal("expected error")}})}
}

func TestTracePathOperationsCloseAndNonzeroFill(t *testing.T) {
	ops:=[]ContentOperation{pathOp("m",pathNum(0),pathNum(0)),pathOp("l",pathNum(5),pathNum(0)),pathOp("h"),pathOp("f")}
	got,err:=tracePathOperations(ops,0);if err!=nil{t.Fatal(err)}
	if len(got)!=1||!got[0].Fill||got[0].EvenOdd||got[0].Segments[2].Kind!=PathClose{t.Fatalf("unexpected closed fill: %#v",got)}
}

func TestTracePathOperationsClipStateFollowsGraphicsSaveRestore(t *testing.T) {
	ops:=[]ContentOperation{pathOp("re",pathNum(0),pathNum(0),pathNum(100),pathNum(100)),pathOp("W"),pathOp("n"),pathOp("q"),pathOp("re",pathNum(10),pathNum(10),pathNum(20),pathNum(20)),pathOp("W*"),pathOp("n"),pathOp("re",pathNum(12),pathNum(12),pathNum(2),pathNum(2)),pathOp("f"),pathOp("Q"),pathOp("re",pathNum(40),pathNum(40),pathNum(2),pathNum(2)),pathOp("f")}
	got,err:=tracePathOperations(ops,0);if err!=nil{t.Fatal(err)}
	if len(got)!=4{t.Fatalf("paint count=%d, want 4",len(got))}
	if len(got[0].ActiveClips)!=1 { t.Fatalf("outer clip missing from initial clip trace: got %d active clips", len(got[0].ActiveClips)) }
	if len(got[1].ActiveClips)!=1 { t.Fatalf("outer clip missing from nested clip trace: got %d active clips", len(got[1].ActiveClips)) }
	if len(got[2].ActiveClips)!=2{t.Fatalf("nested clip depth=%d, want 2",len(got[2].ActiveClips))}
	if len(got[3].ActiveClips)!=1{t.Fatalf("Q did not restore outer clip: %d",len(got[3].ActiveClips))}
	if !got[2].ActiveClips[1].EvenOdd{t.Fatal("W* even-odd rule was not retained")}
}

func TestTracePathOperationsStrokeStateAndSaveRestore(t *testing.T) {
	ops:=[]ContentOperation{
		pathOp("w",pathNum(4)),pathOp("J",pathNum(1)),pathOp("j",pathNum(2)),pathOp("M",pathNum(5)),
		{Name:"d",Operands:[]ContentValue{{Kind:ContentArray,Array:[]ContentValue{pathNum(2),pathNum(3)}},pathNum(1)}},
		pathOp("q"),pathOp("w",pathNum(8)),pathOp("J",pathNum(2)),
		pathOp("m",pathNum(0),pathNum(0)),pathOp("l",pathNum(10),pathNum(0)),pathOp("S"),
		pathOp("Q"),pathOp("m",pathNum(0),pathNum(1)),pathOp("l",pathNum(10),pathNum(1)),pathOp("S"),
	}
	got,err:=tracePathOperations(ops,0);if err!=nil{t.Fatal(err)}
	if len(got)!=2{t.Fatalf("paint count=%d",len(got))}
	if got[0].StrokeStyle.Width!=8||got[0].StrokeStyle.Cap!=2{t.Fatalf("inner style=%#v",got[0].StrokeStyle)}
	if got[1].StrokeStyle.Width!=4||got[1].StrokeStyle.Cap!=1||got[1].StrokeStyle.Join!=2||got[1].StrokeStyle.MiterLimit!=5{t.Fatalf("restored style=%#v",got[1].StrokeStyle)}
	if len(got[1].StrokeStyle.Dash)!=2||got[1].StrokeStyle.Dash[0]!=2||got[1].StrokeStyle.DashPhase!=1{t.Fatalf("restored dash=%#v",got[1].StrokeStyle)}
}

func TestTracePathOperationsRejectsInvalidStrokeState(t *testing.T) {
	tests:=[][]ContentOperation{
		{pathOp("w",pathNum(-1))},{pathOp("J",pathNum(3))},{pathOp("j",pathNum(1.5))},{pathOp("M",pathNum(0.9))},
		{{Name:"d",Operands:[]ContentValue{{Kind:ContentArray,Array:[]ContentValue{pathNum(1)}},pathNum(0)}}},
		{{Name:"d",Operands:[]ContentValue{{Kind:ContentArray,Array:[]ContentValue{pathNum(0),pathNum(0)}},pathNum(0)}}},
	}
	for i,ops:=range tests{if _,err:=tracePathOperations(ops,0);err==nil{t.Fatalf("case %d: expected invalid stroke state error",i)}}
}

func TestTracePathOperationsScalesStrokeWidthByCTM(t *testing.T) {
	ops:=[]ContentOperation{pathOp("cm",pathNum(2),pathNum(0),pathNum(0),pathNum(3),pathNum(0),pathNum(0)),pathOp("w",pathNum(2)),pathOp("m",pathNum(0),pathNum(0)),pathOp("l",pathNum(1),pathNum(1)),pathOp("S")}
	got,err:=tracePathOperations(ops,0);if err!=nil{t.Fatal(err)}
	if got[0].StrokeStyle.Width!=6{t.Fatalf("page-space line width=%g, want 6",got[0].StrokeStyle.Width)}
}

func TestTracePathOperationsReleasesNestedDiscardedClipGeometryOnQ(t *testing.T) {
	makeClipPath := func(segmentCount int) []ContentOperation {
		operations := make([]ContentOperation, 0, segmentCount+2)
		operations = append(operations, pathOp("m", pathNum(0), pathNum(0)))
		for i := 1; i < segmentCount; i++ {
			operations = append(operations, pathOp("l", pathNum(float64(i)), pathNum(1)))
		}
		return append(operations, pathOp("W"), pathOp("n"))
	}

	// The inner Q discards B before C is added; the outer Q then discards A
	// and C. Returned paint snapshots remain live. The final 13,000-segment
	// clip reaches a 64,000-segment peak only when both restores release the
	// active-state geometry at their respective nesting levels.
	operations := []ContentOperation{pathOp("q")}
	operations = append(operations, makeClipPath(3000)...)
	operations = append(operations, pathOp("q"))
	operations = append(operations, makeClipPath(3000)...)
	operations = append(operations, pathOp("Q"))
	operations = append(operations, makeClipPath(3000)...)
	operations = append(operations, pathOp("Q"))
	operations = append(operations, makeClipPath(11500)...)

	for _, tc := range []struct {
		name   string
		ledger *pathClipGeometryLedger
	}{
		{name: "standalone peak budget"},
		{name: "shared traversal ledger", ledger: &pathClipGeometryLedger{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paints, err := tracePathOperationsWithStateAndLedger(operations, 8, geometry.Identity(), nil, tc.ledger)
			if err != nil {
				t.Fatalf("trace after nested Q releases discarded clip geometry: %v", err)
			}
			if len(paints) != 4 {
				t.Fatalf("paint count = %d, want 4", len(paints))
			}
			want := pathPaintGeometrySegmentCount(paints)
			if want != 41000 {
				t.Fatalf("returned PathPaint geometry = %d, want 41000", want)
			}
			if tc.ledger != nil {
				if tc.ledger.used != want {
					t.Fatalf("retained shared geometry charge = %d, want returned PathPaint geometry %d", tc.ledger.used, want)
				}
				tc.ledger.release(want)
				if tc.ledger.used != 0 {
					t.Fatalf("shared geometry charge after releasing returned paints = %d, want 0", tc.ledger.used)
				}
			}
		})
	}
}

func TestTracePathOperationsReleasesDiscardedClipGeometryOnQ(t *testing.T) {
	makeClipPath := func(segmentCount int) []ContentOperation {
		operations := make([]ContentOperation, 0, segmentCount+2)
		operations = append(operations, pathOp("m", pathNum(0), pathNum(0)))
		for i := 1; i < segmentCount; i++ {
			operations = append(operations, pathOp("l", pathNum(float64(i)), pathNum(1)))
		}
		return append(operations, pathOp("W"), pathOp("n"))
	}

	// The first clip's active-state copy is discarded by Q. The returned
	// PathPaint remains live, but the discarded active copy must be reusable
	// while tracing the larger second clip. Peak live geometry, including the in-progress path and all three retained copies, is 64,000.
	operations := []ContentOperation{pathOp("q")}
	operations = append(operations, makeClipPath(3000)...)
	operations = append(operations, pathOp("Q"))
	operations = append(operations, makeClipPath(14500)...)

	for _, tc := range []struct {
		name string
		ledger *pathClipGeometryLedger
	}{
		{name: "standalone peak budget"},
		{name: "shared traversal ledger", ledger: &pathClipGeometryLedger{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paints, err := tracePathOperationsWithStateAndLedger(operations, 8, geometry.Identity(), nil, tc.ledger)
			if err != nil {
				t.Fatalf("trace after Q releases discarded clip geometry: %v", err)
			}
			if len(paints) != 2 {
				t.Fatalf("paint count = %d, want 2", len(paints))
			}
			want := pathPaintGeometrySegmentCount(paints)
			if want != 35000 {
				t.Fatalf("returned PathPaint geometry = %d, want 35000", want)
			}
			if tc.ledger != nil {
				if tc.ledger.used != want {
					t.Fatalf("retained shared geometry charge = %d, want returned PathPaint geometry %d", tc.ledger.used, want)
				}
				tc.ledger.release(want)
				if tc.ledger.used != 0 {
					t.Fatalf("shared geometry charge after releasing returned paints = %d, want 0", tc.ledger.used)
				}
			}
		})
	}
}


func TestTracePathOperationsChargesDashSnapshotsToSharedLedger(t *testing.T) {
	operations := []ContentOperation{
		pathDashOp(2, 3),
		pathOp("m", pathNum(0), pathNum(0)),
		pathOp("l", pathNum(10), pathNum(0)),
		pathOp("S"),
	}

	t.Run("exact aggregate peak and retained paint ownership", func(t *testing.T) {
		ledger := &pathClipGeometryLedger{}
		parentEntries := pathClipTrackerDashEntryBudget - 4
		if !ledger.reserveDashEntries(parentEntries) {
			t.Fatal("failed to reserve parent dash entries")
		}
		paints, err := tracePathOperationsWithStateAndLedger(operations, 8, geometry.Identity(), nil, ledger)
		if err != nil {
			t.Fatalf("trace at exact shared dash peak: %v", err)
		}
		if got := pathPaintDashEntryCount(paints); got != 2 {
			t.Fatalf("returned paint dash entries = %d, want 2", got)
		}
		if want := parentEntries + 2; ledger.usedDashEntries != want {
			t.Fatalf("retained shared dash charge = %d, want parent + paint copy %d", ledger.usedDashEntries, want)
		}
		ledger.releaseDashEntries(pathPaintDashEntryCount(paints))
		ledger.releaseDashEntries(parentEntries)
		if ledger.usedDashEntries != 0 {
			t.Fatalf("shared dash charge after release = %d, want 0", ledger.usedDashEntries)
		}
	})

	t.Run("malformed later operator rolls back geometry descriptors and dash", func(t *testing.T) {
		ledger := &pathClipGeometryLedger{}
		const parentSegments, parentDescriptors, parentDashEntries = 3, 2, 5
		if !ledger.reserveResources(parentSegments, parentDescriptors) {
			t.Fatal("failed to reserve parent geometry and descriptors")
		}
		if !ledger.reserveDashEntries(parentDashEntries) {
			t.Fatal("failed to reserve parent dash entries")
		}
		malformed := []ContentOperation{
			pathDashOp(2, 3),
			pathOp("re", pathNum(0), pathNum(0), pathNum(10), pathNum(10)),
			pathOp("W"),
			pathOp("n"),
			pathOp("m", pathNum(1), pathNum(1)),
			pathOp("l", pathNum(2), pathNum(2)),
			pathOp("S"),
			pathOp("l", pathNum(3), pathNum(3)),
		}
		if _, err := tracePathOperationsWithStateAndLedger(malformed, 8, geometry.Identity(), nil, ledger); err == nil {
			t.Fatal("expected malformed trailing operator error")
		}
		if ledger.used != parentSegments || ledger.usedDescriptors != parentDescriptors || ledger.usedDashEntries != parentDashEntries {
			t.Fatalf("failed child changed parent resource charges: geometry=%d descriptors=%d dash=%d, want %d/%d/%d",
				ledger.used, ledger.usedDescriptors, ledger.usedDashEntries, parentSegments, parentDescriptors, parentDashEntries)
		}
		ledger.releaseResources(parentSegments, parentDescriptors)
		ledger.releaseDashEntries(parentDashEntries)
	})

	t.Run("one over rolls back child but preserves parent", func(t *testing.T) {
		ledger := &pathClipGeometryLedger{}
		parentEntries := pathClipTrackerDashEntryBudget - 3
		if !ledger.reserveDashEntries(parentEntries) {
			t.Fatal("failed to reserve parent dash entries")
		}
		if _, err := tracePathOperationsWithStateAndLedger(operations, 8, geometry.Identity(), nil, ledger); !IsCode(err, ErrResourceLimit) {
			t.Fatalf("one-over shared dash peak error = %v, want ErrResourceLimit", err)
		}
		if ledger.usedDashEntries != parentEntries {
			t.Fatalf("failed child changed parent dash charge to %d, want %d", ledger.usedDashEntries, parentEntries)
		}
		ledger.releaseDashEntries(parentEntries)
		if ledger.usedDashEntries != 0 {
			t.Fatalf("parent dash charge after cleanup = %d, want 0", ledger.usedDashEntries)
		}
	})
}

func TestTracePathOperationsChargesDashSaveRestoreAndReplacementPeak(t *testing.T) {
	operations := []ContentOperation{
		pathDashOp(1, 1),
		pathOp("q"),
		pathDashOp(2, 2),
		pathOp("m", pathNum(0), pathNum(0)),
		pathOp("l", pathNum(1), pathNum(0)),
		pathOp("S"),
		pathOp("Q"),
		pathOp("m", pathNum(0), pathNum(1)),
		pathOp("l", pathNum(1), pathNum(1)),
		pathOp("S"),
	}

	ledger := &pathClipGeometryLedger{}
	parentEntries := pathClipTrackerDashEntryBudget - 6
	if !ledger.reserveDashEntries(parentEntries) {
		t.Fatal("failed to reserve parent dash entries")
	}
	paints, err := tracePathOperationsWithStateAndLedger(operations, 8, geometry.Identity(), nil, ledger)
	if err != nil {
		t.Fatalf("trace q/Q dash ownership at exact peak: %v", err)
	}
	if len(paints) != 2 {
		t.Fatalf("paint count = %d, want 2", len(paints))
	}
	if got := pathPaintDashEntryCount(paints); got != 4 {
		t.Fatalf("returned paint dash entries = %d, want 4", got)
	}
	if want := parentEntries + 4; ledger.usedDashEntries != want {
		t.Fatalf("retained dash charge = %d, want parent + two paint copies %d", ledger.usedDashEntries, want)
	}
	ledger.releaseDashEntries(pathPaintDashEntryCount(paints))
	ledger.releaseDashEntries(parentEntries)
	if ledger.usedDashEntries != 0 {
		t.Fatalf("dash charge after cleanup = %d, want 0", ledger.usedDashEntries)
	}
}

func TestTracePathOperationsReservesDashReplacementBeforeRetiringOldState(t *testing.T) {
	operations := []ContentOperation{
		pathDashOp(1, 1),
		pathDashOp(2, 2),
		pathOp("m", pathNum(0), pathNum(0)),
		pathOp("l", pathNum(1), pathNum(0)),
		pathOp("S"),
	}
	ledger := &pathClipGeometryLedger{}
	parentEntries := pathClipTrackerDashEntryBudget - 3
	if !ledger.reserveDashEntries(parentEntries) {
		t.Fatal("failed to reserve parent dash entries")
	}
	if _, err := tracePathOperationsWithStateAndLedger(operations, 8, geometry.Identity(), nil, ledger); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("replacement peak error = %v, want ErrResourceLimit", err)
	}
	if ledger.usedDashEntries != parentEntries {
		t.Fatalf("failed replacement changed parent dash charge to %d, want %d", ledger.usedDashEntries, parentEntries)
	}
	ledger.releaseDashEntries(parentEntries)
	if ledger.usedDashEntries != 0 {
		t.Fatalf("dash charge after cleanup = %d, want 0", ledger.usedDashEntries)
	}
}


func TestDisplayListFromPathsWithinGeometryBudgetChargesDashCopies(t *testing.T) {
	paths := []PathPaint{{
		Segments: []PathSegment{
			{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
			{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 0}}},
		},
		Stroke: true,
		StrokeStyle: StrokeStyle{Width: 1, Dash: []float64{2, 3}},
	}}

	t.Run("exact source plus output peak", func(t *testing.T) {
		ledger := &pathClipGeometryLedger{}
		sourceEntries := len(paths[0].StrokeStyle.Dash)
		parentEntries := pathClipTrackerDashEntryBudget - 2*sourceEntries
		if !ledger.reserveDashEntries(parentEntries + sourceEntries) {
			t.Fatal("failed to reserve parent and PathPaint dash entries")
		}
		list, _, err := displayListFromPathsWithinGeometryBudget(paths, 0.1, 16, 16, ledger)
		if err != nil {
			t.Fatalf("convert at exact source plus output dash peak: %v", err)
		}
		if list.Len() != 1 || list.Commands[0].Path == nil {
			t.Fatalf("converted DisplayList does not contain one path: %#v", list)
		}
		if got := len(list.Commands[0].Path.DashPattern); got != sourceEntries {
			t.Fatalf("DisplayList dash entries = %d, want %d", got, sourceEntries)
		}
		if ledger.usedDashEntries != pathClipTrackerDashEntryBudget {
			t.Fatalf("shared dash charge = %d, want exact budget %d", ledger.usedDashEntries, pathClipTrackerDashEntryBudget)
		}
	})

	t.Run("one over preserves source charge", func(t *testing.T) {
		ledger := &pathClipGeometryLedger{}
		sourceEntries := len(paths[0].StrokeStyle.Dash)
		parentEntries := pathClipTrackerDashEntryBudget - 2*sourceEntries + 1
		if !ledger.reserveDashEntries(parentEntries + sourceEntries) {
			t.Fatal("failed to reserve parent and PathPaint dash entries")
		}
		if _, _, err := displayListFromPathsWithinGeometryBudget(paths, 0.1, 16, 16, ledger); !IsCode(err, ErrResourceLimit) {
			t.Fatalf("one-over DisplayList dash copy error = %v, want ErrResourceLimit", err)
		}
		want := parentEntries + sourceEntries
		if ledger.usedDashEntries != want {
			t.Fatalf("failed conversion changed source charge to %d, want %d", ledger.usedDashEntries, want)
		}
	})
}

func TestPopPathTraceSavedStateClearsBackingArrayReferences(t *testing.T) {
	dash := []float64{2, 3, 4, 5}
	segments := []PathSegment{{
		Kind:   PathMove,
		Points: [3]geometry.Point{{X: 1, Y: 2}},
	}}
	stack := make([]pathTraceSavedState, 1, 4)
	stack[0] = pathTraceSavedState{
		ctm:             geometry.Identity(),
		clips:           []PathClipRegion{{Segments: segments}},
		clipDescriptors: 1,
		stroke:          StrokeStyle{Width: 1, Dash: dash},
	}
	backing := stack[:cap(stack)]

	remaining, restored := popPathTraceSavedState(stack)
	if len(remaining) != 0 {
		t.Fatalf("remaining stack length = %d, want 0", len(remaining))
	}
	if len(restored.stroke.Dash) != len(dash) || len(restored.clips) != 1 || len(restored.clips[0].Segments) != 1 {
		t.Fatalf("restored snapshot lost owned state: %#v", restored)
	}
	if backing[0].clips != nil || backing[0].stroke.Dash != nil ||
		backing[0].clipDescriptors != 0 || backing[0].ctm != (geometry.Matrix{}) ||
		backing[0].stroke.Width != 0 {
		t.Fatalf("popped backing-array slot still retains state: %#v", backing[0])
	}
	if len(restored.stroke.Dash) != 4 || restored.stroke.Dash[0] != 2 ||
		restored.clips[0].Segments[0].Points[0].X != 1 {
		t.Fatalf("restored state changed after clearing stack slot: %#v", restored)
	}
}

func TestTracePathOperationsEnforcesIndependentStateStackBudget(t *testing.T) {
	operations := make([]ContentOperation, pathClipTrackerStateStackBudget+1)
	for i := range operations {
		operations[i] = ContentOperation{Name: "q", Offset: i}
	}
	_, err := tracePathOperationsWithStateAndLedger(operations, pathClipTrackerStateStackBudget+1, geometry.Identity(), nil, nil)
	if !IsCode(err, ErrResourceLimit) {
		t.Fatalf("empty-state q stack error = %v, want ErrResourceLimit", err)
	}
}

type cancelDuringPathTraceContext struct {
	context.Context
	calls int
	cancelAt int
}

func (c *cancelDuringPathTraceContext) Err() error {
	c.calls++
	if c.calls >= c.cancelAt {
		return context.Canceled
	}
	return c.Context.Err()
}

func TestCloneFloat64ContextCancelsDuringChunkedCopy(t *testing.T) {
	ctx := &cancelDuringPathTraceContext{Context: context.Background(), cancelAt: 4}
	values := make([]float64, 1024)
	cloned, err := cloneFloat64Context(ctx, values)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("clone error = %v, want context.Canceled", err)
	}
	if cloned != nil {
		t.Fatalf("canceled dash clone returned %d entries", len(cloned))
	}
	if ctx.calls != 4 {
		t.Fatalf("context Err calls = %d, want cancellation during chunked copy at 4", ctx.calls)
	}
}

func TestTracePathOperationsWithStateAndLedgerContextCancelsDuringSavedDashSnapshot(t *testing.T) {
	ctx := &cancelDuringPathTraceContext{Context: context.Background(), cancelAt: 2060}
	ledger := &pathClipGeometryLedger{}
	operations := []ContentOperation{
		pathOp("d", ContentValue{Kind: ContentArray, Array: func() []ContentValue {
			values := make([]ContentValue, 1024)
			for i := range values {
				values[i] = pathNum(1)
			}
			return values
		}()}, pathNum(0)),
		pathOp("q"),
	}
	paints, err := tracePathOperationsWithStateAndLedgerContext(ctx, operations, 8, geometry.Identity(), nil, ledger)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("trace error = %v, want context.Canceled", err)
	}
	if paints != nil {
		t.Fatalf("canceled saved-state snapshot returned partial paints: %#v", paints)
	}
	if ledger.used != 0 || ledger.usedDashEntries != 0 {
		t.Fatalf("canceled saved-state snapshot leaked ledger usage: geometry=%d dash=%d", ledger.used, ledger.usedDashEntries)
	}
}

func TestClonePathClipRegionDescriptorsContextCancelsDuringChunkedCopy(t *testing.T) {
	ctx := &cancelDuringPathTraceContext{Context: context.Background(), cancelAt: 4}
	regions := make([]PathClipRegion, 1024)
	for i := range regions {
		regions[i].EvenOdd = i%2 == 0
	}
	cloned, err := clonePathClipRegionDescriptorsContext(ctx, regions)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("clone error = %v, want context.Canceled", err)
	}
	if cloned != nil {
		t.Fatalf("canceled descriptor clone returned %d regions", len(cloned))
	}
	if ctx.calls != 4 {
		t.Fatalf("context Err calls = %d, want cancellation during chunked copy at 4", ctx.calls)
	}
}

func TestClonePathSegmentsContextCancelsDuringChunkedCopy(t *testing.T) {
	ctx := &cancelDuringPathTraceContext{Context: context.Background(), cancelAt: 3}
	segments := make([]PathSegment, 1024)
	cloned, err := clonePathSegmentsContext(ctx, segments)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("clone error = %v, want context.Canceled", err)
	}
	if cloned != nil {
		t.Fatalf("canceled clone returned partial geometry with %d segments", len(cloned))
	}
	if ctx.calls != 3 {
		t.Fatalf("context Err calls = %d, want cancellation between copy chunks at 3", ctx.calls)
	}
}

func TestCloneClipRegionsContextCancelsDuringGeometryCopy(t *testing.T) {
	ctx := &cancelDuringPathTraceContext{Context: context.Background(), cancelAt: 4}
	regions := []PathClipRegion{{Segments: make([]PathSegment, 1024), EvenOdd: true}}
	cloned, err := cloneClipRegionsContext(ctx, regions)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("clone error = %v, want context.Canceled", err)
	}
	if cloned != nil {
		t.Fatalf("canceled clip clone returned %d regions", len(cloned))
	}
	if ctx.calls != 4 {
		t.Fatalf("context Err calls = %d, want cancellation between geometry chunks at 4", ctx.calls)
	}
}

func TestTracePathOperationsWithStateAndLedgerContextCancelsDuringTraversal(t *testing.T) {
	ctx := &cancelDuringPathTraceContext{Context: context.Background(), cancelAt: 4}
	operations := []ContentOperation{
		pathOp("q"),
		pathOp("Q"),
		pathOp("q"),
		pathOp("Q"),
	}
	paints, err := tracePathOperationsWithStateAndLedgerContext(ctx, operations, 8, geometry.Identity(), nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("trace error = %v, want context.Canceled", err)
	}
	if paints != nil {
		t.Fatalf("canceled trace returned partial paints: %#v", paints)
	}
	if ctx.calls != 4 {
		t.Fatalf("context Err calls = %d, want cancellation during operation traversal at 4", ctx.calls)
	}
}

func TestTracePathOperationsWithStateAndLedgerContextRejectsPreCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	paints, err := tracePathOperationsWithStateAndLedgerContext(ctx, []ContentOperation{pathOp("q"), pathOp("Q")}, 8, geometry.Identity(), nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("trace error = %v, want context.Canceled", err)
	}
	if paints != nil {
		t.Fatalf("pre-canceled trace returned paints: %#v", paints)
	}
}

func TestTracePathOperationsWithStateAndLedgerContextCancelsInsideDashScaling(t *testing.T) {
	ctx := &cancelDuringPathTraceContext{Context: context.Background(), cancelAt: 11}
	operations := []ContentOperation{
		pathOp("d", ContentValue{Kind: ContentArray, Array: []ContentValue{pathNum(1), pathNum(2)}}, pathNum(0)),
		pathOp("m", pathNum(0), pathNum(0)),
		pathOp("S"),
	}
	paints, err := tracePathOperationsWithStateAndLedgerContext(ctx, operations, 8, geometry.Identity(), nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("trace error = %v, want context.Canceled", err)
	}
	if paints != nil {
		t.Fatalf("canceled dash scaling returned partial paints: %#v", paints)
	}
	if ctx.calls != 11 {
		t.Fatalf("context Err calls = %d, want cancellation inside dash scaling at 11", ctx.calls)
	}
}

func TestTracePathOperationsWithStateAndLedgerContextCancelsInsideTransformedDashValidation(t *testing.T) {
	ctx := &cancelDuringPathTraceContext{Context: context.Background(), cancelAt: 13}
	operations := []ContentOperation{
		pathOp("d", ContentValue{Kind: ContentArray, Array: []ContentValue{pathNum(1), pathNum(2)}}, pathNum(0)),
		pathOp("m", pathNum(0), pathNum(0)),
		pathOp("S"),
	}
	paints, err := tracePathOperationsWithStateAndLedgerContext(ctx, operations, 8, geometry.Identity(), nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("trace error = %v, want context.Canceled", err)
	}
	if paints != nil {
		t.Fatalf("canceled transformed dash validation returned partial paints: %#v", paints)
	}
	if ctx.calls != 13 {
		t.Fatalf("context Err calls = %d, want cancellation inside transformed dash validation at 13", ctx.calls)
	}
}

func TestTracePathOperationsWithStateAndLedgerContextCancelsInsideDashValidation(t *testing.T) {
	ctx := &cancelDuringPathTraceContext{Context: context.Background(), cancelAt: 5}
	operations := []ContentOperation{
		pathOp("d", ContentValue{Kind: ContentArray, Array: []ContentValue{pathNum(1), pathNum(2)}}, pathNum(0)),
	}
	paints, err := tracePathOperationsWithStateAndLedgerContext(ctx, operations, 8, geometry.Identity(), nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("trace error = %v, want context.Canceled", err)
	}
	if paints != nil {
		t.Fatalf("canceled dash validation returned partial paints: %#v", paints)
	}
	if ctx.calls != 5 {
		t.Fatalf("context Err calls = %d, want cancellation inside dash validation at 5", ctx.calls)
	}
}


func TestTracePathOperationsContextCancelsDuringInitialClipCloneReleasesLedger(t *testing.T) {
	ctx := &cancelDuringPathTraceContext{Context: context.Background(), cancelAt: 5}
	ledger := &pathClipGeometryLedger{}
	initialClips := []PathClipRegion{{
		Segments: make([]PathSegment, 1024),
		EvenOdd:  true,
	}}

	paints, err := tracePathOperationsWithStateAndLedgerContext(
		ctx, nil, 8, geometry.Identity(), initialClips, ledger,
	)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("trace error = %v, want context.Canceled", err)
	}
	if paints != nil {
		t.Fatalf("canceled initial clip clone returned partial paints: %#v", paints)
	}
	if ledger.used != 0 || ledger.usedDescriptors != 0 || ledger.usedDashEntries != 0 {
		t.Fatalf("canceled initial clip clone leaked ledger usage: geometry=%d descriptors=%d dash=%d",
			ledger.used, ledger.usedDescriptors, ledger.usedDashEntries)
	}
	if ctx.calls != 5 {
		t.Fatalf("context Err calls = %d, want cancellation at the final segment-copy check", ctx.calls)
	}
}



func TestTracePathOperationsContextCancelsDuringPaintSnapshotCloneReleasesLedger(t *testing.T) {
	ctx := &cancelDuringPathTraceContext{Context: context.Background(), cancelAt: 920}
	ledger := &pathClipGeometryLedger{}
	initialClips := []PathClipRegion{{
		Segments: []PathSegment{{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}}},
		EvenOdd:  true,
	}}
	operations := []ContentOperation{
		pathDashOp(2, 3),
		pathOp("m", pathNum(0), pathNum(0)),
	}
	for i := 0; i < 300; i++ {
		operations = append(operations, pathOp("l", pathNum(float64(i+1)), pathNum(0)))
	}
	operations = append(operations, pathOp("S"))

	paints, err := tracePathOperationsWithStateAndLedgerContext(
		ctx, operations, 8, geometry.Identity(), initialClips, ledger,
	)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("trace error = %v, want context.Canceled", err)
	}
	if paints != nil {
		t.Fatalf("canceled paint snapshot clone returned partial paints: %#v", paints)
	}
	if ledger.used != 0 || ledger.usedDescriptors != 0 || ledger.usedDashEntries != 0 {
		t.Fatalf("canceled paint snapshot clone leaked ledger usage: geometry=%d descriptors=%d dash=%d",
			ledger.used, ledger.usedDescriptors, ledger.usedDashEntries)
	}
	if ctx.calls != 920 {
		t.Fatalf("context Err calls = %d, want cancellation during the second paint-path copy chunk at 920", ctx.calls)
	}
}


func TestTracePathOperationsContextCancelsDuringPaintDashCloneReleasesLedger(t *testing.T) {
	ctx := &cancelDuringPathTraceContext{Context: context.Background(), cancelAt: 1048}
	ledger := &pathClipGeometryLedger{}
	initialClips := []PathClipRegion{{
		Segments: []PathSegment{{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}}},
		EvenOdd:  true,
	}}
	dash := make([]ContentValue, 1024)
	for i := range dash {
		dash[i] = pathNum(1)
	}
	operations := []ContentOperation{
		pathOp("d", ContentValue{Kind: ContentArray, Array: dash}, pathNum(0)),
		pathOp("m", pathNum(0), pathNum(0)),
		pathOp("l", pathNum(1), pathNum(0)),
		pathOp("S"),
	}

	paints, err := tracePathOperationsWithStateAndLedgerContext(
		ctx, operations, 8, geometry.Identity(), initialClips, ledger,
	)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("trace error = %v, want context.Canceled", err)
	}
	if paints != nil {
		t.Fatalf("canceled paint dash clone returned partial paints: %#v", paints)
	}
	if ledger.used != 0 || ledger.usedDescriptors != 0 || ledger.usedDashEntries != 0 {
		t.Fatalf("canceled paint dash clone leaked ledger usage: geometry=%d descriptors=%d dash=%d",
			ledger.used, ledger.usedDescriptors, ledger.usedDashEntries)
	}
	if ctx.calls != 1048 {
		t.Fatalf("context Err calls = %d, want cancellation during the second paint-dash copy chunk at 1048", ctx.calls)
	}
}
