package pdf

import (
	"bytes"
	"math"
	"testing"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/font"
)

func TestValidateDisplayListFlattenOptions(t *testing.T) {
	for _, tolerance := range []float64{0, -1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if err := validateDisplayListFlattenOptions(tolerance, 10, "test"); err == nil || !IsCode(err, ErrInvalidInput) {
			t.Errorf("tolerance %v: error = %v, want ErrInvalidInput", tolerance, err)
		}
	}
	if err := validateDisplayListFlattenOptions(0.1, -1, "test"); err == nil || !IsCode(err, ErrInvalidInput) {
		t.Errorf("negative segment limit error = %v, want ErrInvalidInput", err)
	}
	if err := validateDisplayListFlattenOptions(0.1, 0, "test"); err != nil {
		t.Errorf("zero segment limit should select the default: %v", err)
	}
}

func TestCombinedDisplayListBuildersValidateOptionsBeforeDocumentAccess(t *testing.T) {
	var doc *Document
	builders := []struct {
		name string
		build func(float64, int) error
	}{
		{
			name: "user-space",
			build: func(tolerance float64, maxSegments int) error {
				_, err := doc.BuildPageCombinedDisplayList(-1, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, tolerance, maxSegments)
				return err
			},
		},
		{
			name: "display-space",
			build: func(tolerance float64, maxSegments int) error {
				_, err := doc.BuildPageCombinedDisplayListForDisplay(-1, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, tolerance, maxSegments)
				return err
			},
		},
	}
	for _, builder := range builders {
		t.Run(builder.name, func(t *testing.T) {
			for _, tc := range []struct {
				name string
				tolerance float64
				maxSegments int
			}{
				{name: "zero tolerance", tolerance: 0, maxSegments: 1},
				{name: "negative segment budget", tolerance: 0.1, maxSegments: -1},
			} {
				t.Run(tc.name, func(t *testing.T) {
					if err := builder.build(tc.tolerance, tc.maxSegments); !IsCode(err, ErrInvalidInput) {
						t.Fatalf("error = %v, want ErrInvalidInput before document access", err)
					}
				})
			}
		})
	}
}

func TestPathPaintFlattenImplicitlyClosesFillContours(t *testing.T) {
	path:=PathPaint{Fill:true,Segments:[]PathSegment{{Kind:PathMove,Points:[3]geometry.Point{geometry.Point{X: 1, Y: 2}}},{Kind:PathLine,Points:[3]geometry.Point{geometry.Point{X: 5, Y: 2}}}}}
	got,err:=path.Flatten(0.1,10);if err!=nil{t.Fatal(err)}
	if len(got.Contours)!=1||!got.Contours[0].Closed{t.Fatalf("fill contour was not implicitly closed: %#v",got)}
}
func TestDisplayListFromPathsBuildsBoundsAndPaintSemantics(t *testing.T) {
	paths:=[]PathPaint{{Stroke:true,Fill:true,EvenOdd:true,Clip:true,ClipEvenOdd:true,Segments:[]PathSegment{{Kind:PathMove,Points:[3]geometry.Point{geometry.Point{X: 2, Y: 3}}},{Kind:PathLine,Points:[3]geometry.Point{geometry.Point{X: 12, Y: 23}}}}}}
	got,err:=displayListFromPaths(paths,0.1,10);if err!=nil{t.Fatal(err)}
	if got.Len()!=1{t.Fatalf("command count = %d",got.Len())}
	cmd:=got.Commands[0]
	if cmd.Kind!=display.KindPath||cmd.Path==nil{t.Fatalf("unexpected command: %#v",cmd)}
	if cmd.Bounds.Min!=(geometry.Point{X: 2, Y: 3})||cmd.Bounds.Max!=(geometry.Point{X: 12, Y: 23}){t.Fatalf("bounds: %#v",cmd.Bounds)}
	if !cmd.Path.Stroke||!cmd.Path.Fill||!cmd.Path.EvenOdd||!cmd.Path.Clip||!cmd.Path.ClipEvenOdd{t.Fatalf("paint semantics: %#v",cmd.Path)}
	if !cmd.Path.Contours[0].Closed{t.Fatal("clipping contour must be implicitly closed")}
}
func TestDisplayListFromPathsPreservesUnpaintedUnclippedGeometry(t *testing.T) {
	path := PathPaint{Segments: []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
		{Kind: PathCurve, Points: [3]geometry.Point{{X: 0, Y: 10}, {X: 10, Y: 10}, {X: 10, Y: 0}}},
	}}
	list, err := displayListFromPaths([]PathPaint{path}, 0.5, 1024)
	if err != nil { t.Fatal(err) }
	if list.Len() != 1 { t.Fatalf("unpainted, unclipped path command count = %d, want 1", list.Len()) }
	if list.Commands[0].Bounds.Max.Y != 10 {
		t.Fatalf("curve control hull not included in bounds: %#v", list.Commands[0].Bounds)
	}
}

func TestDisplayListFromPathsOmitsClipOnlyGeometry(t *testing.T) {
	path := PathPaint{
		Clip: true,
		Segments: []PathSegment{
			{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
			{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 0}}},
			{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 10}}},
		},
	}
	list, err := displayListFromPaths([]PathPaint{path}, 0.1, 32)
	if err != nil { t.Fatal(err) }
	if list.Len() != 0 { t.Fatalf("clip-only path emitted %d paint commands, want 0", list.Len()) }
}

func TestDisplayListFromPathsRejectsInvalidFlattenOptions(t *testing.T) {
	paths := []PathPaint{{Segments: []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
	}}}
	for _, tolerance := range []float64{0, -1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := displayListFromPaths(paths, tolerance, 10); err == nil || !IsCode(err, ErrInvalidInput) {
			t.Errorf("tolerance %v: error = %v, want ErrInvalidInput", tolerance, err)
		}
	}
	if _, err := displayListFromPaths(paths, 0.1, -1); err == nil || !IsCode(err, ErrInvalidInput) {
		t.Errorf("negative segment limit error = %v, want ErrInvalidInput", err)
	}
}

func TestDisplayListFromPathsValidatesFlattenOptionsWithoutPaintablePaths(t *testing.T) {
	clipOnly := PathPaint{Clip: true, Segments: []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 1, Y: 0}}},
	}}
	for name, paths := range map[string][]PathPaint{
		"empty": nil,
		"clip-only": {clipOnly},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := displayListFromPaths(paths, 0, 10); err == nil || !IsCode(err, ErrInvalidInput) {
				t.Fatalf("invalid tolerance error = %v, want ErrInvalidInput", err)
			}
			if _, err := displayListFromPaths(paths, 0.1, -1); err == nil || !IsCode(err, ErrInvalidInput) {
				t.Fatalf("negative segment limit error = %v, want ErrInvalidInput", err)
			}
		})
	}
}

func TestDisplayListBoundsIncludeBezierControlHull(t *testing.T) {
	path:=PathPaint{Segments:[]PathSegment{{Kind:PathMove,Points:[3]geometry.Point{geometry.Point{X: 0, Y: 0}}},{Kind:PathCurve,Points:[3]geometry.Point{geometry.Point{X: 0, Y: 10},geometry.Point{X: 10, Y: 10},geometry.Point{X: 10, Y: 0}}}}}
	got, err := displayListFromPaths([]PathPaint{path}, 0.5, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if got.Len() != 1 {
		t.Fatalf("command count = %d, want 1 (unpainted, unclipped paths must retain geometry)", got.Len())
	}
	if got.Commands[0].Path == nil {
		t.Fatal("path command has nil geometry")
	}
	if got.Commands[0].Bounds.Max.Y != 10 {
		t.Fatalf("curve control hull not included in bounds: %#v", got.Commands[0].Bounds)
	}
}
func TestDisplayListAppliesCumulativeClipPointQueries(t *testing.T) {
	paths:=[]PathPaint{{Fill:true,Segments:[]PathSegment{{Kind:PathMove,Points:[3]geometry.Point{geometry.Point{X: 0, Y: 0}}},{Kind:PathLine,Points:[3]geometry.Point{geometry.Point{X: 20, Y: 0}}},{Kind:PathLine,Points:[3]geometry.Point{geometry.Point{X: 20, Y: 20}}},{Kind:PathLine,Points:[3]geometry.Point{geometry.Point{X: 0, Y: 20}}},{Kind:PathClose}},ActiveClips:[]PathClipRegion{{Segments:[]PathSegment{{Kind:PathMove,Points:[3]geometry.Point{geometry.Point{X: 0, Y: 0}}},{Kind:PathLine,Points:[3]geometry.Point{geometry.Point{X: 10, Y: 0}}},{Kind:PathLine,Points:[3]geometry.Point{geometry.Point{X: 10, Y: 10}}},{Kind:PathLine,Points:[3]geometry.Point{geometry.Point{X: 0, Y: 10}}},{Kind:PathClose}}}}}}
	list,err:=displayListFromPaths(paths,0.1,100);if err!=nil{t.Fatal(err)}
	path:=list.Commands[0].Path
	if len(path.ActiveClips)!=1{t.Fatalf("active clip count=%d",len(path.ActiveClips))}
	if !path.ContainsVisibleFillPoint(geometry.Point{X: 5, Y: 5}){t.Fatal("point inside active clip should remain visible")}
	if path.ContainsVisibleFillPoint(geometry.Point{X: 15, Y: 15}){t.Fatal("point outside active clip must be clipped")}
}
func TestDisplayListExpandsBoundsForStrokeAndPreservesStyle(t *testing.T) {
	path:=PathPaint{Stroke:true,StrokeStyle:StrokeStyle{Width:4,Cap:1,Join:0,MiterLimit:3,Dash:[]float64{2,1},DashPhase:1},Segments:[]PathSegment{{Kind:PathMove,Points:[3]geometry.Point{geometry.Point{X: 0, Y: 0}}},{Kind:PathLine,Points:[3]geometry.Point{geometry.Point{X: 10, Y: 0}}}}}
	list,err:=displayListFromPaths([]PathPaint{path},0.1,100);if err!=nil{t.Fatal(err)}
	cmd:=list.Commands[0]
	if cmd.Bounds.Min!=(geometry.Point{X: -6, Y: -6})||cmd.Bounds.Max!=(geometry.Point{X: 16, Y: 6}){t.Fatalf("stroke-expanded bounds=%#v",cmd.Bounds)}
	if cmd.Path.StrokeWidth!=4||cmd.Path.LineCap!=1||cmd.Path.LineJoin!=0||cmd.Path.MiterLimit!=3||len(cmd.Path.DashPattern)!=2||cmd.Path.DashPhase!=1{t.Fatalf("stroke style was not preserved: %#v",cmd.Path)}
}


func TestDisplayListFromPathsAttachesPageTransformWithoutMutatingGeometry(t *testing.T) {
	path := PathPaint{
		Fill: true,
		Segments: []PathSegment{
			{Kind: PathMove, Points: [3]geometry.Point{geometry.Point{X: 10, Y: 20}}},
			{Kind: PathLine, Points: [3]geometry.Point{geometry.Point{X: 30, Y: 20}}},
			{Kind: PathLine, Points: [3]geometry.Point{geometry.Point{X: 30, Y: 40}}},
		},
		ActiveClips: []PathClipRegion{{
			Segments: []PathSegment{
				{Kind: PathMove, Points: [3]geometry.Point{geometry.Point{X: 10, Y: 20}}},
				{Kind: PathLine, Points: [3]geometry.Point{geometry.Point{X: 20, Y: 20}}},
				{Kind: PathLine, Points: [3]geometry.Point{geometry.Point{X: 20, Y: 30}}},
			},
		}},
	}
	transform := geometry.Matrix{A: 2, D: -2, E: -20, F: 80}
	list, err := displayListFromPathsWithTransform([]PathPaint{path}, 0.1, 100, transform)
	if err != nil {
		t.Fatal(err)
	}
	command := list.Commands[0]
	if command.Transform != transform {
		t.Fatalf("command transform = %#v, want %#v", command.Transform, transform)
	}
	if command.Bounds.Min != (geometry.Point{X: 10, Y: 20}) || command.Bounds.Max != (geometry.Point{X: 30, Y: 40}) {
		t.Fatalf("bounds must remain in default user space: %#v", command.Bounds)
	}
	if command.Path.Contours[0].Points[0] != (geometry.Point{X: 10, Y: 20}) {
		t.Fatalf("path coordinates were transformed twice: %#v", command.Path.Contours[0].Points[0])
	}
	if command.Path.ActiveClips[0].Contours[0].Points[0] != (geometry.Point{X: 10, Y: 20}) {
		t.Fatalf("clip coordinates left default user space: %#v", command.Path.ActiveClips[0].Contours[0].Points[0])
	}
	got := command.Transform.Transform(command.Path.Contours[0].Points[0])
	if got != (geometry.Point{X: 0, Y: 40}) {
		t.Fatalf("display point = %#v, want {X: 0, Y: 40}", got)
	}
}

func TestDisplayListFromPathsRejectsNonFiniteCommandTransform(t *testing.T) {
	path := PathPaint{Segments: []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{geometry.Point{X: 0, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{geometry.Point{X: 1, Y: 1}}},
	}}
	transform := geometry.Matrix{A: math.Inf(1), D: 1}
	if _, err := displayListFromPathsWithTransform([]PathPaint{path}, 0.1, 10, transform); err == nil {
		t.Fatal("expected non-finite command transform to be rejected")
	}
}


func TestDisplayListUsesAggregateSegmentBudgetForActiveClips(t *testing.T) {
	path := PathPaint{
		Fill: true,
		Segments: []PathSegment{
			{Kind: PathMove, Points: [3]geometry.Point{geometry.Point{X: 0, Y: 0}}},
			{Kind: PathLine, Points: [3]geometry.Point{geometry.Point{X: 10, Y: 0}}},
		},
		ActiveClips: []PathClipRegion{{
			Segments: []PathSegment{
				{Kind: PathMove, Points: [3]geometry.Point{geometry.Point{X: 0, Y: 0}}},
				{Kind: PathLine, Points: [3]geometry.Point{geometry.Point{X: 5, Y: 0}}},
			},
		}},
	}
	// The open fill contour and the open clipping contour each require an
	// explicit edge plus an implicit closing edge. Each fits a budget of 3
	// independently, but their combined four edges must not.
	if _, err := displayListFromPaths([]PathPaint{path}, 0.1, 3); err == nil {
		t.Fatal("expected aggregate path and active-clip segment budget to be enforced")
	} else if !IsCode(err, ErrResourceLimit) {
		t.Fatalf("aggregate budget error = %v, want resource-limit classification", err)
	}
	if _, err := displayListFromPaths([]PathPaint{path}, 0.1, 4); err != nil {
		t.Fatalf("exact aggregate segment budget should be accepted: %v", err)
	}
}


func TestDisplayListAllowsEmptyClipAtExactSegmentBudget(t *testing.T) {
	path := PathPaint{
		Segments: []PathSegment{
			{Kind: PathMove, Points: [3]geometry.Point{geometry.Point{X: 0, Y: 0}}},
			{Kind: PathLine, Points: [3]geometry.Point{geometry.Point{X: 1, Y: 0}}},
		},
		ActiveClips: []PathClipRegion{{
			Segments: []PathSegment{{Kind: PathMove, Points: [3]geometry.Point{geometry.Point{X: 0, Y: 0}}}},
		}},
	}
	if _, err := displayListFromPaths([]PathPaint{path}, 0.1, 1); err != nil {
		t.Fatalf("empty clip should not consume the remaining segment budget: %v", err)
	}
}

func TestDisplayListRejectsStrokeBoundsOverflow(t *testing.T) {
	path := PathPaint{
		Stroke: true,
		StrokeStyle: StrokeStyle{Width: 1e308, Cap: 1, Join: 1, MiterLimit: 10},
		Segments: []PathSegment{
			{Kind: PathMove, Points: [3]geometry.Point{geometry.Point{X: 1.7e308, Y: 0}}},
			{Kind: PathLine, Points: [3]geometry.Point{geometry.Point{X: 1.75e308, Y: 0}}},
		},
	}
	if _, err := displayListFromPaths([]PathPaint{path}, 0.1, 100); err == nil {
		t.Fatal("expected overflowing stroke-expanded bounds to be rejected")
	}
}



func TestPageGlyphOutlineTransformComposesTextAndGraphicsMatrices(t *testing.T) {
	event := TextGlyphEvent{
		CTM: geometry.Matrix{A: 2, D: 3, E: 5, F: 7},
		TextMatrix: geometry.Matrix{A: 0, B: 1, C: -1, D: 0, E: 11, F: 13},
		HorizontalScale: 0.5,
		DeviceGlyphOrigin: geometry.Point{X: 17, Y: 19},
	}
	got := pageGlyphOutlineTransform(event)
	// Horizontal scaling acts on the glyph's local X axis before the
	// text and graphics matrices. With a 90-degree text rotation, that
	// local axis maps to device Y, so B must be scaled as well as A.
	if got.A != 0 || got.B != 1.5 || got.C != -2 || got.D != 0 || got.E != 17 || got.F != 19 {
		t.Fatalf("glyph transform = %#v", got)
	}
	point := geometry.Point{X: 4, Y: 6}
	transformed := geometry.Point{X: got.A*point.X + got.C*point.Y + got.E, Y: got.B*point.X + got.D*point.Y + got.F}
	if transformed != (geometry.Point{X: 5, Y: 25}) {
		t.Fatalf("transformed outline point = %#v, want {X: 5, Y: 25}", transformed)
	}
}

func TestPageGlyphOutlineTransformAppliesHorizontalScaleInVerticalWriting(t *testing.T) {
	event := TextGlyphEvent{
		CTM: geometry.Identity(), TextMatrix: geometry.Identity(),
		HorizontalScale: 0.25, WritingMode: 1,
		DeviceGlyphOrigin: geometry.Point{X: 3, Y: 4},
	}
	got := pageGlyphOutlineTransform(event)
	if got.A != 0.25 || got.D != 1 {
		t.Fatalf("vertical glyph horizontal scale = %#v", got)
	}
}

func TestGlyphPaintForRenderingMode(t *testing.T) {
	cases := []struct {
		mode int
		fill bool
		stroke bool
	}{
		{mode: 0, fill: true},
		{mode: 1, stroke: true},
		{mode: 2, fill: true, stroke: true},
		{mode: 3},
		{mode: 4, fill: true},
		{mode: 5, stroke: true},
		{mode: 6, fill: true, stroke: true},
		{mode: 7},
	}
	for _, tc := range cases {
		fill, stroke, err := glyphPaintForRenderingMode(tc.mode)
		if err != nil {
			t.Errorf("mode %d: unexpected error: %v", tc.mode, err)
			continue
		}
		if fill != tc.fill || stroke != tc.stroke {
			t.Errorf("mode %d: fill/stroke = %t/%t, want %t/%t", tc.mode, fill, stroke, tc.fill, tc.stroke)
		}
	}
	if _, _, err := glyphPaintForRenderingMode(8); err == nil {
		t.Fatal("invalid rendering mode was accepted")
	}
}

func TestAppendInvisibleTextCommandPreservesMetadataWithoutOutline(t *testing.T) {
	code := []byte{0x00, 0x25}
	event := TextGlyphEvent{
		FontResource: "FInvisible",
		Glyph: font.Type0Glyph{Code: code, CID: 37, GID: 12, Unicode: "A", HasUnicode: true},
		FontSize: 11, WritingMode: 0, RenderingMode: 3,
		DeviceGlyphOrigin: geometry.Point{X: 42, Y: 19},
	}
	transform := geometry.Matrix{A: 2, D: -2, E: 5, F: 80}
	list := &display.List{}
	appendInvisibleTextCommand(list, event, transform)
	if list.Len() != 1 {
		t.Fatalf("command count = %d, want 1", list.Len())
	}
	command := list.Commands[0]
	if command.Kind != display.KindText || command.Glyph == nil {
		t.Fatalf("unexpected command: %#v", command)
	}
	glyph := command.Glyph
	if glyph.FontResource != "FInvisible" || glyph.CID != 37 || glyph.GID != 12 || glyph.Unicode != "A" || !glyph.HasUnicode {
		t.Fatalf("glyph identity metadata was not preserved: %#v", glyph)
	}
	if glyph.FontSize != 11 || glyph.WritingMode != 0 || glyph.RenderingMode != 3 || glyph.Fill || glyph.Stroke {
		t.Fatalf("invisible glyph paint metadata = %#v", glyph)
	}
	if len(glyph.Segments) != 0 {
		t.Fatalf("invisible glyph unexpectedly requires outline segments: %#v", glyph.Segments)
	}
	if len(glyph.Code) != len(code) || glyph.Code[0] != code[0] || glyph.Code[1] != code[1] {
		t.Fatalf("source character code was not copied: %v", glyph.Code)
	}
	code[0] = 0xff
	if glyph.Code[0] != 0 {
		t.Fatal("glyph retained caller-owned character-code storage")
	}
	if command.Bounds.Min != event.DeviceGlyphOrigin || command.Bounds.Max != event.DeviceGlyphOrigin {
		t.Fatalf("invisible glyph bounds = %#v", command.Bounds)
	}
	if command.Transform != transform {
		t.Fatalf("page transform = %#v, want %#v", command.Transform, transform)
	}
}

func TestPageGlyphStrokeStyleTransformsLineMetricsByCTM(t *testing.T) {
	event := TextGlyphEvent{
		CTM: geometry.Matrix{A: 2, D: 3},
		StrokeWidth: 2, LineCap: 1, LineJoin: 2, MiterLimit: 5,
		DashPattern: []float64{4, 2}, DashPhase: 1,
	}
	width, dash, phase, err := pageGlyphStrokeStyle(event)
	if err != nil { t.Fatal(err) }
	if width != 6 || phase != 3 || len(dash) != 2 || dash[0] != 12 || dash[1] != 6 {
		t.Fatalf("transformed stroke metrics = width %g dash %v phase %g", width, dash, phase)
	}
}

func TestPageGlyphStrokeStyleRejectsOverflow(t *testing.T) {
	event := TextGlyphEvent{
		CTM: geometry.Matrix{A: 1e308, D: 1},
		StrokeWidth: 10,
	}
	if _, _, _, err := pageGlyphStrokeStyle(event); err == nil {
		t.Fatal("expected transformed stroke width overflow to be rejected")
	}
}

func TestAppendTextClipCommandCreatesDeferredClipPath(t *testing.T) {
	contours := []display.Contour{
		{Points: []geometry.Point{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10}}, Closed: true},
		{Points: []geometry.Point{{X: 20, Y: 20}, {X: 30, Y: 20}, {X: 30, Y: 30}}, Closed: true},
	}
	bounds := geometry.Rect{Min: geometry.Point{X: 0, Y: 0}, Max: geometry.Point{X: 30, Y: 30}}
	transform := geometry.Matrix{A: 2, D: 2, E: 5, F: 7}
	list := &display.List{}
	appendTextClipCommand(list, contours, bounds, transform, 42)
	if list.Len() != 1 {
		t.Fatalf("command count = %d, want 1", list.Len())
	}
	command := list.Commands[0]
	if command.Kind != display.KindPath || command.Path == nil || !command.Path.Clip || !command.Path.TextClip {
		t.Fatalf("text clip command = %#v", command)
	}
	if command.Path.ClipEvenOdd || len(command.Path.Contours) != 2 {
		t.Fatalf("text clip winding/contours = %#v", command.Path)
	}
	if command.Bounds != bounds || command.Transform != transform || command.ContentOffset != 42 {
		t.Fatalf("clip bounds/transform/offset = %#v / %#v / %d", command.Bounds, command.Transform, command.ContentOffset)
	}
}

func TestSaturatingSegmentCountAdd(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	for _, tc := range []struct {
		name string
		count, added, want int
	}{
		{name: "zero", count: 0, added: 0, want: 0},
		{name: "exact maximum", count: maxInt - 1, added: 1, want: maxInt},
		{name: "overflow", count: maxInt, added: 1, want: maxInt},
		{name: "negative count", count: -1, added: 0, want: maxInt},
		{name: "negative addition", count: 0, added: -1, want: maxInt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := saturatingSegmentCountAdd(tc.count, tc.added); got != tc.want {
				t.Fatalf("saturatingSegmentCountAdd(%d, %d) = %d, want %d", tc.count, tc.added, got, tc.want)
			}
		})
	}
}

func TestDisplayContourSegmentCountIncludesImplicitClosure(t *testing.T) {
	contours := []display.Contour{
		{Points: []geometry.Point{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}}, Closed: true},
		{Points: []geometry.Point{{X: 2, Y: 2}, {X: 3, Y: 2}}, Closed: false},
	}
	if got := displayContourSegmentCount(contours); got != 4 {
		t.Fatalf("segment count = %d, want 4", got)
	}
}

func TestMergePageDisplayListsUsesHierarchicalFormPaintOrder(t *testing.T) {
	parentBefore := &display.List{Commands: []display.Command{{Kind: display.KindPath, ContentOffset: 12, PaintOrder: []int{12, 3}}}}
	formImage := &display.List{Commands: []display.Command{{Kind: display.KindImage, ContentOffset: 12, PaintOrder: []int{12, 8, 2}}}}
	childPath := &display.List{Commands: []display.Command{{Kind: display.KindPath, ContentOffset: 12, PaintOrder: []int{12, 8, 5}}}}
	parentAfter := &display.List{Commands: []display.Command{{Kind: display.KindPath, ContentOffset: 12, PaintOrder: []int{12, 20}}}}
	got := mergePageDisplayLists(parentAfter, childPath, formImage, parentBefore)
	want := []display.Kind{display.KindPath, display.KindImage, display.KindPath, display.KindPath}
	for i, kind := range want {
		if got.Commands[i].Kind != kind {
			t.Fatalf("command %d kind = %v, want %v (order keys: %v)", i, got.Commands[i].Kind, kind, got.Commands[i].PaintOrder)
		}
	}
	if got.Commands[0].PaintOrder[1] != 3 || got.Commands[1].PaintOrder[1] != 8 || got.Commands[2].PaintOrder[2] != 5 || got.Commands[3].PaintOrder[1] != 20 {
		t.Fatalf("hierarchical paint order = %#v", got.Commands)
	}
}

func TestApplyCombinedClipStateTracksETAndGraphicsRestore(t *testing.T) {
	triangle := []display.Contour{{Points: []geometry.Point{
		{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10},
	}, Closed: true}}
	commands := []display.Command{
		{Kind: display.KindText, ContentOffset: 10, Glyph: &display.Glyph{}},
		{Kind: display.KindPath, ContentOffset: 20, Path: &display.Path{Clip: true, Contours: cloneDisplayContours(triangle)}},
		{Kind: display.KindText, ContentOffset: 25, Glyph: &display.Glyph{}},
		{Kind: display.KindPath, ContentOffset: 40, Path: &display.Path{Clip: true, TextClip: true, Contours: cloneDisplayContours(triangle)}},
		{Kind: display.KindText, ContentOffset: 45, Glyph: &display.Glyph{}},
		{Kind: display.KindPath, ContentOffset: 55, Path: &display.Path{}},
	}
	operations := []ContentOperation{
		{Name: "q", Offset: 30},
		{Name: "Q", Offset: 50},
	}
	if err := applyCombinedClipState(commands, operations, nil, 8, 0); err != nil {
		t.Fatal(err)
	}
	if len(commands[0].Glyph.ActiveClips) != 0 || len(commands[1].Path.ActiveClips) != 0 {
		t.Fatal("a clip affected its own path command or an earlier glyph")
	}
	if len(commands[2].Glyph.ActiveClips) != 1 {
		t.Fatalf("first post-ET glyph clip count = %d, want 1", len(commands[2].Glyph.ActiveClips))
	}
	if len(commands[3].Path.ActiveClips) != 1 {
		t.Fatalf("second clip command should inherit outer clip, got %d", len(commands[3].Path.ActiveClips))
	}
	if len(commands[4].Glyph.ActiveClips) != 2 {
		t.Fatalf("nested text clip count = %d, want 2", len(commands[4].Glyph.ActiveClips))
	}
	if len(commands[5].Path.ActiveClips) != 1 {
		t.Fatalf("Q did not restore outer text clip: %d", len(commands[5].Path.ActiveClips))
	}
	commands[1].Path.Contours[0].Points[0].X = 999
	if commands[2].Glyph.ActiveClips[0].Contours[0].Points[0].X != 0 {
		t.Fatal("glyph active clip aliases the source clipping command")
	}
}

func TestApplyCombinedClipStateRestoresPageTraceClipsAcrossGraphicsState(t *testing.T) {
	triangleAt := func(x float64) []PathSegment {
		return []PathSegment{
			{Kind: PathMove, Points: [3]geometry.Point{{X: x, Y: 0}}},
			{Kind: PathLine, Points: [3]geometry.Point{{X: x + 10, Y: 0}}},
			{Kind: PathLine, Points: [3]geometry.Point{{X: x + 10, Y: 10}}},
			{Kind: PathClose},
		}
	}
	commands := []display.Command{{
		Kind: display.KindText, ContentOffset: 60, Glyph: &display.Glyph{},
	}}
	operations := []ContentOperation{
		{Name: "q", Offset: 20},
		{Name: "Q", Offset: 50},
	}
	pagePaths := []PathPaint{
		{Offset: 10, Clip: true, Segments: triangleAt(0)},
		{Offset: 30, Clip: true, Segments: triangleAt(20)},
	}
	if err := applyCombinedClipState(commands, operations, pagePaths, 8, 16); err != nil {
		t.Fatalf("replay page clipping state: %v", err)
	}
	clips := commands[0].Glyph.ActiveClips
	if len(clips) != 1 {
		t.Fatalf("post-Q page clip count = %d, want restored outer clip only", len(clips))
	}
	if len(clips[0].Contours) != 1 || clips[0].Contours[0].Points[0].X != 0 {
		t.Fatalf("Q did not restore the pre-q page clip: %+v", clips[0])
	}
}

func TestMergePageDisplayListsOrdersTextClipAtTextObjectEnd(t *testing.T) {
	pathBeforeText := &display.List{Commands: []display.Command{
		{Kind: display.KindPath, ContentOffset: 5},
		{Kind: display.KindPath, ContentOffset: 40},
	}}
	text := &display.List{Commands: []display.Command{
		{Kind: display.KindText, ContentOffset: 10},
		{Kind: display.KindPath, ContentOffset: 30, Path: &display.Path{Clip: true, TextClip: true}},
		{Kind: display.KindText, ContentOffset: 35},
	}}
	got := mergePageDisplayLists(pathBeforeText, text)
	want := []int{5, 10, 30, 35, 40}
	if len(got.Commands) != len(want) {
		t.Fatalf("merged command count = %d, want %d", len(got.Commands), len(want))
	}
	for i, offset := range want {
		if got.Commands[i].ContentOffset != offset {
			t.Fatalf("command %d offset = %d, want %d", i, got.Commands[i].ContentOffset, offset)
		}
	}
	if got.Commands[2].Path == nil || !got.Commands[2].Path.Clip {
		t.Fatalf("deferred text clip was not retained in merged stream: %#v", got.Commands[2])
	}
}

func TestMergePageDisplayListsPreservesEqualOffsetOrder(t *testing.T) {
	first := &display.List{Commands: []display.Command{
		{Kind: display.KindText, ContentOffset: 10, SourceObject: 1},
		{Kind: display.KindText, ContentOffset: 10, SourceObject: 2},
	}}
	second := &display.List{Commands: []display.Command{
		{Kind: display.KindPath, ContentOffset: 10, SourceObject: 3},
	}}
	got := mergePageDisplayLists(first, second)
	if len(got.Commands) != 3 || got.Commands[0].SourceObject != 1 ||
		got.Commands[1].SourceObject != 2 || got.Commands[2].SourceObject != 3 {
		t.Fatalf("stable equal-offset merge order = %#v", got.Commands)
	}
}



func TestBuildPageTextDisplayListRendersEmbeddedSimpleTrueTypeGlyph(t *testing.T) {
	data := simpleFontProgramPDF(minimalSimpleFontTrueTypeProgram(), "TrueType")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	list, err := doc.BuildPageTextDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 128)
	if err != nil { t.Fatal(err) }
	if list.Len() != 1 { t.Fatalf("display command count = %d, want 1", list.Len()) }
	command := list.Commands[0]
	if command.Kind != display.KindText || command.Glyph == nil { t.Fatalf("unexpected display command: %+v", command) }
	glyph := command.Glyph
	if glyph.GID != 1 || len(glyph.Code) != 1 || glyph.Code[0] != 'A' || glyph.Unicode != "A" || !glyph.HasUnicode {
		t.Fatalf("simple-font glyph identity = %+v", glyph)
	}
	if len(glyph.Segments) == 0 { t.Fatal("embedded simple TrueType outline was not added to the display list") }
	if command.Bounds.Min.X != 0 || command.Bounds.Min.Y != 0 || command.Bounds.Max.X != 1.2 || command.Bounds.Max.Y != 1.2 {
		t.Fatalf("font-size-scaled glyph bounds = %+v, want [0,0]-[1.2,1.2]", command.Bounds)
	}
}


func TestBuildFormTextDisplayListAcceptsEmptyFormAndValidatesOwnership(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] >>", []byte("q Q"))
	first, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer first.Close()
	form, err := first.ParsePageFormXObject(0, "Fm1", ContentParseOptions{})
	if err != nil { t.Fatal(err) }

	caller := geometry.Matrix{A: 2, D: 3, E: 4, F: 5}
	list, err := first.BuildFormTextDisplayList(form, caller, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 128)
	if err != nil { t.Fatal(err) }
	if list == nil || list.Len() != 0 {
		t.Fatalf("empty Form text display list = %#v, want an empty list", list)
	}

	invalid := geometry.Matrix{A: math.Inf(1), D: 1}
	if _, err := first.BuildFormTextDisplayList(form, invalid, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 128); err == nil {
		t.Fatal("expected non-finite caller transform to be rejected")
	}

	second, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer second.Close()
	if _, err := second.BuildFormTextDisplayList(form, geometry.Identity(), PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 128); err == nil {
		t.Fatal("expected foreign Form to be rejected")
	}
}

func TestBuildFormTextDisplayListPreservesInvisibleGlyphAndBBoxClip(t *testing.T) {
	fontObject := []byte("6 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /FormSans /FirstChar 65 /LastChar 65 /Widths [625] >>\nendobj\n")
	payload := []byte("BT /FForm 10 Tf 3 Tr 1 0 0 1 3 4 Tm (A) Tj ET")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 20 20] /Resources << /Font << /FForm 6 0 R >> >>",
		payload, fontObject)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	form, err := doc.ParsePageFormXObject(0, "Fm1", ContentParseOptions{})
	if err != nil { t.Fatal(err) }

	caller := geometry.Matrix{A: 2, D: 3, E: 10, F: 20}
	list, err := doc.BuildFormTextDisplayList(form, caller, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 128)
	if err != nil { t.Fatal(err) }
	if list.Len() != 1 { t.Fatalf("Form text command count = %d, want 1", list.Len()) }
	command := list.Commands[0]
	if command.Kind != display.KindText || command.Glyph == nil || command.Glyph.RenderingMode != 3 {
		t.Fatalf("unexpected invisible Form glyph command: %+v", command)
	}
	if len(command.Glyph.ActiveClips) != 1 {
		t.Fatalf("Form BBox clip count = %d, want 1", len(command.Glyph.ActiveClips))
	}
	clip := command.Glyph.ActiveClips[0]
	if len(clip.Contours) != 1 || len(clip.Contours[0].Points) != 4 {
		t.Fatalf("Form BBox clip geometry = %+v", clip)
	}
	want := []geometry.Point{{X: 10, Y: 20}, {X: 50, Y: 20}, {X: 50, Y: 80}, {X: 10, Y: 80}}
	for i, point := range want {
		if clip.Contours[0].Points[i] != point {
			t.Fatalf("Form BBox clip point %d = %#v, want %#v", i, clip.Contours[0].Points[i], point)
		}
	}
}

func TestAppendInvisibleTextCommandPreservesSimpleFontMetadata(t *testing.T) {
	event := TextGlyphEvent{
		FontResource: "FSimple", HasSimpleGlyph: true,
		SimpleGlyph: font.SimpleFontGlyph{Code: 'A', Unicode: "A", HasUnicode: true, GlyphID: 7, HasGlyphID: true},
		FontSize: 12, RenderingMode: 3, DeviceGlyphOrigin: geometry.Point{X: 4, Y: 5},
	}
	list := &display.List{}
	appendInvisibleTextCommand(list, event, geometry.Identity())
	if list.Len() != 1 || list.Commands[0].Glyph == nil { t.Fatalf("unexpected invisible command: %+v", list) }
	glyph := list.Commands[0].Glyph
	if glyph.GID != 7 || glyph.CID != 0 || glyph.Unicode != "A" || !glyph.HasUnicode || len(glyph.Code) != 1 || glyph.Code[0] != 'A' {
		t.Fatalf("simple-font invisible glyph metadata = %+v", glyph)
	}
	if len(glyph.Segments) != 0 || glyph.Fill || glyph.Stroke { t.Fatalf("invisible simple glyph unexpectedly paints: %+v", glyph) }
}


func TestApplyCombinedClipStateCapturesClipsForImages(t *testing.T) {
	triangle := []display.Contour{{Points: []geometry.Point{
		{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10},
	}, Closed: true}}
	commands := []display.Command{
		{Kind: display.KindPath, ContentOffset: 10, Path: &display.Path{Clip: true, Contours: cloneDisplayContours(triangle)}},
		{Kind: display.KindImage, ContentOffset: 20, Image: &display.RGBAImage{}},
	}
	pageClip := PathPaint{Offset: 10, Clip: true, Segments: []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 10}}},
		{Kind: PathClose},
	}}
	if err := applyCombinedClipState(commands, nil, []PathPaint{pageClip}, 8, 0); err != nil { t.Fatal(err) }
	if len(commands[1].ActiveClips) != 1 || len(commands[1].ActiveClips[0].Contours) != 1 {
		t.Fatalf("image active clips = %+v", commands[1].ActiveClips)
	}
}


func TestApplyCombinedClipStatePreservesFormImageClips(t *testing.T) {
	pageClipContour := display.Contour{
		Points: []geometry.Point{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10}, {X: 0, Y: 10}},
		Closed: true,
	}
	formClip := display.ClipRegion{Contours: []display.Contour{{
		Points: []geometry.Point{{X: 20, Y: 20}, {X: 30, Y: 20}, {X: 30, Y: 30}, {X: 20, Y: 30}},
		Closed: true,
	}}}
	commands := []display.Command{
		{
			Kind: display.KindPath,
			ContentOffset: 1,
			Path: &display.Path{
				Contours: []display.Contour{pageClipContour},
			},
		},
		{
			Kind: display.KindImage,
			ContentOffset: 20,
			PreserveActiveClips: true,
			ActiveClips: []display.ClipRegion{formClip},
		},
	}
	pageClipPaint := PathPaint{Offset: 10, Clip: true, Segments: []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 10}}},
		{Kind: PathClose},
	}}
	if err := applyCombinedClipState(commands, nil, []PathPaint{pageClipPaint}, 0, 0); err != nil {
		t.Fatal(err)
	}
	got := commands[1].ActiveClips
	if len(got) != 2 {
		t.Fatalf("image active clip count = %d, want page and Form clips", len(got))
	}
	if len(got[0].Contours) != 1 || len(got[0].Contours[0].Points) != 3 ||
		!got[0].Contours[0].Closed ||
		got[0].Contours[0].Points[0] != (geometry.Point{X: 0, Y: 0}) {
		t.Fatalf("page clip was not prepended: %+v", got[0])
	}
	if len(got[1].Contours) != 1 || len(got[1].Contours[0].Points) != 4 ||
		got[1].Contours[0].Points[0] != (geometry.Point{X: 20, Y: 20}) {
		t.Fatalf("Form clip was not preserved: %+v", got[1])
	}
}

func TestFormBBoxSnapshotBudgetFits(t *testing.T) {
	for _, tc := range []struct {
		name string
		used, bbox, copies, limit int
		want bool
	}{
		{name: "exact", used: 4, bbox: 2, copies: 3, limit: 10, want: true},
		{name: "one over", used: 4, bbox: 3, copies: 3, limit: 10, want: false},
		{name: "no copies", used: 10, bbox: 100, copies: 0, limit: 10, want: true},
		{name: "used over", used: 11, bbox: 0, copies: 1, limit: 10, want: false},
		{name: "negative", used: 0, bbox: -1, copies: 1, limit: 10, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := formBBoxSnapshotBudgetFits(tc.used, tc.bbox, tc.copies, tc.limit); got != tc.want {
				t.Fatalf("formBBoxSnapshotBudgetFits(%d, %d, %d, %d) = %v, want %v", tc.used, tc.bbox, tc.copies, tc.limit, got, tc.want)
			}
		})
	}
}

func TestDisplayListRetainedGeometrySegmentCount(t *testing.T) {
	triangle := []display.Contour{{Points: []geometry.Point{
		{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1},
	}, Closed: true}}
	list := &display.List{Commands: []display.Command{
		{Kind: display.KindText, Glyph: &display.Glyph{Segments: make([]display.GlyphSegment, 3), ActiveClips: []display.ClipRegion{{Contours: cloneDisplayContours(triangle)}}}},
		{Kind: display.KindPath, Path: &display.Path{Contours: cloneDisplayContours(triangle)}},
	}}
	got, err := displayListRetainedGeometrySegmentCount(list)
	if err != nil || got != 9 {
		t.Fatalf("retained geometry count = (%d, %v), want (9, nil)", got, err)
	}
	if got, err := displayListRetainedGeometrySegmentCount(nil); err != nil || got != 0 {
		t.Fatalf("nil list count = (%d, %v), want (0, nil)", got, err)
	}
}

func TestValidateCombinedDisplayListSegmentBudgetAggregatesCommandsAndClips(t *testing.T) {
	triangle := []display.Contour{{Points: []geometry.Point{
		{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1},
	}, Closed: true}}
	list := &display.List{Commands: []display.Command{
		{Kind: display.KindPath, Path: &display.Path{
			Contours: cloneDisplayContours(triangle),
			ActiveClips: []display.ClipRegion{{Contours: cloneDisplayContours(triangle)}},
		}},
		{Kind: display.KindText, Glyph: &display.Glyph{
			Segments: []display.GlyphSegment{{}, {}},
			ActiveClips: []display.ClipRegion{{Contours: cloneDisplayContours(triangle)}},
		}},
		{Kind: display.KindImage, ActiveClips: []display.ClipRegion{{Contours: cloneDisplayContours(triangle)}}},
	}}
	// Path (3) + path clip (3) + glyph (2) + glyph clip (3) + image clip (3).
	if err := validateCombinedDisplayListSegmentBudget(list, 14); err != nil {
		t.Fatalf("exact aggregate budget rejected: %v", err)
	}
	if err := validateCombinedDisplayListSegmentBudget(list, 13); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("one-under aggregate budget error = %v, want ErrResourceLimit", err)
	}
}

func TestValidateCombinedDisplayListSegmentBudgetCountsRepeatedFormBBoxSnapshots(t *testing.T) {
	triangle := []display.Contour{{Points: []geometry.Point{
		{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1},
	}, Closed: true}}
	bbox := display.ClipRegion{Contours: cloneDisplayContours(triangle)}
	list := &display.List{Commands: []display.Command{
		{Kind: display.KindText, Glyph: &display.Glyph{ActiveClips: []display.ClipRegion{bbox}}},
		{Kind: display.KindText, Glyph: &display.Glyph{ActiveClips: []display.ClipRegion{bbox}}},
	}}
	// Each paint command owns a separate BBox snapshot: 3 + 3 segments.
	if err := validateCombinedDisplayListSegmentBudget(list, 6); err != nil {
		t.Fatalf("exact repeated Form BBox snapshot budget rejected: %v", err)
	}
	if err := validateCombinedDisplayListSegmentBudget(list, 5); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("one-under repeated Form BBox snapshot budget error = %v, want ErrResourceLimit", err)
	}
}

func TestValidateCombinedDisplayListSegmentBudgetDefaultsAndRejectsNegative(t *testing.T) {
	if err := validateCombinedDisplayListSegmentBudget(&display.List{}, 0); err != nil {
		t.Fatalf("zero/default budget rejected empty list: %v", err)
	}
	if err := validateCombinedDisplayListSegmentBudget(&display.List{}, -1); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("negative budget error = %v, want ErrInvalidInput", err)
	}
}

func TestCombinedDisplayListSegmentBudgetIncludesReplayedPageClips(t *testing.T) {
	triangle := []display.Contour{{Points: []geometry.Point{
		{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10},
	}, Closed: true}}
	commands := []display.Command{
		{Kind: display.KindPath, ContentOffset: 10, Path: &display.Path{
			Clip: true, Contours: cloneDisplayContours(triangle),
		}},
		{Kind: display.KindImage, ContentOffset: 20},
	}
	pageClip := PathPaint{Offset: 10, Clip: true, Segments: []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 10}}},
		{Kind: PathClose},
	}}
	if err := applyCombinedClipState(commands, nil, []PathPaint{pageClip}, 8, 8); err != nil {
		t.Fatalf("replay page clipping state: %v", err)
	}
	// The clipping path contributes three segments, and its retained copy on
	// the following image command contributes another three. The PathPaint
	// trace and visible path command describe the same clip event at offset 10.
	list := &display.List{Commands: commands}
	if err := validateCombinedDisplayListSegmentBudget(list, 6); err != nil {
		t.Fatalf("exact budget including replayed page clip rejected: %v", err)
	}
	if err := validateCombinedDisplayListSegmentBudget(list, 5); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("budget excluding one inherited clip segment = %v, want ErrResourceLimit", err)
	}
}

func TestApplyCombinedClipStateBoundsRetainedClipSnapshotsDuringReplay(t *testing.T) {
	triangle := []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 10}}},
		{Kind: PathClose},
	}
	pageClips := []PathPaint{{Offset: 1, Clip: true, Segments: triangle}}
	commands := []display.Command{
		{Kind: display.KindImage, ContentOffset: 10},
		{Kind: display.KindImage, ContentOffset: 20},
	}
	if err := applyCombinedClipState(commands, nil, pageClips, 8, 5); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("second retained clip snapshot error = %v, want ErrResourceLimit", err)
	}
	if len(commands[0].ActiveClips) != 1 {
		t.Fatalf("first image clip snapshot count = %d, want 1", len(commands[0].ActiveClips))
	}
	if len(commands[1].ActiveClips) != 0 {
		t.Fatalf("over-budget second image was partially assigned %d clips", len(commands[1].ActiveClips))
	}
}

func TestApplyCombinedClipStateBoundsAccumulatedActiveClips(t *testing.T) {
	triangle := []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 10}}},
		{Kind: PathClose},
	}
	pageClips := []PathPaint{
		{Offset: 1, Clip: true, Segments: triangle},
		{Offset: 2, Clip: true, Segments: triangle},
	}
	commands := []display.Command{{Kind: display.KindImage, ContentOffset: 10}}
	if err := applyCombinedClipState(commands, nil, pageClips, 8, 5); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("accumulated active clips error = %v, want ErrResourceLimit", err)
	}
	if len(commands[0].ActiveClips) != 0 {
		t.Fatalf("over-budget image was assigned %d active clips", len(commands[0].ActiveClips))
	}
}


func TestApplyCombinedClipStateNestedGraphicsSnapshotBudgetTracksLiveStack(t *testing.T) {
	triangle := []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 10}}},
		{Kind: PathClose},
	}
	pageClips := []PathPaint{{Offset: 1, Clip: true, Segments: triangle}}
	operations := []ContentOperation{
		{Name: "q", Offset: 10},
		{Name: "q", Offset: 20},
		{Name: "Q", Offset: 40},
		{Name: "Q", Offset: 60},
	}
	commands := []display.Command{
		{Kind: display.KindImage, ContentOffset: 30},
		{Kind: display.KindImage, ContentOffset: 50},
		{Kind: display.KindImage, ContentOffset: 70},
	}
	// Peak retained geometry is two live q-stack copies plus the first
	// command snapshot: three triangles, each with three flattened edges.
	if err := applyCombinedClipState(commands, operations, pageClips, 8, 9); err != nil {
		t.Fatalf("exact nested snapshot budget rejected: %v", err)
	}
	for i := range commands {
		if got := len(commands[i].ActiveClips); got != 1 {
			t.Fatalf("command %d clip count = %d, want 1", i, got)
		}
	}
	commands = []display.Command{
		{Kind: display.KindImage, ContentOffset: 30},
		{Kind: display.KindImage, ContentOffset: 50},
		{Kind: display.KindImage, ContentOffset: 70},
	}
	if err := applyCombinedClipState(commands, operations, pageClips, 8, 8); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("one-under nested snapshot budget error = %v, want ErrResourceLimit", err)
	}
}

func TestApplyCombinedClipStateReleasesRestoredGraphicsSnapshotBudget(t *testing.T) {
	triangle := []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 10}}},
		{Kind: PathClose},
	}
	pageClips := []PathPaint{{Offset: 1, Clip: true, Segments: triangle}}
	operations := []ContentOperation{
		{Name: "q", Offset: 10}, {Name: "Q", Offset: 11},
		{Name: "q", Offset: 12}, {Name: "Q", Offset: 13},
	}
	commands := []display.Command{
		{Kind: display.KindImage, ContentOffset: 20},
		{Kind: display.KindImage, ContentOffset: 21},
	}
	// Each q-stack snapshot is live only until its matching Q. With a budget
	// for one retained snapshot plus one command snapshot, sequential pairs
	// must not accumulate historical q-stack charges.
	if err := applyCombinedClipState(commands, operations, pageClips, 8, 6); err != nil {
		t.Fatalf("sequential q/Q snapshots exhausted released budget: %v", err)
	}
	for i := range commands {
		if got := len(commands[i].ActiveClips); got != 1 {
			t.Fatalf("command %d clip count = %d, want 1", i, got)
		}
	}
}

func TestClipSegmentBudgetFits(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	tests := []struct {
		name string
		active, retained, added, limit int
		want bool
	}{
		{name: "empty", limit: 0, want: true},
		{name: "exact limit", active: 3, retained: 2, added: 2, limit: 7, want: true},
		{name: "active and retained exact", active: 3, retained: 4, limit: 7, want: true},
		{name: "added exceeds remainder", active: 3, retained: 3, added: 2, limit: 7},
		{name: "active exceeds limit", active: 8, limit: 7},
		{name: "negative active", active: -1, limit: 7},
		{name: "negative retained", retained: -1, limit: 7},
		{name: "negative added", added: -1, limit: 7},
		{name: "negative limit", limit: -1},
		{name: "integer maximum exact", active: maxInt, limit: maxInt, want: true},
		{name: "integer maximum plus one", active: maxInt, added: 1, limit: maxInt},
		{name: "retained overflows remaining", active: 1, retained: maxInt, limit: maxInt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clipSegmentBudgetFits(tt.active, tt.retained, tt.added, tt.limit); got != tt.want {
				t.Fatalf("clipSegmentBudgetFits(%d, %d, %d, %d) = %v, want %v",
					tt.active, tt.retained, tt.added, tt.limit, got, tt.want)
			}
		})
	}
}

func TestApplyCombinedClipStateSharesBudgetBetweenActiveAndSavedClips(t *testing.T) {
	triangle := []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 10}}},
		{Kind: PathClose},
	}
	line := []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{{X: 20, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 30, Y: 0}}},
	}
	pageClips := []PathPaint{
		{Offset: 1, Clip: true, Segments: triangle},
		{Offset: 20, Clip: true, Segments: line},
	}
	operations := []ContentOperation{
		{Name: "q", Offset: 10},
		{Name: "Q", Offset: 30},
	}
	commands := []display.Command{{Kind: display.KindImage, ContentOffset: 40}}

	// While q is active, the saved triangle (3 edges) and the current
	// triangle-plus-line clip stack (5 edges) coexist. Each category is
	// individually within 7. The q snapshot peak is 6 and fits, but adding the
	// second active clip raises the combined peak to 8 and must be rejected.
	if err := applyCombinedClipState(commands, operations, pageClips, 8, 7); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("active plus saved clip peak = %v, want ErrResourceLimit", err)
	}
	if len(commands[0].ActiveClips) != 0 {
		t.Fatalf("over-budget image was assigned %d active clips", len(commands[0].ActiveClips))
	}
}

func TestApplyCombinedClipStateChargesGraphicsStackClipCopies(t *testing.T) {
	triangle := []PathSegment{
		{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 0}}},
		{Kind: PathLine, Points: [3]geometry.Point{{X: 10, Y: 10}}},
		{Kind: PathClose},
	}
	pageClips := []PathPaint{{Offset: 1, Clip: true, Segments: triangle}}
	operations := []ContentOperation{{Name: "q", Offset: 10}}
	commands := []display.Command{{Kind: display.KindImage, ContentOffset: 20}}
	// The active clip is copied into the q-stack and then into the image's
	// command snapshot. Both retained copies share the same aggregate budget.
	if err := applyCombinedClipState(commands, operations, pageClips, 8, 5); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("q-stack plus command snapshot error = %v, want ErrResourceLimit", err)
	}
	if len(commands[0].ActiveClips) != 0 {
		t.Fatalf("over-budget image was assigned %d clips", len(commands[0].ActiveClips))
	}
}

func TestDisplayClipRegionsSegmentCountIncludesClosedEdges(t *testing.T) {
	regions := []display.ClipRegion{{Contours: []display.Contour{
		{Points: []geometry.Point{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}}, Closed: true},
		{Points: []geometry.Point{{X: 2, Y: 2}, {X: 3, Y: 2}}, Closed: false},
	}}}
	if got := displayClipRegionsSegmentCount(regions); got != 4 {
		t.Fatalf("clip segment count = %d, want 4", got)
	}
}

func TestEffectiveCombinedDisplayListSegmentBudgetUsesSharedDefault(t *testing.T) {
	if got := effectiveCombinedDisplayListSegmentBudget(0); got != 1<<16 {
		t.Fatalf("default combined segment budget = %d, want %d", got, 1<<16)
	}
	for _, requested := range []int{1, 17, 1 << 20} {
		if got := effectiveCombinedDisplayListSegmentBudget(requested); got != requested {
			t.Fatalf("explicit combined segment budget %d became %d", requested, got)
		}
	}
}

func TestRemainingFormTextGeometryBudgetAccountsForLiveSnapshots(t *testing.T) {
	remaining, err := remainingFormTextGeometryBudget(4, 2, 1, 10)
	if err != nil || remaining != 3 {
		t.Fatalf("remaining budget = (%d, %v), want (3, nil)", remaining, err)
	}
	remaining, err = remainingFormTextGeometryBudget(4, 3, 3, 10)
	if err != nil || remaining != 0 {
		t.Fatalf("exhausted budget = (%d, %v), want (0, nil)", remaining, err)
	}
	if _, err := remainingFormTextGeometryBudget(4, 3, 4, 10); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("over-budget working snapshot error = %v, want ErrResourceLimit", err)
	}
	if _, err := remainingFormTextGeometryBudget(0, 0, -1, 10); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("negative working snapshot error = %v, want ErrInvalidInput", err)
	}
}

func TestFlattenTextClipGlyphAllowsEmptyOutlineAtExhaustedBudget(t *testing.T) {
	glyph := &display.Glyph{Clip: true}
	path, segments, err := flattenTextClipGlyph(glyph, 0)
	if err != nil || path != nil || segments != 0 {
		t.Fatalf("empty glyph flatten = (%v, %d, %v), want (nil, 0, nil)", path, segments, err)
	}
}

func TestFlattenTextClipGlyphClassifiesCurveBudgetExhaustion(t *testing.T) {
	glyph := &display.Glyph{Clip: true, Segments: []display.GlyphSegment{
		{Kind: display.GlyphMove, End: geometry.Point{X: 0, Y: 0}},
		{Kind: display.GlyphQuadratic, Control: geometry.Point{X: 50, Y: 100}, End: geometry.Point{X: 100, Y: 0}},
		{Kind: display.GlyphClose},
	}}
	if _, _, err := flattenTextClipGlyph(glyph, 2); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("curve budget exhaustion error = %v, want ErrResourceLimit", err)
	}
}

func TestFlattenTextClipGlyphRejectsNonEmptyOutlineWithoutBudget(t *testing.T) {
	glyph := &display.Glyph{Clip: true, Segments: []display.GlyphSegment{
		{Kind: display.GlyphMove, End: geometry.Point{X: 0, Y: 0}},
		{Kind: display.GlyphLine, End: geometry.Point{X: 1, Y: 0}},
		{Kind: display.GlyphLine, End: geometry.Point{X: 0, Y: 1}},
		{Kind: display.GlyphClose},
	}}
	if _, _, err := flattenTextClipGlyph(glyph, 0); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("non-empty glyph with exhausted budget error = %v, want ErrResourceLimit", err)
	}
	path, segments, err := flattenTextClipGlyph(glyph, 3)
	if err != nil || path == nil || segments != 3 {
		t.Fatalf("triangle glyph flatten = (%v, %d, %v), want non-nil path, 3, nil", path, segments, err)
	}
}

func TestConsumeTextDisplayGeometryBudgetAggregatesGlyphAndClipGeometry(t *testing.T) {
	usedClip, err := consumeTextDisplayGeometryBudget(6, 0, 0, 10)
	if err != nil || usedClip != 0 { t.Fatalf("glyph allocation = (%d, %v), want (0, nil)", usedClip, err) }
	usedClip, err = consumeTextDisplayGeometryBudget(6, usedClip, 4, 10)
	if err != nil || usedClip != 4 { t.Fatalf("clip allocation at exact aggregate budget = (%d, %v), want (4, nil)", usedClip, err) }
	if _, err := consumeTextDisplayGeometryBudget(6, usedClip, 1, 10); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("one-over aggregate geometry error = %v, want ErrResourceLimit", err)
	}
	if _, err := consumeTextDisplayGeometryBudget(7, 0, 4, 10); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("combined glyph/clip geometry over budget error = %v, want ErrResourceLimit", err)
	}
	if _, err := consumeTextDisplayGeometryBudget(-1, 0, 1, 10); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("negative retained geometry error = %v, want ErrInvalidInput", err)
	}
}

func TestConsumeFormTextClipSnapshotBudgetIncludesActiveWorkingCopies(t *testing.T) {
	used, err := consumeFormTextClipSnapshotBudget(2, 1, 2, 1, 6)
	if err != nil || used != 2 {
		t.Fatalf("working + emitted + added clip budget = (%d, %v), want (2, nil)", used, err)
	}
	if _, err := consumeFormTextClipSnapshotBudget(2, 1, 2, 2, 6); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("working clip snapshot one-over budget error = %v, want ErrResourceLimit", err)
	}
	if _, err := consumeFormTextClipSnapshotBudget(0, 0, -1, 0, 10); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("negative working clip count error = %v, want ErrInvalidInput", err)
	}
}

func TestFormTextCommandRetainedClipSegmentCountIncludesNestedSnapshots(t *testing.T) {
	triangle := []display.Contour{{Points: []geometry.Point{
		{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1},
	}, Closed: true}}
	active := []display.ClipRegion{{Contours: cloneDisplayContours(triangle)}}
	glyphCommand := display.Command{Kind: display.KindText, Glyph: &display.Glyph{ActiveClips: active}}
	glyphClipSegments := formTextCommandRetainedClipSegmentCount(glyphCommand)
	if glyphClipSegments != 3 {
		t.Fatalf("glyph command retained clip segments = %d, want 3", glyphClipSegments)
	}
	usedClip, err := consumeTextDisplayGeometryBudget(0, 0, glyphClipSegments, 5)
	if err != nil || usedClip != 3 {
		t.Fatalf("first nested Form clip snapshot budget = (%d, %v), want (3, nil)", usedClip, err)
	}
	if _, err := consumeTextDisplayGeometryBudget(0, usedClip, glyphClipSegments, 5); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("repeated nested Form clip snapshots error = %v, want ErrResourceLimit", err)
	}
	textClipCommand := display.Command{Kind: display.KindPath, Path: &display.Path{
		TextClip: true, Contours: cloneDisplayContours(triangle),
		ActiveClips: []display.ClipRegion{{
			Contours: cloneDisplayContours(triangle),
		}},
	}}
	textClipSegments := formTextCommandRetainedClipSegmentCount(textClipCommand)
	if textClipSegments != 6 {
		t.Fatalf("text clip command retained segments = %d, want 6 (path + active snapshot)", textClipSegments)
	}
	if _, err := consumeTextDisplayGeometryBudget(0, 0, textClipSegments, 5); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("text clip path over-budget error = %v, want ErrResourceLimit", err)
	}
}

func TestConsumeFormGlyphSegmentBudgetSharesLimitAcrossNestedForms(t *testing.T) {
	used, err := consumeFormGlyphSegmentBudget(0, 3, 5)
	if err != nil { t.Fatalf("first Form allocation: %v", err) }
	used, err = consumeFormGlyphSegmentBudget(used, 2, 5)
	if err != nil { t.Fatalf("nested Form exact budget: %v", err) }
	if used != 5 { t.Fatalf("used segments = %d, want 5", used) }
	if _, err := consumeFormGlyphSegmentBudget(used, 1, 5); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("one-over nested Form budget error = %v, want ErrResourceLimit", err)
	}
}

func TestConsumeFormGlyphSegmentBudgetDefaultsAndRejectsInvalidCounts(t *testing.T) {
	used, err := consumeFormGlyphSegmentBudget(0, 1, 0)
	if err != nil || used != 1 { t.Fatalf("default budget result = (%d, %v), want (1, nil)", used, err) }
	if _, err := consumeFormGlyphSegmentBudget(0, -1, 10); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("negative segment count error = %v, want ErrInvalidInput", err)
	}
	if _, err := consumeFormGlyphSegmentBudget(0, 1, -1); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("negative limit error = %v, want ErrInvalidInput", err)
	}
}
