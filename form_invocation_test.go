package pdf

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func formNumber(value float64) ContentValue {
	return ContentValue{Kind: ContentNumber, Number: value}
}

func formName(value string) ContentValue {
	return ContentValue{Kind: ContentName, Bytes: []byte(value)}
}

func TestFormXObjectTraceInvocationsComposesMatricesAndRestoresState(t *testing.T) {
	form := &FormXObject{
		BBox: geometry.Rect{Min: geometry.Point{X: 0, Y: 0}, Max: geometry.Point{X: 10, Y: 20}},
		Matrix: geometry.Matrix{A: 2, D: 3, E: 5, F: 7},
		Operations: []ContentOperation{
			{Name: "Do", Offset: 1, Operands: []ContentValue{formName("First")}},
			{Name: "q", Offset: 10},
			{Name: "cm", Offset: 12, Operands: []ContentValue{
				formNumber(1), formNumber(0), formNumber(0), formNumber(1), formNumber(11), formNumber(13),
			}},
			{Name: "Do", Offset: 40, Operands: []ContentValue{formName("Nested")}},
			{Name: "Q", Offset: 50},
			{Name: "Do", Offset: 60, Operands: []ContentValue{formName("Last")}},
		},
	}
	caller := geometry.Matrix{A: 1, D: 1, E: 100, F: 200}
	got, err := form.TraceInvocations(caller, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("invocation count = %d, want 3", len(got))
	}
	if got[0].ResourceName != "First" || got[0].Offset != 1 || got[0].CTM != (geometry.Matrix{A: 2, D: 3, E: 105, F: 207}) {
		t.Fatalf("first invocation = %+v", got[0])
	}
	wantBBox := geometry.Rect{Min: geometry.Point{X: 0, Y: 0}, Max: geometry.Point{X: 10, Y: 20}}
	wantClipTransform := geometry.Matrix{A: 2, D: 3, E: 105, F: 207}
	if got[0].ClipBBox != wantBBox || got[0].ClipTransform != wantClipTransform {
		t.Fatalf("first invocation clip = bbox %+v transform %+v, want bbox %+v transform %+v", got[0].ClipBBox, got[0].ClipTransform, wantBBox, wantClipTransform)
	}
	// The Form invocation clip is fixed at entry; a local cm changes the
	// child CTM but must not move the enclosing Form's BBox clip.
	if got[1].ClipTransform != wantClipTransform || got[2].ClipTransform != wantClipTransform {
		t.Fatalf("Form clip transform changed with local graphics state: %+v %+v", got[1].ClipTransform, got[2].ClipTransform)
	}
	if got[1].ResourceName != "Nested" || got[1].Offset != 40 || got[1].CTM != (geometry.Matrix{A: 2, D: 3, E: 127, F: 246}) {
		t.Fatalf("nested invocation = %+v", got[1])
	}
	if got[2].ResourceName != "Last" || got[2].Offset != 60 || got[2].CTM != got[0].CTM {
		t.Fatalf("restored invocation = %+v, want CTM %+v", got[2], got[0].CTM)
	}
}

func TestFormXObjectTraceInvocationsRejectsMalformedStateAndLimits(t *testing.T) {
	tests := []struct {
		name string
		form *FormXObject
		limit int
		wantCode ErrorCode
	}{
		{name: "negative limit", form: &FormXObject{Matrix: geometry.Identity()}, limit: -1, wantCode: ErrInvalidInput},
		{name: "stack overflow", form: &FormXObject{Matrix: geometry.Identity(), Operations: []ContentOperation{{Name: "q"}, {Name: "q"}}}, limit: 1, wantCode: ErrResourceLimit},
		{name: "stack underflow", form: &FormXObject{Matrix: geometry.Identity(), Operations: []ContentOperation{{Name: "Q"}}}, limit: 1, wantCode: ErrMalformedPDF},
		{name: "unbalanced save", form: &FormXObject{Matrix: geometry.Identity(), Operations: []ContentOperation{{Name: "q"}}}, limit: 1, wantCode: ErrMalformedPDF},
		{name: "bad Do operand", form: &FormXObject{Matrix: geometry.Identity(), Operations: []ContentOperation{{Name: "Do", Operands: []ContentValue{formNumber(1)}}}}, limit: 1, wantCode: ErrMalformedPDF},
		{name: "bad cm operand", form: &FormXObject{Matrix: geometry.Identity(), Operations: []ContentOperation{{Name: "cm", Operands: []ContentValue{formNumber(1)}}}}, limit: 1, wantCode: ErrMalformedPDF},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.form.TraceInvocations(geometry.Identity(), tt.limit)
			if !IsCode(err, tt.wantCode) {
				t.Fatalf("TraceInvocations error = %v, want %s", err, tt.wantCode)
			}
		})
	}
}

func TestFormXObjectTraceInvocationsRejectsNonFiniteMatrices(t *testing.T) {
	form := &FormXObject{Matrix: geometry.Matrix{A: 2, D: 2}}
	if _, err := form.TraceInvocations(geometry.Matrix{A: 1e308, D: 1e308}, 1); !IsCode(err, ErrMalformedPDF) {
		t.Fatalf("overflowing matrix composition error = %v, want malformed PDF", err)
	}
}

func TestFormXObjectTraceInvocationsRejectsInvalidBBox(t *testing.T) {
	form := &FormXObject{
		BBox: geometry.Rect{Min: geometry.Point{X: 2, Y: 0}, Max: geometry.Point{X: 1, Y: 1}},
		Matrix: geometry.Identity(),
	}
	if _, err := form.TraceInvocations(geometry.Identity(), 1); !IsCode(err, ErrMalformedPDF) {
		t.Fatalf("invalid BBox error = %v, want malformed PDF", err)
	}
}

func TestFiniteFormMatrixRejectsBothInfinitySignsAndNaN(t *testing.T) {
	for _, value := range []float64{math.Inf(1), math.Inf(-1)} {
		if finiteFormMatrix(geometry.Matrix{A:value}) {
			t.Fatalf("finiteFormMatrix accepted %v", value)
		}
	}
	if finiteFormMatrix(geometry.Matrix{F: math.NaN()}) {
		t.Fatal("finiteFormMatrix accepted NaN")
	}
}

func TestFormXObjectTraceInvocationsEnforcesRecordBudget(t *testing.T) {
	form := &FormXObject{
		Matrix: geometry.Identity(),
		Operations: []ContentOperation{
			{Name: "Do", Offset: 1, Operands: []ContentValue{formName("First")}},
			{Name: "Do", Offset: 2, Operands: []ContentValue{formName("Second")}},
			{Name: "Do", Offset: 3, Operands: []ContentValue{formName("Third")}},
		},
	}
	got, err := form.traceInvocationsWithinBudget(geometry.Identity(), 8, 3)
	if err != nil || len(got) != 3 || cap(got) != 3 {
		t.Fatalf("exact invocation budget = len %d cap %d err %v, want len/cap 3", len(got), cap(got), err)
	}
	if _, err := form.traceInvocationsWithinBudget(geometry.Identity(), 8, 2); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("one-over invocation budget error = %v, want ErrResourceLimit", err)
	}
	if _, err := form.traceInvocationsWithinBudget(geometry.Identity(), 8, 0); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("zero invocation budget error = %v, want ErrResourceLimit", err)
	}
	empty := &FormXObject{Matrix: geometry.Identity()}
	if got, err := empty.traceInvocationsWithinBudget(geometry.Identity(), 8, 0); err != nil || len(got) != 0 || cap(got) != 0 {
		t.Fatalf("empty zero-budget trace = len %d cap %d err %v, want empty success", len(got), cap(got), err)
	}
	if _, err := form.traceInvocationsWithinBudget(geometry.Identity(), 8, -1); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("negative invocation budget error = %v, want ErrInvalidInput", err)
	}
}

type cancelOnErrCallFormContext struct {
	context.Context
	calls    int
	cancelAt int
}

func (ctx *cancelOnErrCallFormContext) Err() error {
	ctx.calls++
	if ctx.calls >= ctx.cancelAt {
		return context.Canceled
	}
	return nil
}

func TestFormXObjectTraceInvocationsChecksCancellationAfterResourceNameCopy(t *testing.T) {
	name := []byte("LargeEnoughToExerciseDetachment")
	form := &FormXObject{
		Matrix: geometry.Identity(),
		Operations: []ContentOperation{{
			Name: "Do",
			Operands: []ContentValue{{Kind: ContentName, Bytes: name}},
		}},
	}
	ctx := &cancelOnErrCallFormContext{
		Context: context.Background(),
		cancelAt: 4,
	}
	got, err := form.traceInvocationsWithinBudgetContext(ctx, geometry.Identity(), 8, 1)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("TraceInvocations error = %v, want context.Canceled", err)
	}
	if got != nil {
		t.Fatalf("canceled TraceInvocations returned partial records: %+v", got)
	}
	if ctx.calls != 4 {
		t.Fatalf("context Err calls = %d, want 4 (immediately after name detachment)", ctx.calls)
	}
}

func TestFormXObjectTraceInvocationsChecksCancellationAfterRecordGrowthCopy(t *testing.T) {
	form := &FormXObject{
		Matrix: geometry.Identity(),
		Operations: []ContentOperation{
			{Name: "Do", Operands: []ContentValue{{Kind: ContentName, Bytes: []byte("First")}}},
			{Name: "Do", Operands: []ContentValue{{Kind: ContentName, Bytes: []byte("Second")}}},
		},
	}
	ctx := &cancelOnErrCallFormContext{
		Context:  context.Background(),
		cancelAt: 11,
	}
	got, err := form.traceInvocationsWithinBudgetContext(ctx, geometry.Identity(), 8, 2)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("TraceInvocations error = %v, want context.Canceled after record growth copy", err)
	}
	if got != nil {
		t.Fatalf("canceled TraceInvocations returned partial records: %+v", got)
	}
	if ctx.calls != 11 {
		t.Fatalf("context Err calls = %d, want 11 (immediately after invocation-record growth copy)", ctx.calls)
	}
}

func TestFormXObjectTraceInvocationsChecksCancellationAfterFinalOperation(t *testing.T) {
	ctx := &cancelOnErrCallFormContext{
		Context: context.Background(),
		cancelAt: 2,
	}
	form := &FormXObject{Matrix: geometry.Identity()}
	got, err := form.traceInvocationsWithinBudgetContext(ctx, geometry.Identity(), 8, 1)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("TraceInvocations error = %v, want context.Canceled", err)
	}
	if got != nil {
		t.Fatalf("canceled empty trace returned records: %+v", got)
	}
	if ctx.calls != 2 {
		t.Fatalf("context Err calls = %d, want 2 (final completion check)", ctx.calls)
	}
}

func TestFormXObjectTraceInvocationsDetachesResourceName(t *testing.T) {
	name := []byte("DetachedName")
	form := &FormXObject{
		Matrix: geometry.Identity(),
		Operations: []ContentOperation{{
			Name: "Do",
			Operands: []ContentValue{{Kind: ContentName, Bytes: name}},
		}},
	}
	got, err := form.TraceInvocations(geometry.Identity(), 8)
	if err != nil {
		t.Fatal(err)
	}
	name[0] = 'X'
	if len(got) != 1 || got[0].ResourceName != "DetachedName" {
		t.Fatalf("resource name after mutating source bytes = %+v, want detached DetachedName", got)
	}
}
