package syntax

import (
	"bytes"
	"fmt"
	"testing"
)

// hybridRevisionFixture builds an incremental PDF whose newest revision is a
// hybrid-reference section. The supplemental stream contains an in-use entry
// for object 7, while the previous revision marks that object free. When
// tableOverridesObject7 is true, the current classic table also contains a
// conflicting free entry for object 7.
func hybridRevisionFixture(tableOverridesObject7 bool) ([]byte, int, int) {
	data := []byte("%PDF-1.7\n")
	objectOffset := len(data)
	data = append(data, []byte("7 0 obj\n(hybrid-visible)\nendobj\n")...)

	oldXRefOffset := len(data)
	oldXRef := []byte("xref\n0 1\n0000000000 65535 f\n7 1\n0000000000 65535 f\ntrailer << /Size 10 >>\n")
	data = append(data, oldXRef...)

	currentXRefOffset := len(data)
	currentTable := "xref\n0 1\n0000000000 65535 f\n"
	if tableOverridesObject7 {
		currentTable += "7 1\n0000000000 00001 f\n"
	}
	placeholderTrailer := fmt.Sprintf("trailer << /Size 10 /Prev %d /XRefStm %010d >>\n", oldXRefOffset, 0)
	supplementOffset := len(data) + len(currentTable) + len(placeholderTrailer)
	currentTable += fmt.Sprintf("trailer << /Size 10 /Prev %d /XRefStm %010d >>\n", oldXRefOffset, supplementOffset)
	data = append(data, []byte(currentTable)...)

	records := make([]byte, 0, 14)
	appendInUse := func(offset int) {
		records = append(records, 1,
			byte(uint32(offset)>>24),
			byte(uint32(offset)>>16),
			byte(uint32(offset)>>8),
			byte(uint32(offset)),
			0, 0,
		)
	}
	// Object 7 is in use in the supplemental stream.
	appendInUse(objectOffset)
	// Object 9 is the XRef stream itself.
	appendInUse(supplementOffset)

	streamHeader := fmt.Sprintf(
		"9 0 obj\n<< /Type /XRef /Size 10 /W [1 4 2] /Index [7 1 9 1] /Length %d >>\nstream\n",
		len(records),
	)
	data = append(data, []byte(streamHeader)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", currentXRefOffset))...)
	return data, objectOffset, currentXRefOffset
}

func TestParseXRefFileHybridSupplementPrecedenceAcrossRevisions(t *testing.T) {
	tests := []struct {
		name                  string
		tableOverridesObject7 bool
		wantKind              XRefEntryKind
		wantGeneration        uint16
	}{
		{
			name:           "supplement overrides previous revision free entry",
			wantKind:       XRefInUse,
			wantGeneration: 0,
		},
		{
			name:                  "current classic table overrides its supplement",
			tableOverridesObject7: true,
			wantKind:              XRefFree,
			wantGeneration:        1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, objectOffset, _ := hybridRevisionFixture(tt.tableOverridesObject7)
			got, err := ParseXRefFile(bytes.NewReader(data), int64(len(data)), XRefFileOptions{})
			if err != nil {
				t.Fatalf("ParseXRefFile() error = %v", err)
			}

			entry, ok := got.Entries[7]
			if !ok {
				t.Fatal("merged XRef is missing object 7")
			}
			if entry.Kind != tt.wantKind || entry.Generation != tt.wantGeneration {
				t.Fatalf("object 7 entry = %#v, want kind %d generation %d", entry, tt.wantKind, tt.wantGeneration)
			}

			if tt.wantKind == XRefInUse {
				if entry.Offset != uint64(objectOffset) {
					t.Fatalf("object 7 offset = %d, want %d", entry.Offset, objectOffset)
				}
				resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), got, ResolverOptions{})
				if err != nil {
					t.Fatalf("NewObjectResolver() error = %v", err)
				}
				resolved, err := resolver.Resolve(Reference{ObjectNumber: 7, Generation: 0})
				if err != nil {
					t.Fatalf("Resolve(object 7) error = %v", err)
				}
				if resolved.ObjectNumber != 7 || resolved.Generation != 0 {
					t.Fatalf("resolved identity = %d %d, want 7 0", resolved.ObjectNumber, resolved.Generation)
				}
			} else {
				resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), got, ResolverOptions{})
				if err != nil {
					t.Fatalf("NewObjectResolver() error = %v", err)
				}
				if _, err := resolver.Resolve(Reference{ObjectNumber: 7, Generation: 1}); err == nil {
					t.Fatal("Resolve(object 7) succeeded for the current revision's free entry")
				}
			}
		})
	}
}
