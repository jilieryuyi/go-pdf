package font

import (
	"math"
	"testing"
)

func TestTrueTypePreciseGlyphToPDFScalesOutlineAndMetricsTogether(t *testing.T) {
	glyph := &TrueTypePreciseGlyph{
		NumberOfContours: 1,
		Points: []TrueTypePreciseGlyphPoint{
			{X: 100.5, Y: 200.25, OnCurve: true},
			{X: 300.5, Y: 400.25, OnCurve: true},
		},
		ContourEnds: []uint16{1},
	}
	metric := TrueTypeGlyphMetric{AdvanceWidth: 600, LeftSideBearing: 40}
	got, err := TrueTypePreciseGlyphToPDF(glyph, metric, 1000, 12, TrueTypePathPoint{X: 50, Y: 70})
	if err != nil { t.Fatal(err) }
	if math.Abs(got.Path.Segments[0].End.X-51.206) > 1e-12 || math.Abs(got.Path.Segments[0].End.Y-72.403) > 1e-12 {
		t.Fatalf("PDF move point = %+v", got.Path.Segments[0].End)
	}
	if math.Abs(got.Path.Segments[1].End.X-53.606) > 1e-12 || math.Abs(got.Path.Segments[1].End.Y-74.803) > 1e-12 {
		t.Fatalf("PDF line endpoint = %+v", got.Path.Segments[1].End)
	}
	if math.Abs(got.AdvanceWidth-7.2) > 1e-12 || math.Abs(got.LeftSideBearing-0.48) > 1e-12 {
		t.Fatalf("PDF metrics = advance %v, LSB %v; want 7.2, 0.48", got.AdvanceWidth, got.LeftSideBearing)
	}
	if glyph.Points[0].X != 100.5 || glyph.Points[0].Y != 200.25 {
		t.Fatal("PDF conversion mutated source glyph")
	}
}

func TestTrueTypePreciseGlyphToPDFSupportsMirroringAndZeroSize(t *testing.T) {
	glyph := &TrueTypePreciseGlyph{
		NumberOfContours: 1,
		Points: []TrueTypePreciseGlyphPoint{{X: 10, Y: 20, OnCurve: true}},
		ContourEnds: []uint16{0},
	}
	mirrored, err := TrueTypePreciseGlyphToPDF(glyph, TrueTypeGlyphMetric{AdvanceWidth: 500}, 1000, -2, TrueTypePathPoint{X: 5, Y: 7})
	if err != nil { t.Fatal(err) }
	if math.Abs(mirrored.Path.Segments[0].End.X-4.98) > 1e-12 || math.Abs(mirrored.Path.Segments[0].End.Y-6.96) > 1e-12 || mirrored.AdvanceWidth != -1 {
		t.Fatalf("mirrored glyph = %+v", mirrored)
	}
	zero, err := TrueTypePreciseGlyphToPDF(glyph, TrueTypeGlyphMetric{AdvanceWidth: 500, LeftSideBearing: 20}, 1000, 0, TrueTypePathPoint{X: 5, Y: 7})
	if err != nil { t.Fatal(err) }
	if zero.Path.Segments[0].End != (TrueTypePathPoint{X: 5, Y: 7}) || zero.AdvanceWidth != 0 || zero.LeftSideBearing != 0 {
		t.Fatalf("zero-size glyph = %+v", zero)
	}
}

func TestTrueTypePreciseGlyphToPDFRejectsInvalidInputs(t *testing.T) {
	glyph := &TrueTypePreciseGlyph{NumberOfContours: 0}
	cases := []struct {
		name string
		glyph *TrueTypePreciseGlyph
		units uint16
		size float64
		origin TrueTypePathPoint
	}{
		{name:"nil glyph", glyph:nil, units:1000, size:12},
		{name:"small units", glyph:glyph, units:15, size:12},
		{name:"large units", glyph:glyph, units:16385, size:12},
		{name:"NaN size", glyph:glyph, units:1000, size:math.NaN()},
		{name:"infinite size", glyph:glyph, units:1000, size:math.Inf(1)},
		{name:"NaN origin", glyph:glyph, units:1000, size:12, origin:TrueTypePathPoint{X:math.NaN()}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := TrueTypePreciseGlyphToPDF(tc.glyph, TrueTypeGlyphMetric{}, tc.units, tc.size, tc.origin); err == nil {
				t.Fatal("expected invalid input rejection")
			}
		})
	}
}


func TestTrueTypePreciseGlyphToPDFRejectsMetricOverflow(t *testing.T) {
	glyph := &TrueTypePreciseGlyph{NumberOfContours: 0}
	_, err := TrueTypePreciseGlyphToPDF(
		glyph,
		TrueTypeGlyphMetric{AdvanceWidth: 65535},
		16,
		math.MaxFloat64,
		TrueTypePathPoint{},
	)
	if err == nil {
		t.Fatal("expected non-finite converted metric rejection")
	}
}


func TestTrueTypeFontProgramGlyphToPDFResolvesOutlineAndMetric(t *testing.T) {
	sfnt, loca := makeExpansionFixture(t, simpleGlyphFixture(), nil, nil)
	metrics := &TrueTypeMetrics{
		Head: TrueTypeHead{UnitsPerEm: 1000},
		// makeExpansionFixture always emits three loca entries (GID 0..2).
		// Keep maxp.numGlyphs in sync even though this test only resolves GID 0.
		Maxp: TrueTypeMaxp{NumGlyphs: 3},
		long: []TrueTypeGlyphMetric{{AdvanceWidth: 500, LeftSideBearing: 25}},
		bearings: []int16{10},
	}
	program := &TrueTypeFontProgram{SFNT: sfnt, Loca: loca, Metrics: metrics}
	got, err := program.GlyphToPDF(0, 12, TrueTypePathPoint{X: 20, Y: 30}, TrueTypeGlyphExpansionOptions{})
	if err != nil { t.Fatal(err) }
	if got == nil || got.Path == nil || len(got.Path.Segments) == 0 {
		t.Fatalf("resolved PDF glyph has no outline: %+v", got)
	}
	if math.Abs(got.AdvanceWidth-6) > 1e-12 || math.Abs(got.LeftSideBearing-0.3) > 1e-12 {
		t.Fatalf("resolved PDF metrics = advance %v, bearing %v; want 6, 0.3", got.AdvanceWidth, got.LeftSideBearing)
	}
	if got.Path.Segments[0].End.X < 20 || got.Path.Segments[0].End.Y < 30 {
		t.Fatalf("resolved outline was not translated to baseline: %+v", got.Path.Segments[0])
	}
}

func TestTrueTypeFontProgramGlyphToPDFRejectsMissingIndexesAndInvalidGID(t *testing.T) {
	if _, err := (*TrueTypeFontProgram)(nil).GlyphToPDF(0, 12, TrueTypePathPoint{}, TrueTypeGlyphExpansionOptions{}); err == nil {
		t.Fatal("expected nil program rejection")
	}
	sfnt, loca := makeExpansionFixture(t, simpleGlyphFixture(), nil, nil)
	program := &TrueTypeFontProgram{
		SFNT: sfnt, Loca: loca,
		Metrics: &TrueTypeMetrics{Head: TrueTypeHead{UnitsPerEm: 1000}, Maxp: TrueTypeMaxp{NumGlyphs: 3}, long: []TrueTypeGlyphMetric{{AdvanceWidth: 500}}},
	}
	if _, err := program.GlyphToPDF(9, 12, TrueTypePathPoint{}, TrueTypeGlyphExpansionOptions{}); err == nil {
		t.Fatal("expected out-of-range GID rejection")
	}
}
