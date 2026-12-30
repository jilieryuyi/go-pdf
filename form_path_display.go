package pdf

import (
	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
)

// TracePaths interprets the path operators in a Form content stream with the
// caller CTM and Form /Matrix applied. The Form /BBox is installed as an
// inherited clipping region before the stream starts, so q/Q cannot discard
// it. This method intentionally traces only vector paths in this Form; nested
// XObjects and text remain separate display-list integration work.
func (f *FormXObject) TracePaths(callerCTM geometry.Matrix, maxGraphicsStateDepth int) ([]PathPaint, error) {
	return f.tracePathsWithClips(callerCTM, nil, maxGraphicsStateDepth)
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
