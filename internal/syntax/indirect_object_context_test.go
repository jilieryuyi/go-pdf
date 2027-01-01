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

func TestParseIndirectObjectContextCancellationOverridesStreamLengthResolverError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	input := []byte("5 0 obj\n<< /Length 7 0 R >>\nstream\nabc\nendstream\nendobj")
	resolverErr := errors.New("stream length lookup failed")
	object, err := ParseIndirectObjectPrefixWithLengthResolverContext(ctx, input, ParserOptions{}, func(ref Reference) (Number, error) {
		if ref != (Reference{ObjectNumber: 7, Generation: 0}) {
			t.Fatalf("resolved reference = %#v, want 7 0 R", ref)
		}
		cancel()
		return 0, resolverErr
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("parse error = %v, want context.Canceled", err)
	}
	if errors.Is(err, resolverErr) {
		t.Fatalf("parse error = %v, want cancellation to take precedence over resolver error", err)
	}
	if !reflect.ValueOf(object).IsZero() {
		t.Fatalf("parse returned partial object %#v after cancellation", object)
	}
}
func TestParseIndirectObjectContextChecksCancellationBeforeReturningObject(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
		parse func(context.Context, []byte) (IndirectObject, error)
		check func(*testing.T, IndirectObject)
	}{
		{
			name:  "strict",
			input: []byte("5 0 obj null endobj"),
			parse: func(ctx context.Context, input []byte) (IndirectObject, error) {
				return ParseIndirectObjectContext(ctx, input, ParserOptions{})
			},
			check: func(t *testing.T, object IndirectObject) {
				if _, ok := object.Value.(Null); !ok {
					t.Fatalf("parsed value = %#v, want Null", object.Value)
				}
			},
		},
		{
			name:  "prefix",
			input: []byte("5 0 obj null endobj trailing"),
			parse: func(ctx context.Context, input []byte) (IndirectObject, error) {
				return ParseIndirectObjectPrefixContext(ctx, input, ParserOptions{})
			},
			check: func(t *testing.T, object IndirectObject) {
				if _, ok := object.Value.(Null); !ok {
					t.Fatalf("parsed value = %#v, want Null", object.Value)
				}
			},
		},
		{
			name:  "indirect stream length",
			input: []byte("5 0 obj\n<< /Length 7 0 R >>\nstream\nabc\nendstream\nendobj trailing"),
			parse: func(ctx context.Context, input []byte) (IndirectObject, error) {
				return ParseIndirectObjectPrefixWithLengthResolverContext(ctx, input, ParserOptions{}, func(ref Reference) (Number, error) {
					if ref != (Reference{ObjectNumber: 7, Generation: 0}) {
						return 0, errors.New("unexpected stream length reference")
					}
					return Number(3), nil
				})
			},
			check: func(t *testing.T, object IndirectObject) {
				stream, ok := object.Value.(Stream)
				if !ok {
					t.Fatalf("parsed value = %T, want Stream", object.Value)
				}
				if string(stream.Data) != "abc" {
					t.Fatalf("stream data = %q, want abc", stream.Data)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseline := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: 1 << 30}
			object, err := tt.parse(baseline, tt.input)
			if err != nil {
				t.Fatalf("baseline parse error = %v", err)
			}
			if object.ObjectNumber != 5 || object.Generation != 0 {
				t.Fatalf("baseline identity = %d %d, want 5 0", object.ObjectNumber, object.Generation)
			}
			tt.check(t, object)

			ctx := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: baseline.checks}
			object, err = tt.parse(ctx, tt.input)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("parse error = %v, want context.Canceled", err)
			}
			if !reflect.ValueOf(object).IsZero() {
				t.Fatalf("parse returned partial object %#v after final cancellation", object)
			}
			if ctx.checks != baseline.checks {
				t.Fatalf("context Err() checks = %d, want final return check %d", ctx.checks, baseline.checks)
			}
		})
	}
}

func TestParseIndirectObjectContextCancellationOverridesResolvedStreamLength(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	input := []byte("5 0 obj\n<< /Length 7 0 R >>\nstream\nabc\nendstream\nendobj")
	object, err := ParseIndirectObjectPrefixWithLengthResolverContext(ctx, input, ParserOptions{}, func(ref Reference) (Number, error) {
		if ref != (Reference{ObjectNumber: 7, Generation: 0}) {
			t.Fatalf("resolved reference = %#v, want 7 0 R", ref)
		}
		cancel()
		return Number(3), nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("parse error = %v, want context.Canceled", err)
	}
	if !reflect.ValueOf(object).IsZero() {
		t.Fatalf("parse returned partial object %#v after cancellation", object)
	}
}
