package pdf

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func TestFormTracePathsAppliesCallerAndFormMatricesAndBBoxClip(t *testing.T) {
	form := &FormXObject{
		BBox: geometry.Rect{Min: geometry.Point{X: 0, Y: 0}, Max: geometry.Point{X: 10, Y: 10}},
		Matrix: geometry.Matrix{A: 1, D: 1, E: 10, F: 20},
		Operations: []ContentOperation{
			{Name: "q"},
			{Name: "m", Operands: []ContentValue{{Kind: ContentNumber, Number: 1}, {Kind: ContentNumber, Number: 1}}, Offset: 1},
			{Name: "l", Operands: []ContentValue{{Kind: ContentNumber, Number: 5}, {Kind: ContentNumber, Number: 1}}, Offset: 5},
			{Name: "l", Operands: []ContentValue{{Kind: ContentNumber, Number: 5}, {Kind: ContentNumber, Number: 5}}, Offset: 9},
			{Name: "f", Offset: 13},
			{Name: "Q", Offset: 14},
		},
	}
	caller := geometry.Matrix{A: 2, D: 2}
	paths, err := form.TracePaths(caller, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 {
		t.Fatalf("path count = %d, want 1", len(paths))
	}
	if got, want := paths[0].Segments[0].Points[0], (geometry.Point{X: 22, Y: 42}); got != want {
		t.Fatalf("first path point = %#v, want %#v", got, want)
	}
	if len(paths[0].ActiveClips) != 1 {
		t.Fatalf("active clip count = %d, want Form BBox clip", len(paths[0].ActiveClips))
	}
	clip := paths[0].ActiveClips[0].Segments
	wantCorners := []geometry.Point{{X: 20, Y: 40}, {X: 40, Y: 40}, {X: 40, Y: 60}, {X: 20, Y: 60}}
	if len(clip) != 5 {
		t.Fatalf("BBox clip segment count = %d, want 5", len(clip))
	}
	for i, want := range wantCorners {
		if got := clip[i].Points[0]; got != want {
			t.Fatalf("BBox corner %d = %#v, want %#v", i, got, want)
		}
	}
}

func TestFormBuildPathDisplayListKeepsBBoxClip(t *testing.T) {
	form := &FormXObject{
		BBox: geometry.Rect{Min: geometry.Point{}, Max: geometry.Point{X: 10, Y: 10}},
		Matrix: geometry.Identity(),
		Operations: []ContentOperation{
			{Name: "m", Operands: []ContentValue{{Kind: ContentNumber, Number: 1}, {Kind: ContentNumber, Number: 1}}},
			{Name: "l", Operands: []ContentValue{{Kind: ContentNumber, Number: 8}, {Kind: ContentNumber, Number: 1}}},
			{Name: "l", Operands: []ContentValue{{Kind: ContentNumber, Number: 8}, {Kind: ContentNumber, Number: 8}}},
			{Name: "f"},
		},
	}
	list, err := form.BuildPathDisplayList(geometry.Identity(), 0.1, 128, 8)
	if err != nil {
		t.Fatal(err)
	}
	if list.Len() != 1 {
		t.Fatalf("display command count = %d, want 1", list.Len())
	}
	command := list.Commands[0]
	if command.Path == nil || len(command.Path.ActiveClips) != 1 {
		t.Fatalf("Form BBox clip missing from display command: %+v", command)
	}
	if command.Path.ActiveClips[0].Contours[0].Points[0] != (geometry.Point{}) {
		t.Fatalf("BBox clip origin = %#v, want origin", command.Path.ActiveClips[0].Contours[0].Points[0])
	}
}

func TestFormTracePathsRejectsNonFiniteComposedMatrix(t *testing.T) {
	form := &FormXObject{
		BBox: geometry.Rect{Min: geometry.Point{}, Max: geometry.Point{X: 1, Y: 1}},
		Matrix: geometry.Matrix{A: 1e308, D: 1},
	}
	if _, err := form.TracePaths(geometry.Matrix{A: 2, D: 1}, 8); err == nil {
		t.Fatal("expected overflowing caller/Form matrix composition to fail")
	}
}
