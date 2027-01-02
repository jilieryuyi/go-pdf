package syntax

import (
	"bytes"
	"container/list"
	"context"
	"strings"
	"testing"
)

func TestObjectResolverRejectsInFlightWaiterCountOverflow(t *testing.T) {
	ref := Reference{ObjectNumber: 1}
	call := &resolveCall{done: make(chan struct{}), waiters: int(^uint(0) >> 1)}
	resolver := &ObjectResolver{
		cache: make(map[Reference]*list.Element),
		inflight: map[Reference]*resolveCall{ref: call},
		lru: list.New(),
	}
	_, err := resolver.ResolveContext(context.Background(), ref)
	if err == nil || !strings.Contains(err.Error(), "too many in-flight resolution waiters") {
		t.Fatalf("ResolveContext error = %v, want waiter-count overflow error", err)
	}
	if call.waiters != int(^uint(0)>>1) || len(call.claims) != 0 {
		t.Fatalf("in-flight call mutated after rejected waiter: waiters=%d claims=%d", call.waiters, len(call.claims))
	}
}

func TestDecodedObjectStreamRejectsConsumerCountOverflow(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	key := Reference{ObjectNumber: 9}
	call := &decodedObjectStreamCall{done: make(chan struct{}), released: make(chan struct{}), refs: int(^uint(0) >> 1)}
	resolver.mu.Lock()
	resolver.decodedObjectStreams[key] = call
	resolver.mu.Unlock()

	_, _, release, err := resolver.acquireDecodedObjectStream(context.Background(), key, Stream{Data: []byte("payload")})
	if release != nil {
		release()
	}
	if err == nil || !strings.Contains(err.Error(), "too many active consumers") {
		t.Fatalf("acquireDecodedObjectStream error = %v, want consumer-count overflow error", err)
	}
	if call.refs != int(^uint(0)>>1) {
		t.Fatalf("consumer count after rejected acquire = %d, want MaxInt", call.refs)
	}
}

func TestDecodedObjectStreamRejectsConsumerReleaseUnderflow(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if recovered := recover(); recovered != "decoded object stream released without an active consumer" {
			t.Fatalf("release panic = %v, want active-consumer underflow invariant", recovered)
		}
	}()
	resolver.releaseDecodedObjectStream(Reference{ObjectNumber: 10}, &decodedObjectStreamCall{})
}
