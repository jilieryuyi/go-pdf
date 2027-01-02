func TestPageExtGStateNilDocumentReturnsInvalidInput(t *testing.T) {
	var doc *Document
	if _, err := doc.PageExtGState(0, "GS"); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("PageExtGState on nil Document error = %v, want ErrInvalidInput", err)
	}
}

package pdf

import (
	"math"
	"testing"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func TestParseExtGStateTracksOnlyPresentEntries(t *testing.T) {
	attrs, err := parseExtGState(syntax.Dictionary{
		"ca": syntax.Number(0.4),
		"BM": syntax.Array{syntax.Name("Multiply"), syntax.Name("Normal")},
		"D": syntax.Array{syntax.Array{syntax.Number(2), syntax.Number(1)}, syntax.Number(3)},
	}, nil)
	if err != nil { t.Fatal(err) }
	if !attrs.Present["ca"] || attrs.Present["CA"] || attrs.Present["LW"] {
		t.Fatalf("unexpected presence map: %#v", attrs.Present)
	}
	if attrs.FillAlpha != 0.4 || attrs.StrokeAlpha != 1 {
		t.Fatalf("alpha values = fill %v stroke %v", attrs.FillAlpha, attrs.StrokeAlpha)
	}
	if len(attrs.BlendModes) != 2 || attrs.BlendModes[0] != "Multiply" || attrs.BlendModes[1] != "Normal" {
		t.Fatalf("blend modes = %#v", attrs.BlendModes)
	}
	if len(attrs.DashPattern) != 2 || attrs.DashPattern[0] != 2 || attrs.DashPhase != 3 {
		t.Fatalf("dash = %#v phase %v", attrs.DashPattern, attrs.DashPhase)
	}
}

func TestParseExtGStateAcceptsOddLengthDashArray(t *testing.T) {
	attrs, err := parseExtGState(syntax.Dictionary{
		"D": syntax.Array{syntax.Array{syntax.Number(2), syntax.Number(1), syntax.Number(3)}, syntax.Number(4)},
	}, nil)
	if err != nil {
		t.Fatalf("odd-length PDF dash array rejected: %v", err)
	}
	if len(attrs.DashPattern) != 3 || attrs.DashPattern[0] != 2 || attrs.DashPattern[1] != 1 || attrs.DashPattern[2] != 3 || attrs.DashPhase != 4 {
		t.Fatalf("dash attributes = %#v phase %v", attrs.DashPattern, attrs.DashPhase)
	}
}

func TestParseExtGStateRejectsInvalidValues(t *testing.T) {
	tests := []struct{name string; dict syntax.Dictionary}{
		{"alpha above one", syntax.Dictionary{"ca": syntax.Number(1.1)}},
		{"invalid line cap", syntax.Dictionary{"LC": syntax.Number(3)}},
		{"odd repeated dash period overflow", syntax.Dictionary{"D": syntax.Array{syntax.Array{syntax.Number(math.MaxFloat64)}, syntax.Number(0)}}},
		{"unknown blend mode", syntax.Dictionary{"BM": syntax.Name("NotARealMode")}},
		{"soft mask dictionary", syntax.Dictionary{"SMask": syntax.Dictionary{}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseExtGState(test.dict, nil); err == nil { t.Fatal("expected validation error") }
		})
	}
}

func TestParseExtGStateAcceptsExplicitSoftMaskNone(t *testing.T) {
	if _, err := parseExtGState(syntax.Dictionary{"SMask": syntax.Name("None")}, nil); err != nil {
		t.Fatal(err)
	}
}
