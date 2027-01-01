package syntax

import (
	"context"
	"errors"
	"fmt"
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


type cancelAtRetainedTokenDetachContext struct {
	context.Context
	checks   int
	cancelAt int
}

func (c *cancelAtRetainedTokenDetachContext) Err() error {
	c.checks++
	if c.checks >= c.cancelAt {
		return context.Canceled
	}
	return nil
}

func TestParseIndirectObjectContextCancelsDuringValueTokenDetachment(t *testing.T) {
	rawValue := strings.Repeat("0", 64<<10) + "1"
	input := []byte("5 0 obj " + rawValue + " endobj")
	parse := func(ctx context.Context) (IndirectObject, error) {
		return ParseIndirectObjectContext(ctx, input, ParserOptions{})
	}

	baseline := &cancelAtRetainedTokenDetachContext{
		Context:  context.Background(),
		cancelAt: 1 << 30,
	}
	object, err := parse(baseline)
	if err != nil {
		t.Fatalf("baseline parse error = %v", err)
	}
	if object.ValueToken.Kind != TokenNumber || string(object.ValueToken.Raw) != rawValue {
		t.Fatalf("baseline ValueToken = %#v, want original large number spelling", object.ValueToken)
	}
	// The final five checks begin with the first periodic checkpoint inside
	// the chunked ValueToken.Raw copy (after its initial copy check).
	cancelAt := baseline.checks - 4
	if cancelAt <= 0 {
		t.Fatalf("baseline context checks = %d, cannot target token detachment", baseline.checks)
	}

	ctx := &cancelAtRetainedTokenDetachContext{
		Context:  context.Background(),
		cancelAt: cancelAt,
	}
	object, err = parse(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseIndirectObjectContext() error = %v, want context.Canceled", err)
	}
	if !reflect.ValueOf(object).IsZero() {
		t.Fatalf("ParseIndirectObjectContext() returned partial object %#v after detachment cancellation", object)
	}
	if ctx.checks != cancelAt {
		t.Fatalf("context Err() checks = %d, want cancellation during ValueToken.Raw copy at check %d", ctx.checks, cancelAt)
	}
}

func TestParseIndirectObjectContextCancelsDuringStreamTokenMetadataDetachment(t *testing.T) {
	var source strings.Builder
	source.WriteString("5 0 obj\n<< /Length 1")
	for i := 0; i < 64; i++ {
		fmt.Fprintf(&source, " /Entry%02d 1", i)
	}
	source.WriteString(" >>\nstream\nx\nendstream\nendobj")
	input := []byte(source.String())
	parse := func(ctx context.Context) (IndirectObject, error) {
		return ParseIndirectObjectContext(ctx, input, ParserOptions{})
	}

	baseline := &cancelAtRetainedTokenDetachContext{
		Context:  context.Background(),
		cancelAt: 1 << 30,
	}
	object, err := parse(baseline)
	if err != nil {
		t.Fatalf("baseline parse error = %v", err)
	}
	stream, ok := object.Value.(Stream)
	if !ok || len(stream.IntegerTokens) != 65 {
		t.Fatalf("baseline stream metadata = (%T, %d tokens), want Stream with 65 integer tokens", object.Value, len(stream.IntegerTokens))
	}
	// The final seven checks cover the final map entry copy, map completion,
	// the two empty metadata maps, and the final publication check. Cancel at
	// the copy start for the final map entry, after earlier entries were
	// detached, to exercise cancellation during metadata iteration.
	cancelAt := baseline.checks - 5
	if cancelAt <= 0 {
		t.Fatalf("baseline context checks = %d, cannot target stream metadata detachment", baseline.checks)
	}

	ctx := &cancelAtRetainedTokenDetachContext{
		Context:  context.Background(),
		cancelAt: cancelAt,
	}
	object, err = parse(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseIndirectObjectContext() error = %v, want context.Canceled", err)
	}
	if !reflect.ValueOf(object).IsZero() {
		t.Fatalf("ParseIndirectObjectContext() returned partial object %#v after metadata cancellation", object)
	}
	if ctx.checks != cancelAt {
		t.Fatalf("context Err() checks = %d, want cancellation during stream metadata detachment at check %d", ctx.checks, cancelAt)
	}
}
