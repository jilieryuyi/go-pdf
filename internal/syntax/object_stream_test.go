package syntax

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"testing"
)

func makeObjectStreamPDF(t *testing.T, compressed bool) ([]byte, XRefTable) {
	t.Helper()
	memberData := []byte("5 0 6 3 42 [1 2]")
	if compressed {
		var buf bytes.Buffer
		zw := zlib.NewWriter(&buf)
		if _, err := zw.Write(memberData); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		memberData = buf.Bytes()
	}
	filter := ""
	if compressed {
		filter = " /Filter /FlateDecode"
	}
	object := []byte(fmt.Sprintf("10 0 obj\n<< /Type /ObjStm /N 2 /First 8 /Length %d%s >>\nstream\n", len(memberData)))
	object = append(object, memberData...)
	object = append(object, []byte("\nendstream\nendobj")...)
	return object, XRefTable{Entries: map[uint32]XRefEntry{
		10: {Kind: XRefInUse, Offset: 0, Generation: 0},
		5:  {Kind: XRefCompressed, ObjectStream: 10, ObjectStreamIndex: 0},
		6:  {Kind: XRefCompressed, ObjectStream: 10, ObjectStreamIndex: 1},
	}}
}

func TestObjectResolverReadsCompressedObjects(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		t.Run(fmt.Sprintf("flate=%v", compressed), func(t *testing.T) {
			data, xref := makeObjectStreamPDF(t, compressed)
			resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{})
			if err != nil {
				t.Fatal(err)
			}
			got, err := resolver.Resolve(Reference{ObjectNumber: 5})
			if err != nil {
				t.Fatal(err)
			}
			if got.Generation != 0 || got.Offset != -1 || got.End != -1 {
				t.Fatalf("compressed object metadata = %#v", got)
			}
			if got.Value != Number(42) {
				t.Fatalf("object 5 = %#v, want 42", got.Value)
			}
			second, err := resolver.Resolve(Reference{ObjectNumber: 6})
			if err != nil {
				t.Fatal(err)
			}
			array, ok := second.Value.(Array)
			if !ok || len(array) != 2 || array[0] != Number(1) || array[1] != Number(2) {
				t.Fatalf("object 6 = %#v", second.Value)
			}
			if resolver.CachedObjects() != 3 {
				t.Fatalf("cached objects = %d, want 3", resolver.CachedObjects())
			}
		})
	}
}

func TestObjectResolverRejectsCompressedObjectIndexMismatch(t *testing.T) {
	data, xref := makeObjectStreamPDF(t, false)
	entry := xref.Entries[5]
	entry.ObjectStreamIndex = 1
	xref.Entries[5] = entry
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 5}); err == nil {
		t.Fatal("expected object stream index mismatch")
	}
}

func TestObjectStreamRejectsDecodedBudgetAndInvalidHeader(t *testing.T) {
	data, xref := makeObjectStreamPDF(t, true)
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{MaxDecodedObjectStreamBytes: 4})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 5}); err == nil {
		t.Fatal("expected decoded object stream budget error")
	}

	bad := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(2), "First": Number(8)},
		Data:       []byte("5 0 6 0 42"),
	}
	if _, err := parseObjectStream(bad, 5, 0, ObjectStreamOptions{}); err == nil {
		t.Fatal("expected non-increasing member offset error")
	}
}

func TestObjectResolverRejectsNonZeroCompressedGeneration(t *testing.T) {
	data, xref := makeObjectStreamPDF(t, false)
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 5, Generation: 1}); err == nil {
		t.Fatal("expected compressed generation error")
	}
}
