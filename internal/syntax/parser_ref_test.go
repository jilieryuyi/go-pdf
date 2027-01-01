package syntax

import "testing"

func TestParseRejectsReservedObjectZero(t *testing.T) {
	if _, err := ParseObject([]byte("0 0 R"), ParserOptions{}); err == nil {
		t.Fatal("expected object zero reference to be rejected")
	}
}
