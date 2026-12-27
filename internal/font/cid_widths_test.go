package font

import (
	"math"
	"testing"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func TestParseCIDFontWidthsBothWFormsAndDefault(t *testing.T) {
	w := syntax.Array{
		syntax.Number(1), syntax.Array{syntax.Number(250), syntax.Number(300)},
		syntax.Number(10), syntax.Number(12), syntax.Number(400),
	}
	got, err := ParseCIDFontWidths(w, syntax.Number(900), CIDFontWidthOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for cid, want := range map[uint32]float64{
		0: 900, 1: 250, 2: 300, 9: 900, 10: 400, 11: 400, 12: 400, 13: 900,
	} {
		if width := got.Width(cid); width != want {
			t.Errorf("Width(%d) = %v, want %v", cid, width, want)
		}
	}
	if got.DefaultWidth() != 900 {
		t.Fatalf("DefaultWidth() = %v, want 900", got.DefaultWidth())
	}
}

func TestParseCIDFontWidthsDefaultAndAbsentW(t *testing.T) {
	got, err := ParseCIDFontWidths(nil, nil, CIDFontWidthOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Width(0) != 1000 || got.Width(math.MaxUint32) != 1000 {
		t.Fatalf("missing /W,/DW did not select 1000 default")
	}
}

func TestParseCIDFontWidthsRejectsMalformedInput(t *testing.T) {
	tests := []struct {
		name string
		w syntax.Object
		dw syntax.Object
		opts CIDFontWidthOptions
	}{
		{"wrong W type", syntax.Number(1), nil, CIDFontWidthOptions{}},
		{"missing width", syntax.Array{syntax.Number(1)}, nil, CIDFontWidthOptions{}},
		{"empty width array", syntax.Array{syntax.Number(1), syntax.Array{}}, nil, CIDFontWidthOptions{}},
		{"fractional CID", syntax.Array{syntax.Number(1.5), syntax.Number(2)}, nil, CIDFontWidthOptions{}},
		{"negative CID", syntax.Array{syntax.Number(-1), syntax.Number(2)}, nil, CIDFontWidthOptions{}},
		{"descending range", syntax.Array{syntax.Number(3), syntax.Number(2), syntax.Number(5)}, nil, CIDFontWidthOptions{}},
		{"missing range width", syntax.Array{syntax.Number(1), syntax.Number(2)}, nil, CIDFontWidthOptions{}},
		{"negative width", syntax.Array{syntax.Number(1), syntax.Array{syntax.Number(-1)}}, nil, CIDFontWidthOptions{}},
		{"infinite width", syntax.Array{syntax.Number(1), syntax.Number(math.Inf(1))}, nil, CIDFontWidthOptions{}},
		{"wrong DW type", nil, syntax.Boolean(true), CIDFontWidthOptions{}},
		{"negative DW", nil, syntax.Number(-1), CIDFontWidthOptions{}},
		{"entry budget", syntax.Array{syntax.Number(1), syntax.Array{syntax.Number(1), syntax.Number(2)}}, nil, CIDFontWidthOptions{MaxEntries: 1}},
		{"overlap", syntax.Array{syntax.Number(1), syntax.Array{syntax.Number(1), syntax.Number(2)}, syntax.Number(2), syntax.Number(3)}, nil, CIDFontWidthOptions{}},
		{"CID overflow", syntax.Array{syntax.Number(math.MaxUint32), syntax.Array{syntax.Number(1), syntax.Number(2)}}, nil, CIDFontWidthOptions{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseCIDFontWidths(tc.w, tc.dw, tc.opts); err == nil {
				t.Fatal("expected malformed input to fail")
			}
		})
	}
}

func TestCIDFontWidthsNilReceiver(t *testing.T) {
	var widths *CIDFontWidths
	if widths.Width(7) != 1000 || widths.DefaultWidth() != 1000 {
		t.Fatal("nil receiver must use PDF default width")
	}
}
