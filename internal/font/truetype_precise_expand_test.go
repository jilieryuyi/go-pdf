package font

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"
)

func TestExpandTrueTypeGlyphPrecisePreservesNestedFractions(t *testing.T) {
	child:=simpleGlyphFixture()
	inner:=compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeHaveScale,0,[]byte{0,0,0,0},[]int16{8192})
	outer:=compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeHaveScale,1,[]byte{0,0,0,0},[]int16{8192})
	sfnt,loca:=makeExpansionFixture(t,child,inner,outer)
	precise,err:=ExpandTrueTypeGlyphPrecise(sfnt,loca,2,TrueTypeGlyphExpansionOptions{})
	if err!=nil { t.Fatal(err) }
	if len(precise.Points)!=2 { t.Fatalf("got %d points; want 2",len(precise.Points)) }
	if math.Abs(precise.Points[1].X-2.5)>1e-9 || math.Abs(precise.Points[1].Y-2.5)>1e-9 { t.Fatalf("nested precise point = %+v; want (2.5,2.5)",precise.Points[1]) }
	legacy,err:=ExpandTrueTypeGlyph(sfnt,loca,2,TrueTypeGlyphExpansionOptions{})
	if err!=nil { t.Fatal(err) }
	if legacy.Points[1].X!=3 || legacy.Points[1].Y!=3 { t.Fatalf("legacy rounded point = %+v; want (3,3)",legacy.Points[1]) }
}

func TestTrueTypePreciseGlyphPathKeepsFractionalControlPoints(t *testing.T) {
	glyph:=&TrueTypePreciseGlyph{NumberOfContours:1,Points:[]TrueTypePreciseGlyphPoint{{X:0.25,Y:0.5,OnCurve:false},{X:10.75,Y:0.5,OnCurve:false},{X:10.75,Y:10.25,OnCurve:true}},ContourEnds:[]uint16{2}}
	path,err:=TrueTypePreciseGlyphPath(glyph)
	if err!=nil { t.Fatal(err) }
	found:=false
	for _,segment:=range path.Segments {
		if segment.Kind==TrueTypePathQuadratic && segment.Control==(TrueTypePathPoint{X:0.25,Y:0.5}) { found=true }
	}
	if !found { t.Fatalf("fractional control point was lost: %+v",path.Segments) }
}

func TestExpandTrueTypeGlyphPreciseRejectsInvalidInputsAndBudgets(t *testing.T) {
	if _,err:=ExpandTrueTypeGlyphPrecise(nil,nil,0,TrueTypeGlyphExpansionOptions{}); err==nil { t.Fatal("expected nil input rejection") }
	child:=simpleGlyphFixture()
	parent:=compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY,0,[]byte{0,0,0,0},nil)
	sfnt,loca:=makeExpansionFixture(t,child,parent,nil)
	if _,err:=ExpandTrueTypeGlyphPrecise(sfnt,loca,1,TrueTypeGlyphExpansionOptions{MaxTotalPoints:1}); err==nil { t.Fatal("expected total point budget rejection") }
}


func TestExpandTrueTypeGlyphPreciseWithMetricsInheritsNestedMetric(t *testing.T) {
	child := simpleGlyphFixture()
	inner := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeUseMyMetrics|trueTypeCompositeHaveScale,
		0, []byte{0, 0, 0, 0}, []int16{8192},
	)
	outer := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeUseMyMetrics,
		1, []byte{0, 0, 0, 0}, nil,
	)
	sfnt, loca := makeExpansionFixture(t, child, inner, outer)
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil { t.Fatal(err) }
	glyph, metric, err := ExpandTrueTypeGlyphPreciseWithMetrics(sfnt, loca, metrics, 2, TrueTypeGlyphExpansionOptions{})
	if err != nil { t.Fatal(err) }
	if len(glyph.Points) != 2 || math.Abs(glyph.Points[1].X-5) > 1e-9 || math.Abs(glyph.Points[1].Y-5) > 1e-9 {
		t.Fatalf("precise nested outline = %+v; want second point (5,5) after one 0.5 component scale", glyph.Points)
	}
	if metric.AdvanceWidth != 250 {
		t.Fatalf("precise nested inherited advance = %d; want 250 after the selected component's 0.5 scale", metric.AdvanceWidth)
	}
}

func TestExpandTrueTypeGlyphPrecisePointMatchingRetainsFractions(t *testing.T) {
	child := simpleGlyphFixture()
	first := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore|trueTypeCompositeHaveScale,
		0, []byte{0, 0, 0, 0}, []int16{8192},
	)
	second := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeHaveScale,
		0, []byte{0, 1, 0, 0}, []int16{8192},
	)
	parent := append(first, second[10:]...)
	sfnt, loca := makeExpansionFixture(t, child, parent, nil)
	glyph, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{})
	if err != nil { t.Fatal(err) }
	if len(glyph.Points) != 4 { t.Fatalf("got %d points; want 4", len(glyph.Points)) }
	if glyph.Points[2].X != glyph.Points[1].X || glyph.Points[2].Y != glyph.Points[1].Y {
		t.Fatalf("point-matched child point = %+v; parent target = %+v", glyph.Points[2], glyph.Points[1])
	}
	if math.Abs(glyph.Points[1].X-5) > 1e-9 || math.Abs(glyph.Points[1].Y-5) > 1e-9 {
		t.Fatalf("fractional target = %+v; want x=5 after first component's 0.5 scale", glyph.Points[1])
	}
	if math.Abs(glyph.Points[2].X-glyph.Points[1].X) > 1e-9 || math.Abs(glyph.Points[2].Y-glyph.Points[1].Y) > 1e-9 {
		t.Fatalf("point-matched component point = %+v; want alignment with parent target %+v", glyph.Points[2], glyph.Points[1])
	}
}


func TestExpandTrueTypeGlyphPreciseRejectsMalformedCompositeRecords(t *testing.T) {
	assertMalformedCompositeExpansionRejected(t, func(sfnt *SFNT, loca *TrueTypeLoca, gid uint16, opts TrueTypeGlyphExpansionOptions) error {
		_, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, gid, opts)
		return err
	})
}

func TestExpandTrueTypeGlyphPreciseDepthAndPerGlyphComponentBoundaries(t *testing.T) {
	child := simpleGlyphFixture()
	inner := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 0, 0, 0}, nil)
	outer := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 1, []byte{0, 0, 0, 0}, nil)
	sfnt, loca := makeExpansionFixture(t, child, inner, outer)
	if _, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{MaxDepth: 2}); err != nil {
		t.Fatalf("exact depth boundary rejected: %v", err)
	}
	if _, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{MaxDepth: 1}); err == nil {
		t.Fatal("expected expansion beyond depth boundary to fail")
	}

	first := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore, 0, []byte{0, 0, 0, 0}, nil)
	second := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 0, 0, 0}, nil)
	parent := append(first, second[10:]...)
	sfnt, loca = makeExpansionFixture(t, child, parent, nil)
	if _, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{MaxComponentsPerGlyph: 2}); err != nil {
		t.Fatalf("exact per-glyph component boundary rejected: %v", err)
	}
	if _, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{MaxComponentsPerGlyph: 1}); err == nil {
		t.Fatal("expected per-glyph component limit to reject second component")
	}
}

func TestExpandTrueTypeGlyphPreciseCountsRepeatedNestedReferencesAgainstBudgets(t *testing.T) {
	child := simpleGlyphFixture()
	nested := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 0, 0, 0}, nil)
	first := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore, 1, []byte{0, 0, 0, 0}, nil)
	second := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 1, []byte{0, 0, 0, 0}, nil)
	parent := append(first, second[10:]...)
	sfnt, loca := makeExpansionFixture(t, child, nested, parent)

	if _, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{MaxTotalComponents: 3}); err == nil {
		t.Fatal("expected repeated nested references to consume four component slots")
	}
	if _, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{MaxTotalComponents: 4, MaxTotalPoints: 4}); err != nil {
		t.Fatalf("exact aggregate component and point budgets rejected expansion: %v", err)
	}
	if _, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{MaxTotalComponents: 4, MaxTotalPoints: 3}); err == nil {
		t.Fatal("expected repeated leaf expansion to consume four point slots")
	}
	glyph, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(glyph.Points) != 4 {
		t.Fatalf("got %d expanded points; want 4", len(glyph.Points))
	}
}

func TestExpandTrueTypeGlyphPreciseCountsEmptyComponentsInTotalBudget(t *testing.T) {
	child := simpleGlyphFixture()
	first := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore, 0, []byte{0, 0, 0, 0}, nil)
	empty := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore, 1, []byte{0, 0, 0, 0}, nil)
	last := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 0, 0, 0}, nil)
	parent := append(first, empty[10:]...)
	parent = append(parent, last[10:]...)
	sfnt, loca := makeExpansionFixture(t, child, nil, parent)

	if _, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{MaxTotalComponents: 2}); err == nil {
		t.Fatal("expected empty component to consume total component budget")
	}
	if _, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{MaxTotalComponents: 3}); err != nil {
		t.Fatalf("three-component budget rejected valid expansion: %v", err)
	}
}

func TestExpandTrueTypeGlyphPreciseEmptyComponentPreservesPointAttachmentIndices(t *testing.T) {
	child := simpleGlyphFixture()
	first := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore,
		0, []byte{0, 0, 0, 0}, nil,
	)
	empty := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore,
		1, []byte{0, 30, 0, 40}, nil,
	)
	attached := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeHaveScale,
		0, []byte{0, 1, 0, 0}, []int16{8192},
	)
	parent := append(first, empty[10:]...)
	parent = append(parent, attached[10:]...)
	sfnt, loca := makeExpansionFixture(t, child, nil, parent)

	glyph, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []TrueTypePreciseGlyphPoint{
		{X: 0, Y: 0, OnCurve: true},
		{X: 10, Y: 10, OnCurve: true},
		{X: 10, Y: 10, OnCurve: true},
		{X: 15, Y: 15, OnCurve: true},
	}
	if len(glyph.Points) != len(want) {
		t.Fatalf("got %d points; want %d", len(glyph.Points), len(want))
	}
	for i := range want {
		if glyph.Points[i] != want[i] {
			t.Fatalf("point %d = %+v; want %+v", i, glyph.Points[i], want[i])
		}
	}
	if len(glyph.ContourEnds) != 2 || glyph.ContourEnds[0] != 1 || glyph.ContourEnds[1] != 3 {
		t.Fatalf("empty component changed contour endpoints: got %v; want [1 3]", glyph.ContourEnds)
	}
}

func TestExpandTrueTypeGlyphPrecisePointMatchingAfterNestedComposite(t *testing.T) {
	child := simpleGlyphFixture()
	inner := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeHaveScale,
		0, []byte{0, 0, 0, 0}, []int16{8192},
	)
	first := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore,
		1, []byte{0, 0, 0, 0}, nil,
	)
	second := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeHaveScale,
		0, []byte{0, 1, 0, 0}, []int16{8192},
	)
	outer := append(first, second[10:]...)
	sfnt, loca := makeExpansionFixture(t, child, inner, outer)

	glyph, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []TrueTypePreciseGlyphPoint{
		{X: 0, Y: 0, OnCurve: true},
		{X: 5, Y: 5, OnCurve: true},
		{X: 5, Y: 5, OnCurve: true},
		{X: 10, Y: 10, OnCurve: true},
	}
	if len(glyph.Points) != len(want) {
		t.Fatalf("got %d points; want %d", len(glyph.Points), len(want))
	}
	for i := range want {
		if glyph.Points[i] != want[i] {
			t.Fatalf("point %d = %+v; want %+v", i, glyph.Points[i], want[i])
		}
	}
	if len(glyph.ContourEnds) != 2 || glyph.ContourEnds[0] != 1 || glyph.ContourEnds[1] != 3 {
		t.Fatalf("nested point attachment produced contour endpoints %v; want [1 3]", glyph.ContourEnds)
	}
}

func TestTrueTypePreciseGlyphPathRejectsNonFinitePoints(t *testing.T) {
	for _, point := range []TrueTypePreciseGlyphPoint{
		{X: math.NaN(), Y: 0, OnCurve: true},
		{X: 0, Y: math.Inf(1), OnCurve: true},
	} {
		glyph := &TrueTypePreciseGlyph{
			NumberOfContours: 1,
			Points: []TrueTypePreciseGlyphPoint{point},
			ContourEnds: []uint16{0},
		}
		if _, err := TrueTypePreciseGlyphPath(glyph); err == nil {
			t.Fatalf("expected non-finite point rejection for %+v", point)
		}
	}
}


func TestExpandTrueTypeGlyphPreciseRejectsOutOfBoundsCompositeOutline(t *testing.T) {
	tests := []struct {
		name string
		xMin, yMin, xMax, yMax int16
	}{
		{name: "x minimum", xMin: 1, yMin: 0, xMax: 100, yMax: 100},
		{name: "y minimum", xMin: 0, yMin: 1, xMax: 100, yMax: 100},
		{name: "x maximum", xMin: 0, yMin: 0, xMax: 9, yMax: 100},
		{name: "y maximum", xMin: 0, yMin: 0, xMax: 100, yMax: 9},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			child := simpleGlyphFixture()
			parent := compositeRecord(
				trueTypeCompositeArgWords|trueTypeCompositeArgsXY,
				0, []byte{0, 0, 0, 0}, nil,
			)
			binary.BigEndian.PutUint16(parent[2:4], uint16(tc.xMin))
			binary.BigEndian.PutUint16(parent[4:6], uint16(tc.yMin))
			binary.BigEndian.PutUint16(parent[6:8], uint16(tc.xMax))
			binary.BigEndian.PutUint16(parent[8:10], uint16(tc.yMax))
			sfnt, loca := makeExpansionFixture(t, child, parent, nil)
			if _, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{}); err == nil {
				t.Fatal("expected composite outline outside its declared bbox to be rejected")
			}
		})
	}
}

func TestExpandTrueTypeGlyphPreciseAcceptsOutlineOnDeclaredBounds(t *testing.T) {
	child := simpleGlyphFixture()
	parent := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY,
		0, []byte{0, 0, 0, 0}, nil,
	)
	binary.BigEndian.PutUint16(parent[2:4], 0)
	binary.BigEndian.PutUint16(parent[4:6], 0)
	binary.BigEndian.PutUint16(parent[6:8], 10)
	binary.BigEndian.PutUint16(parent[8:10], 10)
	sfnt, loca := makeExpansionFixture(t, child, parent, nil)
	if _, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{}); err != nil {
		t.Fatalf("outline exactly on declared bbox boundaries rejected: %v", err)
	}
}


func TestValidateTrueTypePointBoundsRejectsInvalidBoxAndAcceptsExactEdges(t *testing.T) {
	if err := validateTrueTypePointBounds(0, 0, 1, 0, 10, 10); err == nil {
		t.Fatal("expected point outside lower x bound to be rejected")
	}
	if err := validateTrueTypePointBounds(10, 10, 0, 0, 9, 10); err == nil {
		t.Fatal("expected point outside upper x bound to be rejected")
	}
	if err := validateTrueTypePointBounds(1, 1, 2, 0, 10, 10); err == nil {
		t.Fatal("expected inverted glyph bounds to be rejected")
	}
	if err := validateTrueTypePointBounds(0, 10, 0, 0, 10, 10); err != nil {
		t.Fatalf("exact bbox edge should be accepted: %v", err)
	}
}


func TestPlaceTrueTypePreciseComponentSupportsNegativeScaleAndShear(t *testing.T) {
	component := TrueTypeCompositeComponent{ArgsAreXY: true, XX: -1, XY: 0.5, YX: 0.25, YY: 1.5}
	placed, err := placeTrueTypePreciseComponent(nil, []TrueTypePreciseGlyphPoint{{X: 4, Y: 6, OnCurve: true}}, component)
	if err != nil {
		t.Fatal(err)
	}
	if len(placed) != 1 || math.Abs(placed[0].X+1) > 1e-9 || math.Abs(placed[0].Y-10) > 1e-9 {
		t.Fatalf("transformed point = %+v; want (-1,10)", placed)
	}
}

func FuzzPlaceTrueTypePreciseComponentFiniteOrError(f *testing.F) {
	f.Add(int16(16384), int16(0), int16(0), int16(16384), int16(12), int16(-7))
	f.Add(int16(-16384), int16(8192), int16(-4096), int16(24576), int16(-300), int16(120))
	f.Add(int16(-32768), int16(32767), int16(32767), int16(-32768), int16(32767), int16(-32768))
	f.Fuzz(func(t *testing.T, xx, xy, yx, yy, px, py int16) {
		component := TrueTypeCompositeComponent{
			ArgsAreXY: true,
			XX: float64(xx) / 16384,
			XY: float64(xy) / 16384,
			YX: float64(yx) / 16384,
			YY: float64(yy) / 16384,
		}
		placed, err := placeTrueTypePreciseComponent(nil, []TrueTypePreciseGlyphPoint{{X: float64(px), Y: float64(py), OnCurve: true}}, component)
		if err != nil {
			return
		}
		if len(placed) != 1 || !isFiniteTrueType(placed[0].X) || !isFiniteTrueType(placed[0].Y) ||
			math.Abs(placed[0].X) > 1<<30 || math.Abs(placed[0].Y) > 1<<30 {
			t.Fatalf("invalid transformed result: %+v", placed)
		}
	})
}


func TestPlaceTrueTypePreciseComponentScaledAndUnscaledOffsets(t *testing.T) {
	child := []TrueTypePreciseGlyphPoint{{X: 10, Y: 20, OnCurve: true}}
	tests := []struct {
		name string
		flags uint16
		wantX, wantY float64
	}{
		{name: "scaled", flags: trueTypeCompositeScaledOffset, wantX: 28, wantY: 75},
		{name: "unscaled", flags: trueTypeCompositeUnscaledOffset, wantX: 24, wantY: 65},
		{name: "default", flags: 0, wantX: 24, wantY: 65},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			component := TrueTypeCompositeComponent{
				ArgsAreXY: true, Arg1: 4, Arg2: 5, Flags: test.flags,
				XX: 2, YY: 3,
			}
			placed, err := placeTrueTypePreciseComponent(nil, child, component)
			if err != nil {
				t.Fatal(err)
			}
			if len(placed) != 1 || math.Abs(placed[0].X-test.wantX) > 1e-9 || math.Abs(placed[0].Y-test.wantY) > 1e-9 {
				t.Fatalf("placed point = %+v, want (%g,%g)", placed, test.wantX, test.wantY)
			}
		})
	}
}

func TestPlaceTrueTypePreciseComponentRoundXYToGrid(t *testing.T) {
	component := TrueTypeCompositeComponent{
		ArgsAreXY: true, Arg1: 3, Arg2: 5,
		Flags: trueTypeCompositeScaledOffset | trueTypeCompositeRoundXY,
		XX: 0.5, YY: 0.5,
	}
	placed, err := placeTrueTypePreciseComponent(nil, []TrueTypePreciseGlyphPoint{{X: 2, Y: 3}}, component)
	if err != nil {
		t.Fatal(err)
	}
	// Scaled offset (1.5,2.5) rounds to (2,3), then adds to
	// the transformed point (1,1.5).
	if len(placed) != 1 || math.Abs(placed[0].X-3) > 1e-9 || math.Abs(placed[0].Y-4.5) > 1e-9 {
		t.Fatalf("ROUND_XY_TO_GRID result = %+v, want (3,4.5)", placed)
	}
}

func TestPlaceTrueTypePreciseComponentScaledOffsetUsesFullMatrix(t *testing.T) {
	component := TrueTypeCompositeComponent{ArgsAreXY: true, Arg1: 4, Arg2: 5, Flags: trueTypeCompositeScaledOffset, XX: 2, XY: 0.5, YX: -0.25, YY: 3}
	placed, err := placeTrueTypePreciseComponent(nil, []TrueTypePreciseGlyphPoint{{X: 10, Y: 20, OnCurve: true}}, component)
	if err != nil { t.Fatal(err) }
	if len(placed) != 1 || math.Abs(placed[0].X-40.5) > 1e-9 || math.Abs(placed[0].Y-71.5) > 1e-9 { t.Fatalf("full-matrix scaled offset = %+v; want (40.5,71.5)", placed) }
}

func TestExpandTrueTypeGlyphPreciseWithMetricsRejectsLocaMetricsGlyphCountMismatch(t *testing.T) {
	child := simpleGlyphFixture()
	sfnt, loca := makeExpansionFixture(t, child, nil, nil)
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil { t.Fatal(err) }
	metrics.Maxp.NumGlyphs++
	if _, _, err := ExpandTrueTypeGlyphPreciseWithMetrics(sfnt, loca, metrics, 0, TrueTypeGlyphExpansionOptions{}); err == nil {
		t.Fatal("expected loca/maxp glyph-count mismatch to be rejected")
	}
}

func TestExpandTrueTypeGlyphPreciseWithMetricsTransformsSelectedComponentPhantoms(t *testing.T) {
	child := simpleGlyphFixture()
	parent := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeUseMyMetrics|trueTypeCompositeHaveScale, 0, []byte{0, 4, 0, 0}, []int16{8192})
	sfnt, loca := makeExpansionFixture(t, child, parent, nil)
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil { t.Fatal(err) }
	_, metric, err := ExpandTrueTypeGlyphPreciseWithMetrics(sfnt, loca, metrics, 1, TrueTypeGlyphExpansionOptions{})
	if err != nil { t.Fatal(err) }
	if metric.AdvanceWidth != 250 || metric.LeftSideBearing != -4 {
		t.Fatalf("precise transformed phantom metric = %+v; want advance 250 and lsb -4", metric)
	}
}


func TestExpandTrueTypeGlyphPreciseWithMetricsSupportsPointAttachedSelectedComponentPhantoms(t *testing.T) {
	child := simpleGlyphFixture()
	base := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 0, 0, 4}, nil)
	first := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore, 1, []byte{0, 0, 0, 0}, nil)
	selected := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeUseMyMetrics|trueTypeCompositeHaveScale, 0, []byte{0, 1, 0, 1}, []int16{8192})
	parent := append(first, selected[10:]...)
	sfnt, loca := makeExpansionFixture(t, child, base, parent)
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil { t.Fatal(err) }
	glyph, metric, err := ExpandTrueTypeGlyphPreciseWithMetrics(sfnt, loca, metrics, 2, TrueTypeGlyphExpansionOptions{})
	if err != nil { t.Fatal(err) }
	if len(glyph.Points) != 4 || glyph.Points[3] != glyph.Points[1] {
		t.Fatalf("precise point-attached component outline points = %+v; selected point must align with the preceding nested component", glyph.Points)
	}
	if metric.AdvanceWidth != 250 || metric.LeftSideBearing != -5 {
		t.Fatalf("precise point-attached phantom metric = %+v; want advance 250 and lsb -5", metric)
	}
}

func TestExpandTrueTypeGlyphPreciseWithMetricsPointAttachmentRetainsFractionalPhantoms(t *testing.T) {
	child := simpleGlyphFixture()
	base := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY,
		0, []byte{0, 4, 0, 0}, nil,
	)
	first := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore,
		1, []byte{0, 0, 0, 0}, nil,
	)
	selected := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeUseMyMetrics|trueTypeCompositeHaveScale,
		0, []byte{0, 1, 0, 1}, []int16{12288},
	)
	parent := append(first, selected[10:]...)
	sfnt, loca := makeExpansionFixture(t, child, base, parent)
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil {
		t.Fatal(err)
	}

	glyph, metric, err := ExpandTrueTypeGlyphPreciseWithMetrics(sfnt, loca, metrics, 2, TrueTypeGlyphExpansionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []TrueTypePreciseGlyphPoint{
		{X: 4, Y: 0, OnCurve: true},
		{X: 14, Y: 10, OnCurve: true},
		{X: 6.5, Y: 2.5, OnCurve: true},
		{X: 14, Y: 10, OnCurve: true},
	}
	if len(glyph.Points) != len(want) {
		t.Fatalf("got %d points; want %d", len(glyph.Points), len(want))
	}
	for i := range want {
		if math.Abs(glyph.Points[i].X-want[i].X) > 1e-9 ||
			math.Abs(glyph.Points[i].Y-want[i].Y) > 1e-9 ||
			glyph.Points[i].OnCurve != want[i].OnCurve {
			t.Fatalf("point %d = %+v; want %+v", i, glyph.Points[i], want[i])
		}
	}
	if metric.AdvanceWidth != 375 || metric.LeftSideBearing != -7 {
		t.Fatalf("fractional point-attached phantom metric = %+v; want advance 375 and lsb -7", metric)
	}
}


func FuzzTrueTypePreciseContourPathMaintainsClosedFiniteSegments(f *testing.F) {
	f.Add([]byte{0, 0, 1, 0, 2, 1, 3, 0})
	f.Add([]byte{1, 1})
	f.Add([]byte{0, 0, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 128 {
			data = data[:128]
		}
		pointCount := len(data)/2
		if pointCount == 0 {
			pointCount = 1
		}
		points := make([]TrueTypePreciseGlyphPoint, pointCount)
		for i := range points {
			var xByte, yByte byte
			if len(data) >= 2*i+2 {
				xByte, yByte = data[2*i], data[2*i+1]
			}
			points[i] = TrueTypePreciseGlyphPoint{
				X: float64(int8(xByte)) + float64(xByte&0x0f)/16,
				Y: float64(int8(yByte)) + float64(yByte&0x0f)/16,
				OnCurve: xByte&0x80 != 0,
			}
		}
		glyph := &TrueTypePreciseGlyph{
			NumberOfContours: 1,
			Points: points,
			ContourEnds: []uint16{uint16(pointCount - 1)},
		}
		path, err := TrueTypePreciseGlyphPath(glyph)
		if err != nil {
			t.Fatalf("valid finite contour rejected: %v", err)
		}
		if len(path.Segments) < 2 || path.Segments[0].Kind != TrueTypePathMove ||
			path.Segments[len(path.Segments)-1].Kind != TrueTypePathClose {
			t.Fatalf("contour path is not closed: %+v", path.Segments)
		}
		for index, segment := range path.Segments {
			for _, point := range []TrueTypePathPoint{segment.Control, segment.End} {
				if !isFiniteTrueType(point.X) || !isFiniteTrueType(point.Y) {
					t.Fatalf("segment %d contains non-finite coordinates: %+v", index, segment)
				}
			}
		}
	})
}

func TestTrueTypePreciseGlyphPathMidpointAvoidsFiniteCoordinateOverflow(t *testing.T) {
	max := math.MaxFloat64
	glyph := &TrueTypePreciseGlyph{
		NumberOfContours: 1,
		Points: []TrueTypePreciseGlyphPoint{
			{X: max, Y: max, OnCurve: false},
			{X: max, Y: max, OnCurve: false},
		},
		ContourEnds: []uint16{1},
	}
	path, err := TrueTypePreciseGlyphPath(glyph)
	if err != nil {
		t.Fatal(err)
	}
	for index, segment := range path.Segments {
		for _, point := range []TrueTypePathPoint{segment.Control, segment.End} {
			if !isFiniteTrueType(point.X) || !isFiniteTrueType(point.Y) {
				t.Fatalf("segment %d contains non-finite midpoint coordinates: %+v", index, segment)
			}
		}
	}
	if got := path.Segments[0].End; got != (TrueTypePathPoint{X: max, Y: max}) {
		t.Fatalf("implied start midpoint = %+v; want finite maximum coordinates", got)
	}
}

func TestTrueTypePreciseGlyphPathMidpointPreservesSubnormalValues(t *testing.T) {
	minSubnormal := math.SmallestNonzeroFloat64
	for _, value := range []float64{minSubnormal, -minSubnormal} {
		glyph := &TrueTypePreciseGlyph{
			NumberOfContours: 1,
			Points: []TrueTypePreciseGlyphPoint{
				{X: value, Y: value, OnCurve: false},
				{X: value, Y: value, OnCurve: false},
			},
			ContourEnds: []uint16{1},
		}
		path, err := TrueTypePreciseGlyphPath(glyph)
		if err != nil {
			t.Fatal(err)
		}
		if got := path.Segments[0].End; got != (TrueTypePathPoint{X: value, Y: value}) {
			t.Fatalf("midpoint of equal subnormal coordinates = %+v; want (%g,%g)", got, value, value)
		}
	}
}


func TestExpandTrueTypeGlyphPrecisePreflightsAggregatePointBudgetBeforeDecode(t *testing.T) {
	glyph := simpleGlyphFixture()
	glyph[14] = 0xC1 // Reserved point-flag bits; full decoding must reject this.
	sfnt, loca := makeExpansionFixture(t, glyph, nil, nil)
	_, err := ExpandTrueTypeGlyphPrecise(sfnt, loca, 0, TrueTypeGlyphExpansionOptions{MaxTotalPoints: 1})
	if err == nil || !strings.Contains(err.Error(), "total point limit") {
		t.Fatalf("preflight error = %v; want aggregate point budget rejection before malformed point flags", err)
	}
	_, err = ExpandTrueTypeGlyphPrecise(sfnt, loca, 0, TrueTypeGlyphExpansionOptions{MaxTotalPoints: 2})
	if err == nil || strings.Contains(err.Error(), "total point limit") {
		t.Fatalf("sufficient aggregate budget should proceed to malformed glyph decoding, got %v", err)
	}
}

func TestAppendTrueTypePreciseComponentPointsMatchesCompatibilityPlacement(t *testing.T) {
	parent:=[]TrueTypePreciseGlyphPoint{{X:10.25,Y:20.5,OnCurve:true}}
	child:=[]TrueTypePreciseGlyphPoint{{X:3.5,Y:4.25,OnCurve:true},{X:-2.75,Y:5.5}}
	components:=[]TrueTypeCompositeComponent{
		{XX:1.5,XY:0.25,YX:-0.5,YY:2,ArgsAreXY:true,Arg1:7,Arg2:-3},
		{XX:0.5,XY:0.25,YX:-0.25,YY:1.5,ParentPoint:0,ComponentPoint:1},
	}
	for _,component:=range components {
		want,err:=placeTrueTypePreciseComponent(parent,child,component);if err!=nil { t.Fatal(err) }
		got,err:=appendTrueTypePreciseComponentPoints(append([]TrueTypePreciseGlyphPoint(nil),parent...),child,component);if err!=nil { t.Fatal(err) }
		if len(got)!=len(parent)+len(want) { t.Fatalf("got %d points, want %d",len(got),len(parent)+len(want)) }
		for i,p:=range want { if got[len(parent)+i]!=p { t.Fatalf("point %d = %+v, want %+v",i,got[len(parent)+i],p) } }
	}
}


func TestTransformTrueTypePreciseComponentPointsInPlaceMatchesPlacement(t *testing.T) {
	child:=[]TrueTypePreciseGlyphPoint{{X:3.5,Y:4.25,OnCurve:true},{X:-2.75,Y:5.5}}
	component:=TrueTypeCompositeComponent{ArgsAreXY:true,Arg1:7,Arg2:-3,XX:1.5,XY:0.25,YX:-0.5,YY:2}
	want,err:=placeTrueTypePreciseComponent(nil,child,component);if err!=nil { t.Fatal(err) }
	got:=append([]TrueTypePreciseGlyphPoint(nil),child...)
	if err:=transformTrueTypePreciseComponentPointsInPlace(got,component);err!=nil { t.Fatal(err) }
	for i:=range want { if got[i]!=want[i] { t.Fatalf("point %d = %+v, want %+v",i,got[i],want[i]) } }
}



// TestTransformTrueTypePreciseComponentPointsInPlaceHonorsOffsetFlags checks
// scaled offsets and ROUND_XY_TO_GRID against the compatibility placer.
func TestTransformTrueTypePreciseComponentPointsInPlaceHonorsOffsetFlags(t *testing.T) {
	child := []TrueTypePreciseGlyphPoint{{X: 3.5, Y: 4.25, OnCurve: true}, {X: -2.75, Y: 5.5}}
	component := TrueTypeCompositeComponent{
		ArgsAreXY: true, Arg1: 7, Arg2: -3,
		XX: 1.5, XY: 0.25, YX: -0.5, YY: 2,
		Flags: trueTypeCompositeScaledOffset | trueTypeCompositeRoundXY,
	}
	want, err := placeTrueTypePreciseComponent(nil, child, component)
	if err != nil { t.Fatal(err) }
	got := append([]TrueTypePreciseGlyphPoint(nil), child...)
	if err := transformTrueTypePreciseComponentPointsInPlace(got, component); err != nil { t.Fatal(err) }
	for i := range want {
		if got[i] != want[i] { t.Fatalf("point %d = %+v, want %+v", i, got[i], want[i]) }
	}
}

func TestTransformTrueTypePreciseComponentPointsInPlaceRejectsPointAttachment(t *testing.T) {
	if err := transformTrueTypePreciseComponentPointsInPlace(nil, TrueTypeCompositeComponent{}); err == nil {
		t.Fatal("expected first-component point attachment to be rejected without parent points")
	}
}
