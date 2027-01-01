package font

import "testing"

func FuzzParseTrueTypeCMap4(f *testing.F) {
	f.Add([]byte{0, 4, 0, 16, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		cmap, err := parseTrueTypeCMap4(data)
		if err == nil && cmap != nil {
			for _, r := range []rune{0, 'A', 0xd7ff, 0xe000, 0xffff} {
				cmap.GlyphID(r)
			}
		}
	})
}

func FuzzParseTrueTypeCMap12(f *testing.F) {
	f.Add([]byte{0, 12, 0, 0, 0, 0, 0, 16, 0, 0, 0, 0, 0, 0, 0, 0})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		cmap, err := parseTrueTypeCMap12(data)
		if err == nil && cmap != nil {
			for _, r := range []rune{0, 'A', 0xd7ff, 0xe000, 0x1f600, 0x10ffff} {
				cmap.GlyphID(r)
			}
		}
	})
}
