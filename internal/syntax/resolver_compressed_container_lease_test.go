package syntax

import (
	"bytes"
	"sync"
	"testing"
)

func TestObjectResolverCompressedMemberRetainsContainerParserLeaseDuringEviction(t *testing.T) {
	data := []byte("10 0 obj\n<< /Type /ObjStm /N 1 /First 4 /Length 8 >>\nstream\n5 0 /Foo\nendstream\nendobj\n20 0 obj (evictor) endobj")
	evictorOffset := bytes.Index(data, []byte("20 0 obj"))
	if evictorOffset < 0 {
		t.Fatal("evictor object fixture is missing")
	}

	var mu sync.Mutex
	var admitted, released uint64
	decodeEntered := make(chan struct{})
	allowDecode := make(chan struct{})
	var allowDecodeOnce sync.Once
	unblockDecode := func() { allowDecodeOnce.Do(func() { close(allowDecode) }) }
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		10: {Kind: XRefInUse, Offset: 0, Generation: 0},
		20: {Kind: XRefInUse, Offset: uint64(evictorOffset), Generation: 0},
		5:  {Kind: XRefCompressed, ObjectStream: 10, ObjectStreamIndex: 0},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			mu.Lock()
			admitted += units
			mu.Unlock()
			return func() {
				mu.Lock()
				released += units
				mu.Unlock()
			}, nil
		},
		ReserveDecodedBytes: func(int64) (func(), error) {
			close(decodeEntered)
			<-allowDecode
			return func() {}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer resolver.Close()
	defer unblockDecode()

	type result struct {
		object IndirectObject
		err    error
	}
	resolved := make(chan result, 1)
	go func() {
		object, err := resolver.Resolve(Reference{ObjectNumber: 5})
		resolved <- result{object: object, err: err}
	}()

	<-decodeEntered
	if _, err := resolver.Resolve(Reference{ObjectNumber: 20}); err != nil {
		t.Fatalf("resolve cache-evicting object: %v", err)
	}

	mu.Lock()
	gotAdmitted, gotReleased := admitted, released
	mu.Unlock()
	if gotAdmitted == 0 {
		t.Fatal("container parsing did not reserve parser allocation units")
	}
	if gotReleased != 0 {
		t.Fatalf("parser allocation units released while compressed member still uses evicted container: released=%d admitted=%d", gotReleased, gotAdmitted)
	}

	unblockDecode()
	got := <-resolved
	if got.err != nil {
		t.Fatalf("resolve compressed member: %v", got.err)
	}
	name, ok := got.object.Value.(Name)
	if !ok || string(name) != "Foo" {
		t.Fatalf("compressed member value = %#v, want Name(Foo)", got.object.Value)
	}

	mu.Lock()
	gotAdmitted, gotReleased = admitted, released
	mu.Unlock()
	if gotReleased == 0 || gotReleased >= gotAdmitted {
		t.Fatalf("container parser lease was not released after member parsing: released=%d admitted=%d", gotReleased, gotAdmitted)
	}
}
