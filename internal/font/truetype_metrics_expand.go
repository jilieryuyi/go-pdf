package font

import ("fmt"; "math")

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
type trueTypePhantomPoint struct {
	x float64
	y float64
}

type trueTypeHorizontalPhantoms struct {
	left  trueTypePhantomPoint
	right trueTypePhantomPoint
}

func trueTypeOwnHorizontalPhantoms(xMin int16, metric TrueTypeGlyphMetric) trueTypeHorizontalPhantoms {
	leftX := float64(xMin) - float64(metric.LeftSideBearing)
	return trueTypeHorizontalPhantoms{
		left: trueTypePhantomPoint{x: leftX},
		right: trueTypePhantomPoint{x: leftX + float64(metric.AdvanceWidth)},
	}
}

func resolveTrueTypeGlyphMetric(
	sfnt *SFNT,
	loca *TrueTypeLoca,
	metrics *TrueTypeMetrics,
	gid uint16,
	depth, maxDepth, maxGlyphBytes, maxComponents int,
	active map[uint16]bool,
) (TrueTypeGlyphMetric, error) {
	phantoms, xMin, err := resolveTrueTypeHorizontalPhantoms(sfnt, loca, metrics, gid, depth, maxDepth, maxGlyphBytes, maxComponents, active)
	if err != nil {
		return TrueTypeGlyphMetric{}, err
	}
	advance := math.Round(phantoms.right.x - phantoms.left.x)
	leftBearing := math.Round(float64(xMin) - phantoms.left.x)
	if advance < 0 || advance > math.MaxUint16 {
		return TrueTypeGlyphMetric{}, fmt.Errorf("TrueType glyph %d transformed advance width %g is outside uint16 range", gid, advance)
	}
	if leftBearing < math.MinInt16 || leftBearing > math.MaxInt16 {
		return TrueTypeGlyphMetric{}, fmt.Errorf("TrueType glyph %d transformed left side bearing %g is outside int16 range", gid, leftBearing)
	}
	return TrueTypeGlyphMetric{AdvanceWidth:uint16(advance), LeftSideBearing:int16(leftBearing)}, nil
}

// resolveTrueTypeHorizontalPhantoms follows USE_MY_METRICS while carrying
// both horizontal phantom points through each selected component transform.
// Keeping the points in two dimensions matters for nested mixed-axis matrices.
func resolveTrueTypeHorizontalPhantoms(
	sfnt *SFNT,
	loca *TrueTypeLoca,
	metrics *TrueTypeMetrics,
	gid uint16,
	depth, maxDepth, maxGlyphBytes, maxComponents int,
	active map[uint16]bool,
) (trueTypeHorizontalPhantoms, int16, error) {
	ownMetric, ok := metrics.GlyphMetric(gid)
	if !ok {
		return trueTypeHorizontalPhantoms{}, 0, fmt.Errorf("TrueType glyph ID %d has no horizontal metric", gid)
	}
	if depth > maxDepth {
		return trueTypeHorizontalPhantoms{}, 0, fmt.Errorf("TrueType metric inheritance exceeds depth limit %d", maxDepth)
	}
	if active[gid] {
		return trueTypeHorizontalPhantoms{}, 0, fmt.Errorf("TrueType metric inheritance cycle detected at GID %d", gid)
	}
	active[gid] = true
	defer delete(active, gid)

	start, end, rangeOK := loca.GlyphRange(gid)
	if !rangeOK {
		return trueTypeHorizontalPhantoms{}, 0, fmt.Errorf("TrueType glyph ID %d is out of range", gid)
	}
	glyphLength := int64(end - start)
	if glyphLength == 0 {
		return trueTypeOwnHorizontalPhantoms(0, ownMetric), 0, nil
	}
	if glyphLength < 10 || glyphLength > int64(maxGlyphBytes) {
		return trueTypeHorizontalPhantoms{}, 0, fmt.Errorf("TrueType glyph %d length %d is outside allowed range", gid, glyphLength)
	}
	header, err := sfnt.ReadTableRange("glyf", int64(start), 10, 10)
	if err != nil {
		return trueTypeHorizontalPhantoms{}, 0, fmt.Errorf("read TrueType glyph %d metric header: %w", gid, err)
	}
	xMin := int16(uint16(header[2])<<8 | uint16(header[3]))
	if int16(uint16(header[0])<<8|uint16(header[1])) != -1 {
		return trueTypeOwnHorizontalPhantoms(xMin, ownMetric), xMin, nil
	}
	composite, err := ParseTrueTypeCompositeGlyph(sfnt, loca, gid, TrueTypeCompositeOptions{MaxGlyphBytes:maxGlyphBytes, MaxComponents:maxComponents})
	if err != nil {
		return trueTypeHorizontalPhantoms{}, 0, err
	}
	var selected *TrueTypeCompositeComponent
	for index := range composite.Components {
		component := &composite.Components[index]
		if component.Flags&trueTypeCompositeUseMyMetrics == 0 {
			continue
		}
		if selected != nil {
			return trueTypeHorizontalPhantoms{}, 0, fmt.Errorf("TrueType composite glyph %d has multiple USE_MY_METRICS components", gid)
		}
		selected = component
	}
	if selected == nil {
		return trueTypeOwnHorizontalPhantoms(xMin, ownMetric), xMin, nil
	}
	if !selected.ArgsAreXY {
		return trueTypeHorizontalPhantoms{}, 0, fmt.Errorf("TrueType composite glyph %d selects point-attached USE_MY_METRICS component; phantom placement is not yet supported", gid)
	}
	child, _, err := resolveTrueTypeHorizontalPhantoms(sfnt, loca, metrics, selected.GlyphID, depth+1, maxDepth, maxGlyphBytes, maxComponents, active)
	if err != nil {
		return trueTypeHorizontalPhantoms{}, 0, err
	}
	dx, dy := trueTypeComponentXYOffset(*selected)
	transform := func(point trueTypePhantomPoint) trueTypePhantomPoint {
		return trueTypePhantomPoint{
			x: point.x*selected.XX + point.y*selected.XY + dx,
			y: point.x*selected.YX + point.y*selected.YY + dy,
		}
	}
	child.left = transform(child.left)
	child.right = transform(child.right)
	if !isFiniteTrueType(child.left.x) || !isFiniteTrueType(child.left.y) || !isFiniteTrueType(child.right.x) || !isFiniteTrueType(child.right.y) {
		return trueTypeHorizontalPhantoms{}, 0, fmt.Errorf("TrueType glyph %d phantom transform produced non-finite coordinates", gid)
	}
	return child, xMin, nil
}
