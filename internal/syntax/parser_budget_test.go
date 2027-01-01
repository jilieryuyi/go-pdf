package syntax

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestParseObjectNodeBudget(t *testing.T) {
	if _, err := ParseObject([]byte("[1 2 3]"), ParserOptions{MaxObjects: 3}); err == nil {
		t.Fatal("expected total object-node budget error")
	}
	if _, err := ParseObject([]byte("[1 2]"), ParserOptions{MaxObjects: 3}); err != nil {
		t.Fatalf("unexpected error at exact budget: %v", err)
	}
}

func TestIntegerTokenClassificationObservesCancellation(t *testing.T) {
	raw := bytes.Repeat([]byte{'0'}, 4<<10)
	raw[len(raw)-1] = '1'
	token := Token{Kind: TokenNumber, Number: 1, Raw: raw}

	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 2}
	if integer, err := isIntegerTokenContext(ctx, token); !errors.Is(err, context.Canceled) || integer {
		t.Fatalf("isIntegerTokenContext() = (%t, %v), want (false, context.Canceled)", integer, err)
	}
	if ctx.checks != 2 {
		t.Fatalf("context checks = %d, want cancellation during raw-token scan", ctx.checks)
	}

	integer, err := isIntegerTokenContext(context.Background(), token)
	if err != nil || !integer {
		t.Fatalf("isIntegerTokenContext() after cancellation = (%t, %v), want (true, nil)", integer, err)
	}

	decimal := Token{Kind: TokenNumber, Number: 1, Raw: []byte("1.0")}
	integer, err = isIntegerTokenContext(context.Background(), decimal)
	if err != nil || integer {
		t.Fatalf("decimal integer spelling classification = (%t, %v), want (false, nil)", integer, err)
	}
}
