package font

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func makeExpansionFixture(t *testing.T, glyphs ...[]byte) (*SFNT, *TrueTypeLoca) {
	t.Helper()
	if len(glyphs) != 3 { t.Fatalf("fixture requires three glyphs, got %d", len(glyphs)) }
	var total uint32
	locaBytes := make([]byte, 8)
	for i, glyph := range glyphs {
		if total%2 != 0 { t.Fatal("glyph fixture must be two-byte aligned") }
		binary.BigEndian.PutUint16(locaBytes[i*2:i*2+2], uint16(total/2))
		total += uint32(len(glyph))
	}
	binary.BigEndian.PutUint16(locaBytes[6:8], uint16(total/2))
	data, metrics := makeLocaFixture(0, locaBytes, total)
	glyfOffset := uint32(12 + 6*16 + 54 + 32 + 36 + 12 + 8)
	cursor := glyfOffset
	for _, glyph := range glyphs {
		copy(data[cursor:cursor+uint32(len(glyph))], glyph)
		cursor += uint32(len(glyph))
	}
	sfnt, err := ParseSFNT(bytes.NewReader(data), int64(len(data)), SFNTOptions{})
	if err != nil { t.Fatal(err) }
	loca, err := ParseTrueTypeLoca(sfnt, metrics)
	if err != nil { t.Fatal(err) }
	return sfnt, loca
}

func compositeRecord(flags, gid uint16, args []byte, transform []int16) []byte {
	record := make([]byte, 10)
	binary.BigEndian.PutUint16(record[0:2], 0xFFFF)
	binary.BigEndian.PutUint16(record[6:8], 100)
	binary.BigEndian.PutUint16(record[8:10], 100)
	var header [4]byte
	binary.BigEndian.PutUint16(header[0:2], flags)
	binary.BigEndian.PutUint16(header[2:4], gid)
	record = append(record, header[:]...)
	record = append(record, args...)
	for _, value := range transform {
		var raw [2]byte
		binary.BigEndian.PutUint16(raw[:], uint16(value))
		record = append(record, raw[:]...)
	}
	return record
}

func TestExpandTrueTypeGlyphXYTransformAndPath(t *testing.T) {
	child := simpleGlyphFixture()
	parent := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeHaveScale,
		0, []byte{0, 4, 0, 6}, []int16{8192},
	)
	sfnt, loca := makeExpansionFixture(t, child, parent, nil)
	expanded, err := ExpandTrueTypeGlyph(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{})
	if err != nil { t.Fatal(err) }
	want := []TrueTypeGlyphPoint{{X: 4, Y: 6, OnCurve: true}, {X: 9, Y: 11, OnCurve: true}}
	if len(expanded.Points) != len(want) { t.Fatalf("got points %+v", expanded.Points) }
	for i := range want {
		if expanded.Points[i] != want[i] { t.Fatalf("point %d = %+v; want %+v", i, expanded.Points[i], want[i]) }
	}
	if expanded.NumberOfContours != 1 || len(expanded.ContourEnds) != 1 || expanded.ContourEnds[0] != 1 {
		t.Fatalf("unexpected expanded contours: %+v", expanded)
	}
	if _, err := TrueTypeGlyphPath(expanded); err != nil { t.Fatalf("expanded glyph did not enter path conversion: %v", err) }
}

func TestExpandTrueTypeGlyphPointMatching(t *testing.T) {
	child := simpleGlyphFixture()
	first := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore,
		0, []byte{0, 5, 0, 5}, nil,
	)
	second := compositeRecord(
		trueTypeCompositeArgWords,
		0, []byte{0, 1, 0, 0}, nil,
	)
	parent := append(first, second[10:]...)
	sfnt, loca := makeExpansionFixture(t, child, parent, nil)
	expanded, err := ExpandTrueTypeGlyph(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{})
	if err != nil { t.Fatal(err) }
	want := []TrueTypeGlyphPoint{
		{X: 5, Y: 5, OnCurve: true}, {X: 15, Y: 15, OnCurve: true},
		{X: 15, Y: 15, OnCurve: true}, {X: 25, Y: 25, OnCurve: true},
	}
	if len(expanded.Points) != len(want) { t.Fatalf("got %d points; want %d", len(expanded.Points), len(want)) }
	for i := range want {
		if expanded.Points[i] != want[i] { t.Fatalf("point %d = %+v; want %+v", i, expanded.Points[i], want[i]) }
	}
	if len(expanded.ContourEnds) != 2 || expanded.ContourEnds[0] != 1 || expanded.ContourEnds[1] != 3 {
		t.Fatalf("unexpected contour ends: %v", expanded.ContourEnds)
	}
}

func TestExpandTrueTypeGlyphRejectsCyclesAndBudgets(t *testing.T) {
	cycle := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 1, []byte{0, 0, 0, 0}, nil)
	sfnt, loca := makeExpansionFixture(t, nil, cycle, nil)
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{}); err == nil {
		t.Fatal("expected composite cycle rejection")
	}
	childForDepth := simpleGlyphFixture()
	inner := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 0, 0, 0}, nil)
	outer := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 1, []byte{0, 0, 0, 0}, nil)
	sfnt, loca = makeExpansionFixture(t, childForDepth, inner, outer)
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{MaxDepth: 1}); err == nil {
		t.Fatal("expected depth budget rejection")
	}

	child := simpleGlyphFixture()
	parent := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 0, 0, 0}, nil)
	sfnt, loca = makeExpansionFixture(t, child, parent, nil)
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{MaxTotalComponents: 0}); err != nil {
		t.Fatalf("default component budget rejected a single component: %v", err)
	}
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{MaxTotalComponents: 0, MaxTotalPoints: 1}); err == nil {
		t.Fatal("expected total point budget rejection")
	}
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{MaxComponentsPerGlyph: 0, MaxPoints: 1}); err == nil {
		t.Fatal("expected per-glyph point budget rejection")
	}
}


func TestExpandTrueTypeGlyphPointMatchingAfterTransformedComponent(t *testing.T) {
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

	glyph, err := ExpandTrueTypeGlyph(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(glyph.Points) != 4 {
		t.Fatalf("got %d points; want 4", len(glyph.Points))
	}
	if glyph.Points[2] != glyph.Points[1] {
		t.Fatalf("point-matched child point = %+v; parent target = %+v", glyph.Points[2], glyph.Points[1])
	}
	want := []TrueTypeGlyphPoint{
		{X: 0, Y: 0, OnCurve: true},
		{X: 5, Y: 5, OnCurve: true},
		{X: 5, Y: 5, OnCurve: true},
		{X: 10, Y: 10, OnCurve: true},
	}
	for i := range want {
		if glyph.Points[i] != want[i] {
			t.Fatalf("point %d = %+v; want %+v", i, glyph.Points[i], want[i])
		}
	}
	if len(glyph.ContourEnds) != 2 || glyph.ContourEnds[0] != 1 || glyph.ContourEnds[1] != 3 {
		t.Fatalf("unexpected contour endpoints after point matching: %v", glyph.ContourEnds)
	}
}

func assertMalformedCompositeExpansionRejected(t *testing.T, expand func(*SFNT, *TrueTypeLoca, uint16, TrueTypeGlyphExpansionOptions) error) {
	t.Helper()
	child := simpleGlyphFixture()
	first := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore, 0, []byte{0, 0, 0, 0}, nil)
	second := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 0, 0, 0}, nil)
	twoComponents := append(first, second[10:]...)
	cases := []struct {
		name string
		glyph []byte
		opts TrueTypeGlyphExpansionOptions
	}{
		{name: "truncated component header", glyph: append(append([]byte(nil), child[:0]...), []byte{0xFF, 0xFF, 0, 0, 0, 0, 0, 100, 0, 100, 0, 0}...)},
		{name: "truncated word arguments", glyph: compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, nil, nil)},
		{name: "truncated transform", glyph: compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeHaveScale, 0, []byte{0, 0, 0, 0}, nil)},
		{name: "out of range component GID", glyph: compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 9, []byte{0, 0, 0, 0}, nil)},
		{name: "per-glyph component overflow", glyph: twoComponents, opts: TrueTypeGlyphExpansionOptions{MaxComponentsPerGlyph: 1}},
		{name: "truncated instruction length", glyph: compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeHaveInstructions, 0, []byte{0, 0, 0, 0}, nil)},
		{name: "instruction byte limit", glyph: append(compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeHaveInstructions, 0, []byte{0, 0, 0, 0}, nil), 0, 2, 0xAA, 0xBB), opts: TrueTypeGlyphExpansionOptions{MaxInstructionBytes: 1}},
		{name: "non-zero trailing padding", glyph: append(compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 0, 0, 0}, nil), 0, 0x7F)},
		{name: "reserved component flags", glyph: compositeRecord(0x4000|trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 0, 0, 0}, nil)},
		{name: "conflicting transform flags", glyph: compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeHaveScale|trueTypeCompositeHaveMatrix, 0, []byte{0, 0, 0, 0}, nil)},
		{name: "conflicting offset flags", glyph: compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeScaledOffset|trueTypeCompositeUnscaledOffset, 0, []byte{0, 0, 0, 0}, nil)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sfnt, loca := makeExpansionFixture(t, child, tc.glyph, nil)
			if err := expand(sfnt, loca, 1, tc.opts); err == nil {
				t.Fatal("expected malformed composite expansion to be rejected")
			}
		})
	}
}

func TestExpandTrueTypeGlyphRejectsMalformedCompositeRecords(t *testing.T) {
	assertMalformedCompositeExpansionRejected(t, func(sfnt *SFNT, loca *TrueTypeLoca, gid uint16, opts TrueTypeGlyphExpansionOptions) error {
		_, err := ExpandTrueTypeGlyph(sfnt, loca, gid, opts)
		return err
	})
}

func TestExpandTrueTypeGlyphDepthAndPerGlyphComponentBoundaries(t *testing.T) {
	child := simpleGlyphFixture()
	inner := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 0, 0, 0}, nil)
	outer := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 1, []byte{0, 0, 0, 0}, nil)
	sfnt, loca := makeExpansionFixture(t, child, inner, outer)
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{MaxDepth: 2}); err != nil {
		t.Fatalf("exact depth boundary rejected: %v", err)
	}
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{MaxDepth: 1}); err == nil {
		t.Fatal("expected expansion beyond depth boundary to fail")
	}

	first := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore, 0, []byte{0, 0, 0, 0}, nil)
	second := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 0, 0, 0}, nil)
	parent := append(first, second[10:]...)
	sfnt, loca = makeExpansionFixture(t, child, parent, nil)
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{MaxComponentsPerGlyph: 2}); err != nil {
		t.Fatalf("exact per-glyph component boundary rejected: %v", err)
	}
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{MaxComponentsPerGlyph: 1}); err == nil {
		t.Fatal("expected per-glyph component limit to reject second component")
	}
}

func TestExpandTrueTypeGlyphCountsRepeatedNestedReferencesAgainstBudgets(t *testing.T) {
	child := simpleGlyphFixture()
	nested := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 0, 0, 0}, nil)
	first := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore, 1, []byte{0, 0, 0, 0}, nil)
	second := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 1, []byte{0, 0, 0, 0}, nil)
	parent := append(first, second[10:]...)
	sfnt, loca := makeExpansionFixture(t, child, nested, parent)

	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{MaxTotalComponents: 3}); err == nil {
		t.Fatal("expected repeated nested references to consume four component slots")
	}
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{MaxTotalComponents: 4, MaxTotalPoints: 4}); err != nil {
		t.Fatalf("exact aggregate component and point budgets rejected expansion: %v", err)
	}
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{MaxTotalComponents: 4, MaxTotalPoints: 3}); err == nil {
		t.Fatal("expected repeated leaf expansion to consume four point slots")
	}
	glyph, err := ExpandTrueTypeGlyph(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(glyph.Points) != 4 {
		t.Fatalf("got %d expanded points; want 4", len(glyph.Points))
	}
}

func TestExpandTrueTypeGlyphCountsEmptyComponentsInTotalBudget(t *testing.T) {
	child := simpleGlyphFixture()
	first := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore, 0, []byte{0, 0, 0, 0}, nil)
	empty := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore, 1, []byte{0, 0, 0, 0}, nil)
	last := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 0, 0, 0}, nil)
	parent := append(first, empty[10:]...)
	parent = append(parent, last[10:]...)
	sfnt, loca := makeExpansionFixture(t, child, nil, parent)

	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{MaxTotalComponents: 2}); err == nil {
		t.Fatal("expected empty component to consume total component budget")
	}
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{MaxTotalComponents: 3}); err != nil {
		t.Fatalf("three-component budget rejected valid expansion: %v", err)
	}
}

func TestExpandTrueTypeGlyphEmptyComponentPreservesPointAttachmentIndices(t *testing.T) {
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

	glyph, err := ExpandTrueTypeGlyph(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []TrueTypeGlyphPoint{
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

func TestExpandTrueTypeGlyphPointMatchingAfterNestedComposite(t *testing.T) {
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

	glyph, err := ExpandTrueTypeGlyph(sfnt, loca, 2, TrueTypeGlyphExpansionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []TrueTypeGlyphPoint{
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

func TestExpandTrueTypeGlyphScaledOffsetAndInvalidPointMatch(t *testing.T) {
	child := simpleGlyphFixture()
	scaled := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeHaveScale|trueTypeCompositeScaledOffset,
		0, []byte{0, 4, 0, 6}, []int16{8192},
	)
	sfnt, loca := makeExpansionFixture(t, child, scaled, nil)
	expanded, err := ExpandTrueTypeGlyph(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{})
	if err != nil { t.Fatal(err) }
	want := []TrueTypeGlyphPoint{{X: 2, Y: 3, OnCurve: true}, {X: 7, Y: 8, OnCurve: true}}
	for i := range want {
		if expanded.Points[i] != want[i] { t.Fatalf("scaled offset point %d = %+v; want %+v", i, expanded.Points[i], want[i]) }
	}

	invalidMatch := compositeRecord(trueTypeCompositeArgWords, 0, []byte{0, 0, 0, 1}, nil)
	sfnt, loca = makeExpansionFixture(t, child, invalidMatch, nil)
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{}); err == nil {
		t.Fatal("expected invalid point-match index rejection")
	}

	outOfRange := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 3, []byte{0, 0, 0, 0}, nil)
	sfnt, loca = makeExpansionFixture(t, child, outOfRange, nil)
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{}); err == nil {
		t.Fatal("expected out-of-range component GID rejection")
	}
}

func TestExpandTrueTypeGlyphTotalComponentBudget(t *testing.T) {
	child := simpleGlyphFixture()
	first := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore, 0, []byte{0, 0, 0, 0}, nil)
	second := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 1, 0, 1}, nil)
	parent := append(first, second[10:]...)
	sfnt, loca := makeExpansionFixture(t, child, parent, nil)
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{MaxTotalComponents: 1}); err == nil {
		t.Fatal("expected total component budget rejection")
	}
}


func TestExpandTrueTypeGlyphWithMetricsUsesSelectedComponent(t *testing.T) {
	child := simpleGlyphFixture()
	parent := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeUseMyMetrics,
		0, []byte{0, 0, 0, 0}, nil,
	)
	sfnt, loca := makeExpansionFixture(t, child, parent, nil)
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil {
		t.Fatal(err)
	}
	glyph, metric, err := ExpandTrueTypeGlyphWithMetrics(sfnt, loca, metrics, 1, TrueTypeGlyphExpansionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(glyph.Points) != 2 {
		t.Fatalf("expanded glyph has %d points; want 2", len(glyph.Points))
	}
	if metric.AdvanceWidth != 500 {
		t.Fatalf("inherited advance width = %d; want component width 500", metric.AdvanceWidth)
	}
	own, ok := metrics.GlyphMetric(1)
	if !ok || own.AdvanceWidth != 600 {
		t.Fatalf("fixture's own composite metric = %+v, %v; want advance 600", own, ok)
	}
}

func TestExpandTrueTypeGlyphWithMetricsInheritsThroughNestedComposite(t *testing.T) {
	child := simpleGlyphFixture()
	inner := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeUseMyMetrics,
		0, []byte{0, 0, 0, 0}, nil,
	)
	outer := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeUseMyMetrics,
		1, []byte{0, 0, 0, 0}, nil,
	)
	sfnt, loca := makeExpansionFixture(t, child, inner, outer)
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil {
		t.Fatal(err)
	}
	_, metric, err := ExpandTrueTypeGlyphWithMetrics(sfnt, loca, metrics, 2, TrueTypeGlyphExpansionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if metric.AdvanceWidth != 500 {
		t.Fatalf("nested inherited advance width = %d; want 500", metric.AdvanceWidth)
	}
}

func TestExpandTrueTypeGlyphWithMetricsKeepsOwnMetricWithoutFlag(t *testing.T) {
	child := simpleGlyphFixture()
	parent := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY,
		0, []byte{0, 0, 0, 0}, nil,
	)
	sfnt, loca := makeExpansionFixture(t, child, nil, parent)
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil {
		t.Fatal(err)
	}
	_, metric, err := ExpandTrueTypeGlyphWithMetrics(sfnt, loca, metrics, 2, TrueTypeGlyphExpansionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if metric.AdvanceWidth != 600 {
		t.Fatalf("unmarked composite advance width = %d; want own width 600", metric.AdvanceWidth)
	}
}

func TestExpandTrueTypeGlyphWithMetricsRejectsMultipleFlagsAndNilInputs(t *testing.T) {
	child := simpleGlyphFixture()
	first := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeUseMyMetrics|trueTypeCompositeMore,
		0, []byte{0, 0, 0, 0}, nil,
	)
	second := compositeRecord(
		trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeUseMyMetrics,
		0, []byte{0, 1, 0, 1}, nil,
	)
	parent := append(first, second[10:]...)
	sfnt, loca := makeExpansionFixture(t, child, parent, nil)
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ExpandTrueTypeGlyphWithMetrics(sfnt, loca, metrics, 1, TrueTypeGlyphExpansionOptions{}); err == nil {
		t.Fatal("expected multiple USE_MY_METRICS components to be rejected")
	}
	if _, _, err := ExpandTrueTypeGlyphWithMetrics(nil, loca, metrics, 1, TrueTypeGlyphExpansionOptions{}); err == nil {
		t.Fatal("expected nil SFNT rejection")
	}
	if _, _, err := ExpandTrueTypeGlyphWithMetrics(sfnt, loca, nil, 1, TrueTypeGlyphExpansionOptions{}); err == nil {
		t.Fatal("expected nil metrics rejection")
	}
}


func TestExpandTrueTypeGlyphRejectsOutOfBoundsSimpleOutline(t *testing.T) {
	glyph := simpleGlyphFixture()
	binary.BigEndian.PutUint16(glyph[2:4], 1)
	sfnt, loca := makeExpansionFixture(t, glyph, nil, nil)
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 0, TrueTypeGlyphExpansionOptions{}); err == nil {
		t.Fatal("expected simple outline outside its declared bbox to be rejected")
	}
}

func TestExpandTrueTypeGlyphRejectsOutOfBoundsCompositeOutline(t *testing.T) {
	child := simpleGlyphFixture()
	parent := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 0, 0, 0}, nil)
	binary.BigEndian.PutUint16(parent[2:4], 0)
	binary.BigEndian.PutUint16(parent[4:6], 0)
	binary.BigEndian.PutUint16(parent[6:8], 9)
	binary.BigEndian.PutUint16(parent[8:10], 10)
	sfnt, loca := makeExpansionFixture(t, child, parent, nil)
	if _, err := ExpandTrueTypeGlyph(sfnt, loca, 1, TrueTypeGlyphExpansionOptions{}); err == nil {
		t.Fatal("expected transformed composite outline outside its declared bbox to be rejected")
	}
}


func TestPlaceTrueTypeComponentSupportsNegativeScaleAndShear(t *testing.T) {
	component := TrueTypeCompositeComponent{ArgsAreXY: true, XX: -1, XY: 0.5, YX: 0.25, YY: 1.5}
	placed, err := placeTrueTypeComponent(nil, []TrueTypeGlyphPoint{{X: 4, Y: 6, OnCurve: true}}, component)
	if err != nil {
		t.Fatal(err)
	}
	if len(placed) != 1 || placed[0].X != -1 || placed[0].Y != 10 {
		t.Fatalf("transformed point = %+v; want (-1,10)", placed)
	}
}


func TestPlaceTrueTypeComponentScaledAndUnscaledOffsets(t *testing.T) {
	child := []TrueTypeGlyphPoint{{X: 10, Y: 20, OnCurve: true}}
	tests := []struct {
		name string
		flags uint16
		wantX, wantY int16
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
			placed, err := placeTrueTypeComponent(nil, child, component)
			if err != nil {
				t.Fatal(err)
			}
			if len(placed) != 1 || placed[0].X != test.wantX || placed[0].Y != test.wantY {
				t.Fatalf("placed point = %+v, want (%d,%d)", placed, test.wantX, test.wantY)
			}
		})
	}
}

func TestPlaceTrueTypeComponentScaledOffsetUsesFullMatrix(t *testing.T) {
	component := TrueTypeCompositeComponent{ArgsAreXY: true, Arg1: 4, Arg2: 5, Flags: trueTypeCompositeScaledOffset, XX: 2, XY: 0.5, YX: -0.25, YY: 3}
	placed, err := placeTrueTypeComponent(nil, []TrueTypeGlyphPoint{{X: 10, Y: 20, OnCurve: true}}, component)
	if err != nil { t.Fatal(err) }
	if len(placed) != 1 || placed[0].X != 41 || placed[0].Y != 72 { t.Fatalf("full-matrix scaled offset = %+v; want (41,72)", placed) }
}

func TestExpandTrueTypeGlyphWithMetricsRejectsLocaMetricsGlyphCountMismatch(t *testing.T) {
	child := simpleGlyphFixture()
	sfnt, loca := makeExpansionFixture(t, child, nil, nil)
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil { t.Fatal(err) }
	metrics.Maxp.NumGlyphs++
	if _, _, err := ExpandTrueTypeGlyphWithMetrics(sfnt, loca, metrics, 0, TrueTypeGlyphExpansionOptions{}); err == nil {
		t.Fatal("expected loca/maxp glyph-count mismatch to be rejected")
	}
}

func TestExpandTrueTypeGlyphWithMetricsTransformsSelectedComponentPhantoms(t *testing.T) {
	child := simpleGlyphFixture()
	parent := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeUseMyMetrics|trueTypeCompositeHaveScale, 0, []byte{0, 4, 0, 0}, []int16{8192})
	sfnt, loca := makeExpansionFixture(t, child, parent, nil)
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil { t.Fatal(err) }
	_, metric, err := ExpandTrueTypeGlyphWithMetrics(sfnt, loca, metrics, 1, TrueTypeGlyphExpansionOptions{})
	if err != nil { t.Fatal(err) }
	if metric.AdvanceWidth != 250 || metric.LeftSideBearing != -4 {
		t.Fatalf("transformed phantom metric = %+v; want advance 250 and lsb -4", metric)
	}
}


func TestExpandTrueTypeGlyphWithMetricsSupportsPointAttachedSelectedComponentPhantoms(t *testing.T) {
	child := simpleGlyphFixture()
	base := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY, 0, []byte{0, 0, 0, 4}, nil)
	first := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeMore, 1, []byte{0, 0, 0, 0}, nil)
	selected := compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeUseMyMetrics|trueTypeCompositeHaveScale, 0, []byte{0, 1, 0, 1}, []int16{8192})
	parent := append(first, selected[10:]...)
	sfnt, loca := makeExpansionFixture(t, child, base, parent)
	metrics, err := ParseTrueTypeMetrics(sfnt)
	if err != nil { t.Fatal(err) }
	glyph, metric, err := ExpandTrueTypeGlyphWithMetrics(sfnt, loca, metrics, 2, TrueTypeGlyphExpansionOptions{})
	if err != nil { t.Fatal(err) }
	if len(glyph.Points) != 4 || glyph.Points[3] != glyph.Points[1] {
		t.Fatalf("point-attached component outline points = %+v; selected point must align with the preceding nested component", glyph.Points)
	}
	if metric.AdvanceWidth != 250 || metric.LeftSideBearing != -5 {
		t.Fatalf("point-attached phantom metric = %+v; want advance 250 and lsb -5", metric)
	}
}

func TestExpandTrueTypeGlyphPreflightsAggregatePointBudgetBeforeDecode(t *testing.T) {
	glyph := simpleGlyphFixture()
	glyph[14] = 0xC1 // Reserved point-flag bits; full decoding must reject this.
	sfnt, loca := makeExpansionFixture(t, glyph, nil, nil)
	_, err := ExpandTrueTypeGlyph(sfnt, loca, 0, TrueTypeGlyphExpansionOptions{MaxTotalPoints: 1})
	if err == nil || !strings.Contains(err.Error(), "total point limit") {
		t.Fatalf("preflight error = %v; want aggregate point budget rejection before malformed point flags", err)
	}
	_, err = ExpandTrueTypeGlyph(sfnt, loca, 0, TrueTypeGlyphExpansionOptions{MaxTotalPoints: 2})
	if err == nil || strings.Contains(err.Error(), "total point limit") {
		t.Fatalf("sufficient aggregate budget should proceed to malformed glyph decoding, got %v", err)
	}
}

func TestAppendTrueTypeComponentPointsMatchesCompatibilityPlacement(t *testing.T) {
	parent:=[]TrueTypeGlyphPoint{{X:10,Y:20,OnCurve:true}}
	child:=[]TrueTypeGlyphPoint{{X:3,Y:4,OnCurve:true},{X:-2,Y:5}}
	components:=[]TrueTypeCompositeComponent{
		{XX:1.5,XY:0.25,YX:-0.5,YY:2,ArgsAreXY:true,Arg1:7,Arg2:-3},
		{XX:0.5,XY:0.25,YX:-0.25,YY:1.5,ParentPoint:0,ComponentPoint:1},
	}
	for _,component:=range components {
		want,err:=placeTrueTypeComponent(parent,child,component);if err!=nil { t.Fatal(err) }
		got,err:=appendTrueTypeComponentPoints(append([]TrueTypeGlyphPoint(nil),parent...),child,component);if err!=nil { t.Fatal(err) }
		if len(got)!=len(parent)+len(want) { t.Fatalf("got %d points, want %d",len(got),len(parent)+len(want)) }
		for i,p:=range want { if got[len(parent)+i]!=p { t.Fatalf("point %d = %+v, want %+v",i,got[len(parent)+i],p) } }
	}
}


func TestTransformTrueTypeComponentPointsInPlaceMatchesPlacement(t *testing.T) {
	child:=[]TrueTypeGlyphPoint{{X:3,Y:4,OnCurve:true},{X:-2,Y:5}}
	component:=TrueTypeCompositeComponent{ArgsAreXY:true,Arg1:7,Arg2:-3,XX:1.5,XY:0.25,YX:-0.5,YY:2}
	want,err:=placeTrueTypeComponent(nil,child,component);if err!=nil { t.Fatal(err) }
	got:=append([]TrueTypeGlyphPoint(nil),child...)
	if err:=transformTrueTypeComponentPointsInPlace(got,component);err!=nil { t.Fatal(err) }
	for i:=range want { if got[i]!=want[i] { t.Fatalf("point %d = %+v, want %+v",i,got[i],want[i]) } }
}



// TestTransformTrueTypeComponentPointsInPlaceHonorsOffsetFlags checks that
// in-place donation applies scaled offsets and grid rounding identically to
// the established placement implementation.
func TestTransformTrueTypeComponentPointsInPlaceHonorsOffsetFlags(t *testing.T) {
	child := []TrueTypeGlyphPoint{{X: 3, Y: 4, OnCurve: true}, {X: -2, Y: 5}}
	component := TrueTypeCompositeComponent{
		ArgsAreXY: true, Arg1: 7, Arg2: -3,
		XX: 1.5, XY: 0.25, YX: -0.5, YY: 2,
		Flags: trueTypeCompositeScaledOffset | trueTypeCompositeRoundXY,
	}
	want, err := placeTrueTypeComponent(nil, child, component)
	if err != nil { t.Fatal(err) }
	got := append([]TrueTypeGlyphPoint(nil), child...)
	if err := transformTrueTypeComponentPointsInPlace(got, component); err != nil { t.Fatal(err) }
	for i := range want {
		if got[i] != want[i] { t.Fatalf("point %d = %+v, want %+v", i, got[i], want[i]) }
	}
}

func TestTransformTrueTypeComponentPointsInPlaceRejectsPointAttachment(t *testing.T) {
	if err := transformTrueTypeComponentPointsInPlace(nil, TrueTypeCompositeComponent{}); err == nil {
		t.Fatal("expected first-component point attachment to be rejected without parent points")
	}
}
