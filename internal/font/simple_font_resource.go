package font

import (
	"fmt"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// SimpleFontResource is the parsed, document-independent portion of a PDF
// simple-font dictionary. It combines the effective 8-bit encoding with the
// character-width table; font-program and outline loading remain separate.
type SimpleFontResource struct {
	BaseFont string
	Subtype  string
	Encoding *SimpleEncoding
	Widths   *SimpleFontWidths
	ToUnicode *CMap
	TrueTypeProgram *TrueTypeFontProgram
}

// ParseSimpleFontDictionary parses a resolved PDF simple-font dictionary.
// The caller resolves indirect objects first and supplies the subtype-specific
// default encoding when /Encoding is absent.
func ParseSimpleFontDictionary(dict syntax.Dictionary, defaultEncoding Encoding) (*SimpleFontResource, error) {
	if dict == nil {
		return nil, fmt.Errorf("simple font dictionary is nil")
	}
	rawType, exists := dict["Type"]
	if !exists {
		return nil, fmt.Errorf("simple font /Type is required")
	}
	value, ok := rawType.(syntax.Name)
	if !ok || string(value) != "Font" {
		return nil, fmt.Errorf("simple font /Type must be /Font")
	}
	rawSubtype, exists := dict["Subtype"]
	if !exists {
		return nil, fmt.Errorf("simple font /Subtype is required")
	}
	subtype, ok := rawSubtype.(syntax.Name)
	if !ok {
		return nil, fmt.Errorf("simple font /Subtype must be a name")
	}
	if string(subtype) != "Type1" && string(subtype) != "TrueType" && string(subtype) != "Type3" {
		return nil, fmt.Errorf("unsupported simple font subtype /%s", subtype)
	}
	rawBaseFont, exists := dict["BaseFont"]
	if !exists {
		return nil, fmt.Errorf("simple font /BaseFont is required")
	}
	baseFont, ok := rawBaseFont.(syntax.Name)
	if !ok || len(baseFont) == 0 {
		return nil, fmt.Errorf("simple font /BaseFont must be a non-empty name")
	}

	effectiveEncoding := (*SimpleEncoding)(nil)
	rawEncoding, hasEncoding := dict["Encoding"]
	if hasEncoding {
		parsed, err := ParseSimpleEncoding(rawEncoding, defaultEncoding)
		if err != nil {
			return nil, fmt.Errorf("simple font /Encoding: %w", err)
		}
		effectiveEncoding = parsed
	} else {
		parsed, err := NewSimpleEncoding(defaultEncoding, nil)
		if err != nil {
			return nil, fmt.Errorf("simple font default encoding: %w", err)
		}
		effectiveEncoding = parsed
	}

	var missingWidth syntax.Object
	if rawDescriptor, exists := dict["FontDescriptor"]; exists {
		descriptor, ok := rawDescriptor.(syntax.Dictionary)
		if !ok {
			return nil, fmt.Errorf("simple font /FontDescriptor must resolve to a dictionary")
		}
		missingWidth = descriptor["MissingWidth"]
	}
	widths, err := ParseSimpleFontWidths(dict["FirstChar"], dict["LastChar"], dict["Widths"], missingWidth)
	if err != nil {
		return nil, fmt.Errorf("simple font widths: %w", err)
	}
	return &SimpleFontResource{
		BaseFont: string(baseFont),
		Subtype:  string(subtype),
		Encoding: effectiveEncoding,
		Widths:   widths,
	}, nil
}
