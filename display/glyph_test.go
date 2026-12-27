package display

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func TestGlyphDisplayCommandPreservesQuadraticOutline(t *testing.T) {
	glyph := &Glyph{
		FontResource: "F1",
		Code: []byte{0x00, 0x41},
		CID: 65,
		GID: 7,
		Unicode: "A",
		HasUnicode: true,
		FontSize: 12,
		WritingMode: 0,
		RenderingMode: 2,
		Fill: true,
		Stroke: true,
		Segments: []GlyphSegment{
			{Kind: GlyphMove, End: geometry.Point{X: 1, Y: 2}},
			{Kind: GlyphQuadratic, Control: geometry.Point{X: 3, Y: 8}, End: geometry.Point{X: 5, Y: 2}},
			{Kind: GlyphClose},
		},
	}
	list := &List{}
	list.Append(Command{Kind: KindText, Glyph: glyph})
	if list.Len() != 1 {
		t.Fatalf("display-list length = %d, want 1", list.Len())
	}
	command := list.Commands[0]
	if command.Kind != KindText || command.Glyph == nil {
		t.Fatalf("text command did not retain its glyph: %#v", command)
	}
	got := command.Glyph
	if got.FontResource != "F1" || string(got.Code) != string([]byte{0, 0x41}) ||
		got.CID != 65 || got.GID != 7 || !got.HasUnicode || got.Unicode != "A" {
		t.Fatalf("glyph identity was not preserved: %#v", got)
	}
	if !got.Fill || !got.Stroke || got.RenderingMode != 2 {
		t.Fatalf("glyph paint metadata was not preserved: %#v", got)
	}
	if len(got.Segments) != 3 || got.Segments[1].Kind != GlyphQuadratic ||
		got.Segments[1].Control != (geometry.Point{X: 3, Y: 8}) ||
		got.Segments[1].End != (geometry.Point{X: 5, Y: 2}) {
		t.Fatalf("quadratic outline was not preserved: %#v", got.Segments)
	}
}

func TestGlyphSegmentKindsMatchTrueTypePathCommandOrder(t *testing.T) {
	got := []GlyphSegmentKind{GlyphMove, GlyphLine, GlyphQuadratic, GlyphClose}
	for i, kind := range got {
		if int(kind) != i+1 {
			t.Fatalf("glyph segment kind at index %d = %d, want %d", i, kind, i+1)
		}
	}
}
