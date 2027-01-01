package font

import (
	"math"
	"testing"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func TestParseCIDFontVerticalMetricsBothW2Forms(t *testing.T) {
	w2 := syntax.Array{
		syntax.Number(1), syntax.Array{
			syntax.Number(-900), syntax.Number(250), syntax.Number(880),
			syntax.Number(-950), syntax.Number(260), syntax.Number(870),
		},
		syntax.Number(10), syntax.Number(12),
		syntax.Number(-1000), syntax.Number(300), syntax.Number(900),
	}
	got, err := ParseCIDFontVerticalMetrics(w2, syntax.Array{syntax.Number(850), syntax.Number(-950)}, CIDFontVerticalMetricsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		cid uint32
		want CIDVerticalMetric
	}{
		{0, CIDVerticalMetric{AdvanceY: -950, OriginY: 850}},
		{1, CIDVerticalMetric{AdvanceY: -900, OriginX: 250, OriginY: 880}},
		{2, CIDVerticalMetric{AdvanceY: -950, OriginX: 260, OriginY: 870}},
		{9, CIDVerticalMetric{AdvanceY: -950, OriginY: 850}},
		{10, CIDVerticalMetric{AdvanceY: -1000, OriginX: 300, OriginY: 900}},
		{12, CIDVerticalMetric{AdvanceY: -1000, OriginX: 300, OriginY: 900}},
		{13, CIDVerticalMetric{AdvanceY: -950, OriginY: 850}},
	}
	for _, tc := range tests {
		if gotMetric := got.Metric(tc.cid); gotMetric != tc.want {
			t.Errorf("Metric(%d) = %+v, want %+v", tc.cid, gotMetric, tc.want)
		}
	}
}

func TestParseCIDFontVerticalMetricsDefault(t *testing.T) {
	got, err := ParseCIDFontVerticalMetrics(nil, nil, CIDFontVerticalMetricsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := CIDVerticalMetric{AdvanceY: -1000, OriginY: 880}
	if got.DefaultMetric() != want || got.Metric(^uint32(0)) != want {
		t.Fatalf("default vertical metric = %+v, want %+v", got.DefaultMetric(), want)
	}
}

func TestParseCIDFontVerticalMetricsRejectsMalformedInput(t *testing.T) {
	tests := []struct {
		name string
		w2 syntax.Object
		dw2 syntax.Object
		opts CIDFontVerticalMetricsOptions
	}{
		{"wrong W2 type", syntax.Number(1), nil, CIDFontVerticalMetricsOptions{}},
		{"missing W2 metric", syntax.Array{syntax.Number(1)}, nil, CIDFontVerticalMetricsOptions{}},
		{"incomplete array triple", syntax.Array{syntax.Number(1), syntax.Array{syntax.Number(-1), syntax.Number(0)}}, nil, CIDFontVerticalMetricsOptions{}},
		{"non-number metric", syntax.Array{syntax.Number(1), syntax.Array{syntax.String("x"), syntax.Number(0), syntax.Number(0)}}, nil, CIDFontVerticalMetricsOptions{}},
		{"non-finite metric", syntax.Array{syntax.Number(1), syntax.Array{syntax.Number(math.Inf(1)), syntax.Number(0), syntax.Number(0)}}, nil, CIDFontVerticalMetricsOptions{}},
		{"wrong DW2 length", nil, syntax.Array{syntax.Number(1)}, CIDFontVerticalMetricsOptions{}},
		{"wrong DW2 type", nil, syntax.Number(1), CIDFontVerticalMetricsOptions{}},
		{"descending range", syntax.Array{syntax.Number(3), syntax.Number(2), syntax.Number(-1), syntax.Number(0), syntax.Number(0)}, nil, CIDFontVerticalMetricsOptions{}},
		{"missing range triple", syntax.Array{syntax.Number(1), syntax.Number(2), syntax.Number(-1), syntax.Number(0)}, nil, CIDFontVerticalMetricsOptions{}},
		{"entry budget", syntax.Array{syntax.Number(1), syntax.Array{syntax.Number(-1), syntax.Number(0), syntax.Number(0), syntax.Number(-1), syntax.Number(0), syntax.Number(0)}}, nil, CIDFontVerticalMetricsOptions{MaxEntries: 1}},
		{"overlap", syntax.Array{syntax.Number(1), syntax.Array{syntax.Number(-1), syntax.Number(0), syntax.Number(0), syntax.Number(-1), syntax.Number(0), syntax.Number(0)}, syntax.Number(2), syntax.Number(3), syntax.Number(-1), syntax.Number(0), syntax.Number(0)}, nil, CIDFontVerticalMetricsOptions{}},
		{"CID overflow", syntax.Array{syntax.Number(^uint32(0)), syntax.Array{syntax.Number(-1), syntax.Number(0), syntax.Number(0), syntax.Number(-1), syntax.Number(0), syntax.Number(0)}}, nil, CIDFontVerticalMetricsOptions{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseCIDFontVerticalMetrics(tc.w2, tc.dw2, tc.opts); err == nil {
				t.Fatal("expected malformed input to fail")
			}
		})
	}
}

func TestCIDFontVerticalMetricsNilReceiver(t *testing.T) {
	var metrics *CIDFontVerticalMetrics
	want := CIDVerticalMetric{AdvanceY: -1000, OriginY: 880}
	if metrics.Metric(1) != want || metrics.DefaultMetric() != want {
		t.Fatal("nil receiver must use PDF default vertical metric")
	}
}
