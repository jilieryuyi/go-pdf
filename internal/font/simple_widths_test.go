package font

import (
	"math"
	"testing"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func TestParseSimpleFontWidthsUsesFirstLastAndMissingWidth(t *testing.T) {
	widths, err := ParseSimpleFontWidths(
		syntax.Number(32), syntax.Number(34),
		syntax.Array{syntax.Number(250), syntax.Number(300), syntax.Number(350)},
		syntax.Number(600),
	)
	if err != nil { t.Fatal(err) }
	for code, want := range map[byte]float64{31:600, 32:250, 33:300, 34:350, 35:600, 255:600} {
		if got := widths.Width(code); got != want { t.Errorf("Width(%d) = %v, want %v", code, got, want) }
	}
	for _, code := range []byte{32,33,34} {
		if !widths.HasWidth(code) { t.Errorf("HasWidth(%d) = false, want true", code) }
	}
	if widths.HasWidth(31) || widths.DefaultWidth() != 600 {
		t.Fatal("explicit-width flags or MissingWidth default are incorrect")
	}
}

func TestParseSimpleFontWidthsMissingArrayDefaultsToZeroOrMissingWidth(t *testing.T) {
	zero, err := ParseSimpleFontWidths(nil,nil,nil,nil)
	if err != nil { t.Fatal(err) }
	if zero.Width(0) != 0 || zero.Width(255) != 0 { t.Fatal("missing widths without descriptor must default to zero") }
	withMissing, err := ParseSimpleFontWidths(nil,nil,nil,syntax.Number(420))
	if err != nil { t.Fatal(err) }
	if withMissing.Width(17) != 420 || withMissing.DefaultWidth() != 420 {
		t.Fatal("MissingWidth was not applied to unspecified codes")
	}
}

func TestParseSimpleFontWidthsRejectsMalformedInput(t *testing.T) {
	tests := []struct{
		name string
		first,last,widths,missing syntax.Object
	}{
		{"missing first",nil,syntax.Number(1),syntax.Array{syntax.Number(1)},nil},
		{"missing last",syntax.Number(1),nil,syntax.Array{syntax.Number(1)},nil},
		{"fractional first",syntax.Number(1.5),syntax.Number(1),syntax.Array{syntax.Number(1)},nil},
		{"negative first",syntax.Number(-1),syntax.Number(0),syntax.Array{syntax.Number(1),syntax.Number(2)},nil},
		{"last above byte",syntax.Number(0),syntax.Number(256),syntax.Array{syntax.Number(1)},nil},
		{"descending range",syntax.Number(2),syntax.Number(1),syntax.Array{syntax.Number(1)},nil},
		{"wrong widths type",syntax.Number(0),syntax.Number(0),syntax.Number(1),nil},
		{"short widths",syntax.Number(0),syntax.Number(1),syntax.Array{syntax.Number(1)},nil},
		{"long widths",syntax.Number(0),syntax.Number(0),syntax.Array{syntax.Number(1),syntax.Number(2)},nil},
		{"negative width",syntax.Number(0),syntax.Number(0),syntax.Array{syntax.Number(-1)},nil},
		{"infinite width",syntax.Number(0),syntax.Number(0),syntax.Array{syntax.Number(math.Inf(1))},nil},
		{"invalid missing width",nil,nil,nil,syntax.Number(math.NaN())},
		{"wrong missing width",nil,nil,nil,syntax.Boolean(true)},
		{"bounds without widths",syntax.Number(0),syntax.Number(0),nil,nil},
	}
	for _, tt := range tests {
		t.Run(tt.name,func(t *testing.T){
			if _,err:=ParseSimpleFontWidths(tt.first,tt.last,tt.widths,tt.missing); err==nil {
				t.Fatal("expected malformed width input to fail")
			}
		})
	}
}

func TestSimpleFontWidthsNilReceiver(t *testing.T) {
	var widths *SimpleFontWidths
	if widths.Width(1)!=0 || widths.HasWidth(1) || widths.DefaultWidth()!=0 {
		t.Fatal("nil SimpleFontWidths receiver must return zero defaults")
	}
}
