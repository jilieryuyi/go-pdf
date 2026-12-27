package pdf

import (
	"errors"
	"testing"
)

func TestIsCode(t *testing.T) {
	err := wrapError(ErrIO, "test", "operation", errors.New("boom"))
	if !IsCode(err, ErrIO) { t.Fatalf("expected ErrIO, got %v", err) }
	if IsCode(err, ErrMalformedPDF) { t.Fatal("unexpected error code match") }
}

func TestBudgetLimit(t *testing.T) {
	b := NewBudget(Limits{MaxCachedBytes: 10})
	if err := b.Reserve("cache_bytes", 8); err != nil { t.Fatal(err) }
	if err := b.Reserve("cache_bytes", 3); !IsCode(err, ErrResourceLimit) { t.Fatalf("expected resource limit, got %v", err) }
	b.Release("cache_bytes", 4)
	if err := b.Reserve("cache_bytes", 3); err != nil { t.Fatal(err) }
}
