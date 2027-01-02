package syntax

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDecodedObjectStreamHeaderLeaseSurvivesResolverCloseUntilLastConsumer(t *testing.T) {
	const consumers = 48
	var headerText strings.Builder
	var body strings.Builder
	for i := 0; i < consumers; i++ {
		fmt.Fprintf(&headerText, "%d %d ", i+1, i*5)
		body.WriteString("null ")
	}
	first := headerText.Len()
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(consumers), "First": Number(first)},
		Data: []byte(headerText.String() + body.String()),
	}
	headerReservation := objectStreamHeaderReservationSize(consumers)
	var reserveCalls atomic.Int32
	var releaseCalls atomic.Int32
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes: 4096,
		MaxConcurrentDecodedObjectStreamBytes: 4096,
		MaxConcurrentObjectStreamHeaderBytes: headerReservation,
		ReserveDecodedBytes: func(int64) (func(), error) {
			reserveCalls.Add(1)
			return func() { releaseCalls.Add(1) }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	key := Reference{ObjectNumber: 92}
	decoded, call, producerRelease, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("producer acquire: %v", err)
	}
	if producerRelease == nil {
		t.Fatal("producer received a nil decoded-payload lease")
	}
	header, err := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
	if err != nil {
		producerRelease()
		t.Fatalf("producer header acquire: %v", err)
	}
	if header == nil || len(header.numbers) != consumers {
		producerRelease()
		t.Fatalf("header = %p with %d members, want %d members", header, len(header.numbers), consumers)
	}

	start := make(chan struct{})
	releaseConsumers := make(chan struct{})
	type result struct {
		data []byte
		call *decodedObjectStreamCall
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
			data, joinedCall, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
			results <- result{data: data, call: joinedCall, release: release, err: acquireErr}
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
				workers.Wait()
				for _, release := range leases { release() }
				producerRelease()
				t.Fatalf("consumer acquire: %v", got.err)
			}
			if got.release == nil || got.call != call || len(got.data) != len(decoded) || &got.data[0] != &decoded[0] {
				close(releaseConsumers)
				workers.Wait()
				for _, release := range leases { release() }
				if got.release != nil { got.release() }
				producerRelease()
				t.Fatal("consumer did not acquire the shared decoded payload and call lease")
			}
			leases = append(leases, got.release)
		case <-deadline:
			close(releaseConsumers)
			workers.Wait()
			for _, release := range leases { release() }
			producerRelease()
			t.Fatal("concurrent consumers did not all acquire their leases")
		}
	}
	close(releaseConsumers)
	workers.Wait()

	if err := resolver.Close(); err != nil {
		for _, release := range leases { release() }
		producerRelease()
		t.Fatalf("Close with outstanding decoded leases: %v", err)
	}
	resolver.mu.Lock()
	refs := call.refs
	stillMapped := resolver.decodedObjectStreams[key] == call
	resolver.mu.Unlock()
	call.headerMu.Lock()
	retainedHeader := call.header == header
	retainedReservation := call.headerReservation
	call.headerMu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if refs != consumers+1 || !stillMapped || !retainedHeader || retainedReservation != headerReservation || headerUsed != headerReservation {
		for _, release := range leases { release() }
		producerRelease()
		t.Fatalf("state after Close = refs %d, mapped %t, header %t, reservation %d, budget %d; want %d, true, true, %d, %d",
			refs, stillMapped, retainedHeader, retainedReservation, headerUsed, consumers+1, headerReservation, headerReservation)
	}

	var releases sync.WaitGroup
	for _, release := range leases {
		releases.Add(1)
		go func(release func()) { defer releases.Done(); release() }(release)
	}
	releases.Wait()

	resolver.mu.Lock()
	refs = call.refs
	stillMapped = resolver.decodedObjectStreams[key] == call
	resolver.mu.Unlock()
	call.headerMu.Lock()
	retainedHeader = call.header == header
	retainedReservation = call.headerReservation
	call.headerMu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed = resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if refs != 1 || !stillMapped || !retainedHeader || retainedReservation != headerReservation || headerUsed != headerReservation {
		producerRelease()
		t.Fatalf("state after concurrent consumer release = refs %d, mapped %t, header %t, reservation %d, budget %d; want 1, true, true, %d, %d",
			refs, stillMapped, retainedHeader, retainedReservation, headerUsed, headerReservation, headerReservation)
	}

	producerRelease()
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	call.headerMu.Lock()
	headerCleared := call.header == nil && call.headerReservation == 0
	call.headerMu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed = resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if remainingCalls != 0 || !headerCleared || decodedUsed != 0 || headerUsed != 0 || reserveCalls.Load() != 1 || releaseCalls.Load() != 1 {
		t.Fatalf("final cleanup = calls %d, header cleared %t, decoded/header budget %d/%d, external reservations %d/%d; want 0, true, 0/0, 1/1",
			remainingCalls, headerCleared, decodedUsed, headerUsed, reserveCalls.Load(), releaseCalls.Load())
	}
}
