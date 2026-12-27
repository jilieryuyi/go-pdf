package display

import (
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/geometry"
)

// DefaultMaxClipDepth bounds the number of simultaneously active clip paths.
const DefaultMaxClipDepth = 256

// ClipStack represents the intersection of all pushed PDF clipping paths.
// It stores snapshots so later mutation of a source Path cannot change an
// already-established clipping region.
type ClipStack struct {
	paths []*Path
	maxDepth int
	savedDepths []int
}

// NewClipStack creates an empty (unrestricted) clip stack. A non-positive
// maxDepth selects DefaultMaxClipDepth.
func NewClipStack(maxDepth int) *ClipStack {
	if maxDepth <= 0 { maxDepth = DefaultMaxClipDepth }
	return &ClipStack{maxDepth:maxDepth}
}

// Push intersects the active clip with path's pending clipping region.
func (s *ClipStack) Push(path *Path) error {
	if s == nil { return fmt.Errorf("nil clip stack") }
	if path == nil || !path.Clip { return fmt.Errorf("path does not define a clipping region") }
	if len(s.paths) >= s.maxDepth { return fmt.Errorf("clip depth exceeds limit %d",s.maxDepth) }
	snapshot:=*path
	snapshot.Contours=make([]Contour,len(path.Contours))
	for i,contour:=range path.Contours {
		snapshot.Contours[i]=Contour{Closed:true,Points:append([]geometry.Point(nil),contour.Points...)}
	}
	s.paths=append(s.paths,&snapshot)
	return nil
}

// ContainsPoint reports whether point lies inside every active clipping path.
// An empty stack represents the initial infinite clipping region.
func (s *ClipStack) ContainsPoint(point geometry.Point) bool {
	if s==nil || math.IsNaN(point.X) || math.IsNaN(point.Y) || math.IsInf(point.X, 0) || math.IsInf(point.Y, 0) { return false }
	for _,path:=range s.paths {
		if !path.ContainsClipPoint(point) { return false }
	}
	return true
}

// Save records the current clipping depth, as required by PDF q semantics.
func (s *ClipStack) Save() error {
	if s==nil { return fmt.Errorf("nil clip stack") }
	if len(s.savedDepths)>=s.maxDepth { return fmt.Errorf("clip save depth exceeds limit %d",s.maxDepth) }
	s.savedDepths=append(s.savedDepths,len(s.paths))
	return nil
}

// Restore returns to the clipping depth recorded by the most recent Save.
func (s *ClipStack) Restore() error {
	if s==nil { return fmt.Errorf("nil clip stack") }
	if len(s.savedDepths)==0 { return fmt.Errorf("clip save stack underflow") }
	depth:=s.savedDepths[len(s.savedDepths)-1]
	s.savedDepths=s.savedDepths[:len(s.savedDepths)-1]
	s.paths=s.paths[:depth]
	return nil
}

// Len returns the number of active clipping paths.
func (s *ClipStack) Len() int {
	if s==nil { return 0 }
	return len(s.paths)
}

// Reset restores the initial unrestricted clipping region.
func (s *ClipStack) Reset() {
	if s!=nil { s.paths=nil; s.savedDepths=nil }
}
