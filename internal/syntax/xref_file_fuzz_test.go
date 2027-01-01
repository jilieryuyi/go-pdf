package syntax

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"testing"
)

// FuzzLocateStartXRef concentrates mutations on bounded tail scanning,
// marker boundaries, and strict startxref offset parsing.
func FuzzLocateStartXRef(f *testing.F) {
	for _, seed := range [][]byte{
		[]byte("startxref\n0\n%%EOF"),
		[]byte("%PDF-1.7\nstartxref\n12\n%%EOF\n"),
		[]byte("% comment mentions startxref\n0\n%%EOF\n"),
		[]byte("startxref\n+12\n%%EOF"),
		[]byte("startxref\n-1\n%%EOF"),
		[]byte("startxref\n18446744073709551616\n%%EOF"),
		[]byte("xstartxref\n0\n%%EOF\n"),
		[]byte("startxref0\n%%EOF\n"),
		[]byte("startxref\n0\n%%EOFjunk"),
		[]byte("startxref\n0\n%%EOF\nstartxref\n1\n%%EOF\n"),
		[]byte("    startxref\n0\n%%EOF\n"),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			t.Skip()
		}
		_, _ = LocateStartXRef(bytes.NewReader(data), int64(len(data)), 64<<10)
	})
}

func FuzzParseXRefChain(f *testing.F) {
	f.Add([]byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\nstartxref\n0\n%%EOF"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			t.Skip()
		}
		_, _ = ParseXRefChain(bytes.NewReader(data), int64(len(data)), 0, xrefFileFuzzOptions())
	})
}

func xrefHybridSharedObjectStreamFixture() []byte {
	data := []byte("%PDF-1.7\n")
	objectStreamOffset := len(data)
	members := []byte("5 0 6 3 42 84")
	objectStreamHeader := fmt.Sprintf(
		"10 0 obj\n<< /Type /ObjStm /N 2 /First 8 /Length %d >>\nstream\n",
		len(members),
	)
	data = append(data, []byte(objectStreamHeader)...)
	data = append(data, members...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	classicXRefOffset := len(data)
	classicTable := "xref\n0 1\n0000000000 65535 f\n"
	placeholderTrailer := fmt.Sprintf("trailer << /Size 12 /XRefStm %010d >>\n", 0)
	supplementOffset := classicXRefOffset + len(classicTable) + len(placeholderTrailer)
	trailer := fmt.Sprintf("trailer << /Size 12 /XRefStm %010d >>\n", supplementOffset)
	data = append(data, []byte(classicTable+trailer)...)

	records := []byte{
		2, 0, 0, 0, 10, 0, 0, // object 5: object stream 10, member index 0
		2, 0, 0, 0, 10, 0, 1, // object 6: object stream 10, member index 1
		1, byte(objectStreamOffset >> 24), byte(objectStreamOffset >> 16), byte(objectStreamOffset >> 8), byte(objectStreamOffset), 0, 0,
		1, byte(supplementOffset >> 24), byte(supplementOffset >> 16), byte(supplementOffset >> 8), byte(supplementOffset), 0, 0,
	}
	xrefHeader := fmt.Sprintf(
		"11 0 obj\n<< /Type /XRef /Size 12 /W [1 4 2] /Index [5 2 10 2] /Length %d >>\nstream\n",
		len(records),
	)
	data = append(data, []byte(xrefHeader)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", classicXRefOffset))...)
	return data
}

func TestFuzzResolveXRefFileCompressedObjectsSeeds(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{
			name: "xref stream object stream",
			data: func() []byte {
				data, _ := xrefSharedObjectStreamMembersFixture(5)
				return data
			}(),
		},
		{
			name: "hybrid xref object stream",
			data: xrefHybridSharedObjectStreamFixture(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := bytes.NewReader(tt.data)
			xref, err := ParseXRefFile(source, int64(len(tt.data)), xrefFileFuzzOptions())
			if err != nil {
				t.Fatalf("ParseXRefFile() error = %v", err)
			}

			resolver, err := NewObjectResolver(source, int64(len(tt.data)), xref, ResolverOptions{
				InitialReadBytes:                      4 << 10,
				MaxObjectBytes:                        1 << 20,
				MaxCachedObjects:                      128,
				MaxCachedBytes:                        1 << 20,
				MaxObjectStreamObjects:                128,
				MaxDecodedObjectStreamBytes:           1 << 20,
				MaxConcurrentReadBytes:                1 << 20,
				MaxConcurrentDecodedObjectStreamBytes: 1 << 20,
			})
			if err != nil {
				t.Fatalf("NewObjectResolver() error = %v", err)
			}
			defer resolver.Close()

			for _, expected := range []struct {
				objectNumber uint32
				value        Number
			}{{objectNumber: 5, value: 42}, {objectNumber: 6, value: 84}} {
				objectNumber := expected.objectNumber
				entry, ok := xref.Entries[objectNumber]
				if !ok || entry.Kind != XRefCompressed {
					t.Fatalf("XRef entry for object %d = %#v, present %t; want compressed entry", objectNumber, entry, ok)
				}

				got, err := resolver.ResolveContext(context.Background(), Reference{
					ObjectNumber: objectNumber,
					Generation:  0,
				})
				if err != nil {
					t.Fatalf("ResolveContext(object %d) error = %v", objectNumber, err)
				}
				if got.Value != expected.value {
					t.Fatalf("resolved object %d = %#v, want %v", objectNumber, got.Value, expected.value)
				}
			}
		})
	}
}

// FuzzResolveXRefFileCompressedObjects extends file-level XRef fuzzing through
// object-stream resolution. Parsing alone does not exercise the type-2 entry
// path, object-stream container lookup, member-index validation, or decoded
// payload lifecycle.
func FuzzResolveXRefFileCompressedObjects(f *testing.F) {
	sharedMembers, _ := xrefSharedObjectStreamMembersFixture(5)
	f.Add(sharedMembers)
	hybridSharedMembers := xrefHybridSharedObjectStreamFixture()
	f.Add(hybridSharedMembers)

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			t.Skip()
		}

		source := bytes.NewReader(data)
		xref, err := ParseXRefFile(source, int64(len(data)), xrefFileFuzzOptions())
		if err != nil {
			return
		}

		resolver, err := NewObjectResolver(source, int64(len(data)), xref, ResolverOptions{
			InitialReadBytes:                   4 << 10,
			MaxObjectBytes:                     1 << 20,
			MaxCachedObjects:                   128,
			MaxCachedBytes:                     1 << 20,
			MaxObjectStreamObjects:             128,
			MaxDecodedObjectStreamBytes:           1 << 20,
			MaxConcurrentReadBytes:                1 << 20,
			MaxConcurrentDecodedObjectStreamBytes: 1 << 20,
		})
		if err != nil {
			t.Fatalf("NewObjectResolver() with fixed fuzz limits: %v", err)
		}
		defer resolver.Close()

		compressed := make([]uint32, 0)
		for objectNumber, entry := range xref.Entries {
			if entry.Kind == XRefCompressed {
				compressed = append(compressed, objectNumber)
			}
		}
		sort.Slice(compressed, func(i, j int) bool { return compressed[i] < compressed[j] })
		if len(compressed) > 64 {
			compressed = compressed[:64]
		}
		for _, objectNumber := range compressed {
			_, _ = resolver.ResolveContext(context.Background(), Reference{
				ObjectNumber: objectNumber,
				Generation:  0,
			})
		}
	})
}
