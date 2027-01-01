package font

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func TestSimpleEncodingDifferencesAndUnicodeFallback(t *testing.T) {
	encoding, err := NewSimpleEncoding(Standard, []EncodingDifference{
		{FirstCode: 65, GlyphNames: []string{"B", "f_f_i"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := encoding.GlyphName(65); !ok || got != "B" {
		t.Fatalf("GlyphName(65) = %q,%v; want B,true", got, ok)
	}
	if got, ok := encoding.LookupUnicode(65, nil); !ok || got != "B" {
		t.Fatalf("fallback Unicode(65) = %q,%v; want B,true", got, ok)
	}
	if got, ok := encoding.LookupUnicode(66, nil); !ok || got != "ffi" {
		t.Fatalf("composite Unicode(66) = %q,%v; want ffi,true", got, ok)
	}
	if _, ok := encoding.GlyphName(0); ok {
		t.Fatal("undefined StandardEncoding slot unexpectedly resolved")
	}
}

func TestSimpleEncodingToUnicodePrecedence(t *testing.T) {
	toUnicode, err := ParseCMap([]byte(`1 begincodespacerange <00> <ff> endcodespacerange
1 beginbfchar <41> <03A9> endbfchar`), CMapOptions{})
	if err != nil {
		t.Fatal(err)
	}
	encoding, err := NewSimpleEncoding(Standard, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := encoding.LookupUnicode('A', toUnicode); !ok || got != "Ω" {
		t.Fatalf("ToUnicode result = %q,%v; want Ω,true", got, ok)
	}
	if got, ok := encoding.LookupUnicode('B', toUnicode); !ok || got != "B" {
		t.Fatalf("fallback result = %q,%v; want B,true", got, ok)
	}
}

func TestNewSimpleEncodingRejectsInvalidDifferences(t *testing.T) {
	tests := []struct {
		name string
		base Encoding
		runs []EncodingDifference
	}{
		{"unknown base", Encoding(255), nil},
		{"empty run", Standard, []EncodingDifference{{FirstCode: 1}}},
		{"overflow", Standard, []EncodingDifference{{FirstCode: 255, GlyphNames: []string{"A", "B"}}}},
		{"empty name", Standard, []EncodingDifference{{FirstCode: 1, GlyphNames: []string{""}}}},
		{"long name", Standard, []EncodingDifference{{FirstCode: 1, GlyphNames: []string{string(make([]byte, 128))}}}},
		{"NUL name", Standard, []EncodingDifference{{FirstCode: 1, GlyphNames: []string{"A\x00B"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewSimpleEncoding(tt.base, tt.runs); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestSimpleEncodingDoesNotMutateDifferences(t *testing.T) {
	names := []string{"A"}
	encoding, err := NewSimpleEncoding(Standard, []EncodingDifference{{FirstCode: 65, GlyphNames: names}})
	if err != nil {
		t.Fatal(err)
	}
	names[0] = "B"
	if got, ok := encoding.GlyphName(65); !ok || got != "A" {
		t.Fatalf("encoding retained caller storage: %q,%v", got, ok)
	}
}


func TestParseSimpleEncodingNameAndDifferencesDictionary(t *testing.T) {
	parsed, err := ParseSimpleEncoding(syntax.Dictionary{
		"BaseEncoding": syntax.Name("WinAnsiEncoding"),
		"Differences": syntax.Array{
			syntax.Number(65), syntax.Name("Aacute"), syntax.Name("B"),
			syntax.Number(200), syntax.Name("Euro"),
		},
	}, Standard)
	if err != nil { t.Fatal(err) }
	for code, want := range map[byte]string{65:"Aacute", 66:"B", 200:"Euro", 67:"C"} {
		if got, ok := parsed.GlyphName(code); !ok || got != want {
			t.Errorf("GlyphName(%d) = %q,%v; want %q,true", code, got, ok, want)
		}
	}
	if got, ok := parsed.LookupUnicode(65, nil); !ok || got != "Á" {
		t.Fatalf("Differences Unicode(65) = %q,%v; want Á,true", got, ok)
	}
}

func TestParseSimpleEncodingPredefinedNamesAndDefault(t *testing.T) {
	for _, test := range []struct{name string; want Encoding}{
		{"StandardEncoding", Standard},
		{"WinAnsiEncoding", WinAnsi},
		{"MacRomanEncoding", MacRoman},
		{"MacExpertEncoding", MacExpert},
		{"ExpertEncoding", Expert},
		{"Symbol", Symbol},
		{"ZapfDingbats", ZapfDingbats},
	} {
		parsed, err := ParseSimpleEncoding(syntax.Name(test.name), Standard)
		if err != nil { t.Errorf("%s: %v", test.name, err); continue }
		if _, ok := parsed.GlyphName(32); !ok {
			t.Errorf("%s did not produce an encoding vector with its space slot", test.name)
		}
	}
	parsed, err := ParseSimpleEncoding(nil, WinAnsi)
	if err != nil { t.Fatal(err) }
	if got, ok := parsed.GlyphName(0x80); !ok || got != "Euro" {
		t.Fatalf("default WinAnsi slot 0x80 = %q,%v; want Euro,true", got, ok)
	}
}

func TestParseSimpleEncodingRejectsMalformedObjects(t *testing.T) {
	tests := []struct{name string; value syntax.Object}{
		{"unsupported name", syntax.Name("UnknownEncoding")},
		{"wrong top-level type", syntax.Number(1)},
		{"wrong base type", syntax.Dictionary{"BaseEncoding":syntax.String("WinAnsiEncoding")}},
		{"wrong differences type", syntax.Dictionary{"Differences":syntax.Name("A")}},
		{"name before code", syntax.Dictionary{"Differences":syntax.Array{syntax.Name("A")}}},
		{"fractional code", syntax.Dictionary{"Differences":syntax.Array{syntax.Number(1.5),syntax.Name("A")}}},
		{"negative code", syntax.Dictionary{"Differences":syntax.Array{syntax.Number(-1),syntax.Name("A")}}},
		{"code above byte range", syntax.Dictionary{"Differences":syntax.Array{syntax.Number(256),syntax.Name("A")}}},
		{"invalid item", syntax.Dictionary{"Differences":syntax.Array{syntax.Number(1),syntax.String("A")}}},
		{"run overflows", syntax.Dictionary{"Differences":syntax.Array{syntax.Number(255),syntax.Name("A"),syntax.Name("B")}}},
		{"trailing code", syntax.Dictionary{"Differences":syntax.Array{syntax.Number(65)}}},
		{"reset without prior glyph", syntax.Dictionary{"Differences":syntax.Array{syntax.Number(65),syntax.Number(66),syntax.Name("B")}}},
	}
	for _, test := range tests {
		t.Run(test.name,func(t *testing.T){
			if _,err:=ParseSimpleEncoding(test.value,Standard); err==nil { t.Fatal("expected malformed encoding error") }
		})
	}
}

func TestParseSimpleEncodingDifferencesResetCode(t *testing.T) {
	parsed,err:=ParseSimpleEncoding(syntax.Dictionary{"Differences":syntax.Array{
		syntax.Number(65),syntax.Name("Aacute"),syntax.Number(70),syntax.Name("F"),
	}},Standard)
	if err!=nil { t.Fatal(err) }
	if got,ok:=parsed.GlyphName(65); !ok||got!="Aacute" { t.Fatalf("code 65 = %q,%v",got,ok) }
	if got,ok:=parsed.GlyphName(70); !ok||got!="F" { t.Fatalf("code 70 = %q,%v",got,ok) }
}


func TestParseSimpleEncodingDifferencesCanResetAcrossByteBoundary(t *testing.T) {
	parsed, err := ParseSimpleEncoding(syntax.Dictionary{"Differences": syntax.Array{
		syntax.Number(255), syntax.Name("A"), syntax.Number(0), syntax.Name("B"),
	}}, Standard)
	if err != nil { t.Fatal(err) }
	if got, ok := parsed.GlyphName(255); !ok || got != "A" {
		t.Fatalf("code 255 = %q,%v; want A,true", got, ok)
	}
	if got, ok := parsed.GlyphName(0); !ok || got != "B" {
		t.Fatalf("code 0 = %q,%v; want B,true", got, ok)
	}
}
