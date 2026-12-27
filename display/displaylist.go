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
}

// List is intentionally page-scoped. Producers and backends should stream
// commands rather than materializing an entire document in memory.
type List struct { Commands []Command }

func (l *List) Append(c Command) { l.Commands = append(l.Commands, c) }
func (l *List) Len() int { return len(l.Commands) }
