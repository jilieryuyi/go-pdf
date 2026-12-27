package content

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func TestParseContentOperations(t *testing.T) {
	operations, err := Parse([]byte("q 1 0 0 1 12 34 cm /F1 12 Tf (hello) Tj Q"), Options{})
	if err != nil { t.Fatal(err) }
	if len(operations) != 5 { t.Fatalf("got %d operations, want 5", len(operations)) }
	if operations[0].Name != "q" || len(operations[0].Operands) != 0 { t.Fatalf("first operation = %#v", operations[0]) }
	if operations[1].Name != "cm" || len(operations[1].Operands) != 6 { t.Fatalf("cm operation = %#v", operations[1]) }
	if operations[2].Name != "Tf" || len(operations[2].Operands) != 2 { t.Fatalf("Tf operation = %#v", operations[2]) }
	if operations[3].Name != "Tj" || len(operations[3].Operands) != 1 { t.Fatalf("Tj operation = %#v", operations[3]) }
	if value, ok := operations[3].Operands[0].(syntax.String); !ok || string(value) != "hello" { t.Fatalf("Tj operand = %#v", operations[3].Operands[0]) }
	if operations[4].Name != "Q" { t.Fatalf("last operation = %#v", operations[4]) }
}

func TestParseNestedContentOperands(t *testing.T) {
	operations, err := Parse([]byte("/Tag << /MCID 7 /ActualText (sample) /Flags [true false null] >> BDC EMC"), Options{})
	if err != nil { t.Fatal(err) }
	if len(operations) != 2 || operations[0].Name != "BDC" { t.Fatalf("operations = %#v", operations) }
	dict, ok := operations[0].Operands[1].(syntax.Dictionary)
	if !ok { t.Fatalf("BDC property operand = %T", operations[0].Operands[1]) }
	if _, ok := dict["Flags"].(syntax.Array); !ok { t.Fatalf("Flags = %T", dict["Flags"]) }
}

func TestParseRejectsDanglingOperandsAndInlineImages(t *testing.T) {
	if _, err := Parse([]byte("1 2 3"), Options{}); err == nil { t.Fatal("expected dangling operands error") }
	if _, err := Parse([]byte("BI /W 1 /H 1 ID x EI"), Options{}); err == nil { t.Fatal("expected inline image rejection") }
}

func TestParseEnforcesOperationAndNestingBudgets(t *testing.T) {
	if _, err := Parse([]byte("q Q"), Options{MaxOperations: 1}); err == nil { t.Fatal("expected operation budget error") }
	if _, err := Parse([]byte("[[[1]]] Tj"), Options{MaxDepth: 1}); err == nil { t.Fatal("expected nesting budget error") }
}

func TestParseEnforcesTotalObjectBudget(t *testing.T) {
	if _, err := Parse([]byte("[1 2 3] Tj"), Options{MaxObjects: 3}); err == nil {
		t.Fatal("expected total content object budget error")
	}
}
