package font

import "testing"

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
