package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/font"
	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func TestReserveFormXObjectTreeClipDescriptors(t *testing.T) {
	const limit = formXObjectTreeClipDescriptorBudget
	tests := []struct {
		name       string
		used       int
		additional int
		limit      int
		want       int
		wantOK     bool
	}{
		{name: "zero", limit: limit, want: 0, wantOK: true},
		{name: "exact limit", used: limit - 3, additional: 3, limit: limit, want: limit, wantOK: true},
		{name: "one over", used: limit - 3, additional: 4, limit: limit, want: limit - 3},
		{name: "already over", used: limit + 1, limit: limit, want: limit + 1},
		{name: "negative used", used: -1, limit: limit},
		{name: "negative additional", additional: -1, limit: limit},
		{name: "negative limit", limit: -1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := reserveFormXObjectTreeClipDescriptors(test.used, test.additional, test.limit)
			if got != test.want || ok != test.wantOK {
				t.Fatalf("reserveFormXObjectTreeClipDescriptors(%d, %d, %d) = (%d, %t), want (%d, %t)",
					test.used, test.additional, test.limit, got, ok, test.want, test.wantOK)
			}
		})
	}
}

func TestReserveFormXObjectTreeOperationRecords(t *testing.T) {
	const limit = formXObjectTreeOperationRecordBudget
	tests := []struct {
		name       string
		used       int
		additional int
		limit      int
		want       int
		wantOK     bool
	}{
		{name: "zero", limit: limit, want: 0, wantOK: true},
		{name: "exact limit", used: limit - 3, additional: 3, limit: limit, want: limit, wantOK: true},
		{name: "one over", used: limit - 3, additional: 4, limit: limit, want: limit - 3},
		{name: "already over", used: limit + 1, limit: limit, want: limit + 1},
		{name: "negative used", used: -1, limit: limit},
		{name: "negative additional", additional: -1, limit: limit},
		{name: "negative limit", limit: -1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := reserveFormXObjectTreeOperationRecords(test.used, test.additional, test.limit)
			if got != test.want || ok != test.wantOK {
				t.Fatalf("reserveFormXObjectTreeOperationRecords(%d, %d, %d) = (%d, %t), want (%d, %t)",
					test.used, test.additional, test.limit, got, ok, test.want, test.wantOK)
			}
		})
	}
}

func TestFormXObjectTreeParseOperationLimitReservesConversionCapacity(t *testing.T) {
	tests := []struct {
		name      string
		remaining int
		want      int
		wantOK    bool
	}{
		{name: "negative", remaining: -1},
		{name: "zero", remaining: 0},
		{name: "one record cannot hold both slices", remaining: 1},
		{name: "two records", remaining: 2, want: 1, wantOK: true},
		{name: "odd remainder rounds down", remaining: 3, want: 1, wantOK: true},
		{name: "even remainder", remaining: 4, want: 2, wantOK: true},
		{name: "full budget", remaining: formXObjectTreeOperationRecordBudget, want: formXObjectTreeOperationRecordBudget / 2, wantOK: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := formXObjectTreeParseOperationLimit(test.remaining)
			if got != test.want || ok != test.wantOK {
				t.Fatalf("formXObjectTreeParseOperationLimit(%d) = (%d, %t), want (%d, %t)",
					test.remaining, got, ok, test.want, test.wantOK)
			}
		})
	}
}

func TestReserveFormXObjectTreeObjects(t *testing.T) {
	const limit = formXObjectTreeObjectBudget
	tests := []struct {
		name string
		used int
		additional int
		limit int
		want int
		wantOK bool
	}{
		{name: "zero", limit: limit, wantOK: true},
		{name: "exact limit", used: limit - 2, additional: 2, limit: limit, want: limit, wantOK: true},
		{name: "one over", used: limit - 2, additional: 3, limit: limit, want: limit - 2},
		{name: "already over", used: limit + 1, limit: limit, want: limit + 1},
		{name: "negative used", used: -1, limit: limit},
		{name: "negative additional", additional: -1, limit: limit},
		{name: "negative limit", limit: -1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := reserveFormXObjectTreeObjects(test.used, test.additional, test.limit)
			if got != test.want || ok != test.wantOK {
				t.Fatalf("reserveFormXObjectTreeObjects(%d, %d, %d) = (%d, %t), want (%d, %t)",
					test.used, test.additional, test.limit, got, ok, test.want, test.wantOK)
			}
		})
	}
}

func TestFormXObjectTreeParseObjectLimitReservesConversionCapacity(t *testing.T) {
	tests := []struct {
		name string
		remaining int
		want int
		wantOK bool
	}{
		{name: "negative", remaining: -1},
		{name: "zero", remaining: 0},
		{name: "one object cannot hold both graphs", remaining: 1},
		{name: "two objects", remaining: 2, want: 1, wantOK: true},
		{name: "odd remainder rounds down", remaining: 3, want: 1, wantOK: true},
		{name: "even remainder", remaining: 4, want: 2, wantOK: true},
		{name: "full budget", remaining: formXObjectTreeObjectBudget, want: formXObjectTreeObjectBudget / 2, wantOK: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := formXObjectTreeParseObjectLimit(test.remaining)
			if got != test.want || ok != test.wantOK {
				t.Fatalf("formXObjectTreeParseObjectLimit(%d) = (%d, %t), want (%d, %t)",
					test.remaining, got, ok, test.want, test.wantOK)
			}
		})
	}
}

func TestCountFormXObjectContentObjects(t *testing.T) {
	operations := []ContentOperation{{
		Name: "BI",
		InlineImageDictionary: map[string]ContentValue{
			"W": {Kind: ContentNumber},
		},
		Operands: []ContentValue{{
			Kind: ContentArray,
			Array: []ContentValue{
				{Kind: ContentNumber},
				{Kind: ContentDictionary, Dictionary: map[string]ContentValue{
					"Flag": {Kind: ContentBoolean},
				}},
			},
		}},
	}}
	got, ok := countFormXObjectContentObjects(operations)
	if !ok || got != 8 {
		t.Fatalf("countFormXObjectContentObjects() = (%d, %t), want (8, true)", got, ok)
	}
}

func TestAppendFormXObjectTreeInvocationRespectsCapacityLimit(t *testing.T) {
	out := make([]FormXObjectTreeInvocation, 0, 1)
	for i := 0; i < 3; i++ {
		out = appendFormXObjectTreeInvocation(out, FormXObjectTreeInvocation{Offset: i}, 3)
	}
	if len(out) != 3 || cap(out) > 3 {
		t.Fatalf("invocation slice len/cap = %d/%d, want len 3 and cap <= 3", len(out), cap(out))
	}
}

func TestTracePageXObjectTreeHonorsPreCanceledContextBeforeParsingPageContents(t *testing.T) {
	data := contentAPIPDFForTest([]byte("("))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := doc.TracePageXObjectTree(ctx, 0, ContentParseOptions{}, 8, 16); err != context.Canceled {
		t.Fatalf("pre-canceled tree trace error = %v, want context.Canceled before malformed page content is parsed", err)
	}
}

type cancelAfterErrContext struct {
	context.Context
	remaining int
}

func (ctx *cancelAfterErrContext) Err() error {
	if ctx.remaining <= 0 { return context.Canceled }
	ctx.remaining--
	return nil
}

func TestTracePageImageXObjectInvocationsContextHonorsCancellationBetweenOperations(t *testing.T) {
	operations := []ContentOperation{
		{Name: "q"},
		{Name: "Q"},
	}
	ctx := &cancelAfterErrContext{Context: context.Background(), remaining: 1}
	if _, err := tracePageImageXObjectInvocationsContext(ctx, operations, ContentParseOptions{}); err != context.Canceled {
		t.Fatalf("page invocation traversal error = %v, want context.Canceled between operations", err)
	}
}

func TestParsePageContentsContextHonorsPreCanceledContext(t *testing.T) {
	data := contentAPIPDFForTest([]byte("q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := doc.ParsePageContentsContext(ctx, 0, ContentParseOptions{}); err != context.Canceled {
		t.Fatalf("ParsePageContentsContext error = %v, want context.Canceled", err)
	}
}

func TestTracePageImageXObjectInvocationsContextHonorsPreCanceledContext(t *testing.T) {
	data := contentAPIPDFForTest([]byte("/Im1 Do"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := doc.TracePageImageXObjectInvocationsContext(ctx, 0, ContentParseOptions{}); err != context.Canceled {
		t.Fatalf("TracePageImageXObjectInvocationsContext error = %v, want context.Canceled", err)
	}
}

func TestTraceFormInvocationsHonorsCancellationBetweenOperations(t *testing.T) {
	form := &FormXObject{
		BBox: geometry.Rect{Min: geometry.Point{}, Max: geometry.Point{X: 1, Y: 1}},
		Matrix: geometry.Identity(),
		Operations: []ContentOperation{{Name: "q"}},
	}
	ctx := &cancelAfterErrContext{Context: context.Background(), remaining: 1}
	if _, err := form.traceInvocationsWithinBudgetContext(ctx, geometry.Identity(), 8, 8); err != context.Canceled {
		t.Fatalf("Form invocation trace error = %v, want context.Canceled during operation traversal", err)
	}
}

func TestCopyInlineImageDataContextHonorsCancellationDuringLargeCopy(t *testing.T) {
	data := bytes.Repeat([]byte{0x5a}, 2*formInlineImageCopyChunkSize+1)
	ctx := &cancelAfterErrContext{Context: context.Background(), remaining: 2}

	copied, err := copyInlineImageDataContext(ctx, data)
	if err != context.Canceled {
		t.Fatalf("inline image copy error = %v, want context.Canceled during chunked copy", err)
	}
	if copied != nil {
		t.Fatalf("canceled inline image copy returned %d bytes; want no partial result", len(copied))
	}
}

func TestCopyInlineImageDataContextReturnsDetachedCopy(t *testing.T) {
	data := []byte("inline image payload")
	copied, err := copyInlineImageDataContext(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(copied, data) {
		t.Fatalf("copied inline image data = %q, want %q", copied, data)
	}
	if cap(copied) != len(data) {
		t.Fatalf("copied inline image capacity = %d, want exact length %d", cap(copied), len(data))
	}
	copied[0] = 'X'
	if data[0] != 'i' {
		t.Fatal("copied inline image data aliases parser-owned storage")
	}
}

func TestCountContentValueObjectsContextHonorsCancellationDuringNestedTraversal(t *testing.T) {
	value := ContentValue{
		Kind: ContentArray,
		Array: []ContentValue{{Kind: ContentNumber}},
	}
	ctx := &cancelAfterErrContext{Context: context.Background(), remaining: 1}
	if _, _, err := countContentValueObjectsContext(ctx, value); err != context.Canceled {
		t.Fatalf("nested content object count error = %v, want context.Canceled", err)
	}
}

func TestCountFormXObjectContentObjectsContextHonorsCancellationBetweenOperations(t *testing.T) {
	operations := []ContentOperation{{Name: "q"}, {Name: "Q"}}
	ctx := &cancelAfterErrContext{Context: context.Background(), remaining: 1}
	if _, _, err := countFormXObjectContentObjectsContext(ctx, operations); err != context.Canceled {
		t.Fatalf("Form content object count error = %v, want context.Canceled", err)
	}
}

type formTreeTaskObservationContext struct {
	context.Context
	budget *Budget
	threshold int64
	maxActive int
}

func (ctx *formTreeTaskObservationContext) Err() error {
	if ctx.budget.Used("decoded_bytes") >= ctx.threshold {
		if active := ctx.budget.ActiveTasks(); active > ctx.maxActive {
			ctx.maxActive = active
		}
	}
	return ctx.Context.Err()
}

func TestTracePageXObjectTreeAccountsForRecursiveFormTask(t *testing.T) {
	payload := append(bytes.Repeat([]byte(" "), 1<<20), []byte("q Q")...)
	data := formXObjectPDFForTest(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1]",
		payload,
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{
		Limits: Limits{MaxConcurrentTasks: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx := &formTreeTaskObservationContext{
		Context: context.Background(),
		budget: doc.budget,
		threshold: 1 << 19,
	}
	if _, err := doc.TracePageXObjectTree(ctx, 0, ContentParseOptions{MaxDecodedBytes: 2 << 20}, 8, 16); err != nil {
		t.Fatal(err)
	}
	if ctx.maxActive != 1 {
		t.Fatalf("active document tasks during recursive Form decoding = %d, want 1", ctx.maxActive)
	}
	if active := doc.budget.ActiveTasks(); active != 0 {
		t.Fatalf("active document tasks after Form-tree tracing = %d, want 0", active)
	}
}

func TestTracePageXObjectTreeExpandsFormLocalResources(t *testing.T) {
	data := formXObjectPDFForTest(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject << /Inner 6 0 R >> >>",
		[]byte("/Inner Do"),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	got, err := doc.TracePageXObjectTree(context.Background(), 0, ContentParseOptions{}, 8, 16)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("tree invocation count = %d, want 2: %+v", len(got), got)
	}
	if got[0].ResourceName != "Fm1" || got[0].Subtype != "Form" || got[0].Depth != 1 {
		t.Fatalf("root invocation = %+v", got[0])
	}
	if got[1].ResourceName != "Inner" || got[1].Subtype != "Image" || got[1].Depth != 2 {
		t.Fatalf("nested invocation = %+v", got[1])
	}
	if got[1].ClipBBox.Min != (geometry.Point{X: 0, Y: 0}) ||
		got[1].ClipBBox.Max != (geometry.Point{X: 1, Y: 1}) {
		t.Fatalf("nested invocation BBox clip = %+v, want [0 0 1 1]", got[1].ClipBBox)
	}
	if got[1].ClipTransform != geometry.Identity() {
		t.Fatalf("nested invocation BBox transform = %+v, want identity", got[1].ClipTransform)
	}
	if got[0].ClipBBox != (geometry.Rect{}) || got[0].ClipTransform != geometry.Identity() {
		t.Fatalf("page-root invocation should not inherit a Form clip: %+v", got[0])
	}
}

func TestTracePageXObjectTreeEnforcesDepthAndObjectLimits(t *testing.T) {
	data := formXObjectPDFForTest(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject << /Inner 6 0 R >> >>",
		[]byte("/Inner Do"),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	if _, err := doc.TracePageXObjectTree(context.Background(), 0, ContentParseOptions{}, 1, 16); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("depth limit error = %v, want resource limit", err)
	}
	if _, err := doc.TracePageXObjectTree(context.Background(), 0, ContentParseOptions{}, 8, 1); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("object limit error = %v, want resource limit", err)
	}
}

func TestTracePageXObjectTreeRejectsNegativeDecodedBudgetBeforeTracing(t *testing.T) {
	data := formXObjectPDFForTest(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject << /Inner 6 0 R >> >>",
		[]byte("/Inner Do"),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	opts := ContentParseOptions{MaxDecodedBytes: -1}
	if _, err := doc.TracePageXObjectTree(context.Background(), 0, opts, 8, 16); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("negative decoded-byte budget error = %v, want invalid input", err)
	}
}


func TestTracePageXObjectTreePreservesAllAncestorFormClips(t *testing.T) {
	objects := [][]byte{
		[]byte("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n"),
		[]byte("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 20 20] /Resources << /XObject << /Outer 4 0 R >> >> >>\nendobj\n"),
		[]byte("3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 5 0 R >>\nendobj\n"),
	}
	outerPayload := []byte("/Inner Do")
	outer := bytes.NewBuffer(nil)
	fmt.Fprintf(outer, "4 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Matrix [1 0 0 1 2 3] /Resources << /XObject << /Inner 6 0 R >> >> /Length %d >>\nstream\n", len(outerPayload))
	outer.Write(outerPayload)
	outer.WriteString("\nendstream\nendobj\n")
	pagePayload := []byte("/Outer Do")
	page := bytes.NewBuffer(nil)
	fmt.Fprintf(page, "5 0 obj\n<< /Length %d >>\nstream\n", len(pagePayload))
	page.Write(pagePayload)
	page.WriteString("\nendstream\nendobj\n")
	innerPayload := []byte("/Leaf Do /Leaf Do")
	inner := bytes.NewBuffer(nil)
	fmt.Fprintf(inner, "6 0 obj\n<< /Type /XObject /Subtype /Form /BBox [1 1 4 4] /Matrix [2 0 0 2 5 6] /Resources << /XObject << /Leaf 7 0 R >> >> /Length %d >>\nstream\n", len(innerPayload))
	inner.Write(innerPayload)
	inner.WriteString("\nendstream\nendobj\n")
	leaf := []byte("7 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length 3 >>\nstream\n")
	leaf = append(leaf, 1, 2, 3)
	leaf = append(leaf, []byte("\nendstream\nendobj\n")...)
	objects = append(objects, outer.Bytes(), page.Bytes(), inner.Bytes(), leaf)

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
	got, err := doc.TracePageXObjectTree(context.Background(), 0, ContentParseOptions{}, 8, 16)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("tree invocation count = %d, want 4: %+v", len(got), got)
	}
	for i, invocation := range got {
		if cap(invocation.Clips) != len(invocation.Clips) {
			t.Fatalf("invocation %d clip snapshot len/cap = %d/%d, want exact capacity", i, len(invocation.Clips), cap(invocation.Clips))
		}
	}
	innerInvocation := got[1]
	leafInvocation := got[2]
	secondLeafInvocation := got[3]
	if len(innerInvocation.Clips) != 1 || &innerInvocation.Clips[0] == &leafInvocation.Clips[0] {
		t.Fatalf("nested Form and leaf clip snapshots must have independent storage: inner=%+v leaf=%+v", innerInvocation.Clips, leafInvocation.Clips)
	}
	originalLeafAncestorClip := leafInvocation.Clips[0]
	got[1].Clips[0].BBox = geometry.Rect{}
	if leafInvocation.Clips[0] != originalLeafAncestorClip {
		t.Fatalf("mutating parent invocation snapshot changed descendant snapshot: got %+v, want %+v", leafInvocation.Clips[0], originalLeafAncestorClip)
	}
	if secondLeafInvocation.ResourceName != "Leaf" || len(secondLeafInvocation.Clips) != 2 {
		t.Fatalf("second leaf invocation clips = %+v, want both ancestor clips", secondLeafInvocation)
	}
	if &leafInvocation.Clips[0] == &secondLeafInvocation.Clips[0] {
		t.Fatal("sibling invocation clip snapshots share backing storage")
	}
	if leafInvocation.ResourceName != "Leaf" || len(leafInvocation.Clips) != 2 {
		t.Fatalf("leaf invocation clips = %+v, want both ancestor clips", leafInvocation)
	}
	if leafInvocation.Clips[0].BBox != (geometry.Rect{Min: geometry.Point{}, Max: geometry.Point{X: 10, Y: 10}}) {
		t.Fatalf("outer clip = %+v", leafInvocation.Clips[0])
	}
	if leafInvocation.Clips[0].Transform != (geometry.Matrix{A: 1, D: 1, E: 2, F: 3}) {
		t.Fatalf("outer clip transform = %+v", leafInvocation.Clips[0].Transform)
	}
	if leafInvocation.Clips[1].BBox != (geometry.Rect{Min: geometry.Point{X: 1, Y: 1}, Max: geometry.Point{X: 4, Y: 4}}) {
		t.Fatalf("inner clip = %+v", leafInvocation.Clips[1])
	}
	if leafInvocation.Clips[1].Transform != (geometry.Matrix{A: 2, D: 2, E: 7, F: 9}) {
		t.Fatalf("inner clip transform = %+v", leafInvocation.Clips[1].Transform)
	}
	if leafInvocation.ClipBBox != leafInvocation.Clips[1].BBox || leafInvocation.ClipTransform != leafInvocation.Clips[1].Transform {
		t.Fatalf("legacy nearest-clip fields do not match innermost clip: %+v", leafInvocation)
	}
	originalSiblingClip := secondLeafInvocation.Clips[0]
	got[2].Clips[0].BBox = geometry.Rect{}
	if secondLeafInvocation.Clips[0] != originalSiblingClip {
		t.Fatalf("mutating one invocation snapshot changed its sibling: got %+v, want %+v", secondLeafInvocation.Clips[0], originalSiblingClip)
	}
}


func TestFormParsingAndTreeAPIsRejectNilDocument(t *testing.T) {
	var doc *Document
	if _, err := doc.ParsePageFormXObject(0, "Fm1", ContentParseOptions{}); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("ParsePageFormXObject error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.ParsePageFormXObjectContext(context.Background(), 0, "Fm1", ContentParseOptions{}); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("ParsePageFormXObjectContext error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.TracePageXObjectTree(context.Background(), 0, ContentParseOptions{}, 8, 16); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("TracePageXObjectTree error = %v, want ErrInvalidInput", err)
	}
}


func TestParsePageFormXObjectReleasesDecodedBufferLeaseAfterParsing(t *testing.T) {
	payload := []byte("q Q")
	data := formXObjectPDFForTest(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1]",
		payload,
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	form, err := doc.ParsePageFormXObject(0, "Fm1", ContentParseOptions{MaxDecodedBytes: 64})
	if err != nil {
		t.Fatal(err)
	}
	if form.DecodedBytes != len(payload) {
		t.Fatalf("decoded Form bytes = %d, want %d", form.DecodedBytes, len(payload))
	}
	if got := doc.budget.Used("decoded_bytes"); got != 0 {
		t.Fatalf("decoded-byte budget after Form parsing = %d, want 0", got)
	}
}

func TestParsePageFormXObjectClassifiesObjectBudgetExhaustion(t *testing.T) {
	payload := []byte("[1 2] Tj")
	data := formXObjectPDFForTest(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1]",
		payload,
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	_, err = doc.ParsePageFormXObject(0, "Fm1", ContentParseOptions{MaxObjects: 2})
	if !IsCode(err, ErrResourceLimit) {
		t.Fatalf("Form object budget error = %v, want ErrResourceLimit", err)
	}
}


func TestTracePageXObjectTreeEnforcesHardDepthCeiling(t *testing.T) {
	const formCount = maxFormTraversalDepth + 1
	objects := make([][]byte, 0, formCount+4)
	objects = append(objects,
		[]byte("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n"),
		[]byte("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 10 10] /Resources << /XObject << /Fm0 5 0 R >> >> >>\nendobj\n"),
		[]byte("3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>\nendobj\n"),
		[]byte("4 0 obj\n<< /Length 8 >>\nstream\n/Fm0 Do\nendstream\nendobj\n"),
	)
	for i := 0; i < formCount; i++ {
		objectNumber := 5 + i
		payload := []byte("")
		resources := ""
		if i+1 < formCount {
			payload = []byte("/Next Do")
			resources = fmt.Sprintf(" /Resources << /XObject << /Next %d 0 R >> >>", objectNumber+1)
		}
		var object bytes.Buffer
		fmt.Fprintf(&object, "%d 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 1 1]%s /Length %d >>\nstream\n", objectNumber, resources, len(payload))
		object.Write(payload)
		object.WriteString("\nendstream\nendobj\n")
		objects = append(objects, object.Bytes())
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

	_, err = doc.TracePageXObjectTree(context.Background(), 0, ContentParseOptions{}, maxFormTraversalDepth+100, maxFormTraversalObjects+100)
	if !IsCode(err, ErrResourceLimit) {
		t.Fatalf("oversized caller depth should be clamped to %d and reject the deeper tree; error = %v", maxFormTraversalDepth, err)
	}
}


// recursiveFormTaskGateContext takes the recursive traversal slot after the
// page-root trace releases its own slot. This lets the test deterministically
// hold the only slot while TracePageXObjectTree queues its recursive phase.
type recursiveFormTaskGateContext struct {
	context.Context
	budget *Budget
	observedRootTask bool
	release func()
	acquired chan struct{}
}

func (ctx *recursiveFormTaskGateContext) Err() error {
	if ctx.budget.ActiveTasks() > 0 {
		ctx.observedRootTask = true
	} else if ctx.observedRootTask && ctx.release == nil {
		release, err := ctx.budget.AcquireTask(context.Background())
		if err == nil {
			ctx.release = release
			close(ctx.acquired)
		}
	}
	return ctx.Context.Err()
}

func TestTracePageXObjectTreeCancellationWhileWaitingForRecursiveTask(t *testing.T) {
	data := formXObjectPDFForTest(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>",
		[]byte("q Q"),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{
		Limits: Limits{MaxConcurrentTasks: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &recursiveFormTaskGateContext{
		Context: base,
		budget: doc.budget,
		acquired: make(chan struct{}),
	}
	result := make(chan error, 1)
	go func() {
		_, err := doc.TracePageXObjectTree(ctx, 0, ContentParseOptions{}, 8, 16)
		result <- err
	}()

	select {
	case <-ctx.acquired:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("test did not acquire the recursive task gate after page-root tracing")
	}
	defer ctx.release()

	deadline := time.Now().Add(5 * time.Second)
	for {
		doc.budget.taskMu.Lock()
		waiters := doc.budget.taskWaiters
		doc.budget.taskMu.Unlock()
		if waiters == 1 {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			<-result
			t.Fatalf("recursive task waiters = %d, want 1", waiters)
		}
		time.Sleep(time.Millisecond)
	}

	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("TracePageXObjectTree error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("TracePageXObjectTree did not stop after cancellation while queued")
	}
	if active := doc.budget.ActiveTasks(); active != 1 {
		t.Fatalf("active tasks while test gate remains held = %d, want 1", active)
	}
	doc.budget.taskMu.Lock()
	waiters := doc.budget.taskWaiters
	doc.budget.taskMu.Unlock()
	if waiters != 0 {
		t.Fatalf("queued task waiters after cancellation = %d, want 0", waiters)
	}

	ctx.release()
	if active := doc.budget.ActiveTasks(); active != 0 {
		t.Fatalf("active tasks after releasing test gate = %d, want 0", active)
	}
}


// formCategoryBlockingReaderAt blocks only the indirect Form-local /XObject
// category object. Page parsing and the root Form stream remain readable.
type formCategoryBlockingReaderAt struct {
	data []byte
	targetOffset int64
	entered chan struct{}
	release chan struct{}
	once sync.Once
}

func (r *formCategoryBlockingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off == r.targetOffset {
		r.once.Do(func() { close(r.entered) })
		<-r.release
	}
	return bytes.NewReader(r.data).ReadAt(p, off)
}

func formIndirectXObjectCategoryPDFForTest() ([]byte, int64) {
	outerPayload := []byte("/Inner Do")
	pagePayload := []byte("/Outer Do")
	imagePayload := []byte{}
	objects := map[int][]byte{
		1: []byte("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n"),
		2: []byte("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 10 10] /Resources << /XObject << /Outer 4 0 R >> >> >>\nendobj\n"),
		3: []byte("3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 5 0 R >>\nendobj\n"),
		5: nil,
		6: nil,
		9: []byte("9 0 obj\n<< /Inner 6 0 R >>\nendobj\n"),
	}
	outer := bytes.NewBuffer(nil)
	fmt.Fprintf(outer, "4 0 obj\n<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /XObject 9 0 R >> /Length %d >>\nstream\n", len(outerPayload))
	outer.Write(outerPayload)
	outer.WriteString("\nendstream\nendobj\n")
	objects[4] = outer.Bytes()

	page := bytes.NewBuffer(nil)
	fmt.Fprintf(page, "5 0 obj\n<< /Length %d >>\nstream\n", len(pagePayload))
	page.Write(pagePayload)
	page.WriteString("\nendstream\nendobj\n")
	objects[5] = page.Bytes()

	image := bytes.NewBuffer(nil)
	fmt.Fprintf(image, "6 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n", len(imagePayload))
	image.Write(imagePayload)
	image.WriteString("\nendstream\nendobj\n")
	objects[6] = image.Bytes()

	var data bytes.Buffer
	data.WriteString("%PDF-1.7\n")
	offsets := make([]int, 10)
	for i := 1; i <= 9; i++ {
		if object, ok := objects[i]; ok {
			offsets[i] = data.Len()
			data.Write(object)
		}
	}
	xrefOffset := data.Len()
	data.WriteString("xref\n0 10\n0000000000 65535 f \n")
	for i := 1; i <= 9; i++ {
		if offsets[i] == 0 {
			data.WriteString("0000000000 00000 f \n")
		} else {
			fmt.Fprintf(&data, "%010d 00000 n \n", offsets[i])
		}
	}
	fmt.Fprintf(&data, "trailer\n<< /Size 10 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefOffset)
	return data.Bytes(), int64(offsets[9])
}

func TestFormTraversalBuildersPropagateCancellationWhileResolvingIndirectLocalResources(t *testing.T) {
	builders := []struct {
		name string
		build func(context.Context, *Document) error
	}{
		{
			name: "page XObject tree",
			build: func(ctx context.Context, doc *Document) error {
				_, err := doc.TracePageXObjectTree(ctx, 0, ContentParseOptions{}, 8, 16)
				return err
			},
		},
		{
			name: "recursive Form images",
			build: func(ctx context.Context, doc *Document) error {
				_, err := doc.BuildPageFormImageDisplayListContext(ctx, 0, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16)
				return err
			},
		},
		{
			name: "recursive Form paths",
			build: func(ctx context.Context, doc *Document) error {
				_, err := doc.BuildPageFormPathDisplayListContext(ctx, 0, ContentParseOptions{}, 0.25, 1000, 8, 16)
				return err
			},
		},
		{
			name: "recursive Form text",
			build: func(ctx context.Context, doc *Document) error {
				_, err := doc.buildPageFormTextDisplayListContext(ctx, 0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 1000, geometry.Identity(), 8, 16)
				return err
			},
		},
	}

	for _, builder := range builders {
		t.Run(builder.name, func(t *testing.T) {
			data, categoryOffset := formIndirectXObjectCategoryPDFForTest()
			reader := &formCategoryBlockingReaderAt{
				data: data,
				targetOffset: categoryOffset,
				entered: make(chan struct{}),
				release: make(chan struct{}),
			}
			var releaseOnce sync.Once
			releaseReader := func() { releaseOnce.Do(func() { close(reader.release) }) }

			doc, err := OpenPDF(reader, int64(len(data)), OpenOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer doc.Close()
			defer releaseReader()

			categoryRef := syntax.Reference{ObjectNumber: 9}
			producerDone := make(chan error, 1)
			go func() {
				_, err := doc.pdfState.objects.ResolveContext(context.Background(), categoryRef)
				producerDone <- err
			}()
			select {
			case <-reader.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("indirect Form-local XObject category producer did not enter ReaderAt")
			}

			base, cancel := context.WithCancel(context.Background())
			ctx := &observedPDFResolveContext{Context: base, waiting: make(chan struct{})}
			waiterDone := make(chan error, 1)
			go func() { waiterDone <- builder.build(ctx, doc) }()
			select {
			case <-ctx.waiting:
			case <-time.After(5 * time.Second):
				cancel()
				t.Fatal("Form traversal did not join the in-flight indirect category resolution")
			}
			cancel()
			select {
			case err := <-waiterDone:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("Form traversal error = %v, want context.Canceled", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Form traversal remained blocked after caller cancellation")
			}
			if active := doc.budget.ActiveTasks(); active != 0 {
				t.Fatalf("active document tasks after canceled Form traversal = %d, want 0", active)
			}
			if used := doc.budget.Used("decoded_bytes"); used != 0 {
				t.Fatalf("decoded-byte budget after canceled Form traversal = %d, want 0", used)
			}

			releaseReader()
			select {
			case err := <-producerDone:
				if err != nil {
					t.Fatalf("background category producer ResolveContext(): %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("background category producer did not finish after ReaderAt release")
			}
		})
	}
}
