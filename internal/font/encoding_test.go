package font

import (
	"strings"
	"testing"
)

// These tests cover the standard PDF encoding vectors and glyph-name decoding.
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

func TestGlyphNameToUnicodeAdobeNames(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{"A", "A"},
		{".", "."},
		{"_", "_"},
		{"\"", "\""},
		{"\\", "\\"},
		{"Euro", "€"},
		{"Aacute", "Á"},
		{"fi", "ﬁ"},
		{"a1", "✁"},
	}
	for _, tt := range tests {
		got, ok := GlyphNameToUnicode(tt.name)
		if !ok || got != tt.want {
			t.Errorf("GlyphNameToUnicode(%q) = %q, %v; want %q, true", tt.name, got, ok, tt.want)
		}
	}
}

func TestGlyphNameToUnicodeSuffixAndComposite(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{"A.alt", "A"},
		{"f_f_i", "ffi"},
		{"A_acute", "A´"},
		{"f_f_i.alt", "ffi"},
	}
	for _, tt := range tests {
		got, ok := GlyphNameToUnicode(tt.name)
		if !ok || got != tt.want {
			t.Errorf("GlyphNameToUnicode(%q) = %q, %v; want %q, true", tt.name, got, ok, tt.want)
		}
	}
}

func TestGlyphNameToUnicodeAlgorithmicNames(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{"uni0041", "A"},
		{"uni00410042", "AB"},
		{"uniD83DDE00", "😀"},
		{"u1F600", "😀"},
		{"u10FFFF", "\U0010FFFF"},
	}
	for _, tt := range tests {
		got, ok := GlyphNameToUnicode(tt.name)
		if !ok || got != tt.want {
			t.Errorf("GlyphNameToUnicode(%q) = %q, %v; want %q, true", tt.name, got, ok, tt.want)
		}
	}
}

func TestGlyphNameToUnicodeRejectsMalformedNames(t *testing.T) {
	for _, name := range []string{
		"", ".alt", "unknownGlyph", "uni", "uni123", "uniD800", "uniDC00", "uniD8000041", "uni+041", "uni00G1", "u+1234",
		"uD800", "u110000", "u123", "A__B", "_A", "A_", "A_B_C_D_E_F_G_H_I_J_K_L_M_N_O_P_Q_R_S_T_U_V_W_X_Y_Z_0_1_2_3_4_5_6_7_8",
		strings.Repeat("A", 128),
	} {
		if got, ok := GlyphNameToUnicode(name); ok || got != "" {
			t.Errorf("GlyphNameToUnicode(%q) = %q, %v; want empty, false", name, got, ok)
		}
	}
}

func TestGlyphUnicodeTableIsSortedAndComplete(t *testing.T) {
	if len(glyphUnicode) != 4446 {
		t.Fatalf("glyphUnicode has %d entries; want 4446", len(glyphUnicode))
	}
	for i := 1; i < len(glyphUnicode); i++ {
		if glyphUnicode[i-1].name >= glyphUnicode[i].name {
			t.Fatalf("glyphUnicode is not strictly sorted at %d: %q >= %q", i, glyphUnicode[i-1].name, glyphUnicode[i].name)
		}
	}
}

func TestGlyphNameToUnicodeEscapedPunctuation(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{string([]byte{'\\', '"'}), "\""},
		{string([]byte{'\\', '\\'}), `\`},
	}
	for _, tt := range tests {
		got, ok := GlyphNameToUnicode(tt.name)
		if !ok || got != tt.want {
			t.Errorf("GlyphNameToUnicode(%q) = %q, %v; want %q, true", tt.name, got, ok, tt.want)
		}
	}
}
