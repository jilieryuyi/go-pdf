package syntax

import (
	"bytes"
	"strings"
	"testing"
)

func TestObjectResolverReadsAndCachesObject(t *testing.T) {
	data := []byte("7 2 obj\n<< /Type /Example /Value 42 >>\nendobj\n")
	xref := XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0, Generation: 2},
	}}
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{})
	if err != nil { t.Fatal(err) }
	ref := Reference{ObjectNumber: 7, Generation: 2}
	got, err := resolver.Resolve(ref)
	if err != nil { t.Fatal(err) }
	if got.ObjectNumber != 7 || got.Generation != 2 { t.Fatalf("identity = %#v", got) }
	dict, ok := got.Value.(Dictionary)
	if !ok || dict["Value"] != Number(42) { t.Fatalf("value = %#v", got.Value) }
	if got.Offset != 0 || got.End <= 0 { t.Fatalf("source range = %#v", got) }
	if _, err := resolver.Resolve(ref); err != nil { t.Fatal(err) }
	if resolver.CachedObjects() != 1 { t.Fatalf("cached objects = %d", resolver.CachedObjects()) }
}

func TestObjectResolverChecksGenerationAndBodyIdentity(t *testing.T) {
	data := []byte("7 2 obj null endobj")
	xref := XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0, Generation: 2},
	}}
	resolver, _ := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{})
	if _, err := resolver.Resolve(Reference{ObjectNumber: 7, Generation: 1}); err == nil {
		t.Fatal("expected generation mismatch")
	}
	xref.Entries[7] = XRefEntry{Kind: XRefInUse, Offset: 0, Generation: 2}
	resolver, _ = NewObjectResolver(bytes.NewReader([]byte("8 2 obj null endobj")), int64(len(data)), xref, ResolverOptions{})
	if _, err := resolver.Resolve(Reference{ObjectNumber: 7, Generation: 2}); err == nil {
		t.Fatal("expected body identity mismatch")
	}
}

func TestObjectResolverRejectsFreeMissingAndOversized(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	cases := []struct{name string; entries map[uint32]XRefEntry; opts ResolverOptions}{
		{"missing", map[uint32]XRefEntry{}, ResolverOptions{}},
		{"free", map[uint32]XRefEntry{7: {Kind: XRefFree}}, ResolverOptions{}},
		{"oversized", map[uint32]XRefEntry{7: {Kind: XRefInUse, Offset: 0}}, ResolverOptions{MaxObjectBytes: 4}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: tc.entries}, tc.opts)
			if err != nil { t.Fatal(err) }
			if _, err := resolver.Resolve(Reference{ObjectNumber: 7}); err == nil {
				t.Fatal("expected resolve error")
			}
		})
	}
}

func TestParseIndirectObjectPrefixAllowsFollowingObjects(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj")
	if _, err := ParseIndirectObject(data, ParserOptions{}); err == nil {
		t.Fatal("strict parser should reject trailing object")
	}
	got, err := ParseIndirectObjectPrefix(data, ParserOptions{})
	if err != nil { t.Fatal(err) }
	if got.ObjectNumber != 1 { t.Fatalf("object number = %d", got.ObjectNumber) }
	if strings.TrimSpace(string(data[got.End:])) != "2 0 obj null endobj" {
		t.Fatalf("prefix end = %d", got.End)
	}
}
