// Package display contains the backend-neutral, page-scoped display representation.
package display

import "github.com/jilieryuyi/go-pdf/geometry"

type Kind uint8
const (
	KindPath Kind = iota + 1
	KindText
	KindImage
	KindForm
)

type Command struct {
	Kind Kind
	Bounds geometry.Rect
	Transform geometry.Matrix
	SourceObject int64
	Path *Path
}

// Path stores flattened page-space contours and their PDF paint semantics.
type Path struct {
	Contours []Contour
	Stroke bool
	Fill bool
	EvenOdd bool
	Clip bool
	ClipEvenOdd bool
}

// Contour is an ordered polyline. Closed indicates an explicit or implicit
// closure (the latter occurs for PDF fill and clipping operations).
type Contour struct {
	Points []geometry.Point
	Closed bool
}

// List is intentionally page-scoped. Producers and backends should stream
// commands rather than materializing an entire document in memory.
type List struct { Commands []Command }

func (l *List) Append(c Command) { l.Commands = append(l.Commands, c) }
func (l *List) Len() int { return len(l.Commands) }
