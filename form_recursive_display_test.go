package pdf

// Regression coverage for recursive Form path expansion and combined display assembly.
import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/font"
)

// formBudgetPathPayload builds a valid, deliberately large painted path.
// The repeated rectangle vertices keep coordinates bounded while exercising
// the path interpreter's segment and retained-geometry accounting.
func formBudgetPathPayload(segments int, invocations string) []byte {
	var payload strings.Builder
	payload.Grow(segments * 12)
	payload.WriteString("0 0 m ")
	for i := 1; i < segments; i++ {
		switch i % 4 {
		case 1:
			payload.WriteString("20 0 l ")
		case 2:
			payload.WriteString("20 20 l ")
		case 3:
			payload.WriteString("0 20 l ")
		case 0:
			payload.WriteString("0 0 l ")
		}
	}
	payload.WriteString("f ")
	payload.WriteString(invocations)
	return []byte(payload.String())
}

func formPathBudgetPDFForTest(parentSegments, childSegments int, invocations string) []byte {
	childPayload := formBudgetPathPayload(childSegments, "")
	child := bytes.NewBuffer(nil)
	fmt.Fprintf(child, "6 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 20 20] /Length %d >>\nstream\n", len(childPayload))
	child.Write(childPayload)
	child.WriteString("\nendstream\nendobj\n")
	parentPayload := formBudgetPathPayload(parentSegments, invocations)
	return formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 20 20] /Resources << /XObject << /Inner 6 0 R >> >>",
		parentPayload,
		child.Bytes(),
	)
}

func TestTracePathsWithPreparedInitialClipsMatchesBBoxWrapper(t *testing.T) {
	form := &FormXObject{
		BBox:   geometry.Rect{Min: geometry.Point{X: 0, Y: 0}, Max: geometry.Point{X: 10, Y: 10}},
		Matrix: geometry.Identity(),
		Operations: []ContentOperation{
			pathOp("m", pathNum(1), pathNum(1)),
			pathOp("l", pathNum(8), pathNum(1)),
			pathOp("l", pathNum(8), pathNum(8)),
			pathOp("f"),
		},
	}
	caller := geometry.Matrix{A: 2, D: 3, E: 4, F: 5}
	inherited := []PathClipRegion{{EvenOdd: true}}

	want, err := form.tracePathsWithClips(caller, inherited, 8)
	if err != nil {
		t.Fatalf("trace Form with wrapper: %v", err)
	}
	bboxClip, err := formBBoxPathClip(form, caller)
	if err != nil {
		t.Fatalf("build invocation BBox: %v", err)
	}
	initialClips := pathClipRegionReferencesWith(inherited, bboxClip)
	got, err := form.tracePathsWithInitialClipsAndLedger(caller, initialClips, 8, nil)
	if err != nil {
		t.Fatalf("trace Form with prepared initial clips: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("prepared initial clips changed path trace:\n got: %#v\nwant: %#v", got, want)
	}
}

func TestBuildPageFormPathDisplayListEnforcesNestedFormPeakGeometryBoundary(t *testing.T) {
	// For this fixture the shared-ledger peak is parentSegments +
	// 2*childSegments + 40. The fixed overhead includes the parent's retained
	// PathPaint BBox snapshot and tracker copy, the child invocation snapshot,
	// the child's temporary BBox source, its baseline clip copy, and the
	// returned PathPaint's independent inherited-clip/BBox snapshot.
	for _, tc := range []struct {
		name           string
		parentSegments int
		childSegments  int
		wantErr        bool
	}{
		{name: "exact aggregate limit", parentSegments: 24996, childSegments: 20250},
		{name: "one segment over aggregate limit", parentSegments: 24997, childSegments: 20250, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := formPathBudgetPDFForTest(tc.parentSegments, tc.childSegments, "/Inner Do")
			doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer doc.Close()

			list, err := doc.BuildPageFormPathDisplayList(0, ContentParseOptions{}, 0.1, 65536, 8, 16)
			if tc.wantErr {
				if !IsCode(err, ErrResourceLimit) {
					t.Fatalf("nested parent/child peak geometry error = %v, want ErrResourceLimit", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("nested Forms at exact aggregate peak limit: %v", err)
			}
			if list.Len() != 2 {
				t.Fatalf("path command count = %d, want parent and child paths", list.Len())
			}
		})
	}
}

func TestBuildPageFormPathDisplayListReleasesSiblingSourceGeometry(t *testing.T) {
	// The parent and either child fit together. The two child Forms are invoked
	// sequentially, so the first child's temporary source geometry must be
	// released before the second child is traced.
	data := formPathBudgetPDFForTest(10000, 18000, "/Inner Do /Inner Do")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	list, err := doc.BuildPageFormPathDisplayList(0, ContentParseOptions{}, 0.1, 65536, 8, 16)
	if err != nil {
		t.Fatalf("sequential sibling Forms should reuse released source geometry: %v", err)
	}
	if list.Len() != 3 {
		t.Fatalf("path command count = %d, want parent plus two sibling paths", list.Len())
	}
}

func TestBuildPageFormPathDisplayListRecursivelyPreservesPaintOrderAndClips(t *testing.T) {
	rootPayload := []byte("1 1 m 2 1 l 2 2 l f /Inner Do 3 3 m 4 3 l 4 4 l f")
	childPayload := []byte("1 1 m 2 1 l 2 2 l f")
	child := bytes.NewBuffer(nil)
	fmt.Fprintf(child, "6 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 5 5] /Matrix [1 0 0 1 5 6] /Length %d >>\nstream\n", len(childPayload))
	child.Write(childPayload)
	child.WriteString("\nendstream\nendobj\n")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Matrix [1 0 0 1 2 3] /Resources << /XObject << /Inner 6 0 R >> >>",
		rootPayload,
		child.Bytes(),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	list, err := doc.BuildPageFormPathDisplayListContext(context.Background(), 0, ContentParseOptions{}, 0.1, 256, 8, 16)
	if err != nil {
		t.Fatal(err)
	}
	if list.Len() != 3 {
		t.Fatalf("command count = %d, want parent/child/parent paths", list.Len())
	}
	for i, command := range list.Commands {
		if command.Kind != display.KindPath || command.Path == nil {
			t.Fatalf("command %d = %+v, want path", i, command)
		}
	}
	first := list.Commands[0].Path.Contours[0].Points[0]
	if first != (geometry.Point{X: 3, Y: 4}) {
		t.Fatalf("first parent path point = %#v", first)
	}
	childCommand := list.Commands[1]
	childFirst := childCommand.Path.Contours[0].Points[0]
	if childFirst != (geometry.Point{X: 8, Y: 10}) {
		t.Fatalf("child path point = %#v, want (8,10)", childFirst)
	}
	if len(childCommand.Path.ActiveClips) != 2 {
		t.Fatalf("child active clip count = %d, want ancestor and own BBoxes", len(childCommand.Path.ActiveClips))
	}
	last := list.Commands[2].Path.Contours[0].Points[0]
	if last != (geometry.Point{X: 5, Y: 6}) {
		t.Fatalf("last parent path point = %#v, want (5,6)", last)
	}
}

func TestBuildPageFormPathDisplayListPropagatesParentPathClipIntoNestedForm(t *testing.T) {
	rootPayload := []byte("0 0 8 8 re W n /Inner Do")
	childPayload := []byte("1 1 m 2 1 l 2 2 l f")
	child := bytes.NewBuffer(nil)
	fmt.Fprintf(child, "6 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 5 5] /Length %d >>\nstream\n", len(childPayload))
	child.Write(childPayload)
	child.WriteString("\nendstream\nendobj\n")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /XObject << /Inner 6 0 R >> >>",
		rootPayload,
		child.Bytes(),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	list, err := doc.BuildPageFormPathDisplayList(0, ContentParseOptions{}, 0.1, 256, 8, 16)
	if err != nil {
		t.Fatal(err)
	}
	if list.Len() != 1 {
		t.Fatalf("nested path count = %d, want 1", list.Len())
	}
	clips := list.Commands[0].Path.ActiveClips
	if len(clips) != 3 {
		t.Fatalf("nested path active clip count = %d, want parent BBox + parent path clip + child BBox", len(clips))
	}
	if len(clips[1].Contours) != 1 || len(clips[1].Contours[0].Points) < 3 ||
		clips[1].Contours[0].Points[0] != (geometry.Point{X: 0, Y: 0}) || !clips[1].Contours[0].Closed {
		t.Fatalf("propagated parent path clip = %#v", clips[1])
	}
}

func TestBuildPageFormPathDisplayListRestoresParentClipAtNestedDo(t *testing.T) {
	rootPayload := []byte("q 0 0 8 8 re W n /Inner Do Q /Inner Do")
	childPayload := []byte("1 1 m 2 1 l 2 2 l f")
	child := bytes.NewBuffer(nil)
	fmt.Fprintf(child, "6 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 5 5] /Length %d >>\nstream\n", len(childPayload))
	child.Write(childPayload)
	child.WriteString("\nendstream\nendobj\n")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /XObject << /Inner 6 0 R >> >>",
		rootPayload,
		child.Bytes(),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	list, err := doc.BuildPageFormPathDisplayList(0, ContentParseOptions{}, 0.1, 256, 8, 16)
	if err != nil {
		t.Fatal(err)
	}
	if list.Len() != 2 {
		t.Fatalf("commands = %d, want two nested painted paths (clip-only parent path is state, not a paint)", list.Len())
	}
	firstChild, secondChild := list.Commands[0], list.Commands[1]
	if len(firstChild.Path.ActiveClips) != 3 {
		t.Fatalf("first child clip count = %d, want parent BBox + q-scoped path clip + child BBox", len(firstChild.Path.ActiveClips))
	}
	if len(secondChild.Path.ActiveClips) != 2 {
		t.Fatalf("second child clip count = %d, want parent and child BBoxes after Q restores graphics state", len(secondChild.Path.ActiveClips))
	}
}

func TestBuildPageFormPathDisplayListHonorsRecursionLimits(t *testing.T) {
	rootPayload := []byte("/Inner Do")
	childPayload := []byte("q Q")
	child := bytes.NewBuffer(nil)
	fmt.Fprintf(child, "6 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Length %d >>\nstream\n", len(childPayload))
	child.Write(childPayload)
	child.WriteString("\nendstream\nendobj\n")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject << /Inner 6 0 R >> >>",
		rootPayload,
		child.Bytes(),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	if _, err := doc.BuildPageFormPathDisplayList(0, ContentParseOptions{}, 0.1, 128, 1, 16); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("depth-limit error = %v, want resource limit", err)
	}
	if _, err := doc.BuildPageFormPathDisplayList(0, ContentParseOptions{}, 0.1, 128, 8, 1); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("object-limit error = %v, want resource limit", err)
	}
}

func TestBuildPageCombinedDisplayListIncludesNestedFormTextInPaintOrder(t *testing.T) {
	childPayload := []byte("BT /FForm 10 Tf 3 Tr 1 0 0 1 3 4 Tm (A) Tj ET")
	child := bytes.NewBuffer(nil)
	fmt.Fprintf(child, "6 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 20 20] /Resources << /Font << /FForm 7 0 R >> >> /Length %d >>\nstream\n", len(childPayload))
	child.Write(childPayload)
	child.WriteString("\nendstream\nendobj\n")
	fontObject := []byte("7 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /FormSans /FirstChar 65 /LastChar 65 /Widths [625] >>\nendobj\n")
	data := formXObjectPDFForTestWithChildObjects(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 30 30] /Resources << /XObject << /Child 6 0 R >> >>",
		[]byte("0 0 m 10 0 l 10 10 l h W n /Child Do"), child.Bytes(), fontObject)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	list, err := doc.BuildPageCombinedDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 256)
	if err != nil {
		t.Fatal(err)
	}
	if list.Len() != 1 || list.Commands[0].Kind != display.KindText || list.Commands[0].Glyph == nil {
		t.Fatalf("nested Form text commands = %#v, want one glyph", list.Commands)
	}
	command := list.Commands[0]
	if len(command.PaintOrder) != 3 {
		t.Fatalf("nested Form paint-order key = %v, want page/child/glyph offsets", command.PaintOrder)
	}
	if !command.PreserveActiveClips || len(command.Glyph.ActiveClips) != 3 {
		t.Fatalf("nested Form must retain parent BBox, inherited path, and child BBox clips: %+v", command.Glyph.ActiveClips)
	}
}

func TestBuildPageCombinedDisplayListIncludesFormTextInPaintOrder(t *testing.T) {
	fontObject := []byte("6 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /FormSans /FirstChar 65 /LastChar 65 /Widths [625] >>\nendobj\n")
	payload := []byte("BT /FForm 10 Tf 3 Tr 1 0 0 1 3 4 Tm (A) Tj ET")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 20 20] /Resources << /Font << /FForm 6 0 R >> >>",
		payload, fontObject)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	list, err := doc.BuildPageCombinedDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 256)
	if err != nil {
		t.Fatal(err)
	}
	if list.Len() != 1 {
		t.Fatalf("combined command count = %d, want one Form glyph", list.Len())
	}
	command := list.Commands[0]
	if command.Kind != display.KindText || command.Glyph == nil || command.Glyph.RenderingMode != 3 {
		t.Fatalf("unexpected combined Form text command: %+v", command)
	}
	if !command.PreserveActiveClips || len(command.Glyph.ActiveClips) != 1 {
		t.Fatalf("Form glyph must retain its BBox clip across page clip replay: %+v", command)
	}
	if len(command.PaintOrder) != 2 || command.PaintOrder[0] != command.ContentOffset {
		t.Fatalf("Form glyph paint-order key = %v, page invocation offset = %d", command.PaintOrder, command.ContentOffset)
	}
}

func TestBuildPageCombinedDisplayListIncludesRecursiveFormPaths(t *testing.T) {
	rootPayload := []byte("1 1 m 2 1 l 2 2 l f /Inner Do 3 3 m 4 3 l 4 4 l f")
	childPayload := []byte("1 1 m 2 1 l 2 2 l f")
	child := bytes.NewBuffer(nil)
	fmt.Fprintf(child, "6 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 5 5] /Matrix [1 0 0 1 5 6] /Length %d >>\nstream\n", len(childPayload))
	child.Write(childPayload)
	child.WriteString("\nendstream\nendobj\n")
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Matrix [1 0 0 1 2 3] /Resources << /XObject << /Inner 6 0 R >> >>",
		rootPayload,
		child.Bytes(),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	list, err := doc.BuildPageCombinedDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 256)
	if err != nil {
		t.Fatal(err)
	}
	if list.Len() != 3 {
		t.Fatalf("combined command count = %d, want 3 Form path commands", list.Len())
	}
	if list.Commands[0].Kind != display.KindPath || list.Commands[1].Kind != display.KindPath || list.Commands[2].Kind != display.KindPath {
		t.Fatalf("combined command kinds = %v, %v, %v", list.Commands[0].Kind, list.Commands[1].Kind, list.Commands[2].Kind)
	}
	if !list.Commands[0].PreserveActiveClips || !list.Commands[1].PreserveActiveClips {
		t.Fatal("combined Form commands must retain their precomputed clip stacks")
	}
	if len(list.Commands[0].Path.ActiveClips) != 1 {
		t.Fatalf("root Form clip count = %d, want 1", len(list.Commands[0].Path.ActiveClips))
	}
	if len(list.Commands[1].Path.ActiveClips) != 2 {
		t.Fatalf("nested Form clip count = %d, want 2", len(list.Commands[1].Path.ActiveClips))
	}
	if list.Commands[0].ContentOffset != list.Commands[1].ContentOffset || list.Commands[1].ContentOffset != list.Commands[2].ContentOffset {
		t.Fatalf("Form subtree commands should share page invocation offset: %d, %d, %d", list.Commands[0].ContentOffset, list.Commands[1].ContentOffset, list.Commands[2].ContentOffset)
	}
	if len(list.Commands[0].PaintOrder) != 2 || len(list.Commands[1].PaintOrder) != 3 || len(list.Commands[2].PaintOrder) != 2 {
		t.Fatalf("Form commands must retain hierarchical source offsets: %#v", list.Commands)
	}
	if !(list.Commands[0].PaintOrder[1] < list.Commands[1].PaintOrder[1] && list.Commands[1].PaintOrder[1] < list.Commands[2].PaintOrder[1]) {
		t.Fatalf("Form paint-order keys do not follow parent/child/parent execution: %#v", list.Commands)
	}
}

func TestBuildPageFormPathDisplayListForDisplayAttachesPageTransformOnce(t *testing.T) {
	payload := []byte("1 1 m 2 1 l 2 2 l f")
	data := formXObjectPDFForTest(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Matrix [1 0 0 1 2 3] >>",
		payload,
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	userList, err := doc.BuildPageFormPathDisplayList(0, ContentParseOptions{}, 0.1, 256, 8, 16)
	if err != nil {
		t.Fatal(err)
	}
	displayList, err := doc.BuildPageFormPathDisplayListForDisplay(0, ContentParseOptions{}, 0.1, 256, 8, 16)
	if err != nil {
		t.Fatal(err)
	}
	page, err := doc.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	wantTransform, err := page.UserToDisplayMatrixChecked()
	if err != nil {
		t.Fatal(err)
	}
	if userList.Len() != displayList.Len() || displayList.Len() != 1 {
		t.Fatalf("user/display command counts = %d/%d, want 1", userList.Len(), displayList.Len())
	}
	userCommand, displayCommand := userList.Commands[0], displayList.Commands[0]
	if userCommand.Transform != geometry.Identity() {
		t.Fatalf("user-space transform = %+v, want identity", userCommand.Transform)
	}
	if displayCommand.Transform != wantTransform {
		t.Fatalf("display transform = %+v, want page transform %+v", displayCommand.Transform, wantTransform)
	}
	if len(userCommand.Path.Contours) != len(displayCommand.Path.Contours) ||
		userCommand.Path.Contours[0].Points[0] != displayCommand.Path.Contours[0].Points[0] {
		t.Fatal("display-space builder must retain user-space path coordinates and attach the transform exactly once")
	}
	if len(userCommand.Path.ActiveClips) != len(displayCommand.Path.ActiveClips) {
		t.Fatal("display-space builder changed the Form BBox clip stack")
	}
}

func TestConsumeFormDecodedByteBudgetChecksOverflowAndOperation(t *testing.T) {
	maxInt64 := int64(^uint64(0) >> 1)
	if got, err := consumeFormDecodedByteBudget(60, 4, 64, "BuildPageFormTextDisplayList"); err != nil || got != 64 {
		t.Fatalf("exact decoded-byte budget = %d, %v; want 64, nil", got, err)
	}
	if _, err := consumeFormDecodedByteBudget(maxInt64-2, 5, maxInt64, "BuildPageFormTextDisplayList"); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("overflowing decoded-byte charge error = %v, want ErrResourceLimit", err)
	}
	if _, err := consumeFormDecodedByteBudget(0, -1, 64, "BuildPageFormTextDisplayList"); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("negative decoded-byte charge error = %v, want ErrInvalidInput", err)
	}
}

func TestDisplayListFromPathsWithinGeometryBudgetBoundsAggregate(t *testing.T) {
	triangle := PathPaint{
		Fill: true,
		Segments: []PathSegment{
			{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
			{Kind: PathLine, Points: [3]geometry.Point{{X: 4, Y: 0}}},
			{Kind: PathLine, Points: [3]geometry.Point{{X: 4, Y: 4}}},
			{Kind: PathClose},
		},
	}
	single, err := displayListFromPaths([]PathPaint{triangle}, 0.1, 64)
	if err != nil {
		t.Fatal(err)
	}
	if single.Len() != 1 {
		t.Fatalf("single path command count = %d, want 1", single.Len())
	}
	perPath := formDisplayCommandSegmentCount(&single.Commands[0])
	paths := []PathPaint{triangle, triangle}
	list, used, err := displayListFromPathsWithinGeometryBudget(paths, 0.1, 64, perPath*2, nil)
	if err != nil {
		t.Fatalf("exact aggregate budget: %v", err)
	}
	if list.Len() != 2 || used != perPath*2 {
		t.Fatalf("commands/segments = %d/%d, want 2/%d", list.Len(), used, perPath*2)
	}
	if _, _, err := displayListFromPathsWithinGeometryBudget(paths, 0.1, 64, perPath*2-1, nil); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("over-budget conversion error = %v, want ErrResourceLimit", err)
	}
}

func TestFormDisplayCommandSegmentCount(t *testing.T) {
	closed := []geometry.Point{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}}
	command := &display.Command{Kind: display.KindPath, Path: &display.Path{
		Contours:    []display.Contour{{Points: closed, Closed: true}},
		ActiveClips: []display.ClipRegion{{Contours: []display.Contour{{Points: closed, Closed: true}}}},
	}}
	if got, want := formDisplayCommandSegmentCount(command), 6; got != want {
		t.Fatalf("path plus active clip segments = %d, want %d", got, want)
	}
	if got := formDisplayCommandSegmentCount(nil); got != 0 {
		t.Fatalf("nil command segment count = %d, want 0", got)
	}
	if got := formDisplayCommandSegmentCount(&display.Command{Kind: display.KindImage}); got != 0 {
		t.Fatalf("non-path command segment count = %d, want 0", got)
	}
}

func TestFormDisplayGeometryBudgetUsesSubtraction(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	tests := []struct {
		name               string
		used, added, limit int
		want               bool
	}{
		{name: "empty", used: 0, added: 0, limit: 8, want: true},
		{name: "exact limit", used: 5, added: 3, limit: 8, want: true},
		{name: "over limit", used: 5, added: 4, limit: 8, want: false},
		{name: "used over limit", used: 9, added: 0, limit: 8, want: false},
		{name: "negative used", used: -1, added: 0, limit: 8, want: false},
		{name: "negative added", used: 0, added: -1, limit: 8, want: false},
		{name: "negative limit", used: 0, added: 0, limit: -1, want: false},
		{name: "native integer overflow", used: maxInt, added: 1, limit: maxInt, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formDisplayGeometryBudgetFits(tt.used, tt.added, tt.limit); got != tt.want {
				t.Fatalf("formDisplayGeometryBudgetFits(%d, %d, %d) = %v, want %v", tt.used, tt.added, tt.limit, got, tt.want)
			}
		})
	}
}

func TestTracePathOperationsBoundsDashSnapshots(t *testing.T) {
	tooMany := make([]ContentValue, pathClipTrackerGeometryBudget+1)
	for i := range tooMany {
		tooMany[i] = ContentValue{Kind: ContentNumber, Number: 1}
	}
	operations := []ContentOperation{{
		Name: "d",
		Operands: []ContentValue{
			{Kind: ContentArray, Array: tooMany},
			{Kind: ContentNumber, Number: 0},
		},
	}}
	if _, err := tracePathOperationsWithState(operations, 8, geometry.Identity(), nil); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("oversized dash pattern error = %v, want ErrResourceLimit", err)
	}
}

func TestTracePathOperationsBoundsInProgressPathGeometry(t *testing.T) {
	operations := make([]ContentOperation, pathClipTrackerGeometryBudget+1)
	for i := range operations {
		operations[i] = ContentOperation{Name: "m", Operands: []ContentValue{
			{Kind: ContentNumber, Number: float64(i)},
			{Kind: ContentNumber, Number: 0},
		}, Offset: i}
	}
	if _, err := tracePathOperationsWithState(operations, 8, geometry.Identity(), nil); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("in-progress path geometry error = %v, want ErrResourceLimit", err)
	}
}

func TestTracePathOperationsBoundsRetainedPaintPathGeometry(t *testing.T) {
	operations := make([]ContentOperation, 0, 3*(pathClipTrackerGeometryBudget/2))
	for i := 0; i < pathClipTrackerGeometryBudget/2+1; i++ {
		operations = append(operations,
			ContentOperation{Name: "m", Operands: []ContentValue{{Kind: ContentNumber, Number: float64(i)}, {Kind: ContentNumber, Number: 0}}},
			ContentOperation{Name: "l", Operands: []ContentValue{{Kind: ContentNumber, Number: float64(i + 1)}, {Kind: ContentNumber, Number: 1}}},
			ContentOperation{Name: "S", Offset: i * 3},
		)
	}
	if _, err := tracePathOperationsWithState(operations, 8, geometry.Identity(), nil); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("retained path geometry error = %v, want ErrResourceLimit", err)
	}
}

func TestTracePathOperationsBoundsAggregatePaintClipSnapshots(t *testing.T) {
	initial := []PathClipRegion{{Segments: make([]PathSegment, pathClipTrackerGeometryBudget/2)}}
	operations := []ContentOperation{
		{Name: "m", Operands: []ContentValue{{Kind: ContentNumber, Number: 0}, {Kind: ContentNumber, Number: 0}}},
		{Name: "l", Operands: []ContentValue{{Kind: ContentNumber, Number: 1}, {Kind: ContentNumber, Number: 1}}},
		{Name: "S", Offset: 2},
		{Name: "m", Operands: []ContentValue{{Kind: ContentNumber, Number: 2}, {Kind: ContentNumber, Number: 2}}},
		{Name: "l", Operands: []ContentValue{{Kind: ContentNumber, Number: 3}, {Kind: ContentNumber, Number: 3}}},
		{Name: "S", Offset: 5},
	}
	if _, err := tracePathOperationsWithState(operations, 8, geometry.Identity(), initial); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("aggregate paint clip snapshot error = %v, want ErrResourceLimit", err)
	}
}

func TestPathClipGraphicsStateSaveCopiesClipDescriptorsOnly(t *testing.T) {
	segments := []PathSegment{{Kind: PathMove, Points: [3]geometry.Point{{X: 1, Y: 2}}}}
	active := []PathClipRegion{{Segments: segments}}
	saved := append([]PathClipRegion(nil), active...)
	if &saved[0].Segments[0] != &active[0].Segments[0] {
		t.Fatal("saving graphics state deep-copied immutable clip segment geometry")
	}
	active = append(active, PathClipRegion{Segments: []PathSegment{{Kind: PathClose}}})
	if len(saved) != 1 {
		t.Fatalf("saved clip descriptor count = %d after active append, want 1", len(saved))
	}
	if &saved[0].Segments[0] != &segments[0] {
		t.Fatal("saved clip descriptor no longer references the original immutable geometry")
	}
}

func TestPathClipGeometryLedgerReservesBothDimensionsAtomically(t *testing.T) {
	ledger := &pathClipGeometryLedger{}
	if !ledger.reserveResources(7, pathClipTrackerDescriptorBudget) {
		t.Fatal("initial two-dimensional reservation failed")
	}
	if ledger.reserveResources(1, 1) {
		t.Fatal("reservation beyond descriptor limit unexpectedly succeeded")
	}
	if ledger.used != 7 || ledger.usedDescriptors != pathClipTrackerDescriptorBudget {
		t.Fatalf("failed reservation changed ledger: segments=%d descriptors=%d", ledger.used, ledger.usedDescriptors)
	}
	ledger.releaseResources(7, pathClipTrackerDescriptorBudget)
	if ledger.used != 0 || ledger.usedDescriptors != 0 {
		t.Fatalf("ledger after release = (%d,%d), want (0,0)", ledger.used, ledger.usedDescriptors)
	}
}

func TestPathClipStateTrackerBoundsEmptySavedDescriptors(t *testing.T) {
	initial := make([]PathClipRegion, pathClipTrackerDescriptorBudget/2+1)
	ledger := &pathClipGeometryLedger{}
	tracker, err := newPathClipStateTrackerWithLedger([]ContentOperation{{Name: "q", Offset: 1}}, nil, 8, initial, ledger)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tracker.SnapshotAt(2); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("empty saved descriptor snapshot error = %v, want ErrResourceLimit", err)
	}
	if len(tracker.stack) != 0 || tracker.retainedDescriptors != 0 {
		t.Fatalf("failed q retained descriptors: stack=%d retained=%d", len(tracker.stack), tracker.retainedDescriptors)
	}
	if ledger.usedDescriptors != len(initial) {
		t.Fatalf("descriptor charge after rejected q = %d, want initial %d", ledger.usedDescriptors, len(initial))
	}
	tracker.Close()
	if ledger.usedDescriptors != 0 {
		t.Fatalf("descriptor charge after close = %d, want 0", ledger.usedDescriptors)
	}
}

func TestPathClipStateTrackerSnapshotDescriptorsRemainChargedAfterClose(t *testing.T) {
	initial := []PathClipRegion{{}, {}}
	ledger := &pathClipGeometryLedger{}
	tracker, err := newPathClipStateTrackerWithLedger(nil, nil, 8, initial, ledger)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := tracker.SnapshotAt(0)
	if err != nil {
		t.Fatal(err)
	}
	if ledger.usedDescriptors != 4 {
		t.Fatalf("descriptor charge with active and caller snapshot = %d, want 4", ledger.usedDescriptors)
	}
	tracker.Close()
	if ledger.usedDescriptors != 2 {
		t.Fatalf("descriptor charge after Close = %d, want caller snapshot's 2", ledger.usedDescriptors)
	}
	tracker.ReleaseSnapshot(snapshot)
	if ledger.usedDescriptors != 0 {
		t.Fatalf("descriptor charge after ReleaseSnapshot = %d, want 0", ledger.usedDescriptors)
	}
	tracker.ReleaseSnapshot(snapshot)
	if ledger.usedDescriptors != 0 {
		t.Fatalf("duplicate release changed descriptor charge to %d", ledger.usedDescriptors)
	}
}

func TestPathClipStateTrackerMatchesOneShotReplay(t *testing.T) {
	initial := []PathClipRegion{{Segments: []PathSegment{{Kind: PathMove, Points: [3]geometry.Point{{X: 1, Y: 1}}}}}}
	clipA := PathPaint{Offset: 10, Clip: true, Segments: []PathSegment{{Kind: PathMove, Points: [3]geometry.Point{{X: 2, Y: 2}}}}}
	clipB := PathPaint{Offset: 30, Clip: true, ClipEvenOdd: true, Segments: []PathSegment{{Kind: PathLine, Points: [3]geometry.Point{{X: 3, Y: 3}}}}}
	operations := []ContentOperation{
		{Name: "q", Offset: 5},
		{Name: "n", Offset: 10},
		{Name: "q", Offset: 20},
		{Name: "n", Offset: 30},
		{Name: "Q", Offset: 40},
		{Name: "Q", Offset: 50},
	}
	paints := []PathPaint{clipA, clipB}
	tracker, err := newPathClipStateTracker(operations, paints, 8, initial)
	if err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int{0, 15, 25, 35, 45, 60} {
		got, err := tracker.SnapshotAt(offset)
		if err != nil {
			t.Fatalf("incremental snapshot at %d: %v", offset, err)
		}
		want, err := pathClipStateAtOffset(operations, paints, offset, 8, initial)
		if err != nil {
			t.Fatalf("one-shot snapshot at %d: %v", offset, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("incremental snapshot at %d differs from one-shot replay: got %#v, want %#v", offset, got, want)
		}
	}
}

func TestPathClipStateTrackerAppliesEarlierClipBeforeSavingGraphicsState(t *testing.T) {
	initial := []PathClipRegion{{Segments: []PathSegment{{Kind: PathMove, Points: [3]geometry.Point{{X: 1, Y: 1}}}}}}
	clip := PathPaint{Offset: 10, Clip: true, Segments: []PathSegment{{Kind: PathLine, Points: [3]geometry.Point{{X: 2, Y: 2}}}}}
	operations := []ContentOperation{{Name: "q", Offset: 20}, {Name: "Q", Offset: 30}}
	// A snapshot between the clip paint and the next q must include the clip,
	// even though no graphics-state operation has advanced the replay loop.
	between, err := newPathClipStateTracker(operations, []PathPaint{clip}, 8, initial)
	if err != nil {
		t.Fatal(err)
	}
	mid, err := between.SnapshotAt(15)
	if err != nil {
		t.Fatalf("snapshot between clip and q: %v", err)
	}
	if len(mid) != 2 {
		t.Fatalf("clip count between paint and q = %d, want 2", len(mid))
	}
	between.ReleaseSnapshot(mid)
	tracker, err := newPathClipStateTracker(operations, []PathPaint{clip}, 8, initial)
	if err != nil {
		t.Fatal(err)
	}
	inside, err := tracker.SnapshotAt(25)
	if err != nil {
		t.Fatalf("snapshot inside saved graphics state: %v", err)
	}
	defer tracker.ReleaseSnapshot(inside)
	if len(inside) != 2 {
		t.Fatalf("clip count inside q/Q = %d, want initial clip plus earlier path clip", len(inside))
	}
	after, err := tracker.SnapshotAt(35)
	if err != nil {
		t.Fatalf("snapshot after Q: %v", err)
	}
	defer tracker.ReleaseSnapshot(after)
	if !reflect.DeepEqual(after, inside) {
		t.Fatalf("Q lost a clip painted before q: after Q = %#v, inside q/Q = %#v", after, inside)
	}
}

func TestPathClipStateTrackerRejectsDecreasingOffsets(t *testing.T) {
	tracker, err := newPathClipStateTracker(nil, nil, 8, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tracker.SnapshotAt(20); err != nil {
		t.Fatal(err)
	}
	if _, err := tracker.SnapshotAt(10); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("decreasing offset error = %v, want ErrInvalidInput", err)
	}
}

func TestPrependClonedDisplayClipRegionsTransfersLocalOwnership(t *testing.T) {
	inherited := []display.ClipRegion{{
		EvenOdd: true,
		Contours: []display.Contour{{Points: []geometry.Point{{X: 1, Y: 2}}}},
	}}
	local := []display.ClipRegion{{
		Contours: []display.Contour{{Points: []geometry.Point{{X: 3, Y: 4}}}},
	}}
	combined := prependClonedDisplayClipRegions(inherited, local)
	if len(combined) != 2 {
		t.Fatalf("combined clip count = %d, want 2", len(combined))
	}
	if !combined[0].EvenOdd {
		t.Fatal("inherited clip fill rule was not preserved")
	}
	if &combined[0].Contours[0].Points[0] == &inherited[0].Contours[0].Points[0] {
		t.Fatal("inherited clip geometry was not deep-cloned")
	}
	if &combined[1].Contours[0].Points[0] != &local[0].Contours[0].Points[0] {
		t.Fatal("local clip geometry was copied instead of transferred")
	}
	combined[0].Contours[0].Points[0].X = 9
	if inherited[0].Contours[0].Points[0].X != 1 {
		t.Fatal("mutating inherited output changed the source snapshot")
	}
}

func TestPathClipRegionReferencesWithDoesNotCloneSegmentBuffers(t *testing.T) {
	inherited := []PathClipRegion{{Segments: []PathSegment{{Kind: PathMove, Points: [3]geometry.Point{{X: 3, Y: 4}}}}}}
	extra := PathClipRegion{Segments: []PathSegment{{Kind: PathClose}}}
	combined := pathClipRegionReferencesWith(inherited, extra)
	if len(combined) != 2 {
		t.Fatalf("combined clip count = %d, want 2", len(combined))
	}
	if &combined[0].Segments[0] != &inherited[0].Segments[0] {
		t.Fatal("combining inherited clips copied segment geometry before budget validation")
	}
	if &combined[1].Segments[0] != &extra.Segments[0] {
		t.Fatal("combining the Form BBox copied its segment geometry before budget validation")
	}
}

func TestPathClipRegionReferencesWithLedgerChargesBeforeCombinedAllocation(t *testing.T) {
	inherited := []PathClipRegion{{}}
	extra := PathClipRegion{Segments: []PathSegment{{Kind: PathClose}}}
	ledger := &pathClipGeometryLedger{}
	combined, err := pathClipRegionReferencesWithLedger(inherited, extra, ledger)
	if err != nil { t.Fatal(err) }
	if len(combined) != 2 { t.Fatalf("combined clip count = %d, want 2", len(combined)) }
	if ledger.used != 1 || ledger.usedDescriptors != 2 { t.Fatalf("temporary charges = (%d, %d), want (1, 2)", ledger.used, ledger.usedDescriptors) }
	if &combined[1].Segments[0] != &extra.Segments[0] { t.Fatal("BBox Segment buffer was copied") }
	ledger.releaseResources(len(extra.Segments), len(combined))
	if ledger.used != 0 || ledger.usedDescriptors != 0 { t.Fatalf("charges after release = (%d, %d), want (0, 0)", ledger.used, ledger.usedDescriptors) }
}

func TestPathClipRegionReferencesWithLedgerRejectsOverBudget(t *testing.T) {
	ledger := &pathClipGeometryLedger{}
	if !ledger.reserveResources(0, pathClipTrackerDescriptorBudget) { t.Fatal("failed to saturate descriptor budget") }
	if _, err := pathClipRegionReferencesWithLedger([]PathClipRegion{{}}, PathClipRegion{}, ledger); !IsCode(err, ErrResourceLimit) { t.Fatalf("error = %v, want ErrResourceLimit", err) }
	if ledger.usedDescriptors != pathClipTrackerDescriptorBudget { t.Fatalf("descriptor charge changed to %d", ledger.usedDescriptors) }
}

func TestFormTraceRejectsOversizedInheritedClipGeometryBeforeReplay(t *testing.T) {
	form := &FormXObject{
		BBox: geometry.Rect{Min: geometry.Point{X: 0, Y: 0}, Max: geometry.Point{X: 10, Y: 10}},
	}
	inherited := []PathClipRegion{{Segments: make([]PathSegment, pathClipTrackerGeometryBudget-4)}}
	if _, err := form.tracePathsWithClips(geometry.Identity(), inherited, 8); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("oversized inherited clip error = %v, want ErrResourceLimit", err)
	}
}

func TestPathClipStateTrackerRejectsOversizedInitialGeometry(t *testing.T) {
	initial := []PathClipRegion{{Segments: make([]PathSegment, pathClipTrackerGeometryBudget+1)}}
	if _, err := newPathClipStateTracker(nil, nil, 8, initial); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("oversized initial clipping geometry error = %v, want ErrResourceLimit", err)
	}
}

func TestPathClipStateTrackerBoundsSavedGeometryBeforeClone(t *testing.T) {
	initial := []PathClipRegion{{Segments: make([]PathSegment, pathClipTrackerGeometryBudget/2+1)}}
	tracker, err := newPathClipStateTracker([]ContentOperation{{Name: "q", Offset: 1}}, nil, 8, initial)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tracker.SnapshotAt(2); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("saved clip snapshot error = %v, want ErrResourceLimit", err)
	}
	if len(tracker.stack) != 0 {
		t.Fatalf("stack length after rejected snapshot = %d, want 0", len(tracker.stack))
	}
}

func TestPathClipStateTrackerReleasesSavedGeometryOnQ(t *testing.T) {
	// The second q must fit after Q releases the discarded active copy.
	// Without that release, the final snapshot would push four copies over
	// the geometry budget; with it, active + saved + snapshot fit.
	initialSegments := pathClipTrackerGeometryBudget/4 + 1
	initial := []PathClipRegion{{Segments: make([]PathSegment, initialSegments)}}
	operations := []ContentOperation{
		{Name: "q", Offset: 1},
		{Name: "Q", Offset: 2},
		{Name: "q", Offset: 3},
	}
	tracker, err := newPathClipStateTracker(operations, nil, 8, initial)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := tracker.SnapshotAt(4)
	if err != nil {
		t.Fatalf("clip geometry should fit after Q releases the previous active copy: %v", err)
	}
	defer tracker.ReleaseSnapshot(snapshot)
	if len(tracker.stack) != 1 {
		t.Fatalf("stack length = %d, want one final saved state", len(tracker.stack))
	}
	wantRetained := initialSegments
	if tracker.retainedSegments != wantRetained {
		t.Fatalf("retained segments = %d, want %d", tracker.retainedSegments, wantRetained)
	}
}

func TestPathClipStateTrackerQReleasesSavedGeometryNotDiscardedActiveGeometry(t *testing.T) {
	initial := []PathClipRegion{{Segments: make([]PathSegment, 2)}}
	clip := PathPaint{Offset: 2, Clip: true, Segments: make([]PathSegment, 3)}
	operations := []ContentOperation{
		{Name: "q", Offset: 1},
		{Name: "n", Offset: 2},
		{Name: "Q", Offset: 3},
	}
	ledger := &pathClipGeometryLedger{}
	tracker, err := newPathClipStateTrackerWithLedger(operations, []PathPaint{clip}, 8, initial, ledger)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := tracker.SnapshotAt(4)
	if err != nil {
		t.Fatalf("snapshot after Q: %v", err)
	}

	if got := len(tracker.active); got != 1 {
		t.Fatalf("active clip count after Q = %d, want 1", got)
	}
	if got := tracker.retainedSegments; got != 0 {
		t.Fatalf("retained saved geometry after Q = %d, want 0", got)
	}
	if got := len(tracker.stack); got != 0 {
		t.Fatalf("stack length after Q = %d, want 0", got)
	}
	if cap(tracker.stack) > 0 && tracker.stack[:cap(tracker.stack)][0] != nil {
		t.Fatal("Q left the popped clip snapshot reachable in the stack backing array")
	}
	if got := len(snapshot); got != 1 || len(snapshot[0].Segments) != 2 {
		t.Fatalf("snapshot after Q = %#v, want the original two-segment clip", snapshot)
	}
	if ledger.used != 4 {
		t.Fatalf("shared charge after Q and snapshot = %d, want active + returned snapshot (4)", ledger.used)
	}
	tracker.ReleaseSnapshot(snapshot)
	if ledger.used != 2 {
		t.Fatalf("shared charge after releasing returned snapshot = %d, want active geometry (2)", ledger.used)
	}
	tracker.Close()
	if ledger.used != 0 {
		t.Fatalf("shared charge after tracker close = %d, want 0", ledger.used)
	}
}
func TestPathClipStateTrackerSnapshotBudgetFailureCanRetryAfterRelease(t *testing.T) {
	initial := []PathClipRegion{{Segments: make([]PathSegment, pathClipTrackerGeometryBudget/2)}}
	tracker, err := newPathClipStateTracker(nil, nil, 8, initial)
	if err != nil {
		t.Fatal(err)
	}
	first, err := tracker.SnapshotAt(0)
	if err != nil {
		t.Fatalf("first snapshot should fit exactly: %v", err)
	}
	if tracker.snapshotSegments != pathClipTrackerGeometryBudget/2 {
		t.Fatalf("first snapshot charge = %d, want %d", tracker.snapshotSegments, pathClipTrackerGeometryBudget/2)
	}
	if _, err := tracker.SnapshotAt(0); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("second snapshot at exhausted peak budget = %v, want ErrResourceLimit", err)
	}
	if tracker.snapshotSegments != pathClipTrackerGeometryBudget/2 {
		t.Fatalf("failed snapshot changed outstanding charge to %d", tracker.snapshotSegments)
	}
	tracker.ReleaseSnapshot(first)
	if tracker.snapshotSegments != 0 {
		t.Fatalf("released snapshot charge = %d, want 0", tracker.snapshotSegments)
	}
	retry, err := tracker.SnapshotAt(0)
	if err != nil {
		t.Fatalf("snapshot retry after release: %v", err)
	}
	tracker.ReleaseSnapshot(retry)
	if tracker.snapshotSegments != 0 {
		t.Fatalf("retry release left snapshot charge %d, want 0", tracker.snapshotSegments)
	}
}

func TestPathClipStateTrackersShareAggregateGeometryBudget(t *testing.T) {
	newParent := func(t *testing.T) (*pathClipGeometryLedger, *pathClipStateTracker, []PathClipRegion) {
		t.Helper()
		ledger := &pathClipGeometryLedger{}
		initial := []PathClipRegion{{Segments: make([]PathSegment, pathClipTrackerGeometryBudget/2-1)}}
		parent, err := newPathClipStateTrackerWithLedger(nil, nil, 8, initial, ledger)
		if err != nil {
			t.Fatal(err)
		}
		snapshot, err := parent.SnapshotAt(0)
		if err != nil {
			t.Fatal(err)
		}
		if want := pathClipTrackerGeometryBudget - 2; ledger.used != want {
			t.Fatalf("parent active + outstanding snapshot charge = %d, want %d", ledger.used, want)
		}
		return ledger, parent, snapshot
	}

	t.Run("exact shared limit", func(t *testing.T) {
		ledger, parent, snapshot := newParent(t)
		childInitial := []PathClipRegion{{Segments: make([]PathSegment, 2)}}
		child, err := newPathClipStateTrackerWithLedger(nil, nil, 8, childInitial, ledger)
		if err != nil {
			t.Fatalf("child at exact aggregate limit: %v", err)
		}
		if ledger.used != pathClipTrackerGeometryBudget {
			t.Fatalf("aggregate charge = %d, want exact limit %d", ledger.used, pathClipTrackerGeometryBudget)
		}
		child.Close()
		parent.Close()
		if ledger.used != pathClipTrackerGeometryBudget/2-1 {
			t.Fatalf("outstanding caller snapshot charge after tracker close = %d, want %d", ledger.used, pathClipTrackerGeometryBudget/2-1)
		}
		parent.ReleaseSnapshot(snapshot)
		if ledger.used != 0 {
			t.Fatalf("aggregate charge after final snapshot release = %d, want 0", ledger.used)
		}
	})

	t.Run("one over shared limit", func(t *testing.T) {
		ledger, parent, snapshot := newParent(t)
		childInitial := []PathClipRegion{{Segments: make([]PathSegment, 3)}}
		if _, err := newPathClipStateTrackerWithLedger(nil, nil, 8, childInitial, ledger); !IsCode(err, ErrResourceLimit) {
			t.Fatalf("child one segment over aggregate limit error = %v, want ErrResourceLimit", err)
		}
		if ledger.used != pathClipTrackerGeometryBudget-2 {
			t.Fatalf("rejected child changed aggregate charge to %d", ledger.used)
		}
		parent.Close()
		parent.ReleaseSnapshot(snapshot)
		if ledger.used != 0 {
			t.Fatalf("aggregate charge after cleanup = %d, want 0", ledger.used)
		}
	})
}

func TestPathClipStateTrackerAccountsForOutstandingSnapshots(t *testing.T) {
	initial := []PathClipRegion{{Segments: make([]PathSegment, pathClipTrackerGeometryBudget/4)}}
	tracker, err := newPathClipStateTracker(nil, nil, 8, initial)
	if err != nil {
		t.Fatal(err)
	}
	first, err := tracker.SnapshotAt(0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := tracker.SnapshotAt(0)
	if err != nil {
		t.Fatalf("second outstanding snapshot should fit: %v", err)
	}
	wantCharge := pathClipTrackerGeometryBudget / 2
	if tracker.snapshotSegments != wantCharge {
		t.Fatalf("snapshot segment charge = %d, want %d", tracker.snapshotSegments, wantCharge)
	}
	tracker.ReleaseSnapshot(first)
	tracker.ReleaseSnapshot(first) // a duplicate release must not debit another snapshot.
	if tracker.snapshotSegments != pathClipTrackerGeometryBudget/4 {
		t.Fatalf("snapshot segment charge after duplicate release = %d, want %d", tracker.snapshotSegments, pathClipTrackerGeometryBudget/4)
	}
	tracker.ReleaseSnapshot(second)
	if tracker.snapshotSegments != 0 {
		t.Fatalf("final snapshot segment charge = %d, want 0", tracker.snapshotSegments)
	}
	tracker.ReleaseSnapshot(second)
	if tracker.snapshotSegments != 0 {
		t.Fatalf("duplicate final release changed charge to %d, want 0", tracker.snapshotSegments)
	}
}

// TestBuildPageFormPathDisplayListPropagatesPageClipIntoRootForms verifies
// that page-content W/W* state is inherited by root Form Do invocations and
// that q/Q restoration keeps sibling invocations independent.
func TestPathClipStateTrackerSharedLedgerSnapshotReleaseUnblocksSiblingTracker(t *testing.T) {
	ledger := &pathClipGeometryLedger{}
	halfBudget := pathClipTrackerGeometryBudget / 2
	initial := []PathClipRegion{{Segments: make([]PathSegment, halfBudget)}}
	parent, err := newPathClipStateTrackerWithLedger(nil, nil, 8, initial, ledger)
	if err != nil {
		t.Fatal(err)
	}
	parentSnapshot, err := parent.SnapshotAt(0)
	if err != nil {
		t.Fatal(err)
	}
	if ledger.used != pathClipTrackerGeometryBudget {
		t.Fatalf("parent active + snapshot charge = %d, want exact budget %d", ledger.used, pathClipTrackerGeometryBudget)
	}

	// Closing the parent releases its active geometry but the caller-owned
	// snapshot must continue to consume the shared ledger budget.
	parent.Close()
	if ledger.used != halfBudget {
		t.Fatalf("ledger after parent close = %d, want retained snapshot charge %d", ledger.used, halfBudget)
	}

	child, err := newPathClipStateTrackerWithLedger(nil, nil, 8, initial, ledger)
	if err != nil {
		t.Fatalf("sibling tracker at remaining shared budget: %v", err)
	}
	if ledger.used != pathClipTrackerGeometryBudget {
		t.Fatalf("parent snapshot + child active charge = %d, want exact budget %d", ledger.used, pathClipTrackerGeometryBudget)
	}
	if _, err := child.SnapshotAt(0); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("child snapshot while parent snapshot is retained = %v, want ErrResourceLimit", err)
	}
	if child.snapshotSegments != 0 || ledger.used != pathClipTrackerGeometryBudget {
		t.Fatalf("rejected child snapshot changed charges: snapshots=%d ledger=%d, want 0/%d",
			child.snapshotSegments, ledger.used, pathClipTrackerGeometryBudget)
	}

	// Snapshot ownership remains with the parent even after Close; releasing
	// it must make enough aggregate capacity available for the sibling retry.
	parent.ReleaseSnapshot(parentSnapshot)
	if ledger.used != halfBudget {
		t.Fatalf("ledger after releasing parent snapshot = %d, want child active charge %d", ledger.used, halfBudget)
	}
	childSnapshot, err := child.SnapshotAt(0)
	if err != nil {
		t.Fatalf("child snapshot retry after sibling release: %v", err)
	}
	if len(childSnapshot) != 1 || len(childSnapshot[0].Segments) != halfBudget {
		t.Fatalf("child snapshot geometry = %#v, want one region with %d segments", childSnapshot, halfBudget)
	}
	if child.snapshotSegments != halfBudget || ledger.used != pathClipTrackerGeometryBudget {
		t.Fatalf("charges after child retry = snapshots:%d ledger:%d, want %d/%d",
			child.snapshotSegments, ledger.used, halfBudget, pathClipTrackerGeometryBudget)
	}

	child.ReleaseSnapshot(childSnapshot)
	child.Close()
	if ledger.used != 0 {
		t.Fatalf("ledger after sibling cleanup = %d, want 0", ledger.used)
	}
}

func TestPathClipStateTrackerSnapshotRetryAfterReleasingEarlierSnapshot(t *testing.T) {
	ledger := &pathClipGeometryLedger{}
	initial := []PathClipRegion{{Segments: make([]PathSegment, 1)}}
	paints := []PathPaint{{
		Clip:     true,
		Segments: make([]PathSegment, pathClipTrackerGeometryBudget/2-1),
		Offset:   1,
	}}
	tracker, err := newPathClipStateTrackerWithLedger(nil, paints, 8, initial, ledger)
	if err != nil {
		t.Fatal(err)
	}
	first, err := tracker.SnapshotAt(0)
	if err != nil {
		t.Fatal(err)
	}
	if ledger.used != 2 {
		t.Fatalf("initial active + snapshot charge = %d, want 2", ledger.used)
	}

	if _, err := tracker.SnapshotAt(2); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("snapshot while earlier snapshot is retained = %v, want ErrResourceLimit", err)
	}
	if tracker.paintIndex != 1 || len(tracker.active) != 2 {
		t.Fatalf("failed snapshot lost replay progress: paintIndex=%d activeRegions=%d, want 1/2", tracker.paintIndex, len(tracker.active))
	}
	if tracker.snapshotSegments != 1 || ledger.used != pathClipTrackerGeometryBudget/2+1 {
		t.Fatalf("charge after rejected snapshot = snapshots:%d ledger:%d, want 1/%d",
			tracker.snapshotSegments, ledger.used, pathClipTrackerGeometryBudget/2+1)
	}

	tracker.ReleaseSnapshot(first)
	if tracker.snapshotSegments != 0 || ledger.used != pathClipTrackerGeometryBudget/2 {
		t.Fatalf("charge after releasing earlier snapshot = snapshots:%d ledger:%d, want 0/%d",
			tracker.snapshotSegments, ledger.used, pathClipTrackerGeometryBudget/2)
	}
	retry, err := tracker.SnapshotAt(2)
	if err != nil {
		t.Fatalf("snapshot retry after releasing earlier snapshot: %v", err)
	}
	if len(retry) != 2 || len(retry[0].Segments) != 1 || len(retry[1].Segments) != pathClipTrackerGeometryBudget/2-1 {
		t.Fatalf("retried snapshot geometry = %d regions, want 2 regions with 1 and %d segments",
			len(retry), pathClipTrackerGeometryBudget/2-1)
	}
	if tracker.snapshotSegments != pathClipTrackerGeometryBudget/2 || ledger.used != pathClipTrackerGeometryBudget {
		t.Fatalf("charge after successful retry = snapshots:%d ledger:%d, want %d/%d",
			tracker.snapshotSegments, ledger.used, pathClipTrackerGeometryBudget/2, pathClipTrackerGeometryBudget)
	}
	tracker.ReleaseSnapshot(retry)
	tracker.Close()
	if ledger.used != 0 {
		t.Fatalf("ledger charge after cleanup = %d, want 0", ledger.used)
	}
}

func TestPathClipStateTrackerCloseReleasesDifferentSizedSnapshotsIndependently(t *testing.T) {
	ledger := &pathClipGeometryLedger{}
	tracker, err := newPathClipStateTrackerWithLedger(nil,
		[]PathPaint{{Clip: true, Segments: make([]PathSegment, 3), Offset: 1}},
		8,
		[]PathClipRegion{{Segments: make([]PathSegment, 2)}},
		ledger)
	if err != nil {
		t.Fatal(err)
	}
	first, err := tracker.SnapshotAt(0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := tracker.SnapshotAt(2)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || len(first[0].Segments) != 2 {
		t.Fatalf("first snapshot geometry = %#v, want one 2-segment region", first)
	}
	if len(second) != 2 || len(second[0].Segments) != 2 || len(second[1].Segments) != 3 {
		t.Fatalf("second snapshot geometry = %#v, want 2- and 3-segment regions", second)
	}
	if ledger.used != 12 || tracker.snapshotSegments != 7 {
		t.Fatalf("charge before Close = ledger:%d snapshots:%d, want 12/7", ledger.used, tracker.snapshotSegments)
	}

	tracker.Close()
	if ledger.used != 7 || tracker.snapshotSegments != 7 {
		t.Fatalf("charge after Close = ledger:%d snapshots:%d, want 7/7", ledger.used, tracker.snapshotSegments)
	}
	tracker.ReleaseSnapshot(second)
	if ledger.used != 2 || tracker.snapshotSegments != 2 {
		t.Fatalf("charge after releasing 5-segment snapshot = ledger:%d snapshots:%d, want 2/2", ledger.used, tracker.snapshotSegments)
	}
	tracker.ReleaseSnapshot(second)
	if ledger.used != 2 || tracker.snapshotSegments != 2 {
		t.Fatalf("duplicate 5-segment release changed charge = ledger:%d snapshots:%d, want 2/2", ledger.used, tracker.snapshotSegments)
	}
	tracker.ReleaseSnapshot(first)
	if ledger.used != 0 || tracker.snapshotSegments != 0 {
		t.Fatalf("charge after releasing 2-segment snapshot = ledger:%d snapshots:%d, want 0/0", ledger.used, tracker.snapshotSegments)
	}
}

func TestPathClipStateTrackerCloseReleasesMultipleSnapshotsIndependently(t *testing.T) {
	ledger := &pathClipGeometryLedger{}
	tracker, err := newPathClipStateTrackerWithLedger(nil, nil, 8,
		[]PathClipRegion{{Segments: make([]PathSegment, 2)}}, ledger)
	if err != nil {
		t.Fatal(err)
	}
	first, err := tracker.SnapshotAt(0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := tracker.SnapshotAt(0)
	if err != nil {
		t.Fatal(err)
	}
	if ledger.used != 6 || tracker.snapshotSegments != 4 {
		t.Fatalf("charge before Close = ledger:%d snapshots:%d, want 6/4", ledger.used, tracker.snapshotSegments)
	}

	tracker.Close()
	if ledger.used != 4 || tracker.snapshotSegments != 4 {
		t.Fatalf("charge after Close = ledger:%d snapshots:%d, want 4/4", ledger.used, tracker.snapshotSegments)
	}
	tracker.ReleaseSnapshot(second)
	if ledger.used != 2 || tracker.snapshotSegments != 2 {
		t.Fatalf("charge after releasing second snapshot = ledger:%d snapshots:%d, want 2/2", ledger.used, tracker.snapshotSegments)
	}
	tracker.ReleaseSnapshot(second)
	if ledger.used != 2 || tracker.snapshotSegments != 2 {
		t.Fatalf("duplicate second release changed charge = ledger:%d snapshots:%d, want 2/2", ledger.used, tracker.snapshotSegments)
	}
	tracker.ReleaseSnapshot(first)
	if ledger.used != 0 || tracker.snapshotSegments != 0 {
		t.Fatalf("charge after releasing first snapshot = ledger:%d snapshots:%d, want 0/0", ledger.used, tracker.snapshotSegments)
	}
	tracker.Close()
	if ledger.used != 0 {
		t.Fatalf("repeated Close changed released snapshot charge to %d, want 0", ledger.used)
	}
}

func TestPathClipStateTrackerSnapshotReleaseIsolatesSharedLedgerOwners(t *testing.T) {
	ledger := &pathClipGeometryLedger{}
	trackerA, err := newPathClipStateTrackerWithLedger(nil, nil, 8,
		[]PathClipRegion{{Segments: make([]PathSegment, 2)}}, ledger)
	if err != nil {
		t.Fatal(err)
	}
	trackerB, err := newPathClipStateTrackerWithLedger(nil, nil, 8,
		[]PathClipRegion{{Segments: make([]PathSegment, 3)}}, ledger)
	if err != nil {
		t.Fatal(err)
	}
	snapshotA, err := trackerA.SnapshotAt(0)
	if err != nil {
		t.Fatal(err)
	}
	snapshotB, err := trackerB.SnapshotAt(0)
	if err != nil {
		t.Fatal(err)
	}
	if ledger.used != 10 {
		t.Fatalf("shared charge with both snapshots = %d, want 10", ledger.used)
	}

	// A tracker must not release a different owner's snapshot merely because
	// both trackers account against the same traversal-wide geometry ledger.
	trackerA.ReleaseSnapshot(snapshotB)
	trackerB.ReleaseSnapshot(snapshotA)
	if ledger.used != 10 || trackerA.snapshotSegments != 2 || trackerB.snapshotSegments != 3 {
		t.Fatalf("cross-owner release changed accounting: ledger=%d A=%d B=%d, want 10/2/3",
			ledger.used, trackerA.snapshotSegments, trackerB.snapshotSegments)
	}

	trackerB.ReleaseSnapshot(snapshotB)
	if ledger.used != 7 || trackerB.snapshotSegments != 0 || trackerA.snapshotSegments != 2 {
		t.Fatalf("releasing B snapshot changed accounting: ledger=%d A=%d B=%d, want 7/2/0",
			ledger.used, trackerA.snapshotSegments, trackerB.snapshotSegments)
	}
	trackerA.ReleaseSnapshot(snapshotA)
	if ledger.used != 5 || trackerA.snapshotSegments != 0 {
		t.Fatalf("releasing A snapshot changed accounting: ledger=%d A=%d, want 5/0",
			ledger.used, trackerA.snapshotSegments)
	}

	trackerA.Close()
	trackerB.Close()
	if ledger.used != 0 {
		t.Fatalf("shared charge after closing both owners = %d, want 0", ledger.used)
	}
}

func TestPathClipStateTrackerClosePreservesOutstandingSnapshotCharge(t *testing.T) {
	ledger := &pathClipGeometryLedger{}
	initial := []PathClipRegion{{Segments: make([]PathSegment, 2)}}
	tracker, err := newPathClipStateTrackerWithLedger(
		[]ContentOperation{{Name: "q", Offset: 1}},
		nil,
		8,
		initial,
		ledger,
	)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := tracker.SnapshotAt(2)
	if err != nil {
		t.Fatal(err)
	}
	if ledger.used != 6 {
		t.Fatalf("shared charge before Close = %d, want active + saved + returned snapshot (6)", ledger.used)
	}

	tracker.Close()
	if ledger.used != 2 {
		t.Fatalf("shared charge after Close = %d, want only outstanding snapshot (2)", ledger.used)
	}
	if tracker.snapshotSegments != 2 {
		t.Fatalf("outstanding snapshot charge after Close = %d, want 2", tracker.snapshotSegments)
	}
	if len(snapshot) != 1 || len(snapshot[0].Segments) != 2 {
		t.Fatalf("Close invalidated caller-owned snapshot: %#v", snapshot)
	}

	tracker.Close()
	if ledger.used != 2 {
		t.Fatalf("repeated Close changed outstanding snapshot charge to %d, want 2", ledger.used)
	}
	if _, err := tracker.SnapshotAt(3); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("SnapshotAt after Close error = %v, want ErrInvalidInput", err)
	}
	if ledger.used != 2 {
		t.Fatalf("rejected post-Close snapshot changed shared charge to %d, want 2", ledger.used)
	}
	tracker.ReleaseSnapshot(snapshot)
	if ledger.used != 0 {
		t.Fatalf("shared charge after releasing post-Close snapshot = %d, want 0", ledger.used)
	}
	if len(snapshot) != 1 || len(snapshot[0].Segments) != 2 {
		t.Fatalf("ReleaseSnapshot mutated caller-owned snapshot: %#v", snapshot)
	}
	tracker.ReleaseSnapshot(snapshot)
	if ledger.used != 0 {
		t.Fatalf("duplicate post-Close release changed shared charge to %d, want 0", ledger.used)
	}
}

func TestBuildPageFormPathDisplayListPropagatesPageClipIntoRootForms(t *testing.T) {
	pageContent := "q 2 0 0 2 10 20 cm 0 0 5 5 re W n /Fm Do Q /Fm Do"
	formContent := "1 1 m 2 1 l 2 2 l f"
	objects := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 100 100] /Resources << /XObject << /Fm 5 0 R >> >> >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>\nendobj\n",
		fmt.Sprintf("4 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(pageContent), pageContent),
		fmt.Sprintf("5 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(formContent), formContent),
	}
	var data bytes.Buffer
	data.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objects)+1)
	for i, object := range objects {
		offsets[i+1] = data.Len()
		data.WriteString(object)
	}
	xrefOffset := data.Len()
	fmt.Fprintf(&data, "xref\n0 %d\n", len(offsets))
	data.WriteString("0000000000 65535 f \n")
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&data, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&data, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n", len(offsets), xrefOffset)
	data.WriteString("%%EOF\n")

	doc, err := OpenPDF(bytes.NewReader(data.Bytes()), int64(data.Len()), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	list, err := doc.BuildPageFormPathDisplayList(0, ContentParseOptions{}, 0.1, 256, 8, 16)
	if err != nil {
		t.Fatal(err)
	}
	if list.Len() != 2 {
		t.Fatalf("Form command count = %d, want 2 sibling invocations", list.Len())
	}
	if got := len(list.Commands[0].Path.ActiveClips); got != 2 {
		t.Fatalf("first sibling clip count = %d, want page path clip + Form BBox", got)
	}
	if got := len(list.Commands[1].Path.ActiveClips); got != 1 {
		t.Fatalf("second sibling clip count = %d, want only Form BBox after page Q", got)
	}
	firstClip := list.Commands[0].Path.ActiveClips[0]
	if len(firstClip.Contours) != 1 || len(firstClip.Contours[0].Points) < 3 ||
		firstClip.Contours[0].Points[0] != (geometry.Point{X: 10, Y: 20}) {
		t.Fatalf("first sibling did not retain the page path clip: %#v", firstClip)
	}

	combined, err := doc.BuildPageCombinedDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 256)
	if err != nil {
		t.Fatal(err)
	}
	if combined.Len() != 2 {
		t.Fatalf("combined Form command count = %d, want 2", combined.Len())
	}
	if got := len(combined.Commands[0].Path.ActiveClips); got != 2 {
		t.Fatalf("combined first sibling clip count = %d, want page path clip + Form BBox without duplication", got)
	}
	if got := len(combined.Commands[1].Path.ActiveClips); got != 1 {
		t.Fatalf("combined second sibling clip count = %d, want only Form BBox after Q", got)
	}
}

// TestBuildPageFormPathDisplayListPreservesPageClipStateAcrossContentsStreams
// verifies that q/CTM state and path clips flow across /Contents array members,
// while later clips and Q restoration affect only subsequent Form invocations.
func TestBuildPageFormPathDisplayListPreservesPageClipStateAcrossContentsStreams(t *testing.T) {
	firstStream := "q 2 0 0 2 10 20 cm"
	secondStream := "0 0 5 5 re W n /Fm Do 0 0 2 2 re W n /Fm Do Q /Fm Do"
	formContent := "1 1 m 2 1 l 2 2 l f"
	objects := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 100 100] /Resources << /XObject << /Fm 5 0 R >> >> >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents [4 0 R 6 0 R] >>\nendobj\n",
		fmt.Sprintf("4 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(firstStream), firstStream),
		fmt.Sprintf("5 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(formContent), formContent),
		fmt.Sprintf("6 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(secondStream), secondStream),
	}
	var data bytes.Buffer
	data.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objects)+1)
	for i, object := range objects {
		offsets[i+1] = data.Len()
		data.WriteString(object)
	}
	xrefOffset := data.Len()
	fmt.Fprintf(&data, "xref\n0 %d\n", len(offsets))
	data.WriteString("0000000000 65535 f \n")
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&data, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&data, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n", len(offsets), xrefOffset)
	data.WriteString("%%EOF\n")

	doc, err := OpenPDF(bytes.NewReader(data.Bytes()), int64(data.Len()), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	operations, err := doc.ParsePageContents(0, ContentParseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var doOffsets []int
	for _, operation := range operations {
		if operation.Name == "Do" {
			doOffsets = append(doOffsets, operation.Offset)
		}
	}
	if len(doOffsets) != 3 {
		t.Fatalf("page Do offsets = %v, want three invocations", doOffsets)
	}
	for i := 1; i < len(doOffsets); i++ {
		if doOffsets[i] <= doOffsets[i-1] {
			t.Fatalf("page Do offsets are not strictly increasing: %v", doOffsets)
		}
	}

	list, err := doc.BuildPageFormPathDisplayList(0, ContentParseOptions{}, 0.1, 256, 8, 16)
	if err != nil {
		t.Fatal(err)
	}
	if list.Len() != 3 {
		t.Fatalf("Form command count = %d, want 3 sibling invocations", list.Len())
	}
	wantClipCounts := []int{2, 3, 1} // page clip + BBox; two page clips + BBox; BBox only.
	for i, want := range wantClipCounts {
		if got := len(list.Commands[i].Path.ActiveClips); got != want {
			t.Fatalf("Form %d active clip count = %d, want %d", i, got, want)
		}
	}
	firstClip := list.Commands[0].Path.ActiveClips[0]
	if len(firstClip.Contours) != 1 || len(firstClip.Contours[0].Points) < 3 ||
		firstClip.Contours[0].Points[0] != (geometry.Point{X: 10, Y: 20}) {
		t.Fatalf("first Form did not inherit the cross-stream CTM-transformed clip: %#v", firstClip)
	}
	secondClip := list.Commands[1].Path.ActiveClips[1]
	if len(secondClip.Contours) != 1 || len(secondClip.Contours[0].Points) < 3 ||
		secondClip.Contours[0].Points[0] != (geometry.Point{X: 10, Y: 20}) {
		t.Fatalf("second Form did not inherit the later clip from the second stream: %#v", secondClip)
	}

	combined, err := doc.BuildPageCombinedDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 256)
	if err != nil {
		t.Fatal(err)
	}
	if combined.Len() != 3 {
		t.Fatalf("combined Form command count = %d, want 3", combined.Len())
	}
	for i, want := range wantClipCounts {
		if got := len(combined.Commands[i].Path.ActiveClips); got != want {
			t.Fatalf("combined Form %d active clip count = %d, want %d", i, got, want)
		}
	}
}


func TestCombinedPathDisplayConversionSharesDashPeakAndRollsBack(t *testing.T) {
	paths := []PathPaint{
		{
			Stroke: true,
			Segments: []PathSegment{
				{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
				{Kind: PathLine, Points: [3]geometry.Point{{X: 4, Y: 0}}},
			},
			StrokeStyle: StrokeStyle{Width: 1, Dash: []float64{2, 3}},
		},
		{
			Stroke: true,
			Segments: []PathSegment{
				{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 1}}},
				{Kind: PathLine, Points: [3]geometry.Point{{X: 4, Y: 1}}},
			},
			StrokeStyle: StrokeStyle{Width: 1, Dash: []float64{5, 7}},
		},
	}
	sourceEntries := pathPaintDashEntryCount(paths)
	if sourceEntries != 4 {
		t.Fatalf("source PathPaint dash entries = %d, want 4", sourceEntries)
	}

	t.Run("exact source and output peak", func(t *testing.T) {
		ledger := &pathClipGeometryLedger{}
		parentEntries := pathClipTrackerDashEntryBudget - 2*sourceEntries
		if !ledger.reserveDashEntries(parentEntries + sourceEntries) {
			t.Fatal("failed to reserve parent and source PathPaint dash entries")
		}
		transform := geometry.Matrix{A: 2, D: 2}
		list, _, err := displayListFromPathsWithinGeometryBudgetWithTransform(paths, 0.1, 16, 16, transform, ledger)
		if err != nil {
			t.Fatalf("convert combined paths at exact shared dash peak: %v", err)
		}
		if got := displayListDashEntryCount(list); got != sourceEntries {
			t.Fatalf("retained DisplayList dash entries = %d, want %d", got, sourceEntries)
		}
		if ledger.usedDashEntries != pathClipTrackerDashEntryBudget {
			t.Fatalf("shared dash peak = %d, want %d", ledger.usedDashEntries, pathClipTrackerDashEntryBudget)
		}
		if len(list.Commands) != 2 || list.Commands[0].Transform != transform {
			t.Fatalf("transformed path commands = %d, first transform = %#v", len(list.Commands), list.Commands[0].Transform)
		}
	})

	t.Run("one over rolls back all converted output copies", func(t *testing.T) {
		ledger := &pathClipGeometryLedger{}
		parentEntries := pathClipTrackerDashEntryBudget - 2*sourceEntries + 1
		if !ledger.reserveDashEntries(parentEntries + sourceEntries) {
			t.Fatal("failed to reserve parent and source PathPaint dash entries")
		}
		if _, _, err := displayListFromPathsWithinGeometryBudgetWithTransform(paths, 0.1, 16, 16, geometry.Identity(), ledger); !IsCode(err, ErrResourceLimit) {
			t.Fatalf("one-over combined dash conversion error = %v, want ErrResourceLimit", err)
		}
		want := parentEntries + sourceEntries
		if ledger.usedDashEntries != want {
			t.Fatalf("failed conversion left dash charge %d, want parent and source %d", ledger.usedDashEntries, want)
		}
	})

	t.Run("geometry failure rolls back earlier output reservations", func(t *testing.T) {
		ledger := &pathClipGeometryLedger{}
		const parentEntries = 7
		if !ledger.reserveDashEntries(parentEntries + sourceEntries) {
			t.Fatal("failed to reserve parent and source PathPaint dash entries")
		}
		if _, _, err := displayListFromPathsWithinGeometryBudget(paths, 0.1, 16, 1, ledger); !IsCode(err, ErrResourceLimit) {
			t.Fatalf("aggregate geometry conversion error = %v, want ErrResourceLimit", err)
		}
		want := parentEntries + sourceEntries
		if ledger.usedDashEntries != want {
			t.Fatalf("geometry failure retained output dash charge %d, want parent and source %d", ledger.usedDashEntries, want)
		}
	})

	t.Run("conversion error releases in-progress reservation", func(t *testing.T) {
		ledger := &pathClipGeometryLedger{}
		const parentEntries = 7
		if !ledger.reserveDashEntries(parentEntries) {
			t.Fatal("failed to reserve parent dash entries")
		}
		invalidTransform := geometry.Matrix{A: math.NaN(), D: 1}
		if _, _, err := displayListFromPathsWithinGeometryBudgetWithTransform(paths[:1], 0.1, 16, 16, invalidTransform, ledger); !IsCode(err, ErrInvalidInput) {
			t.Fatalf("invalid-transform conversion error = %v, want ErrInvalidInput", err)
		}
		if ledger.usedDashEntries != parentEntries {
			t.Fatalf("failed conversion retained dash charge %d, want parent reservation %d", ledger.usedDashEntries, parentEntries)
		}
	})
}


func TestCombinedPathConversionPreservesNoOpPathSemantics(t *testing.T) {
	noOp := PathPaint{
		Segments: []PathSegment{
			{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}},
			{Kind: PathLine, Points: [3]geometry.Point{{X: 3, Y: 0}}},
		},
	}
	list, _, err := displayListFromPathsWithinGeometryBudgetWithTransformAndOperationAndPaintFilter(
		[]PathPaint{noOp}, 0.1, 16, 16, geometry.Identity(), nil, "BuildPageCombinedDisplayList", false,
	)
	if err != nil {
		t.Fatalf("convert page no-op path: %v", err)
	}
	if list.Len() != 1 {
		t.Fatalf("page no-op path command count = %d, want 1 to preserve page converter semantics", list.Len())
	}

	clipOnly := noOp
	clipOnly.Clip = true
	list, _, err = displayListFromPathsWithinGeometryBudgetWithTransformAndOperationAndPaintFilter(
		[]PathPaint{clipOnly}, 0.1, 16, 16, geometry.Identity(), nil, "BuildPageCombinedDisplayList", false,
	)
	if err != nil {
		t.Fatalf("convert page clip-only path: %v", err)
	}
	if list.Len() != 0 {
		t.Fatalf("page clip-only path command count = %d, want 0", list.Len())
	}
}


type cancelOnSecondFormTextErrContext struct {
	context.Context
	calls int
}

func (c *cancelOnSecondFormTextErrContext) Err() error {
	c.calls++
	if c.calls >= 2 {
		return context.Canceled
	}
	return nil
}

func TestBuildPageFormTextDisplayListHonorsPreCanceledContextBeforeTracing(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	list, err := doc.buildPageFormTextDisplayListContext(ctx, -1, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 128, geometry.Identity(), 8, 16)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled request error = %v, want context.Canceled before page tracing", err)
	}
	if list != nil {
		t.Fatal("pre-canceled Form text build returned a DisplayList")
	}
}

func TestBuildPageFormTextDisplayListRechecksCancellationAfterTracing(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx := &cancelOnSecondFormTextErrContext{Context: context.Background()}
	list, err := doc.buildPageFormTextDisplayListContext(ctx, 0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 128, geometry.Identity(), 8, 16)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("request error = %v, want context.Canceled immediately after page tracing", err)
	}
	if list != nil {
		t.Fatal("canceled Form text build returned a DisplayList")
	}
	if ctx.calls != 3 {
		t.Fatalf("context Err calls = %d, want preflight, context-aware trace, and post-trace checks", ctx.calls)
	}
}


type cancelOnSecondFormPathErrContext struct {
	context.Context
	calls int
}

func (c *cancelOnSecondFormPathErrContext) Err() error {
	c.calls++
	if c.calls >= 2 {
		return context.Canceled
	}
	return nil
}

func TestBuildPageFormPathDisplayListHonorsPreCanceledContextBeforeTracing(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	list, err := doc.BuildPageFormPathDisplayListContext(ctx, -1, ContentParseOptions{}, 0.1, 128, 8, 16)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled request error = %v, want context.Canceled before page tracing", err)
	}
	if list != nil {
		t.Fatal("pre-canceled Form path build returned a DisplayList")
	}
}

func TestBuildPageFormPathDisplayListRechecksCancellationAfterTracing(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx := &cancelOnSecondFormPathErrContext{Context: context.Background()}
	list, err := doc.BuildPageFormPathDisplayListContext(ctx, 0, ContentParseOptions{}, 0.1, 128, 8, 16)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("request error = %v, want context.Canceled immediately after page tracing", err)
	}
	if list != nil {
		t.Fatal("canceled Form path build returned a DisplayList")
	}
	if ctx.calls != 3 {
		t.Fatalf("context Err calls = %d, want preflight, context-aware trace, and post-trace checks", ctx.calls)
	}
}

func TestBuildPageFormPathDisplayListForDisplayHonorsPreCanceledContextBeforePageLookup(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	list, err := doc.BuildPageFormPathDisplayListForDisplayContext(ctx, -1, ContentParseOptions{}, 0.1, 128, 8, 16)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled display-space request error = %v, want context.Canceled before page lookup", err)
	}
	if list != nil {
		t.Fatal("pre-canceled display-space Form path build returned a DisplayList")
	}
}


type cancelAtFormPathErrContext struct {
	context.Context
	calls    int
	cancelAt int
}

func (c *cancelAtFormPathErrContext) Err() error {
	c.calls++
	if c.calls >= c.cancelAt {
		return context.Canceled
	}
	return nil
}

func TestMergeFormPathDisplayEventsContextPreservesStableOperationOrder(t *testing.T) {
	commands := []display.Command{
		{ContentOffset: 1},
		{ContentOffset: 3},
		{ContentOffset: 3},
		{ContentOffset: 8},
	}
	invocations := []FormXObjectInvocation{
		{Offset: 2},
		{Offset: 3},
		{Offset: 7},
	}
	events, err := mergeFormPathDisplayEventsContext(context.Background(), commands, invocations)
	if err != nil {
		t.Fatalf("merge events: %v", err)
	}
	if len(events) != 7 {
		t.Fatalf("merged event count = %d, want 7", len(events))
	}
	want := []struct {
		offset int
		kind   string
	}{
		{1, "command"},
		{2, "invocation"},
		{3, "command"},
		{3, "command"},
		{3, "invocation"},
		{7, "invocation"},
		{8, "command"},
	}
	for i, event := range events {
		kind := "invocation"
		if event.command != nil {
			kind = "command"
		}
		if event.offset != want[i].offset || kind != want[i].kind {
			t.Fatalf("event %d = (%d, %s), want (%d, %s)", i, event.offset, kind, want[i].offset, want[i].kind)
		}
	}
}

func TestMergeFormPathDisplayEventsContextCancelsDuringMerge(t *testing.T) {
	commands := make([]display.Command, 512)
	invocations := make([]FormXObjectInvocation, 512)
	for i := range commands {
		commands[i].ContentOffset = i * 2
		invocations[i].Offset = i*2 + 1
	}
	ctx := &cancelAtFormPathErrContext{Context: context.Background(), cancelAt: 300}
	events, err := mergeFormPathDisplayEventsContext(ctx, commands, invocations)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("merge error = %v, want context.Canceled", err)
	}
	if events != nil {
		t.Fatalf("canceled merge returned %d partial events", len(events))
	}
	if ctx.calls != 300 {
		t.Fatalf("context Err calls = %d, want 300", ctx.calls)
	}
}

func TestBuildPageFormPathDisplayListRechecksCancellationDuringPageClipPreparation(t *testing.T) {
	for _, cancelAt := range []int{3, 4} {
		t.Run(fmt.Sprintf("Err call %d", cancelAt), func(t *testing.T) {
			data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q"))
			doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer doc.Close()

			ctx := &cancelAtFormPathErrContext{Context: context.Background(), cancelAt: cancelAt}
			list, err := doc.BuildPageFormPathDisplayListContext(ctx, 0, ContentParseOptions{}, 0.1, 128, 8, 16)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("request error = %v, want context.Canceled during page clip preparation", err)
			}
			if list != nil {
				t.Fatal("canceled page clip preparation returned a DisplayList")
			}
			if ctx.calls != cancelAt+1 {
				t.Fatalf("context Err calls = %d, want cancellation at call %d plus the post-cancel check", ctx.calls, cancelAt)
			}
		})
	}
}


func TestPathClipStateTrackerSnapshotAtObservesCancellationDuringReplay(t *testing.T) {
	operations := make([]ContentOperation, 512)
	for i := range operations {
		operations[i] = ContentOperation{Name: "n", Offset: i}
	}
	ctx := &cancelAtFormPathErrContext{Context: context.Background(), cancelAt: 20}
	tracker, err := newPathClipStateTrackerContext(ctx, operations, nil, 8, nil)
	if err != nil {
		t.Fatalf("create context-aware tracker: %v", err)
	}
	defer tracker.Close()
	if snapshot, err := tracker.SnapshotAt(len(operations) + 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("SnapshotAt error = %v, want context.Canceled", err)
	} else if snapshot != nil {
		t.Fatalf("canceled SnapshotAt returned partial snapshot: %+v", snapshot)
	}
	if ctx.calls != 20 {
		t.Fatalf("context Err calls = %d, want 20", ctx.calls)
	}
	if tracker.operationIndex >= len(operations) {
		t.Fatalf("replay consumed all %d operations after cancellation at operation %d", len(operations), ctx.calls)
	}
}

func TestPathClipStateTrackerCloseReleasesSourceSlicesButPreservesSnapshotRelease(t *testing.T) {
	initial := []PathClipRegion{{Segments: []PathSegment{{Kind: PathClose}}}}
	operations := []ContentOperation{{Name: "q", Offset: 1}, {Name: "Q", Offset: 2}}
	paints := []PathPaint{{Segments: []PathSegment{{Kind: PathMove}}}}
	ledger := &pathClipGeometryLedger{}
	tracker, err := newPathClipStateTrackerWithLedger(operations, paints, 8, initial, ledger)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := tracker.SnapshotAt(0)
	if err != nil {
		t.Fatal(err)
	}
	if tracker.operations == nil || tracker.paints == nil {
		t.Fatal("tracker did not retain source slices before Close")
	}

	tracker.Close()
	if tracker.operations != nil || tracker.paints != nil {
		t.Fatalf("closed tracker retained source slices: operations=%d paints=%d", len(tracker.operations), len(tracker.paints))
	}
	if ledger.used != 1 {
		t.Fatalf("ledger after Close = %d, want only caller-owned snapshot geometry (1)", ledger.used)
	}
	if len(snapshot) != 1 || len(snapshot[0].Segments) != 1 {
		t.Fatalf("Close invalidated caller-owned snapshot: %#v", snapshot)
	}
	tracker.ReleaseSnapshot(snapshot)
	if ledger.used != 0 {
		t.Fatalf("ledger after snapshot release = %d, want 0", ledger.used)
	}
	if tracker.snapshotCharges != nil {
		t.Fatalf("closed tracker retained empty snapshot release map: %d entries", len(tracker.snapshotCharges))
	}
}


func TestPathClipStateAtOffsetReturnsIndependentSnapshot(t *testing.T) {
	initial := []PathClipRegion{{
		Segments: []PathSegment{{Kind: PathMove, Points: [3]geometry.Point{{X: 7, Y: 9}}}},
	}}
	operations := []ContentOperation{{Name: "q", Offset: 10}, {Name: "Q", Offset: 20}}
	paints := []PathPaint{{
		Offset: 5,
		Clip: true,
		Segments: []PathSegment{{Kind: PathLine, Points: [3]geometry.Point{{X: 3, Y: 4}}}},
	}}

	snapshot, err := pathClipStateAtOffset(operations, paints, 15, 8, initial)
	if err != nil {
		t.Fatalf("one-shot clip-state snapshot: %v", err)
	}
	if len(snapshot) != 2 {
		t.Fatalf("snapshot region count = %d, want initial plus painted clip", len(snapshot))
	}
	if snapshot[0].Segments[0].Points[0].X != 7 || snapshot[1].Segments[0].Points[0].X != 3 {
		t.Fatalf("one-shot snapshot geometry = %#v, want independent initial and painted clips", snapshot)
	}
	// The helper closes its private tracker before returning. Its returned
	// snapshot must remain valid and independently owned after that cleanup.
	snapshot[0].Segments[0].Points[0].X = 11
	if initial[0].Segments[0].Points[0].X != 7 {
		t.Fatal("one-shot snapshot aliases the caller's initial clip geometry")
	}
}

func TestPathClipStateTrackerEnforcesIndependentStateStackBudget(t *testing.T) {
	operations := make([]ContentOperation, pathClipTrackerStateStackBudget+1)
	for i := range operations {
		operations[i] = ContentOperation{Name: "q", Offset: i}
	}
	tracker, err := newPathClipStateTracker(operations, nil, pathClipTrackerStateStackBudget+1, nil)
	if err != nil {
		t.Fatalf("create tracker: %v", err)
	}
	defer tracker.Close()

	_, err = tracker.SnapshotAt(len(operations))
	if !IsCode(err, ErrResourceLimit) {
		t.Fatalf("empty-state q stack error = %v, want ErrResourceLimit", err)
	}
	if got := len(tracker.stack); got != pathClipTrackerStateStackBudget {
		t.Fatalf("retained q stack depth = %d, want capped at %d", got, pathClipTrackerStateStackBudget)
	}
}


func TestNormalizeFormPathTraversalLimitsEnforcesHardCeilings(t *testing.T) {
	tests := []struct {
		name        string
		maxDepth    int
		maxObjects  int
		wantDepth   int
		wantObjects int
		wantErr     bool
	}{
		{
			name:        "defaults",
			wantDepth:   defaultFormTraversalDepth,
			wantObjects: defaultFormTraversalObjects,
		},
		{
			name:        "caller limits below ceilings",
			maxDepth:    12,
			maxObjects:  345,
			wantDepth:   12,
			wantObjects: 345,
		},
		{
			name:        "oversized caller limits are clamped",
			maxDepth:    maxFormTraversalDepth + 1,
			maxObjects:  maxFormTraversalObjects + 1,
			wantDepth:   maxFormTraversalDepth,
			wantObjects: maxFormTraversalObjects,
		},
		{
			name:    "negative depth rejected",
			maxDepth: -1,
			wantErr: true,
		},
		{
			name:       "negative object count rejected",
			maxObjects: -1,
			wantErr:    true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			depth, objects, err := normalizeFormTraversalLimits(test.maxDepth, test.maxObjects)
			if test.wantErr {
				if err == nil {
					t.Fatal("normalizeFormTraversalLimits() error = nil, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeFormTraversalLimits() error = %v", err)
			}
			if depth != test.wantDepth || objects != test.wantObjects {
				t.Fatalf("normalized limits = (%d, %d), want (%d, %d)", depth, objects, test.wantDepth, test.wantObjects)
			}
		})
	}
}


func TestBuildPageFormPathDisplayListContextCancelsDuringPageRootDecode(t *testing.T) {
	pagePayload := strings.Repeat("q Q ", 1<<17)
	data := formXObjectPDFForTestWithPageContent(
		pagePayload,
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>",
		[]byte("q Q"),
		nil,
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx := &cancelDuringDecodedPageContentContext{
		Context:   context.Background(),
		budget:    doc.budget,
		threshold: 1 << 16,
	}
	_, err = doc.BuildPageFormPathDisplayListContext(
		ctx, 0, ContentParseOptions{MaxDecodedBytes: 2 << 20},
		0.1, 1000, 8, 16,
	)
	if err != context.Canceled {
		t.Fatalf("Form path display build error = %v, want context.Canceled during page-root decode", err)
	}
	if !ctx.observed {
		t.Fatal("context was not checked while the page decoded-byte lease was held")
	}
	if active := doc.budget.ActiveTasks(); active != 0 {
		t.Fatalf("active document tasks after canceled page-root trace = %d, want 0", active)
	}
}

func TestBuildPageFormTextDisplayListContextCancelsDuringPageRootDecode(t *testing.T) {
	pagePayload := strings.Repeat("q Q ", 1<<17)
	data := formXObjectPDFForTestWithPageContent(
		pagePayload,
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>",
		[]byte("q Q"),
		nil,
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx := &cancelDuringDecodedPageContentContext{
		Context:   context.Background(),
		budget:    doc.budget,
		threshold: 1 << 16,
	}
	_, err = doc.buildPageFormTextDisplayListContext(
		ctx, 0,
		PageTextOptions{Content: ContentParseOptions{MaxDecodedBytes: 2 << 20}},
		font.TrueTypeGlyphExpansionOptions{}, 0, geometry.Identity(), 8, 16,
	)
	if err != context.Canceled {
		t.Fatalf("Form text display build error = %v, want context.Canceled during page-root decode", err)
	}
	if !ctx.observed {
		t.Fatal("context was not checked while the page decoded-byte lease was held")
	}
	if active := doc.budget.ActiveTasks(); active != 0 {
		t.Fatalf("active document tasks after canceled page-root trace = %d, want 0", active)
	}
}

func TestDisplayListFromPathsWithinGeometryBudgetContextCancelsDuringFlatten(t *testing.T) {
	segments := make([]PathSegment, 512)
	for i := range segments {
		if i == 0 { segments[i] = PathSegment{Kind: PathMove, Points: [3]geometry.Point{{X: 0, Y: 0}}} } else {
			segments[i] = PathSegment{Kind: PathLine, Points: [3]geometry.Point{{X: float64(i), Y: 0}}}
		}
	}
	ctx := &cancelAtFormPathErrContext{Context: context.Background(), cancelAt: 18}
	list, used, err := displayListFromPathsWithinGeometryBudgetContext(ctx, []PathPaint{{Segments: segments, Fill: true}}, 0.1, 1024, 1024, nil)
	if !errors.Is(err, context.Canceled) { t.Fatalf("conversion error = %v, want context.Canceled", err) }
	if IsCode(err, ErrInvalidInput) { t.Fatalf("cancellation was misclassified as invalid input: %v", err) }
	if list != nil || used != 0 { t.Fatalf("canceled conversion returned list=%v used=%d", list, used) }
	if ctx.calls != 18 { t.Fatalf("context Err calls = %d, want 18", ctx.calls) }
}

func TestBuildPageFormImageDisplayListCancelsDuringClipPreparation(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q q Q q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx := &cancelOnErrCallContext{Context: context.Background(), cancelAt: 8}
	list, err := doc.BuildPageFormImageDisplayListContext(ctx, 0, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("request error = %v after %d context checks, want context.Canceled", err, ctx.calls)
	}
	if list != nil {
		t.Fatal("canceled Form image clip preparation returned a partial DisplayList")
	}
	if active := doc.budget.ActiveTasks(); active != 0 {
		t.Fatalf("active document tasks after cancellation = %d, want 0", active)
	}
}

func TestBuildPageFormTextDisplayListCancelsDuringClipPreparation(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q q Q q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx := &cancelOnErrCallContext{Context: context.Background(), cancelAt: 8}
	list, err := doc.buildPageFormTextDisplayListContext(ctx, 0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 128, geometry.Identity(), 8, 16)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("request error = %v after %d context checks, want context.Canceled", err, ctx.calls)
	}
	if list != nil {
		t.Fatal("canceled Form text clip preparation returned a partial DisplayList")
	}
	if active := doc.budget.ActiveTasks(); active != 0 {
		t.Fatalf("active document tasks after cancellation = %d, want 0", active)
	}
}

func TestPathClipStateTrackerQSnapshotCancellationReleasesReservation(t *testing.T) {
	initial := []PathClipRegion{{Segments: make([]PathSegment, 512)}}
	operations := []ContentOperation{{Name: "q", Offset: 1}}
	ledger := &pathClipGeometryLedger{}
	ctx := &cancelAtFormPathErrContext{Context: context.Background(), cancelAt: 12}
	tracker, err := newPathClipStateTrackerWithLedgerContext(ctx, operations, nil, 8, initial, ledger)
	if err != nil {
		t.Fatalf("create context-aware tracker: %v", err)
	}

	// Constructor checks consume calls 1-6. SnapshotAt checks calls 7-8;
	// cloning the q-saved copy is canceled at call 12 after its reservation.
	if snapshot, err := tracker.SnapshotAt(2); !errors.Is(err, context.Canceled) {
		t.Fatalf("SnapshotAt error = %v, want context.Canceled during q snapshot clone", err)
	} else if snapshot != nil {
		t.Fatalf("canceled q snapshot returned partial snapshot: %+v", snapshot)
	}
	if ctx.calls != 12 {
		t.Fatalf("context Err calls = %d, want cancellation during saved-state clone at call 12", ctx.calls)
	}
	if len(tracker.stack) != 0 || tracker.retainedSegments != 0 || tracker.retainedDescriptors != 0 {
		t.Fatalf("canceled q snapshot retained partial saved state: stack=%d segments=%d descriptors=%d",
			len(tracker.stack), tracker.retainedSegments, tracker.retainedDescriptors)
	}
	if ledger.used != 512 || ledger.usedDescriptors != 1 {
		t.Fatalf("ledger after canceled q clone = %d segments/%d descriptors, want original active clip 512/1",
			ledger.used, ledger.usedDescriptors)
	}
	tracker.Close()
	if ledger.used != 0 || ledger.usedDescriptors != 0 {
		t.Fatalf("ledger after tracker cleanup = %d/%d, want 0/0", ledger.used, ledger.usedDescriptors)
	}
}
