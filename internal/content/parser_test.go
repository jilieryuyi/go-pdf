func TestParseContextCancelsDuringNestedContentObjectAndCanBeRetried(t *testing.T) {
	input := []byte("[[1 2] 3] Tj")
	ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 12}
	if operations, err := ParseContext(ctx, input, Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseContext() = (%#v, %v), want nil operations and context.Canceled", operations, err)
	} else if operations != nil {
		t.Fatalf("canceled ParseContext() returned partial operations: %#v", operations)
	}
	if ctx.checks != ctx.cancelAfter {
		t.Fatalf("context checks = %d, want cancellation during nested operand parsing at check %d", ctx.checks, ctx.cancelAfter)
	}

	operations, err := ParseContext(context.Background(), input, Options{})
	if err != nil {
		t.Fatalf("ParseContext() retry failed: %v", err)
	}
	if len(operations) != 1 || operations[0].Name != "Tj" || len(operations[0].Operands) != 1 {
		t.Fatalf("retry operations = %#v, want one Tj operation with one nested array operand", operations)
	}
	outer, ok := operations[0].Operands[0].(syntax.Array)
	if !ok || len(outer) != 2 {
		t.Fatalf("retry outer array = %#v, want two elements", operations[0].Operands[0])
	}
	inner, ok := outer[0].(syntax.Array)
	if !ok || len(inner) != 2 {
		t.Fatalf("retry inner array = %#v, want two elements", outer[0])
	}
}

func TestParseContextCancelsDuringNestedContentDictionaryAndCanBeRetried(t *testing.T) {
	input := []byte("<< /A [1 2] /B 3 >> DP")
	ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 12}
	if operations, err := ParseContext(ctx, input, Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseContext() = (%#v, %v), want nil operations and context.Canceled", operations, err)
	} else if operations != nil {
		t.Fatalf("canceled ParseContext() returned partial operations: %#v", operations)
	}
	if ctx.checks != ctx.cancelAfter {
		t.Fatalf("context checks = %d, want cancellation while reading a nested dictionary key at check %d", ctx.checks, ctx.cancelAfter)
	}

	operations, err := ParseContext(context.Background(), input, Options{})
	if err != nil {
		t.Fatalf("ParseContext() retry failed: %v", err)
	}
	if len(operations) != 1 || operations[0].Name != "DP" || len(operations[0].Operands) != 1 {
		t.Fatalf("retry operations = %#v, want one DP operation with one dictionary operand", operations)
	}
	dictionary, ok := operations[0].Operands[0].(syntax.Dictionary)
	if !ok || len(dictionary) != 2 {
		t.Fatalf("retry dictionary = %#v, want two entries", operations[0].Operands[0])
	}
	nested, ok := dictionary["A"].(syntax.Array)
	if !ok || len(nested) != 2 {
		t.Fatalf("retry nested array = %#v, want two elements", dictionary["A"])
	}
	if value, ok := dictionary["B"].(syntax.Number); !ok || value != 3 {
		t.Fatalf("retry dictionary value B = %#v, want 3", dictionary["B"])
	}
}
