package display

import (
	"errors"
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/geometry"
)

// DefaultMaxClipDepth bounds the number of simultaneously active clip paths.
const DefaultMaxClipDepth = 256

// DefaultMaxClipPoints bounds the copied geometry retained by a ClipStack.
// Each contour also consumes one unit, including empty and single-point contours.
const DefaultMaxClipPoints = 1 << 20

// ErrClipResourceLimit reports that a ClipStack resource ceiling was exceeded.
var ErrClipResourceLimit = errors.New("clip stack resource limit exceeded")

// ClipStack represents the intersection of all pushed PDF clipping paths.
// It stores snapshots so later mutation of a source Path cannot change an
// already-established clipping region.
type ClipStack struct {
	paths []*Path
	maxDepth int
	maxPoints int
	usedPoints int
	savedDepths []int
	savedPoints []int
}

// NewClipStack creates an empty (unrestricted) clip stack. A non-positive
// maxDepth selects DefaultMaxClipDepth.
func NewClipStack(maxDepth int) *ClipStack {
	return NewClipStackWithLimits(maxDepth, DefaultMaxClipPoints)
}

// NewClipStackWithLimits creates an empty clip stack with independent depth
// and retained-geometry ceilings. Non-positive values select safe defaults.
func NewClipStackWithLimits(maxDepth, maxPoints int) *ClipStack {
	if maxDepth <= 0 { maxDepth = DefaultMaxClipDepth }
	if maxPoints <= 0 { maxPoints = DefaultMaxClipPoints }
	return &ClipStack{maxDepth: maxDepth, maxPoints: maxPoints}
}

// clipPointCost charges each contour for its point storage and one contour
// descriptor. The subtraction-based check in Push avoids integer overflow.
func clipPointCost(contours []Contour) (int, bool) {
	cost := 0
	for _, contour := range contours {
		if len(contour.Points) >= int(^uint(0)>>1)-cost { return 0, false }
		cost += len(contour.Points) + 1
	}
	return cost, true
}

// Push intersects the active clip with path's pending clipping region.
func (s *ClipStack) Push(path *Path) error {
	if s == nil { return fmt.Errorf("nil clip stack") }
	if path == nil || !path.Clip { return fmt.Errorf("path does not define a clipping region") }
	if len(s.paths) >= s.maxDepth { return fmt.Errorf("%w: clip depth exceeds limit %d", ErrClipResourceLimit, s.maxDepth) }
	cost, ok := clipPointCost(path.Contours)
	if !ok || cost > s.maxPoints-s.usedPoints {
		return fmt.Errorf("%w: clip geometry exceeds remaining point budget %d", ErrClipResourceLimit, s.maxPoints-s.usedPoints)
	}
	// Retain only fields used by clip evaluation. A shallow copy of Path
	// would otherwise keep unrelated dash and nested-clip buffers alive.
	snapshot:=Path{Clip:true,ClipEvenOdd:path.ClipEvenOdd}
	snapshot.Contours=make([]Contour,len(path.Contours))
	for i,contour:=range path.Contours {
		snapshot.Contours[i]=Contour{Closed:true,Points:append([]geometry.Point(nil),contour.Points...)}
	}
	s.paths=append(s.paths,&snapshot)
	s.usedPoints += cost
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
	if len(s.savedDepths)>=s.maxDepth { return fmt.Errorf("%w: clip save depth exceeds limit %d", ErrClipResourceLimit, s.maxDepth) }
	s.savedDepths=append(s.savedDepths,len(s.paths))
	s.savedPoints=append(s.savedPoints,s.usedPoints)
	return nil
}

// Restore returns to the clipping depth recorded by the most recent Save.
func (s *ClipStack) Restore() error {
	if s==nil { return fmt.Errorf("nil clip stack") }
	if len(s.savedDepths)==0 { return fmt.Errorf("clip save stack underflow") }
	last := len(s.savedDepths)-1
	depth:=s.savedDepths[last]
	s.savedDepths=s.savedDepths[:last]
	s.usedPoints=s.savedPoints[last]
	s.savedPoints=s.savedPoints[:last]
	// Clear discarded snapshots so the backing array does not keep their
	// potentially large point slices alive after a graphics-state restore.
	clear(s.paths[depth:])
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
	if s!=nil { s.paths=nil; s.savedDepths=nil; s.savedPoints=nil; s.usedPoints=0 }
}
