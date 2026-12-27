package font

import (
	"fmt"
	"math"
	"sort"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// CIDFontWidthOptions bounds the number of explicit CID width entries retained
// while parsing a CIDFont /W array.
type CIDFontWidthOptions struct {
	MaxEntries int
}

type cidWidthRange struct {
	first uint32
	last  uint32
	widths []float64
	width float64
}

// CIDFontWidths stores horizontal CIDFont widths in PDF text-space units.
// Explicit /W ranges are retained compactly; array-form ranges retain only
// their explicitly supplied widths. The default /DW width applies to all
// CIDs not covered by /W.
type CIDFontWidths struct {
	defaultWidth float64
	ranges []cidWidthRange
}

// ParseCIDFontWidths parses a CIDFont's /W and optional /DW values.
// A nil W means no explicit widths; a nil DW selects the PDF default of 1000.
// W supports both PDF forms: c [w1 ... wn] and cfirst clast w.
// Invalid types, non-integral CID bounds, negative/non-finite widths,
// overlapping ranges, and excessive entries are rejected.
func ParseCIDFontWidths(w, dw syntax.Object, opts CIDFontWidthOptions) (*CIDFontWidths, error) {
	if opts.MaxEntries <= 0 {
		opts.MaxEntries = 1 << 20
	}
	defaultWidth := float64(1000)
	if dw != nil {
		value, ok := dw.(syntax.Number)
		if !ok {
			return nil, fmt.Errorf("CIDFont /DW must be a number")
		}
		if !validCIDWidth(float64(value)) {
			return nil, fmt.Errorf("CIDFont /DW must be finite and non-negative")
		}
		defaultWidth = float64(value)
	}

	result := &CIDFontWidths{defaultWidth: defaultWidth}
	if w == nil {
		return result, nil
	}
	array, ok := w.(syntax.Array)
	if !ok {
		return nil, fmt.Errorf("CIDFont /W must be an array")
	}

	entries := 0
	for i := 0; i < len(array); {
		first, ok := cidInteger(array[i])
		if !ok {
			return nil, fmt.Errorf("CIDFont /W entry %d must start with an integer CID", i)
		}
		i++
		if i >= len(array) {
			return nil, fmt.Errorf("CIDFont /W is missing widths after CID %d", first)
		}

		switch value := array[i].(type) {
		case syntax.Array:
			i++
			if len(value) == 0 {
				return nil, fmt.Errorf("CIDFont /W width array for CID %d is empty", first)
			}
			if uint64(len(value)-1) > uint64(^uint32(0)-first) {
				return nil, fmt.Errorf("CIDFont /W width array CID range overflows")
			}
			if len(value) > opts.MaxEntries-entries {
				return nil, fmt.Errorf("CIDFont /W exceeds entry limit %d", opts.MaxEntries)
			}
			widths := make([]float64, len(value))
			for j, item := range value {
				number, ok := item.(syntax.Number)
				if !ok || !validCIDWidth(float64(number)) {
					return nil, fmt.Errorf("CIDFont /W width %d for CID %d must be finite and non-negative", j, first+uint32(j))
				}
				widths[j] = float64(number)
			}
			result.ranges = append(result.ranges, cidWidthRange{
				first: first, last: first + uint32(len(widths)-1), widths: widths,
			})
			entries += len(widths)

		default:
			last, ok := cidInteger(value)
			if !ok {
				return nil, fmt.Errorf("CIDFont /W range after CID %d must contain an integer end CID", first)
			}
			i++
			if last < first {
				return nil, fmt.Errorf("CIDFont /W range end %d precedes start %d", last, first)
			}
			if i >= len(array) {
				return nil, fmt.Errorf("CIDFont /W range %d-%d is missing its width", first, last)
			}
			number, ok := array[i].(syntax.Number)
			if !ok || !validCIDWidth(float64(number)) {
				return nil, fmt.Errorf("CIDFont /W range %d-%d width must be finite and non-negative", first, last)
			}
			i++
			count := uint64(last)-uint64(first)+1
			if count > uint64(opts.MaxEntries-entries) {
				return nil, fmt.Errorf("CIDFont /W exceeds entry limit %d", opts.MaxEntries)
			}
			result.ranges = append(result.ranges, cidWidthRange{
				first: first, last: last, width: float64(number),
			})
			entries += int(count)
		}
	}

	sort.Slice(result.ranges, func(i, j int) bool {
		return result.ranges[i].first < result.ranges[j].first
	})
	for i := 1; i < len(result.ranges); i++ {
		if result.ranges[i].first <= result.ranges[i-1].last {
			return nil, fmt.Errorf("CIDFont /W contains overlapping CID ranges")
		}
	}
	return result, nil
}

// Width returns the explicit horizontal width for cid, or the /DW default.
func (w *CIDFontWidths) Width(cid uint32) float64 {
	if w == nil {
		return 1000
	}
	i := sort.Search(len(w.ranges), func(i int) bool {
		return w.ranges[i].last >= cid
	})
	if i == len(w.ranges) || cid < w.ranges[i].first {
		return w.defaultWidth
	}
	r := w.ranges[i]
	if r.widths != nil {
		return r.widths[int(cid-r.first)]
	}
	return r.width
}

// DefaultWidth returns the configured /DW value, or 1000 for a nil receiver.
func (w *CIDFontWidths) DefaultWidth() float64 {
	if w == nil {
		return 1000
	}
	return w.defaultWidth
}

func cidInteger(obj syntax.Object) (uint32, bool) {
	number, ok := obj.(syntax.Number)
	if !ok {
		return 0, false
	}
	value := float64(number)
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > float64(^uint32(0)) || math.Trunc(value) != value {
		return 0, false
	}
	return uint32(value), true
}

func validCIDWidth(width float64) bool {
	return !math.IsNaN(width) && !math.IsInf(width, 0) && width >= 0
}
