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
	if err != nil {
		t.Fatal(err)
	}
	ref := Reference{ObjectNumber: 7, Generation: 2}
	got, err := resolver.Resolve(ref)
	if err != nil {
		t.Fatal(err)
	}
	if got.ObjectNumber != 7 || got.Generation != 2 {
		t.Fatalf("identity = %#v", got)
	}
	dict, ok := got.Value.(Dictionary)
	if !ok || dict["Value"] != Number(42) {
		t.Fatalf("value = %#v", got.Value)
	}
	if got.Offset != 0 || got.End <= 0 {
		t.Fatalf("source range = %#v", got)
	}
	if _, err := resolver.Resolve(ref); err != nil {
		t.Fatal(err)
	}
	if resolver.CachedObjects() != 1 {
		t.Fatalf("cached objects = %d", resolver.CachedObjects())
	}
	if resolver.CachedBytes() <= 0 {
		t.Fatalf("cached bytes = %d", resolver.CachedBytes())
	}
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
	cases := []struct {
		name    string
		entries map[uint32]XRefEntry
		opts    ResolverOptions
	}{
		{"missing", map[uint32]XRefEntry{}, ResolverOptions{}},
		{"free", map[uint32]XRefEntry{7: {Kind: XRefFree}}, ResolverOptions{}},
		{"oversized", map[uint32]XRefEntry{7: {Kind: XRefInUse, Offset: 0}}, ResolverOptions{MaxObjectBytes: 4}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: tc.entries}, tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := resolver.Resolve(Reference{ObjectNumber: 7}); err == nil {
				t.Fatal("expected resolve error")
			}
		})
	}
}

func TestObjectResolverCacheEnforcesAggregateByteBudget(t *testing.T) {
	data := []byte("1 0 obj (a) endobj\n2 0 obj (b) endobj\n3 0 obj (c) endobj")
	offset1 := strings.Index(string(data), "1 0 obj")
	offset2 := strings.Index(string(data), "2 0 obj")
	offset3 := strings.Index(string(data), "3 0 obj")
	xref := XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(offset1)},
		2: {Kind: XRefInUse, Offset: uint64(offset2)},
		3: {Kind: XRefInUse, Offset: uint64(offset3)},
	}}
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{
		MaxCachedObjects: 10,
		MaxCachedBytes:   180,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, number := range []uint32{1, 2, 1, 3} {
		if _, err := resolver.Resolve(Reference{ObjectNumber: number}); err != nil {
			t.Fatalf("resolve %d: %v", number, err)
		}
		if resolver.CachedBytes() > 180 {
			t.Fatalf("cache bytes %d exceed budget", resolver.CachedBytes())
		}
	}
	if resolver.CachedObjects() != 2 {
		t.Fatalf("cached objects = %d, want 2", resolver.CachedObjects())
	}
}

func TestObjectResolverDoesNotCacheEntryLargerThanBudget(t *testing.T) {
	data := []byte("9 0 obj (a payload larger than the cache budget) endobj")
	xref := XRefTable{Entries: map[uint32]XRefEntry{
		9: {Kind: XRefInUse, Offset: 0},
	}}
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{MaxCachedBytes: 80})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := resolver.Resolve(Reference{ObjectNumber: 9}); err != nil {
			t.Fatal(err)
		}
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("oversized object was cached: objects=%d bytes=%d", resolver.CachedObjects(), resolver.CachedBytes())
	}
}

func TestParseIndirectObjectPrefixAllowsFollowingObjects(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj")
	if _, err := ParseIndirectObject(data, ParserOptions{}); err == nil {
		t.Fatal("strict parser should reject trailing object")
	}
	got, err := ParseIndirectObjectPrefix(data, ParserOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.ObjectNumber != 1 {
		t.Fatalf("object number = %d", got.ObjectNumber)
	}
	if strings.TrimSpace(string(data[got.End:])) != "2 0 obj null endobj" {
		t.Fatalf("prefix end = %d", got.End)
	}
}
