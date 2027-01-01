package pdf

import (
	"errors"
	"strings"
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


func TestIsCodeFindsNestedSpecificCause(t *testing.T) {
	cause := &Error{
		Code: ErrResourceLimit, Stage: "budget", Op: "reserve",
		Offset: -1, Object: -1, Page: -1,
		Err: errors.New("read_bytes budget exceeded"),
	}
	wrapped := wrapError(ErrMalformedPDF, "catalog", "read object", cause)
	if !IsCode(wrapped, ErrMalformedPDF) {
		t.Fatalf("outer error code was not found: %v", wrapped)
	}
	if !IsCode(wrapped, ErrResourceLimit) {
		t.Fatalf("nested resource-limit cause was not found: %v", wrapped)
	}
	if IsCode(wrapped, ErrIO) {
		t.Fatalf("unexpected error code match: %v", wrapped)
	}
}

func TestIsCodeFindsCauseInJoinedErrors(t *testing.T) {
	joined := errors.Join(
		wrapError(ErrIO, "read", "source", errors.New("read failed")),
		wrapError(ErrResourceLimit, "budget", "reserve", errors.New("limit exceeded")),
	)
	if !IsCode(joined, ErrIO) || !IsCode(joined, ErrResourceLimit) {
		t.Fatalf("expected both joined error codes to be discoverable: %v", joined)
	}
}


func TestErrorCodeSupportsErrorsIs(t *testing.T) {
	cause := wrapError(ErrResourceLimit, "budget", "reserve", errors.New("limit exceeded"))
	wrapped := wrapError(ErrMalformedPDF, "parser", "read object", cause)
	if !errors.Is(cause, ErrResourceLimit) {
		t.Fatalf("errors.Is did not match direct PDF error code: %v", cause)
	}
	if !errors.Is(wrapped, ErrMalformedPDF) {
		t.Fatalf("errors.Is did not match outer PDF error code: %v", wrapped)
	}
	if !errors.Is(wrapped, ErrResourceLimit) {
		t.Fatalf("errors.Is did not find nested PDF error code: %v", wrapped)
	}
	if errors.Is(wrapped, ErrIO) {
		t.Fatalf("errors.Is unexpectedly matched unrelated code: %v", wrapped)
	}
}

func TestErrorStringIncludesOperation(t *testing.T) {
	err := wrapError(ErrResourceLimit, "display", "BuildPageFormImageDisplayList", errors.New("budget exceeded"))
	if !strings.Contains(err.Error(), "BuildPageFormImageDisplayList") {
		t.Fatalf("error = %q, want operation in message", err)
	}
}
