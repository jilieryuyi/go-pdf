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
