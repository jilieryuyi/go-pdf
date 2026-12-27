package font

import "testing"

func TestGlyphNamePredefinedEncodings(t *testing.T) {
	tests := []struct {
		encoding Encoding
		code byte
		want string
	}{
		{Standard, 0x27, "quoteright"},
		{WinAnsi, 0x80, "Euro"},
		{MacRoman, 0x80, "Adieresis"},
		{MacExpert, 0x21, "exclamsmall"},
		{Expert, 0x41, "asuperior"},
		{Symbol, 0x41, "Alpha"},
		{ZapfDingbats, 0x21, "a1"},
	}
	for _, tt := range tests {
		got, ok := GlyphName(tt.encoding, tt.code)
		if !ok || got != tt.want {
			t.Errorf("GlyphName(%d, %#02x) = %q, %v; want %q, true", tt.encoding, tt.code, got, ok, tt.want)
		}
	}
}

func TestGlyphNameUndefinedAndUnknown(t *testing.T) {
	for _, code := range []byte{0x80, 0x81, 0x8d, 0x8f, 0x90, 0x9d} {
		if got, ok := GlyphName(Standard, code); ok || got != "" {
			t.Fatalf("undefined Standard slot %#02x = %q, %v; want empty, false", code, got, ok)
		}
	}
	for _, code := range []byte{0x81, 0x8d, 0x8f, 0x90, 0x9d} {
		if got, ok := GlyphName(WinAnsi, code); ok || got != "" {
			t.Fatalf("undefined WinAnsi slot %#02x = %q, %v; want empty, false", code, got, ok)
		}
	}
	if got, ok := GlyphName(Encoding(255), 0x41); ok || got != "" {
		t.Fatalf("unknown encoding = %q, %v; want empty, false", got, ok)
	}
}
