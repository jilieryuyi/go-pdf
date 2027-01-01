package syntax

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func xrefSharedObjectStreamMembersFixture(firstMemberObjectNumber uint32) ([]byte, uint64) {
	data := []byte("%PDF-1.7\n")
	objectStreamOffset := len(data)
	members := []byte(fmt.Sprintf("%d 0 6 3 42 84", firstMemberObjectNumber))
	objectStreamHeader := fmt.Sprintf(
		"10 0 obj\n<< /Type /ObjStm /N 2 /First 8 /Length %d >>\nstream\n",
		len(members),
	)
	data = append(data, []byte(objectStreamHeader)...)
	data = append(data, members...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	xrefOffset := len(data)
	records := []byte{
		0, 0, 0, 0, 0, 0xff, 0xff, // object 0: free-list head
		2, 0, 0, 0, 10, 0, 0, // object 5: object stream 10, member index 0
		2, 0, 0, 0, 10, 0, 1, // object 6: object stream 10, member index 1
		1, byte(objectStreamOffset >> 24), byte(objectStreamOffset >> 16), byte(objectStreamOffset >> 8), byte(objectStreamOffset), 0, 0,
	}
	xrefHeader := fmt.Sprintf(
		"11 0 obj\n<< /Type /XRef /Size 12 /W [1 4 2] /Index [0 1 5 2 10 2] /Length %d >>\nstream\n",
		5*7,
	)
	xrefObjectOffset := xrefOffset
	records = append(records,
		1, byte(xrefObjectOffset>>24), byte(xrefObjectOffset>>16), byte(xrefObjectOffset>>8), byte(xrefObjectOffset), 0, 0,
	)
	data = append(data, []byte(xrefHeader)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", xrefObjectOffset))...)
	return data, uint64(xrefObjectOffset)
}

func TestObjectResolverResolvesMultipleMembersAndReleasesSharedDecodedPayload(t *testing.T) {
	data, startXRef := xrefSharedObjectStreamMembersFixture(5)
	xref, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), startXRef, XRefFileOptions{})
	if err != nil {
		t.Fatalf("ParseXRefChain() error = %v", err)
	}

	reserveEntered := make(chan struct{}, 1)
	allowReservation := make(chan struct{})
	var callbackMu sync.Mutex
	reserveCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{
		MaxDecodedObjectStreamBytes:           1024,
		MaxConcurrentDecodedObjectStreamBytes: 1024,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reserveCalls++
			callbackMu.Unlock()
			select {
			case reserveEntered <- struct{}{}:
			default:
			}
			<-allowReservation
			return func() {
				callbackMu.Lock()
				releaseCalls++
				callbackMu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewObjectResolver() error = %v", err)
	}

	type resolveResult struct {
		objectNumber uint32
		value        Object
		err          error
	}
	results := make(chan resolveResult, 2)
	for _, objectNumber := range []uint32{5, 6} {
		go func(objectNumber uint32) {
			resolved, resolveErr := resolver.Resolve(Reference{ObjectNumber: objectNumber, Generation: 0})
			results <- resolveResult{objectNumber: objectNumber, value: resolved.Value, err: resolveErr}
		}(objectNumber)
	}

	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		t.Fatal("first compressed member did not enter decoded-byte reservation")
	}
	deadline := time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[Reference{ObjectNumber: 10, Generation: 0}]
		joined := call != nil && call.refs == 2
		resolver.mu.Unlock()
		if joined {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second compressed member did not join the in-flight object-stream decode")
		}
		time.Sleep(time.Millisecond)
	}
	close(allowReservation)

	wantValues := map[uint32]Number{5: 42, 6: 84}
	for range 2 {
		got := <-results
		if got.err != nil {
			t.Fatalf("Resolve(object %d) error = %v", got.objectNumber, got.err)
		}
		if got.value != wantValues[got.objectNumber] {
			t.Fatalf("object %d value = %#v, want %#v", got.objectNumber, got.value, wantValues[got.objectNumber])
		}
	}

	callbackMu.Lock()
	gotReserveCalls, gotReleaseCalls := reserveCalls, releaseCalls
	callbackMu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 1 {
		t.Fatalf("decoded-byte callbacks = (%d reserves, %d releases), want (1, 1)", gotReserveCalls, gotReleaseCalls)
	}
	resolver.mu.Lock()
	remainingDecoded := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remainingDecoded != 0 {
		t.Fatalf("decoded object-stream calls after both members resolved = %d, want 0", remainingDecoded)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded object-stream budget after both members resolved = %d, want 0", used)
	}
	if got := resolver.CachedObjects(); got != 3 {
		t.Fatalf("cached objects after resolving two members and their container = %d, want 3", got)
	}
}

func TestObjectResolverIsolatesCompressedMemberFailureWithinSharedObjectStream(t *testing.T) {
	// Object 5's XRef entry points at index 0, whose header deliberately names
	// object 7. Object 6 remains valid at index 1 in the same decoded payload.
	data, startXRef := xrefSharedObjectStreamMembersFixture(7)
	xref, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), startXRef, XRefFileOptions{})
	if err != nil {
		t.Fatalf("ParseXRefChain() error = %v", err)
	}

	reserveEntered := make(chan struct{}, 1)
	allowReservation := make(chan struct{})
	var callbackMu sync.Mutex
	reserveCalls, releaseCalls := 0, 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{
		MaxDecodedObjectStreamBytes:           1024,
		MaxConcurrentDecodedObjectStreamBytes: 1024,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reserveCalls++
			callbackMu.Unlock()
			reserveEntered <- struct{}{}
			<-allowReservation
			return func() {
				callbackMu.Lock()
				releaseCalls++
				callbackMu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewObjectResolver() error = %v", err)
	}

	type resolveResult struct {
		objectNumber uint32
		value        Object
		err          error
	}
	results := make(chan resolveResult, 2)
	for _, objectNumber := range []uint32{5, 6} {
		go func(objectNumber uint32) {
			resolved, resolveErr := resolver.Resolve(Reference{ObjectNumber: objectNumber, Generation: 0})
			results <- resolveResult{objectNumber: objectNumber, value: resolved.Value, err: resolveErr}
		}(objectNumber)
	}

	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		t.Fatal("first compressed member did not enter decoded-byte reservation")
	}
	deadline := time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[Reference{ObjectNumber: 10, Generation: 0}]
		joined := call != nil && call.refs == 2
		resolver.mu.Unlock()
		if joined {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second compressed member did not join the in-flight object-stream decode")
		}
		time.Sleep(time.Millisecond)
	}
	close(allowReservation)

	gotResults := make(map[uint32]resolveResult, 2)
	for range 2 {
		select {
		case got := <-results:
			gotResults[got.objectNumber] = got
		case <-time.After(time.Second):
			t.Fatal("compressed member resolution did not complete")
		}
	}
	failed := gotResults[5]
	if failed.err == nil || !strings.Contains(failed.err.Error(), "contains object 7, want 5") {
		t.Fatalf("Resolve(object 5) error = %v, want member-identity mismatch", failed.err)
	}
	valid := gotResults[6]
	if valid.err != nil {
		t.Fatalf("Resolve(object 6) error = %v; invalid sibling must not poison it", valid.err)
	}
	if valid.value != Number(84) {
		t.Fatalf("object 6 value = %#v, want 84", valid.value)
	}

	callbackMu.Lock()
	gotReserveCalls, gotReleaseCalls := reserveCalls, releaseCalls
	callbackMu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 1 {
		t.Fatalf("decoded-byte callbacks = (%d reserves, %d releases), want (1, 1)", gotReserveCalls, gotReleaseCalls)
	}
	resolver.mu.Lock()
	remainingDecoded := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remainingDecoded != 0 {
		t.Fatalf("decoded object-stream calls after member failure and success = %d, want 0", remainingDecoded)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded object-stream budget after member failure and success = %d, want 0", used)
	}
}

func TestObjectResolverCanceledCompressedMemberWaiterPreservesSharedProducer(t *testing.T) {
	data, startXRef := xrefSharedObjectStreamMembersFixture(5)
	xref, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), startXRef, XRefFileOptions{})
	if err != nil {
		t.Fatalf("ParseXRefChain() error = %v", err)
	}

	reserveEntered := make(chan struct{}, 1)
	allowReservation := make(chan struct{})
	var callbackMu sync.Mutex
	reserveCalls, releaseCalls := 0, 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{
		MaxDecodedObjectStreamBytes:           1024,
		MaxConcurrentDecodedObjectStreamBytes: 1024,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reserveCalls++
			callbackMu.Unlock()
			reserveEntered <- struct{}{}
			<-allowReservation
			return func() {
				callbackMu.Lock()
				releaseCalls++
				callbackMu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewObjectResolver() error = %v", err)
	}

	type resolveResult struct {
		object IndirectObject
		err    error
	}
	producer := make(chan resolveResult, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(context.Background(), Reference{ObjectNumber: 5, Generation: 0})
		producer <- resolveResult{object: object, err: resolveErr}
	}()
	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter decoded-byte reservation")
	}

	waiterCtx, cancelWaiter := context.WithCancel(context.Background())
	waiter := make(chan resolveResult, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(waiterCtx, Reference{ObjectNumber: 6, Generation: 0})
		waiter <- resolveResult{object: object, err: resolveErr}
	}()
	deadline := time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[Reference{ObjectNumber: 10, Generation: 0}]
		joined := call != nil && call.refs == 2
		resolver.mu.Unlock()
		if joined {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second member did not join the shared in-flight decode")
		}
		time.Sleep(time.Millisecond)
	}

	cancelWaiter()
	waiterResult := <-waiter
	if !errors.Is(waiterResult.err, context.Canceled) {
		t.Fatalf("canceled member waiter error = %v, want context.Canceled", waiterResult.err)
	}
	close(allowReservation)

	producerResult := <-producer
	if producerResult.err != nil {
		t.Fatalf("uncanceled producer resolution error = %v", producerResult.err)
	}
	if producerResult.object.Value != Number(42) {
		t.Fatalf("producer object value = %#v, want 42", producerResult.object.Value)
	}

	callbackMu.Lock()
	gotReserveCalls, gotReleaseCalls := reserveCalls, releaseCalls
	callbackMu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 1 {
		t.Fatalf("decoded-byte callbacks = (%d reserves, %d releases), want (1, 1)", gotReserveCalls, gotReleaseCalls)
	}
	resolver.mu.Lock()
	remainingDecoded := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remainingDecoded != 0 {
		t.Fatalf("decoded object-stream calls after canceled waiter = %d, want 0", remainingDecoded)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded object-stream budget after canceled waiter = %d, want 0", used)
	}
}

func TestObjectResolverCanceledCompressedMemberProducerRetriesForWaiter(t *testing.T) {
	data, startXRef := xrefSharedObjectStreamMembersFixture(5)
	xref, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), startXRef, XRefFileOptions{})
	if err != nil {
		t.Fatalf("ParseXRefChain() error = %v", err)
	}

	firstReservationEntered := make(chan struct{}, 1)
	allowFirstReservation := make(chan struct{})
	var callbackMu sync.Mutex
	reserveCalls, releaseCalls := 0, 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{
		MaxDecodedObjectStreamBytes:           1024,
		MaxConcurrentDecodedObjectStreamBytes: 1024,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reserveCalls++
			callNumber := reserveCalls
			callbackMu.Unlock()
			if callNumber == 1 {
				firstReservationEntered <- struct{}{}
				<-allowFirstReservation
			}
			return func() {
				callbackMu.Lock()
				releaseCalls++
				callbackMu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewObjectResolver() error = %v", err)
	}

	type resolveResult struct {
		object IndirectObject
		err    error
	}
	producerCtx, cancelProducer := context.WithCancel(context.Background())
	defer cancelProducer()
	producer := make(chan resolveResult, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(producerCtx, Reference{ObjectNumber: 5, Generation: 0})
		producer <- resolveResult{object: object, err: resolveErr}
	}()
	select {
	case <-firstReservationEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter its first decoded-byte reservation")
	}

	waiter := make(chan resolveResult, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(context.Background(), Reference{ObjectNumber: 6, Generation: 0})
		waiter <- resolveResult{object: object, err: resolveErr}
	}()
	deadline := time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[Reference{ObjectNumber: 10, Generation: 0}]
		joined := call != nil && call.refs == 2
		resolver.mu.Unlock()
		if joined {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second member did not join the producer's in-flight decode")
		}
		time.Sleep(time.Millisecond)
	}

	cancelProducer()
	close(allowFirstReservation)

	producerResult := <-producer
	if !errors.Is(producerResult.err, context.Canceled) {
		t.Fatalf("canceled producer error = %v, want context.Canceled", producerResult.err)
	}
	waiterResult := <-waiter
	if waiterResult.err != nil {
		t.Fatalf("uncanceled waiter failed after producer cancellation: %v", waiterResult.err)
	}
	if waiterResult.object.Value != Number(84) {
		t.Fatalf("retried waiter object value = %#v, want 84", waiterResult.object.Value)
	}

	callbackMu.Lock()
	gotReserveCalls, gotReleaseCalls := reserveCalls, releaseCalls
	callbackMu.Unlock()
	if gotReserveCalls != 2 || gotReleaseCalls != 2 {
		t.Fatalf("decoded-byte callbacks = (%d reserves, %d releases), want (2, 2)", gotReserveCalls, gotReleaseCalls)
	}
	resolver.mu.Lock()
	remainingDecoded := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remainingDecoded != 0 {
		t.Fatalf("decoded object-stream calls after producer retry = %d, want 0", remainingDecoded)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded object-stream budget after producer retry = %d, want 0", used)
	}
}

func TestObjectResolverRetriesSharedObjectStreamAfterTransientReservationFailure(t *testing.T) {
	data, startXRef := xrefSharedObjectStreamMembersFixture(5)
	xref, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), startXRef, XRefFileOptions{})
	if err != nil {
		t.Fatalf("ParseXRefChain() error = %v", err)
	}

	reservationEntered := make(chan struct{}, 1)
	allowFirstReservation := make(chan struct{})
	transientErr := errors.New("transient decoded-byte reservation failure")
	var callbackMu sync.Mutex
	reserveCalls, releaseCalls := 0, 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{
		MaxDecodedObjectStreamBytes:           1024,
		MaxConcurrentDecodedObjectStreamBytes: 1024,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reserveCalls++
			callNumber := reserveCalls
			callbackMu.Unlock()
			if callNumber == 1 {
				reservationEntered <- struct{}{}
				<-allowFirstReservation
				return nil, transientErr
			}
			return func() {
				callbackMu.Lock()
				releaseCalls++
				callbackMu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewObjectResolver() error = %v", err)
	}

	type resolveResult struct {
		object IndirectObject
		err    error
	}
	producer := make(chan resolveResult, 1)
	go func() {
		object, resolveErr := resolver.Resolve(Reference{ObjectNumber: 5, Generation: 0})
		producer <- resolveResult{object: object, err: resolveErr}
	}()
	select {
	case <-reservationEntered:
	case <-time.After(time.Second):
		t.Fatal("first member did not enter decoded-byte reservation")
	}

	waiter := make(chan resolveResult, 1)
	go func() {
		object, resolveErr := resolver.Resolve(Reference{ObjectNumber: 6, Generation: 0})
		waiter <- resolveResult{object: object, err: resolveErr}
	}()
	deadline := time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[Reference{ObjectNumber: 10, Generation: 0}]
		joined := call != nil && call.refs == 2
		resolver.mu.Unlock()
		if joined {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second member did not join the failing shared decode")
		}
		time.Sleep(time.Millisecond)
	}
	close(allowFirstReservation)

	producerResult := <-producer
	if !errors.Is(producerResult.err, transientErr) {
		t.Fatalf("producer error = %v, want transient reservation error", producerResult.err)
	}
	waiterResult := <-waiter
	if !errors.Is(waiterResult.err, transientErr) {
		t.Fatalf("waiter error = %v, want same transient reservation error", waiterResult.err)
	}

	retried, err := resolver.Resolve(Reference{ObjectNumber: 6, Generation: 0})
	if err != nil {
		t.Fatalf("independent retry of object 6 failed: %v", err)
	}
	if retried.Value != Number(84) {
		t.Fatalf("retried object 6 value = %#v, want 84", retried.Value)
	}

	callbackMu.Lock()
	gotReserveCalls, gotReleaseCalls := reserveCalls, releaseCalls
	callbackMu.Unlock()
	if gotReserveCalls != 2 || gotReleaseCalls != 1 {
		t.Fatalf("decoded-byte callbacks = (%d reserves, %d releases), want (2, 1)", gotReserveCalls, gotReleaseCalls)
	}
	resolver.mu.Lock()
	remainingDecoded := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remainingDecoded != 0 {
		t.Fatalf("decoded object-stream calls after retry = %d, want 0", remainingDecoded)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded object-stream budget after retry = %d, want 0", used)
	}
}

func TestObjectResolverReservationPanicWakesSharedCompressedMemberWaiter(t *testing.T) {
	data, startXRef := xrefSharedObjectStreamMembersFixture(5)
	xref, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), startXRef, XRefFileOptions{})
	if err != nil {
		t.Fatalf("ParseXRefChain() error = %v", err)
	}

	reservationEntered := make(chan struct{})
	allowPanic := make(chan struct{})
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{
		MaxDecodedObjectStreamBytes:           1024,
		MaxConcurrentDecodedObjectStreamBytes: 1024,
		ReserveDecodedBytes: func(int64) (func(), error) {
			close(reservationEntered)
			<-allowPanic
			panic("shared decoded reservation panic")
		},
	})
	if err != nil {
		t.Fatalf("NewObjectResolver() error = %v", err)
	}

	type resolveResult struct {
		object IndirectObject
		err    error
	}
	producer := make(chan any, 1)
	go func() {
		defer func() { producer <- recover() }()
		_, _ = resolver.Resolve(Reference{ObjectNumber: 5, Generation: 0})
	}()
	select {
	case <-reservationEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter decoded-byte reservation")
	}

	waiter := make(chan resolveResult, 1)
	go func() {
		object, resolveErr := resolver.Resolve(Reference{ObjectNumber: 6, Generation: 0})
		waiter <- resolveResult{object: object, err: resolveErr}
	}()
	deadline := time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[Reference{ObjectNumber: 10, Generation: 0}]
		joined := call != nil && call.refs == 2
		resolver.mu.Unlock()
		if joined {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("sibling member did not join the panicking shared decode")
		}
		time.Sleep(time.Millisecond)
	}
	close(allowPanic)

	select {
	case recovered := <-producer:
		if recovered != "shared decoded reservation panic" {
			t.Fatalf("producer panic = %v, want shared decoded reservation panic", recovered)
		}
	case <-time.After(time.Second):
		t.Fatal("producer did not propagate reservation panic")
	}

	select {
	case result := <-waiter:
		if result.err == nil || !strings.Contains(result.err.Error(), "decode panicked") {
			t.Fatalf("waiting member error = %v, want shared decode panic error", result.err)
		}
	case <-time.After(time.Second):
		t.Fatal("waiting member remained blocked after producer panic")
	}

	resolver.mu.Lock()
	remainingDecoded := len(resolver.decodedObjectStreams)
	remainingResolutions := len(resolver.inflight)
	resolver.mu.Unlock()
	if remainingDecoded != 0 {
		t.Fatalf("decoded object-stream calls after panic = %d, want 0", remainingDecoded)
	}
	if remainingResolutions != 0 {
		t.Fatalf("object resolution calls after panic = %d, want 0", remainingResolutions)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded object-stream budget after panic = %d, want 0", used)
	}
}

func TestObjectResolverSharedReleasePanicDoesNotBlockSiblingMember(t *testing.T) {
	data, startXRef := xrefSharedObjectStreamMembersFixture(5)
	xref, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), startXRef, XRefFileOptions{})
	if err != nil {
		t.Fatalf("ParseXRefChain() error = %v", err)
	}

	reservationEntered := make(chan struct{})
	allowReservation := make(chan struct{})
	var callbackMu sync.Mutex
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{
		MaxDecodedObjectStreamBytes:           1024,
		MaxConcurrentDecodedObjectStreamBytes: 1024,
		ReserveDecodedBytes: func(int64) (func(), error) {
			close(reservationEntered)
			<-allowReservation
			return func() {
				callbackMu.Lock()
				releaseCalls++
				callbackMu.Unlock()
				panic("shared decoded release panic")
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewObjectResolver() error = %v", err)
	}

	type resolveResult struct {
		object       IndirectObject
		err          error
		panicValue   any
		objectNumber uint32
	}
	results := make(chan resolveResult, 2)
	for _, objectNumber := range []uint32{5, 6} {
		go func(objectNumber uint32) {
			result := resolveResult{objectNumber: objectNumber}
			defer func() {
				result.panicValue = recover()
				results <- result
			}()
			result.object, result.err = resolver.Resolve(Reference{ObjectNumber: objectNumber, Generation: 0})
		}(objectNumber)
	}

	select {
	case <-reservationEntered:
	case <-time.After(time.Second):
		t.Fatal("first compressed member did not enter decoded-byte reservation")
	}
	deadline := time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[Reference{ObjectNumber: 10, Generation: 0}]
		joined := call != nil && call.refs == 2
		resolver.mu.Unlock()
		if joined {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second compressed member did not join the shared decoded payload")
		}
		time.Sleep(time.Millisecond)
	}
	close(allowReservation)

	gotResults := make(map[uint32]resolveResult, 2)
	for range 2 {
		select {
		case result := <-results:
			gotResults[result.objectNumber] = result
		case <-time.After(time.Second):
			t.Fatal("shared object-stream members did not finish after release panic")
		}
	}
	panicCount := 0
	successCount := 0
	for objectNumber, result := range gotResults {
		if result.panicValue != nil {
			panicCount++
			if result.panicValue != "shared decoded release panic" {
				t.Errorf("object %d panic = %v, want shared decoded release panic", objectNumber, result.panicValue)
			}
			continue
		}
		if result.err != nil {
			t.Errorf("object %d error = %v, want successful sibling resolution", objectNumber, result.err)
			continue
		}
		want := Number(42)
		if objectNumber == 6 {
			want = 84
		}
		if result.object.Value != want {
			t.Errorf("object %d value = %#v, want %#v", objectNumber, result.object.Value, want)
			continue
		}
		successCount++
	}
	if panicCount != 1 || successCount != 1 {
		t.Fatalf("member outcomes = (%d panics, %d successes), want (1, 1)", panicCount, successCount)
	}

	callbackMu.Lock()
	gotReleaseCalls := releaseCalls
	callbackMu.Unlock()
	if gotReleaseCalls != 1 {
		t.Fatalf("decoded-byte release callback calls = %d, want 1", gotReleaseCalls)
	}
	resolver.mu.Lock()
	remainingDecoded := len(resolver.decodedObjectStreams)
	remainingResolutions := len(resolver.inflight)
	resolver.mu.Unlock()
	if remainingDecoded != 0 {
		t.Fatalf("decoded object-stream calls after release panic = %d, want 0", remainingDecoded)
	}
	if remainingResolutions != 0 {
		t.Fatalf("object resolution calls after release panic = %d, want 0", remainingResolutions)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded object-stream budget after release panic = %d, want 0", used)
	}
}

func xrefObjectStreamRevisionFixture(memberHeader, memberValue string) ([]byte, uint64) {
	data := []byte("%PDF-1.7\n")
	oldObjectStreamOffset := len(data)
	oldMembers := []byte("5 0 42")
	oldObjectStream := fmt.Sprintf(
		"10 0 obj\n<< /Type /ObjStm /N 1 /First 4 /Length %d >>\nstream\n",
		len(oldMembers),
	)
	data = append(data, []byte(oldObjectStream)...)
	data = append(data, oldMembers...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	oldXRefOffset := len(data)
	records := []byte{
		0, 0, 0, 0, 0, 0xff, 0xff, // object 0: free-list head
		2, 0, 0, 0, 10, 0, 0, // object 5: compressed in object stream 10, index 0
		1, byte(oldObjectStreamOffset >> 24), byte(oldObjectStreamOffset >> 16), byte(oldObjectStreamOffset >> 8), byte(oldObjectStreamOffset), 0, 0, // object 10: old object stream
	}
	// The XRef stream's self-entry points to the indirect object header,
	// not to the stream payload after its dictionary.
	records = append(records,
		1, byte(oldXRefOffset>>24), byte(oldXRefOffset>>16), byte(oldXRefOffset>>8), byte(oldXRefOffset), 0, 0, // object 11: XRef stream
	)
	xrefStream := fmt.Sprintf(
		"11 0 obj\n<< /Type /XRef /Size 12 /W [1 4 2] /Index [0 1 5 1 10 2] /Length %d >>\nstream\n",
		len(records),
	)
	data = append(data, []byte(xrefStream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	newObjectStreamOffset := len(data)
	newMembers := []byte(memberHeader + memberValue)
	newObjectStream := fmt.Sprintf(
		"10 0 obj\n<< /Type /ObjStm /N 1 /First %d /Length %d >>\nstream\n",
		len(memberHeader), len(newMembers),
	)
	data = append(data, []byte(newObjectStream)...)
	data = append(data, newMembers...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	newXRefOffset := len(data)
	newXRef := fmt.Sprintf(
		"xref\n0 1\n0000000000 65535 f\n10 1\n%010d 00000 n\ntrailer << /Size 12 /Prev %d >>\nstartxref\n%d\n%%%%EOF\n",
		newObjectStreamOffset, oldXRefOffset, newXRefOffset,
	)
	data = append(data, []byte(newXRef)...)
	return data, uint64(newXRefOffset)
}

func xrefObjectStreamLatestOverrideFixture(kind XRefEntryKind) ([]byte, uint64) {
	data, previousOffset := xrefObjectStreamRevisionFixture("5 0 ", "99")
	var newestXRef string
	if kind == XRefInUse {
		objectOffset := len(data)
		data = append(data, []byte("5 0 obj\n77\nendobj\n")...)
		newestXRef = fmt.Sprintf(
			"xref\n0 1\n0000000000 65535 f\n5 1\n%010d 00000 n\ntrailer << /Size 12 /Prev %d >>\n",
			objectOffset, previousOffset,
		)
	} else {
		newestXRef = fmt.Sprintf(
			"xref\n0 1\n0000000005 65535 f\n5 1\n0000000000 00001 f\ntrailer << /Size 12 /Prev %d >>\n",
			previousOffset,
		)
	}
	newestOffset := len(data)
	newestXRef += fmt.Sprintf("startxref\n%d\n%%%%EOF\n", newestOffset)
	data = append(data, []byte(newestXRef)...)
	return data, uint64(newestOffset)
}

func TestParseXRefChainCompressedMemberTransitionsToDirectOrFree(t *testing.T) {
	tests := []struct {
		name           string
		kind           XRefEntryKind
		wantValue      Number
		wantResolveErr string
	}{
		{name: "compressed to direct in-use", kind: XRefInUse, wantValue: Number(77)},
		{name: "compressed to free", kind: XRefFree, wantResolveErr: "is free"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, newestOffset := xrefObjectStreamLatestOverrideFixture(tc.kind)
			merged, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), newestOffset, XRefFileOptions{})
			if err != nil {
				t.Fatalf("ParseXRefChain() error = %v", err)
			}
			entry, ok := merged.Entries[5]
			if !ok || entry.Kind != tc.kind {
				t.Fatalf("merged object 5 entry = %#v, present=%v; want kind %v", entry, ok, tc.kind)
			}
			resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), merged, ResolverOptions{})
			if err != nil {
				t.Fatalf("NewObjectResolver() error = %v", err)
			}
			resolved, err := resolver.Resolve(Reference{ObjectNumber: 5, Generation: 0})
			if tc.wantResolveErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantResolveErr) {
					t.Fatalf("Resolve(object 5) error = %v, want substring %q", err, tc.wantResolveErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Resolve(object 5) error = %v", err)
			}
			if resolved.Value != tc.wantValue {
				t.Fatalf("resolved object 5 = %#v, want %#v", resolved.Value, tc.wantValue)
			}
		})
	}
}

func xrefObjectStreamContainerTransitionFixture(free bool) ([]byte, uint64) {
	data, previousOffset := xrefObjectStreamRevisionFixture("5 0 ", "99")
	var newestXRef string
	if free {
		newestXRef = fmt.Sprintf(
			"xref\n0 1\n%010d 65535 f\n10 1\n0000000000 00001 f\ntrailer << /Size 12 /Prev %d >>\n",
			10, previousOffset,
		)
	} else {
		containerOffset := len(data)
		data = append(data, []byte("10 0 obj\n<< /Type /Example >>\nendobj\n")...)
		newestXRef = fmt.Sprintf(
			"xref\n0 1\n0000000000 65535 f\n10 1\n%010d 00000 n\ntrailer << /Size 12 /Prev %d >>\n",
			containerOffset, previousOffset,
		)
	}
	newestOffset := len(data)
	newestXRef += fmt.Sprintf("startxref\n%d\n%%%%EOF\n", newestOffset)
	data = append(data, []byte(newestXRef)...)
	return data, uint64(newestOffset)
}

func TestParseXRefChainRejectsInheritedCompressedMemberWhenContainerIsReusedAtNonZeroGeneration(t *testing.T) {
	data, previousOffset := xrefObjectStreamRevisionFixture("5 0 ", "99")
	containerOffset := len(data)
	data = append(data, []byte("10 1 obj\n<< /Type /Example >>\nendobj\n")...)
	newestOffset := len(data)
	newestXRef := fmt.Sprintf(
		"xref\n0 1\n0000000000 65535 f\n10 1\n%010d 00001 n\ntrailer << /Size 12 /Prev %d >>\nstartxref\n%d\n%%%%EOF\n",
		containerOffset, previousOffset, newestOffset,
	)
	data = append(data, []byte(newestXRef)...)

	merged, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(newestOffset), XRefFileOptions{})
	if err != nil {
		t.Fatalf("ParseXRefChain() error = %v", err)
	}
	memberEntry, ok := merged.Entries[5]
	if !ok || memberEntry.Kind != XRefCompressed || memberEntry.ObjectStream != 10 {
		t.Fatalf("inherited compressed member entry = %#v, present=%v", memberEntry, ok)
	}
	containerEntry, ok := merged.Entries[10]
	if !ok || containerEntry.Kind != XRefInUse || containerEntry.Generation != 1 {
		t.Fatalf("reused object-stream container entry = %#v, present=%v; want in-use generation 1", containerEntry, ok)
	}

	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), merged, ResolverOptions{})
	if err != nil {
		t.Fatalf("NewObjectResolver() error = %v", err)
	}
	_, err = resolver.Resolve(Reference{ObjectNumber: 5, Generation: 0})
	if err == nil || !strings.Contains(err.Error(), "object stream 10 must have generation zero") {
		t.Fatalf("Resolve(inherited compressed member) error = %v, want non-zero container generation rejection", err)
	}
}

func TestParseXRefChainRejectsInheritedCompressedMemberWhenContainerIsUnavailable(t *testing.T) {
	tests := []struct {
		name string
		free bool
		want string
	}{
		{name: "container freed", free: true, want: "object stream 10 is not a normal in-use object"},
		{name: "container number reused by ordinary object", want: "object stream 10 is not a stream"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, newestOffset := xrefObjectStreamContainerTransitionFixture(tc.free)
			merged, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), newestOffset, XRefFileOptions{})
			if err != nil {
				t.Fatalf("ParseXRefChain() error = %v", err)
			}
			memberEntry, ok := merged.Entries[5]
			if !ok || memberEntry.Kind != XRefCompressed || memberEntry.ObjectStream != 10 {
				t.Fatalf("inherited compressed member entry = %#v, present=%v", memberEntry, ok)
			}
			containerEntry, ok := merged.Entries[10]
			if !ok {
				t.Fatal("latest container entry is missing")
			}
			if tc.free && containerEntry.Kind != XRefFree {
				t.Fatalf("container entry = %#v, want free", containerEntry)
			}
			if !tc.free && containerEntry.Kind != XRefInUse {
				t.Fatalf("reused container entry = %#v, want in-use", containerEntry)
			}
			resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), merged, ResolverOptions{})
			if err != nil {
				t.Fatalf("NewObjectResolver() error = %v", err)
			}
			if _, err := resolver.Resolve(Reference{ObjectNumber: 5, Generation: 0}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Resolve(inherited compressed member) error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestParseXRefChainResolvesInheritedCompressedMemberFromLatestObjectStream(t *testing.T) {
	tests := []struct {
		name           string
		memberHeader   string
		memberValue    string
		wantValue      Number
		wantResolveErr string
	}{
		{
			name:         "same member identity with updated value",
			memberHeader: "5 0 ",
			memberValue:  "99",
			wantValue:    Number(99),
		},
		{
			name:           "member identity changed at inherited index",
			memberHeader:   "6 0 ",
			memberValue:    "99",
			wantResolveErr: "contains object 6, want 5",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, newestOffset := xrefObjectStreamRevisionFixture(tc.memberHeader, tc.memberValue)
			merged, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), newestOffset, XRefFileOptions{})
			if err != nil {
				t.Fatalf("ParseXRefChain() error = %v", err)
			}
			memberEntry, ok := merged.Entries[5]
			if !ok || memberEntry.Kind != XRefCompressed || memberEntry.ObjectStream != 10 || memberEntry.ObjectStreamIndex != 0 {
				t.Fatalf("inherited compressed entry = %#v, present=%v", memberEntry, ok)
			}
			containerEntry, ok := merged.Entries[10]
			if !ok || containerEntry.Kind != XRefInUse || containerEntry.Generation != 0 {
				t.Fatalf("latest object-stream entry = %#v, present=%v", containerEntry, ok)
			}

			resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), merged, ResolverOptions{})
			if err != nil {
				t.Fatalf("NewObjectResolver() error = %v", err)
			}
			resolved, err := resolver.Resolve(Reference{ObjectNumber: 5, Generation: 0})
			if tc.wantResolveErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantResolveErr) {
					t.Fatalf("Resolve(inherited member) error = %v, want %q", err, tc.wantResolveErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Resolve(inherited member) error = %v", err)
			}
			if resolved.Value != tc.wantValue {
				t.Fatalf("inherited member value = %#v, want %#v", resolved.Value, tc.wantValue)
			}
		})
	}
}

func TestObjectResolverReadCompressedObjectChecksCancellationBeforePublication(t *testing.T) {
	data, startXRef := xrefSharedObjectStreamMembersFixture(5)
	newResolver := func(t *testing.T) (*ObjectResolver, XRefEntry) {
		t.Helper()
		xref, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), startXRef, XRefFileOptions{})
		if err != nil {
			t.Fatalf("ParseXRefChain() error = %v", err)
		}
		entry, ok := xref.Entries[5]
		if !ok || entry.Kind != XRefCompressed {
			t.Fatalf("compressed member entry = %#v, present=%v", entry, ok)
		}
		resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{
			MaxDecodedObjectStreamBytes:          1024,
			MaxConcurrentDecodedObjectStreamBytes: 1024,
		})
		if err != nil {
			t.Fatalf("NewObjectResolver() error = %v", err)
		}
		return resolver, entry
	}

	baselineResolver, entry := newResolver(t)
	baselineCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: int(^uint(0) >> 1)}
	object, _, err := baselineResolver.readCompressedObject(baselineCtx, Reference{ObjectNumber: 5}, entry)
	if err != nil {
		t.Fatalf("baseline readCompressedObject: %v", err)
	}
	if object.ObjectNumber != 5 || object.Generation != 0 || object.Value != Number(42) {
		t.Fatalf("baseline compressed object = %#v, want object 5 generation 0 value 42", object)
	}
	baselineResolver.mu.Lock()
	baselineCalls := len(baselineResolver.decodedObjectStreams)
	baselineResolver.mu.Unlock()
	if baselineCalls != 0 {
		t.Fatalf("baseline decoded object-stream calls after release = %d, want 0", baselineCalls)
	}

	canceledResolver, canceledEntry := newResolver(t)
	canceledCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: baselineCtx.checks}
	object, _, err = canceledResolver.readCompressedObject(canceledCtx, Reference{ObjectNumber: 5}, canceledEntry)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("readCompressedObject error = %v, want context.Canceled at final publication check", err)
	}
	if object.ObjectNumber != 0 || object.Value != nil {
		t.Fatalf("readCompressedObject returned partial object %#v after cancellation", object)
	}
	if canceledCtx.checks != canceledCtx.cancelAt {
		t.Fatalf("context checks = %d, want exact final check %d", canceledCtx.checks, canceledCtx.cancelAt)
	}
	canceledResolver.decodedObjectStreamBudget.mu.Lock()
	used, waiters := canceledResolver.decodedObjectStreamBudget.used, len(canceledResolver.decodedObjectStreamBudget.waiters)
	canceledResolver.decodedObjectStreamBudget.mu.Unlock()
	canceledResolver.mu.Lock()
	remainingCalls := len(canceledResolver.decodedObjectStreams)
	canceledResolver.mu.Unlock()
	if used != 0 || waiters != 0 || remainingCalls != 0 {
		t.Fatalf("resources after canceled compressed-object publication = (%d bytes, %d waiters, %d calls), want (0, 0, 0)", used, waiters, remainingCalls)
	}
}
