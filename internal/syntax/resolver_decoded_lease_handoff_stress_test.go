package syntax

import (
	"bytes"
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDecodedObjectStreamConcurrentLeaseHandoffKeepsSinglePayloadUntilLastRelease(t *testing.T) {
	const consumers = 48
	var reserveCalls atomic.Int32
	var releaseCalls atomic.Int32
	resolver, err := NewObjectResolver(
		bytes.NewReader([]byte("x")),
		1,
		XRefTable{},
		ResolverOptions{
			MaxDecodedObjectStreamBytes:           64,
			MaxConcurrentDecodedObjectStreamBytes: 64,
			ReserveDecodedBytes: func(int64) (func(), error) {
				reserveCalls.Add(1)
				return func() { releaseCalls.Add(1) }, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	key := Reference{ObjectNumber: 91}
	stream := Stream{Data: []byte("shared decoded payload")}
	producerData, _, producerRelease, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("producer acquire: %v", err)
	}
	if producerRelease == nil {
		t.Fatal("producer received a nil lease")
	}

	start := make(chan struct{})
	releaseConsumers := make(chan struct{})
	type result struct {
		data []byte
		release func()
		err error
	}
	results := make(chan result, consumers)
	var workers sync.WaitGroup
	for i := 0; i < consumers; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			data, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
			if acquireErr != nil {
				results <- result{err: acquireErr}
				return
			}
			results <- result{data: data, release: release}
			<-releaseConsumers
		}()
	}
	close(start)

	leases := make([]func(), 0, consumers)
	deadline := time.After(3 * time.Second)
	for i := 0; i < consumers; i++ {
		select {
		case got := <-results:
			if got.err != nil {
				close(releaseConsumers)
				producerRelease()
				t.Fatalf("consumer acquire: %v", got.err)
			}
			if got.release == nil {
				close(releaseConsumers)
				producerRelease()
				t.Fatal("consumer received a nil lease")
			}
			if len(got.data) != len(producerData) || &got.data[0] != &producerData[0] {
				close(releaseConsumers)
				producerRelease()
				t.Fatal("consumer did not receive the producer's shared payload")
			}
			leases = append(leases, got.release)
		case <-deadline:
			close(releaseConsumers)
			producerRelease()
			t.Fatal("concurrent consumers did not all acquire their leases")
		}
	}
	close(releaseConsumers)
	workers.Wait()

	resolver.mu.Lock()
	call := resolver.decodedObjectStreams[key]
	refs := 0
	if call != nil {
		refs = call.refs
	}
	resolver.mu.Unlock()
	if call == nil || refs != consumers+1 {
		for _, release := range leases { release() }
		producerRelease()
		t.Fatalf("shared decoded call/refcount = %p/%d, want one call with %d leases", call, refs, consumers+1)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 64 || reserveCalls.Load() != 1 {
		for _, release := range leases { release() }
		producerRelease()
		t.Fatalf("shared reservation = %d bytes across %d acquisitions, want 64 bytes across one reservation", used, reserveCalls.Load())
	}

	var releases sync.WaitGroup
	for _, release := range leases {
		releases.Add(1)
		go func(release func()) {
			defer releases.Done()
			release()
		}(release)
	}
	releases.Wait()
	resolver.mu.Lock()
	refs = call.refs
	stillMapped := resolver.decodedObjectStreams[key] == call
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used = resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if refs != 1 || !stillMapped || used != 64 {
		producerRelease()
		t.Fatalf("state after concurrent consumer releases = refs %d, mapped %t, budget %d; want 1, true, 64", refs, stillMapped, used)
	}

	producerRelease()
	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used = resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remaining != 0 || used != 0 || releaseCalls.Load() != 1 {
		t.Fatalf("final cleanup = %d calls, %d budget bytes, %d external releases; want 0/0/1", remaining, used, releaseCalls.Load())
	}
}
