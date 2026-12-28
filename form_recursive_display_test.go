package pdf

// Regression coverage for recursive Form path expansion and combined display assembly.
import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/font"
)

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
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	list, err := doc.BuildPageFormPathDisplayListContext(context.Background(), 0, ContentParseOptions{}, 0.1, 256, 8, 16)
	if err != nil { t.Fatal(err) }
	if list.Len() != 3 { t.Fatalf("command count = %d, want parent/child/parent paths", list.Len()) }
	for i, command := range list.Commands {
		if command.Kind != display.KindPath || command.Path == nil {
			t.Fatalf("command %d = %+v, want path", i, command)
		}
	}
	first := list.Commands[0].Path.Contours[0].Points[0]
	if first != (geometry.Point{X: 3, Y: 4}) { t.Fatalf("first parent path point = %#v", first) }
	childCommand := list.Commands[1]
	childFirst := childCommand.Path.Contours[0].Points[0]
	if childFirst != (geometry.Point{X: 8, Y: 10}) { t.Fatalf("child path point = %#v, want (8,10)", childFirst) }
	if len(childCommand.Path.ActiveClips) != 2 {
		t.Fatalf("child active clip count = %d, want ancestor and own BBoxes", len(childCommand.Path.ActiveClips))
	}
	last := list.Commands[2].Path.Contours[0].Points[0]
	if last != (geometry.Point{X: 5, Y: 6}) { t.Fatalf("last parent path point = %#v, want (5,6)", last) }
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
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	if _, err := doc.BuildPageFormPathDisplayList(0, ContentParseOptions{}, 0.1, 128, 1, 16); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("depth-limit error = %v, want resource limit", err)
	}
	if _, err := doc.BuildPageFormPathDisplayList(0, ContentParseOptions{}, 0.1, 128, 8, 1); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("object-limit error = %v, want resource limit", err)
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
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	list, err := doc.BuildPageCombinedDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 256)
	if err != nil { t.Fatal(err) }
	if list.Len() != 3 { t.Fatalf("combined command count = %d, want 3 Form path commands", list.Len()) }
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
}


func TestBuildPageFormPathDisplayListForDisplayAttachesPageTransformOnce(t *testing.T) {
	payload := []byte("1 1 m 2 1 l 2 2 l f")
	form := bytes.NewBuffer(nil)
	fmt.Fprintf(form, "4 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Matrix [1 0 0 1 2 3] /Length %d >>\nstream\n", len(payload))
	form.Write(payload)
	form.WriteString("\nendstream\nendobj\n")
	pagePayload := []byte("/Fm1 Do")
	pageContent := bytes.NewBuffer(nil)
	fmt.Fprintf(pageContent, "5 0 obj\n<< /Length %d >>\nstream\n", len(pagePayload))
	pageContent.Write(pagePayload)
	pageContent.WriteString("\nendstream\nendobj\n")
	objects := [][]byte{
		[]byte("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n"),
		[]byte("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 20 20] /Resources << /XObject << /Fm1 4 0 R >> >> >>\nendobj\n"),
		[]byte("3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 5 0 R >>\nendobj\n"),
		form.Bytes(),
		pageContent.Bytes(),
	}
	var data bytes.Buffer
	data.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objects)+1)
	for i, object := range objects {
		offsets[i+1] = data.Len()
		data.Write(object)
	}
	xrefOffset := data.Len()
	fmt.Fprintf(&data, "xref\n0 %d\n", len(offsets))
	data.WriteString("0000000000 65535 f \n")
	for i := 1; i < len(offsets); i++ {
		fmt.Fprintf(&data, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&data, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xrefOffset)
	
	doc, err := OpenPDF(bytes.NewReader(data.Bytes()), int64(data.Len()), OpenOptions{})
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
