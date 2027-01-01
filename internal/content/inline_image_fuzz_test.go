package content

import "testing"

func FuzzParseInlineImagePayload(f *testing.F) {
	f.Add([]byte{0x00, 0xff, 0x7f})
	f.Add([]byte("binary EI? bytes"))
	f.Add([]byte("false EI followed by whitespace"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, payload []byte) {
		if len(payload) > 8192 {
			t.Skip()
		}
		input := append([]byte("BI /W 1 /H 1 ID\n"), payload...)
		input = append(input, []byte("\nEI Q")...)
		before := append([]byte(nil), input...)
		operations, err := Parse(input, Options{
			MaxTokenBytes: 1024, MaxInlineImageBytes: 4096,
			MaxDepth: 16, MaxOperands: 128, MaxOperations: 32, MaxObjects: 512,
		})
		if string(input) != string(before) {
			t.Fatal("inline image parsing mutated caller-owned content bytes")
		}
		if err != nil {
			return
		}
		if len(operations) > 32 {
			t.Fatalf("operation count %d exceeds configured limit", len(operations))
		}
		for _, operation := range operations {
			if operation.Name == "BI" && len(operation.InlineImageData) > 4096 {
				t.Fatalf("inline image payload %d exceeds configured limit", len(operation.InlineImageData))
			}
		}
	})
}
