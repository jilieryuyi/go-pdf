package font

import "fmt"

// PredefinedCMap describes one predefined Type 0 Encoding CMap supported by
// the core font layer. CMap contains the source-code-to-CID mapping;
// Vertical reports the writing mode selected by the predefined name.
type PredefinedCMap struct {
	CMap     *CMap
	Vertical bool
}

// ParsePredefinedCMap resolves the predefined identity CMaps that require no
// external CMap resources. Identity-H and Identity-V both map each two-byte
// big-endian source code to the numerically identical CID. Identity-V differs
// only in writing mode; vertical metrics and text positioning are handled by
// the later font-layout layer.
//
// Other predefined CMaps are deliberately rejected instead of being treated
// as identity mappings.
func ParsePredefinedCMap(name string) (*PredefinedCMap, error) {
	if name != "Identity-H" && name != "Identity-V" {
		return nil, fmt.Errorf("unsupported predefined CMap %q", name)
	}
	low := string([]byte{0x00, 0x00})
	high := string([]byte{0xff, 0xff})
	cmap := &CMap{
		name: name,
		codeSpaces: []CMapCodeSpace{{
			Low:  []byte{0x00, 0x00},
			High: []byte{0xff, 0xff},
		}},
		cidRanges: []cidRange{{low: low, high: high, start: 0}},
		writingMode: func() int { if name == "Identity-V" { return 1 }; return 0 }(),
		writingModeSet: true,
	}
	return &PredefinedCMap{
		CMap:     cmap,
		Vertical: name == "Identity-V",
	}, nil
}
