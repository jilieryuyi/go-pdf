package syntax

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseIndirectStreamUsesDeclaredLength(t *testing.T) {
	payload := []byte{'A', 0, 'B', ' ', 'e', 'n', 'd', 's', 't', 'r', 'e', 'a', 'm', 0xff}
	src := []byte(fmt.Sprintf("7 0 obj\n<< /Length %d >>\nstream\r\n", len(payload)))
	src = append(src, payload...)
	src = append(src, []byte("\r\nendstream\nendobj")...)
	got, err := ParseIndirectObject(src, ParserOptions{})
	if err != nil {
		t.Fatal(err)
	}
	stream, ok := got.Value.(Stream)
	if !ok {
		t.Fatalf("value type = %T", got.Value)
	}
	if string(stream.Data) != string(payload) {
		t.Fatalf("stream bytes = %v, want %v", stream.Data, payload)
	}
	if string(stream.Data[4:13]) != "endstream" {
		t.Fatalf("test payload did not retain embedded endstream marker: %q", stream.Data)
	}
	if stream.DataOffset <= got.Offset || got.End <= stream.DataOffset {
		t.Fatalf("invalid source offsets: %#v", got)
	}
}

func TestParseStreamLengthAndBoundaryFailures(t *testing.T) {
	cases := []string{
		"1 0 obj << /Length 3 >> stream\nabcX\nendstream endobj",
		"1 0 obj << /Length -1 >>\nstream\nabc\nendstream endobj",
		"1 0 obj << /Length 3 0 R >>\nstream\nabc\nendstream endobj",
		"1 0 obj << /Length 999 >>\nstream\nabc\nendstream endobj",
		"1 0 obj << /Length 3 >>\nstream\nabc\nendstreamX endobj",
	}
	for _, src := range cases {
		if _, err := ParseIndirectObject([]byte(src), ParserOptions{MaxStreamBytes: 32}); err == nil {
			t.Errorf("expected stream error for %q", src)
		}
	}
}

func TestParseStreamEnforcesConfiguredLimit(t *testing.T) {
	src := []byte("1 0 obj << /Length 4 >>\nstream\ndata\nendstream endobj")
	if _, err := ParseIndirectObject(src, ParserOptions{MaxStreamBytes: 3}); err == nil {
		t.Fatal("expected stream byte budget error")
	}
}

func TestParseStreamLengthRejectsRoundedIntegerBudgetByErrorsIs(t *testing.T) {
	// On 64-bit platforms these values are exactly representable as float64,
	// while converting the configured integer budget to float64 rounds it up.
	const budget int64 = 9007199254740995
	const declared int64 = 9007199254740996
	if int64(^uint(0)>>1) < declared {
		t.Skip("requires an int type wide enough for the test values")
	}
	src := []byte(fmt.Sprintf("1 0 obj << /Length %d >>\nstream\nx", declared))
	_, err := ParseIndirectObject(src, ParserOptions{MaxStreamBytes: int(budget)})
	if !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("parse error = %v, want ErrResourceLimit", err)
	}
}

func TestObjectResolverSupportsIndirectStreamLength(t *testing.T) {
	payload := []byte("stream payload with endstream inside: endstream!")
	lengthObject := fmt.Sprintf("8 0 obj %d endobj\n", len(payload))
	streamObject := fmt.Sprintf("7 0 obj\n<< /Length 8 0 R >>\nstream\n%s\nendstream\nendobj\n", payload)
	data := []byte(lengthObject + streamObject)
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: uint64(len(lengthObject))},
		8: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{})
	if err != nil { t.Fatal(err) }
	got, err := resolver.Resolve(Reference{ObjectNumber: 7})
	if err != nil { t.Fatal(err) }
	stream, ok := got.Value.(Stream)
	if !ok { t.Fatalf("resolved value type = %T", got.Value) }
	if !bytes.Equal(stream.Data, payload) { t.Fatalf("stream data = %q, want %q", stream.Data, payload) }
	if stream.DataOffset != len(lengthObject)+strings.Index(streamObject, string(payload)) { t.Fatalf("stream data offset = %d", stream.DataOffset) }
}

func TestObjectResolverRejectsNonNumericIndirectStreamLength(t *testing.T) {
	lengthObject := "8 0 obj (not a number) endobj\n"
	streamObject := "7 0 obj << /Length 8 0 R >> stream\nabc\nendstream endobj"
	data := []byte(lengthObject + streamObject)
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: uint64(len(lengthObject))},
		8: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{})
	if err != nil { t.Fatal(err) }
	if _, err := resolver.Resolve(Reference{ObjectNumber: 7}); err == nil || !strings.Contains(err.Error(), "must resolve to an integer") { t.Fatalf("resolve error = %v", err) }
}

func TestParseStreamRejectsFractionalLengthRoundedToInteger(t *testing.T) {
	src := []byte("1 0 obj << /Length 1.00000000000000001 >>\nstream\nx\nendstream endobj")
	if _, err := ParseIndirectObject(src, ParserOptions{}); err == nil || !strings.Contains(err.Error(), "exact non-negative integer") {
		t.Fatalf("ParseIndirectObject error = %v, want exact /Length token rejection", err)
	}
}

func TestObjectResolverRejectsFractionalIndirectLengthRoundedToInteger(t *testing.T) {
	lengthObject := "8 0 obj 1.00000000000000001 endobj\n"
	streamObject := "7 0 obj << /Length 8 0 R >> stream\nx\nendstream endobj"
	data := []byte(lengthObject + streamObject)
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: uint64(len(lengthObject))},
		8: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{})
	if err != nil { t.Fatal(err) }
	if _, err := resolver.Resolve(Reference{ObjectNumber: 7}); err == nil || !strings.Contains(err.Error(), "must resolve to an integer") {
		t.Fatalf("Resolve error = %v, want exact indirect /Length token rejection", err)
	}
}

func TestParseStreamLengthRejectsFloat64IntBoundaryBeforeConversion(t *testing.T) {
	// float64(MaxInt) rounds to 2^63 on 64-bit platforms. Converting this
	// declared length directly to int can therefore wrap to a negative value.
	src := []byte("1 0 obj << /Length 9223372036854775808 >>\nstream\nx")
	_, err := ParseIndirectObject(src, ParserOptions{MaxStreamBytes: int(^uint(0) >> 1)})
	if err == nil {
		t.Fatal("expected oversized stream length to be rejected before int conversion")
	}
}


func TestParsedStreamOwnershipSeparatesMetadataFromSourceWindow(t *testing.T) {
	source := []byte("1 0 obj\n<< /Length 4 /Filter /FlateDecode >>\nstream\nDATA\nendstream\nendobj")
	got, err := ParseIndirectObject(source, ParserOptions{})
	if err != nil {
		t.Fatal(err)
	}
	stream, ok := got.Value.(Stream)
	if !ok {
		t.Fatalf("value type = %T", got.Value)
	}

	filterOffset := bytes.Index(source, []byte("FlateDecode"))
	lengthOffset := bytes.Index(source, []byte("4"))
	payloadOffset := bytes.Index(source, []byte("DATA"))
	if filterOffset < 0 || lengthOffset < 0 || payloadOffset < 0 {
		t.Fatal("test source is missing an expected token")
	}

	// Parsed stream data intentionally aliases the caller's input, but decoded
	// dictionary values and retained token spellings must own their bytes.
	source[filterOffset] = 'X'
	source[lengthOffset] = '9'
	source[payloadOffset] = 'X'

	filter, ok := stream.Dictionary["Filter"].(Name)
	if !ok || string(filter) != "FlateDecode" {
		t.Fatalf("Filter = %q (%T), want detached /FlateDecode name", filter, stream.Dictionary["Filter"])
	}
	if token := stream.IntegerTokens["Length"]; string(token.Raw) != "4" {
		t.Fatalf("Length token raw = %q, want detached 4", token.Raw)
	}
	if string(stream.Data) != "XATA" {
		t.Fatalf("stream data = %q, want source-alias observation XATA", stream.Data)
	}
}

func TestObjectResolverStreamDataDoesNotAliasSourceBuffer(t *testing.T) {
	source := []byte("1 0 obj\n<< /Length 4 >>\nstream\nDATA\nendstream\nendobj")
	resolver, err := NewObjectResolver(bytes.NewReader(source), int64(len(source)), XRefTable{
		Entries: map[uint32]XRefEntry{
			1: {Kind: XRefInUse, Offset: 0},
		},
	}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	got, err := resolver.Resolve(Reference{ObjectNumber: 1})
	if err != nil {
		t.Fatal(err)
	}
	stream, ok := got.Value.(Stream)
	if !ok {
		t.Fatalf("value type = %T", got.Value)
	}
	payloadOffset := bytes.Index(source, []byte("DATA"))
	if payloadOffset < 0 {
		t.Fatal("test source is missing stream payload")
	}
	source[payloadOffset] = 'X'
	if string(stream.Data) != "DATA" {
		t.Fatalf("resolved stream data changed with source buffer: %q", stream.Data)
	}
}


func TestObjectResolverStreamDataLeaseSurvivesClose(t *testing.T) {
	source := []byte("1 0 obj\n<< /Length 4 >>\nstream\nDATA\nendstream\nendobj")
	var admitted, released uint64
	resolver, err := NewObjectResolver(bytes.NewReader(source), int64(len(source)), XRefTable{
		Entries: map[uint32]XRefEntry{
			1: {Kind: XRefInUse, Offset: 0},
		},
	}, ResolverOptions{
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted += units
			return func() { released += units }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	got, release, err := resolver.ResolveWithLease(Reference{ObjectNumber: 1})
	if err != nil {
		t.Fatal(err)
	}
	if release == nil {
		t.Fatal("successful stream resolution returned nil lease")
	}
	stream, ok := got.Value.(Stream)
	if !ok {
		release()
		t.Fatalf("value type = %T", got.Value)
	}
	if string(stream.Data) != "DATA" {
		release()
		t.Fatalf("stream data = %q, want DATA", stream.Data)
	}
	if admitted == released {
		release()
		t.Fatal("stream parser allocations were not retained before Close")
	}

	if err := resolver.Close(); err != nil {
		release()
		t.Fatalf("Close resolver: %v", err)
	}
	if admitted == released {
		release()
		t.Fatal("Close released stream parser allocations despite caller lease")
	}
	if string(stream.Data) != "DATA" {
		release()
		t.Fatalf("stream data after Close = %q, want DATA", stream.Data)
	}

	release()
	release()
	if admitted != released {
		t.Fatalf("parser allocation units after idempotent release: admitted=%d released=%d", admitted, released)
	}
}


// TestObjectResolverConcurrentStreamLeasesSurviveEvictionAndClose verifies
// that independently delivered Stream leases keep the same parsed object alive
// while its cache owner is evicted and the resolver is closed.
func TestObjectResolverConcurrentStreamLeasesSurviveEvictionAndClose(t *testing.T) {
	streamObject := []byte("1 0 obj\n<< /Length 4 >>\nstream\nDATA\nendstream\nendobj\n")
	secondObject := []byte("2 0 obj null endobj")
	source := append(append([]byte(nil), streamObject...), secondObject...)
	started := make(chan struct{})
	unblock := make(chan struct{})
	var startOnce sync.Once
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		startOnce.Do(func() {
			close(started)
			<-unblock
		})
		return bytes.NewReader(source).ReadAt(p, off)
	})

	var admitted, released atomic.Uint64
	resolver, err := NewObjectResolver(reader, int64(len(source)), XRefTable{
		Entries: map[uint32]XRefEntry{
			1: {Kind: XRefInUse, Offset: 0},
			2: {Kind: XRefInUse, Offset: uint64(len(streamObject))},
		},
	}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted.Add(units)
			return func() { released.Add(units) }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		object  IndirectObject
		release func()
		err     error
	}
	producerResult := make(chan result, 1)
	go func() {
		object, release, resolveErr := resolver.ResolveContextWithLease(context.Background(), Reference{ObjectNumber: 1})
		producerResult <- result{object: object, release: release, err: resolveErr}
	}()
	<-started

	waiterResults := []chan result{make(chan result, 1), make(chan result, 1)}
	for _, resultChannel := range waiterResults {
		go func(ch chan result) {
			object, release, resolveErr := resolver.ResolveContextWithLease(context.Background(), Reference{ObjectNumber: 1})
			ch <- result{object: object, release: release, err: resolveErr}
		}(resultChannel)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.inflight[Reference{ObjectNumber: 1}]
		waiters := 0
		if call != nil {
			waiters = call.waiters
		}
		resolver.mu.Unlock()
		if waiters == len(waiterResults) {
			break
		}
		if time.Now().After(deadline) {
			close(unblock)
			t.Fatal("concurrent stream waiters did not join the in-flight producer")
		}
		time.Sleep(time.Millisecond)
	}

	close(unblock)
	producer := <-producerResult
	if producer.err != nil || producer.release == nil {
		t.Fatalf("producer result: release=%v err=%v", producer.release != nil, producer.err)
	}
	waiters := make([]result, 0, len(waiterResults))
	for _, resultChannel := range waiterResults {
		waiter := <-resultChannel
		if waiter.err != nil || waiter.release == nil {
			if waiter.release != nil {
				waiter.release()
			}
			producer.release()
			t.Fatalf("waiter result: release=%v err=%v", waiter.release != nil, waiter.err)
		}
		waiters = append(waiters, waiter)
	}

	for i, resolved := range append([]result{producer}, waiters...) {
		stream, ok := resolved.object.Value.(Stream)
		if !ok {
			for _, waiter := range waiters {
				waiter.release()
			}
			producer.release()
			t.Fatalf("lease %d value type = %T, want Stream", i, resolved.object.Value)
		}
		if string(stream.Data) != "DATA" {
			for _, waiter := range waiters {
				waiter.release()
			}
			producer.release()
			t.Fatalf("lease %d stream data = %q, want DATA", i, stream.Data)
		}
	}

	if _, err := resolver.Resolve(Reference{ObjectNumber: 2}); err != nil {
		for _, waiter := range waiters {
			waiter.release()
		}
		producer.release()
		t.Fatalf("resolve second object to evict Stream: %v", err)
	}
	if got := resolver.CachedObjects(); got != 1 {
		t.Fatalf("cached objects after eviction = %d, want 1", got)
	}
	if err := resolver.Close(); err != nil {
		for _, waiter := range waiters {
			waiter.release()
		}
		producer.release()
		t.Fatalf("Close resolver: %v", err)
	}

	if admitted.Load() == released.Load() {
		t.Fatal("cache eviction and Close released parser allocations while caller leases remain")
	}
	for i, resolved := range append([]result{producer}, waiters...) {
		stream := resolved.object.Value.(Stream)
		if string(stream.Data) != "DATA" {
			t.Fatalf("stream data for lease %d after eviction and Close = %q, want DATA", i, stream.Data)
		}
	}

	producer.release()
	if admitted.Load() == released.Load() {
		t.Fatal("producer release reclaimed Stream allocations while waiter leases remain")
	}
	waiters[0].release()
	waiters[0].release()
	if admitted.Load() == released.Load() {
		t.Fatal("one remaining waiter lease did not retain Stream allocations")
	}
	waiters[1].release()
	if gotAdmitted, gotReleased := admitted.Load(), released.Load(); gotAdmitted != gotReleased {
		t.Fatalf("parser allocation accounting after final waiter release: admitted=%d released=%d", gotAdmitted, gotReleased)
	}
}


// TestObjectResolverIndirectLengthStreamLeaseSurvivesClose verifies that
// parser allocations made while resolving an indirect /Length reference are
// charged to the outer Stream lease and remain alive after resolver Close.
func TestObjectResolverIndirectLengthStreamLeaseSurvivesClose(t *testing.T) {
	lengthObject := []byte("8 0 obj 4 endobj\n")
	streamObject := []byte("7 0 obj\n<< /Length 8 0 R >>\nstream\nDATA\nendstream\nendobj")
	source := append(append([]byte(nil), lengthObject...), streamObject...)
	var admitted, released atomic.Uint64
	resolver, err := NewObjectResolver(bytes.NewReader(source), int64(len(source)), XRefTable{
		Entries: map[uint32]XRefEntry{
			7: {Kind: XRefInUse, Offset: uint64(len(lengthObject))},
			8: {Kind: XRefInUse, Offset: 0},
		},
	}, ResolverOptions{
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted.Add(units)
			return func() { released.Add(units) }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	object, release, err := resolver.ResolveContextWithLease(context.Background(), Reference{ObjectNumber: 7})
	if err != nil {
		t.Fatalf("resolve Stream with indirect /Length lease: %v", err)
	}
	if release == nil {
		t.Fatal("successful Stream resolution returned a nil caller lease")
	}
	stream, ok := object.Value.(Stream)
	if !ok {
		release()
		t.Fatalf("resolved value type = %T, want Stream", object.Value)
	}
	if string(stream.Data) != "DATA" {
		release()
		t.Fatalf("resolved Stream.Data = %q, want DATA", stream.Data)
	}
	if admitted.Load() == 0 {
		release()
		t.Fatal("indirect-length Stream resolution did not reserve parser allocations")
	}
	if released.Load() == admitted.Load() {
		release()
		t.Fatal("parser allocations were released before caller lease completion")
	}

	if err := resolver.Close(); err != nil {
		release()
		t.Fatalf("Close resolver with active indirect-length Stream lease: %v", err)
	}
	if released.Load() == admitted.Load() {
		release()
		t.Fatal("Close released parser allocations still owned by the caller lease")
	}
	if string(stream.Data) != "DATA" {
		release()
		t.Fatalf("Stream.Data after Close = %q, want DATA", stream.Data)
	}

	release()
	release()
	if gotAdmitted, gotReleased := admitted.Load(), released.Load(); gotAdmitted != gotReleased {
		t.Fatalf("parser allocation accounting after caller release: admitted=%d released=%d", gotAdmitted, gotReleased)
	}
}


type panicOnSecondReadAt struct {
	reader *bytes.Reader
	reads  int
}

func (r *panicOnSecondReadAt) ReadAt(p []byte, off int64) (int, error) {
	r.reads++
	if r.reads == 2 {
		panic("injected indirect stream length ReaderAt panic")
	}
	return r.reader.ReadAt(p, off)
}

// TestObjectResolverIndirectLengthReaderAtPanicReleasesNestedAndOuterLeases
// verifies that a panic during the nested /Length read settles both its
// independent read-window lease and the outer Stream parser-allocation lease.
func TestObjectResolverIndirectLengthReaderAtPanicReleasesNestedAndOuterLeases(t *testing.T) {
	lengthObject := []byte("8 0 obj 4 endobj\n")
	streamObject := []byte("7 0 obj\n<< /Length 8 0 R >>\nstream\nDATA\nendstream\nendobj")
	source := append(append([]byte(nil), lengthObject...), streamObject...)
	reader := &panicOnSecondReadAt{reader: bytes.NewReader(source)}
	var admitted, released atomic.Uint64
	var readAdmissions, readReleases atomic.Int64
	resolver, err := NewObjectResolver(reader, int64(len(source)), XRefTable{
		Entries: map[uint32]XRefEntry{
			7: {Kind: XRefInUse, Offset: uint64(len(lengthObject))},
			8: {Kind: XRefInUse, Offset: 0},
		},
	}, ResolverOptions{
		ReserveReadBytes: func(int64) (func(), error) {
			readAdmissions.Add(1)
			return func() { readReleases.Add(1) }, nil
		},
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted.Add(units)
			return func() { released.Add(units) }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _, _ = resolver.readObject(context.Background(), Reference{ObjectNumber: 7}, uint64(len(lengthObject)))
	}()
	if recovered != "injected indirect stream length ReaderAt panic" {
		t.Fatalf("readObject panic = %v, want injected nested ReaderAt panic", recovered)
	}
	if reader.reads != 2 {
		t.Fatalf("ReaderAt calls = %d, want outer Stream read and nested /Length read", reader.reads)
	}
	if gotAdmissions, gotReleases := readAdmissions.Load(), readReleases.Load(); gotAdmissions != 2 || gotReleases != gotAdmissions {
		t.Fatalf("read-window leases: admitted=%d released=%d, want (2, 2)", gotAdmissions, gotReleases)
	}
	if gotAdmitted, gotReleased := admitted.Load(), released.Load(); gotAdmitted == 0 || gotReleased != gotAdmitted {
		t.Fatalf("parser allocation leases: admitted=%d released=%d, want equal non-zero totals", gotAdmitted, gotAdmitted)
	}
	resolver.readBudget.mu.Lock()
	used, waiters := resolver.readBudget.used, len(resolver.readBudget.waiters)
	resolver.readBudget.mu.Unlock()
	if used != 0 || waiters != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("resources after nested ReaderAt panic = (%d bytes, %d waiters, %d slots), want (0, 0, 0)", used, waiters, len(resolver.readSlots))
	}
}


// TestObjectResolverIndirectLengthReaderAtPanicPreservesPanicWhenReadReleasePanics
// verifies that external read-reservation release panics cannot replace the
// original nested ReaderAt panic or prevent outer and parser lease cleanup.
func TestObjectResolverIndirectLengthReaderAtPanicPreservesPanicWhenReadReleasePanics(t *testing.T) {
	lengthObject := []byte("8 0 obj 4 endobj\n")
	streamObject := []byte("7 0 obj\n<< /Length 8 0 R >>\nstream\nDATA\nendstream\nendobj")
	source := append(append([]byte(nil), lengthObject...), streamObject...)
	reader := &panicOnSecondReadAt{reader: bytes.NewReader(source)}
	var admitted, released atomic.Uint64
	var readAdmissions, readReleaseAttempts atomic.Int64
	resolver, err := NewObjectResolver(reader, int64(len(source)), XRefTable{
		Entries: map[uint32]XRefEntry{
			7: {Kind: XRefInUse, Offset: uint64(len(lengthObject))},
			8: {Kind: XRefInUse, Offset: 0},
		},
	}, ResolverOptions{
		ReserveReadBytes: func(int64) (func(), error) {
			readAdmissions.Add(1)
			return func() {
				readReleaseAttempts.Add(1)
				panic("injected read reservation release panic")
			}, nil
		},
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted.Add(units)
			return func() { released.Add(units) }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _, _ = resolver.readObject(context.Background(), Reference{ObjectNumber: 7}, uint64(len(lengthObject)))
	}()
	if recovered != "injected indirect stream length ReaderAt panic" {
		t.Fatalf("readObject panic = %v, want original nested ReaderAt panic", recovered)
	}
	if reader.reads != 2 {
		t.Fatalf("ReaderAt calls = %d, want outer Stream read and nested /Length read", reader.reads)
	}
	if gotAdmissions, gotReleases := readAdmissions.Load(), readReleaseAttempts.Load(); gotAdmissions != 2 || gotReleases != gotAdmissions {
		t.Fatalf("read-window reservation callbacks: admitted=%d release attempts=%d, want (2, 2)", gotAdmissions, gotAdmissions)
	}
	if gotAdmitted, gotReleased := admitted.Load(), released.Load(); gotAdmitted == 0 || gotReleased != gotAdmitted {
		t.Fatalf("parser allocation leases: admitted=%d released=%d, want equal non-zero totals", gotAdmitted, gotAdmitted)
	}
	resolver.readBudget.mu.Lock()
	used, waiters := resolver.readBudget.used, len(resolver.readBudget.waiters)
	resolver.readBudget.mu.Unlock()
	if used != 0 || waiters != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("resources after nested ReaderAt and release panics = (%d bytes, %d waiters, %d slots), want (0, 0, 0)", used, waiters, len(resolver.readSlots))
	}
}
