package syntax

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParseIndirectObjectContextCancelsDuringNestedArrayTraversal(t *testing.T) {
	input := []byte("5 0 obj [" + strings.Repeat("1 ", 1<<14) + "] endobj")
	ctx := &cancelAtErrCheckContext{
		Context:  context.Background(),
		cancelAt: 12,
	}

	object, err := ParseIndirectObjectContext(ctx, input, ParserOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseIndirectObjectContext() error = %v, want context.Canceled", err)
	}
	if !reflect.ValueOf(object).IsZero() {
		t.Fatalf("ParseIndirectObjectContext() returned partial object %#v after cancellation", object)
	}
	if ctx.checks < ctx.cancelAt {
		t.Fatalf("context checks = %d, want cancellation at %d", ctx.checks, ctx.cancelAt)
	}
}

func TestParseIndirectObjectPrefixContextRejectsPreCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	object, err := ParseIndirectObjectPrefixContext(ctx, []byte("5 0 obj null endobj"), ParserOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseIndirectObjectPrefixContext() error = %v, want context.Canceled", err)
	}
	if !reflect.ValueOf(object).IsZero() {
		t.Fatalf("ParseIndirectObjectPrefixContext() returned %#v for pre-canceled context", object)
	}
}

func TestParseIndirectObjectContextChecksCancellationBeforeReturningObject(t *testing.T) {
	input := []byte("5 0 obj null endobj")
	baseline := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: 1 << 30}
	object, err := ParseIndirectObjectContext(baseline, input, ParserOptions{})
	if err != nil {
		t.Fatalf("ParseIndirectObjectContext() baseline error = %v", err)
	}
	if object.ObjectNumber != 5 || object.Generation != 0 {
		t.Fatalf("ParseIndirectObjectContext() baseline identity = %d %d", object.ObjectNumber, object.Generation)
	}

	ctx := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: baseline.checks}
	object, err = ParseIndirectObjectContext(ctx, input, ParserOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseIndirectObjectContext() error = %v, want context.Canceled", err)
	}
	if !reflect.ValueOf(object).IsZero() {
		t.Fatalf("ParseIndirectObjectContext() returned partial object %#v after final cancellation", object)
	}
	if ctx.checks != baseline.checks {
		t.Fatalf("context Err() checks = %d, want final return check %d", ctx.checks, baseline.checks)
	}
}
