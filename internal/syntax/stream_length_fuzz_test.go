package syntax

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const indirectStreamLengthFixturePrefix = "1 0 obj << /Length 2 0 R >>\nstream\nDATA\nendstream\nendobj\n"

func resolveIndirectStreamLengthFixture(value []byte) (Stream, error) {
	return resolveIndirectStreamLengthFixtureWithXRef(value, &XRefEntry{Kind: XRefInUse}, 2, 0)
}

func resolveIndirectStreamLengthFixtureWithXRef(value []byte, lengthEntry *XRefEntry, bodyObjectNumber uint32, bodyGeneration uint16) (Stream, error) {
	if len(value) > 4096 {
		return Stream{}, ErrResourceLimit
	}
	data := []byte(indirectStreamLengthFixturePrefix)
	lengthOffset := uint64(len(data))
	data = append(data, []byte(fmt.Sprintf("%d %d obj ", bodyObjectNumber, bodyGeneration))...)
	data = append(data, value...)
	data = append(data, []byte(" endobj\n")...)

	entries := map[uint32]XRefEntry{1: {Kind: XRefInUse, Offset: 0}}
	if lengthEntry != nil {
		entry := *lengthEntry
		if entry.Offset == 0 {
			entry.Offset = lengthOffset
		}
		entries[2] = entry
	}
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: entries}, ResolverOptions{
		InitialReadBytes:       64,
		MaxObjectBytes:         4096,
		MaxCachedBytes:         8192,
		MaxConcurrentReadBytes: 8192,
	})
	if err != nil {
		return Stream{}, err
	}
	object, err := resolver.Resolve(Reference{ObjectNumber: 1})
	if err != nil {
		return Stream{}, err
	}
	stream, ok := object.Value.(Stream)
	if !ok {
		return Stream{}, nil
	}
	return stream, nil
}

// FuzzObjectResolverIndirectStreamLength exercises indirect /Length lookup
// through the complete raw-object parser and XRef-backed resolver path.
func FuzzObjectResolverIndirectStreamLength(f *testing.F) {
	for _, value := range [][]byte{
		[]byte("4"),
		[]byte("+4"),
		[]byte("-4"),
		[]byte("4.00000000000000001"),
		[]byte("9223372036854775808"),
		[]byte("(not a number)"),
		[]byte("3 0 R"),
		[]byte("null"),
	} {
		f.Add(value)
	}
	f.Fuzz(func(t *testing.T, value []byte) {
		if len(value) > 4096 {
			t.Skip()
		}
		_, _ = resolveIndirectStreamLengthFixture(value)
	})
}

// TestObjectResolverIndirectStreamLengthFuzzSeeds locks exact integer
// acceptance and malformed indirect length-object rejection.
func TestObjectResolverIndirectStreamLengthFuzzSeeds(t *testing.T) {
	tests := []struct {
		name      string
		value     []byte
		wantError string
	}{
		{name: "exact integer", value: []byte("4")},
		{name: "explicit positive sign", value: []byte("+4")},
		{name: "negative integer", value: []byte("-4"), wantError: "must resolve to an integer within"},
		{name: "fraction rounded to integer", value: []byte("4.00000000000000001"), wantError: "must resolve to an integer within"},
		{name: "signed 64-bit overflow", value: []byte("9223372036854775808"), wantError: "must resolve to an integer within"},
		{name: "string object", value: []byte("(not a number)"), wantError: "must resolve to an integer within"},
		{name: "nested reference", value: []byte("3 0 R"), wantError: "must resolve to an integer within"},
		{name: "null object", value: []byte("null"), wantError: "must resolve to an integer within"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stream, err := resolveIndirectStreamLengthFixture(tc.value)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("resolve indirect stream length = %v, want error containing %q", err, tc.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolve indirect stream length: %v", err)
			}
			if !bytes.Equal(stream.Data, []byte("DATA")) {
				t.Fatalf("stream data = %q, want DATA", stream.Data)
			}
		})
	}
}

// TestObjectResolverIndirectStreamLengthXRefStates exercises the XRef checks
// performed before reading the indirect /Length scalar and the body identity
// check performed after parsing it.
func TestObjectResolverIndirectStreamLengthXRefStates(t *testing.T) {
	tests := []struct {
		name             string
		entry            *XRefEntry
		bodyObjectNumber uint32
		bodyGeneration   uint16
		wantError        string
	}{
		{name: "missing entry", wantError: "stream length object 2 is not in use"},
		{name: "free entry", entry: &XRefEntry{Kind: XRefFree}, wantError: "stream length object 2 is not in use"},
		{name: "generation mismatch", entry: &XRefEntry{Kind: XRefInUse, Generation: 1}, wantError: "stream length object 2 generation mismatch"},
		{name: "offset outside file", entry: &XRefEntry{Kind: XRefInUse, Offset: uint64(len(indirectStreamLengthFixturePrefix) + len("2 0 obj 4 endobj\n") + 1)}, wantError: "stream length object 2 offset is outside file"},
		{name: "body identity mismatch", entry: &XRefEntry{Kind: XRefInUse}, bodyObjectNumber: 3, wantError: "stream length object identity mismatch"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resolveIndirectStreamLengthFixtureWithXRef([]byte("4"), tc.entry, tc.bodyObjectNumber, tc.bodyGeneration)
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("resolve indirect stream length error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

func TestObjectResolverIndirectStreamLengthParseFailureReleasesReadBudget(t *testing.T) {
	data := append([]byte(indirectStreamLengthFixturePrefix), []byte("2 0 obj (unterminated endobj\n")...)
	lengthOffset := uint64(len(indirectStreamLengthFixturePrefix))
	var acquired, released, active int
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{
			1: {Kind: XRefInUse, Offset: 0},
			2: {Kind: XRefInUse, Offset: lengthOffset},
		},
	}, ResolverOptions{
		InitialReadBytes:       64,
		MaxObjectBytes:         4096,
		MaxCachedBytes:         8192,
		MaxConcurrentReadBytes: 8192,
		ReserveReadBytes: func(size int64) (func(), error) {
			acquired++
			active++
			var once sync.Once
			return func() {
				once.Do(func() {
					released++
					active--
				})
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err == nil {
		t.Fatal("expected malformed indirect stream length object to fail")
	}
	if acquired < 2 || released != acquired || active != 0 {
		t.Fatalf("read reservations acquired=%d released=%d active=%d, want at least 2 acquisitions, every reservation released, and no active reservations", acquired, released, active)
	}
}

func TestObjectResolverIndirectStreamLengthReadReservationFailureReleasesBudget(t *testing.T) {
	data := append([]byte(indirectStreamLengthFixturePrefix), []byte("2 0 obj 4 endobj\n")...)
	lengthOffset := uint64(len(indirectStreamLengthFixturePrefix))
	var calls, released, active int
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{
			1: {Kind: XRefInUse, Offset: 0},
			2: {Kind: XRefInUse, Offset: lengthOffset},
		},
	}, ResolverOptions{
		InitialReadBytes:       64,
		MaxObjectBytes:         4096,
		MaxCachedBytes:         8192,
		MaxConcurrentReadBytes: 8192,
		ReserveReadBytes: func(size int64) (func(), error) {
			calls++
			if calls == 1 {
				return nil, errors.New("injected read reservation failure")
			}
			active++
			var once sync.Once
			return func() {
				once.Do(func() {
					released++
					active--
				})
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err == nil || !strings.Contains(err.Error(), "injected read reservation failure") {
		t.Fatalf("first resolve error = %v, want injected reservation failure", err)
	}
	object, err := resolver.Resolve(Reference{ObjectNumber: 1})
	if err != nil {
		t.Fatalf("resolve after reservation failure: %v", err)
	}
	stream, ok := object.Value.(Stream)
	if !ok || !bytes.Equal(stream.Data, []byte("DATA")) {
		t.Fatalf("resolved value = %#v, want stream DATA", object.Value)
	}
	if calls < 3 || released != calls-1 || active != 0 {
		t.Fatalf("read reservations calls=%d released=%d active=%d, want first failure and all later reservations released", calls, released, active)
	}
}

func TestObjectResolverReadBudgetCancellationReleasesReadSlot(t *testing.T) {
	data := []byte("0123456789")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
		InitialReadBytes:       1,
		MaxObjectBytes:         64,
		MaxConcurrentReads:     2,
		MaxConcurrentReadBytes: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, releaseFirst := resolver.readAtWindowContext(context.Background(), 1, 0, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, _, readErr, release := resolver.readAtWindowContext(ctx, 1, 1, true)
		release()
		result <- readErr
	}()

	deadline := time.Now().Add(2 * time.Second)
	for len(resolver.readSlots) != 2 && time.Now().Before(deadline) {
		runtime.Gosched()
	}
	if len(resolver.readSlots) != 2 {
		releaseFirst()
		t.Fatal("second read did not acquire a slot before waiting for the byte budget")
	}
	cancel()
	select {
	case readErr := <-result:
		if !errors.Is(readErr, context.Canceled) {
			releaseFirst()
			t.Fatalf("second read error = %v, want context cancellation", readErr)
		}
	case <-time.After(2 * time.Second):
		releaseFirst()
		t.Fatal("second read did not return after context cancellation")
	}
	if got := len(resolver.readSlots); got != 1 {
		releaseFirst()
		t.Fatalf("read slots after canceled budget wait = %d, want 1", got)
	}
	releaseFirst()
	_, n, readErr, releaseNext := resolver.readAtWindowContext(context.Background(), 1, 2, true)
	releaseNext()
	if readErr != nil || n != 1 {
		t.Fatalf("read after canceled budget wait = n:%d err:%v, want one byte and no error", n, readErr)
	}
	if got := len(resolver.readSlots); got != 0 {
		t.Fatalf("read slots after subsequent read = %d, want 0", got)
	}
}


type panicReadAt struct{}

func (panicReadAt) ReadAt([]byte, int64) (int, error) {
	panic("injected ReaderAt panic")
}

func TestObjectResolverReaderAtPanicReleasesReadBudget(t *testing.T) {
	var released int
	resolver, err := NewObjectResolver(panicReadAt{}, 8, XRefTable{}, ResolverOptions{
		InitialReadBytes:       1,
		MaxObjectBytes:         8,
		MaxConcurrentReadBytes: 8,
		ReserveReadBytes: func(int64) (func(), error) {
			return func() { released++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if recovered := recover(); recovered != "injected ReaderAt panic" {
				t.Fatalf("ReaderAt panic = %v, want injected panic", recovered)
			}
		}()
		_, _, _, release := resolver.readAtWindowContext(context.Background(), 1, 0, true)
		release()
		t.Fatal("expected ReaderAt to panic")
	}()
	if released != 1 {
		t.Fatalf("external reservations released = %d, want 1", released)
	}
	if got := len(resolver.readSlots); got != 0 {
		t.Fatalf("read slots after ReaderAt panic = %d, want 0", got)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("read budget after ReaderAt panic = %d, want 0", used)
	}
	resolver.source = bytes.NewReader([]byte("12345678"))
	_, n, readErr, release := resolver.readAtWindowContext(context.Background(), 1, 0, true)
	release()
	if readErr != nil || n != 1 {
		t.Fatalf("read after ReaderAt panic = n:%d err:%v, want one byte and no error", n, readErr)
	}
}

func TestObjectResolverExternalReadReleasePanicReleasesInternalBudget(t *testing.T) {
	var calls, released int
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("12345678")), 8, XRefTable{}, ResolverOptions{
		InitialReadBytes:       1,
		MaxObjectBytes:         8,
		MaxConcurrentReadBytes: 8,
		ReserveReadBytes: func(int64) (func(), error) {
			calls++
			if calls == 1 {
				return func() {
					panic("injected reservation release panic")
				}, nil
			}
			return func() { released++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, releaseFirst := resolver.readAtWindowContext(context.Background(), 1, 0, true)
	func() {
		defer func() {
			if recovered := recover(); recovered != "injected reservation release panic" {
				t.Fatalf("release panic = %v, want injected panic", recovered)
			}
		}()
		releaseFirst()
		t.Fatal("expected external release callback to panic")
	}()
	if got := len(resolver.readSlots); got != 0 {
		t.Fatalf("read slots after release panic = %d, want 0", got)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("read budget after release panic = %d, want 0", used)
	}
	_, n, readErr, releaseNext := resolver.readAtWindowContext(context.Background(), 1, 1, true)
	releaseNext()
	if readErr != nil || n != 1 {
		t.Fatalf("read after release panic = n:%d err:%v, want one byte and no error", n, readErr)
	}
	if calls != 2 || released != 1 {
		t.Fatalf("reservation calls=%d normal releases=%d, want 2 and 1", calls, released)
	}
}

// TestObjectResolverReadLeaseConcurrentReleaseIsIdempotent verifies that
// concurrent callers cannot return the same resolver-owned read capacity twice.
func TestObjectResolverReadLeaseConcurrentReleaseIsIdempotent(t *testing.T) {
	var (
		mu           sync.Mutex
		releaseCalls int
	)
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		InitialReadBytes:       1,
		MaxObjectBytes:         1,
		MaxConcurrentReadBytes: 1,
		ReserveReadBytes: func(int64) (func(), error) {
			return func() {
				mu.Lock()
				releaseCalls++
				mu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, n, readErr, release := resolver.readAtWindowContext(context.Background(), 1, 0, true)
	if readErr != nil || n != 1 {
		t.Fatalf("initial read = n:%d err:%v, want one byte and no error", n, readErr)
	}

	const callers = 32
	var wg sync.WaitGroup
	wg.Add(callers)
	for range callers {
		go func() {
			defer wg.Done()
			release()
		}()
	}
	wg.Wait()

	mu.Lock()
	gotReleaseCalls := releaseCalls
	mu.Unlock()
	if gotReleaseCalls != 1 {
		t.Fatalf("external reservation releases = %d, want exactly 1", gotReleaseCalls)
	}

	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("read budget after concurrent release = %d, want 0", used)
	}
	if got := len(resolver.readSlots); got != 0 {
		t.Fatalf("read slots after concurrent release = %d, want 0", got)
	}

	_, n, readErr, releaseNext := resolver.readAtWindowContext(context.Background(), 1, 0, true)
	releaseNext()
	if readErr != nil || n != 1 {
		t.Fatalf("read after concurrent release = n:%d err:%v, want one byte and no error", n, readErr)
	}
}

func TestObjectResolverCloseDuringCacheReservationDoesNotRetainObject(t *testing.T) {
	data := []byte("1 0 obj 42 endobj")
	reservationEntered := make(chan struct{})
	finishReservation := make(chan struct{})
	var (
		mu           sync.Mutex
		releaseCalls int
	)
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{1: {Kind: XRefInUse, Offset: 0}},
	}, ResolverOptions{
		InitialReadBytes: 64,
		MaxObjectBytes:   64,
		ReserveCachedBytes: func(int64) (func(), error) {
			close(reservationEntered)
			<-finishReservation
			return func() {
				mu.Lock()
				releaseCalls++
				mu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	type resolveResult struct {
		object IndirectObject
		err    error
	}
	result := make(chan resolveResult, 1)
	go func() {
		object, resolveErr := resolver.Resolve(Reference{ObjectNumber: 1})
		result <- resolveResult{object: object, err: resolveErr}
	}()

	select {
	case <-reservationEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("resolve did not reach the external cache reservation callback")
	}

	// Close must not wait for an external reservation callback that is running
	// outside the resolver mutex. It also wins the cache-publication race.
	closeDone := make(chan error, 1)
	go func() {
		closeDone <- resolver.Close()
	}()
	select {
	case closeErr := <-closeDone:
		if closeErr != nil {
			t.Fatalf("close resolver during cache reservation: %v", closeErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close blocked while an external cache reservation callback was running")
	}
	close(finishReservation)

	select {
	case got := <-result:
		if got.err != nil {
			t.Fatalf("in-flight resolve after close: %v", got.err)
		}
		if got.object.ObjectNumber != 1 || got.object.Generation != 0 {
			t.Fatalf("in-flight resolved object identity = %d %d, want 1 0", got.object.ObjectNumber, got.object.Generation)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight resolve did not finish after cache reservation callback returned")
	}

	if got := resolver.CachedObjects(); got != 0 {
		t.Fatalf("cached objects after close won publication race = %d, want 0", got)
	}
	if got := resolver.CachedBytes(); got != 0 {
		t.Fatalf("cached bytes after close won publication race = %d, want 0", got)
	}
	mu.Lock()
	gotReleaseCalls := releaseCalls
	mu.Unlock()
	if gotReleaseCalls != 1 {
		t.Fatalf("external cache reservation releases = %d, want exactly 1", gotReleaseCalls)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); !errors.Is(err, ErrObjectResolverClosed) {
		t.Fatalf("resolve after close = %v, want ErrObjectResolverClosed", err)
	}
}

func TestObjectResolverCanceledDuringCacheReservationReleasesLease(t *testing.T) {
	data := []byte("1 0 obj 42 endobj")
	reservationEntered := make(chan struct{})
	finishReservation := make(chan struct{})
	var (
		mu            sync.Mutex
		reserveCalls  int
		releaseCalls  int
	)
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{1: {Kind: XRefInUse, Offset: 0}},
	}, ResolverOptions{
		InitialReadBytes: 64,
		MaxObjectBytes:   64,
		ReserveCachedBytes: func(int64) (func(), error) {
			mu.Lock()
			reserveCalls++
			call := reserveCalls
			mu.Unlock()
			if call == 1 {
				close(reservationEntered)
				<-finishReservation
			}
			return func() {
				mu.Lock()
				releaseCalls++
				mu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type resolveResult struct {
		object IndirectObject
		err    error
	}
	result := make(chan resolveResult, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(ctx, Reference{ObjectNumber: 1})
		result <- resolveResult{object: object, err: resolveErr}
	}()
	select {
	case <-reservationEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("resolve did not reach the external cache reservation callback")
	}
	cancel()
	close(finishReservation)
	select {
	case got := <-result:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("resolve after cancellation = %v, want context.Canceled", got.err)
		}
		if got.object.Value != nil {
			t.Fatalf("resolved object after cancellation = %#v, want zero value", got.object)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight resolve did not finish after cache reservation callback returned")
	}
	if got := resolver.CachedObjects(); got != 0 {
		t.Fatalf("cached objects after cancellation = %d, want 0", got)
	}
	if got := resolver.CachedBytes(); got != 0 {
		t.Fatalf("cached bytes after cancellation = %d, want 0", got)
	}
	mu.Lock()
	gotReleaseCalls := releaseCalls
	gotReserveCalls := reserveCalls
	mu.Unlock()
	if gotReleaseCalls != 1 {
		t.Fatalf("external cache reservation releases = %d, want exactly 1 for the canceled reservation", gotReleaseCalls)
	}
	if gotReserveCalls != 1 {
		t.Fatalf("cache reservation callbacks before retry = %d, want 1", gotReserveCalls)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("resolve after canceled operation = %v, want successful retry", err)
	}
	if got := resolver.CachedObjects(); got != 1 {
		t.Fatalf("cached objects after successful retry = %d, want 1", got)
	}
	mu.Lock()
	gotReserveCalls = reserveCalls
	gotReleaseCalls = releaseCalls
	mu.Unlock()
	if gotReserveCalls != 2 {
		t.Fatalf("cache reservation callbacks after successful retry = %d, want 2", gotReserveCalls)
	}
	if gotReleaseCalls != 1 {
		t.Fatalf("external cache reservation releases after successful retry = %d, want 1 while retry lease remains cached", gotReleaseCalls)
	}
}
