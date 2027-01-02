package syntax

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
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
	object := []byte(fmt.Sprintf("10 0 obj\n<< /Type /ObjStm /N 2 /First 8 /Length %d%s >>\nstream\n", len(memberData), filter))
	object = append(object, memberData...)
	object = append(object, []byte("\nendstream\nendobj")...)
	return object, XRefTable{Entries: map[uint32]XRefEntry{
		10: {Kind: XRefInUse, Offset: 0, Generation: 0},
		5:  {Kind: XRefCompressed, ObjectStream: 10, ObjectStreamIndex: 0},
		6:  {Kind: XRefCompressed, ObjectStream: 10, ObjectStreamIndex: 1},
	}}
}

func TestParseObjectStreamDecodedContextHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	stream := Stream{
		Dictionary: Dictionary{
			"Type":  Name("ObjStm"),
			"N":     Number(1),
			"First": Number(4),
		},
		Data: []byte("5 0 42"),
	}
	_, err := parseObjectStreamDecodedContext(ctx, stream, []byte("5 0 42"), 5, 0, ObjectStreamOptions{MaxDecodedBytes: 64})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("parseObjectStreamDecodedContext error = %v, want context.Canceled", err)
	}
}

func TestObjectStreamHeaderRequiresExactIntegerTokens(t *testing.T) {
	for _, tc := range []struct {
		name      string
		header    string
		wantError string
	}{
		{
			name:      "member number fraction rounds to integer",
			header:    "5.00000000000000001 0 ",
			wantError: "invalid object stream member number",
		},
		{
			name:      "member offset fraction rounds to zero",
			header:    "5 0.0000000000000000000000000000000000000001 ",
			wantError: "invalid object stream member offset",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decoded := []byte(tc.header + "42")
			stream := Stream{
				Dictionary: Dictionary{
					"Type":  Name("ObjStm"),
					"N":     Number(1),
					"First": Number(len(tc.header)),
				},
				Data: decoded,
			}
			_, err := parseObjectStreamDecoded(stream, decoded, 5, 0, ObjectStreamOptions{MaxDecodedBytes: 64})
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("parse object-stream header error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

func TestObjectStreamHeaderBoundsIntegerTokenLength(t *testing.T) {
	// A header integer needs at most ten decimal digits for uint32. Permit a
	// room for extended-precision spellings used by exact-integer validation,
	// but never inherit a much larger general parser token limit here.
	header := strings.Repeat("0", maxObjectStreamHeaderTokenBytes) + "5 0 "
	decoded := []byte(header + "42")
	stream := Stream{Dictionary: Dictionary{
		"Type":  Name("ObjStm"),
		"N":     Number(1),
		"First": Number(len(header)),
	}}

	_, err := parseObjectStreamHeaderContext(
		context.Background(),
		stream,
		decoded,
		ObjectStreamOptions{Parser: ParserOptions{Lexer: LexerOptions{MaxTokenBytes: 1 << 20}}},
	)
	if err == nil || !strings.Contains(err.Error(), "token exceeds limit") {
		t.Fatalf("parseObjectStreamHeaderContext() error = %v, want token-length limit error", err)
	}
}

func TestObjectStreamDecodeParmsPredictorRequiresExactIntegerToken(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte("5 0 42")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name        string
		decodeParms string
		wantError   bool
	}{
		{name: "integer", decodeParms: "<< /Predictor 1 >>"},
		{name: "fraction rounds to one", decodeParms: "<< /Predictor 1.00000000000000001 >>", wantError: true},
		{name: "single-entry array integer", decodeParms: "[ << /Predictor 1 >> ]"},
		{name: "single-entry array fraction rounds to one", decodeParms: "[ << /Predictor 1.00000000000000001 >> ]", wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte(fmt.Sprintf(
				"1 0 obj << /Type /ObjStm /N 1 /First 4 /Filter /FlateDecode /DecodeParms %s /Length %d >>\nstream\n%s\nendstream endobj",
				tc.decodeParms, encoded.Len(), encoded.Bytes(),
			))
			object, err := ParseIndirectObject(src, ParserOptions{})
			if err != nil {
				t.Fatalf("parse object stream: %v", err)
			}
			stream, ok := object.Value.(Stream)
			if !ok {
				t.Fatalf("parsed value type = %T, want Stream", object.Value)
			}
			decoded, err := decodeObjectStreamData(stream, 64)
			if tc.wantError {
				if err == nil || !strings.Contains(err.Error(), "exact integer 1") {
					t.Fatalf("decode error = %v, want exact Predictor integer rejection", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("decode valid integer Predictor: %v", err)
			}
			if string(decoded) != "5 0 42" {
				t.Fatalf("decoded object stream = %q, want %q", decoded, "5 0 42")
			}
		})
	}
}

func TestObjectStreamMetadataRejectsFractionalIntegersRoundedToWhole(t *testing.T) {
	cases := []struct{ name, n, first string }{
		{name: "fractional N rounds to one", n: "1.00000000000000001", first: "4"},
		{name: "fractional First rounds to four", n: "1", first: "4.00000000000000001"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte(fmt.Sprintf("1 0 obj << /Type /ObjStm /N %s /First %s /Length 0 >>\nstream\n\nendstream endobj", tc.n, tc.first))
			object, err := ParseIndirectObject(src, ParserOptions{})
			if err != nil {
				t.Fatalf("parse object stream: %v", err)
			}
			stream, ok := object.Value.(Stream)
			if !ok {
				t.Fatalf("parsed value type = %T, want Stream", object.Value)
			}
			if _, _, err := validateObjectStreamMetadata(stream, 0, ObjectStreamOptions{}); err == nil {
				t.Fatal("expected fractional object-stream integer token to be rejected")
			}
		})
	}
}

func TestValidateObjectStreamMetadataDefaultsZeroBudgets(t *testing.T) {
	stream := Stream{Dictionary: Dictionary{
		"Type":  Name("ObjStm"),
		"N":     Number(2),
		"First": Number(8),
	}, Data: []byte("5 0 6 3 42 [1 2]")}
	n, first, err := validateObjectStreamMetadata(stream, 0, ObjectStreamOptions{})
	if err != nil {
		t.Fatalf("validate metadata with zero-value options: %v", err)
	}
	if n != 2 || first != 8 {
		t.Fatalf("metadata = (N=%d, First=%d), want (2, 8)", n, first)
	}
}

func TestDecodedObjectStreamCanceledProducerHandsOffToWaiter(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	reserveEntered := make(chan struct{})
	allowReserve := make(chan struct{})
	var reserveCalls int
	var releaseCalls int
	resolver.opts.ReserveDecodedBytes = func(int64) (func(), error) {
		reserveCalls++
		if reserveCalls == 1 {
			close(reserveEntered)
			<-allowReserve
		}
		return func() { releaseCalls++ }, nil
	}
	stream := Stream{Data: []byte("5 0 42")}
	key := Reference{ObjectNumber: 10}
	producerCtx, cancelProducer := context.WithCancel(context.Background())
	producerDone := make(chan error, 1)
	go func() {
		_, _, release, acquireErr := resolver.acquireDecodedObjectStream(producerCtx, key, stream)
		release()
		producerDone <- acquireErr
	}()
	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter external decoded-byte reservation")
	}

	waiterDone := make(chan error, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		if acquireErr == nil {
			if string(data) != "5 0 42" {
				acquireErr = fmt.Errorf("waiter decoded %q, want original object-stream bytes", data)
			}
			release()
		}
		waiterDone <- acquireErr
	}()
	deadline := time.After(time.Second)
	attached := false
	for !attached {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[key]
		attached = call != nil && call.refs == 2
		resolver.mu.Unlock()
		if attached {
			break
		}
		select {
		case <-deadline:
			t.Fatal("waiter did not attach to the in-flight decode")
		case <-time.After(time.Millisecond):
		}
	}

	cancelProducer()
	close(allowReserve)
	select {
	case got := <-producerDone:
		if !errors.Is(got, context.Canceled) {
			t.Fatalf("producer error = %v, want context.Canceled", got)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled producer did not finish")
	}
	select {
	case got := <-waiterDone:
		if got != nil {
			t.Fatalf("waiter retry after producer cancellation: %v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter did not take over canceled decode")
	}
	if reserveCalls != 2 {
		t.Fatalf("decoded-byte reservation calls = %d, want 2 (canceled producer plus retry)", reserveCalls)
	}
	if releaseCalls != 2 {
		t.Fatalf("external decoded-byte release calls = %d, want 2 (one per reservation)", releaseCalls)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	remainingBudget := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingBudget != 0 {
		t.Fatalf("decoded object-stream budget retained %d bytes after all consumers exited", remainingBudget)
	}
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remainingCalls != 0 {
		t.Fatalf("in-flight decoded object-stream calls = %d, want 0", remainingCalls)
	}
}

func TestObjectResolverDefaultsObjectStreamObjectBudget(t *testing.T) {
	data, xref := makeObjectStreamPDF(t, false)
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if resolver.opts.MaxObjectStreamObjects != 100000 {
		t.Fatalf("default object-stream object budget = %d, want 100000", resolver.opts.MaxObjectStreamObjects)
	}
	got, err := resolver.Resolve(Reference{ObjectNumber: 5})
	if err != nil {
		t.Fatalf("resolve compressed object with default options: %v", err)
	}
	if got.Value != Number(42) {
		t.Fatalf("compressed object = %#v, want 42", got.Value)
	}
}

func TestParseObjectStreamMemberContextChecksCancellationBeforeReturningValue(t *testing.T) {
	decoded := []byte("1 0 42")
	stream := Stream{Dictionary: Dictionary{
		"Type":  Name("ObjStm"),
		"N":     Number(1),
		"First": Number(4),
	}}

	baseline := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: 1 << 30}
	value, err := parseObjectStreamDecodedContext(baseline, stream, decoded, 1, 0, ObjectStreamOptions{})
	if err != nil {
		t.Fatalf("baseline member parse error = %v", err)
	}
	if value != Number(42) {
		t.Fatalf("baseline member value = %#v, want 42", value)
	}

	ctx := &cancelAtErrCheckContext{
		Context:  context.Background(),
		cancelAt: baseline.checks,
	}
	value, err = parseObjectStreamDecodedContext(ctx, stream, decoded, 1, 0, ObjectStreamOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("member parse error = %v, want context.Canceled at member publication check", err)
	}
	if value != nil {
		t.Fatalf("member parse returned %#v after cancellation", value)
	}
	if ctx.checks != baseline.checks {
		t.Fatalf("context Err() checks = %d, want member publication check %d", ctx.checks, baseline.checks)
	}
}

func TestParseObjectStreamMemberDetachesNameAndStringBytes(t *testing.T) {
	decoded := []byte("1 0 << /Name /Example /Value (payload) >>")
	stream := Stream{Dictionary: Dictionary{
		"Type":  Name("ObjStm"),
		"N":     Number(1),
		"First": Number(4),
	}}
	value, err := parseObjectStreamDecodedContext(context.Background(), stream, decoded, 1, 0, ObjectStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dictionary, ok := value.(Dictionary)
	if !ok {
		t.Fatalf("parsed member type = %T, want Dictionary", value)
	}
	name, ok := dictionary["Name"].(Name)
	if !ok {
		t.Fatalf("Name value type = %T, want Name", dictionary["Name"])
	}
	stringValue, ok := dictionary["Value"].(String)
	if !ok {
		t.Fatalf("Value type = %T, want String", dictionary["Value"])
	}
	for i := range decoded {
		decoded[i] = 'x'
	}
	if string(name) != "Example" {
		t.Fatalf("Name retained decoded object-stream storage: %q", name)
	}
	if string(stringValue) != "payload" {
		t.Fatalf("String retained decoded object-stream storage: %q", stringValue)
	}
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

func TestObjectResolverConcurrentlyResolvesSharedObjectStreamMembers(t *testing.T) {
	data, xref := makeObjectStreamPDF(t, true)
	var callbackMu sync.Mutex
	reserveCalls := 0
	releaseCalls := 0
	reserveEntered := make(chan struct{})
	allowReserve := make(chan struct{})
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{
		MaxDecodedObjectStreamBytes:           1 << 20,
		MaxConcurrentDecodedObjectStreamBytes: 1 << 20,
		ReserveDecodedBytes: func(size int64) (func(), error) {
			callbackMu.Lock()
			reserveCalls++
			firstReservation := reserveCalls == 1
			callbackMu.Unlock()
			if size != 1<<20 {
				return nil, fmt.Errorf("decoded reservation size = %d, want %d", size, 1<<20)
			}
			if firstReservation {
				close(reserveEntered)
				<-allowReserve
			}
			return func() {
				callbackMu.Lock()
				releaseCalls++
				callbackMu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := resolver.Close(); err != nil {
			t.Errorf("close object resolver: %v", err)
		}
	}()

	const workers = 24
	results := make([]struct {
		ref    uint32
		object IndirectObject
		err    error
	}, workers)
	var wait sync.WaitGroup
	wait.Add(workers)
	for i := 0; i < workers; i++ {
		go func(index int) {
			defer wait.Done()
			ref := uint32(5)
			if index%2 != 0 {
				ref = 6
			}
			object, resolveErr := resolver.Resolve(Reference{ObjectNumber: ref})
			results[index].ref = ref
			results[index].object = object
			results[index].err = resolveErr
		}(i)
	}

	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		close(allowReserve)
		wait.Wait()
		t.Fatal("no caller entered the shared decoded-object-stream reservation")
	}

	deadline := time.After(time.Second)
	attached := false
	for !attached {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[Reference{ObjectNumber: 10}]
		attached = call != nil && call.refs == 2
		resolver.mu.Unlock()
		if attached {
			break
		}
		select {
		case <-deadline:
			close(allowReserve)
			wait.Wait()
			t.Fatal("the two distinct compressed members did not share one in-flight object-stream decode")
		case <-time.After(time.Millisecond):
		}
	}
	close(allowReserve)
	wait.Wait()

	for i, result := range results {
		if result.err != nil {
			t.Fatalf("worker %d resolving object %d: %v", i, result.ref, result.err)
		}
		if result.object.ObjectNumber != result.ref || result.object.Generation != 0 {
			t.Fatalf("worker %d resolved identity = %d %d, want %d 0", i, result.object.ObjectNumber, result.object.Generation, result.ref)
		}
		switch result.ref {
		case 5:
			if result.object.Value != Number(42) {
				t.Fatalf("worker %d resolved object 5 = %#v, want 42", i, result.object.Value)
			}
		case 6:
			array, ok := result.object.Value.(Array)
			if !ok || len(array) != 2 || array[0] != Number(1) || array[1] != Number(2) {
				t.Fatalf("worker %d resolved object 6 = %#v, want [1 2]", i, result.object.Value)
			}
		}
	}

	callbackMu.Lock()
	gotReserveCalls, gotReleaseCalls := reserveCalls, releaseCalls
	callbackMu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 1 {
		t.Fatalf("decoded reservation callbacks = (%d reserve, %d release), want (1, 1)", gotReserveCalls, gotReleaseCalls)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	remainingBudget := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingBudget != 0 {
		t.Fatalf("decoded object-stream budget retained %d bytes after all callers completed", remainingBudget)
	}
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remainingCalls != 0 {
		t.Fatalf("in-flight decoded object-stream calls = %d after all callers completed, want 0", remainingCalls)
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

func TestObjectResolverCancelsWaiterForAggregateDecodedBudget(t *testing.T) {
	makeObjectStream := func(objectNumber uint32, memberNumber uint32, value string) []byte {
		header := []byte(fmt.Sprintf("%d 0 ", memberNumber))
		payload := append(append([]byte(nil), header...), []byte(value)...)
		object := []byte(fmt.Sprintf(
			"%d 0 obj\n<< /Type /ObjStm /N 1 /First %d /Length %d >>\nstream\n",
			objectNumber, len(header), len(payload),
		))
		object = append(object, payload...)
		return append(object, []byte("\nendstream\nendobj\n")...)
	}

	first := makeObjectStream(10, 5, "42")
	second := makeObjectStream(11, 7, "84")
	source := append(append([]byte(nil), first...), second...)
	xref := XRefTable{Entries: map[uint32]XRefEntry{
		10: {Kind: XRefInUse, Offset: 0, Generation: 0},
		11: {Kind: XRefInUse, Offset: uint64(len(first)), Generation: 0},
		5:  {Kind: XRefCompressed, ObjectStream: 10, ObjectStreamIndex: 0},
		7:  {Kind: XRefCompressed, ObjectStream: 11, ObjectStreamIndex: 0},
	}}

	reserveEntered := make(chan struct{})
	allowReserve := make(chan struct{})
	var callbackMu sync.Mutex
	reserveCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(source), int64(len(source)), xref, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(size int64) (func(), error) {
			if size != 64 {
				return nil, fmt.Errorf("decoded reservation size = %d, want 64", size)
			}
			callbackMu.Lock()
			reserveCalls++
			firstReservation := reserveCalls == 1
			callbackMu.Unlock()
			if firstReservation {
				close(reserveEntered)
				<-allowReserve
			}
			return func() {
				callbackMu.Lock()
				releaseCalls++
				callbackMu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := resolver.Close(); err != nil {
			t.Errorf("close object resolver: %v", err)
		}
	}()

	firstDone := make(chan error, 1)
	go func() {
		object, resolveErr := resolver.Resolve(Reference{ObjectNumber: 5})
		if resolveErr == nil && object.Value != Number(42) {
			resolveErr = fmt.Errorf("first object value = %#v, want 42", object.Value)
		}
		firstDone <- resolveErr
	}()
	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		close(allowReserve)
		t.Fatal("first object stream did not acquire the aggregate decoded-byte budget")
	}

	waiterCtx, cancelWaiter := context.WithCancel(context.Background())
	defer cancelWaiter()
	waiterDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(waiterCtx, Reference{ObjectNumber: 7})
		waiterDone <- resolveErr
	}()

	deadline := time.After(time.Second)
	waiting := false
	for !waiting {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[Reference{ObjectNumber: 11}]
		waiting = call != nil
		resolver.mu.Unlock()
		if waiting {
			break
		}
		select {
		case <-deadline:
			cancelWaiter()
			close(allowReserve)
			<-firstDone
			t.Fatal("second object stream did not reach decoded-payload acquisition")
		case <-time.After(time.Millisecond):
		}
	}
	// Give the second producer time to reach the aggregate-budget wait after
	// its in-flight record becomes visible, rather than canceling during setup.
	time.Sleep(10 * time.Millisecond)
	resolver.decodedObjectStreamBudget.mu.Lock()
	usedBudget := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if usedBudget != 64 {
		cancelWaiter()
		close(allowReserve)
		<-firstDone
		t.Fatalf("aggregate decoded-byte budget in use = %d, want 64 while first decode is held", usedBudget)
	}
	callbackMu.Lock()
	reservationsBeforeCancel := reserveCalls
	callbackMu.Unlock()
	if reservationsBeforeCancel != 1 {
		cancelWaiter()
		close(allowReserve)
		<-firstDone
		t.Fatalf("external decoded reservations before cancel = %d, want 1", reservationsBeforeCancel)
	}
	cancelWaiter()
	select {
	case got := <-waiterDone:
		if !errors.Is(got, context.Canceled) {
			close(allowReserve)
			<-firstDone
			t.Fatalf("second object resolution error = %v, want context.Canceled", got)
		}
	case <-time.After(time.Second):
		close(allowReserve)
		<-firstDone
		t.Fatal("aggregate-budget waiter did not observe cancellation")
	}

	close(allowReserve)
	select {
	case got := <-firstDone:
		if got != nil {
			t.Fatalf("first object resolution failed after releasing budget: %v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("first object resolution did not finish after releasing budget")
	}

	callbackMu.Lock()
	gotReserveCalls, gotReleaseCalls := reserveCalls, releaseCalls
	callbackMu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 1 {
		t.Fatalf("decoded reservation callbacks = (%d reserve, %d release), want (1, 1)", gotReserveCalls, gotReleaseCalls)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	remainingBudget := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingBudget != 0 {
		t.Fatalf("decoded object-stream budget retained %d bytes after cancellation, want 0", remainingBudget)
	}
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remainingCalls != 0 {
		t.Fatalf("in-flight decoded object-stream calls = %d after cancellation, want 0", remainingCalls)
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

func TestObjectStreamFlateFirstUsesDecodedOffset(t *testing.T) {
	header := []byte(strings.Repeat(" ", 128) + "5 0 ")
	decoded := append(append([]byte(nil), header...), []byte("42")...)
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write(decoded); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if compressed.Len() >= len(header) {
		t.Fatalf("fixture compression did not shrink below /First: compressed=%d First=%d", compressed.Len(), len(header))
	}
	stream := Stream{
		Dictionary: Dictionary{
			"Type": Name("ObjStm"), "N": Number(1),
			"First": Number(len(header)), "Filter": Name("FlateDecode"),
		},
		Data: compressed.Bytes(),
	}
	value, err := parseObjectStream(stream, 5, 0, ObjectStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if value != Number(42) {
		t.Fatalf("decoded member = %#v, want 42", value)
	}
}

func TestReadObjectStreamBoundedCapsBackingCapacity(t *testing.T) {
	payload := strings.Repeat("x", 48<<10)
	got, err := readObjectStreamBounded(strings.NewReader(payload), 64<<10)
	if err != nil {
		t.Fatalf("read bounded object stream: %v", err)
	}
	if string(got) != payload {
		t.Fatalf("decoded payload length = %d, want %d", len(got), len(payload))
	}
	if cap(got) > 64<<10 {
		t.Fatalf("decoded capacity = %d, exceeds 64 KiB budget", cap(got))
	}
}

func TestReadObjectStreamBoundedRejectsBudgetOverflow(t *testing.T) {
	if _, err := readObjectStreamBounded(strings.NewReader("four"), 3); err == nil {
		t.Fatal("expected decoded-byte budget error")
	}
}

type readRequestRecordingReader struct {
	data       []byte
	bytesRead  int
	maxRequest int
}

func (r *readRequestRecordingReader) Read(p []byte) (int, error) {
	if len(p) > r.maxRequest {
		r.maxRequest = len(p)
	}
	if r.bytesRead == len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.bytesRead:])
	r.bytesRead += n
	return n, nil
}

func TestReadObjectStreamBoundedReadsOnlyOneBytePastBudget(t *testing.T) {
	reader := &readRequestRecordingReader{data: bytes.Repeat([]byte("x"), 1<<20)}
	_, err := readObjectStreamBounded(reader, 3)
	if !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("bounded read error = %v, want ErrResourceLimit", err)
	}
	if reader.maxRequest != 4 {
		t.Fatalf("maximum read request = %d, want budget plus one byte (4)", reader.maxRequest)
	}
	if reader.bytesRead != 4 {
		t.Fatalf("bytes consumed = %d, want exactly 4 before rejecting overflow", reader.bytesRead)
	}
}

type invalidReadCountReader int

func (r invalidReadCountReader) Read(p []byte) (int, error) {
	return int(r), nil
}

func TestReadObjectStreamBoundedRejectsInvalidReadCounts(t *testing.T) {
	for _, count := range []int{-1, 3} {
		t.Run(fmt.Sprintf("count_%d", count), func(t *testing.T) {
			_, err := readObjectStreamBounded(invalidReadCountReader(count), 1)
			if err == nil || !strings.Contains(err.Error(), "invalid decoded object stream read count") {
				t.Fatalf("bounded read error = %v, want invalid read count error", err)
			}
		})
	}
}

func TestReadObjectStreamBoundedAllowsEmptyPayload(t *testing.T) {
	got, err := readObjectStreamBounded(strings.NewReader(""), 0)
	if err != nil {
		t.Fatalf("read empty object stream: %v", err)
	}
	if len(got) != 0 || cap(got) != 0 {
		t.Fatalf("empty decoded payload len/cap = %d/%d, want 0/0", len(got), cap(got))
	}
}

func TestObjectStreamRejectsImpossibleMemberCountBeforeHeaderScan(t *testing.T) {
	stream := Stream{Dictionary: Dictionary{
		"Type":  Name("ObjStm"),
		"N":     Number(100000),
		"First": Number(3),
	}, Data: []byte("5 0 42")}
	if _, err := parseObjectStreamDecoded(stream, stream.Data, 5, 0, ObjectStreamOptions{}); err == nil || !strings.Contains(err.Error(), "cannot fit in /First") {
		t.Fatalf("parse impossible object stream header error = %v, want /N and /First consistency error", err)
	}
}

func TestObjectStreamParsedMemberOwnsByteValues(t *testing.T) {
	decoded := []byte("5 0 [(hello) /Name]")
	stream := Stream{Dictionary: Dictionary{
		"Type":  Name("ObjStm"),
		"N":     Number(1),
		"First": Number(4),
	}, Data: decoded}
	value, err := parseObjectStreamDecoded(stream, decoded, 5, 0, ObjectStreamOptions{MaxDecodedBytes: 64})
	if err != nil {
		t.Fatal(err)
	}
	array, ok := value.(Array)
	if !ok || len(array) != 2 {
		t.Fatalf("compressed member = %#v, want two-element Array", value)
	}
	gotString, ok := array[0].(String)
	if !ok || !bytes.Equal(gotString, []byte("hello")) {
		t.Fatalf("first member value = %#v, want String(hello)", array[0])
	}
	gotName, ok := array[1].(Name)
	if !ok || !bytes.Equal(gotName, []byte("Name")) {
		t.Fatalf("second member value = %#v, want Name(Name)", array[1])
	}

	stringOffset := bytes.Index(decoded, []byte("hello"))
	nameOffset := bytes.Index(decoded, []byte("/Name")) + 1
	copy(decoded[stringOffset:stringOffset+5], []byte("xxxxx"))
	copy(decoded[nameOffset:nameOffset+4], []byte("xxxx"))
	if !bytes.Equal(gotString, []byte("hello")) {
		t.Fatalf("compressed String aliases decoded object-stream data: %q", gotString)
	}
	if !bytes.Equal(gotName, []byte("Name")) {
		t.Fatalf("compressed Name aliases decoded object-stream data: %q", gotName)
	}
}

func TestObjectStreamHeaderScanKeepsRequestedMemberWithoutIndexArrays(t *testing.T) {
	stream := Stream{Dictionary: Dictionary{
		"Type":  Name("ObjStm"),
		"N":     Number(2),
		"First": Number(8),
	}, Data: []byte("7 0 8 4 null true")}
	value, err := parseObjectStreamDecoded(stream, stream.Data, 8, 1, ObjectStreamOptions{MaxDecodedBytes: 64})
	if err != nil {
		t.Fatal(err)
	}
	if value != Boolean(true) {
		t.Fatalf("second member = %#v, want true", value)
	}
}

type cancelAfterReadReader struct {
	cancel context.CancelFunc
	read   bool
}

func (r *cancelAfterReadReader) Read(p []byte) (int, error) {
	if r.read {
		return 0, io.EOF
	}
	r.read = true
	n := copy(p, []byte("decoded payload"))
	r.cancel()
	return n, nil
}

type cancelOnErrCheckContext struct {
	context.Context
	checks   int
	cancelAt int
}

func (c *cancelOnErrCheckContext) Err() error {
	c.checks++
	if c.checks >= c.cancelAt {
		return context.Canceled
	}
	return nil
}

type boundedGrowthEOFReader struct {
	reads int
}

func (r *boundedGrowthEOFReader) Read(p []byte) (int, error) {
	switch r.reads {
	case 0:
		r.reads++
		for i := range p {
			p[i] = 'a'
		}
		return len(p), nil
	case 1:
		r.reads++
		p[0] = 'b'
		return 1, io.EOF
	default:
		return 0, io.EOF
	}
}

func TestReadObjectStreamBoundedChecksCancellationDuringGrowthCopy(t *testing.T) {
	ctx := &cancelOnErrCheckContext{Context: context.Background(), cancelAt: 9}
	reader := &boundedGrowthEOFReader{}
	decoded, err := readObjectStreamBoundedContext(ctx, reader, 64<<10)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("bounded decode = (%d bytes, %v), want context.Canceled during growth copy", len(decoded), err)
	}
	if decoded != nil {
		t.Fatalf("canceled bounded decode returned %d partial bytes", len(decoded))
	}
	if ctx.checks != 9 {
		t.Fatalf("context Err() checks = %d, want cancellation at second copy-chunk checkpoint 9", ctx.checks)
	}
	if reader.reads != 2 {
		t.Fatalf("reader calls = %d, want two reads before growth cancellation", reader.reads)
	}
}

func TestReadObjectStreamBoundedChecksCancellationAfterGrowthCopy(t *testing.T) {
	ctx := &cancelOnErrCheckContext{Context: context.Background(), cancelAt: 10}
	reader := &boundedGrowthEOFReader{}
	decoded, err := readObjectStreamBoundedContext(ctx, reader, 64<<10)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("bounded decode = (%d bytes, %v), want context.Canceled after growth copy", len(decoded), err)
	}
	if decoded != nil {
		t.Fatalf("canceled bounded decode returned %d partial bytes", len(decoded))
	}
	if ctx.checks != 10 {
		t.Fatalf("context Err() checks = %d, want cancellation at post-growth-copy check 10", ctx.checks)
	}
	if reader.reads != 2 {
		t.Fatalf("reader calls = %d, want two reads before growth cancellation", reader.reads)
	}
}

func TestReadObjectStreamBoundedObservesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	reader := &cancelAfterReadReader{cancel: cancel}
	if _, err := readObjectStreamBoundedContext(ctx, reader, 1024); !errors.Is(err, context.Canceled) {
		t.Fatalf("bounded decode error = %v, want context.Canceled", err)
	}
	if !reader.read {
		t.Fatal("reader was not consumed before cancellation")
	}
}

func TestDecodeObjectStreamDataContextRejectsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stream := Stream{Data: []byte("payload")}
	if _, err := decodeObjectStreamDataContext(ctx, stream, 1024); !errors.Is(err, context.Canceled) {
		t.Fatalf("decode error = %v, want context.Canceled", err)
	}
}

func TestObjectStreamBudgetErrorsPreserveResourceLimit(t *testing.T) {
	t.Run("member count", func(t *testing.T) {
		stream := Stream{Dictionary: Dictionary{
			"Type": Name("ObjStm"), "N": Number(2), "First": Number(8),
		}, Data: []byte("5 0 6 4 null true")}
		_, err := parseObjectStreamDecoded(stream, stream.Data, 5, 0, ObjectStreamOptions{MaxObjects: 1, MaxDecodedBytes: 64})
		if !errors.Is(err, ErrResourceLimit) {
			t.Fatalf("parse error = %v, want ErrResourceLimit", err)
		}
	})
	t.Run("decoded bytes", func(t *testing.T) {
		stream := Stream{Dictionary: Dictionary{"Type": Name("ObjStm")}, Data: []byte("payload")}
		_, err := decodeObjectStreamDataContext(context.Background(), stream, 3)
		if !errors.Is(err, ErrResourceLimit) {
			t.Fatalf("decode error = %v, want ErrResourceLimit", err)
		}
	})
	t.Run("Flate decoded bytes", func(t *testing.T) {
		var encoded bytes.Buffer
		writer := zlib.NewWriter(&encoded)
		if _, err := writer.Write([]byte("payload exceeds budget")); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		stream := Stream{
			Dictionary: Dictionary{"Filter": Name("FlateDecode")},
			Data:       encoded.Bytes(),
		}
		_, err := decodeObjectStreamDataContext(context.Background(), stream, 3)
		if !errors.Is(err, ErrResourceLimit) {
			t.Fatalf("Flate decode error = %v, want ErrResourceLimit", err)
		}
	})
	t.Run("bounded reader", func(t *testing.T) {
		_, err := readObjectStreamBounded(strings.NewReader("four"), 3)
		if !errors.Is(err, ErrResourceLimit) {
			t.Fatalf("bounded read error = %v, want ErrResourceLimit", err)
		}
	})
}

func TestDecodeObjectStreamDataContextChecksCancellationBeforeReturningDecodedData(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte("5 0 42")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Filter": Name("FlateDecode")},
		Data:       encoded.Bytes(),
	}

	baseline := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: 1 << 30}
	decoded, err := decodeObjectStreamDataContext(baseline, stream, 64)
	if err != nil {
		t.Fatalf("baseline decode error = %v", err)
	}
	if string(decoded) != "5 0 42" {
		t.Fatalf("baseline decoded data = %q, want %q", decoded, "5 0 42")
	}

	ctx := &cancelAtErrCheckContext{
		Context:  context.Background(),
		cancelAt: baseline.checks,
	}
	decoded, err = decodeObjectStreamDataContext(ctx, stream, 64)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("decode error = %v, want context.Canceled at final publication check", err)
	}
	if decoded != nil {
		t.Fatalf("decode returned %q after cancellation", decoded)
	}
	if ctx.checks != baseline.checks {
		t.Fatalf("context Err() checks = %d, want finalization check %d", ctx.checks, baseline.checks)
	}
}

func TestDecodeObjectStreamCancellationOverridesReadErrorDuringDecoderClose(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte("5 0 42")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	// Corrupt the Adler-32 checksum so the decoder reports a read/finalization
	// error after it has emitted the complete payload.
	data := append([]byte(nil), encoded.Bytes()...)
	data[len(data)-1] ^= 0xff
	stream := Stream{
		Dictionary: Dictionary{"Filter": Name("FlateDecode")},
		Data:       data,
	}

	baseline := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: 1 << 30}
	if _, err := decodeObjectStreamDataContext(baseline, stream, 64); err == nil {
		t.Fatal("baseline decode unexpectedly succeeded with a corrupted checksum")
	}
	if baseline.checks == 0 {
		t.Fatal("baseline did not inspect the context")
	}

	ctx := &cancelAtErrCheckContext{
		Context:  context.Background(),
		cancelAt: baseline.checks,
	}
	decoded, err := decodeObjectStreamDataContext(ctx, stream, 64)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("decode error = %v, want context.Canceled at post-close checkpoint", err)
	}
	if decoded != nil {
		t.Fatalf("decode returned %q after cancellation", decoded)
	}
	if ctx.checks != baseline.checks {
		t.Fatalf("context Err() checks = %d, want post-close checkpoint %d", ctx.checks, baseline.checks)
	}
}

func TestDecodeObjectStreamRejectsTrailingFlateBytes(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte("5 0 42")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	payload := append(append([]byte(nil), encoded.Bytes()...), []byte("TAIL")...)
	stream := Stream{Dictionary: Dictionary{"Filter": Name("FlateDecode")}, Data: payload}
	_, err := decodeObjectStreamDataContext(context.Background(), stream, 1024)
	if err == nil || !strings.Contains(err.Error(), "trailing bytes after FlateDecode") {
		t.Fatalf("decode error = %v, want trailing FlateDecode bytes error", err)
	}
}

func TestDecodeObjectStreamRejectsCorruptFlateChecksum(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte("5 0 42")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	payload := append([]byte(nil), encoded.Bytes()...)
	payload[len(payload)-1] ^= 0xff
	stream := Stream{Dictionary: Dictionary{"Filter": Name("FlateDecode")}, Data: payload}
	_, err := decodeObjectStreamDataContext(context.Background(), stream, 1024)
	if err == nil || !strings.Contains(err.Error(), "decode object stream") {
		t.Fatalf("decode error = %v, want Flate checksum/decode error", err)
	}
}

func TestDecodeObjectStreamRejectsTruncatedFlateData(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte("5 0 42")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	payload := append([]byte(nil), encoded.Bytes()[:encoded.Len()-2]...)
	stream := Stream{Dictionary: Dictionary{"Filter": Name("FlateDecode")}, Data: payload}
	_, err := decodeObjectStreamDataContext(context.Background(), stream, 1024)
	if err == nil {
		t.Fatal("expected truncated Flate stream to fail")
	}
}

func TestObjectStreamAcceptsSingleEntryFilterAndDecodeParmsArrays(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte("5 0 42")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{
			"Filter":      Array{Name("FlateDecode")},
			"DecodeParms": Array{Dictionary{"Predictor": Number(1)}},
		},
		Data: encoded.Bytes(),
	}
	got, err := decodeObjectStreamDataContext(context.Background(), stream, 64)
	if err != nil {
		t.Fatalf("decode single-entry filter and DecodeParms arrays: %v", err)
	}
	if string(got) != "5 0 42" {
		t.Fatalf("decoded object stream = %q, want %q", got, "5 0 42")
	}
}

func TestObjectStreamRejectsMultipleFilterArrayEntries(t *testing.T) {
	stream := Stream{
		Dictionary: Dictionary{"Filter": Array{Name("FlateDecode"), Name("FlateDecode")}},
		Data:       []byte("not decoded"),
	}
	if _, err := decodeObjectStreamDataContext(context.Background(), stream, 64); err == nil || !strings.Contains(err.Error(), "single /FlateDecode filter") {
		t.Fatalf("decode multiple-filter array error = %v, want single-filter rejection", err)
	}
}

func TestObjectStreamRejectsMismatchedSingleEntryDecodeParmsArray(t *testing.T) {
	stream := Stream{
		Dictionary: Dictionary{
			"Filter":      Array{Name("FlateDecode")},
			"DecodeParms": Array{Null{}, Null{}},
		},
		Data: []byte("not decoded"),
	}
	if _, err := decodeObjectStreamDataContext(context.Background(), stream, 64); err == nil || !strings.Contains(err.Error(), "one entry") {
		t.Fatalf("decode mismatched DecodeParms array error = %v, want one-entry rejection", err)
	}
}

func TestObjectStreamRejectsDecodeParmsWithoutFilter(t *testing.T) {
	stream := Stream{
		Dictionary: Dictionary{"DecodeParms": Dictionary{"Predictor": Number(1)}},
		Data:       []byte("5 0 42"),
	}
	_, err := decodeObjectStreamDataContext(context.Background(), stream, 1024)
	if err == nil || !strings.Contains(err.Error(), "/DecodeParms requires a /Filter") {
		t.Fatalf("decode error = %v, want DecodeParms/Filter pairing error", err)
	}
}

func TestObjectStreamRejectsLZWDecodeParmsOnFlateFilter(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte("5 0 42")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{
			"Filter":      Name("FlateDecode"),
			"DecodeParms": Dictionary{"EarlyChange": Number(1)},
		},
		Data: encoded.Bytes(),
	}
	_, err := decodeObjectStreamDataContext(context.Background(), stream, 1024)
	if err == nil || !strings.Contains(err.Error(), "/EarlyChange requires LZWDecode") {
		t.Fatalf("decode error = %v, want EarlyChange/filter compatibility error", err)
	}
}

func TestParseObjectStreamValidatesMetadataBeforeDecode(t *testing.T) {
	stream := Stream{
		Dictionary: Dictionary{
			"Type":   Name("Wrong!"),
			"N":      Number(1),
			"First":  Number(4),
			"Filter": Name("UnsupportedDecode"),
		},
		Data: []byte("not a valid compressed stream"),
	}
	_, err := parseObjectStream(stream, 5, 0, ObjectStreamOptions{})
	if err == nil || !strings.Contains(err.Error(), "/Type /ObjStm") {
		t.Fatalf("parse invalid object stream error = %v, want metadata error before filter/decode", err)
	}
}

func TestObjectResolverValidatesObjectStreamMetadataBeforeDecode(t *testing.T) {
	data, xref := makeObjectStreamPDF(t, true)
	data = bytes.Replace(data, []byte("/ObjStm"), []byte("/Wrong!"), 1)
	streamStart := bytes.Index(data, []byte("stream\n"))
	if streamStart < 0 {
		t.Fatal("object stream marker not found")
	}
	data[streamStart+len("stream\n")] ^= 0xff

	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = resolver.Resolve(Reference{ObjectNumber: 5})
	if err == nil || !strings.Contains(err.Error(), "/Type /ObjStm") {
		t.Fatalf("resolve compressed object error = %v, want metadata error before FlateDecode", err)
	}
}

func TestObjectResolverRejectsNonZeroObjectStreamGeneration(t *testing.T) {
	data, xref := makeObjectStreamPDF(t, false)
	entry := xref.Entries[10]
	entry.Generation = 1
	xref.Entries[10] = entry

	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = resolver.Resolve(Reference{ObjectNumber: 5})
	if err == nil || !strings.Contains(err.Error(), "object stream 10 must have generation zero") {
		t.Fatalf("resolve compressed object error = %v, want object-stream generation-zero error", err)
	}
}

func TestDecodedObjectStreamBudgetRetainedUntilFinalConsumerRelease(t *testing.T) {
	var reserveCalls, releaseCalls int
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(size int64) (func(), error) {
			if size != 64 {
				return nil, fmt.Errorf("decoded reservation size = %d, want 64", size)
			}
			reserveCalls++
			return func() { releaseCalls++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := resolver.Close(); err != nil {
			t.Errorf("close object resolver: %v", err)
		}
	}()

	key := Reference{ObjectNumber: 10}
	stream := Stream{Data: []byte("5 0 42")}
	firstData, _, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("first decoded-object-stream lease: %v", err)
	}
	secondData, _, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		releaseFirst()
		t.Fatalf("second decoded-object-stream lease: %v", err)
	}
	if string(firstData) != "5 0 42" || string(secondData) != string(firstData) {
		releaseFirst()
		releaseSecond()
		t.Fatalf("shared decoded payloads = %q and %q, want identical object-stream bytes", firstData, secondData)
	}
	if reserveCalls != 1 {
		releaseFirst()
		releaseSecond()
		t.Fatalf("external decoded reservations = %d, want 1 for shared payload", reserveCalls)
	}

	releaseFirst()
	resolver.decodedObjectStreamBudget.mu.Lock()
	usedAfterFirstRelease := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	resolver.mu.Lock()
	callAfterFirstRelease := resolver.decodedObjectStreams[key]
	remainingRefs := 0
	if callAfterFirstRelease != nil {
		remainingRefs = callAfterFirstRelease.refs
	}
	resolver.mu.Unlock()
	if usedAfterFirstRelease != 64 {
		releaseSecond()
		t.Fatalf("decoded budget after first consumer release = %d, want 64 until final consumer exits", usedAfterFirstRelease)
	}
	if callAfterFirstRelease == nil || remainingRefs != 1 {
		releaseSecond()
		t.Fatalf("shared decode after first release = call %v, refs %d; want retained call with one consumer", callAfterFirstRelease != nil, remainingRefs)
	}
	if releaseCalls != 0 {
		releaseSecond()
		t.Fatalf("external decoded releases after first consumer = %d, want 0", releaseCalls)
	}

	releaseSecond()
	resolver.decodedObjectStreamBudget.mu.Lock()
	usedAfterFinalRelease := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if usedAfterFinalRelease != 0 {
		t.Fatalf("decoded budget after final consumer release = %d, want 0", usedAfterFinalRelease)
	}
	if remainingCalls != 0 {
		t.Fatalf("decoded object-stream calls after final release = %d, want 0", remainingCalls)
	}
	if reserveCalls != 1 || releaseCalls != 1 {
		t.Fatalf("external decoded reservation callbacks = (%d reserve, %d release), want (1, 1)", reserveCalls, releaseCalls)
	}
}

func TestDecodedObjectStreamDistinctLeasesReleaseConcurrently(t *testing.T) {
	var callbackMu sync.Mutex
	reserveCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(size int64) (func(), error) {
			if size != 64 {
				return nil, fmt.Errorf("decoded reservation size = %d, want 64", size)
			}
			callbackMu.Lock()
			reserveCalls++
			callbackMu.Unlock()
			return func() {
				callbackMu.Lock()
				releaseCalls++
				callbackMu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := resolver.Close(); err != nil {
			t.Errorf("close object resolver: %v", err)
		}
	}()

	key := Reference{ObjectNumber: 10}
	stream := Stream{Data: []byte("5 0 42")}
	_, _, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("first decoded-object-stream lease: %v", err)
	}
	_, _, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		releaseFirst()
		t.Fatalf("second decoded-object-stream lease: %v", err)
	}

	start := make(chan struct{})
	var wait sync.WaitGroup
	wait.Add(2)
	go func() {
		defer wait.Done()
		<-start
		releaseFirst()
	}()
	go func() {
		defer wait.Done()
		<-start
		releaseSecond()
	}()
	close(start)
	wait.Wait()

	callbackMu.Lock()
	gotReserveCalls, gotReleaseCalls := reserveCalls, releaseCalls
	callbackMu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 1 {
		t.Fatalf("external decoded reservation callbacks = (%d reserve, %d release), want (1, 1)", gotReserveCalls, gotReleaseCalls)
	}

	resolver.decodedObjectStreamBudget.mu.Lock()
	remainingBudget := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingBudget != 0 {
		t.Fatalf("decoded budget after concurrent distinct-lease release = %d, want 0", remainingBudget)
	}
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remainingCalls != 0 {
		t.Fatalf("decoded in-flight calls after concurrent distinct-lease release = %d, want 0", remainingCalls)
	}
}

func TestDecodedObjectStreamCloseRacesDistinctLeaseReleases(t *testing.T) {
	var callbackMu sync.Mutex
	reserveCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reserveCalls++
			callbackMu.Unlock()
			return func() {
				callbackMu.Lock()
				releaseCalls++
				callbackMu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	key := Reference{ObjectNumber: 10}
	stream := Stream{Data: []byte("5 0 42")}
	_, _, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("first decoded-object-stream lease: %v", err)
	}
	_, _, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		releaseFirst()
		t.Fatalf("second decoded-object-stream lease: %v", err)
	}

	start := make(chan struct{})
	errs := make(chan error, 3)
	var wait sync.WaitGroup
	wait.Add(3)
	go func() {
		defer wait.Done()
		<-start
		releaseFirst()
	}()
	go func() {
		defer wait.Done()
		<-start
		releaseSecond()
	}()
	go func() {
		defer wait.Done()
		<-start
		errs <- resolver.Close()
	}()
	close(start)
	wait.Wait()
	close(errs)
	for closeErr := range errs {
		if closeErr != nil {
			t.Fatalf("Close racing with decoded lease releases: %v", closeErr)
		}
	}

	callbackMu.Lock()
	gotReserveCalls, gotReleaseCalls := reserveCalls, releaseCalls
	callbackMu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 1 {
		t.Fatalf("external decoded reservation callbacks = (%d reserve, %d release), want (1, 1)", gotReserveCalls, gotReleaseCalls)
	}

	resolver.mu.Lock()
	closed := resolver.closed
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if !closed {
		t.Fatal("resolver was not closed after concurrent Close")
	}
	if remainingCalls != 0 {
		t.Fatalf("decoded in-flight calls after Close/release race = %d, want 0", remainingCalls)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	remainingBudget := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingBudget != 0 {
		t.Fatalf("decoded budget after Close/release race = %d, want 0", remainingBudget)
	}
}

func TestDecodedObjectStreamCloseDoesNotWaitForExternalLeaseRelease(t *testing.T) {
	var callbackMu sync.Mutex
	reserveCalls := 0
	releaseCalls := 0
	callbackEntered := make(chan struct{})
	allowCallbackReturn := make(chan struct{})
	var unblockOnce sync.Once
	unblockCallback := func() {
		unblockOnce.Do(func() { close(allowCallbackReturn) })
	}
	defer unblockCallback()

	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reserveCalls++
			callbackMu.Unlock()
			return func() {
				callbackMu.Lock()
				releaseCalls++
				callbackMu.Unlock()
				close(callbackEntered)
				<-allowCallbackReturn
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	key := Reference{ObjectNumber: 10}
	stream := Stream{Data: []byte("5 0 42")}
	_, _, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("first decoded-object-stream lease: %v", err)
	}
	_, _, releaseFinal, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		releaseFirst()
		t.Fatalf("final decoded-object-stream lease: %v", err)
	}
	releaseFirst()

	releaseDone := make(chan struct{})
	go func() {
		releaseFinal()
		close(releaseDone)
	}()

	select {
	case <-callbackEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("final lease did not enter the external release callback")
	}

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- resolver.Close()
	}()
	select {
	case closeErr := <-closeDone:
		if closeErr != nil {
			t.Fatalf("Close while external release callback is blocked: %v", closeErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Resolver.Close blocked behind the external decoded-byte release callback")
	}

	unblockCallback()
	select {
	case <-releaseDone:
	case <-time.After(5 * time.Second):
		t.Fatal("final lease release did not finish after unblocking the external callback")
	}

	callbackMu.Lock()
	gotReserveCalls, gotReleaseCalls := reserveCalls, releaseCalls
	callbackMu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 1 {
		t.Fatalf("external decoded reservation callbacks = (%d reserve, %d release), want (1, 1)", gotReserveCalls, gotReleaseCalls)
	}

	resolver.mu.Lock()
	closed := resolver.closed
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if !closed {
		t.Fatal("resolver was not closed")
	}
	if remainingCalls != 0 {
		t.Fatalf("decoded in-flight calls after Close/release = %d, want 0", remainingCalls)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	remainingBudget := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingBudget != 0 {
		t.Fatalf("decoded budget after Close/release = %d, want 0", remainingBudget)
	}
}

func TestDecodedObjectStreamReservationCallbacksCanReenter(t *testing.T) {
	var resolver *ObjectResolver
	var err error
	var callbackMu sync.Mutex
	reserveCalls := 0
	releaseCalls := 0

	resolver, err = NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(size int64) (func(), error) {
			_ = resolver.CachedObjects()
			callbackMu.Lock()
			reserveCalls++
			callbackMu.Unlock()
			if size != 64 {
				return nil, fmt.Errorf("decoded reservation size = %d, want 64", size)
			}
			return func() {
				_ = resolver.CachedBytes()
				callbackMu.Lock()
				releaseCalls++
				callbackMu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	type acquireResult struct {
		release func()
		err     error
	}
	acquired := make(chan acquireResult, 1)
	go func() {
		_, _, release, acquireErr := resolver.acquireDecodedObjectStream(
			context.Background(),
			Reference{ObjectNumber: 10},
			Stream{Data: []byte("5 0 42")},
		)
		acquired <- acquireResult{release: release, err: acquireErr}
	}()

	var result acquireResult
	select {
	case result = <-acquired:
	case <-time.After(time.Second):
		t.Fatal("decoded reservation callback deadlocked while re-entering resolver")
	}
	if result.err != nil {
		t.Fatalf("acquireDecodedObjectStream: %v", result.err)
	}

	released := make(chan struct{})
	go func() {
		result.release()
		result.release()
		close(released)
	}()
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("decoded reservation release callback deadlocked while re-entering resolver")
	}

	callbackMu.Lock()
	gotReserveCalls, gotReleaseCalls := reserveCalls, releaseCalls
	callbackMu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 1 {
		t.Fatalf("reservation callbacks = (%d reserve, %d release), want (1, 1)", gotReserveCalls, gotReleaseCalls)
	}

	resolver.decodedObjectStreamBudget.mu.Lock()
	remainingBudget := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingBudget != 0 {
		t.Fatalf("decoded object-stream budget retained %d bytes after release, want 0", remainingBudget)
	}
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remainingCalls != 0 {
		t.Fatalf("decoded object-stream calls retained after release = %d, want 0", remainingCalls)
	}
}

func TestObjectResolverSharesObjectStreamHeaderIndex(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("resolver-source")), int64(len("resolver-source")), XRefTable{Entries: map[uint32]XRefEntry{}}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{
			"Type":  Name("ObjStm"),
			"N":     Number(2),
			"First": Number(8),
		},
		Data: []byte("5 0 6 3 42 [1 2]"),
	}
	decoded, call, release, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 10}, stream)
	if err != nil {
		t.Fatalf("acquire decoded object stream: %v", err)
	}
	defer release()

	const workers = 32
	headers := make([]*objectStreamHeader, workers)
	errs := make([]error, workers)
	var wait sync.WaitGroup
	wait.Add(workers)
	for i := 0; i < workers; i++ {
		go func(index int) {
			defer wait.Done()
			headers[index], errs[index] = resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
		}(i)
	}
	wait.Wait()
	for i := range headers {
		if errs[i] != nil {
			t.Fatalf("worker %d acquire header: %v", i, errs[i])
		}
		if headers[i] != headers[0] {
			t.Fatalf("worker %d received a different header index", i)
		}
	}
	if len(headers[0].numbers) != 2 || headers[0].numbers[0] != 5 || headers[0].numbers[1] != 6 {
		t.Fatalf("indexed object numbers = %v, want [5 6]", headers[0].numbers)
	}
	for i, expected := range []struct {
		number uint32
		index  uint32
		value  Object
	}{
		{number: 5, index: 0, value: Number(42)},
		{number: 6, index: 1, value: Array{Number(1), Number(2)}},
	} {
		got, parseErr := parseObjectStreamMemberContext(context.Background(), decoded, headers[0], expected.number, expected.index, resolver.objectStreamOptions())
		if parseErr != nil {
			t.Fatalf("parse indexed member %d: %v", i, parseErr)
		}
		if fmt.Sprint(got) != fmt.Sprint(expected.value) {
			t.Fatalf("indexed member %d = %#v, want %#v", i, got, expected.value)
		}
	}
	release()
	call.headerMu.Lock()
	retainedHeader := call.header
	call.headerMu.Unlock()
	if retainedHeader != nil {
		t.Fatal("last decoded-object-stream lease retained the parsed header index")
	}
}

func TestObjectResolverBudgetsObjectStreamHeaderIndex(t *testing.T) {
	var budgetMu sync.Mutex
	var reserved int64
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("resolver-source")), int64(len("resolver-source")), XRefTable{Entries: map[uint32]XRefEntry{}}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           1024,
		MaxConcurrentDecodedObjectStreamBytes: 1024,
		MaxConcurrentObjectStreamHeaderBytes:  2048,
		ReserveDecodedBytes: func(size int64) (func(), error) {
			budgetMu.Lock()
			reserved += size
			budgetMu.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() {
					budgetMu.Lock()
					reserved -= size
					budgetMu.Unlock()
				})
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{
			"Type":  Name("ObjStm"),
			"N":     Number(2),
			"First": Number(8),
		},
		Data: []byte("5 0 6 3 42 [1 2]"),
	}
	decoded, call, release, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 11}, stream)
	if err != nil {
		t.Fatalf("acquire decoded stream: %v", err)
	}
	if _, err := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions()); err != nil {
		t.Fatalf("acquire header index: %v", err)
	}
	budgetMu.Lock()
	gotReserved := reserved
	budgetMu.Unlock()
	wantReserved := resolver.opts.MaxDecodedObjectStreamBytes
	if gotReserved != wantReserved {
		t.Fatalf("parent reservation = %d, want decoded payload reservation %d", gotReserved, wantReserved)
	}
	release()
	budgetMu.Lock()
	gotReserved = reserved
	budgetMu.Unlock()
	if gotReserved != 0 {
		t.Fatalf("parent reservation after final lease = %d, want 0", gotReserved)
	}
}

func TestObjectResolverAggregateHeaderBudgetWaitsAndHonorsCancellation(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("resolver-source")), int64(len("resolver-source")), XRefTable{Entries: map[uint32]XRefEntry{}}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           1024,
		MaxConcurrentDecodedObjectStreamBytes: 2048,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(2),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{
			"Type":  Name("ObjStm"),
			"N":     Number(2),
			"First": Number(8),
		},
		Data: []byte("5 0 6 3 42 [1 2]"),
	}
	firstDecoded, firstCall, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 21}, stream)
	if err != nil {
		t.Fatalf("acquire first decoded stream: %v", err)
	}
	defer releaseFirst()
	if _, err := resolver.acquireObjectStreamHeader(context.Background(), firstCall, stream, firstDecoded, resolver.objectStreamOptions()); err != nil {
		t.Fatalf("acquire first header index: %v", err)
	}

	secondDecoded, secondCall, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 22}, stream)
	if err != nil {
		t.Fatalf("acquire second decoded stream: %v", err)
	}
	defer releaseSecond()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := resolver.acquireObjectStreamHeader(ctx, secondCall, stream, secondDecoded, resolver.objectStreamOptions()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second header acquisition error = %v, want context deadline exceeded", err)
	}

	releaseFirst()
	if _, err := resolver.acquireObjectStreamHeader(context.Background(), secondCall, stream, secondDecoded, resolver.objectStreamOptions()); err != nil {
		t.Fatalf("retry second header after first lease release: %v", err)
	}
}
func TestObjectResolverCanceledHeaderIndexWaiterDoesNotDisturbBuilder(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("resolver-source")), int64(len("resolver-source")), XRefTable{Entries: map[uint32]XRefEntry{}}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           1024,
		MaxConcurrentDecodedObjectStreamBytes: 1024,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(2),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{
			"Type":  Name("ObjStm"),
			"N":     Number(2),
			"First": Number(8),
		},
		Data: []byte("5 0 6 3 42 [1 2]"),
	}
	decoded, call, release, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 23}, stream)
	if err != nil {
		t.Fatalf("acquire decoded stream: %v", err)
	}
	defer release()

	// Occupy the entire independent header budget so the elected builder blocks
	// before allocating its index. A second caller then waits on that builder.
	if err := resolver.objectStreamHeaderBudget.acquire(context.Background(), objectStreamHeaderReservationSize(2)); err != nil {
		t.Fatalf("occupy header budget: %v", err)
	}
	builderDone := make(chan error, 1)
	go func() {
		_, buildErr := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
		builderDone <- buildErr
	}()

	deadline := time.Now().Add(time.Second)
	for {
		call.headerMu.Lock()
		building := call.headerBuilding != nil
		call.headerMu.Unlock()
		if building {
			break
		}
		if time.Now().After(deadline) {
			resolver.objectStreamHeaderBudget.release(objectStreamHeaderReservationSize(2))
			t.Fatal("header-index builder did not enter the budget wait")
		}
		time.Sleep(time.Millisecond)
	}

	waiterCtx, cancelWaiter := context.WithCancel(context.Background())
	waiterDone := make(chan error, 1)
	go func() {
		_, waitErr := resolver.acquireObjectStreamHeader(waiterCtx, call, stream, decoded, resolver.objectStreamOptions())
		waiterDone <- waitErr
	}()
	cancelWaiter()
	if waitErr := <-waiterDone; !errors.Is(waitErr, context.Canceled) {
		resolver.objectStreamHeaderBudget.release(objectStreamHeaderReservationSize(2))
		t.Fatalf("canceled header waiter error = %v, want context.Canceled", waitErr)
	}

	resolver.objectStreamHeaderBudget.release(objectStreamHeaderReservationSize(2))
	if buildErr := <-builderDone; buildErr != nil {
		t.Fatalf("header-index builder failed after budget release: %v", buildErr)
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != objectStreamHeaderReservationSize(2) {
		t.Fatalf("header-index budget while decoded lease is held = %d, want %d", used, objectStreamHeaderReservationSize(2))
	}
	release()
	resolver.objectStreamHeaderBudget.mu.Lock()
	used = resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("header-index budget after final decoded lease release = %d, want 0", used)
	}
}

func TestObjectStreamHeaderBudgetRemainsLeasedAcrossResolverClose(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("resolver-source")), int64(len("resolver-source")), XRefTable{Entries: map[uint32]XRefEntry{}}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           1024,
		MaxConcurrentDecodedObjectStreamBytes: 1024,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(2),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{
			"Type":  Name("ObjStm"),
			"N":     Number(2),
			"First": Number(8),
		},
		Data: []byte("5 0 6 3 42 [1 2]"),
	}
	decoded, call, release, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 24}, stream)
	if err != nil {
		t.Fatalf("acquire decoded stream: %v", err)
	}
	if _, err := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions()); err != nil {
		release()
		t.Fatalf("build object-stream header index: %v", err)
	}

	if err := resolver.Close(); err != nil {
		release()
		t.Fatalf("close resolver with active object-stream lease: %v", err)
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != objectStreamHeaderReservationSize(2) {
		release()
		t.Fatalf("header-index budget after Close = %d, want the full header reservation while lease is active", used)
	}

	// Close prevents new resolver work, but the active lease still owns both
	// the decoded payload and its immutable index until its final release.
	if got, err := parseObjectStreamMemberContext(context.Background(), decoded, call.header, 5, 0, resolver.objectStreamOptions()); err != nil || got == nil {
		release()
		t.Fatalf("parse member using active header lease after Close: value=%v error=%v", got, err)
	}
	release()
	resolver.objectStreamHeaderBudget.mu.Lock()
	used = resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("header-index budget after final lease release = %d, want 0", used)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if decodedUsed != 0 {
		t.Fatalf("decoded payload budget after final lease release = %d, want 0", decodedUsed)
	}
}

func TestObjectStreamHeaderIndexParseFailureReturnsReservation(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("resolver-source")), int64(len("resolver-source")), XRefTable{Entries: map[uint32]XRefEntry{}}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           1024,
		MaxConcurrentDecodedObjectStreamBytes: 2048,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(2),
	})
	if err != nil {
		t.Fatal(err)
	}
	badStream := Stream{
		Dictionary: Dictionary{
			"Type":  Name("ObjStm"),
			"N":     Number(2),
			"First": Number(8),
		},
		Data: []byte("5 x 6 3 42"),
	}
	decoded, badCall, releaseBad, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 25}, badStream)
	if err != nil {
		t.Fatalf("acquire malformed decoded stream: %v", err)
	}
	if _, err := resolver.acquireObjectStreamHeader(context.Background(), badCall, badStream, decoded, resolver.objectStreamOptions()); err == nil {
		releaseBad()
		t.Fatal("malformed object-stream header unexpectedly indexed")
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != 0 {
		releaseBad()
		t.Fatalf("header-index budget after parse failure = %d, want 0", used)
	}

	goodStream := Stream{
		Dictionary: Dictionary{
			"Type":  Name("ObjStm"),
			"N":     Number(2),
			"First": Number(8),
		},
		Data: []byte("5 0 6 3 42 [1 2]"),
	}
	goodDecoded, goodCall, releaseGood, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 26}, goodStream)
	if err != nil {
		releaseBad()
		t.Fatalf("acquire valid decoded stream after failed build: %v", err)
	}
	if _, err := resolver.acquireObjectStreamHeader(context.Background(), goodCall, goodStream, goodDecoded, resolver.objectStreamOptions()); err != nil {
		releaseGood()
		releaseBad()
		t.Fatalf("build valid header index after failed build: %v", err)
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	used = resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != objectStreamHeaderReservationSize(2) {
		releaseGood()
		releaseBad()
		t.Fatalf("header-index budget after successful retry = %d, want %d", used, objectStreamHeaderReservationSize(2))
	}

	releaseGood()
	releaseBad()
	resolver.objectStreamHeaderBudget.mu.Lock()
	used = resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("header-index budget after releasing both decoded leases = %d, want 0", used)
	}
}

func TestObjectResolverRejectsHeaderIndexAboveBudget(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("resolver-source")), int64(len("resolver-source")), XRefTable{Entries: map[uint32]XRefEntry{}}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           1024,
		MaxConcurrentDecodedObjectStreamBytes: 1024,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(2) - 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{
			"Type":  Name("ObjStm"),
			"N":     Number(2),
			"First": Number(8),
		},
		Data: []byte("5 0 6 3 42 [1 2]"),
	}
	decoded, call, release, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 12}, stream)
	if err != nil {
		t.Fatalf("acquire decoded stream: %v", err)
	}
	defer release()
	if _, err := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions()); !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("header index error = %v, want ErrResourceLimit", err)
	}
}

func BenchmarkObjectStreamCachedHeaderMembers(b *testing.B) {
	const members = 1000
	var headerBytes bytes.Buffer
	for i := 0; i < members; i++ {
		if _, err := fmt.Fprintf(&headerBytes, "%d %d ", i+1, i*5); err != nil {
			b.Fatal(err)
		}
	}
	decoded := append(headerBytes.Bytes(), bytes.Repeat([]byte("null "), members)...)
	stream := Stream{Dictionary: Dictionary{
		"Type":  Name("ObjStm"),
		"N":     Number(members),
		"First": Number(headerBytes.Len()),
	}}
	opts := ObjectStreamOptions{MaxObjects: members, MaxDecodedBytes: int64(len(decoded))}
	index, err := parseObjectStreamHeaderContext(context.Background(), stream, decoded, opts)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(decoded)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for member := 0; member < members; member++ {
			if _, err := parseObjectStreamMemberContext(context.Background(), decoded, index, uint32(member+1), uint32(member), opts); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func TestObjectStreamMemberRejectsTrailingObject(t *testing.T) {
	decoded := []byte("5 0 42 null")
	stream := Stream{Dictionary: Dictionary{
		"Type":  Name("ObjStm"),
		"N":     Number(1),
		"First": Number(4),
	}, Data: decoded}
	if _, err := parseObjectStreamDecoded(stream, decoded, 5, 0, ObjectStreamOptions{MaxDecodedBytes: 64}); err == nil || !strings.Contains(err.Error(), "unexpected trailing token") {
		t.Fatalf("parse object-stream member error = %v, want trailing-token rejection", err)
	}
}

func TestObjectStreamRejectsEmptyUnrequestedFinalMember(t *testing.T) {
	// The requested first member is valid, but the second member starts exactly
	// at the end of the decoded payload and therefore has an empty data range.
	decoded := []byte("5 0 6 4 null")
	stream := Stream{Dictionary: Dictionary{
		"Type":  Name("ObjStm"),
		"N":     Number(2),
		"First": Number(8),
	}, Data: decoded}
	if _, err := parseObjectStreamDecoded(stream, decoded, 5, 0, ObjectStreamOptions{MaxDecodedBytes: 64}); err == nil || !strings.Contains(err.Error(), "non-empty data range") {
		t.Fatalf("parse object stream error = %v, want empty final member rejection", err)
	}
}

func TestObjectStreamHeaderRejectsMalformedMemberMetadata(t *testing.T) {
	cases := []struct {
		name     string
		first    Number
		data     string
		wantText string
	}{
		{
			name:     "duplicate object number",
			first:    8,
			data:     "5 0 5 4 42 null",
			wantText: "duplicate object number",
		},
		{
			name:     "first member offset is not zero",
			first:    8,
			data:     "5 1 6 4 42 null",
			wantText: "first object stream member offset must be zero",
		},
		{
			name:     "unrequested final member offset is outside data",
			first:    8,
			data:     "5 0 6 4 42",
			wantText: "object stream member offset does not identify a non-empty data range",
		},
		{
			name:     "header contains more than N pairs",
			first:    12,
			data:     "5 0 6 4 7 8 42 null",
			wantText: "object stream header contains more than /N pairs",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stream := Stream{
				Dictionary: Dictionary{
					"Type":  Name("ObjStm"),
					"N":     Number(2),
					"First": tc.first,
				},
				Data: []byte(tc.data),
			}
			_, err := parseObjectStreamDecoded(stream, stream.Data, 5, 0, ObjectStreamOptions{MaxDecodedBytes: 64})
			if err == nil || !strings.Contains(err.Error(), tc.wantText) {
				t.Fatalf("parse malformed object-stream header error = %v, want %q", err, tc.wantText)
			}
		})
	}
}

// A compressed member occupies the complete byte range up to the next
// member (or the end of the decoded object stream). A valid object prefix
// must not hide a second object or arbitrary trailing syntax in that range.
func TestObjectStreamMemberRejectsTrailingObjectToken(t *testing.T) {
	stream := Stream{
		Dictionary: Dictionary{
			"Type":  Name("ObjStm"),
			"N":     Number(1),
			"First": Number(4),
		},
		Data: []byte("5 0 42 99"),
	}

	_, err := parseObjectStream(stream, 5, 0, ObjectStreamOptions{})
	if err == nil || !strings.Contains(err.Error(), "unexpected trailing token") {
		t.Fatalf("parse compressed member error = %v, want trailing-token rejection", err)
	}
}

func TestObjectResolverRejectsNestedOrSelfReferentialObjectStreamContainers(t *testing.T) {
	tests := []struct {
		name    string
		entries map[uint32]XRefEntry
		wantErr string
	}{
		{
			name: "object stream container is itself compressed",
			entries: map[uint32]XRefEntry{
				5:  {Kind: XRefCompressed, ObjectStream: 10, ObjectStreamIndex: 0},
				10: {Kind: XRefCompressed, ObjectStream: 20, ObjectStreamIndex: 0},
				20: {Kind: XRefInUse, Offset: 0, Generation: 0},
			},
			wantErr: "object stream 10 is not a normal in-use object",
		},
		{
			name: "compressed object references itself as container",
			entries: map[uint32]XRefEntry{
				5: {Kind: XRefCompressed, ObjectStream: 5, ObjectStreamIndex: 0},
			},
			wantErr: "compressed object 5 cannot contain itself",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolver, err := NewObjectResolver(
				bytes.NewReader([]byte("object-stream-container")),
				int64(len("object-stream-container")),
				XRefTable{Entries: tt.entries},
				ResolverOptions{},
			)
			if err != nil {
				t.Fatalf("NewObjectResolver() error = %v", err)
			}
			_, err = resolver.Resolve(Reference{ObjectNumber: 5, Generation: 0})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Resolve(object 5) error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func FuzzParseObjectStreamDecodedBounds(f *testing.F) {
	f.Add(append([]byte{1, 8, 0, 4}, []byte("5 0 6 4 42 true")...))
	f.Add(append([]byte{1, 8, 0, 4}, []byte("5 0 5 4 42 null")...))
	f.Add(append([]byte{0, 0, 0, 0}, []byte("not an object-stream header")...))

	f.Fuzz(func(t *testing.T, input []byte) {
		const maxInputBytes = (1 << 20) + 4
		if len(input) < 4 || len(input) > maxInputBytes {
			return
		}

		decoded := input[4:]
		first := uint64(input[1]) % (uint64(len(decoded)) + 1)
		stream := Stream{
			Dictionary: Dictionary{
				"Type":  Name("ObjStm"),
				"N":     Number(uint64(input[0]%16) + 1),
				"First": Number(first),
			},
			Data: decoded,
		}
		_, _ = parseObjectStreamDecoded(
			stream,
			decoded,
			uint32(input[3])+1,
			uint32(input[2]),
			ObjectStreamOptions{MaxObjects: 16, MaxDecodedBytes: 1 << 20},
		)
	})
}

func FuzzDecodeObjectStreamFlateBounds(f *testing.F) {
	compress := func(data []byte) []byte {
		var encoded bytes.Buffer
		writer := zlib.NewWriter(&encoded)
		if _, err := writer.Write(data); err != nil {
			f.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			f.Fatal(err)
		}
		return encoded.Bytes()
	}

	valid := compress([]byte("bounded object-stream payload"))
	f.Add(valid)
	f.Add(append(append([]byte(nil), valid...), 0))
	corruptChecksum := append([]byte(nil), valid...)
	corruptChecksum[len(corruptChecksum)-1] ^= 0xff
	f.Add(corruptChecksum)
	f.Add(valid[:len(valid)-1])
	f.Add(compress(bytes.Repeat([]byte("A"), (1<<20)+1)))

	f.Fuzz(func(t *testing.T, encoded []byte) {
		const maxEncodedBytes = 1 << 20
		if len(encoded) == 0 || len(encoded) > maxEncodedBytes {
			return
		}
		stream := Stream{
			Dictionary: Dictionary{"Filter": Name("FlateDecode")},
			Data:       encoded,
		}
		_, _ = decodeObjectStreamDataContext(context.Background(), stream, 1<<20)
	})
}

func TestDecodeObjectStreamDataChecksCancellationBeforeDecoderInitialization(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte("bounded payload")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	ctx := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: 2}
	stream := Stream{
		Dictionary: Dictionary{"Filter": Name("FlateDecode")},
		Data:       encoded.Bytes(),
	}
	decoded, err := decodeObjectStreamDataContext(ctx, stream, 64)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("decodeObjectStreamDataContext() error = %v, want context.Canceled", err)
	}
	if decoded != nil {
		t.Fatalf("decodeObjectStreamDataContext() returned %q after cancellation", decoded)
	}
	if ctx.checks != 2 {
		t.Fatalf("context Err() checks = %d, want cancellation at decoder-initialization check (2)", ctx.checks)
	}
}


func TestDecodeObjectStreamDataCancellationOverridesDecoderInitializationError(t *testing.T) {
	ctx := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: 3}
	stream := Stream{
		Dictionary: Dictionary{"Filter": Name("FlateDecode")},
		Data:       []byte("not a valid zlib stream"),
	}
	decoded, err := decodeObjectStreamDataContext(ctx, stream, 64)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("decodeObjectStreamDataContext() error = %v, want context.Canceled after decoder initialization", err)
	}
	if decoded != nil {
		t.Fatalf("decodeObjectStreamDataContext() returned %q after cancellation", decoded)
	}
	if ctx.checks != 3 {
		t.Fatalf("context Err() checks = %d, want cancellation at post-initialization check (3)", ctx.checks)
	}
}

func TestDecodeObjectStreamDataChecksCancellationBeforeReturningUnfilteredData(t *testing.T) {
	ctx := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: 2}
	stream := Stream{Data: []byte("payload")}
	decoded, err := decodeObjectStreamDataContext(ctx, stream, 64)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("decodeObjectStreamDataContext() error = %v, want context.Canceled", err)
	}
	if decoded != nil {
		t.Fatalf("decodeObjectStreamDataContext() returned %q after cancellation", decoded)
	}
	if ctx.checks != 2 {
		t.Fatalf("context Err() checks = %d, want cancellation before returning unfiltered data (2)", ctx.checks)
	}
}

func TestDecodeObjectStreamDataValidatesUnfilteredBudgetBeforeLateCancellation(t *testing.T) {
	ctx := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: 2}
	stream := Stream{Data: []byte("payload")}
	decoded, err := decodeObjectStreamDataContext(ctx, stream, 3)
	if !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("decodeObjectStreamDataContext() error = %v, want ErrResourceLimit", err)
	}
	if decoded != nil {
		t.Fatalf("decodeObjectStreamDataContext() returned %q for an over-budget stream", decoded)
	}
	if ctx.checks != 1 {
		t.Fatalf("context Err() checks = %d, want no late cancellation check after budget rejection (1)", ctx.checks)
	}
}

func TestDecodeObjectStreamDataRejectsInvalidDecodedBudgetBeforeFilterHandling(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stream Stream
	}{
		{
			name:   "unfiltered",
			stream: Stream{Data: []byte("payload")},
		},
		{
			name: "malformed Flate stream",
			stream: Stream{
				Dictionary: Dictionary{"Filter": Name("FlateDecode")},
				Data:       []byte("not a zlib stream"),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodeObjectStreamDataContext(context.Background(), tc.stream, -1)
			if err == nil || err.Error() != "invalid decoded object stream budget -1" {
				t.Fatalf("decode error = %v, want invalid decoded object stream budget -1", err)
			}
		})
	}
}

type objectStreamTerminalReadResultReader struct {
	data []byte
	err  error
}

func (r objectStreamTerminalReadResultReader) Read(p []byte) (int, error) {
	n := copy(p, r.data)
	return n, r.err
}

type objectStreamNoProgressReader struct{}

func (objectStreamNoProgressReader) Read([]byte) (int, error) {
	return 0, nil
}

func TestReadObjectStreamBoundedChecksCancellationBeforeOutputAllocations(t *testing.T) {
	t.Run("initial buffer", func(t *testing.T) {
		reader := bytes.NewReader([]byte("payload"))
		ctx := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: 1}
		got, err := readObjectStreamBoundedContext(ctx, reader, 64)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("bounded read error = %v, want context.Canceled", err)
		}
		if got != nil {
			t.Fatalf("bounded read returned partial output %q after cancellation", got)
		}
		if reader.Len() != len("payload") {
			t.Fatalf("reader remaining bytes = %d, want %d (no read before initial allocation)", reader.Len(), len("payload"))
		}
	})

	t.Run("growth buffer", func(t *testing.T) {
		reader := bytes.NewReader(bytes.Repeat([]byte{'x'}, (32<<10)+(8<<10)))
		ctx := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: 6}
		got, err := readObjectStreamBoundedContext(ctx, reader, 64<<10)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("bounded read error = %v, want context.Canceled", err)
		}
		if got != nil {
			t.Fatalf("bounded read returned partial output of %d bytes after cancellation", len(got))
		}
		if ctx.checks != 6 {
			t.Fatalf("context Err() checks = %d, want cancellation at growth-allocation check (6)", ctx.checks)
		}
	})
}

func TestReadObjectStreamBoundedAcceptsDataWithEOF(t *testing.T) {
	payload := []byte("complete payload")
	got, err := readObjectStreamBounded(objectStreamTerminalReadResultReader{data: payload, err: io.EOF}, int64(len(payload)))
	if err != nil {
		t.Fatalf("bounded read with data and EOF: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("bounded read = %q, want %q", got, payload)
	}
}

func TestReadObjectStreamBoundedRejectsReaderNoProgress(t *testing.T) {
	_, err := readObjectStreamBounded(objectStreamNoProgressReader{}, 16)
	if !errors.Is(err, io.ErrNoProgress) {
		t.Fatalf("bounded read error = %v, want io.ErrNoProgress", err)
	}
}

func TestReadObjectStreamBoundedRejectsPartialDataWithReaderError(t *testing.T) {
	readErr := errors.New("decoded stream read failure")
	got, err := readObjectStreamBounded(objectStreamTerminalReadResultReader{
		data: []byte("partial payload"),
		err:  readErr,
	}, 64)
	if !errors.Is(err, readErr) {
		t.Fatalf("bounded read error = %v, want original reader error %v", err, readErr)
	}
	if got != nil {
		t.Fatalf("bounded read returned partial payload %q alongside an error", got)
	}
}

type cancelWithInvalidReadCountReader struct {
	cancel context.CancelFunc
	count  int
}

func (r cancelWithInvalidReadCountReader) Read([]byte) (int, error) {
	r.cancel()
	return r.count, nil
}

func TestReadObjectStreamBoundedCancellationPrecedesInvalidReadCount(t *testing.T) {
	for _, count := range []int{-1, 3} {
		t.Run(fmt.Sprintf("count_%d", count), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			reader := cancelWithInvalidReadCountReader{cancel: cancel, count: count}
			_, err := readObjectStreamBoundedContext(ctx, reader, 1)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("bounded read error = %v, want context.Canceled", err)
			}
			if strings.Contains(err.Error(), "invalid decoded object stream read count") {
				t.Fatalf("bounded read reported invalid count instead of cancellation: %v", err)
			}
		})
	}
}


func TestObjectStreamHeaderContextCancelsDuringLongComment(t *testing.T) {
	header := append([]byte("%"), bytes.Repeat([]byte{'x'}, 1<<20)...)
	header = append(header, '\n', '5', ' ', '0')
	decoded := append(append([]byte(nil), header...), []byte("null")...)
	stream := Stream{Dictionary: Dictionary{
		"Type":  Name("ObjStm"),
		"N":     Number(1),
		"First": Number(len(header)),
	}}
	ctx := &cancelAfterChecksContext{Context: context.Background(), cancelAfter: 3}
	if index, err := parseObjectStreamHeaderContext(ctx, stream, decoded, ObjectStreamOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("parseObjectStreamHeaderContext() = (%#v, %v), want context.Canceled", index, err)
	}
}

type cancelAtErrCheckContext struct {
	context.Context
	checks int
	cancelAt int
}

func (c *cancelAtErrCheckContext) Err() error {
	c.checks++
	if c.checks >= c.cancelAt {
		return context.Canceled
	}
	return nil
}

func TestParseObjectContextChecksCancellationBeforeReturningObject(t *testing.T) {
	baseline := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: 1 << 30}
	value, err := ParseObjectContext(baseline, []byte("null"), ParserOptions{})
	if err != nil {
		t.Fatalf("ParseObjectContext() baseline error = %v", err)
	}
	if _, ok := value.(Null); !ok {
		t.Fatalf("ParseObjectContext() baseline value = %#v, want Null", value)
	}

	ctx := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: baseline.checks}
	value, err = ParseObjectContext(ctx, []byte("null"), ParserOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseObjectContext() error = %v, want context.Canceled", err)
	}
	if value != nil {
		t.Fatalf("ParseObjectContext() returned %#v after final cancellation", value)
	}
	if ctx.checks != baseline.checks {
		t.Fatalf("context Err() checks = %d, want final return check %d", ctx.checks, baseline.checks)
	}
}

func TestParseObjectContextCancelsBeforeConsumingBufferedToken(t *testing.T) {
	ctx := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: 9}
	value, err := ParseObjectContext(ctx, []byte("1"), ParserOptions{})
	if value != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseObjectContext() = (%#v, %v), want nil and context.Canceled", value, err)
	}
	if ctx.checks < ctx.cancelAt {
		t.Fatalf("context checks = %d, want cancellation at %d", ctx.checks, ctx.cancelAt)
	}
}

func TestParseObjectContextCancelsDuringDirectTokenRead(t *testing.T) {
	ctx := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: 3}
	value, err := ParseObjectContext(ctx, []byte("null"), ParserOptions{})
	if value != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseObjectContext() = (%#v, %v), want nil and context.Canceled", value, err)
	}
	if ctx.checks < ctx.cancelAt {
		t.Fatalf("context checks = %d, want cancellation at %d", ctx.checks, ctx.cancelAt)
	}
}

func TestParseObjectContextCancelsDuringNestedArrayTraversal(t *testing.T) {
	member := []byte("[" + strings.Repeat("1 ", 1<<14) + "]")
	ctx := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: 12}
	value, err := ParseObjectContext(ctx, member, ParserOptions{})
	if value != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseObjectContext() = (%#v, %v), want nil and context.Canceled", value, err)
	}
	if ctx.checks < ctx.cancelAt {
		t.Fatalf("context checks = %d, want cancellation at %d", ctx.checks, ctx.cancelAt)
	}
}

func TestObjectStreamMemberContextCancelsDuringNestedArrayTraversal(t *testing.T) {
	member := []byte("[" + strings.Repeat("1 ", 1<<14) + "]")
	decoded := append([]byte("5 0 "), member...)
	header := &objectStreamHeader{
		first:      4,
		dataLength: uint64(len(decoded) - 4),
		numbers:    []uint32{5},
		offsets:    []uint32{0},
	}
	ctx := &cancelAtErrCheckContext{Context: context.Background(), cancelAt: 12}
	value, err := parseObjectStreamMemberContext(ctx, decoded, header, 5, 0, ObjectStreamOptions{})
	if value != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("parseObjectStreamMemberContext() = (%#v, %v), want nil and context.Canceled", value, err)
	}
	if ctx.checks < ctx.cancelAt {
		t.Fatalf("context checks = %d, want cancellation at %d", ctx.checks, ctx.cancelAt)
	}
}


type cancelAtObjectStreamHeaderAllocationContext struct {
	context.Context
	checks    int
	cancelAt  int
	cancel    context.CancelFunc
}

func (c *cancelAtObjectStreamHeaderAllocationContext) Err() error {
	c.checks++
	if c.checks == c.cancelAt {
		c.cancel()
	}
	return c.Context.Err()
}

func TestParseObjectStreamHeaderContextChecksCancellationBeforeAllocation(t *testing.T) {
	base, cancel := context.WithCancel(context.Background())
	ctx := &cancelAtObjectStreamHeaderAllocationContext{
		Context:  base,
		cancelAt: 2,
		cancel:   cancel,
	}
	decoded := []byte("5 0 42")
	stream := Stream{
		Dictionary: Dictionary{
			"Type":  Name("ObjStm"),
			"N":     Number(1),
			"First": Number(4),
		},
	}
	header, err := parseObjectStreamHeaderContext(ctx, stream, decoded, ObjectStreamOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("parseObjectStreamHeaderContext() error = %v, want context.Canceled", err)
	}
	if header != nil {
		t.Fatalf("parseObjectStreamHeaderContext() header = %#v, want nil", header)
	}
	if ctx.checks != 2 {
		t.Fatalf("context Err() checks = %d, want cancellation at pre-allocation check (2)", ctx.checks)
	}
}


func TestObjectStreamMemberCountHasAbsoluteCeiling(t *testing.T) {
	opts := normalizeObjectStreamOptions(ObjectStreamOptions{MaxObjects: maxObjectStreamMembers + 1})
	if opts.MaxObjects != maxObjectStreamMembers {
		t.Fatalf("normalized MaxObjects = %d, want hard ceiling %d", opts.MaxObjects, maxObjectStreamMembers)
	}

	n := uint64(maxObjectStreamMembers) + 1
	stream := Stream{Dictionary: Dictionary{
		"Type":  Name("ObjStm"),
		"N":     Number(n),
		"First": Number(n * 4),
	}}
	if _, _, err := validateObjectStreamMetadata(stream, 0, ObjectStreamOptions{MaxObjects: maxObjectStreamMembers + 1}); !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("validateObjectStreamMetadata() error = %v, want ErrResourceLimit", err)
	}
}


func TestObjectResolverInvalidCompressedMemberIndexDoesNotPoisonSharedHeader(t *testing.T) {
	data, xref := makeObjectStreamPDF(t, true)
	invalidEntry := xref.Entries[5]
	invalidEntry.ObjectStreamIndex = 2
	xref.Entries[5] = invalidEntry

	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 5}); err == nil {
		t.Fatal("compressed member with an out-of-range object-stream index unexpectedly resolved")
	}

	// Per-member metadata validation must reject the bad xref index before a
	// decoded-call/header cache is created. The same container remains usable
	// for a different member whose index is valid.
	resolver.mu.Lock()
	callsAfterInvalidMember := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if callsAfterInvalidMember != 0 {
		t.Fatalf("decoded object-stream calls after invalid member = %d, want 0", callsAfterInvalidMember)
	}

	valid, err := resolver.Resolve(Reference{ObjectNumber: 6})
	if err != nil {
		t.Fatalf("resolve valid sibling after invalid member: %v", err)
	}
	array, ok := valid.Value.(Array)
	if !ok || len(array) != 2 || array[0] != Number(1) || array[1] != Number(2) {
		t.Fatalf("valid sibling value = %#v, want [1 2]", valid.Value)
	}
}
