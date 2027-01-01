package display

import (
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/jilieryuyi/go-pdf/geometry"
)

// DefaultMaxSpatialIndexNodes bounds the memory retained by a spatial index.
const DefaultMaxSpatialIndexNodes = 1 << 20

// ErrSpatialIndexResourceLimit reports that a spatial-index node budget was exceeded.
var ErrSpatialIndexResourceLimit = errors.New("display spatial index resource limit exceeded")

// ErrSpatialQueryLimit reports that a query would return too many commands.
var ErrSpatialQueryLimit = errors.New("display spatial query result limit exceeded")

type spatialNode struct {
	bounds geometry.Rect
	left, right int
	command int
}

// SpatialIndex is an immutable snapshot of command bounds in List order.
// Rebuild it after changing List.Commands or any command bounds.
type SpatialIndex struct {
	nodes []spatialNode
	root int
	commandCount int
	source *List
	targetSpace bool
}

// NewSpatialIndex builds a balanced bounding-volume hierarchy over command
// bounds. maxNodes <= 0 selects DefaultMaxSpatialIndexNodes.
func NewSpatialIndex(list *List, maxNodes int) (*SpatialIndex, error) {
	if maxNodes <= 0 { maxNodes = DefaultMaxSpatialIndexNodes }
	index := &SpatialIndex{root: -1, source: list}
	if list == nil || len(list.Commands) == 0 { return index, nil }
	index.commandCount = len(list.Commands)
	if len(list.Commands) > maxNodes/2+maxNodes%2 {
		return nil, fmt.Errorf("%w: %d commands exceed node limit %d", ErrSpatialIndexResourceLimit, len(list.Commands), maxNodes)
	}
	indices := make([]int, len(list.Commands))
	bounds := make([]geometry.Rect, len(list.Commands))
	for i, command := range list.Commands {
		if !finiteSpatialRect(command.Bounds) { return nil, fmt.Errorf("display command %d has invalid bounds", i) }
		indices[i], bounds[i] = i, command.Bounds
	}
	// Sort once along the widest global axis. Recursive median splits remain
	// balanced without repeatedly sorting every subtree.
	allBounds := bounds[0]
	for i := 1; i < len(bounds); i++ { allBounds = unionSpatialRect(allBounds, bounds[i]) }
	sortX := allBounds.Max.X/2-allBounds.Min.X/2 >= allBounds.Max.Y/2-allBounds.Min.Y/2
	sort.Slice(indices, func(i,j int) bool {
		a,b := indices[i],indices[j]
		var ca,cb float64
		if sortX { ca,cb=spatialCenter(bounds[a].Min.X,bounds[a].Max.X),spatialCenter(bounds[b].Min.X,bounds[b].Max.X) } else {
			ca,cb=spatialCenter(bounds[a].Min.Y,bounds[a].Max.Y),spatialCenter(bounds[b].Min.Y,bounds[b].Max.Y)
		}
		if ca==cb { return a<b }; return ca<cb
	})
	index.nodes = make([]spatialNode, 0, 2*len(indices)-1)
	index.root = index.build(indices, bounds, 0, len(indices))
	return index, nil
}

func finiteSpatialRect(r geometry.Rect) bool {
	return !math.IsNaN(r.Min.X) && !math.IsNaN(r.Min.Y) && !math.IsNaN(r.Max.X) && !math.IsNaN(r.Max.Y) &&
		!math.IsInf(r.Min.X, 0) && !math.IsInf(r.Min.Y, 0) && !math.IsInf(r.Max.X, 0) && !math.IsInf(r.Max.Y, 0) &&
		r.Min.X <= r.Max.X && r.Min.Y <= r.Max.Y
}

func unionSpatialRect(a, b geometry.Rect) geometry.Rect {
	if b.Min.X < a.Min.X { a.Min.X = b.Min.X }
	if b.Min.Y < a.Min.Y { a.Min.Y = b.Min.Y }
	if b.Max.X > a.Max.X { a.Max.X = b.Max.X }
	if b.Max.Y > a.Max.Y { a.Max.Y = b.Max.Y }
	return a
}

func spatialCenter(min, max float64) float64 { return min/2 + max/2 }

func (s *SpatialIndex) build(indices []int, bounds []geometry.Rect, start, end int) int {
	nodeIndex := len(s.nodes)
	s.nodes = append(s.nodes, spatialNode{left: -1, right: -1, command: -1})
	nodeBounds := bounds[indices[start]]
	for i := start+1; i < end; i++ { nodeBounds = unionSpatialRect(nodeBounds, bounds[indices[i]]) }
	s.nodes[nodeIndex].bounds = nodeBounds
	if end-start == 1 {
		s.nodes[nodeIndex].command = indices[start]
		return nodeIndex
	}
	middle:=start+(end-start)/2
	left:=s.build(indices,bounds,start,middle)
	right:=s.build(indices,bounds,middle,end)
	s.nodes[nodeIndex].left,s.nodes[nodeIndex].right=left,right
	return nodeIndex
}



// NewTargetSpatialIndex builds an immutable index over command bounds after
// applying each command's own transform. The resulting bounds are expressed
// in target coordinates, allowing raster tiles to query candidates without
// assuming that every DisplayList command shares one transform.
func NewTargetSpatialIndex(list *List, maxNodes int) (*SpatialIndex, error) {
	if list == nil || len(list.Commands) == 0 {
		return &SpatialIndex{root: -1, source: list, targetSpace: true}, nil
	}
	if maxNodes <= 0 { maxNodes = DefaultMaxSpatialIndexNodes }
	if len(list.Commands) > maxNodes/2+maxNodes%2 {
		return nil, fmt.Errorf("%w: %d commands exceed node limit %d", ErrSpatialIndexResourceLimit, len(list.Commands), maxNodes)
	}
	transformed := &List{Commands: make([]Command, len(list.Commands))}
	for i, command := range list.Commands {
		bounds, err := transformSpatialBounds(command.Bounds, command.Transform)
		if err != nil {
			return nil, fmt.Errorf("display command %d target bounds: %w", i, err)
		}
		transformed.Commands[i].Bounds = bounds
	}
	index, err := NewSpatialIndex(transformed, maxNodes)
	if err != nil { return nil, err }
	index.source = list
	index.targetSpace = true
	return index, nil
}

func transformSpatialBounds(bounds geometry.Rect, transform geometry.Matrix) (geometry.Rect, error) {
	if !finiteSpatialRect(bounds) {
		return geometry.Rect{}, fmt.Errorf("invalid source bounds")
	}
	corners := [...]geometry.Point{
		bounds.Min,
		{X: bounds.Max.X, Y: bounds.Min.Y},
		bounds.Max,
		{X: bounds.Min.X, Y: bounds.Max.Y},
	}
	first := transform.Transform(corners[0])
	if !finiteSpatialPoint(first) {
		return geometry.Rect{}, fmt.Errorf("transformed bounds are not finite")
	}
	result := geometry.Rect{Min: first, Max: first}
	for _, corner := range corners[1:] {
		point := transform.Transform(corner)
		if !finiteSpatialPoint(point) {
			return geometry.Rect{}, fmt.Errorf("transformed bounds are not finite")
		}
		if point.X < result.Min.X { result.Min.X = point.X }
		if point.Y < result.Min.Y { result.Min.Y = point.Y }
		if point.X > result.Max.X { result.Max.X = point.X }
		if point.Y > result.Max.Y { result.Max.Y = point.Y }
	}
	return result, nil
}

// QueryTransformed maps a target-space viewport back into the command
// bounds space using the supplied forward transform, then performs a
// conservative axis-aligned query. The transform must map command space to
// target space (the same direction as Command.Transform). For rotation or
// shear, the inverse-transformed viewport is enclosed by its axis-aligned
// bounding box, so this may return extra candidates but cannot omit a
// geometrically intersecting command due to the transform's orientation.
func (s *SpatialIndex) QueryTransformed(viewport geometry.Rect, commandToTarget geometry.Matrix) ([]int, error) {
	if !finiteSpatialRect(viewport) {
		return nil, fmt.Errorf("target viewport rectangle is invalid")
	}
	inverse, ok := commandToTarget.Inverse()
	if !ok {
		return nil, fmt.Errorf("command-to-target transform is not invertible")
	}
	corners := [...]geometry.Point{
		viewport.Min,
		{X: viewport.Max.X, Y: viewport.Min.Y},
		viewport.Max,
		{X: viewport.Min.X, Y: viewport.Max.Y},
	}
	first := inverse.Transform(corners[0])
	if !finiteSpatialPoint(first) {
		return nil, fmt.Errorf("inverse-transformed viewport is not finite")
	}
	query := geometry.Rect{Min: first, Max: first}
	for _, corner := range corners[1:] {
		point := inverse.Transform(corner)
		if !finiteSpatialPoint(point) {
			return nil, fmt.Errorf("inverse-transformed viewport is not finite")
		}
		if point.X < query.Min.X { query.Min.X = point.X }
		if point.Y < query.Min.Y { query.Min.Y = point.Y }
		if point.X > query.Max.X { query.Max.X = point.X }
		if point.Y > query.Max.Y { query.Max.Y = point.Y }
	}
	return s.Query(query)
}

func finiteSpatialPoint(p geometry.Point) bool {
	return !math.IsNaN(p.X) && !math.IsNaN(p.Y) &&
		!math.IsInf(p.X, 0) && !math.IsInf(p.Y, 0)
}

// Query returns command indices whose bounds intersect rect, sorted in
// original List order. Rectangles touching at an edge intersect.
func (s *SpatialIndex) Query(rect geometry.Rect) ([]int,error) {
	if !finiteSpatialRect(rect) { return nil,fmt.Errorf("spatial query rectangle is invalid") }
	if s==nil || s.root<0 { return []int{},nil }
	stack:=[]int{s.root}
	matches:=make([]int,0)
	for len(stack)>0 {
		last:=len(stack)-1
		nodeIndex:=stack[last]
		stack=stack[:last]
		node:=s.nodes[nodeIndex]
		if !spatialRectsIntersect(node.bounds,rect) { continue }
		if node.command>=0 { matches=append(matches,node.command); continue }
		stack=append(stack,node.right,node.left)
	}
	sort.Ints(matches)
	return matches,nil
}

// QueryWithLimit returns intersecting command indices in original List order.
// maxResults must be positive. On overflow it returns no partial result.
func (s *SpatialIndex) QueryWithLimit(rect geometry.Rect, maxResults int) ([]int, error) {
	if maxResults <= 0 { return nil, fmt.Errorf("spatial query result limit must be positive") }
	if !finiteSpatialRect(rect) { return nil, fmt.Errorf("spatial query rectangle is invalid") }
	if s == nil || s.root < 0 { return []int{}, nil }
	stack := []int{s.root}
	matches := make([]int, 0, min(maxResults, 64))
	for len(stack) > 0 {
		last := len(stack)-1
		nodeIndex := stack[last]
		stack = stack[:last]
		node := s.nodes[nodeIndex]
		if !spatialRectsIntersect(node.bounds, rect) { continue }
		if node.command >= 0 {
			if len(matches) == maxResults {
				return nil, fmt.Errorf("%w: more than %d commands intersect", ErrSpatialQueryLimit, maxResults)
			}
			matches = append(matches, node.command)
			continue
		}
		stack = append(stack, node.right, node.left)
	}
	sort.Ints(matches)
	return matches, nil
}

// QueryTransformedWithLimit maps the target viewport back to command space
// and applies a strict candidate-result limit.
func (s *SpatialIndex) QueryTransformedWithLimit(viewport geometry.Rect, commandToTarget geometry.Matrix, maxResults int) ([]int, error) {
	if maxResults <= 0 { return nil, fmt.Errorf("spatial query result limit must be positive") }
	if !finiteSpatialRect(viewport) { return nil, fmt.Errorf("target viewport rectangle is invalid") }
	inverse, ok := commandToTarget.Inverse()
	if !ok { return nil, fmt.Errorf("command-to-target transform is not invertible") }
	corners := [...]geometry.Point{
		viewport.Min,
		{X: viewport.Max.X, Y: viewport.Min.Y},
		viewport.Max,
		{X: viewport.Min.X, Y: viewport.Max.Y},
	}
	first := inverse.Transform(corners[0])
	if !finiteSpatialPoint(first) { return nil, fmt.Errorf("inverse-transformed viewport is not finite") }
	query := geometry.Rect{Min:first, Max:first}
	for _, corner := range corners[1:] {
		point := inverse.Transform(corner)
		if !finiteSpatialPoint(point) { return nil, fmt.Errorf("inverse-transformed viewport is not finite") }
		if point.X < query.Min.X { query.Min.X = point.X }
		if point.Y < query.Min.Y { query.Min.Y = point.Y }
		if point.X > query.Max.X { query.Max.X = point.X }
		if point.Y > query.Max.Y { query.Max.Y = point.Y }
	}
	return s.QueryWithLimit(query, maxResults)
}

func spatialRectsIntersect(a,b geometry.Rect) bool {
	return a.Min.X<=b.Max.X && a.Max.X>=b.Min.X && a.Min.Y<=b.Max.Y && a.Max.Y>=b.Min.Y
}
