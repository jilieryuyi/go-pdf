package pdf

import (
	"context"
	"errors"
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

type cancelAfterImageErrCalls struct {
	context.Context
	calls int
	cancelAt int
}

func (ctx *cancelAfterImageErrCalls) Err() error {
	ctx.calls++
	if ctx.calls >= ctx.cancelAt {
		return context.Canceled
	}
	return nil
}

func TestTracePageImageXObjectInvocationsChecksCancellationAfterResourceNameCopy(t *testing.T) {
	name := []byte("ImageResourceName")
	operations := []ContentOperation{{
		Name: "Do",
		Offset: 17,
		Operands: []ContentValue{{Kind: ContentName, Bytes: name}},
	}}
	ctx := &cancelAfterImageErrCalls{Context: context.Background(), cancelAt: 4}
	got, err := tracePageImageXObjectInvocationsContext(ctx, operations, ContentParseOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("trace error = %v, want context.Canceled", err)
	}
	if got != nil {
		t.Fatalf("canceled trace returned partial invocations: %+v", got)
	}
	if ctx.calls != 4 {
		t.Fatalf("context Err calls = %d, want 4 (immediately after name detachment)", ctx.calls)
	}
}

func TestTracePageImageXObjectInvocationsChecksCancellationAfterFinalOperation(t *testing.T) {
	ctx := &cancelAfterImageErrCalls{Context: context.Background(), cancelAt: 2}
	got, err := tracePageImageXObjectInvocationsContext(ctx, nil, ContentParseOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("trace error = %v, want context.Canceled", err)
	}
	if got != nil {
		t.Fatalf("canceled empty trace returned invocations: %+v", got)
	}
	if ctx.calls != 2 {
		t.Fatalf("context Err calls = %d, want 2 (final completion check)", ctx.calls)
	}
}

func TestTracePageImageXObjectInvocationsDetachesResourceName(t *testing.T) {
	name := []byte("DetachedImageName")
	operations := []ContentOperation{{
		Name: "Do",
		Offset: 23,
		Operands: []ContentValue{{Kind: ContentName, Bytes: name}},
	}}
	got, err := tracePageImageXObjectInvocationsContext(context.Background(), operations, ContentParseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	name[0] = 'X'
	if len(got) != 1 || got[0].ResourceName != "DetachedImageName" || got[0].Offset != 23 || got[0].CTM != geometry.Identity() {
		t.Fatalf("invocation after mutating source bytes = %+v, want detached image name and original placement", got)
	}
}


func TestTracePageImageXObjectInvocationsEnforcesRecordBudget(t *testing.T) {
	operations := make([]ContentOperation, pageImageInvocationRecordBudget+1)
	for i := range operations {
		operations[i] = ContentOperation{
			Name: "Do",
			Offset: i,
			Operands: []ContentValue{{Kind: ContentName, Bytes: []byte("Im")}},
		}
	}
	exact, err := tracePageImageXObjectInvocationsContext(context.Background(), operations[:pageImageInvocationRecordBudget], ContentParseOptions{})
	if err != nil || len(exact) != pageImageInvocationRecordBudget || cap(exact) != pageImageInvocationRecordBudget {
		t.Fatalf("exact invocation budget = len %d cap %d err %v, want len/cap %d", len(exact), cap(exact), err, pageImageInvocationRecordBudget)
	}
	over, err := tracePageImageXObjectInvocationsContext(context.Background(), operations, ContentParseOptions{})
	if !IsCode(err, ErrResourceLimit) {
		t.Fatalf("one-over invocation budget error = %v, want ErrResourceLimit", err)
	}
	if over != nil {
		t.Fatalf("one-over invocation budget returned partial records: len %d", len(over))
	}
}


func TestTracePageImageXObjectInvocationsChecksCancellationAfterRecordGrowthCopy(t *testing.T) {
	operations := []ContentOperation{
		{Name: "Do", Offset: 1, Operands: []ContentValue{{Kind: ContentName, Bytes: []byte("First")}}},
		{Name: "Do", Offset: 2, Operands: []ContentValue{{Kind: ContentName, Bytes: []byte("Second")}}},
	}
	ctx := &cancelAfterImageErrCalls{Context: context.Background(), cancelAt: 11}
	got, err := tracePageImageXObjectInvocationsContext(ctx, operations, ContentParseOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("trace error = %v, want context.Canceled after invocation-record growth copy", err)
	}
	if got != nil {
		t.Fatalf("canceled trace returned partial invocations: %+v", got)
	}
	if ctx.calls != 11 {
		t.Fatalf("context Err calls = %d, want 11 (immediately after invocation-record growth copy)", ctx.calls)
	}
}
