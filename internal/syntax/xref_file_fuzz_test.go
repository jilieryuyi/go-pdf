package syntax

import (
	"bytes"
	"context"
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


// FuzzResolveXRefFileCompressedObjects extends file-level XRef fuzzing through
// object-stream resolution. Parsing alone does not exercise the type-2 entry
// path, object-stream container lookup, member-index validation, or decoded
// payload lifecycle.
func FuzzResolveXRefFileCompressedObjects(f *testing.F) {
	sharedMembers, _ := xrefSharedObjectStreamMembersFixture(5)
	f.Add(sharedMembers)
	hybridRevision, _, _ := hybridRevisionFixture(false)
	f.Add(hybridRevision)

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
			MaxDecodedObjectStreamBytes:        1 << 20,
			MaxConcurrentReadBytes:             1 << 20,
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
