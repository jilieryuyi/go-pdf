package font

import (
	"fmt"
	"math"
	"sort"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// CIDFontVerticalMetricsOptions bounds the number of explicit CID metric
// triples retained while parsing a CIDFont /W2 array.
type CIDFontVerticalMetricsOptions struct {
	MaxEntries int
}

type cidVerticalMetricRange struct {
	first, last uint32
	metrics []CIDVerticalMetric
	metric CIDVerticalMetric
}

// CIDVerticalMetric describes one glyph's vertical displacement and origin.
// Values use PDF text-space units: AdvanceY is the vertical displacement;
// OriginX and OriginY locate the vertical origin relative to the glyph origin.
type CIDVerticalMetric struct {
	AdvanceY float64
	OriginX  float64
	OriginY  float64
}

// CIDFontVerticalMetrics stores /DW2 defaults and /W2 overrides.
type CIDFontVerticalMetrics struct {
	defaultMetric CIDVerticalMetric
	ranges []cidVerticalMetricRange
}

// ParseCIDFontVerticalMetrics parses optional CIDFont /W2 and /DW2 values.
// /DW2 is [defaultOriginY defaultAdvanceY]; when absent the PDF defaults are
// [880 -1000]. /W2 supports c [w1y v1x v1y ...] and
// cfirst clast w1y v1x v1y. Values may be signed but must be finite.
func ParseCIDFontVerticalMetrics(w2, dw2 syntax.Object, opts CIDFontVerticalMetricsOptions) (*CIDFontVerticalMetrics, error) {
	if opts.MaxEntries <= 0 {
		opts.MaxEntries = 1 << 20
	}
	defaultMetric := CIDVerticalMetric{AdvanceY: -1000, OriginX: 0, OriginY: 880}
	if dw2 != nil {
		array, ok := dw2.(syntax.Array)
		if !ok || len(array) != 2 {
			return nil, fmt.Errorf("CIDFont /DW2 must be an array of two numbers")
		}
		originY, ok1 := finiteCIDMetricNumber(array[0])
		advanceY, ok2 := finiteCIDMetricNumber(array[1])
		if !ok1 || !ok2 {
			return nil, fmt.Errorf("CIDFont /DW2 values must be finite numbers")
		}
		defaultMetric.OriginY = originY
		defaultMetric.AdvanceY = advanceY
	}

	result := &CIDFontVerticalMetrics{defaultMetric: defaultMetric}
	if w2 == nil {
		return result, nil
	}
	array, ok := w2.(syntax.Array)
	if !ok {
		return nil, fmt.Errorf("CIDFont /W2 must be an array")
	}

	entries := 0
	for i := 0; i < len(array); {
		first, ok := cidInteger(array[i])
		if !ok {
			return nil, fmt.Errorf("CIDFont /W2 entry %d must start with an integer CID", i)
		}
		i++
		if i >= len(array) {
			return nil, fmt.Errorf("CIDFont /W2 is missing vertical metrics after CID %d", first)
		}
		switch value := array[i].(type) {
		case syntax.Array:
			i++
			if len(value) == 0 || len(value)%3 != 0 {
				return nil, fmt.Errorf("CIDFont /W2 metric array for CID %d must contain non-empty triples", first)
			}
			count := len(value) / 3
			if uint64(count-1) > uint64(^uint32(0)-first) {
				return nil, fmt.Errorf("CIDFont /W2 metric array CID range overflows")
			}
			if count > opts.MaxEntries-entries {
				return nil, fmt.Errorf("CIDFont /W2 exceeds entry limit %d", opts.MaxEntries)
			}
			metrics := make([]CIDVerticalMetric, count)
			for j := 0; j < count; j++ {
				metric, ok := parseCIDVerticalMetric(value[j*3:j*3+3])
				if !ok {
					return nil, fmt.Errorf("CIDFont /W2 metric triple %d for CID %d contains a non-finite or non-number value", j, first+uint32(j))
				}
				metrics[j] = metric
			}
			result.ranges = append(result.ranges, cidVerticalMetricRange{
				first: first, last: first + uint32(count-1), metrics: metrics,
			})
			entries += count
		default:
			last, ok := cidInteger(value)
			if !ok {
				return nil, fmt.Errorf("CIDFont /W2 range after CID %d must contain an integer end CID", first)
			}
			i++
			if last < first {
				return nil, fmt.Errorf("CIDFont /W2 range end %d precedes start %d", last, first)
			}
			if i+3 > len(array) {
				return nil, fmt.Errorf("CIDFont /W2 range %d-%d is missing its metric triple", first, last)
			}
			metric, ok := parseCIDVerticalMetric(array[i:i+3])
			if !ok {
				return nil, fmt.Errorf("CIDFont /W2 range %d-%d contains a non-finite or non-number metric", first, last)
			}
			i += 3
			count := uint64(last)-uint64(first)+1
			if count > uint64(opts.MaxEntries-entries) {
				return nil, fmt.Errorf("CIDFont /W2 exceeds entry limit %d", opts.MaxEntries)
			}
			result.ranges = append(result.ranges, cidVerticalMetricRange{
				first: first, last: last, metric: metric,
			})
			entries += int(count)
		}
	}

	sort.Slice(result.ranges, func(i, j int) bool {
		return result.ranges[i].first < result.ranges[j].first
	})
	for i := 1; i < len(result.ranges); i++ {
		if result.ranges[i].first <= result.ranges[i-1].last {
			return nil, fmt.Errorf("CIDFont /W2 contains overlapping CID ranges")
		}
	}
	return result, nil
}

// Metric returns the explicit vertical metric for cid or the /DW2 default.
func (m *CIDFontVerticalMetrics) Metric(cid uint32) CIDVerticalMetric {
	if m == nil {
		return CIDVerticalMetric{AdvanceY: -1000, OriginY: 880}
	}
	i := sort.Search(len(m.ranges), func(i int) bool {
		return m.ranges[i].last >= cid
	})
	if i == len(m.ranges) || cid < m.ranges[i].first {
		return m.defaultMetric
	}
	r := m.ranges[i]
	if r.metrics != nil {
		return r.metrics[int(cid-r.first)]
	}
	return r.metric
}

// DefaultMetric returns the configured /DW2 metric, or the PDF default.
func (m *CIDFontVerticalMetrics) DefaultMetric() CIDVerticalMetric {
	if m == nil {
		return CIDVerticalMetric{AdvanceY: -1000, OriginY: 880}
	}
	return m.defaultMetric
}

func parseCIDVerticalMetric(values []syntax.Object) (CIDVerticalMetric, bool) {
	if len(values) != 3 {
		return CIDVerticalMetric{}, false
	}
	advanceY, ok1 := finiteCIDMetricNumber(values[0])
	originX, ok2 := finiteCIDMetricNumber(values[1])
	originY, ok3 := finiteCIDMetricNumber(values[2])
	if !ok1 || !ok2 || !ok3 {
		return CIDVerticalMetric{}, false
	}
	return CIDVerticalMetric{AdvanceY: advanceY, OriginX: originX, OriginY: originY}, true
}

func finiteCIDMetricNumber(value syntax.Object) (float64, bool) {
	number, ok := value.(syntax.Number)
	if !ok {
		return 0, false
	}
	result := float64(number)
	return result, !math.IsNaN(result) && !math.IsInf(result, 0)
}
