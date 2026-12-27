package display

import (
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/geometry"
)

const (
	DefaultFillSamplesPerAxis = 4
	DefaultMaxFillSampleEvaluations = 64 << 20
	// DefaultMaxFillPointEvaluations bounds worst-case source-point visits
	// across all samples in one tile.
	DefaultMaxFillPointEvaluations = 64 << 20
	// DefaultMaxFillGeometryElements bounds retained contour descriptors and
	// source points visited by fill and active-clip predicates.
	DefaultMaxFillGeometryElements = 1 << 18
)

// FillRasterOptions bounds supersampling work and path complexity for one tile.
// SamplesPerAxis selects an N×N regular grid per pixel; non-positive values use 4×4.
// MaxSampleEvaluations bounds total point-in-path predicate invocations.
// MaxPointEvaluations bounds worst-case source-point visits across all samples.
// MaxGeometryElements bounds contour descriptors and source points traversed;
// non-positive values use DefaultMaxFillGeometryElements.
type FillRasterOptions struct {
	SamplesPerAxis int
	MaxSampleEvaluations int
	MaxPointEvaluations int
	MaxGeometryElements int
}

// RasterizePathFillMask writes an 8-bit coverage mask for one filled path.
// dst must contain exactly tile.Width*tile.Height bytes in row-major order.
// Tile coordinates and the path transform use the same target coordinate
// system. Fill and active-clip contours are transformed once into target
// space before sampling, avoiding per-sample inverse-transform roundoff.
// This function rasterizes fill coverage only: stroke expansion, color,
// compositing, and final pixel format are backend responsibilities.
func RasterizePathFillMask(path *Path, transform geometry.Matrix, tile Tile, options FillRasterOptions, dst []byte) error {
	if tile.X < 0 || tile.Y < 0 || tile.Width <= 0 || tile.Height <= 0 {
		return fmt.Errorf("tile has invalid target rectangle")
	}
	maxInt := int(^uint(0) >> 1)
	if tile.X > maxInt-tile.Width || tile.Y > maxInt-tile.Height {
		return fmt.Errorf("tile target rectangle overflows int")
	}
	if tile.Width > maxInt/tile.Height {
		return fmt.Errorf("tile pixel count overflows int")
	}
	pixels := tile.Width * tile.Height
	if len(dst) != pixels {
		return fmt.Errorf("fill mask length %d does not match tile pixel count %d", len(dst), pixels)
	}
	samples := options.SamplesPerAxis
	if samples <= 0 { samples = DefaultFillSamplesPerAxis }
	if samples > 8 {
		return fmt.Errorf("samples per axis %d exceeds maximum 8", samples)
	}
	maxEvaluations := options.MaxSampleEvaluations
	if maxEvaluations <= 0 { maxEvaluations = DefaultMaxFillSampleEvaluations }
	if samples > maxInt/samples {
		return fmt.Errorf("fill raster sample evaluation budget exceeded")
	}
	predicatesPerSample := 1
	if path != nil && path.Fill {
		if len(path.ActiveClips) == maxInt { return fmt.Errorf("fill raster sample evaluation budget exceeded") }
		predicatesPerSample += len(path.ActiveClips)
	}
	if samples*samples > maxInt/predicatesPerSample ||
		pixels > maxEvaluations/(samples*samples*predicatesPerSample) {
		return fmt.Errorf("fill raster sample evaluation budget exceeded")
	}
	if _, ok := transform.Inverse(); !ok {
		return fmt.Errorf("path-to-target transform is not invertible")
	}
	if path == nil || !path.Fill {
		clear(dst)
		return nil
	}

	// Bound the aggregate geometry traversed by point-in-path predicates and
	// the descriptor slices allocated below. Validate before clearing dst so a
	// rejected complex path leaves the caller's previous pixels untouched.
	geometryLimit := options.MaxGeometryElements
	if geometryLimit <= 0 { geometryLimit = DefaultMaxFillGeometryElements }
	geometryElements := 0
	pointElements := 0
	reserveGeometry := func(count int) error {
		if count < 0 || count > geometryLimit-geometryElements {
			return fmt.Errorf("fill raster geometry budget exceeded")
		}
		geometryElements += count
		return nil
	}
	chargeContours := func(contours []Contour) error {
		for _, contour := range contours {
			if err := reserveGeometry(1); err != nil { return err } // descriptor
			if err := reserveGeometry(len(contour.Points)); err != nil { return err }
			pointElements += len(contour.Points) // bounded by geometryLimit above
			for _, point := range contour.Points {
				if math.IsNaN(point.X) || math.IsNaN(point.Y) ||
					math.IsInf(point.X, 0) || math.IsInf(point.Y, 0) {
					return fmt.Errorf("fill raster geometry contains a non-finite point")
				}
			}
		}
		return nil
	}
	if err := chargeContours(path.Contours); err != nil { return err }
	if err := reserveGeometry(len(path.ActiveClips)); err != nil { return err }
	for _, clip := range path.ActiveClips {
		if err := chargeContours(clip.Contours); err != nil { return err }
	}
	maxPointEvaluations := options.MaxPointEvaluations
	if maxPointEvaluations <= 0 { maxPointEvaluations = DefaultMaxFillPointEvaluations }
	sampleCount := samples * samples
	if pointElements > 0 &&
		(pixels > maxPointEvaluations/sampleCount ||
			pointElements > maxPointEvaluations/(pixels*sampleCount)) {
		return fmt.Errorf("fill raster point evaluation budget exceeded")
	}

	// Transform every contour once, before mutating dst. Besides avoiding
	// an inverse transform for every sample, this gives fill and clip edges
	// exactly the same target-space coordinates as explicitly transformed
	// paths, including under shears and other non-axis-aligned matrices.
	fillContours, err := rasterTransformContours(path.Contours, transform)
	if err != nil {
		return fmt.Errorf("transform fill geometry: %w", err)
	}
	clipContours := make([][][]geometry.Point, len(path.ActiveClips))
	for i, clip := range path.ActiveClips {
		clipContours[i], err = rasterTransformContours(clip.Contours, transform)
		if err != nil {
			return fmt.Errorf("transform active clip %d geometry: %w", i, err)
		}
	}

	clear(dst)
	for y := 0; y < tile.Height; y++ {
		for x := 0; x < tile.Width; x++ {
			covered := 0
			for sy := 0; sy < samples; sy++ {
				for sx := 0; sx < samples; sx++ {
					target := geometry.Point{
						X: float64(tile.X+x) + (float64(sx)+0.5)/float64(samples),
						Y: float64(tile.Y+y) + (float64(sy)+0.5)/float64(samples),
					}
					visible := geometry.ContainsPath(fillContours, target, pathFillRule(path.EvenOdd))
					if visible {
						for i, clip := range path.ActiveClips {
							rule := geometry.FillRuleNonZero
							if clip.EvenOdd { rule = geometry.FillRuleEvenOdd }
							if !geometry.ContainsPath(clipContours[i], target, rule) { visible = false; break }
						}
					}
					if visible { covered++ }
				}
			}
			dst[y*tile.Width+x] = uint8((covered*255 + sampleCount/2) / sampleCount)
		}
	}
	return nil
}


// rasterPolygonContours prepares the immutable polygon views used by the
// geometry predicates. Contours with fewer than three vertices enclose no area.
func rasterPolygonContours(contours []Contour) [][]geometry.Point {
	polygons := make([][]geometry.Point, 0, len(contours))
	for _, contour := range contours {
		if len(contour.Points) >= 3 { polygons = append(polygons, contour.Points) }
	}
	return polygons
}


// rasterTransformContours converts source contours to target-space polygon
// views. The caller validates source geometry budgets and finiteness first;
// this helper rejects overflow introduced by the affine transform.
func rasterTransformContours(contours []Contour, transform geometry.Matrix) ([][]geometry.Point, error) {
	polygons := make([][]geometry.Point, 0, len(contours))
	for contourIndex, contour := range contours {
		if len(contour.Points) < 3 {
			continue
		}
		points := make([]geometry.Point, len(contour.Points))
		for pointIndex, point := range contour.Points {
			transformed := transform.Transform(point)
			if math.IsNaN(transformed.X) || math.IsNaN(transformed.Y) ||
				math.IsInf(transformed.X, 0) || math.IsInf(transformed.Y, 0) {
				return nil, fmt.Errorf("contour %d point %d transforms to a non-finite coordinate", contourIndex, pointIndex)
			}
			points[pointIndex] = transformed
		}
		polygons = append(polygons, points)
	}
	return polygons, nil
}
