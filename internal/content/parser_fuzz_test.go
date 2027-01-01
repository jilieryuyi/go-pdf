package content

import "testing"

// FuzzParseContentStream exercises the complete content lexer/parser state
// machine with bounded, attacker-controlled input. It intentionally mixes
// ordinary operands, nested containers, operators, and inline-image framing
// rather than relying only on well-formed inline-image payloads.
func FuzzParseContentStream(f *testing.F) {
	for _, seed := range [][]byte{
		[]byte("q 1 0 0 1 12 34 cm /F1 12 Tf (hello) Tj Q"),
		[]byte("/Tag << /MCID 7 /ActualText (sample) /Flags [true false null] >> BDC EMC"),
		[]byte("BI /W 2 /H 1 /BPC 8 /CS /RGB ID\r\n\x00\xffEI x\x80\r\nEI Q"),
		[]byte("BI /W 0 ID\nEI BI /W 0 ID\nEI q"),
		[]byte("[[[[[1]]]]] Tj"),
		[]byte("<< /A [1 2 3] /B << /C (nested) >> >> DP"),
		[]byte("BI /W 1 IDx"),
		{},
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input []byte) {
		if len(input) > 16<<10 {
			t.Skip()
		}
		original := append([]byte(nil), input...)
		const (
			maxOperations = 32
			maxOperands = 128
			maxObjects = 512
			maxInlineImageBytes = 4096
		)
		operations, err := Parse(input, Options{
			MaxTokenBytes: 1024,
			MaxInlineImageBytes: maxInlineImageBytes,
			MaxDepth: 16,
			MaxOperands: maxOperands,
			MaxOperations: maxOperations,
			MaxObjects: maxObjects,
		})
		if string(input) != string(original) {
			t.Fatal("content parsing mutated caller-owned input")
		}
		if err != nil {
			return
		}
		if len(operations) > maxOperations {
			t.Fatalf("operation count %d exceeds limit %d", len(operations), maxOperations)
		}
		for i, operation := range operations {
			if len(operation.Operands) > maxOperands {
				t.Fatalf("operation %d has %d operands, limit %d", i, len(operation.Operands), maxOperands)
			}
			if len(operation.InlineImageData) > maxInlineImageBytes {
				t.Fatalf("operation %d retains %d inline-image bytes, limit %d", i, len(operation.InlineImageData), maxInlineImageBytes)
			}
			if len(operation.InlineImageDictionary) > maxOperands {
				t.Fatalf("operation %d has %d inline-image entries, limit %d", i, len(operation.InlineImageDictionary), maxOperands)
			}
		}
	})
}
