package font

import "fmt"

// ExpandTrueTypeGlyphWithMetrics expands gid and resolves the horizontal
// metric selected by USE_MY_METRICS. The returned metric is the metric that
// callers should use for the composite glyph's advance and side bearing.
// The existing ExpandTrueTypeGlyph API remains available when metrics are
// managed separately.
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

	_, _, rangeOK := loca.GlyphRange(gid)
	if !rangeOK {
		return TrueTypeGlyphMetric{}, fmt.Errorf("TrueType glyph ID %d is out of range", gid)
	}
	_, parseErr := ParseTrueTypeGlyph(sfnt, loca, gid, TrueTypeGlyphOptions{MaxGlyphBytes: maxGlyphBytes})
	if parseErr == nil {
		return ownMetric, nil
	}
	if !isTrueTypeCompositeUnsupported(parseErr) {
		return TrueTypeGlyphMetric{}, parseErr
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
