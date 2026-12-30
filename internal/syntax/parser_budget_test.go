package syntax

import "testing"

func TestParseObjectNodeBudget(t *testing.T) {
	if _, err := ParseObject([]byte("[1 2 3]"), ParserOptions{MaxObjects: 3}); err == nil {
		t.Fatal("expected total object-node budget error")
	}
	if _, err := ParseObject([]byte("[1 2]"), ParserOptions{MaxObjects: 3}); err != nil {
		t.Fatalf("unexpected error at exact budget: %v", err)
	}
}
