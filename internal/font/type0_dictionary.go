package font

import (
	"fmt"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// Type0FontDictionaryOptions bounds CMap and CID-to-GID stream decoding.
// DecodeStream must apply the stream's PDF filters and predictors, and must
// enforce maxBytes while decoding. The returned slice is checked again here.
type Type0FontDictionaryOptions struct {
	MaxCMapBytes          int64
	MaxCIDToGIDMapBytes   int64
	MaxFontProgramBytes  int64
	SFNT                 SFNTOptions
	CMap                  CMapOptions
	Widths                CIDFontWidthOptions
	VerticalMetrics       CIDFontVerticalMetricsOptions
	DecodeStream          func(syntax.Stream, int64) ([]byte, error)
}

// CIDSystemInfo is the character collection identity of a descendant CIDFont.
type CIDSystemInfo struct {
	Registry   string
	Ordering   string
	Supplement uint32
}

// Type0FontResource retains dictionary metadata alongside its runtime font.
type Type0FontResource struct {
	BaseFont         string
	DescendantSubtype string
	SystemInfo       CIDSystemInfo
	Font             *Type0Font
	TrueType         *TrueTypeFontProgram
}

// ParseType0FontDictionary assembles a Type 0 font from a fully resolved PDF
// font dictionary. Indirect references must be expanded by the document layer
// first. Stream decoding is delegated explicitly so callers cannot accidentally
// parse compressed bytes as CMap programs or CID-to-GID tables.
func ParseType0FontDictionary(dict syntax.Dictionary, opts Type0FontDictionaryOptions) (*Type0FontResource, error) {
	if dict == nil {
		return nil, fmt.Errorf("nil Type 0 font dictionary")
	}
	if opts.MaxCMapBytes <= 0 {
		opts.MaxCMapBytes = 16 << 20
	}
	if opts.MaxCIDToGIDMapBytes <= 0 {
		opts.MaxCIDToGIDMapBytes = 16 << 20
	}
	if opts.MaxCMapBytes > int64(int(^uint(0)>>1)) || opts.MaxCIDToGIDMapBytes > int64(int(^uint(0)>>1)) || opts.MaxFontProgramBytes > int64(int(^uint(0)>>1)) {
		return nil, fmt.Errorf("Type 0 font stream limit exceeds platform allocation range")
	}
	if err := requireName(dict["Type"], "Font", "Type 0 /Type"); err != nil {
		return nil, err
	}
	if err := requireName(dict["Subtype"], "Type0", "Type 0 /Subtype"); err != nil {
		return nil, err
	}
	baseFont, err := requiredName(dict["BaseFont"], "Type 0 /BaseFont")
	if err != nil {
		return nil, err
	}

	encoding, err := parseType0Encoding(dict["Encoding"], opts)
	if err != nil {
		return nil, fmt.Errorf("Type 0 /Encoding: %w", err)
	}
	var toUnicode *CMap
	if value, exists := dict["ToUnicode"]; exists {
		stream, ok := value.(syntax.Stream)
		if !ok {
			return nil, fmt.Errorf("Type 0 /ToUnicode must be a stream")
		}
		data, err := decodeFontStream(stream, opts.DecodeStream, opts.MaxCMapBytes, "ToUnicode")
		if err != nil {
			return nil, err
		}
		toUnicode, err = ParseCMap(data, opts.CMap)
		if err == nil && toUnicode.BaseName() != "" {
			err = fmt.Errorf("ToUnicode CMap usecmap base %q is unresolved", toUnicode.BaseName())
		}
		if err != nil {
			return nil, fmt.Errorf("parse ToUnicode CMap: %w", err)
		}
	}
	characters, err := NewCIDFontCMap(encoding, toUnicode)
	if err != nil {
		return nil, err
	}

	descendants, ok := dict["DescendantFonts"].(syntax.Array)
	if !ok || len(descendants) != 1 {
		return nil, fmt.Errorf("Type 0 /DescendantFonts must be an array containing exactly one font")
	}
	descendant, ok := descendants[0].(syntax.Dictionary)
	if !ok {
		return nil, fmt.Errorf("Type 0 descendant font must be a dictionary")
	}
	subtype, err := requiredName(descendant["Subtype"], "descendant /Subtype")
	if err != nil {
		return nil, err
	}
	if subtype != "CIDFontType0" && subtype != "CIDFontType2" {
		return nil, fmt.Errorf("unsupported descendant CIDFont subtype %q", subtype)
	}
	if err := requireName(descendant["Type"], "Font", "descendant /Type"); err != nil {
		return nil, err
	}
	if _, err := requiredName(descendant["BaseFont"], "descendant /BaseFont"); err != nil {
		return nil, err
	}
	systemInfo, err := parseCIDSystemInfo(descendant["CIDSystemInfo"])
	if err != nil {
		return nil, err
	}
	widths, err := ParseCIDFontWidths(descendant["W"], descendant["DW"], opts.Widths)
	if err != nil {
		return nil, fmt.Errorf("parse descendant horizontal widths: %w", err)
	}
	vertical, err := ParseCIDFontVerticalMetrics(descendant["W2"], descendant["DW2"], opts.VerticalMetrics)
	if err != nil {
		return nil, fmt.Errorf("parse descendant vertical metrics: %w", err)
	}
	metrics := NewCIDFontMetrics(widths, vertical)

	var gidMap *CIDToGIDMap
	if subtype == "CIDFontType2" {
		gidMap = IdentityCIDToGIDMap()
		if value, exists := descendant["CIDToGIDMap"]; exists {
			switch mapping := value.(type) {
			case syntax.Name:
				if string(mapping) != "Identity" {
					return nil, fmt.Errorf("CIDFontType2 /CIDToGIDMap name must be /Identity")
				}
			case syntax.Stream:
				data, err := decodeFontStream(mapping, opts.DecodeStream, opts.MaxCIDToGIDMapBytes, "CIDToGIDMap")
				if err != nil {
					return nil, err
				}
				gidMap, err = ParseCIDToGIDMap(data, int(opts.MaxCIDToGIDMapBytes))
				if err != nil {
					return nil, fmt.Errorf("parse CIDToGIDMap: %w", err)
				}
			default:
				return nil, fmt.Errorf("CIDFontType2 /CIDToGIDMap must be /Identity or a stream")
			}
		}
	} else if _, exists := descendant["CIDToGIDMap"]; exists {
		return nil, fmt.Errorf("CIDFontType0 must not define /CIDToGIDMap")
	}

	font, err := NewType0Font(characters, metrics, gidMap)
	if err != nil { return nil, err }

	var trueTypeProgram *TrueTypeFontProgram
	if descriptorValue, exists := descendant["FontDescriptor"]; exists {
		descriptor, ok := descriptorValue.(syntax.Dictionary)
		if !ok { return nil, fmt.Errorf("descendant /FontDescriptor must be a dictionary") }
		if fontFileValue, exists := descriptor["FontFile2"]; exists {
			if subtype != "CIDFontType2" { return nil, fmt.Errorf("FontFile2 is only valid for CIDFontType2") }
			fontFile, ok := fontFileValue.(syntax.Stream)
			if !ok { return nil, fmt.Errorf("FontDescriptor /FontFile2 must be a stream") }
			maxProgramBytes := opts.MaxFontProgramBytes
			if maxProgramBytes <= 0 { maxProgramBytes = 64 << 20 }
			data, err := decodeFontStream(fontFile, opts.DecodeStream, maxProgramBytes, "FontFile2")
			if err != nil { return nil, err }
			trueTypeProgram, err = ParseTrueTypeFontProgram(data, opts.SFNT)
			if err != nil { return nil, fmt.Errorf("parse FontDescriptor /FontFile2: %w", err) }
		}
	}
	return &Type0FontResource{
		BaseFont: baseFont, DescendantSubtype: subtype,
		SystemInfo: systemInfo, Font: font, TrueType: trueTypeProgram,
	}, nil
}

func parseType0Encoding(value syntax.Object, opts Type0FontDictionaryOptions) (*CMap, error) {
	switch encoding := value.(type) {
	case syntax.Name:
		predefined, err := ParsePredefinedCMap(string(encoding))
		if err != nil {
			return nil, err
		}
		return predefined.CMap, nil
	case syntax.Stream:
		data, err := decodeFontStream(encoding, opts.DecodeStream, opts.MaxCMapBytes, "Encoding")
		if err != nil {
			return nil, err
		}
		cmap, err := ParseCMap(data, opts.CMap)
		if err != nil {
			return nil, fmt.Errorf("parse Encoding CMap: %w", err)
		}
		if cmap.BaseName() != "" {
			return nil, fmt.Errorf("Encoding CMap usecmap base %q is unresolved", cmap.BaseName())
		}
		if len(cmap.cids) == 0 && len(cmap.cidRanges) == 0 {
			return nil, fmt.Errorf("Encoding CMap has no CID mappings")
		}
		return cmap, nil
	default:
		return nil, fmt.Errorf("must be a predefined name or stream")
	}
}

func decodeFontStream(stream syntax.Stream, decode func(syntax.Stream, int64) ([]byte, error), limit int64, label string) ([]byte, error) {
	if decode == nil {
		return nil, fmt.Errorf("%s stream requires an explicit bounded decoder", label)
	}
	data, err := decode(stream, limit)
	if err != nil {
		return nil, fmt.Errorf("decode %s stream: %w", label, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s decoded data exceeds limit %d", label, limit)
	}
	return data, nil
}

func parseCIDSystemInfo(value syntax.Object) (CIDSystemInfo, error) {
	dict, ok := value.(syntax.Dictionary)
	if !ok {
		return CIDSystemInfo{}, fmt.Errorf("descendant /CIDSystemInfo must be a dictionary")
	}
	registry, ok := dict["Registry"].(syntax.String)
	if !ok || len(registry) == 0 {
		return CIDSystemInfo{}, fmt.Errorf("CIDSystemInfo /Registry must be a non-empty string")
	}
	ordering, ok := dict["Ordering"].(syntax.String)
	if !ok || len(ordering) == 0 {
		return CIDSystemInfo{}, fmt.Errorf("CIDSystemInfo /Ordering must be a non-empty string")
	}
	supplement, ok := dict["Supplement"].(syntax.Number)
	if !ok || supplement < 0 || supplement > 4294967295 || supplement != syntax.Number(uint32(supplement)) {
		return CIDSystemInfo{}, fmt.Errorf("CIDSystemInfo /Supplement must be a non-negative uint32 integer")
	}
	return CIDSystemInfo{Registry: string(registry), Ordering: string(ordering), Supplement: uint32(supplement)}, nil
}

func requiredName(value syntax.Object, label string) (string, error) {
	name, ok := value.(syntax.Name)
	if !ok || len(name) == 0 {
		return "", fmt.Errorf("%s must be a non-empty name", label)
	}
	return string(name), nil
}

func requireName(value syntax.Object, expected, label string) error {
	actual, err := requiredName(value, label)
	if err != nil {
		return err
	}
	if actual != expected {
		return fmt.Errorf("%s must be /%s, got /%s", label, expected, actual)
	}
	return nil
}


// ResolveTrueTypeGlyph uses the embedded FontFile2 program retained by this
// resource. Resources without an embedded TrueType program return an explicit
// error rather than fabricating an outline.
func (r *Type0FontResource) ResolveTrueTypeGlyph(data []byte, fontSize float64, baseline TrueTypePathPoint, opts TrueTypeGlyphExpansionOptions) (Type0PDFGlyph, int, error) {
	if r == nil || r.Font == nil { return Type0PDFGlyph{}, 0, fmt.Errorf("Type 0 font resource is nil") }
	if r.TrueType == nil { return Type0PDFGlyph{}, 0, fmt.Errorf("Type 0 font resource has no embedded FontFile2 TrueType program") }
	return r.Font.ResolveTrueTypeGlyph(data, r.TrueType.SFNT, r.TrueType.Loca, r.TrueType.Metrics, fontSize, baseline, opts)
}
