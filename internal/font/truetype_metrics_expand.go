package font

import "fmt"

// ExpandTrueTypeGlyphWithMetrics expands gid and resolves the horizontal
// metric selected by USE_MY_METRICS. The returned metric is the metric that
// callers should use for the composite glyph's advance and side bearing.
// The existing ExpandTrueTypeGlyph API remains available when metrics are
// managed separately.
func validateTrueTypeMetricsLoca(metrics *TrueTypeMetrics, loca *TrueTypeLoca) error {
	if metrics == nil || loca == nil {
		return fmt.Errorf("TrueType metrics and loca are required")
	}
	if loca.GlyphCount() != metrics.Maxp.NumGlyphs {
		return fmt.Errorf("TrueType loca glyph count %d does not match metrics maxp glyph count %d", loca.GlyphCount(), metrics.Maxp.NumGlyphs)
	}
	return nil
}

func ExpandTrueTypeGlyphWithMetrics(
	sfnt *SFNT,
	loca *TrueTypeLoca,
	metrics *TrueTypeMetrics,
	gid uint16,
	opts TrueTypeGlyphExpansionOptions,
) (*TrueTypeGlyph, TrueTypeGlyphMetric, error) {
	if sfnt == nil || loca == nil || metrics == nil {
		return nil, TrueTypeGlyphMetric{}, fmt.Errorf("TrueType metric-aware expansion requires SFNT, loca, and metrics")
	}
	if err := validateTrueTypeMetricsLoca(metrics, loca); err != nil {
		return nil, TrueTypeGlyphMetric{}, err
	}
	if _, ok := metrics.GlyphMetric(gid); !ok {
		return nil, TrueTypeGlyphMetric{}, fmt.Errorf("TrueType glyph ID %d has no horizontal metric", gid)
	}
	glyph, err := ExpandTrueTypeGlyph(sfnt, loca, gid, opts)
	if err != nil {
		return nil, TrueTypeGlyphMetric{}, err
	}
	maxDepth := opts.MaxDepth
	if maxDepth <= 0 {
		maxDepth = defaultTrueTypeMaxCompositeDepth
	}
	maxGlyphBytes := opts.MaxGlyphBytes
	if maxGlyphBytes <= 0 {
		maxGlyphBytes = defaultTrueTypeMaxGlyphBytes
	}
	maxComponents := opts.MaxComponentsPerGlyph
	if maxComponents <= 0 {
		maxComponents = defaultTrueTypeMaxComponents
	}
	metric, err := resolveTrueTypeGlyphMetric(sfnt, loca, metrics, gid, 0, maxDepth, maxGlyphBytes, maxComponents, make(map[uint16]bool))
	if err != nil {
		return nil, TrueTypeGlyphMetric{}, err
	}
	return glyph, metric, nil
}

// resolveTrueTypeGlyphMetric follows only the component selected by
// USE_MY_METRICS. This mirrors the recursive outline hierarchy without
// expanding or copying point data a second time.
func resolveTrueTypeGlyphMetric(
	sfnt *SFNT,
	loca *TrueTypeLoca,
	metrics *TrueTypeMetrics,
	gid uint16,
	depth, maxDepth, maxGlyphBytes, maxComponents int,
	active map[uint16]bool,
) (TrueTypeGlyphMetric, error) {
	ownMetric, ok := metrics.GlyphMetric(gid)
	if !ok {
		return TrueTypeGlyphMetric{}, fmt.Errorf("TrueType glyph ID %d has no horizontal metric", gid)
	}
	if depth > maxDepth {
		return TrueTypeGlyphMetric{}, fmt.Errorf("TrueType metric inheritance exceeds depth limit %d", maxDepth)
	}
	if active[gid] {
		return TrueTypeGlyphMetric{}, fmt.Errorf("TrueType metric inheritance cycle detected at GID %d", gid)
	}
	active[gid] = true
	defer delete(active, gid)

	start, end, rangeOK := loca.GlyphRange(gid)
	if !rangeOK {
		return TrueTypeGlyphMetric{}, fmt.Errorf("TrueType glyph ID %d is out of range", gid)
	}
	glyphLength := int64(end - start)
	if glyphLength == 0 {
		return ownMetric, nil
	}
	if glyphLength < 10 || glyphLength > int64(maxGlyphBytes) {
		return TrueTypeGlyphMetric{}, fmt.Errorf("TrueType glyph %d length %d is outside allowed range", gid, glyphLength)
	}
	// Only the contour-count field is needed to distinguish a simple glyph
	// from a composite. Avoid decoding and allocating the simple outline a
	// second time after ExpandTrueTypeGlyph has already validated it.
	header, err := sfnt.ReadTableRange("glyf", int64(start), 2, 2)
	if err != nil {
		return TrueTypeGlyphMetric{}, fmt.Errorf("read TrueType glyph %d metric header: %w", gid, err)
	}
	if int16(uint16(header[0])<<8|uint16(header[1])) != -1 {
		return ownMetric, nil
	}
	composite, err := ParseTrueTypeCompositeGlyph(sfnt, loca, gid, TrueTypeCompositeOptions{
		MaxGlyphBytes: maxGlyphBytes,
		MaxComponents: maxComponents,
	})
	if err != nil {
		return TrueTypeGlyphMetric{}, err
	}

	var selected uint16
	found := false
	for _, component := range composite.Components {
		if component.Flags&trueTypeCompositeUseMyMetrics == 0 {
			continue
		}
		if found {
			return TrueTypeGlyphMetric{}, fmt.Errorf("TrueType composite glyph %d has multiple USE_MY_METRICS components", gid)
		}
		selected = component.GlyphID
		found = true
	}
	if !found {
		return ownMetric, nil
	}
	return resolveTrueTypeGlyphMetric(sfnt, loca, metrics, selected, depth+1, maxDepth, maxGlyphBytes, maxComponents, active)
}
