package pdf

import (
	"fmt"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
)

// TracePaths interprets the path operators in a Form content stream with the
// caller CTM and Form /Matrix applied. The Form /BBox is installed as an
// inherited clipping region before the stream starts, so q/Q cannot discard
// it. This method intentionally traces only vector paths in this Form; nested
// XObjects and text remain separate display-list integration work.
func (f *FormXObject) TracePaths(callerCTM geometry.Matrix, maxGraphicsStateDepth int) ([]PathPaint, error) {
	if f == nil {
		return nil, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("nil Form XObject"))
	}
	if !finiteFormMatrix(callerCTM) || !finiteFormMatrix(f.Matrix) {
		return nil, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("caller and Form matrices must be finite"))
	}
	if !finiteRect(f.BBox) {
		return nil, wrapError(ErrMalformedPDF, "form", "TracePaths", fmt.Errorf("Form BBox must be finite and ordered"))
	}
	if maxGraphicsStateDepth < 0 {
		return nil, wrapError(ErrInvalidInput, "form", "TracePaths", fmt.Errorf("graphics-state depth cannot be negative"))
	}
	initialCTM := callerCTM.Mul(f.Matrix)
	if !finiteFormMatrix(initialCTM) {
		return nil, wrapError(ErrMalformedPDF, "form", "TracePaths", fmt.Errorf("caller and Form matrix composition overflows"))
	}
	bboxClip := PathClipRegion{
		Segments: []PathSegment{
			{Kind: PathMove, Points: [3]geometry.Point{initialCTM.Transform(f.BBox.Min)}},
			{Kind: PathLine, Points: [3]geometry.Point{initialCTM.Transform(geometry.Point{X: f.BBox.Max.X, Y: f.BBox.Min.Y})}},
			{Kind: PathLine, Points: [3]geometry.Point{initialCTM.Transform(f.BBox.Max)}},
			{Kind: PathLine, Points: [3]geometry.Point{initialCTM.Transform(geometry.Point{X: f.BBox.Min.X, Y: f.BBox.Max.Y})}},
			{Kind: PathClose},
		},
	}
	for _, segment := range bboxClip.Segments {
		for _, point := range segment.Points {
			if !finitePoint(point) {
				return nil, wrapError(ErrMalformedPDF, "form", "TracePaths", fmt.Errorf("transformed Form BBox is non-finite"))
			}
		}
	}
	return tracePathOperationsWithState(f.Operations, maxGraphicsStateDepth, initialCTM, []PathClipRegion{bboxClip})
}

// BuildPathDisplayList emits this Form's vector path commands in the caller's
// user space. Path coordinates and BBox clips are transformed exactly once.
// It does not expand nested Form/Image XObjects or emit text commands.
func (f *FormXObject) BuildPathDisplayList(callerCTM geometry.Matrix, tolerance float64, maxSegmentsPerPath, maxGraphicsStateDepth int) (*display.List, error) {
	paths, err := f.TracePaths(callerCTM, maxGraphicsStateDepth)
	if err != nil {
		return nil, err
	}
	list, err := displayListFromPaths(paths, tolerance, maxSegmentsPerPath)
	if err != nil {
		return nil, err
	}
	return list, nil
}
