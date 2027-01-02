package syntax

import (
	"bytes"
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"
)

type closeAndCancelResolverContext struct {
	context.Context
	resolver *ObjectResolver
	cancelAt int
	checks   int
	done     chan struct{}
	canceled bool
}

func (c *closeAndCancelResolverContext) Err() error {
	c.checks++
	if c.checks == c.cancelAt && !c.canceled {
		c.canceled = true
		_ = c.resolver.Close()
		close(c.done)
	}
	if c.canceled {
		return context.Canceled
	}
	return nil
}

func (c *closeAndCancelResolverContext) Done() <-chan struct{} {
	return c.done
}

type panicAtErrResolverContext struct {
	context.Context
	panicAt int
	checks  int
}

func (c *panicAtErrResolverContext) Err() error {
	c.checks++
	if c.checks == c.panicAt {
		panic("object-stream header parser panic")
	}
	return nil
}

type gatedPanicAtErrResolverContext struct {
	context.Context
	resolver *ObjectResolver
	panicAt  int
	checks   int
	entered  chan struct{}
	release  chan struct{}
}

func (c *gatedPanicAtErrResolverContext) Err() error {
	c.checks++
	if c.checks == c.panicAt {
		if c.resolver != nil {
			_ = c.resolver.Close()
		}
		close(c.entered)
		<-c.release
		panic("object-stream header parser panic")
	}
	return nil
}

type blockingErrResolverContext struct {
	context.Context
	blockAt int
	checks  int
	entered chan struct{}
	release chan struct{}
}

func (c *blockingErrResolverContext) Err() error {
	c.checks++
	if c.checks == c.blockAt {
		close(c.entered)
		<-c.release
	}
	return c.Context.Err()
}

type closeResolverOnContextCheck struct {
	context.Context
	resolver *ObjectResolver
	closeAt  int
	checks   int
}

func (c *closeResolverOnContextCheck) Err() error {
	c.checks++
	if c.checks == c.closeAt {
		_ = c.resolver.Close()
	}
	return nil
}

type canceledContextWithoutDoneObservation struct {
	context.Context
	done      chan struct{}
	doneCalls int
}

func (c *canceledContextWithoutDoneObservation) Err() error {
	return context.Canceled
}

func (c *canceledContextWithoutDoneObservation) Done() <-chan struct{} {
	c.doneCalls++
	return c.done
}

type cancelAfterErrContext struct {
	context.Context
	mu          sync.Mutex
	checks      int
	cancelAt    int
	done        chan struct{}
	cancelReady chan struct{}
	allowCancel chan struct{}
	canceled    bool
}

func (c *cancelAfterErrContext) Err() error {
	c.mu.Lock()
	c.checks++
	if c.checks < c.cancelAt {
		c.mu.Unlock()
		return nil
	}
	if !c.canceled {
		c.canceled = true
		close(c.done)
		if c.cancelReady != nil {
			close(c.cancelReady)
		}
	}
	allowCancel := c.allowCancel
	c.mu.Unlock()
	if allowCancel != nil {
		<-allowCancel
	}
	return context.Canceled
}

func (c *cancelAfterErrContext) Done() <-chan struct{} {
	return c.done
}

type grantCancelRaceContext struct {
	context.Context
	done          chan struct{}
	doneRequested chan struct{}
	allowDone     chan struct{}
	errChecks     int
}

func (c *grantCancelRaceContext) Err() error {
	c.errChecks++
	if c.errChecks <= 2 {
		return nil
	}
	return context.Canceled
}

func (c *grantCancelRaceContext) Done() <-chan struct{} {
	close(c.doneRequested)
	<-c.allowDone
	return c.done
}

type headerGrantCancelRaceContext struct {
	context.Context
	done          chan struct{}
	doneRequested chan struct{}
	allowDone     chan struct{}
	errChecks     int
}

func (c *headerGrantCancelRaceContext) Err() error {
	c.errChecks++
	select {
	case <-c.doneRequested:
		return context.Canceled
	default:
		return nil
	}
}

func (c *headerGrantCancelRaceContext) Done() <-chan struct{} {
	close(c.doneRequested)
	<-c.allowDone
	return c.done
}

type cancelAfterNestedLengthReadContext struct {
	context.Context
	readCalls             *int
	checksAfterNestedRead int
	cancelAt              int
}

func (c *cancelAfterNestedLengthReadContext) Err() error {
	if *c.readCalls >= 2 {
		c.checksAfterNestedRead++
		if c.checksAfterNestedRead >= c.cancelAt {
			return context.Canceled
		}
	}
	return c.Context.Err()
}

type callbackReaderAt func([]byte, int64) (int, error)

func (r callbackReaderAt) ReadAt(p []byte, off int64) (int, error) {
	return r(p, off)
}

type blockingReaderAt struct {
	started chan struct{}
	release chan struct{}
	data    []byte
}

type panicReaderAt struct {
	value any
}

type invalidReadCountReaderAt struct {
	n int
}

func (r invalidReadCountReaderAt) ReadAt([]byte, int64) (int, error) {
	return r.n, nil
}

type cancelingInvalidReadCountReaderAt struct {
	cancel context.CancelFunc
	n      int
}

func (r cancelingInvalidReadCountReaderAt) ReadAt([]byte, int64) (int, error) {
	r.cancel()
	return r.n, nil
}

type shortReadWithoutErrorReaderAt struct {
	data []byte
}

func (r shortReadWithoutErrorReaderAt) ReadAt(p []byte, _ int64) (int, error) {
	n := copy(p, r.data)
	if n == len(p) {
		return n, nil
	}
	return n, nil
}

func (r panicReaderAt) ReadAt([]byte, int64) (int, error) {
	panic(r.value)
}

// resolverWaiterContext signals when ResolveContext reaches its serialized
// admission checkpoint, immediately before it inspects the in-flight map.
type resolverWaiterContext struct {
	context.Context
	calls     int
	secondErr chan struct{}
}

func (c *resolverWaiterContext) Err() error {
	c.calls++
	if c.calls == 2 {
		close(c.secondErr)
	}
	return c.Context.Err()
}

// resolverWaiterDeliveryContext pauses a waiter at its post-publication
// cancellation checkpoint so tests can order cancellation before lease delivery.
type resolverWaiterDeliveryContext struct {
	context.Context
	calls       int
	joined        chan struct{}
	deliver       chan struct{}
	allowDelivery chan struct{}
}

func (c *resolverWaiterDeliveryContext) Err() error {
	c.calls++
	if c.calls == 2 {
		close(c.joined)
	}
	if c.calls == 3 {
		close(c.deliver)
		<-c.allowDelivery
	}
	return c.Context.Err()
}

type observedDoneContext struct {
	context.Context
	observed chan struct{}
	once     sync.Once
}

func (c *observedDoneContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.observed) })
	return c.Context.Done()
}

type gatedErrContext struct {
	context.Context
	mu      sync.Mutex
	calls   int
	blockAt int
	entered chan struct{}
	release chan struct{}
}

func (c *gatedErrContext) Err() error {
	c.mu.Lock()
	c.calls++
	call := c.calls
	c.mu.Unlock()
	if call == c.blockAt {
		close(c.entered)
		<-c.release
	}
	return c.Context.Err()
}

func (r *blockingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	select {
	case r.started <- struct{}{}:
	default:
	}
	<-r.release
	return bytes.NewReader(r.data).ReadAt(p, off)
}

func TestObjectResolverResolveContextCancellation(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	xref := XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}
	reader := &blockingReaderAt{started: make(chan struct{}, 1), release: make(chan struct{}), data: data}
	resolver, err := NewObjectResolver(reader, int64(len(data)), xref, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	leaderDone := make(chan error, 1)
	go func() {
		_, err := resolver.ResolveContext(context.Background(), Reference{ObjectNumber: 7})
		leaderDone <- err
	}()
	<-reader.started

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := resolver.ResolveContext(ctx, Reference{ObjectNumber: 7}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled waiter error = %v, want context.Canceled", err)
	}
	if _, err := resolver.ResolveContext(nil, Reference{ObjectNumber: 7}); err == nil || !strings.Contains(err.Error(), "nil context") {
		t.Fatalf("nil context error = %v", err)
	}
	close(reader.release)
	if err := <-leaderDone; err != nil {
		t.Fatal(err)
	}
	if resolver.CachedObjects() != 1 {
		t.Fatalf("cached objects = %d, want 1", resolver.CachedObjects())
	}
}

func TestObjectResolverDoesNotCacheCanceledRead(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	xref := XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}
	reader := &blockingReaderAt{started: make(chan struct{}, 1), release: make(chan struct{}), data: data}
	resolver, err := NewObjectResolver(reader, int64(len(data)), xref, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := resolver.ResolveContext(ctx, Reference{ObjectNumber: 7})
		done <- err
	}()
	<-reader.started
	cancel()
	close(reader.release)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled leader error = %v, want context.Canceled", err)
	}
	if resolver.CachedObjects() != 0 {
		t.Fatalf("canceled object was cached: %d", resolver.CachedObjects())
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 7}); err != nil {
		t.Fatalf("retry after cancellation: %v", err)
	}
}

func TestObjectResolverCanceledContextDoesNotReturnCachedObject(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ref := Reference{ObjectNumber: 7}
	if _, err := resolver.Resolve(ref); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := resolver.ResolveContext(ctx, ref); !errors.Is(err, context.Canceled) {
		t.Fatalf("cached lookup error = %v, want context.Canceled", err)
	}
	if resolver.CachedObjects() != 1 {
		t.Fatalf("cached objects = %d, want existing entry retained", resolver.CachedObjects())
	}
}

func TestObjectResolverPropagatesCancellationDuringIndirectStreamLengthParsing(t *testing.T) {
	data := []byte("7 0 obj << /Length 8 0 R >> stream\nDATA\nendstream endobj\n8 0 obj 4 endobj")
	lengthOffset := int64(bytes.Index(data, []byte("8 0 obj")))
	readCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readCalls++
		return bytes.NewReader(data).ReadAt(p, off)
	})
	ctx := &cancelAfterNestedLengthReadContext{
		Context:   context.Background(),
		readCalls: &readCalls,
		cancelAt:  5,
	}
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0, Generation: 0},
		8: {Kind: XRefInUse, Offset: uint64(lengthOffset), Generation: 0},
	}}, ResolverOptions{
		InitialReadBytes: int64(len(data)),
		MaxObjectBytes:   int64(len(data)),
	})
	if err != nil {
		t.Fatal(err)
	}

	object, err := resolver.ResolveContext(ctx, Reference{ObjectNumber: 7})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ResolveContext() error = %v, want context.Canceled", err)
	}
	if !reflect.ValueOf(object).IsZero() {
		t.Fatalf("ResolveContext() returned partial object %#v after indirect length cancellation", object)
	}
	if readCalls != 2 {
		t.Fatalf("ReaderAt calls = %d, want outer object and indirect /Length object reads", readCalls)
	}
	if ctx.checksAfterNestedRead < ctx.cancelAt {
		t.Fatalf("context checks after indirect /Length read = %d, want at least %d", ctx.checksAfterNestedRead, ctx.cancelAt)
	}
	if resolver.CachedObjects() != 0 {
		t.Fatalf("canceled object was cached: %d", resolver.CachedObjects())
	}
}

func TestObjectResolverCanceledIndirectLengthProducerDoesNotPoisonActiveWaiter(t *testing.T) {
	data := []byte("7 0 obj << /Length 8 0 R >> stream\nDATA\nendstream endobj\n8 0 obj 4 endobj")
	lengthOffset := int64(bytes.Index(data, []byte("8 0 obj")))
	nestedReadStarted := make(chan struct{})
	allowNestedRead := make(chan struct{})
	var readMu sync.Mutex
	readCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readMu.Lock()
		readCalls++
		call := readCalls
		readMu.Unlock()
		if call == 2 {
			close(nestedReadStarted)
			<-allowNestedRead
		}
		return bytes.NewReader(data).ReadAt(p, off)
	})
	producerCtx := &cancelAfterNestedLengthReadContext{
		Context:   context.Background(),
		readCalls: &readCalls,
		cancelAt:  5,
	}
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0, Generation: 0},
		8: {Kind: XRefInUse, Offset: uint64(lengthOffset), Generation: 0},
	}}, ResolverOptions{
		InitialReadBytes: int64(len(data)),
		MaxObjectBytes:   int64(len(data)),
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := Reference{ObjectNumber: 7}

	producerDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(producerCtx, ref)
		producerDone <- resolveErr
	}()
	select {
	case <-nestedReadStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter the indirect /Length ReaderAt call")
	}

	waiterCtx := &resolverWaiterContext{
		Context:   context.Background(),
		secondErr: make(chan struct{}),
	}
	waiterDone := make(chan error, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(waiterCtx, ref)
		if resolveErr == nil {
			stream, ok := object.Value.(Stream)
			if !ok {
				resolveErr = fmt.Errorf("waiter resolved value %T, want Stream", object.Value)
			} else if !bytes.Equal(stream.Data, []byte("DATA")) {
				resolveErr = fmt.Errorf("waiter stream data = %q, want DATA", stream.Data)
			}
		}
		waiterDone <- resolveErr
	}()
	select {
	case <-waiterCtx.secondErr:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not join the producer's in-flight resolution")
	}

	close(allowNestedRead)
	select {
	case err := <-producerDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("producer error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled indirect-length producer did not finish")
	}
	select {
	case err := <-waiterDone:
		if err != nil {
			t.Fatalf("active waiter inherited indirect-length producer cancellation: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("active waiter did not retry after indirect-length producer cancellation")
	}

	readMu.Lock()
	gotReadCalls := readCalls
	readMu.Unlock()
	if gotReadCalls != 4 {
		t.Fatalf("ReaderAt calls = %d, want outer and indirect /Length reads for producer and waiter retry", gotReadCalls)
	}
	if got := resolver.CachedObjects(); got != 1 {
		t.Fatalf("cached objects after waiter retry = %d, want 1", got)
	}
	resolver.mu.Lock()
	inflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("in-flight resolutions after waiter retry = %d, want 0", inflight)
	}
}

func TestObjectResolverCanceledIndirectLengthProducerPreservesIndependentWaiters(t *testing.T) {
	data := []byte("7 0 obj << /Length 8 0 R >> stream\nDATA\nendstream endobj\n8 0 obj 4 endobj")
	lengthOffset := int64(bytes.Index(data, []byte("8 0 obj")))
	nestedReadStarted := make(chan struct{})
	allowNestedRead := make(chan struct{})
	var readMu sync.Mutex
	readCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readMu.Lock()
		readCalls++
		call := readCalls
		readMu.Unlock()
		if call == 2 {
			close(nestedReadStarted)
			<-allowNestedRead
		}
		return bytes.NewReader(data).ReadAt(p, off)
	})
	producerCtx := &cancelAfterNestedLengthReadContext{
		Context:   context.Background(),
		readCalls: &readCalls,
		cancelAt:  5,
	}
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0, Generation: 0},
		8: {Kind: XRefInUse, Offset: uint64(lengthOffset), Generation: 0},
	}}, ResolverOptions{
		InitialReadBytes: int64(len(data)),
		MaxObjectBytes:   int64(len(data)),
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := Reference{ObjectNumber: 7}
	producerDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(producerCtx, ref)
		producerDone <- resolveErr
	}()
	select {
	case <-nestedReadStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter the indirect /Length ReaderAt call")
	}

	canceledCtx, cancelWaiter := context.WithCancel(context.Background())
	defer cancelWaiter()
	canceledWaiter := &resolverWaiterContext{Context: canceledCtx, secondErr: make(chan struct{})}
	survivingWaiter := &resolverWaiterContext{Context: context.Background(), secondErr: make(chan struct{})}
	canceledDone := make(chan error, 1)
	survivingDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(canceledWaiter, ref)
		canceledDone <- resolveErr
	}()
	go func() {
		object, resolveErr := resolver.ResolveContext(survivingWaiter, ref)
		if resolveErr == nil {
			stream, ok := object.Value.(Stream)
			if !ok {
				resolveErr = fmt.Errorf("surviving waiter resolved value %T, want Stream", object.Value)
			} else if !bytes.Equal(stream.Data, []byte("DATA")) {
				resolveErr = fmt.Errorf("surviving waiter stream data = %q, want DATA", stream.Data)
			}
		}
		survivingDone <- resolveErr
	}()
	for name, joined := range map[string]<-chan struct{}{
		"canceled waiter":  canceledWaiter.secondErr,
		"surviving waiter": survivingWaiter.secondErr,
	} {
		select {
		case <-joined:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s did not join the producer's in-flight resolution", name)
		}
	}

	cancelWaiter()
	select {
	case err := <-canceledDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled waiter did not leave the in-flight resolution")
	}

	close(allowNestedRead)
	select {
	case err := <-producerDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("producer error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled producer did not finish")
	}
	select {
	case err := <-survivingDone:
		if err != nil {
			t.Fatalf("surviving waiter was affected by another waiter's cancellation: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("surviving waiter did not retry and resolve the stream")
	}

	readMu.Lock()
	gotReadCalls := readCalls
	readMu.Unlock()
	if gotReadCalls != 4 {
		t.Fatalf("ReaderAt calls = %d, want outer and indirect /Length reads for producer and surviving waiter retry", gotReadCalls)
	}
	if got := resolver.CachedObjects(); got != 1 {
		t.Fatalf("cached objects after surviving waiter retry = %d, want 1", got)
	}
	resolver.mu.Lock()
	inflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("in-flight resolutions after surviving waiter retry = %d, want 0", inflight)
	}
}

func TestObjectResolverRejectsIndirectStreamLengthAtInt64FloatBoundary(t *testing.T) {
	data := []byte("8 0 obj 9223372036854775808 endobj")
	resolver, err := NewObjectResolver(
		bytes.NewReader(data),
		int64(len(data)),
		XRefTable{Entries: map[uint32]XRefEntry{
			8: {Kind: XRefInUse, Offset: 0},
		}},
		ResolverOptions{MaxObjectBytes: int64(^uint(0) >> 1)},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.resolveStreamLength(Reference{ObjectNumber: 8}); err == nil {
		t.Fatal("expected 2^63 stream length to be rejected before integer conversion")
	}
}

func TestObjectResolverRejectsIndirectStreamLengthAboveRoundedByteBudget(t *testing.T) {
	// float64(2^53+3) rounds to 2^53+4. Comparing both sides as float64
	// would incorrectly admit this representable length above the integer cap.
	const maxObjectBytes int64 = 9007199254740995
	data := []byte("8 0 obj 9007199254740996 endobj")
	resolver, err := NewObjectResolver(
		bytes.NewReader(data),
		int64(len(data)),
		XRefTable{Entries: map[uint32]XRefEntry{
			8: {Kind: XRefInUse, Offset: 0},
		}},
		ResolverOptions{MaxObjectBytes: maxObjectBytes},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.resolveStreamLength(Reference{ObjectNumber: 8}); err == nil {
		t.Fatal("expected indirect stream length above integer byte budget to be rejected")
	}
}

func TestObjectResolverNestedStreamLengthReaderAtPanicReleasesOuterReadLease(t *testing.T) {
	data := []byte("7 0 obj << /Length 8 0 R >> stream\nDATA\nendstream endobj\n8 0 obj 4 endobj")
	lengthOffset := int64(bytes.Index(data, []byte("8 0 obj")))
	readCalls := 0
	reserveCalls := 0
	releaseCalls := make([]int, 0, 2)
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readCalls++
		if readCalls == 2 {
			panic("nested stream length ReaderAt panic")
		}
		return bytes.NewReader(data).ReadAt(p, off)
	})
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0, Generation: 0},
		8: {Kind: XRefInUse, Offset: uint64(lengthOffset), Generation: 0},
	}}, ResolverOptions{
		InitialReadBytes:       int64(len(data)),
		MaxObjectBytes:         int64(len(data)),
		MaxConcurrentReadBytes: int64(2 * len(data)),
		MaxConcurrentReads:     2,
		ReserveReadBytes: func(int64) (func(), error) {
			reserveCalls++
			leaseID := reserveCalls
			releaseCalls = append(releaseCalls, 0)
			return func() {
				releaseCalls[leaseID-1]++
				panic("parent read lease release panic")
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	func() {
		defer func() {
			if got := recover(); got != "nested stream length ReaderAt panic" {
				t.Fatalf("panic = %v, want nested stream length ReaderAt panic", got)
			}
		}()
		_, _ = resolver.Resolve(Reference{ObjectNumber: 7})
	}()

	if readCalls != 2 {
		t.Fatalf("ReaderAt calls = %d, want 2", readCalls)
	}
	if reserveCalls != 2 || len(releaseCalls) != 2 {
		t.Fatalf("parent read lease reservations/releases = %d/%d, want 2/2", reserveCalls, len(releaseCalls))
	}
	for leaseID, calls := range releaseCalls {
		if calls != 1 {
			t.Fatalf("parent read lease %d release calls = %d, want exactly 1 despite cleanup panics", leaseID+1, calls)
		}
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("read reservations after nested ReaderAt panic = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
}

func TestObjectResolverProgressiveWindowReaderAtPanicPreservesPanicAndReleasesLease(t *testing.T) {
	payload := bytes.Repeat([]byte("p"), 12<<10)
	data := append([]byte("5 0 obj ("), payload...)
	data = append(data, []byte(") endobj")...)
	readCalls := 0
	releaseCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readCalls++
		if readCalls == 2 {
			panic("progressive ReaderAt panic")
		}
		return bytes.NewReader(data).ReadAt(p, off)
	})
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		5: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		InitialReadBytes:       4 << 10,
		MaxObjectBytes:         20 << 10,
		MaxConcurrentReadBytes: 20 << 10,
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			return func() {
				releaseCalls++
				if releaseCalls == 2 {
					panic("progressive lease release panic")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	func() {
		defer func() {
			if got := recover(); got != "progressive ReaderAt panic" {
				t.Fatalf("panic = %v, want progressive ReaderAt panic", got)
			}
		}()
		_, _ = resolver.Resolve(Reference{ObjectNumber: 5})
	}()

	if readCalls != 2 {
		t.Fatalf("ReaderAt calls = %d, want 2", readCalls)
	}
	if releaseCalls != 2 {
		t.Fatalf("parent read lease releases = %d, want exactly 2", releaseCalls)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("read reservations after progressive ReaderAt panic = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
}

func TestObjectResolverCompressedMemberRetainsParserAllocationLeaseUntilClose(t *testing.T) {
	data := []byte("10 0 obj\n<< /Type /ObjStm /N 1 /First 4 /Length 8 >>\nstream\n5 0 /Foo\nendstream\nendobj")
	var admitted, released uint64
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		10: {Kind: XRefInUse, Offset: 0, Generation: 0},
		5:  {Kind: XRefCompressed, ObjectStream: 10, ObjectStreamIndex: 0},
	}}, ResolverOptions{
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted += units
			return func() { released += units }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	object, err := resolver.Resolve(Reference{ObjectNumber: 5})
	if err != nil {
		t.Fatal(err)
	}
	name, ok := object.Value.(Name)
	if !ok || string(name) != "Foo" {
		t.Fatalf("compressed object value = %#v, want Name(Foo)", object.Value)
	}
	if admitted == 0 {
		t.Fatal("compressed object resolution did not reserve parser allocation units")
	}
	if released >= admitted {
		t.Fatalf("parser allocation lease was not retained with cached compressed object: released=%d admitted=%d", released, admitted)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("close resolver: %v", err)
	}
	if released != admitted {
		t.Fatalf("released parser allocation units after Close = %d, admitted = %d", released, admitted)
	}
}


// TestObjectResolverCompressedMemberCallerLeaseSurvivesClose verifies the
// end-to-end compressed-member path transfers parser allocations to the
// caller independently of decoded-payload/header leases and cache ownership.
func TestObjectResolverCompressedMemberCallerLeaseSurvivesClose(t *testing.T) {
	data := []byte("10 0 obj\n<< /Type /ObjStm /N 1 /First 4 /Length 8 >>\nstream\n5 0 /Foo\nendstream\nendobj")
	var admitted, released uint64
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		10: {Kind: XRefInUse, Offset: 0, Generation: 0},
		5:  {Kind: XRefCompressed, ObjectStream: 10, ObjectStreamIndex: 0},
	}}, ResolverOptions{
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted += units
			return func() { released += units }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	object, release, err := resolver.ResolveContextWithLease(context.Background(), Reference{ObjectNumber: 5})
	if err != nil {
		t.Fatalf("resolve compressed member with lease: %v", err)
	}
	if release == nil {
		t.Fatal("successful compressed-member resolve returned nil caller lease")
	}
	name, ok := object.Value.(Name)
	if !ok || string(name) != "Foo" {
		release()
		t.Fatalf("compressed object value = %#v, want Name(Foo)", object.Value)
	}
	if admitted == 0 || released >= admitted {
		release()
		t.Fatalf("compressed-member parser lease accounting before Close: admitted=%d released=%d", admitted, released)
	}

	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if decodedUsed != 0 || decodedWaiters != 0 || headerUsed != 0 || headerWaiters != 0 {
		release()
		t.Fatalf("temporary object-stream budgets after resolve = (decoded %d/%d, header %d/%d), want all zero", decodedUsed, decodedWaiters, headerUsed, headerWaiters)
	}

	if err := resolver.Close(); err != nil {
		release()
		t.Fatalf("close resolver while caller lease is active: %v", err)
	}
	if released >= admitted {
		release()
		t.Fatalf("Close released caller-owned compressed-member parser allocation: admitted=%d released=%d", admitted, released)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		release()
		t.Fatalf("cache after Close = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}

	release()
	release()
	if released != admitted {
		t.Fatalf("parser allocation units after idempotent caller release = %d, admitted = %d", released, admitted)
	}
}

func TestObjectResolverRetainsParserAllocationLeaseUntilClose(t *testing.T) {
	data := []byte("7 0 obj (abcdefghijklmnopqrstuvwxyz0123456789) endobj")
	var admitted, released uint64
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0, Generation: 0},
	}}, ResolverOptions{
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted += units
			return func() { released += units }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	object, err := resolver.Resolve(Reference{ObjectNumber: 7})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := object.Value.(String); !ok || string(got) != "abcdefghijklmnopqrstuvwxyz0123456789" {
		t.Fatalf("resolved value = %#v, want decoded String", object.Value)
	}
	if admitted == 0 {
		t.Fatal("resolver did not reserve transient parser allocations")
	}
	if released >= admitted {
		t.Fatalf("parser allocation lease was not retained with cached object: released=%d admitted=%d", released, admitted)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("close resolver: %v", err)
	}
	if released != admitted {
		t.Fatalf("released parser allocation units after Close = %d, admitted = %d", released, admitted)
	}
}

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
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj\n3 0 obj null endobj")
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
		MaxCachedBytes:   400,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, number := range []uint32{1, 2, 1, 3} {
		if _, err := resolver.Resolve(Reference{ObjectNumber: number}); err != nil {
			t.Fatalf("resolve %d: %v", number, err)
		}
		if resolver.CachedBytes() > 400 {
			t.Fatalf("cache bytes %d exceed budget", resolver.CachedBytes())
		}
	}
	if resolver.CachedObjects() != 2 {
		t.Fatalf("cached objects = %d, want 2", resolver.CachedObjects())
	}
}

func TestObjectResolverCanceledOversizedProducerAllowsActiveWaiterRetry(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 256)
	data := append([]byte("9 0 obj ("), payload...)
	data = append(data, []byte(") endobj")...)
	readerStarted := make(chan struct{})
	allowReader := make(chan struct{})
	var readMu sync.Mutex
	readCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readMu.Lock()
		readCalls++
		call := readCalls
		readMu.Unlock()
		if call == 1 {
			close(readerStarted)
			<-allowReader
		}
		return bytes.NewReader(data).ReadAt(p, off)
	})
	var reserveCalls int
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		9: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		MaxCachedBytes: 32,
		ReserveCachedBytes: func(int64) (func(), error) {
			reserveCalls++
			return func() {}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	producerCtx, cancelProducer := context.WithCancel(context.Background())
	defer cancelProducer()
	ref := Reference{ObjectNumber: 9}
	producerDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(producerCtx, ref)
		producerDone <- resolveErr
	}()
	select {
	case <-readerStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter ReaderAt")
	}

	waiterCtx := &resolverWaiterContext{Context: context.Background(), secondErr: make(chan struct{})}
	waiterDone := make(chan error, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(waiterCtx, ref)
		if resolveErr == nil {
			value, ok := object.Value.(String)
			if !ok || len(value) != len(payload) {
				resolveErr = fmt.Errorf("waiter payload length = %d (type %T), want %d", len(value), object.Value, len(payload))
			}
		}
		waiterDone <- resolveErr
	}()
	select {
	case <-waiterCtx.secondErr:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not join the oversized producer")
	}

	cancelProducer()
	close(allowReader)
	select {
	case resolveErr := <-producerDone:
		if !errors.Is(resolveErr, context.Canceled) {
			t.Fatalf("producer error = %v, want context.Canceled", resolveErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled oversized producer did not finish")
	}
	select {
	case resolveErr := <-waiterDone:
		if resolveErr != nil {
			t.Fatalf("active waiter failed to retry oversized object: %v", resolveErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("active waiter did not retry oversized object")
	}

	readMu.Lock()
	gotReadCalls := readCalls
	readMu.Unlock()
	if gotReadCalls != 2 {
		t.Fatalf("ReaderAt calls = %d, want producer read plus waiter retry", gotReadCalls)
	}
	if reserveCalls != 0 {
		t.Fatalf("cache reservation callback calls = %d, want 0 for oversized object", reserveCalls)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("oversized object was cached: objects=%d bytes=%d", resolver.CachedObjects(), resolver.CachedBytes())
	}
	resolver.mu.Lock()
	inflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("in-flight resolutions after retry = %d, want 0", inflight)
	}
}


func TestObjectResolverCanceledOversizedProducerAtPublicationAllowsActiveWaiterRetry(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 256)
	data := append([]byte("9 0 obj ("), payload...)
	data = append(data, []byte(") endobj")...)
	readerStarted := make(chan struct{})
	allowReader := make(chan struct{})
	var readMu sync.Mutex
	readCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readMu.Lock()
		readCalls++
		call := readCalls
		readMu.Unlock()
		if call == 1 {
			close(readerStarted)
			<-allowReader
		}
		return bytes.NewReader(data).ReadAt(p, off)
	})
	var reserveCalls int
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		9: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		MaxCachedBytes: 32,
		ReserveCachedBytes: func(int64) (func(), error) {
			reserveCalls++
			return func() {}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	producerCtx, cancelProducer := context.WithCancel(context.Background())
	defer cancelProducer()
	ref := Reference{ObjectNumber: 9}
	producerDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(producerCtx, ref)
		producerDone <- resolveErr
	}()
	select {
	case <-readerStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter ReaderAt")
	}

	waiterCtx := &resolverWaiterContext{Context: context.Background(), secondErr: make(chan struct{})}
	waiterDone := make(chan error, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(waiterCtx, ref)
		if resolveErr == nil {
			value, ok := object.Value.(String)
			if !ok || len(value) != len(payload) {
				resolveErr = fmt.Errorf("waiter payload length = %d (type %T), want %d", len(value), object.Value, len(payload))
			}
		}
		waiterDone <- resolveErr
	}()
	select {
	case <-waiterCtx.secondErr:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not reach the in-flight admission checkpoint")
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.inflight[ref]
		waiters := 0
		if call != nil {
			waiters = call.waiters
		}
		resolver.mu.Unlock()
		if waiters == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("waiter did not join the oversized producer")
		}
		time.Sleep(time.Millisecond)
	}

	// Hold the publication/admission gate while allowing the producer to
	// finish parsing. The read slot is returned only after readObject has
	// completed its final parse/cancellation checks, so cancellation below
	// lands in the narrow post-parse, pre-publication interval.
	resolver.admissionMu.Lock()
	close(allowReader)
	deadline = time.Now().Add(2 * time.Second)
	for len(resolver.readSlots) != 0 {
		if time.Now().After(deadline) {
			resolver.admissionMu.Unlock()
			t.Fatal("producer did not finish parsing while publication was gated")
		}
		time.Sleep(time.Millisecond)
	}
	cancelProducer()
	resolver.admissionMu.Unlock()

	select {
	case resolveErr := <-producerDone:
		if !errors.Is(resolveErr, context.Canceled) {
			t.Fatalf("producer error = %v, want context.Canceled", resolveErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled oversized producer did not finish publication")
	}
	select {
	case resolveErr := <-waiterDone:
		if resolveErr != nil {
			t.Fatalf("active waiter failed to retry oversized object: %v", resolveErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("active waiter did not retry oversized object")
	}

	readMu.Lock()
	gotReadCalls := readCalls
	readMu.Unlock()
	if gotReadCalls != 2 {
		t.Fatalf("ReaderAt calls = %d, want producer read plus waiter retry", gotReadCalls)
	}
	if reserveCalls != 0 {
		t.Fatalf("cache reservation callback calls = %d, want 0 for oversized object", reserveCalls)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("oversized object was cached: objects=%d bytes=%d", resolver.CachedObjects(), resolver.CachedBytes())
	}
	resolver.mu.Lock()
	inflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("in-flight resolutions after retry = %d, want 0", inflight)
	}
}


func TestObjectResolverLeasedOversizedWaiterRetriesAfterCloseAtPublication(t *testing.T) {
	payload := bytes.Repeat([]byte("y"), 256)
	data := append([]byte("10 0 obj ("), payload...)
	data = append(data, []byte(") endobj")...)
	readerStarted := make(chan struct{})
	allowReader := make(chan struct{})
	var readMu sync.Mutex
	readCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readMu.Lock()
		readCalls++
		call := readCalls
		readMu.Unlock()
		if call == 1 {
			close(readerStarted)
			<-allowReader
		}
		return bytes.NewReader(data).ReadAt(p, off)
	})

	var allocationMu sync.Mutex
	var admittedUnits, releasedUnits uint64
	var cacheReservationCalls int
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		10: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		MaxCachedBytes: 32,
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			allocationMu.Lock()
			admittedUnits += units
			allocationMu.Unlock()
			return func() {
				allocationMu.Lock()
				releasedUnits += units
				allocationMu.Unlock()
			}, nil
		},
		ReserveCachedBytes: func(int64) (func(), error) {
			allocationMu.Lock()
			cacheReservationCalls++
			allocationMu.Unlock()
			return func() {}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := Reference{ObjectNumber: 10}

	producerCtx, cancelProducer := context.WithCancel(context.Background())
	defer cancelProducer()
	producerDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(producerCtx, ref)
		producerDone <- resolveErr
	}()
	select {
	case <-readerStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter ReaderAt")
	}

	waiterCtx := &resolverWaiterContext{Context: context.Background(), secondErr: make(chan struct{})}
	type leasedResult struct {
		object  IndirectObject
		release func()
		err     error
	}
	waiterDone := make(chan leasedResult, 1)
	go func() {
		object, release, resolveErr := resolver.ResolveContextWithLease(waiterCtx, ref)
		waiterDone <- leasedResult{object: object, release: release, err: resolveErr}
	}()
	select {
	case <-waiterCtx.secondErr:
	case <-time.After(2 * time.Second):
		t.Fatal("leased waiter did not reach the in-flight admission checkpoint")
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.inflight[ref]
		waiters := 0
		if call != nil {
			waiters = call.waiters
		}
		resolver.mu.Unlock()
		if waiters == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("leased waiter did not join the oversized producer")
		}
		time.Sleep(time.Millisecond)
	}

	// Force Close and producer cancellation into the post-parse,
	// pre-publication window. The already-admitted waiter must retain its
	// admission across retry and receive its own uncached parser lease.
	resolver.admissionMu.Lock()
	close(allowReader)
	deadline = time.Now().Add(2 * time.Second)
	for len(resolver.readSlots) != 0 {
		if time.Now().After(deadline) {
			resolver.admissionMu.Unlock()
			t.Fatal("producer did not finish parsing while publication was gated")
		}
		time.Sleep(time.Millisecond)
	}
	if err := resolver.Close(); err != nil {
		resolver.admissionMu.Unlock()
		t.Fatalf("Close before canceled producer publication: %v", err)
	}
	cancelProducer()
	resolver.admissionMu.Unlock()

	select {
	case resolveErr := <-producerDone:
		if !errors.Is(resolveErr, context.Canceled) {
			t.Fatalf("producer error = %v, want context.Canceled", resolveErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled producer did not finish")
	}

	var result leasedResult
	select {
	case result = <-waiterDone:
	case <-time.After(2 * time.Second):
		t.Fatal("admitted leased waiter did not retry after Close")
	}
	if result.err != nil {
		t.Fatalf("leased waiter retry after Close: %v", result.err)
	}
	if result.object.ObjectNumber != ref.ObjectNumber {
		t.Fatalf("leased waiter object number = %d, want %d", result.object.ObjectNumber, ref.ObjectNumber)
	}
	if value, ok := result.object.Value.(String); !ok || len(value) != len(payload) {
		t.Fatalf("leased waiter payload = type %T length %d, want String length %d", result.object.Value, len(value), len(payload))
	}
	if result.release == nil {
		t.Fatal("successful ResolveContextWithLease returned a nil release function")
	}

	allocationMu.Lock()
	activeUnits := admittedUnits - releasedUnits
	gotCacheReservationCalls := cacheReservationCalls
	allocationMu.Unlock()
	if activeUnits == 0 {
		result.release()
		t.Fatal("caller parser-allocation lease was not retained after retry")
	}
	if gotCacheReservationCalls != 0 {
		result.release()
		t.Fatalf("cache reservation callbacks = %d, want 0 for oversized object", gotCacheReservationCalls)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		result.release()
		t.Fatalf("oversized result was cached after Close: objects=%d bytes=%d", resolver.CachedObjects(), resolver.CachedBytes())
	}

	result.release()
	result.release()
	allocationMu.Lock()
	admitted, released := admittedUnits, releasedUnits
	allocationMu.Unlock()
	if admitted != released {
		t.Fatalf("parser allocation units after idempotent caller release: admitted=%d released=%d", admitted, released)
	}
	readMu.Lock()
	gotReadCalls := readCalls
	readMu.Unlock()
	if gotReadCalls != 2 {
		t.Fatalf("ReaderAt calls = %d, want producer read plus leased waiter retry", gotReadCalls)
	}
	resolver.mu.Lock()
	inflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("in-flight resolutions after leased retry = %d, want 0", inflight)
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

type countingReaderAt struct {
	reader   *bytes.Reader
	requests []int
}

func (r *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	r.requests = append(r.requests, len(p))
	return r.reader.ReadAt(p, off)
}

func TestObjectResolverUsesSmallWindowForSmallObjects(t *testing.T) {
	data := append([]byte("1 0 obj null endobj"), bytes.Repeat([]byte(" "), 64<<10)...)
	source := &countingReaderAt{reader: bytes.NewReader(data)}
	xref := XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}
	resolver, err := NewObjectResolver(source, int64(len(data)), xref, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatal(err)
	}
	if len(source.requests) != 1 || source.requests[0] != 4<<10 {
		t.Fatalf("ReaderAt request sizes = %v, want one 4096-byte read", source.requests)
	}
}

func TestObjectResolverGrowsWindowForLargeObjects(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 12<<10)
	data := append([]byte("2 0 obj ("), payload...)
	data = append(data, []byte(") endobj")...)
	source := &countingReaderAt{reader: bytes.NewReader(data)}
	xref := XRefTable{Entries: map[uint32]XRefEntry{
		2: {Kind: XRefInUse, Offset: 0},
	}}
	resolver, err := NewObjectResolver(source, int64(len(data)), xref, ResolverOptions{
		MaxObjectBytes: 20 << 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := resolver.Resolve(Reference{ObjectNumber: 2})
	if err != nil {
		t.Fatal(err)
	}
	value, ok := got.Value.(String)
	if !ok || len(value) != len(payload) {
		t.Fatalf("parsed string length = %d (type %T), want %d", len(value), got.Value, len(payload))
	}
	want := []int{4 << 10, 8 << 10, 16 << 10}
	if len(source.requests) != len(want) {
		t.Fatalf("ReaderAt request sizes = %v, want %v", source.requests, want)
	}
	for i := range want {
		if source.requests[i] != want[i] {
			t.Fatalf("ReaderAt request sizes = %v, want %v", source.requests, want)
		}
	}
}

func TestObjectResolverChecksCancellationDuringStreamTokenMetadataClone(t *testing.T) {
	tokens := make(map[string]Token, 128)
	for i := 0; i < 128; i++ {
		tokens[fmt.Sprintf("Length%d", i)] = Token{Raw: []byte("123"), Bytes: []byte("123")}
	}
	ctx := &cancelAfterErrChecksContext{
		Context:     context.Background(),
		cancelAfter: 5,
	}
	_, err := cloneStreamForReadWindowContext(ctx, Stream{IntegerTokens: tokens})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("stream token metadata clone error = %v, want context.Canceled", err)
	}
	if ctx.checks <= ctx.cancelAfter {
		t.Fatalf("context checks = %d, want cancellation during ObjectResolver metadata clone", ctx.checks)
	}
}

func TestObjectResolverChecksCancellationDuringStreamDataClone(t *testing.T) {
	data := make([]byte, 96<<10)
	ctx := &cancelAfterErrChecksContext{
		Context:     context.Background(),
		cancelAfter: 2,
	}
	_, err := cloneStreamForReadWindowContext(ctx, Stream{Data: data})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("stream data clone error = %v, want context.Canceled", err)
	}
	if ctx.checks <= ctx.cancelAfter {
		t.Fatalf("context checks = %d, want cancellation during ObjectResolver stream data clone", ctx.checks)
	}
}

func TestObjectResolverProgressiveWindowReleasesEachReadLease(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 12<<10)
	data := append([]byte("5 0 obj ("), payload...)
	data = append(data, []byte(") endobj")...)
	source := &countingReaderAt{reader: bytes.NewReader(data)}
	var reserveSizes []int64
	var activeBytes int64
	var activeBytesBeforeReserve []int64
	var releaseCalls int
	resolver, err := NewObjectResolver(source, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		5: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		MaxObjectBytes:         20 << 10,
		MaxConcurrentReadBytes: 20 << 10,
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(size int64) (func(), error) {
			activeBytesBeforeReserve = append(activeBytesBeforeReserve, activeBytes)
			reserveSizes = append(reserveSizes, size)
			activeBytes += size
			var once sync.Once
			return func() {
				once.Do(func() {
					activeBytes -= size
					releaseCalls++
				})
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 5}); err != nil {
		t.Fatal(err)
	}

	wantSizes := []int64{4 << 10, 8 << 10, 16 << 10}
	if len(reserveSizes) != len(wantSizes) {
		t.Fatalf("external reservation sizes = %v, want %v", reserveSizes, wantSizes)
	}
	for i := range wantSizes {
		if activeBytesBeforeReserve[i] != 0 {
			t.Fatalf("active external bytes before reservation %d = %d, want 0", i, activeBytesBeforeReserve[i])
		}
		if reserveSizes[i] != wantSizes[i] {
			t.Fatalf("external reservation sizes = %v, want %v", reserveSizes, wantSizes)
		}
	}
	if releaseCalls != len(wantSizes) || activeBytes != 0 {
		t.Fatalf("external read leases = %d releases, %d active bytes; want %d releases and 0 active bytes", releaseCalls, activeBytes, len(wantSizes))
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("local read reservations after progressive resolve = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
}

func TestObjectResolverCancellationBetweenProgressiveWindowsReleasesLease(t *testing.T) {
	payload := bytes.Repeat([]byte("c"), 12<<10)
	data := append([]byte("6 0 obj ("), payload...)
	data = append(data, []byte(") endobj")...)
	source := &countingReaderAt{reader: bytes.NewReader(data)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var reserveCalls int
	var releaseCalls int
	resolver, err := NewObjectResolver(source, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		6: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		MaxObjectBytes:         20 << 10,
		MaxConcurrentReadBytes: 20 << 10,
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			reserveCalls++
			return func() {
				releaseCalls++
				cancel()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.ResolveContext(ctx, Reference{ObjectNumber: 6}); !errors.Is(err, context.Canceled) {
		t.Fatalf("ResolveContext error = %v, want context.Canceled", err)
	}
	if reserveCalls != 1 || releaseCalls != 1 {
		t.Fatalf("external reservations/releases = %d/%d, want 1/1", reserveCalls, releaseCalls)
	}
	if len(source.requests) != 1 || source.requests[0] != 4<<10 {
		t.Fatalf("ReaderAt request sizes after cancellation = %v, want one 4096-byte read", source.requests)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("local read reservations after cancellation = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
}

func TestObjectResolverProgressiveWindowHonorsMaximum(t *testing.T) {
	payload := bytes.Repeat([]byte("z"), 12<<10)
	data := append([]byte("3 0 obj ("), payload...)
	data = append(data, []byte(") endobj")...)
	source := &countingReaderAt{reader: bytes.NewReader(data)}
	xref := XRefTable{Entries: map[uint32]XRefEntry{
		3: {Kind: XRefInUse, Offset: 0},
	}}
	resolver, err := NewObjectResolver(source, int64(len(data)), xref, ResolverOptions{
		InitialReadBytes: 2 << 10,
		MaxObjectBytes:   6 << 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 3}); err == nil {
		t.Fatal("expected object read limit error")
	}
	for _, size := range source.requests {
		if size > 6<<10 {
			t.Fatalf("ReaderAt request %d exceeds configured maximum", size)
		}
	}
	if len(source.requests) == 0 || source.requests[len(source.requests)-1] != 6<<10 {
		t.Fatalf("ReaderAt request sizes = %v, want final 6144-byte window", source.requests)
	}
}

type windowCaptureReaderAt struct {
	data   []byte
	window []byte
}

func (r *windowCaptureReaderAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := bytes.NewReader(r.data).ReadAt(p, off)
	r.window = p
	return n, err
}

func TestObjectResolverStreamDataOwnsExactPayload(t *testing.T) {
	payload := []byte("original")
	data := []byte("1 0 obj\n<< /Length 8 >>\nstream\noriginal\nendstream\nendobj")
	source := &windowCaptureReaderAt{data: data}
	resolver, err := NewObjectResolver(source, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := resolver.Resolve(Reference{ObjectNumber: 1})
	if err != nil {
		t.Fatal(err)
	}
	stream, ok := got.Value.(Stream)
	if !ok {
		t.Fatalf("object value = %T, want Stream", got.Value)
	}
	if !bytes.Equal(stream.Data, payload) {
		t.Fatalf("stream data = %q, want %q", stream.Data, payload)
	}
	if cap(stream.Data) != len(stream.Data) {
		t.Fatalf("stream data capacity = %d, want exact payload length %d", cap(stream.Data), len(stream.Data))
	}

	windowPayloadOffset := bytes.Index(source.window, payload)
	if windowPayloadOffset < 0 {
		t.Fatal("ReaderAt window does not contain stream payload")
	}
	copy(source.window[windowPayloadOffset:windowPayloadOffset+len(payload)], []byte("mutated!"))
	if !bytes.Equal(stream.Data, payload) {
		t.Fatalf("stream data aliases source read buffer: got %q after read-window mutation", stream.Data)
	}
}

func TestObjectResolverStreamWindowPreservesAbsoluteOffsets(t *testing.T) {
	prefix := []byte("% object prefix\n")
	streamData := bytes.Repeat([]byte{0, 0xff, 'x'}, 3000)
	objectBytes := append([]byte("4 0 obj\n<< /Length "), []byte(fmt.Sprint(len(streamData)))...)
	objectBytes = append(objectBytes, []byte(" >>\nstream\n")...)
	objectBytes = append(objectBytes, streamData...)
	objectBytes = append(objectBytes, []byte("\nendstream\nendobj")...)
	data := append(prefix, objectBytes...)
	source := &countingReaderAt{reader: bytes.NewReader(data)}
	xref := XRefTable{Entries: map[uint32]XRefEntry{
		4: {Kind: XRefInUse, Offset: uint64(len(prefix))},
	}}
	resolver, err := NewObjectResolver(source, int64(len(data)), xref, ResolverOptions{
		MaxObjectBytes: 32 << 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := resolver.Resolve(Reference{ObjectNumber: 4})
	if err != nil {
		t.Fatal(err)
	}
	stream, ok := got.Value.(Stream)
	if !ok {
		t.Fatalf("object value = %T, want Stream", got.Value)
	}
	if !bytes.Equal(stream.Data, streamData) {
		t.Fatal("stream data changed during progressive reads")
	}
	expectedDataOffset := len(prefix) + bytes.Index(objectBytes, streamData)
	if stream.DataOffset != expectedDataOffset {
		t.Fatalf("absolute stream data offset = %d, want %d", stream.DataOffset, expectedDataOffset)
	}
	if got.Offset != len(prefix) {
		t.Fatalf("object offset = %d, want %d", got.Offset, len(prefix))
	}
}

// concurrentReaderAt measures overlapping reads while remaining safe for
// concurrent callers, as required by the io.ReaderAt contract.
type concurrentReaderAt struct {
	reader    *bytes.Reader
	mu        sync.Mutex
	active    int
	maxActive int
}

func (r *concurrentReaderAt) ReadAt(p []byte, off int64) (int, error) {
	r.mu.Lock()
	r.active++
	if r.active > r.maxActive {
		r.maxActive = r.active
	}
	r.mu.Unlock()

	time.Sleep(20 * time.Millisecond)
	n, err := r.reader.ReadAt(p, off)

	r.mu.Lock()
	r.active--
	r.mu.Unlock()
	return n, err
}

func TestObjectResolverReadsIndependentObjectsConcurrently(t *testing.T) {
	data := []byte("1 0 obj (first) endobj\n2 0 obj (second) endobj")
	offset1 := strings.Index(string(data), "1 0 obj")
	offset2 := strings.Index(string(data), "2 0 obj")
	source := &concurrentReaderAt{reader: bytes.NewReader(data)}
	resolver, err := NewObjectResolver(source, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(offset1)},
		2: {Kind: XRefInUse, Offset: uint64(offset2)},
	}}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, number := range []uint32{1, 2} {
		wg.Add(1)
		go func(number uint32) {
			defer wg.Done()
			_, resolveErr := resolver.Resolve(Reference{ObjectNumber: number})
			errs <- resolveErr
		}(number)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	source.mu.Lock()
	maxActive := source.maxActive
	source.mu.Unlock()
	if maxActive < 2 {
		t.Fatalf("maximum concurrent ReaderAt calls = %d, want at least 2", maxActive)
	}
	if resolver.CachedObjects() != 2 {
		t.Fatalf("cached objects = %d, want 2", resolver.CachedObjects())
	}
}

// singleflightReaderAt counts physical reads and delays them enough for
// concurrent callers to overlap if duplicate resolution is not coalesced.
func TestObjectResolverCanceledWhileWaitingForReadSlot(t *testing.T) {
	data := []byte("0123456789abcdef0123456789abcdef")
	reader := &blockingReaderAt{started: make(chan struct{}, 1), release: make(chan struct{}), data: data}
	var (
		mu           sync.Mutex
		reserveCalls int
		releaseCalls int
	)
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{}, ResolverOptions{
		InitialReadBytes:       32,
		MaxObjectBytes:         32,
		MaxConcurrentReadBytes: 32,
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			mu.Lock()
			reserveCalls++
			mu.Unlock()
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

	type readResult struct {
		release func()
		err     error
	}
	firstDone := make(chan readResult, 1)
	go func() {
		_, _, readErr, release := resolver.readAtWindowContext(context.Background(), 32, 0, true)
		firstDone <- readResult{release: release, err: readErr}
	}()
	select {
	case <-reader.started:
	case <-time.After(2 * time.Second):
		t.Fatal("first source read did not reach ReaderAt")
	}

	baseCtx, cancel := context.WithCancel(context.Background())
	ctx := &observedDoneContext{Context: baseCtx, observed: make(chan struct{})}
	secondDone := make(chan readResult, 1)
	go func() {
		_, _, readErr, release := resolver.readAtWindowContext(ctx, 32, 0, true)
		secondDone <- readResult{release: release, err: readErr}
	}()
	select {
	case <-ctx.observed:
	case <-time.After(2 * time.Second):
		t.Fatal("second read did not begin waiting for a read slot")
	}
	cancel()
	select {
	case got := <-secondDone:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("second read while waiting for slot = %v, want context.Canceled", got.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second read did not stop after cancellation while waiting for a slot")
	}

	if got := len(resolver.readSlots); got != 1 {
		t.Fatalf("read slots after canceled waiter = %d, want 1 for the active first read", got)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 32 {
		t.Fatalf("read budget after canceled slot waiter = %d, want 32 for the active first read", used)
	}
	mu.Lock()
	gotReserveCalls := reserveCalls
	gotReleaseCalls := releaseCalls
	mu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 0 {
		t.Fatalf("external reservations before first read release = %d/%d, want 1/0", gotReserveCalls, gotReleaseCalls)
	}

	close(reader.release)
	first := <-firstDone
	if first.err != nil {
		t.Fatalf("first source read: %v", first.err)
	}
	first.release()
	resolver.readBudget.mu.Lock()
	used = resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("read reservations after releasing first read = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
	mu.Lock()
	gotReserveCalls = reserveCalls
	gotReleaseCalls = releaseCalls
	mu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 1 {
		t.Fatalf("external reservations after first read release = %d/%d, want 1/1", gotReserveCalls, gotReleaseCalls)
	}
}

func TestObjectResolverBoundsConcurrentSourceReads(t *testing.T) {
	data := []byte("1 0 obj (first) endobj\n2 0 obj (second) endobj")
	offset1 := strings.Index(string(data), "1 0 obj")
	offset2 := strings.Index(string(data), "2 0 obj")
	source := &concurrentReaderAt{reader: bytes.NewReader(data)}
	resolver, err := NewObjectResolver(source, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(offset1)},
		2: {Kind: XRefInUse, Offset: uint64(offset2)},
	}}, ResolverOptions{MaxConcurrentReads: 1})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, number := range []uint32{1, 2} {
		wg.Add(1)
		go func(number uint32) {
			defer wg.Done()
			_, resolveErr := resolver.Resolve(Reference{ObjectNumber: number})
			errs <- resolveErr
		}(number)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	source.mu.Lock()
	maxActive := source.maxActive
	source.mu.Unlock()
	if maxActive != 1 {
		t.Fatalf("maximum concurrent ReaderAt calls = %d, want 1", maxActive)
	}
}

type singleflightReaderAt struct {
	reader *bytes.Reader
	mu     sync.Mutex
	reads  int
}

func (r *singleflightReaderAt) ReadAt(p []byte, off int64) (int, error) {
	r.mu.Lock()
	r.reads++
	r.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	return r.reader.ReadAt(p, off)
}

func TestObjectResolverCoalescesConcurrentSameReference(t *testing.T) {
	data := []byte("5 0 obj (shared payload) endobj")
	source := &singleflightReaderAt{reader: bytes.NewReader(data)}
	resolver, err := NewObjectResolver(source, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		5: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	const callers = 12
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, resolveErr := resolver.Resolve(Reference{ObjectNumber: 5})
			if resolveErr == nil {
				if value, ok := got.Value.(String); !ok || string(value) != "shared payload" {
					resolveErr = fmt.Errorf("resolved value = %#v", got.Value)
				}
			}
			errs <- resolveErr
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	source.mu.Lock()
	reads := source.reads
	source.mu.Unlock()
	if reads != 1 {
		t.Fatalf("physical ReaderAt calls = %d, want 1", reads)
	}
	if resolver.CachedObjects() != 1 {
		t.Fatalf("cached objects = %d, want 1", resolver.CachedObjects())
	}
}

func TestNewObjectResolverRejectsExcessiveConcurrentReadLimit(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	_, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
		MaxConcurrentReads: maxConcurrentSourceReads + 1,
	})
	if err == nil || !strings.Contains(err.Error(), "exceeds hard limit") {
		t.Fatalf("constructor error = %v, want excessive concurrent-read limit error", err)
	}
}

func TestNewObjectResolverDefaultsConcurrentReadLimit(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cap(resolver.readSlots) != 64 {
		t.Fatalf("default read-slot capacity = %d, want 64", cap(resolver.readSlots))
	}
}

func TestNewObjectResolverRejectsReadWindowLargerThanAggregateBudget(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	_, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
		InitialReadBytes:       8 << 10,
		MaxConcurrentReadBytes: 4 << 10,
	})
	if err == nil || !strings.Contains(err.Error(), "initial read window") {
		t.Fatalf("constructor error = %v, want initial-window budget error", err)
	}
}

func waitForSourceReadBudgetWaiters(t *testing.T, budget *sourceReadBudget, want int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		budget.mu.Lock()
		got := len(budget.waiters)
		budget.mu.Unlock()
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("queued budget waiters = %d, want %d", got, want)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSourceReadBudgetBlockingAcquirePreservesHeadOfLineFIFO(t *testing.T) {
	budget := newSourceReadBudget(10)
	if err := budget.acquire(context.Background(), 10); err != nil {
		t.Fatal(err)
	}

	headDone := make(chan error, 1)
	go func() {
		headDone <- budget.acquire(context.Background(), 9)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 1)

	tailDone := make(chan error, 1)
	go func() {
		tailDone <- budget.acquire(context.Background(), 2)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 2)

	// Two free bytes would satisfy the tail, but FIFO requires the nine-byte
	// head waiter to remain first and block the smaller request.
	budget.release(2)
	budget.mu.Lock()
	usedAfterPartialRelease := budget.used
	queuedAfterPartialRelease := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if usedAfterPartialRelease != 8 {
		t.Fatalf("reserved bytes after partial release = %d, want 8", usedAfterPartialRelease)
	}
	if len(queuedAfterPartialRelease) != 2 {
		t.Fatalf("waiters after partial release = %d, want 2", len(queuedAfterPartialRelease))
	}
	select {
	case err := <-headDone:
		t.Fatalf("head waiter returned before enough capacity: %v", err)
	default:
	}
	select {
	case err := <-tailDone:
		t.Fatalf("tail waiter bypassed FIFO head: %v", err)
	default:
	}

	// Release enough additional capacity for the nine-byte head waiter.
	// The two-byte tail must remain queued until the head is granted and released.
	budget.release(8)
	if err := <-headDone; err != nil {
		t.Fatalf("head acquire error = %v", err)
	}
	budget.mu.Lock()
	usedWithHead := budget.used
	queuedWithTail := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if usedWithHead != 9 {
		t.Fatalf("reserved bytes after head grant = %d, want 9", usedWithHead)
	}
	if len(queuedWithTail) != 1 || queuedWithTail[0].size != 2 {
		t.Fatalf("waiters after head grant = %#v, want only the two-byte tail", queuedWithTail)
	}
	select {
	case err := <-tailDone:
		t.Fatalf("tail waiter returned before its reservation fit: %v", err)
	default:
	}

	budget.release(9)
	if err := <-tailDone; err != nil {
		t.Fatalf("tail acquire error = %v", err)
	}
	budget.mu.Lock()
	usedWithTail := budget.used
	queuedAtEnd := len(budget.waiters)
	budget.mu.Unlock()
	if usedWithTail != 2 {
		t.Fatalf("reserved bytes after tail grant = %d, want 2", usedWithTail)
	}
	if queuedAtEnd != 0 {
		t.Fatalf("queued waiters at end = %d, want 0", queuedAtEnd)
	}
	budget.release(2)
	budget.mu.Lock()
	finalUsed := budget.used
	budget.mu.Unlock()
	if finalUsed != 0 {
		t.Fatalf("final reserved bytes = %d, want 0", finalUsed)
	}
}

func TestSourceReadBudgetGrantsReservationsInFIFOOrder(t *testing.T) {
	budget := newSourceReadBudget(10)
	if err := budget.acquire(context.Background(), 10); err != nil {
		t.Fatal(err)
	}

	largeAcquired := make(chan struct{})
	smallAcquired := make(chan struct{})
	releaseLarge := make(chan struct{})
	releaseSmall := make(chan struct{})
	errs := make(chan error, 2)
	go func() {
		if err := budget.acquire(context.Background(), 10); err != nil {
			errs <- err
			return
		}
		close(largeAcquired)
		<-releaseLarge
		budget.release(10)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 1)

	go func() {
		if err := budget.acquire(context.Background(), 1); err != nil {
			errs <- err
			return
		}
		close(smallAcquired)
		<-releaseSmall
		budget.release(1)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 2)
	budget.release(10)

	select {
	case <-largeAcquired:
	case err := <-errs:
		t.Fatalf("large FIFO waiter failed: %v", err)
	case <-time.After(time.Second):
		t.Fatal("large FIFO waiter was not granted")
	}
	select {
	case <-smallAcquired:
		t.Fatal("later small request bypassed the earlier large request")
	case err := <-errs:
		t.Fatalf("small FIFO waiter failed: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(releaseLarge)
	select {
	case <-smallAcquired:
	case err := <-errs:
		t.Fatalf("small FIFO waiter failed after capacity release: %v", err)
	case <-time.After(time.Second):
		t.Fatal("small FIFO waiter was not granted after the head waiter released")
	}
	close(releaseSmall)
}

func TestSourceReadBudgetTryAcquireDoesNotBypassQueuedWaiter(t *testing.T) {
	budget := newSourceReadBudget(10)
	if err := budget.acquire(context.Background(), 6); err != nil {
		t.Fatal(err)
	}
	headAcquired := make(chan struct{})
	headRelease := make(chan struct{})
	headDone := make(chan error, 1)
	go func() {
		if err := budget.acquire(context.Background(), 5); err != nil {
			headDone <- err
			return
		}
		close(headAcquired)
		<-headRelease
		budget.release(5)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 1)

	// Four bytes are currently free, but the older five-byte waiter owns
	// admission priority. A nested/non-waiting one-byte read must not jump it.
	if err := budget.tryAcquire(context.Background(), 1); err == nil {
		t.Fatal("non-waiting acquisition bypassed an older queued waiter")
	}
	budget.mu.Lock()
	used := budget.used
	budget.mu.Unlock()
	if used != 6 {
		t.Fatalf("budget after rejected bypass = %d, want 6", used)
	}

	budget.release(6)
	select {
	case <-headAcquired:
	case err := <-headDone:
		t.Fatalf("head waiter failed: %v", err)
	case <-time.After(time.Second):
		t.Fatal("head waiter was not granted after capacity release")
	}
	close(headRelease)
}

func TestSourceReadBudgetCanceledHeadWaiterUnblocksQueue(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}
	headCtx, cancelHead := context.WithCancel(context.Background())
	headDone := make(chan error, 1)
	go func() { headDone <- budget.acquire(headCtx, 8) }()
	waitForSourceReadBudgetWaiters(t, budget, 1)

	tailAcquired := make(chan struct{})
	tailRelease := make(chan struct{})
	tailDone := make(chan error, 1)
	go func() {
		if err := budget.acquire(context.Background(), 1); err != nil {
			tailDone <- err
			return
		}
		close(tailAcquired)
		<-tailRelease
		budget.release(1)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 2)

	cancelHead()
	if err := <-headDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled head waiter error = %v, want context.Canceled", err)
	}
	budget.release(8)
	select {
	case <-tailAcquired:
	case err := <-tailDone:
		t.Fatalf("tail waiter failed: %v", err)
	case <-time.After(time.Second):
		t.Fatal("tail waiter remained blocked after canceled head was removed")
	}
	close(tailRelease)
}

func TestSourceReadBudgetCanceledMiddleWaiterPreservesFIFOOrder(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}

	headAcquired := make(chan struct{})
	headRelease := make(chan struct{})
	headDone := make(chan error, 1)
	go func() {
		if err := budget.acquire(context.Background(), 8); err != nil {
			headDone <- err
			return
		}
		close(headAcquired)
		<-headRelease
		budget.release(8)
		headDone <- nil
	}()
	waitForSourceReadBudgetWaiters(t, budget, 1)

	middleCtx, cancelMiddle := context.WithCancel(context.Background())
	defer cancelMiddle()
	middleDone := make(chan error, 1)
	go func() {
		middleDone <- budget.acquire(middleCtx, 1)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 2)

	tailAcquired := make(chan struct{})
	tailRelease := make(chan struct{})
	tailDone := make(chan error, 1)
	go func() {
		if err := budget.acquire(context.Background(), 1); err != nil {
			tailDone <- err
			return
		}
		close(tailAcquired)
		<-tailRelease
		budget.release(1)
		tailDone <- nil
	}()
	waitForSourceReadBudgetWaiters(t, budget, 3)

	budget.mu.Lock()
	queuedBeforeCancel := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if len(queuedBeforeCancel) != 3 {
		t.Fatalf("queued waiters before middle cancellation = %d, want 3", len(queuedBeforeCancel))
	}
	headWaiter := queuedBeforeCancel[0]
	middleWaiter := queuedBeforeCancel[1]
	tailWaiter := queuedBeforeCancel[2]

	cancelMiddle()
	select {
	case err := <-middleDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled middle waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled middle waiter did not return")
	}

	budget.mu.Lock()
	waiters := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if len(waiters) != 2 {
		t.Fatalf("queued waiters after middle cancellation = %d, want 2", len(waiters))
	}
	if waiters[0] != headWaiter || waiters[1] != tailWaiter {
		t.Fatalf("middle cancellation changed FIFO waiter identities: got [%p %p], want [%p %p] (removed %p)", waiters[0], waiters[1], headWaiter, tailWaiter, middleWaiter)
	}
	if waiters[0].size != 8 || waiters[1].size != 1 {
		t.Fatalf("remaining waiter sizes = [%d %d], want FIFO [8 1]", waiters[0].size, waiters[1].size)
	}

	budget.release(8)
	select {
	case <-headAcquired:
	case err := <-headDone:
		t.Fatalf("head waiter failed: %v", err)
	case <-time.After(time.Second):
		t.Fatal("head waiter was not granted after capacity release")
	}
	select {
	case <-tailAcquired:
		t.Fatal("tail waiter bypassed the earlier head reservation")
	case err := <-tailDone:
		t.Fatalf("tail waiter failed: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	close(headRelease)
	select {
	case err := <-headDone:
		if err != nil {
			t.Fatalf("head waiter completion: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("head waiter did not release its reservation")
	}
	select {
	case <-tailAcquired:
	case err := <-tailDone:
		t.Fatalf("tail waiter failed after head release: %v", err)
	case <-time.After(time.Second):
		t.Fatal("tail waiter was not granted after head release")
	}
	close(tailRelease)
	select {
	case err := <-tailDone:
		if err != nil {
			t.Fatalf("tail waiter completion: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("tail waiter did not release its reservation")
	}

	budget.mu.Lock()
	used := budget.used
	queued := len(budget.waiters)
	budget.mu.Unlock()
	if used != 0 {
		t.Fatalf("reserved bytes after all waiters completed = %d, want 0", used)
	}
	if queued != 0 {
		t.Fatalf("queued waiters after all waiters completed = %d, want 0", queued)
	}
}

func TestSourceReadBudgetReleaseRacingWithQueuedCancellationPreservesAccounting(t *testing.T) {
	const waiterCount = 32
	const reservationSize int64 = waiterCount * 2
	const iterations = 16

	for iteration := 0; iteration < iterations; iteration++ {
		budget := newSourceReadBudget(reservationSize)
		if err := budget.acquire(context.Background(), reservationSize); err != nil {
			t.Fatal(err)
		}

		type waiter struct {
			cancel context.CancelFunc
			done   chan error
		}
		waiters := make([]waiter, waiterCount)
		for i := range waiters {
			ctx, cancel := context.WithCancel(context.Background())
			waiters[i] = waiter{cancel: cancel, done: make(chan error, 1)}
			go func(ctx context.Context, done chan error) {
				err := budget.acquire(ctx, 2)
				if err == nil {
					// A grant may win the cancellation race. Successful
					// acquisitions own a lease and must return it.
					budget.release(2)
				}
				done <- err
			}(ctx, waiters[i].done)
			waitForSourceReadBudgetWaiters(t, budget, i+1)
		}

		start := make(chan struct{})
		var racers sync.WaitGroup
		racers.Add(1 + waiterCount)
		go func() {
			defer racers.Done()
			<-start
			budget.release(reservationSize / 2)
		}()
		for i := range waiters {
			go func(cancel context.CancelFunc) {
				defer racers.Done()
				<-start
				cancel()
			}(waiters[i].cancel)
		}
		close(start)
		racers.Wait()

		for i := range waiters {
			select {
			case err := <-waiters[i].done:
				if err != nil && !errors.Is(err, context.Canceled) {
					t.Fatalf("iteration %d waiter %d error = %v, want nil or context.Canceled", iteration, i, err)
				}
			case <-time.After(time.Second):
				t.Fatalf("iteration %d waiter %d did not return", iteration, i)
			}
		}

		budget.mu.Lock()
		used := budget.used
		queued := len(budget.waiters)
		queueNil := budget.waiters == nil
		budget.mu.Unlock()
		if used != reservationSize/2 || queued != 0 || !queueNil {
			t.Fatalf("iteration %d after release/cancel race: used=%d queued=%d queueNil=%t, want %d/0/true", iteration, used, queued, queueNil, reservationSize/2)
		}

		budget.release(reservationSize / 2)
		budget.mu.Lock()
		used = budget.used
		queued = len(budget.waiters)
		queueNil = budget.waiters == nil
		budget.mu.Unlock()
		if used != 0 || queued != 0 || !queueNil {
			t.Fatalf("iteration %d final budget state: used=%d queued=%d queueNil=%t, want 0/0/true", iteration, used, queued, queueNil)
		}
	}
}

func TestSourceReadBudgetPartialReleaseCancellationPreservesFIFOGrants(t *testing.T) {
	budget := newSourceReadBudget(12)
	if err := budget.acquire(context.Background(), 12); err != nil {
		t.Fatal(err)
	}

	type waiterResult struct {
		name string
		err  error
	}
	headAcquired := make(chan struct{})
	headRelease := make(chan struct{})
	headDone := make(chan waiterResult, 1)
	go func() {
		err := budget.acquire(context.Background(), 8)
		if err == nil {
			close(headAcquired)
			<-headRelease
			budget.release(8)
		}
		headDone <- waiterResult{name: "head", err: err}
	}()
	waitForSourceReadBudgetWaiters(t, budget, 1)
	budget.mu.Lock()
	head := budget.waiters[0]
	budget.mu.Unlock()

	middleCtx, cancelMiddle := context.WithCancel(context.Background())
	middleDone := make(chan waiterResult, 1)
	go func() {
		middleDone <- waiterResult{name: "middle", err: budget.acquire(middleCtx, 4)}
	}()
	waitForSourceReadBudgetWaiters(t, budget, 2)
	budget.mu.Lock()
	middle := budget.waiters[1]
	budget.mu.Unlock()

	tailAcquired := make(chan struct{})
	tailRelease := make(chan struct{})
	tailDone := make(chan waiterResult, 1)
	go func() {
		err := budget.acquire(context.Background(), 2)
		if err == nil {
			close(tailAcquired)
			<-tailRelease
			budget.release(2)
		}
		tailDone <- waiterResult{name: "tail", err: err}
	}()
	waitForSourceReadBudgetWaiters(t, budget, 3)
	budget.mu.Lock()
	tail := budget.waiters[2]
	budget.mu.Unlock()

	// Seven free bytes could satisfy both queued followers, but the eight-byte
	// head retains FIFO priority until the final byte is released.
	budget.release(7)
	budget.mu.Lock()
	used := budget.used
	queued := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if used != 5 {
		t.Fatalf("reserved bytes after partial release = %d, want 5", used)
	}
	if len(queued) != 3 || queued[0] != head || queued[1] != middle || queued[2] != tail {
		t.Fatalf("waiters after partial release = %#v, want original FIFO order", queued)
	}
	select {
	case <-headAcquired:
		t.Fatal("eight-byte head was granted with only seven bytes free")
	case <-tailAcquired:
		t.Fatal("two-byte tail bypassed the blocked FIFO head")
	default:
	}

	cancelMiddle()
	select {
	case result := <-middleDone:
		if !errors.Is(result.err, context.Canceled) {
			t.Fatalf("middle waiter error = %v, want context.Canceled", result.err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled middle waiter did not return")
	}
	budget.mu.Lock()
	used = budget.used
	queued = append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if used != 5 {
		t.Fatalf("reserved bytes after middle cancellation = %d, want 5", used)
	}
	if len(queued) != 2 || queued[0] != head || queued[1] != tail {
		t.Fatalf("surviving waiters after middle cancellation = %#v, want head then tail", queued)
	}

	// The head is granted only when its full reservation fits. The smaller
	// tail remains queued while the head owns the entire remaining budget.
	budget.release(1)
	select {
	case <-headAcquired:
	case result := <-headDone:
		t.Fatalf("head waiter failed: %v", result.err)
	case <-time.After(time.Second):
		t.Fatal("head waiter was not granted after its reservation became available")
	}
	budget.mu.Lock()
	used = budget.used
	queued = append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if used != 12 {
		t.Fatalf("reserved bytes after head grant = %d, want 12", used)
	}
	if len(queued) != 1 || queued[0] != tail {
		t.Fatalf("waiters after head grant = %#v, want only tail", queued)
	}
	select {
	case <-tailAcquired:
		t.Fatal("tail waiter was granted before the head released its reservation")
	default:
	}

	close(headRelease)
	select {
	case result := <-headDone:
		if result.err != nil {
			t.Fatalf("head waiter error = %v, want nil", result.err)
		}
	case <-time.After(time.Second):
		t.Fatal("head waiter did not finish after release")
	}
	select {
	case <-tailAcquired:
	case result := <-tailDone:
		t.Fatalf("tail waiter failed: %v", result.err)
	case <-time.After(time.Second):
		t.Fatal("tail waiter was not granted after head release")
	}

	// Four bytes from the original reservation remain; return them and the
	// tail lease independently, then verify all accounting and queue state.
	budget.release(4)
	close(tailRelease)
	select {
	case result := <-tailDone:
		if result.err != nil {
			t.Fatalf("tail waiter error = %v, want nil", result.err)
		}
	case <-time.After(time.Second):
		t.Fatal("tail waiter did not finish after release")
	}
	budget.mu.Lock()
	used = budget.used
	queuedCount := len(budget.waiters)
	queueNil := budget.waiters == nil
	budget.mu.Unlock()
	if used != 0 || queuedCount != 0 || !queueNil {
		t.Fatalf("final budget state = (%d bytes, %d waiters, queue nil %t), want (0, 0, true)", used, queuedCount, queueNil)
	}
}

func TestSourceReadBudgetConcurrentGrantCancellationReleasesAllReservations(t *testing.T) {
	const waiterCount = 32
	const reservationSize int64 = waiterCount * 2
	budget := newSourceReadBudget(reservationSize)
	if err := budget.acquire(context.Background(), reservationSize); err != nil {
		t.Fatal(err)
	}

	type gatedWaiter struct {
		ctx  *grantCancelRaceContext
		done chan error
	}
	waiters := make([]gatedWaiter, waiterCount)
	for i := range waiters {
		ctx := &grantCancelRaceContext{
			Context:       context.Background(),
			done:          make(chan struct{}),
			doneRequested: make(chan struct{}),
			allowDone:     make(chan struct{}),
		}
		waiters[i] = gatedWaiter{ctx: ctx, done: make(chan error, 1)}
		go func(ctx *grantCancelRaceContext, done chan error) {
			done <- budget.acquire(ctx, 2)
		}(ctx, waiters[i].done)
		waitForSourceReadBudgetWaiters(t, budget, i+1)
	}

	// Hold every acquire at select setup until all 32 requests are queued.
	for i := range waiters {
		select {
		case <-waiters[i].ctx.doneRequested:
		case <-time.After(time.Second):
			t.Fatalf("waiter %d did not begin selecting on cancellation", i)
		}
	}

	// One release grants the entire queue. Cancel every context before any
	// waiter can enter select, making grant and cancellation simultaneously
	// observable by all acquire calls.
	budget.release(reservationSize)
	budget.mu.Lock()
	used := budget.used
	queued := len(budget.waiters)
	budget.mu.Unlock()
	if used != reservationSize || queued != 0 {
		t.Fatalf("state after granting all waiters: used=%d queued=%d, want %d/0", used, queued, reservationSize)
	}
	for i := range waiters {
		close(waiters[i].ctx.done)
	}
	for i := range waiters {
		close(waiters[i].ctx.allowDone)
	}

	for i := range waiters {
		select {
		case err := <-waiters[i].done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("waiter %d acquire error = %v, want context.Canceled", i, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("waiter %d did not return after simultaneous grant and cancellation", i)
		}
	}

	budget.mu.Lock()
	used = budget.used
	queued = len(budget.waiters)
	queueNil := budget.waiters == nil
	budget.mu.Unlock()
	if used != 0 || queued != 0 || !queueNil {
		t.Fatalf("final budget state: used=%d queued=%d queueNil=%t, want 0/0/true", used, queued, queueNil)
	}
}

func TestSourceReadBudgetCancellationAfterGrantReleasesReservation(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}

	ctx := &cancelAfterErrContext{
		Context:  context.Background(),
		cancelAt: 3, // Initial check, locked admission check, then post-grant check.
		done:     make(chan struct{}),
	}
	done := make(chan error, 1)
	go func() {
		done <- budget.acquire(ctx, 8)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 1)

	// Grant the queued request before its post-grant context check. The
	// cancellation is triggered by that check, so acquire must return the
	// granted reservation instead of leaking the full aggregate budget.
	budget.release(8)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("post-grant acquire error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled post-grant waiter did not return")
	}

	budget.mu.Lock()
	used := budget.used
	queued := len(budget.waiters)
	budget.mu.Unlock()
	if used != 0 {
		t.Fatalf("reserved bytes after post-grant cancellation = %d, want 0", used)
	}
	if queued != 0 {
		t.Fatalf("queued waiters after post-grant cancellation = %d, want 0", queued)
	}
}

func TestSourceReadBudgetCancellationRacingWithGrantReleasesExactlyOnce(t *testing.T) {
	const iterations = 32
	for iteration := 0; iteration < iterations; iteration++ {
		budget := newSourceReadBudget(8)
		if err := budget.acquire(context.Background(), 8); err != nil {
			t.Fatal(err)
		}

		ctx := &grantCancelRaceContext{
			Context:       context.Background(),
			done:          make(chan struct{}),
			doneRequested: make(chan struct{}),
			allowDone:     make(chan struct{}),
		}
		done := make(chan error, 1)
		go func() {
			done <- budget.acquire(ctx, 8)
		}()
		waitForSourceReadBudgetWaiters(t, budget, 1)

		// acquire has appended its waiter and is now evaluating the select.
		// Hold Done() until the reservation is granted and cancellation is
		// signaled, making both select cases ready at the same instant.
		select {
		case <-ctx.doneRequested:
		case <-time.After(time.Second):
			t.Fatal("acquire did not begin selecting on the cancellation channel")
		}
		budget.release(8)
		close(ctx.done)
		close(ctx.allowDone)

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("iteration %d acquire error = %v, want context.Canceled", iteration, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("iteration %d canceled waiter did not return", iteration)
		}

		budget.mu.Lock()
		used := budget.used
		queued := len(budget.waiters)
		budget.mu.Unlock()
		if used != 0 {
			t.Fatalf("iteration %d reserved bytes = %d, want 0 (possible double-release/leak)", iteration, used)
		}
		if queued != 0 {
			t.Fatalf("iteration %d queued waiters = %d, want 0", iteration, queued)
		}
	}
}

func TestSourceReadBudgetCanceledWaiterFreesHardLimitQueueSlot(t *testing.T) {
	budget := newSourceReadBudget(8)
	budget.mu.Lock()
	budget.used = budget.limit
	for i := 0; i < maxSourceReadBudgetWaiters-1; i++ {
		budget.waiters = append(budget.waiters, &sourceReadBudgetWaiter{
			size:  1,
			ready: make(chan struct{}),
		})
	}
	firstWaiter := budget.waiters[0]
	budget.mu.Unlock()

	firstCtx, cancelFirst := context.WithCancel(context.Background())
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- budget.acquire(firstCtx, 1)
	}()
	waitForSourceReadBudgetWaiters(t, budget, maxSourceReadBudgetWaiters)
	cancelFirst()
	select {
	case err := <-firstDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("first canceled waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("first waiter did not leave the full queue after cancellation")
	}

	budget.mu.Lock()
	waitersAfterFirstCancel := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if len(waitersAfterFirstCancel) != maxSourceReadBudgetWaiters-1 {
		t.Fatalf("waiter count after cancellation = %d, want %d", len(waitersAfterFirstCancel), maxSourceReadBudgetWaiters-1)
	}
	if waitersAfterFirstCancel[0] != firstWaiter {
		t.Fatal("canceling the tail waiter changed the existing queue head")
	}

	secondCtx, cancelSecond := context.WithCancel(context.Background())
	secondDone := make(chan error, 1)
	go func() {
		secondDone <- budget.acquire(secondCtx, 1)
	}()
	waitForSourceReadBudgetWaiters(t, budget, maxSourceReadBudgetWaiters)
	cancelSecond()
	select {
	case err := <-secondDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("second canceled waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("replacement waiter did not leave the queue after cancellation")
	}

	budget.mu.Lock()
	finalWaiterCount := len(budget.waiters)
	finalHead := budget.waiters[0]
	budget.mu.Unlock()
	if finalWaiterCount != maxSourceReadBudgetWaiters-1 {
		t.Fatalf("final waiter count = %d, want %d", finalWaiterCount, maxSourceReadBudgetWaiters-1)
	}
	if finalHead != firstWaiter {
		t.Fatal("replacement waiter admission changed existing FIFO queue order")
	}
}

func TestSourceReadBudgetRejectsWaiterQueueAtHardLimit(t *testing.T) {
	budget := newSourceReadBudget(8)
	budget.mu.Lock()
	budget.used = budget.limit
	for i := 0; i < maxSourceReadBudgetWaiters; i++ {
		budget.waiters = append(budget.waiters, &sourceReadBudgetWaiter{
			size:  1,
			ready: make(chan struct{}),
		})
	}
	before := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()

	err := budget.acquire(context.Background(), 1)
	if err == nil || !strings.Contains(err.Error(), "waiter queue exceeds hard limit") {
		t.Fatalf("acquire with a full waiter queue error = %v, want hard-limit error", err)
	}

	budget.mu.Lock()
	used := budget.used
	remaining := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if used != 8 {
		t.Fatalf("reserved bytes after rejected waiter = %d, want 8", used)
	}
	if len(remaining) != maxSourceReadBudgetWaiters {
		t.Fatalf("waiter count after rejected request = %d, want %d", len(remaining), maxSourceReadBudgetWaiters)
	}
	for i := range before {
		if remaining[i] != before[i] {
			t.Fatalf("waiter %d changed after hard-limit rejection", i)
		}
	}
}

func TestSourceReadBudgetReleasesEmptyWaiterQueueStorage(t *testing.T) {
	tests := []struct {
		name   string
		cancel bool
	}{
		{name: "grant"},
		{name: "cancel", cancel: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			budget := newSourceReadBudget(8)
			if err := budget.acquire(context.Background(), 8); err != nil {
				t.Fatal(err)
			}

			// Preserve spare capacity so draining the final waiter must
			// explicitly release the backing array rather than relying on
			// slice growth or allocator behavior.
			budget.mu.Lock()
			budget.waiters = make([]*sourceReadBudgetWaiter, 0, 8)
			budget.mu.Unlock()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- budget.acquire(ctx, 8)
			}()
			waitForSourceReadBudgetWaiters(t, budget, 1)

			if tc.cancel {
				cancel()
			} else {
				budget.release(8)
			}

			select {
			case err := <-done:
				if tc.cancel {
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("canceled acquire error = %v, want context.Canceled", err)
					}
				} else if err != nil {
					t.Fatalf("granted acquire error = %v, want nil", err)
				}
			case <-time.After(time.Second):
				t.Fatal("waiter did not leave the queue")
			}

			// Release the original reservation after cancellation, or the
			// newly granted reservation after successful admission.
			budget.release(8)
			budget.mu.Lock()
			waiters := budget.waiters
			used := budget.used
			budget.mu.Unlock()
			if waiters != nil {
				t.Fatalf("empty waiter queue retains backing storage: len=%d cap=%d", len(waiters), cap(waiters))
			}
			if used != 0 {
				t.Fatalf("reserved bytes after queue drain = %d, want 0", used)
			}
		})
	}
}

func TestSourceReadBudgetCancellationBurstPreservesSurvivorOrder(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}

	type waiter struct {
		cancel   context.CancelFunc
		acquired chan struct{}
		release  chan struct{}
		done     chan error
	}
	const waiterCount = 6
	waiters := make([]waiter, waiterCount)
	for i := range waiters {
		ctx, cancel := context.WithCancel(context.Background())
		waiters[i] = waiter{
			cancel:   cancel,
			acquired: make(chan struct{}),
			release:  make(chan struct{}),
			done:     make(chan error, 1),
		}
		go func(w waiter, ctx context.Context) {
			err := budget.acquire(ctx, 8)
			if err == nil {
				close(w.acquired)
				<-w.release
				budget.release(8)
			}
			w.done <- err
		}(waiters[i], ctx)
		// Establish queue order before starting the next goroutine. Starting
		// goroutines in index order alone does not guarantee lock acquisition
		// or FIFO admission in that same order.
		waitForSourceReadBudgetWaiters(t, budget, i+1)
	}
	t.Cleanup(func() {
		for i := range waiters {
			waiters[i].cancel()
			select {
			case <-waiters[i].release:
			default:
				close(waiters[i].release)
			}
		}
	})

	waitForSourceReadBudgetWaiters(t, budget, waiterCount)
	budget.mu.Lock()
	queuedBeforeCancel := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if len(queuedBeforeCancel) != waiterCount {
		t.Fatalf("queued waiters before cancellation burst = %d, want %d", len(queuedBeforeCancel), waiterCount)
	}

	for _, i := range []int{1, 3, 5} {
		waiters[i].cancel()
		select {
		case err := <-waiters[i].done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled waiter %d error = %v, want context.Canceled", i, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("canceled waiter %d did not return", i)
		}
	}

	budget.mu.Lock()
	remaining := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if len(remaining) != waiterCount/2 {
		t.Fatalf("queued waiters after cancellation burst = %d, want %d", len(remaining), waiterCount/2)
	}
	for j, i := range []int{0, 2, 4} {
		if remaining[j] != queuedBeforeCancel[i] {
			t.Fatalf("survivor %d changed FIFO position or identity: got %p, want %p", i, remaining[j], queuedBeforeCancel[i])
		}
	}

	budget.release(8)
	for _, i := range []int{0, 2, 4} {
		select {
		case <-waiters[i].acquired:
		case err := <-waiters[i].done:
			t.Fatalf("survivor %d failed: %v", i, err)
		case <-time.After(time.Second):
			t.Fatalf("survivor %d was not granted after capacity became available", i)
		}
		if i < 4 {
			select {
			case <-waiters[i+2].acquired:
				t.Fatalf("later survivor %d acquired before waiter %d released its reservation", i+2, i)
			default:
			}
		}
		close(waiters[i].release)
		select {
		case err := <-waiters[i].done:
			if err != nil {
				t.Fatalf("survivor %d completion: %v", i, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("survivor %d did not release its reservation", i)
		}
	}

	budget.mu.Lock()
	used := budget.used
	queued := len(budget.waiters)
	budget.mu.Unlock()
	if used != 0 {
		t.Fatalf("reserved bytes after cancellation burst = %d, want 0", used)
	}
	if queued != 0 {
		t.Fatalf("queued waiters after cancellation burst = %d, want 0", queued)
	}
}

func TestSourceReadBudgetCancelsFullQueueInFIFOOrderAndReleasesStorage(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}

	type waiter struct {
		cancel context.CancelFunc
		done   chan error
	}
	waiters := make([]waiter, maxSourceReadBudgetWaiters)
	for i := range waiters {
		ctx, cancel := context.WithCancel(context.Background())
		waiters[i] = waiter{cancel: cancel, done: make(chan error, 1)}
		go func(done chan error, ctx context.Context) {
			done <- budget.acquire(ctx, 1)
		}(waiters[i].done, ctx)
		// Serialize admission so the cancellation order below is known to
		// remove the current head on every iteration.
		waitForSourceReadBudgetWaiters(t, budget, i+1)
	}
	t.Cleanup(func() {
		for i := range waiters {
			waiters[i].cancel()
		}
	})

	budget.mu.Lock()
	initialQueue := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if len(initialQueue) != maxSourceReadBudgetWaiters {
		t.Fatalf("initial waiter count = %d, want %d", len(initialQueue), maxSourceReadBudgetWaiters)
	}

	for i := range waiters {
		waiters[i].cancel()
		select {
		case err := <-waiters[i].done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("waiter %d error = %v, want context.Canceled", i, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("head waiter %d did not leave the queue", i)
		}

		budget.mu.Lock()
		remaining := len(budget.waiters)
		used := budget.used
		var next *sourceReadBudgetWaiter
		if remaining != 0 {
			next = budget.waiters[0]
		}
		queueStorageReleased := budget.waiters == nil
		budget.mu.Unlock()

		wantRemaining := maxSourceReadBudgetWaiters - i - 1
		if remaining != wantRemaining {
			t.Fatalf("waiters after canceling head %d = %d, want %d", i, remaining, wantRemaining)
		}
		if wantRemaining > 0 && next != initialQueue[i+1] {
			t.Fatalf("head cancellation %d changed the next FIFO waiter", i)
		}
		if wantRemaining == 0 && !queueStorageReleased {
			t.Fatal("fully canceled queue retained its backing storage")
		}
		if used != 8 {
			t.Fatalf("reserved bytes after canceling waiter %d = %d, want 8", i, used)
		}
	}

	budget.release(8)
	budget.mu.Lock()
	used := budget.used
	queued := len(budget.waiters)
	queueNil := budget.waiters == nil
	budget.mu.Unlock()
	if used != 0 || queued != 0 || !queueNil {
		t.Fatalf("final budget state: used=%d waiters=%d queueNil=%t, want 0/0/true", used, queued, queueNil)
	}
}

// TestSourceReadBudgetArbitraryCancellationPreservesFullQueueOrder exercises
// head, middle, and tail removal in a deterministic permutation at the hard limit.
func TestSourceReadBudgetArbitraryCancellationPreservesFullQueueOrder(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}

	type waiter struct {
		cancel context.CancelFunc
		done   chan error
	}
	waiters := make([]waiter, maxSourceReadBudgetWaiters)
	for i := range waiters {
		ctx, cancel := context.WithCancel(context.Background())
		waiters[i] = waiter{cancel: cancel, done: make(chan error, 1)}
		go func(done chan error, ctx context.Context) {
			done <- budget.acquire(ctx, 1)
		}(waiters[i].done, ctx)
		waitForSourceReadBudgetWaiters(t, budget, i+1)
	}
	t.Cleanup(func() {
		for i := range waiters {
			waiters[i].cancel()
		}
	})

	budget.mu.Lock()
	initial := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if len(initial) != maxSourceReadBudgetWaiters {
		t.Fatalf("initial waiter count = %d, want %d", len(initial), maxSourceReadBudgetWaiters)
	}

	canceled := make([]bool, len(waiters))
	for step := 0; step < len(waiters); step++ {
		// 405 is coprime to 1,024, so this visits every queue position once
		// in a deterministic order that is not FIFO or reverse FIFO.
		index := (step * 405) % len(waiters)
		waiters[index].cancel()
		select {
		case err := <-waiters[index].done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("waiter %d error = %v, want context.Canceled", index, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("waiter %d did not return after cancellation", index)
		}
		canceled[index] = true

		budget.mu.Lock()
		remaining := len(budget.waiters)
		used := budget.used
		queueNil := budget.waiters == nil
		matches := remaining == len(waiters)-step-1
		if matches {
			position := 0
			for original, queued := range initial {
				if canceled[original] {
					continue
				}
				if budget.waiters[position] != queued {
					matches = false
					break
				}
				position++
			}
		}
		budget.mu.Unlock()

		if !matches {
			t.Fatalf("FIFO survivor order or queue length changed after cancellation step %d (waiter %d)", step, index)
		}
		if used != 8 {
			t.Fatalf("reserved bytes after cancellation step %d = %d, want 8", step, used)
		}
		if step == len(waiters)-1 && !queueNil {
			t.Fatal("fully canceled queue retained its backing storage")
		}
	}

	budget.release(8)
	budget.mu.Lock()
	used := budget.used
	queued := len(budget.waiters)
	queueNil := budget.waiters == nil
	budget.mu.Unlock()
	if used != 0 || queued != 0 || !queueNil {
		t.Fatalf("final budget state: used=%d waiters=%d queueNil=%t, want 0/0/true", used, queued, queueNil)
	}
}

func TestSourceReadBudgetArbitraryCancellationThenGrantsPreserveFIFO(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}

	type waiter struct {
		cancel context.CancelFunc
		done   chan error
	}
	waiters := make([]waiter, maxSourceReadBudgetWaiters)
	for i := range waiters {
		ctx, cancel := context.WithCancel(context.Background())
		waiters[i] = waiter{cancel: cancel, done: make(chan error, 1)}
		go func(done chan error, ctx context.Context) {
			done <- budget.acquire(ctx, 1)
		}(waiters[i].done, ctx)
		waitForSourceReadBudgetWaiters(t, budget, i+1)
	}
	t.Cleanup(func() {
		for i := range waiters {
			waiters[i].cancel()
		}
	})

	budget.mu.Lock()
	initial := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if len(initial) != maxSourceReadBudgetWaiters {
		t.Fatalf("initial waiter count = %d, want %d", len(initial), maxSourceReadBudgetWaiters)
	}

	canceled := make([]bool, len(waiters))
	for step := 0; step < len(waiters)/2; step++ {
		// Use the same full-cycle permutation as the cancellation stress test,
		// but retain half the waiters to exercise subsequent FIFO grants.
		index := (step * 405) % len(waiters)
		waiters[index].cancel()
		select {
		case err := <-waiters[index].done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("waiter %d error = %v, want context.Canceled", index, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("waiter %d did not return after cancellation", index)
		}
		canceled[index] = true
	}

	survivors := make([]*sourceReadBudgetWaiter, 0, len(waiters)/2)
	for i, queued := range initial {
		if !canceled[i] {
			survivors = append(survivors, queued)
		}
	}
	if len(survivors) != len(waiters)/2 {
		t.Fatalf("surviving waiter count = %d, want %d", len(survivors), len(waiters)/2)
	}

	budget.mu.Lock()
	queueMatches := len(budget.waiters) == len(survivors)
	if queueMatches {
		for i, queued := range survivors {
			if budget.waiters[i] != queued {
				queueMatches = false
				break
			}
		}
	}
	used := budget.used
	budget.mu.Unlock()
	if !queueMatches {
		t.Fatal("arbitrary cancellations changed surviving FIFO waiter order")
	}
	if used != 8 {
		t.Fatalf("reserved bytes before survivor grants = %d, want 8", used)
	}

	// Open exactly one byte at a time. Each released grant is immediately
	// returned before the next release, so only the FIFO head can be admitted.
	for i, expected := range survivors {
		budget.release(1)
		// Locate the original waiter by its queue identity rather than relying
		// on the original admission index after the arbitrary cancellations.
		var done <-chan error
		for original, queued := range initial {
			if queued == expected {
				done = waiters[original].done
				break
			}
		}
		if done == nil {
			t.Fatalf("surviving waiter %d has no completion channel", i)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("FIFO survivor %d acquire: %v", i, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("FIFO survivor %d was not granted", i)
		}

		budget.mu.Lock()
		remaining := len(budget.waiters)
		used = budget.used
		headMatches := remaining == len(survivors)-i-1
		if headMatches && remaining > 0 {
			headMatches = budget.waiters[0] == survivors[i+1]
		}
		queueNil := budget.waiters == nil
		budget.mu.Unlock()
		if !headMatches {
			t.Fatalf("queue head or length changed after granting survivor %d", i)
		}
		if used != 8 {
			t.Fatalf("reserved bytes after granting survivor %d = %d, want 8", i, used)
		}
		if remaining == 0 && !queueNil {
			t.Fatal("drained waiter queue retained its backing storage")
		}
	}

	budget.release(1)
	budget.release(7)
	budget.mu.Lock()
	used = budget.used
	queued := len(budget.waiters)
	queueNil := budget.waiters == nil
	budget.mu.Unlock()
	if used != 0 || queued != 0 || !queueNil {
		t.Fatalf("final budget state: used=%d waiters=%d queueNil=%t, want 0/0/true", used, queued, queueNil)
	}
}

// BenchmarkSourceReadBudgetCancelQueuePosition measures FIFO waiter removal
// costs when cancellation repeatedly targets the head, middle, or tail.
func BenchmarkSourceReadBudgetCancelQueuePosition(b *testing.B) {
	for _, waiterCount := range []int{16, 256, maxSourceReadBudgetWaiters} {
		for _, position := range []string{"head", "middle", "tail"} {
			b.Run(fmt.Sprintf("waiters-%d/%s", waiterCount, position), func(b *testing.B) {
				b.ReportAllocs()
				b.ReportMetric(float64(waiterCount), "waiters/op")
				b.StopTimer()
				for iteration := 0; iteration < b.N; iteration++ {
					budget := newSourceReadBudget(1)
					if err := budget.acquire(context.Background(), 1); err != nil {
						b.Fatal(err)
					}

					type queuedWaiter struct {
						cancel context.CancelFunc
						done   chan error
					}
					waiters := make([]queuedWaiter, waiterCount)
					deadline := time.Now().Add(10 * time.Second)
					for i := range waiters {
						ctx, cancel := context.WithCancel(context.Background())
						waiters[i] = queuedWaiter{cancel: cancel, done: make(chan error, 1)}
						go func(done chan error, ctx context.Context) {
							done <- budget.acquire(ctx, 1)
						}(waiters[i].done, ctx)
						// Admit one waiter at a time so the benchmark's position labels
						// match the actual FIFO order rather than goroutine scheduling.
						for {
							budget.mu.Lock()
							queued := len(budget.waiters)
							budget.mu.Unlock()
							if queued == i+1 {
								break
							}
							if time.Now().After(deadline) {
								b.Fatalf("queued waiters = %d, want %d", queued, i+1)
							}
							time.Sleep(time.Millisecond)
						}
					}

					// Precompute the cancellation order outside the timed region.
					active := make([]int, waiterCount)
					for i := range active {
						active[i] = i
					}
					cancelOrder := make([]int, 0, waiterCount)
					for len(active) > 0 {
						index := 0
						switch position {
						case "middle":
							index = len(active) / 2
						case "tail":
							index = len(active) - 1
						}
						cancelOrder = append(cancelOrder, active[index])
						copy(active[index:], active[index+1:])
						active = active[:len(active)-1]
					}

					b.StartTimer()
					for _, waiterIndex := range cancelOrder {
						waiters[waiterIndex].cancel()
						if err := <-waiters[waiterIndex].done; !errors.Is(err, context.Canceled) {
							b.Fatalf("canceled waiter %d error = %v, want context.Canceled", waiterIndex, err)
						}
					}
					b.StopTimer()
					budget.release(1)
				}
			})
		}
	}
}

func TestSourceReadBudgetWaitsAndHonorsCancellation(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- budget.acquire(ctx, 1) }()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting acquire error = %v, want context.Canceled", err)
	}
	budget.release(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatalf("budget was not released: %v", err)
	}
	budget.release(8)
}

func TestObjectResolverCanceledWhileWaitingForReadBudgetReleasesSlot(t *testing.T) {
	data := []byte("0123456789abcdef0123456789abcdef")
	reader := &blockingReaderAt{started: make(chan struct{}, 1), release: make(chan struct{}), data: data}
	var (
		mu           sync.Mutex
		reserveCalls int
		releaseCalls int
	)
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{}, ResolverOptions{
		InitialReadBytes:       32,
		MaxObjectBytes:         32,
		MaxConcurrentReadBytes: 32,
		MaxConcurrentReads:     2,
		ReserveReadBytes: func(int64) (func(), error) {
			mu.Lock()
			reserveCalls++
			mu.Unlock()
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

	type readResult struct {
		release func()
		err     error
	}
	firstDone := make(chan readResult, 1)
	go func() {
		_, _, readErr, release := resolver.readAtWindowContext(context.Background(), 32, 0, true)
		firstDone <- readResult{release: release, err: readErr}
	}()
	select {
	case <-reader.started:
	case <-time.After(2 * time.Second):
		t.Fatal("first source read did not reach ReaderAt")
	}

	ctx, cancel := context.WithCancel(context.Background())
	secondDone := make(chan readResult, 1)
	go func() {
		_, _, readErr, release := resolver.readAtWindowContext(ctx, 32, 0, true)
		secondDone <- readResult{release: release, err: readErr}
	}()
	deadline := time.After(2 * time.Second)
	for len(resolver.readSlots) != 2 {
		select {
		case <-deadline:
			t.Fatal("second read did not acquire a slot before waiting for aggregate byte budget")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	cancel()
	select {
	case got := <-secondDone:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("second read while waiting for budget = %v, want context.Canceled", got.err)
		}
		if got.release == nil {
			t.Fatal("second read returned nil release closure")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second read did not stop after cancellation while waiting for budget")
	}
	if got := len(resolver.readSlots); got != 1 {
		t.Fatalf("read slots after canceled waiter = %d, want 1 for the active first read", got)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 32 {
		t.Fatalf("read budget after canceled waiter = %d, want 32 for the active first read", used)
	}

	close(reader.release)
	first := <-firstDone
	if first.err != nil {
		t.Fatalf("first source read: %v", first.err)
	}
	first.release()
	resolver.readBudget.mu.Lock()
	used = resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("read reservations after releasing first read = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
	mu.Lock()
	gotReserveCalls := reserveCalls
	gotReleaseCalls := releaseCalls
	mu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 1 {
		t.Fatalf("external reservations with canceled budget waiter = %d/%d, want 1/1", gotReserveCalls, gotReleaseCalls)
	}
}

func TestSourceReadBudgetRejectsSingleWindowOverBudget(t *testing.T) {
	budget := newSourceReadBudget(4)
	err := budget.acquire(context.Background(), 5)
	if err == nil || !strings.Contains(err.Error(), "exceeds aggregate byte budget") {
		t.Fatalf("acquire error = %v, want over-budget error", err)
	}
}

func TestObjectResolverReleasesReadBudgetAfterParsing(t *testing.T) {
	data := []byte("7 0 obj << /Length 4 >> stream\nDATA\nendstream endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0, Generation: 0},
	}}, ResolverOptions{InitialReadBytes: int64(len(data)), MaxObjectBytes: int64(len(data)), MaxConcurrentReadBytes: int64(len(data))})
	if err != nil {
		t.Fatal(err)
	}
	object, err := resolver.Resolve(Reference{ObjectNumber: 7})
	if err != nil {
		t.Fatal(err)
	}
	data[bytes.Index(data, []byte("DATA"))] = 'X'
	stream, ok := object.Value.(Stream)
	if !ok || string(stream.Data) != "DATA" {
		t.Fatalf("stream payload = %q, want owned DATA copy", stream.Data)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("read budget retained %d bytes after parse", used)
	}
}

func TestObjectResolverIndirectLengthDoesNotDeadlockReadBudget(t *testing.T) {
	data := []byte("7 0 obj << /Length 8 0 R >> stream\nDATA\nendstream endobj\n8 0 obj 4 endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0, Generation: 0},
		8: {Kind: XRefInUse, Offset: uint64(bytes.Index(data, []byte("8 0 obj"))), Generation: 0},
	}}, ResolverOptions{InitialReadBytes: int64(len(data)), MaxObjectBytes: int64(len(data)), MaxConcurrentReadBytes: int64(len(data))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err = resolver.ResolveContext(ctx, Reference{ObjectNumber: 7})
	if err == nil || !strings.Contains(err.Error(), "cannot fit remaining aggregate byte budget") {
		t.Fatalf("resolve error = %v, want explicit nested-read budget error", err)
	}
}

func TestSourceReadSlotLeaseHeldUntilRelease(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("data")), 4, XRefTable{}, ResolverOptions{
		InitialReadBytes:       4,
		MaxConcurrentReads:     1,
		MaxConcurrentReadBytes: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	data, n, readErr, release := resolver.readAtWindowContext(context.Background(), 4, 0, true)
	if readErr != nil || n != 4 || string(data) != "data" {
		t.Fatalf("read = %q, %d, %v", data, n, readErr)
	}
	_, _, nestedErr, nestedRelease := resolver.readAtWindowContext(context.Background(), 1, 0, false)
	nestedRelease()
	if nestedErr == nil || !strings.Contains(nestedErr.Error(), "concurrent read slot") {
		t.Fatalf("nested read error = %v, want slot exhaustion", nestedErr)
	}
	release()
	_, _, nextErr, nextRelease := resolver.readAtWindowContext(context.Background(), 4, 0, true)
	if nextErr != nil {
		t.Fatalf("read slot was not released: %v", nextErr)
	}
	nextRelease()
}

func TestSourceReadLeaseReleaseIsIdempotent(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("data")), 4, XRefTable{}, ResolverOptions{
		InitialReadBytes:       4,
		MaxConcurrentReads:     1,
		MaxConcurrentReadBytes: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, release := resolver.readAtWindowContext(context.Background(), 4, 0, true)
	release()
	release()
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("budget after repeated release = %d", used)
	}
	if len(resolver.readSlots) != 0 {
		t.Fatalf("read slots after repeated release = %d", len(resolver.readSlots))
	}
}

func TestNewObjectResolverRejectsDecodedObjectStreamBudgetBelowPerStreamLimit(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	_, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8 << 20,
		MaxConcurrentDecodedObjectStreamBytes: 4 << 20,
	})
	if err == nil || !strings.Contains(err.Error(), "per-object-stream decoded byte limit") {
		t.Fatalf("constructor error = %v, want incompatible decoded budget error", err)
	}
}

func TestDecodedObjectStreamBudgetWaitsAndHonorsCancellation(t *testing.T) {
	budget := newSourceReadBudgetWithLabel(8, "decoded object-stream allocation")
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- budget.acquire(ctx, 1) }()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting decode reservation error = %v, want context.Canceled", err)
	}
	budget.release(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatalf("decode reservation was not released: %v", err)
	}
	budget.release(8)
}

func TestDecodedObjectStreamBudgetRejectsConcurrentOvercommit(t *testing.T) {
	budget := newSourceReadBudgetWithLabel(8, "decoded object-stream allocation")
	if err := budget.acquire(context.Background(), 6); err != nil {
		t.Fatal(err)
	}
	err := budget.tryAcquire(context.Background(), 3)
	if err == nil || !strings.Contains(err.Error(), "decoded object-stream allocation") {
		t.Fatalf("second reservation error = %v, want aggregate decode budget error", err)
	}
	budget.release(6)
}

func TestParseObjectStreamDecodedUsesSharedPayload(t *testing.T) {
	decoded := []byte("7 0 8 4 null true")
	stream := Stream{Dictionary: Dictionary{
		"Type": Name("ObjStm"), "N": Number(2), "First": Number(8),
	}}
	first, err := parseObjectStreamDecoded(stream, decoded, 7, 0, ObjectStreamOptions{MaxDecodedBytes: 64})
	if err != nil {
		t.Fatal(err)
	}
	second, err := parseObjectStreamDecoded(stream, decoded, 8, 1, ObjectStreamOptions{MaxDecodedBytes: 64})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := first.(Null); !ok {
		t.Fatalf("first member = %#v", first)
	}
	if second != Boolean(true) {
		t.Fatalf("decoded members = %#v, %#v", first, second)
	}
}

func TestDecodedObjectStreamConcurrentUsersShareReservation(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	key := Reference{ObjectNumber: 9}
	stream := Stream{Data: []byte("plain")}
	first, _, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatal(err)
	}
	second, _, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != len(second) || &first[0] != &second[0] {
		t.Fatal("concurrent users did not share decoded payload")
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 8 {
		t.Fatalf("reserved bytes = %d, want one reservation of 8", used)
	}
	// Concurrent defensive releases of one lease must consume exactly one
	// shared reference, even while another consumer still owns its lease.
	var releaseWait sync.WaitGroup
	for i := 0; i < 32; i++ {
		releaseWait.Add(1)
		go func() {
			defer releaseWait.Done()
			releaseFirst()
		}()
	}
	releaseWait.Wait()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used = resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 8 {
		t.Fatalf("reservation released while second user active: %d", used)
	}
	resolver.mu.Lock()
	sharedCall := resolver.decodedObjectStreams[key]
	resolver.mu.Unlock()
	if sharedCall == nil {
		t.Fatal("shared decoded-object-stream call disappeared before the final lease")
	}
	if sharedCall.data == nil {
		t.Fatal("decoded payload was cleared while a consumer still held a lease")
	}
	releaseSecond()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used = resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("reservation after last user = %d, want 0", used)
	}
	resolver.mu.Lock()
	payloadReleased := sharedCall.data == nil
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if !payloadReleased {
		t.Fatal("decoded payload remains referenced after the final lease is released")
	}
	if remainingCalls != 0 {
		t.Fatalf("decoded calls after final lease = %d, want 0", remainingCalls)
	}
}

func TestObjectResolverClosePreservesActiveDecodedObjectStreamLeases(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	key := Reference{ObjectNumber: 17}
	stream := Stream{Data: []byte("payload")}
	_, _, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatal(err)
	}
	_, _, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatal(err)
	}

	if err := resolver.Close(); err != nil {
		t.Fatalf("Close with active decoded stream consumers: %v", err)
	}
	assertBudget := func(want int64) {
		t.Helper()
		resolver.decodedObjectStreamBudget.mu.Lock()
		got := resolver.decodedObjectStreamBudget.used
		resolver.decodedObjectStreamBudget.mu.Unlock()
		if got != want {
			t.Fatalf("decoded budget = %d, want %d", got, want)
		}
	}
	assertBudget(8)

	releaseFirst()
	assertBudget(8)
	releaseSecond()
	assertBudget(0)

	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remainingCalls != 0 {
		t.Fatalf("decoded in-flight calls after final release = %d, want 0", remainingCalls)
	}
}

func TestDecodedObjectStreamReleaseCallbackCanReenterSameKey(t *testing.T) {
	var resolver *ObjectResolver
	var reserveMu sync.Mutex
	reserveCalls := 0
	key := Reference{ObjectNumber: 19}
	stream := Stream{Data: []byte("payload")}
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
		ReserveDecodedBytes: func(int64) (func(), error) {
			reserveMu.Lock()
			reserveCalls++
			call := reserveCalls
			reserveMu.Unlock()
			if call != 1 {
				return func() {}, nil
			}
			return func() {
				// A parent release callback is allowed to re-enter the
				// resolver. The previous lease must have returned its local
				// budget before this same-key decode tries to reserve it.
				_, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
				if acquireErr != nil {
					panic(acquireErr)
				}
				release()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, _, release, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	go func() {
		release()
		close(released)
	}()
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("same-key decode deadlocked in re-entrant release callback")
	}

	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded budget after re-entrant callback = %d, want 0", used)
	}
	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("decoded calls after re-entrant callback = %d, want 0", remaining)
	}
}

func TestNewObjectResolverDefaultsAggregateDecodedBudgetToPerStreamLimit(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes: 512 << 20,
	})
	if err != nil {
		t.Fatalf("constructor rejected default aggregate budget: %v", err)
	}
	if got := resolver.decodedObjectStreamBudget.limit; got != 512<<20 {
		t.Fatalf("aggregate decoded budget = %d, want 512 MiB", got)
	}
}

func TestNewObjectResolverDefaultsObjectStreamHeaderBudgetIndependently(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           512 << 20,
		MaxConcurrentDecodedObjectStreamBytes: 512 << 20,
	})
	if err != nil {
		t.Fatalf("constructor rejected independent default header budget: %v", err)
	}
	if got := resolver.objectStreamHeaderBudget.limit; got != defaultConcurrentSourceReadBytes {
		t.Fatalf("default object-stream header budget = %d, want %d", got, defaultConcurrentSourceReadBytes)
	}
}

func TestNewObjectResolverRejectsExcessiveObjectStreamHeaderBudget(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	_, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
		MaxConcurrentObjectStreamHeaderBytes: maxConcurrentSourceReadBytes + 1,
	})
	if err == nil || !strings.Contains(err.Error(), "maximum concurrent object-stream header bytes") || !strings.Contains(err.Error(), "exceeds hard limit") {
		t.Fatalf("constructor error = %v, want excessive object-stream header budget error", err)
	}
}

func TestNewObjectResolverStillRejectsExplicitSmallAggregateDecodedBudget(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	_, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           512 << 20,
		MaxConcurrentDecodedObjectStreamBytes: 64 << 20,
	})
	if err == nil || !strings.Contains(err.Error(), "per-object-stream decoded byte limit") {
		t.Fatalf("constructor error = %v, want explicit incompatible aggregate budget error", err)
	}
}

func TestObjectResolverObjectStreamOptionsNormalizeZeroValues(t *testing.T) {
	resolver := &ObjectResolver{}
	got := resolver.objectStreamOptions()
	if got.MaxObjects != 100000 {
		t.Fatalf("object-stream object budget = %d, want 100000", got.MaxObjects)
	}
	if got.MaxDecodedBytes != 64<<20 {
		t.Fatalf("object-stream decoded-byte budget = %d, want 64 MiB", got.MaxDecodedBytes)
	}
}

func TestDecodedObjectStreamCanceledProducerDoesNotPoisonWaiter(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := resolver.decodedObjectStreamBudget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}
	key := Reference{ObjectNumber: 13}
	stream := Stream{Data: []byte("payload")}
	producerCtx, cancelProducer := context.WithCancel(context.Background())
	type result struct {
		data    []byte
		release func()
		err     error
	}
	producer := make(chan result, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(producerCtx, key, stream)
		producer <- result{data: data, release: release, err: acquireErr}
	}()
	deadline := time.Now().Add(time.Second)
	var original *decodedObjectStreamCall
	for {
		resolver.mu.Lock()
		original = resolver.decodedObjectStreams[key]
		resolver.mu.Unlock()
		if original != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("producer did not publish in-flight call")
		}
		time.Sleep(time.Millisecond)
	}
	waiter := make(chan result, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		waiter <- result{data: data, release: release, err: acquireErr}
	}()
	deadline = time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		refs := original.refs
		resolver.mu.Unlock()
		if refs == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("waiter did not join canceled producer")
		}
		time.Sleep(time.Millisecond)
	}
	cancelProducer()
	deadline = time.Now().Add(time.Second)
	var retryCall *decodedObjectStreamCall
	for {
		resolver.mu.Lock()
		retryCall = resolver.decodedObjectStreams[key]
		resolver.mu.Unlock()
		if retryCall != nil && retryCall != original {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("waiter did not retry after producer cancellation")
		}
		time.Sleep(time.Millisecond)
	}
	resolver.decodedObjectStreamBudget.release(8)
	producerResult := <-producer
	if !errors.Is(producerResult.err, context.Canceled) {
		t.Fatalf("producer error = %v, want context.Canceled", producerResult.err)
	}
	waiterResult := <-waiter
	if waiterResult.err != nil {
		t.Fatalf("uncanceled waiter inherited producer cancellation: %v", waiterResult.err)
	}
	if string(waiterResult.data) != "payload" {
		t.Fatalf("waiter payload = %q, want payload", waiterResult.data)
	}
	waiterResult.release()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded budget after retry = %d, want 0", used)
	}
}

func TestDecodedObjectStreamCanceledWaiterDoesNotReleaseProducerReservation(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Occupy the full aggregate budget so the first caller remains the
	// in-flight producer while the second caller joins and is canceled.
	if err := resolver.decodedObjectStreamBudget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}
	key := Reference{ObjectNumber: 12}
	stream := Stream{Data: []byte("payload")}
	type result struct {
		data    []byte
		release func()
		err     error
	}
	producer := make(chan result, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		producer <- result{data: data, release: release, err: acquireErr}
	}()
	deadline := time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		present := resolver.decodedObjectStreams[key] != nil
		resolver.mu.Unlock()
		if present {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("producer did not publish in-flight call")
		}
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithCancel(context.Background())
	waiter := make(chan error, 1)
	go func() {
		_, _, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
		if release != nil {
			release()
		}
		waiter <- acquireErr
	}()
	// Wait until the waiter has retained its reference before canceling it.
	deadline = time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[key]
		refs := 0
		if call != nil {
			refs = call.refs
		}
		resolver.mu.Unlock()
		if refs == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("waiter did not join producer call")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-waiter; !errors.Is(err, context.Canceled) {
		t.Fatalf("waiter error = %v, want context.Canceled", err)
	}
	resolver.decodedObjectStreamBudget.release(8)
	got := <-producer
	if got.err != nil {
		t.Fatalf("producer acquire: %v", got.err)
	}
	if string(got.data) != "payload" {
		t.Fatalf("decoded payload = %q", got.data)
	}
	got.release()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("aggregate budget after final release = %d, want 0", used)
	}
}

func TestEstimateObjectSizeAccountsForBackingCapacity(t *testing.T) {
	name := make(Name, 3, 128)
	if got, want := estimateObjectSize(name), int64(24+cap(name)); got != want {
		t.Fatalf("name estimate = %d, want %d", got, want)
	}

	str := make(String, 2, 256)
	if got, want := estimateObjectSize(str), int64(24+cap(str)); got != want {
		t.Fatalf("string estimate = %d, want %d", got, want)
	}

	array := make(Array, 1, 16)
	array[0] = Null{}
	got := estimateObjectSize(array)
	want := int64(24 + cap(array)*16 + cap(array)*16)
	if got != want {
		t.Fatalf("array estimate = %d, want %d", got, want)
	}
}

func TestEstimateStreamSizeAccountsForBackingCapacity(t *testing.T) {
	data := make([]byte, 4, 4096)
	stream := Stream{Data: data}
	got := estimateIndirectObjectSize(IndirectObject{Value: stream})
	want := int64(64+cap(data)) + int64(unsafe.Sizeof(Token{}))
	if got != want {
		t.Fatalf("stream estimate = %d, want %d", got, want)
	}
}

func TestEstimateIndirectObjectSizeIncludesValueToken(t *testing.T) {
	base := estimateIndirectObjectSize(IndirectObject{})
	raw := make([]byte, 1, 256)
	decoded := make([]byte, 1, 128)
	object := IndirectObject{ValueToken: Token{Raw: raw, Bytes: decoded}}
	got := estimateIndirectObjectSize(object)
	minimum := int64(cap(raw) + cap(decoded))
	if got < base+minimum {
		t.Fatalf("indirect object estimate = %d, want at least base %d + token backing %d", got, base, minimum)
	}
}

func TestCloneTokenDetachesSourceBuffers(t *testing.T) {
	raw := []byte("42")
	decoded := []byte("value")
	cloned := cloneToken(Token{Raw: raw, Bytes: decoded})
	cloned.Raw[0] = '9'
	cloned.Bytes[0] = 'V'
	if string(raw) != "42" || string(decoded) != "value" {
		t.Fatalf("cloned token still aliases source buffers: raw=%q bytes=%q", raw, decoded)
	}
}

func TestEstimateStreamSizeIncludesTokenMetadata(t *testing.T) {
	base := estimateIndirectObjectSize(IndirectObject{Value: Stream{}})
	raw := make([]byte, 2, 128)
	decoded := make([]byte, 1, 64)
	arrayRaw := make([]byte, 3, 96)
	arrayTokens := make([]Token, 1, 4)
	arrayTokens[0] = Token{Raw: arrayRaw}
	stream := Stream{
		IntegerTokens: map[string]Token{
			"Length": {Raw: raw, Bytes: decoded},
		},
		ArrayIntegerTokens: map[string][]Token{
			"W": arrayTokens,
		},
		NestedIntegerTokens: map[string]Token{
			"DecodeParms.Predictor": {Raw: make([]byte, 1, 48)},
		},
	}

	got := estimateIndirectObjectSize(IndirectObject{Value: stream})
	minimum := int64(cap(raw) + cap(decoded) + cap(arrayRaw) + cap(arrayTokens)*int(unsafe.Sizeof(Token{})) + 48)
	if got < base+minimum {
		t.Fatalf("stream estimate = %d, want at least base %d + metadata %d", got, base, minimum)
	}
}

func TestCloneStreamTokenMetadataDetachesSourceBuffers(t *testing.T) {
	raw := []byte("123")
	decoded := []byte("abc")
	arrayRaw := []byte("456")
	stream := Stream{
		IntegerTokens: map[string]Token{
			"Length": {Raw: raw, Bytes: decoded},
		},
		ArrayIntegerTokens: map[string][]Token{
			"W": {{Raw: arrayRaw}},
		},
		NestedIntegerTokens: map[string]Token{
			"DecodeParms.Predictor": {Raw: raw},
		},
	}

	cloned := cloneStreamTokenMetadata(stream)
	cloned.IntegerTokens["Length"].Raw[0] = '9'
	cloned.IntegerTokens["Length"].Bytes[0] = 'z'
	cloned.ArrayIntegerTokens["W"][0].Raw[0] = '8'
	cloned.NestedIntegerTokens["DecodeParms.Predictor"].Raw[0] = '7'
	if string(raw) != "123" || string(decoded) != "abc" || string(arrayRaw) != "456" {
		t.Fatalf("cloned stream metadata still aliases source buffers: raw=%q decoded=%q array=%q", raw, decoded, arrayRaw)
	}
}

func TestObjectResolverDoesNotRetainOversizedBackingArray(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
		MaxCachedBytes: 128,
	})
	if err != nil {
		t.Fatal(err)
	}
	value := make(Name, 1, 1024)
	resolver.mu.Lock()
	releases := resolver.cacheObjectLocked(Reference{ObjectNumber: 99}, IndirectObject{Value: value}, nil, nil)
	resolver.mu.Unlock()
	for _, release := range releases {
		release()
	}
	if got := resolver.CachedObjects(); got != 0 {
		t.Fatalf("cached objects = %d, want oversized backing array to be rejected", got)
	}
	if got := resolver.CachedBytes(); got != 0 {
		t.Fatalf("cached bytes = %d, want 0", got)
	}
}

func TestEstimateArraySizeIncludesReferencesBeyondLength(t *testing.T) {
	backing := make(Array, 4)
	backing[0] = Null{}
	retained := make(Name, 3, 2048)
	backing[2] = retained
	array := backing[:2]

	got := estimateObjectSize(array)
	want := int64(24 + cap(array)*16 + 3*16 + 24 + cap(retained))
	if got != want {
		t.Fatalf("array estimate = %d, want %d", got, want)
	}
}

type dataAndErrorReaderAt struct {
	data []byte
	err  error
}

func (r dataAndErrorReaderAt) ReadAt(p []byte, off int64) (int, error) {
	n, _ := bytes.NewReader(r.data).ReadAt(p, off)
	if n == 0 {
		return 0, r.err
	}
	return n, r.err
}

func TestObjectResolverAcceptsCompleteObjectWithShortReadWithoutError(t *testing.T) {
	data := []byte("7 0 obj (complete) endobj")
	resolver, err := NewObjectResolver(shortReadWithoutErrorReaderAt{data: data}, int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{7: {Kind: XRefInUse, Offset: 0}},
	}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	got, err := resolver.Resolve(Reference{ObjectNumber: 7})
	if err != nil {
		t.Fatalf("complete object should be accepted despite short nil-error read: %v", err)
	}
	if value, ok := got.Value.(String); !ok || string(value) != "complete" {
		t.Fatalf("resolved value = %#v, want string complete", got.Value)
	}
}

func TestObjectResolverAcceptsCompleteObjectWithReaderAtError(t *testing.T) {
	readErr := errors.New("unused ReaderAt tail unavailable")
	data := []byte("7 0 obj (complete) endobj")
	resolver, err := NewObjectResolver(dataAndErrorReaderAt{data: data, err: readErr}, int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{7: {Kind: XRefInUse, Offset: 0}},
	}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	got, err := resolver.Resolve(Reference{ObjectNumber: 7})
	if err != nil {
		t.Fatalf("complete object should be accepted despite unused-window error: %v", err)
	}
	if value, ok := got.Value.(String); !ok || string(value) != "complete" {
		t.Fatalf("resolved value = %#v, want string complete", got.Value)
	}
}

func TestObjectResolverAcceptsIndirectStreamLengthWithReaderAtError(t *testing.T) {
	readErr := errors.New("unused ReaderAt tail unavailable")
	data := []byte("1 0 obj\n<< /Length 2 0 R >>\nstream\nhello\nendstream\nendobj\n2 0 obj 5 endobj")
	offset2 := bytes.Index(data, []byte("2 0 obj"))
	resolver, err := NewObjectResolver(dataAndErrorReaderAt{data: data, err: readErr}, int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{
			1: {Kind: XRefInUse, Offset: 0},
			2: {Kind: XRefInUse, Offset: uint64(offset2)},
		},
	}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	got, err := resolver.Resolve(Reference{ObjectNumber: 1})
	if err != nil {
		t.Fatalf("stream with complete indirect length should resolve: %v", err)
	}
	stream, ok := got.Value.(Stream)
	if !ok {
		t.Fatalf("resolved value = %T, want Stream", got.Value)
	}
	if string(stream.Data) != "hello" {
		t.Fatalf("stream payload = %q, want hello", stream.Data)
	}
}

func TestObjectResolverReleasesParentReadBudgetLease(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	active := int64(0)
	calls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		InitialReadBytes: 32,
		MaxObjectBytes:   128,
		ReserveReadBytes: func(n int64) (func(), error) {
			calls++
			active += n
			var once sync.Once
			return func() { once.Do(func() { active -= n }) }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 7}); err != nil {
		t.Fatal(err)
	}
	if calls == 0 {
		t.Fatal("parent read budget callback was not called")
	}
	if active != 0 {
		t.Fatalf("parent read budget still reserved %d bytes after resolve", active)
	}
}

// TestObjectResolverExternalReadReservationErrorReleasesReturnedLease verifies
// that a parent callback's lease is returned even when the callback also
// reports an admission error.
func TestObjectResolverExternalReadReservationErrorReleasesReturnedLease(t *testing.T) {
	reservationErr := errors.New("external read reservation rejected")
	var reserveCalls, releaseCalls, readCalls int
	resolver, err := NewObjectResolver(callbackReaderAt(func([]byte, int64) (int, error) {
		readCalls++
		return 0, nil
	}), 16, XRefTable{}, ResolverOptions{
		InitialReadBytes:       8,
		MaxObjectBytes:         8,
		MaxConcurrentReadBytes: 8,
		ReserveReadBytes: func(int64) (func(), error) {
			reserveCalls++
			return func() { releaseCalls++ }, reservationErr
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	data, n, readErr, release := resolver.readAtWindowContext(context.Background(), 8, 0, true)
	release()
	if !errors.Is(readErr, reservationErr) {
		t.Fatalf("read error = %v, want external reservation error %v", readErr, reservationErr)
	}
	if data != nil || n != 0 {
		t.Fatalf("read result = (%v, %d), want (nil, 0)", data, n)
	}
	if reserveCalls != 1 || releaseCalls != 1 || readCalls != 0 {
		t.Fatalf("callback counts = reserve %d, release %d, ReaderAt %d; want 1/1/0", reserveCalls, releaseCalls, readCalls)
	}

	resolver.readBudget.mu.Lock()
	used, waiters := resolver.readBudget.used, len(resolver.readBudget.waiters)
	queueNil := resolver.readBudget.waiters == nil
	resolver.readBudget.mu.Unlock()
	if used != 0 || waiters != 0 || !queueNil || len(resolver.readSlots) != 0 {
		t.Fatalf("resources after external reservation error = (%d bytes, %d waiters, queue nil %t, %d slots), want (0, 0, true, 0)", used, waiters, queueNil, len(resolver.readSlots))
	}
}

func TestObjectResolverCanceledDuringExternalReadReservationReleasesLease(t *testing.T) {
	data := []byte("7 0 obj 42 endobj")
	reservationEntered := make(chan struct{})
	finishReservation := make(chan struct{})
	var (
		mu           sync.Mutex
		reserveCalls int
		releaseCalls int
	)
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		InitialReadBytes:       32,
		MaxObjectBytes:         64,
		MaxConcurrentReadBytes: 64,
		ReserveReadBytes: func(int64) (func(), error) {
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
		object, resolveErr := resolver.ResolveContext(ctx, Reference{ObjectNumber: 7})
		result <- resolveResult{object: object, err: resolveErr}
	}()
	select {
	case <-reservationEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("resolve did not reach the external source-read reservation callback")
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
		t.Fatal("resolve did not finish after external source-read reservation returned")
	}

	resolver.readBudget.mu.Lock()
	remainingBytes := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if remainingBytes != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("local read reservations after cancellation = (%d bytes, %d slots), want (0, 0)", remainingBytes, len(resolver.readSlots))
	}
	mu.Lock()
	gotReserveCalls := reserveCalls
	gotReleaseCalls := releaseCalls
	mu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 1 {
		t.Fatalf("external read reservation calls/releases after cancellation = %d/%d, want 1/1", gotReserveCalls, gotReleaseCalls)
	}

	if _, err := resolver.Resolve(Reference{ObjectNumber: 7}); err != nil {
		t.Fatalf("resolve after canceled source-read reservation = %v, want successful retry", err)
	}
	resolver.readBudget.mu.Lock()
	remainingBytes = resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if remainingBytes != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("local read reservations after successful retry = (%d bytes, %d slots), want (0, 0)", remainingBytes, len(resolver.readSlots))
	}
	mu.Lock()
	gotReserveCalls = reserveCalls
	gotReleaseCalls = releaseCalls
	mu.Unlock()
	if gotReserveCalls != 2 || gotReleaseCalls != 2 {
		t.Fatalf("external read reservation calls/releases after retry = %d/%d, want 2/2", gotReserveCalls, gotReleaseCalls)
	}
}

func TestObjectResolverReadReservationPanicReleasesLocalBudget(t *testing.T) {
	data := []byte("source")
	wantPanic := errors.New("reservation callback panic")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
		InitialReadBytes:       int64(len(data)),
		MaxObjectBytes:         int64(len(data)),
		MaxConcurrentReadBytes: int64(len(data)),
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			panic(wantPanic)
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	func() {
		defer func() {
			if got := recover(); got != wantPanic {
				t.Fatalf("reservation callback panic = %v, want %v", got, wantPanic)
			}
		}()
		_, _, _, release := resolver.readAtWindowContext(context.Background(), int64(len(data)), 0, true)
		release()
		t.Fatal("expected reservation callback panic")
	}()

	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("local read reservations after callback panic = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
}

func TestObjectResolverReadBudgetLeaseFailureDoesNotLeakLocalBudget(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	fail := true
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		InitialReadBytes: 32,
		MaxObjectBytes:   128,
		ReserveReadBytes: func(int64) (func(), error) {
			if fail {
				return nil, fmt.Errorf("parent budget exhausted")
			}
			return func() {}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 7}); err == nil || !strings.Contains(err.Error(), "parent budget exhausted") {
		t.Fatalf("first resolve error = %v, want parent budget error", err)
	}
	fail = false
	if _, err := resolver.Resolve(Reference{ObjectNumber: 7}); err != nil {
		t.Fatalf("resolve after parent budget becomes available: %v", err)
	}
}

func TestDecodedObjectStreamUsesSharedParentBudgetLease(t *testing.T) {
	active := int64(0)
	calls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
		ReserveDecodedBytes: func(n int64) (func(), error) {
			calls++
			active += n
			var once sync.Once
			return func() { once.Do(func() { active -= n }) }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	key := Reference{ObjectNumber: 19}
	stream := Stream{Data: []byte("plain")}
	_, _, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatal(err)
	}
	_, _, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || active != 8 {
		t.Fatalf("parent lease calls=%d active=%d, want one 8-byte shared lease", calls, active)
	}
	releaseFirst()
	if active != 8 {
		t.Fatalf("parent lease released before final consumer: %d", active)
	}
	releaseSecond()
	if active != 0 {
		t.Fatalf("parent lease after final consumer = %d, want 0", active)
	}
}

func TestObjectResolverRejectsNewResolveAfterClose(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ref := Reference{ObjectNumber: 7}
	if _, err := resolver.Resolve(ref); err != nil {
		t.Fatalf("initial Resolve: %v", err)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := resolver.Resolve(ref); !errors.Is(err, ErrObjectResolverClosed) {
		t.Fatalf("Resolve after Close error = %v, want ErrObjectResolverClosed", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := resolver.ResolveContext(ctx, ref); !errors.Is(err, ErrObjectResolverClosed) {
		t.Fatalf("ResolveContext after Close error = %v, want ErrObjectResolverClosed", err)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache repopulated after Close: objects=%d bytes=%d", resolver.CachedObjects(), resolver.CachedBytes())
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
}

func TestObjectResolverClosedAdmissionPrefersLateCancellation(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := resolver.Close(); err != nil {
		t.Fatal(err)
	}

	ctx := &cancelAfterErrChecksContext{
		Context:     context.Background(),
		cancelAfter: 1,
	}
	if _, err := resolver.ResolveContext(ctx, Reference{ObjectNumber: 7}); !errors.Is(err, context.Canceled) {
		t.Fatalf("ResolveContext after Close error = %v, want context.Canceled", err)
	}
	if ctx.checks != 2 {
		t.Fatalf("context Err() checks = %d, want final closed-boundary check (2)", ctx.checks)
	}
	if resolver.CachedObjects() != 0 {
		t.Fatalf("closed resolver cached %d objects", resolver.CachedObjects())
	}
}

func TestObjectResolverAdmittedCompressedResolveContinuesAfterClose(t *testing.T) {
	data, xref := makeObjectStreamPDF(t, false)
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	ctx := &gatedErrContext{
		Context: context.Background(),
		blockAt: 3, // after the outer compressed-object resolve has been admitted
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	type resolveResult struct {
		object IndirectObject
		err    error
	}
	done := make(chan resolveResult, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(ctx, Reference{ObjectNumber: 5})
		done <- resolveResult{object: object, err: resolveErr}
	}()

	select {
	case <-ctx.entered:
	case <-time.After(time.Second):
		t.Fatal("outer compressed-object resolve did not reach nested object-stream admission")
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close during admitted compressed-object resolve: %v", err)
	}
	close(ctx.release)

	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("admitted compressed-object resolve after Close: %v", got.err)
		}
		if got.object.ObjectNumber != 5 || got.object.Value != Number(42) {
			t.Fatalf("resolved compressed object = (%d, %#v), want (5, 42)", got.object.ObjectNumber, got.object.Value)
		}
	case <-time.After(time.Second):
		t.Fatal("admitted compressed-object resolve did not finish after Close")
	}

	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache repopulated after Close: objects=%d bytes=%d", resolver.CachedObjects(), resolver.CachedBytes())
	}
}

func TestObjectResolverCloseDuringInflightResolveReleasesReservation(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reader := &blockingReaderAt{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
		data:    data,
	}
	var leaseMu sync.Mutex
	activeLeases := 0
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			leaseMu.Lock()
			activeLeases++
			leaseMu.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() {
					leaseMu.Lock()
					activeLeases--
					leaseMu.Unlock()
				})
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		object IndirectObject
		err    error
	}
	done := make(chan result, 1)
	go func() {
		object, resolveErr := resolver.Resolve(Reference{ObjectNumber: 1})
		done <- result{object: object, err: resolveErr}
	}()
	select {
	case <-reader.started:
	case <-time.After(time.Second):
		t.Fatal("Resolve did not enter ReaderAt")
	}

	if err := resolver.Close(); err != nil {
		t.Fatalf("Close during in-flight Resolve: %v", err)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after Close = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	close(reader.release)
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("in-flight Resolve after Close: %v", got.err)
		}
		if got.object.Value != (Null{}) {
			t.Fatalf("in-flight Resolve value = %#v, want null", got.object.Value)
		}
	case <-time.After(time.Second):
		t.Fatal("in-flight Resolve did not finish after ReaderAt was released")
	}

	leaseMu.Lock()
	remaining := activeLeases
	leaseMu.Unlock()
	if remaining != 0 {
		t.Fatalf("parent cache leases after in-flight Resolve completed = %d, want 0", remaining)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("in-flight result was cached after Close: objects=%d bytes=%d", resolver.CachedObjects(), resolver.CachedBytes())
	}
}

func TestObjectResolverCancellationDuringCacheReservationReleasesLease(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reservationEntered := make(chan struct{})
	allowReservation := make(chan struct{})
	var allowOnce sync.Once
	allow := func() { allowOnce.Do(func() { close(allowReservation) }) }
	t.Cleanup(allow)

	var mu sync.Mutex
	reserveCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			mu.Lock()
			reserveCalls++
			mu.Unlock()
			close(reservationEntered)
			<-allowReservation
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
	type result struct {
		object IndirectObject
		err    error
	}
	producerDone := make(chan result, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(ctx, Reference{ObjectNumber: 1})
		producerDone <- result{object: object, err: resolveErr}
	}()
	select {
	case <-reservationEntered:
	case <-time.After(time.Second):
		t.Fatal("Resolve did not enter the cache reservation callback")
	}

	waiterCtx := &resolverWaiterContext{Context: context.Background(), secondErr: make(chan struct{})}
	waiterDone := make(chan result, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(waiterCtx, Reference{ObjectNumber: 1})
		waiterDone <- result{object: object, err: resolveErr}
	}()
	select {
	case <-waiterCtx.secondErr:
	case <-time.After(time.Second):
		t.Fatal("second Resolve did not join the in-flight lookup")
	}
	resolver.mu.Lock()
	resolver.mu.Unlock()

	cancel()
	allow()
	for name, done := range map[string]<-chan result{"producer": producerDone, "waiter": waiterDone} {
		select {
		case got := <-done:
			if !errors.Is(got.err, context.Canceled) {
				t.Errorf("%s Resolve error = %v, want context.Canceled", name, got.err)
			}
			if got.object.Value != nil {
				t.Errorf("%s Resolve returned object %#v after cancellation, want zero value", name, got.object)
			}
		case <-time.After(time.Second):
			t.Errorf("%s Resolve did not finish after reservation callback returned", name)
		}
	}

	mu.Lock()
	gotReserveCalls, gotReleases := reserveCalls, releaseCalls
	mu.Unlock()
	if gotReserveCalls != 1 {
		t.Fatalf("cache reservation callbacks = %d, want exactly 1", gotReserveCalls)
	}
	if gotReleases != 1 {
		t.Fatalf("cache reservation releases = %d, want exactly 1", gotReleases)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after cancellation = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	resolver.mu.Lock()
	remainingInflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if remainingInflight != 0 {
		t.Fatalf("in-flight calls after cancellation = %d, want 0", remainingInflight)
	}
}

func TestObjectResolverHonorsCancellationWhileWaitingForPublicationLock(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reservationEntered := make(chan struct{})
	allowReservation := make(chan struct{})
	reservationReleased := make(chan struct{})
	var allowOnce sync.Once
	allow := func() { allowOnce.Do(func() { close(allowReservation) }) }
	t.Cleanup(allow)

	var callbackMu sync.Mutex
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			close(reservationEntered)
			<-allowReservation
			close(reservationReleased)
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

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		object IndirectObject
		err    error
	}
	producerDone := make(chan result, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(ctx, Reference{ObjectNumber: 1})
		producerDone <- result{object: object, err: resolveErr}
	}()
	select {
	case <-reservationEntered:
	case <-time.After(time.Second):
		t.Fatal("Resolve did not enter the cache reservation callback")
	}

	waiterCtx := &resolverWaiterContext{Context: context.Background(), secondErr: make(chan struct{})}
	waiterDone := make(chan result, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(waiterCtx, Reference{ObjectNumber: 1})
		waiterDone <- result{object: object, err: resolveErr}
	}()
	select {
	case <-waiterCtx.secondErr:
	case <-time.After(time.Second):
		t.Fatal("second Resolve did not join the in-flight lookup")
	}

	// Hold the publication mutex while releasing the external callback. This
	// places cancellation after the reservation gate opens but before the
	// producer can perform its final under-lock publication check.
	resolver.mu.Lock()
	allow()
	select {
	case <-reservationReleased:
	case <-time.After(time.Second):
		resolver.mu.Unlock()
		t.Fatal("cache reservation callback did not reach its release point")
	}
	cancel()
	resolver.mu.Unlock()

	for name, done := range map[string]<-chan result{"producer": producerDone, "waiter": waiterDone} {
		select {
		case got := <-done:
			if !errors.Is(got.err, context.Canceled) {
				t.Errorf("%s Resolve error = %v, want context.Canceled", name, got.err)
			}
			if got.object.Value != nil {
				t.Errorf("%s Resolve returned object %#v after cancellation, want zero value", name, got.object)
			}
		case <-time.After(time.Second):
			t.Errorf("%s Resolve did not finish after publication lock release", name)
		}
	}

	callbackMu.Lock()
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if gotReleases != 1 {
		t.Fatalf("cache reservation releases = %d, want exactly 1", gotReleases)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after publication cancellation = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	resolver.mu.Lock()
	remainingInflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if remainingInflight != 0 {
		t.Fatalf("in-flight calls after publication cancellation = %d, want 0", remainingInflight)
	}
}

func TestObjectResolverCacheReservationPanicReleasesInflightWaiters(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reserveEntered := make(chan struct{}, 1)
	reserveRelease := make(chan struct{})
	var reserveCalls int
	var reserveMu sync.Mutex
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			reserveMu.Lock()
			reserveCalls++
			reserveMu.Unlock()
			select {
			case reserveEntered <- struct{}{}:
			default:
			}
			<-reserveRelease
			panic("cache reservation panic")
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	type resolveResult struct {
		err        error
		panicValue any
	}
	firstDone := make(chan resolveResult, 1)
	go func() {
		result := resolveResult{}
		func() {
			defer func() { result.panicValue = recover() }()
			_, result.err = resolver.Resolve(Reference{ObjectNumber: 1})
		}()
		firstDone <- result
	}()
	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		t.Fatal("first Resolve did not enter cache reservation callback")
	}

	waiterCtx := &resolverWaiterContext{
		Context: context.Background(), secondErr: make(chan struct{}),
	}
	waiterDone := make(chan error, 1)
	go func() {
		_, waiterErr := resolver.ResolveContext(waiterCtx, Reference{ObjectNumber: 1})
		waiterDone <- waiterErr
	}()
	select {
	case <-waiterCtx.secondErr:
	case <-time.After(time.Second):
		t.Fatal("waiter did not reach the in-flight lookup")
	}
	// The waiter holds admissionMu across its second context check and
	// in-flight lookup. The producer must acquire the same gate before
	// publication, so it cannot remove the call before this waiter joins it.
	close(reserveRelease)

	select {
	case got := <-firstDone:
		if got.panicValue != "cache reservation panic" {
			t.Fatalf("first Resolve panic = %v, want cache reservation panic", got.panicValue)
		}
		if got.err != nil {
			t.Fatalf("first Resolve error = %v, want panic rather than error", got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("first Resolve did not propagate reservation panic")
	}
	select {
	case waiterErr := <-waiterDone:
		if waiterErr == nil || !strings.Contains(waiterErr.Error(), "resolution panicked") {
			t.Fatalf("in-flight waiter error = %v, want resolution panic error", waiterErr)
		}
	case <-time.After(time.Second):
		t.Fatal("in-flight waiter remained blocked after reservation panic")
	}
	reserveMu.Lock()
	gotReserveCalls := reserveCalls
	reserveMu.Unlock()
	if gotReserveCalls != 1 {
		t.Fatalf("cache reservation callback calls = %d, want 1", gotReserveCalls)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after reservation panic = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	resolver.mu.Lock()
	remainingInflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if remainingInflight != 0 {
		t.Fatalf("in-flight calls after reservation panic = %d, want 0", remainingInflight)
	}
}

func TestObjectResolverCacheReservationCallbacksCanReenter(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	var resolver *ObjectResolver
	var releaseResolveErr error
	var releaseCloseErr error
	var err error
	resolver, err = NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			_ = resolver.CachedObjects()
			return func() {
				_ = resolver.CachedBytes()
				// Close detaches the cache and marks the resolver closed before
				// invoking release callbacks. Re-entry must not hold up Close.
				_, releaseResolveErr = resolver.Resolve(Reference{ObjectNumber: 1})
				releaseCloseErr = resolver.Close()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.Resolve(Reference{ObjectNumber: 1})
		done <- resolveErr
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Resolve deadlocked in cache reservation callback")
	}
	closed := make(chan error, 1)
	go func() { closed <- resolver.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close deadlocked in cache release callback")
	}
	if !errors.Is(releaseResolveErr, ErrObjectResolverClosed) {
		t.Fatalf("Resolve from release callback error = %v, want ErrObjectResolverClosed", releaseResolveErr)
	}
	if releaseCloseErr != nil {
		t.Fatalf("Close from release callback: %v", releaseCloseErr)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache repopulated by release callback: objects=%d bytes=%d", resolver.CachedObjects(), resolver.CachedBytes())
	}
}

func TestObjectResolverCloseDuringCacheReservationReleasesUncachedLease(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reservationEntered := make(chan struct{})
	allowReservation := make(chan struct{})
	var allowOnce sync.Once
	allow := func() { allowOnce.Do(func() { close(allowReservation) }) }
	t.Cleanup(allow)
	var mu sync.Mutex
	releases := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			close(reservationEntered)
			<-allowReservation
			return func() {
				mu.Lock()
				releases++
				mu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		object IndirectObject
		err    error
	}
	done := make(chan result, 1)
	go func() {
		object, resolveErr := resolver.Resolve(Reference{ObjectNumber: 1})
		done <- result{object: object, err: resolveErr}
	}()
	select {
	case <-reservationEntered:
	case <-time.After(time.Second):
		t.Fatal("Resolve did not enter the cache reservation callback")
	}

	waiterCtx := &resolverWaiterContext{Context: context.Background(), secondErr: make(chan struct{})}
	waiterDone := make(chan result, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(waiterCtx, Reference{ObjectNumber: 1})
		waiterDone <- result{object: object, err: resolveErr}
	}()
	select {
	case <-waiterCtx.secondErr:
	case <-time.After(time.Second):
		t.Fatal("second Resolve did not join the in-flight cache reservation")
	}

	if err := resolver.Close(); err != nil {
		t.Fatalf("Close during cache reservation callback: %v", err)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after Close = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	allow()

	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("Resolve after Close during cache reservation: %v", got.err)
		}
		if got.object.Value != (Null{}) {
			t.Fatalf("resolved value = %#v, want null", got.object.Value)
		}
	case <-time.After(time.Second):
		t.Fatal("Resolve did not finish after cache reservation callback returned")
	}
	select {
	case got := <-waiterDone:
		if got.err != nil {
			t.Fatalf("in-flight waiter after Close: %v", got.err)
		}
		if got.object.Value != (Null{}) {
			t.Fatalf("in-flight waiter value = %#v, want null", got.object.Value)
		}
	case <-time.After(time.Second):
		t.Fatal("in-flight waiter did not finish after cache reservation callback returned")
	}

	mu.Lock()
	gotReleases := releases
	mu.Unlock()
	if gotReleases != 1 {
		t.Fatalf("cache reservation releases = %d, want exactly 1", gotReleases)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache repopulated after Close: objects=%d bytes=%d", resolver.CachedObjects(), resolver.CachedBytes())
	}
}

func TestObjectResolverParentCacheBudgetLeaseReleasesOnEvictionAndClose(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj")
	offset1 := strings.Index(string(data), "1 0 obj")
	offset2 := strings.Index(string(data), "2 0 obj")
	active := int64(0)
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(offset1)},
		2: {Kind: XRefInUse, Offset: uint64(offset2)},
	}}, ResolverOptions{
		MaxCachedBytes: 200,
		ReserveCachedBytes: func(n int64) (func(), error) {
			active += n
			var once sync.Once
			return func() { once.Do(func() { active -= n }) }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatal(err)
	}
	if active != resolver.CachedBytes() || active == 0 {
		t.Fatalf("parent cache bytes=%d resolver cache bytes=%d", active, resolver.CachedBytes())
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 2}); err != nil {
		t.Fatal(err)
	}
	if active != resolver.CachedBytes() || resolver.CachedObjects() != 1 {
		t.Fatalf("after eviction parent=%d resolver=%d objects=%d", active, resolver.CachedBytes(), resolver.CachedObjects())
	}
	if err := resolver.Close(); err != nil {
		t.Fatal(err)
	}
	if active != 0 || resolver.CachedBytes() != 0 || resolver.CachedObjects() != 0 {
		t.Fatalf("after close parent=%d resolver=%d objects=%d", active, resolver.CachedBytes(), resolver.CachedObjects())
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated close: %v", err)
	}
}

func TestObjectResolverConcurrentEvictionAndCloseReleaseEachLeaseOnce(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj")
	offset1 := strings.Index(string(data), "1 0 obj")
	offset2 := strings.Index(string(data), "2 0 obj")
	var mu sync.Mutex
	reservations := 0
	active := 0
	releases := []int{0, 0}
	firstReleaseEntered := make(chan struct{})
	unblockFirstRelease := make(chan struct{})
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(offset1)},
		2: {Kind: XRefInUse, Offset: uint64(offset2)},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveCachedBytes: func(int64) (func(), error) {
			mu.Lock()
			reservations++
			lease := reservations
			active++
			mu.Unlock()
			return func() {
				if lease == 1 {
					close(firstReleaseEntered)
					<-unblockFirstRelease
				}
				mu.Lock()
				releases[lease-1]++
				active--
				mu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("resolve first object: %v", err)
	}
	evictionDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.Resolve(Reference{ObjectNumber: 2})
		evictionDone <- resolveErr
	}()
	select {
	case <-firstReleaseEntered:
	case <-time.After(time.Second):
		t.Fatal("eviction did not invoke the first lease release")
	}

	closeDone := make(chan error, 1)
	go func() { closeDone <- resolver.Close() }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close while eviction release is blocked: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close blocked behind an eviction release callback")
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after concurrent Close = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	mu.Lock()
	activeWhileFirstReleaseBlocked := active
	secondReleaseCount := releases[1]
	mu.Unlock()
	if activeWhileFirstReleaseBlocked != 1 || secondReleaseCount != 1 {
		t.Fatalf("leases while first release is blocked: active=%d second releases=%d, want 1 and 1", activeWhileFirstReleaseBlocked, secondReleaseCount)
	}

	close(unblockFirstRelease)
	select {
	case err := <-evictionDone:
		if err != nil {
			t.Fatalf("resolve second object during eviction: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("evicting Resolve did not finish after release callback was unblocked")
	}
	mu.Lock()
	finalActive := active
	firstReleaseCount, secondReleaseCount := releases[0], releases[1]
	mu.Unlock()
	if finalActive != 0 || firstReleaseCount != 1 || secondReleaseCount != 1 {
		t.Fatalf("final leases: active=%d releases=(%d,%d), want 0 and exactly one each", finalActive, firstReleaseCount, secondReleaseCount)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
}

func TestObjectResolverCloseReleasesRemainingLeasesAfterCallbackPanic(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj")
	offset1 := strings.Index(string(data), "1 0 obj")
	offset2 := strings.Index(string(data), "2 0 obj")
	var mu sync.Mutex
	nextLease := 0
	active := 0
	released := []int{0, 0}
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(offset1)},
		2: {Kind: XRefInUse, Offset: uint64(offset2)},
	}}, ResolverOptions{
		MaxCachedObjects: 2,
		ReserveCachedBytes: func(int64) (func(), error) {
			mu.Lock()
			nextLease++
			lease := nextLease
			active++
			mu.Unlock()
			return func() {
				mu.Lock()
				released[lease-1]++
				active--
				mu.Unlock()
				if lease == 1 {
					panic("first lease release failed")
				}
				if lease == 2 {
					panic("second lease release failed")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, number := range []uint32{1, 2} {
		if _, err := resolver.Resolve(Reference{ObjectNumber: number}); err != nil {
			t.Fatalf("resolve object %d: %v", number, err)
		}
	}

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_ = resolver.Close()
	}()
	if recovered != "first lease release failed" {
		t.Fatalf("Close panic = %v, want first lease release panic", recovered)
	}
	mu.Lock()
	gotActive := active
	gotReleased := append([]int(nil), released...)
	mu.Unlock()
	if gotActive != 0 || gotReleased[0] != 1 || gotReleased[1] != 1 {
		t.Fatalf("lease state after Close panic: active=%d releases=%v, want 0 and [1 1]", gotActive, gotReleased)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after Close panic = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close after release panic: %v", err)
	}
}

func TestObjectResolverCacheReservationErrorReleasesReturnedLease(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reservationEntered := make(chan struct{})
	allowReservation := make(chan struct{})
	var releaseMu sync.Mutex
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			close(reservationEntered)
			<-allowReservation
			return func() {
				releaseMu.Lock()
				releaseCalls++
				releaseMu.Unlock()
			}, fmt.Errorf("parent cache reservation rejected after partial acquisition")
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	type resolveResult struct {
		object IndirectObject
		err    error
	}
	producerDone := make(chan resolveResult, 1)
	go func() {
		object, resolveErr := resolver.Resolve(Reference{ObjectNumber: 1})
		producerDone <- resolveResult{object: object, err: resolveErr}
	}()
	select {
	case <-reservationEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter cache reservation callback")
	}

	waiterCtx := &resolverWaiterContext{Context: context.Background(), secondErr: make(chan struct{})}
	waiterDone := make(chan resolveResult, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(waiterCtx, Reference{ObjectNumber: 1})
		waiterDone <- resolveResult{object: object, err: resolveErr}
	}()
	select {
	case <-waiterCtx.secondErr:
	case <-time.After(time.Second):
		t.Fatal("waiter did not join the in-flight resolution")
	}

	close(allowReservation)
	for name, done := range map[string]<-chan resolveResult{"producer": producerDone, "waiter": waiterDone} {
		select {
		case got := <-done:
			if got.err != nil {
				t.Errorf("%s Resolve error = %v, want successful uncached resolution", name, got.err)
			}
			if got.object.ObjectNumber != 1 || got.object.Value != (Null{}) {
				t.Errorf("%s Resolve object = (%d, %#v), want object 1 null", name, got.object.ObjectNumber, got.object.Value)
			}
		case <-time.After(time.Second):
			t.Errorf("%s Resolve remained blocked after reservation callback returned", name)
		}
	}

	releaseMu.Lock()
	gotReleaseCalls := releaseCalls
	releaseMu.Unlock()
	if gotReleaseCalls != 1 {
		t.Fatalf("partially acquired cache lease release calls = %d, want exactly 1", gotReleaseCalls)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after rejected reservation = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	resolver.mu.Lock()
	remainingInflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if remainingInflight != 0 {
		t.Fatalf("in-flight calls after rejected reservation = %d, want 0", remainingInflight)
	}
}

func TestObjectResolverCacheReservationErrorReleasePanicPreservesWaiterResults(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reservationEntered := make(chan struct{})
	allowReservation := make(chan struct{})
	var releaseMu sync.Mutex
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			close(reservationEntered)
			<-allowReservation
			return func() {
				releaseMu.Lock()
				releaseCalls++
				releaseMu.Unlock()
				panic("partial cache lease release panic")
			}, fmt.Errorf("parent cache reservation rejected after partial acquisition")
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	type resolveResult struct {
		object     IndirectObject
		err        error
		panicValue any
	}
	producerDone := make(chan resolveResult, 1)
	go func() {
		result := resolveResult{}
		func() {
			defer func() { result.panicValue = recover() }()
			result.object, result.err = resolver.Resolve(Reference{ObjectNumber: 1})
		}()
		producerDone <- result
	}()
	select {
	case <-reservationEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter cache reservation callback")
	}

	canceledWaiterContext, cancelWaiter := context.WithCancel(context.Background())
	defer cancelWaiter()
	waiterContexts := []*resolverWaiterContext{
		{Context: canceledWaiterContext, secondErr: make(chan struct{})},
		{Context: context.Background(), secondErr: make(chan struct{})},
		{Context: context.Background(), secondErr: make(chan struct{})},
	}
	waiterResults := make([]chan resolveResult, len(waiterContexts))
	for i, waiterCtx := range waiterContexts {
		waiterResults[i] = make(chan resolveResult, 1)
		go func(resultCh chan<- resolveResult, ctx *resolverWaiterContext) {
			object, resolveErr := resolver.ResolveContext(ctx, Reference{ObjectNumber: 1})
			resultCh <- resolveResult{object: object, err: resolveErr}
		}(waiterResults[i], waiterCtx)
	}
	for i, waiterCtx := range waiterContexts {
		select {
		case <-waiterCtx.secondErr:
		case <-time.After(time.Second):
			t.Fatalf("waiter %d did not join the in-flight resolution", i)
		}
	}

	// Cancel one joined waiter while keeping two independent consumers on
	// the shared call. Its lease must be removed without disturbing survivors.
	cancelWaiter()
	select {
	case got := <-waiterResults[0]:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("canceled waiter error = %v, want context.Canceled", got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled waiter did not leave the in-flight resolution")
	}

	close(allowReservation)
	select {
	case got := <-producerDone:
		if got.panicValue != "partial cache lease release panic" {
			t.Fatalf("producer panic = %v, want partial cache lease release panic", got.panicValue)
		}
		if got.err != nil {
			t.Fatalf("producer Resolve error = %v, want release panic rather than an error", got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("producer did not propagate the partial lease release panic")
	}
	for i := 1; i < len(waiterResults); i++ {
		select {
		case got := <-waiterResults[i]:
			if got.err != nil {
				t.Fatalf("surviving in-flight waiter %d error = %v, want successful resolution", i, got.err)
			}
			if got.object.ObjectNumber != 1 || got.object.Value != (Null{}) {
				t.Fatalf("surviving in-flight waiter %d object = (%d, %#v), want object 1 null", i, got.object.ObjectNumber, got.object.Value)
			}
		case <-time.After(time.Second):
			t.Fatalf("surviving in-flight waiter %d did not receive the published successful result", i)
		}
	}

	releaseMu.Lock()
	gotReleaseCalls := releaseCalls
	releaseMu.Unlock()
	if gotReleaseCalls != 1 {
		t.Fatalf("partially acquired cache lease release calls = %d, want exactly 1", gotReleaseCalls)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after rejected reservation release panic = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	resolver.mu.Lock()
	remainingInflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if remainingInflight != 0 {
		t.Fatalf("in-flight calls after rejected reservation release panic = %d, want 0", remainingInflight)
	}
}

func TestObjectResolverCacheReservationErrorReleasePanicAfterAllWaitersCancel(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reservationEntered := make(chan struct{})
	allowReservation := make(chan struct{})
	var releaseMu sync.Mutex
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			close(reservationEntered)
			<-allowReservation
			return func() {
				releaseMu.Lock()
				releaseCalls++
				releaseMu.Unlock()
				panic("orphaned cache lease release panic")
			}, errors.New("parent cache budget unavailable")
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	producerDone := make(chan any, 1)
	go func() {
		defer func() { producerDone <- recover() }()
		_, _ = resolver.Resolve(Reference{ObjectNumber: 1})
	}()
	select {
	case <-reservationEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter cache reservation callback")
	}

	const waiterCount = 2
	waiterCancels := make([]context.CancelFunc, waiterCount)
	waiterContexts := make([]*resolverWaiterContext, waiterCount)
	waiterResults := make([]chan error, waiterCount)
	for i := 0; i < waiterCount; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		waiterCancels[i] = cancel
		waiterContexts[i] = &resolverWaiterContext{Context: ctx, secondErr: make(chan struct{})}
		waiterResults[i] = make(chan error, 1)
		go func(resultCh chan<- error, waiterCtx *resolverWaiterContext) {
			_, resolveErr := resolver.ResolveContext(waiterCtx, Reference{ObjectNumber: 1})
			resultCh <- resolveErr
		}(waiterResults[i], waiterContexts[i])
	}
	for i, waiterCtx := range waiterContexts {
		select {
		case <-waiterCtx.secondErr:
		case <-time.After(time.Second):
			t.Fatalf("waiter %d did not join the in-flight resolution", i)
		}
	}
	resolver.mu.Lock()
	resolver.mu.Unlock()

	for i, cancel := range waiterCancels {
		cancel()
		select {
		case waiterErr := <-waiterResults[i]:
			if !errors.Is(waiterErr, context.Canceled) {
				t.Fatalf("canceled waiter %d error = %v, want context.Canceled", i, waiterErr)
			}
		case <-time.After(time.Second):
			t.Fatalf("canceled waiter %d did not leave the in-flight resolution", i)
		}
	}

	close(allowReservation)
	select {
	case recovered := <-producerDone:
		if recovered != "orphaned cache lease release panic" {
			t.Fatalf("producer panic = %v, want orphaned cache lease release panic", recovered)
		}
	case <-time.After(time.Second):
		t.Fatal("producer did not propagate the orphaned lease release panic")
	}

	releaseMu.Lock()
	gotReleaseCalls := releaseCalls
	releaseMu.Unlock()
	if gotReleaseCalls != 1 {
		t.Fatalf("orphaned cache lease release calls = %d, want exactly 1", gotReleaseCalls)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after all waiters cancel and lease release panic = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	resolver.mu.Lock()
	remainingInflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if remainingInflight != 0 {
		t.Fatalf("in-flight calls after all waiters cancel and lease release panic = %d, want 0", remainingInflight)
	}
}

func TestObjectResolverCloseContinuesReentrantLeaseReleasesAfterPanic(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj")
	var resolver *ObjectResolver
	var releaseMu sync.Mutex
	reserveCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
		2: {Kind: XRefInUse, Offset: uint64(strings.Index(string(data), "2 0 obj"))},
	}}, ResolverOptions{
		MaxCachedObjects: 2,
		ReserveCachedBytes: func(int64) (func(), error) {
			releaseMu.Lock()
			reserveCalls++
			lease := reserveCalls
			releaseMu.Unlock()
			return func() {
				if gotObjects, gotBytes := resolver.CachedObjects(), resolver.CachedBytes(); gotObjects != 0 || gotBytes != 0 {
					panic(fmt.Sprintf("cache visible during detached lease release: (%d objects, %d bytes)", gotObjects, gotBytes))
				}
				if err := resolver.Close(); err != nil {
					panic(fmt.Sprintf("reentrant Close: %v", err))
				}
				releaseMu.Lock()
				releaseCalls++
				releaseMu.Unlock()
				if lease == 1 {
					panic("first cache lease release panic")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []Reference{{ObjectNumber: 1}, {ObjectNumber: 2}} {
		if _, err := resolver.Resolve(ref); err != nil {
			t.Fatalf("Resolve object %d: %v", ref.ObjectNumber, err)
		}
	}
	if got := resolver.CachedObjects(); got != 2 {
		t.Fatalf("cached objects before Close = %d, want 2", got)
	}

	var closePanic any
	func() {
		defer func() { closePanic = recover() }()
		_ = resolver.Close()
	}()
	if closePanic != "first cache lease release panic" {
		t.Fatalf("Close panic = %v, want first cache lease release panic", closePanic)
	}
	releaseMu.Lock()
	gotReserveCalls, gotReleaseCalls := reserveCalls, releaseCalls
	releaseMu.Unlock()
	if gotReserveCalls != 2 || gotReleaseCalls != 2 {
		t.Fatalf("cache lease callbacks = %d/%d, want 2 reservations and both releases despite panic", gotReserveCalls, gotReleaseCalls)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after Close panic = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); !errors.Is(err, ErrObjectResolverClosed) {
		t.Fatalf("Resolve after panicking Close = %v, want ErrObjectResolverClosed", err)
	}
}

func TestObjectResolverEvictionReleasePanicPreservesNewCacheEntry(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj")
	var mu sync.Mutex
	reserveCalls := 0
	releaseCalls := [2]int{}
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(strings.Index(string(data), "1 0 obj"))},
		2: {Kind: XRefInUse, Offset: uint64(strings.Index(string(data), "2 0 obj"))},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveCachedBytes: func(int64) (func(), error) {
			mu.Lock()
			reserveCalls++
			lease := reserveCalls
			mu.Unlock()
			return func() {
				mu.Lock()
				releaseCalls[lease-1]++
				mu.Unlock()
				if lease == 1 {
					panic("evicted cache lease release panic")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("Resolve first object: %v", err)
	}

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _ = resolver.Resolve(Reference{ObjectNumber: 2})
	}()
	if recovered != "evicted cache lease release panic" {
		t.Fatalf("second Resolve panic = %v, want eviction release panic", recovered)
	}
	if got := resolver.CachedObjects(); got != 1 {
		t.Fatalf("cached objects after eviction release panic = %d, want new entry retained", got)
	}
	if got := resolver.CachedBytes(); got <= 0 {
		t.Fatalf("cached bytes after eviction release panic = %d, want positive retained size", got)
	}
	// Publication precedes detached eviction callbacks: the new result remains
	// available even though the producer observes the old lease's panic.
	object, err := resolver.Resolve(Reference{ObjectNumber: 2})
	if err != nil || object.ObjectNumber != 2 {
		t.Fatalf("Resolve cached replacement after eviction panic = (%d, %v), want object 2", object.ObjectNumber, err)
	}
	mu.Lock()
	gotReserveCalls, gotReleases := reserveCalls, releaseCalls
	mu.Unlock()
	if gotReserveCalls != 2 || gotReleases != [2]int{1, 0} {
		t.Fatalf("lease callbacks before Close = reserves %d, releases %v; want 2 and [1 0]", gotReserveCalls, gotReleases)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close after eviction release panic: %v", err)
	}
	mu.Lock()
	gotReleases = releaseCalls
	mu.Unlock()
	if gotReleases != [2]int{1, 1} {
		t.Fatalf("lease releases after Close = %v, want [1 1]", gotReleases)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after Close = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
}

func TestObjectResolverEvictionReleasePanicDoesNotPoisonInflightWaiter(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj")
	reader := &blockingReaderAt{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
		data:    data,
	}
	releaseEntered := make(chan struct{})
	allowReleasePanic := make(chan struct{})
	var mu sync.Mutex
	reserveCalls := 0
	releaseCalls := [2]int{}
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(strings.Index(string(data), "1 0 obj"))},
		2: {Kind: XRefInUse, Offset: uint64(strings.Index(string(data), "2 0 obj"))},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveCachedBytes: func(int64) (func(), error) {
			mu.Lock()
			reserveCalls++
			lease := reserveCalls
			mu.Unlock()
			return func() {
				mu.Lock()
				releaseCalls[lease-1]++
				mu.Unlock()
				if lease == 1 {
					close(releaseEntered)
					<-allowReleasePanic
					panic("evicted cache lease release panic")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("Resolve first object: %v", err)
	}

	// Block the second object's source read so the waiter is guaranteed to
	// join the producer's in-flight call before cache publication.
	resolver.source = reader
	leaderDone := make(chan any, 1)
	go func() {
		defer func() { leaderDone <- recover() }()
		if _, err := resolver.Resolve(Reference{ObjectNumber: 2}); err != nil {
			panic(err)
		}
	}()
	select {
	case <-reader.started:
	case <-time.After(time.Second):
		t.Fatal("leader did not enter the second object's source read")
	}

	waiterCtx := &resolverWaiterContext{
		Context:   context.Background(),
		secondErr: make(chan struct{}),
	}
	type resolveResult struct {
		object IndirectObject
		err    error
	}
	waiterDone := make(chan resolveResult, 1)
	go func() {
		object, err := resolver.ResolveContext(waiterCtx, Reference{ObjectNumber: 2})
		waiterDone <- resolveResult{object: object, err: err}
	}()
	select {
	case <-waiterCtx.secondErr:
	case <-time.After(time.Second):
		t.Fatal("waiter did not reach the in-flight lookup")
	}
	// The context signal occurs while the waiter holds resolver.mu. Acquiring
	// the mutex here proves it has inspected and joined the existing call.
	resolver.mu.Lock()
	resolver.mu.Unlock()
	close(reader.release)

	select {
	case <-releaseEntered:
	case <-time.After(time.Second):
		t.Fatal("evicted lease release callback was not entered")
	}
	select {
	case got := <-waiterDone:
		if got.err != nil || got.object.ObjectNumber != 2 {
			t.Fatalf("in-flight waiter result = (object %d, %v), want object 2 without error", got.object.ObjectNumber, got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("in-flight waiter was blocked by the evicted lease release callback")
	}

	close(allowReleasePanic)
	select {
	case got := <-leaderDone:
		if got != "evicted cache lease release panic" {
			t.Fatalf("leader panic = %v, want eviction release panic", got)
		}
	case <-time.After(time.Second):
		t.Fatal("leader did not propagate the eviction release panic")
	}

	mu.Lock()
	gotReserveCalls, gotReleases := reserveCalls, releaseCalls
	mu.Unlock()
	if gotReserveCalls != 2 || gotReleases != [2]int{1, 0} {
		t.Fatalf("lease callbacks before Close = reserves %d, releases %v; want 2 and [1 0]", gotReserveCalls, gotReleases)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close after eviction release panic: %v", err)
	}
	mu.Lock()
	gotReleases = releaseCalls
	mu.Unlock()
	if gotReleases != [2]int{1, 1} {
		t.Fatalf("lease releases after Close = %v, want [1 1]", gotReleases)
	}
}

func TestObjectResolverEvictionReleasePanicReleasesAllEvictedLeases(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj\n3 0 obj null endobj\n4 0 obj null endobj")
	xrefEntries := make(map[uint32]XRefEntry, 4)
	for number, object := range []string{"1 0 obj", "2 0 obj", "3 0 obj", "4 0 obj"} {
		xrefEntries[uint32(number+1)] = XRefEntry{
			Kind:   XRefInUse,
			Offset: uint64(strings.Index(string(data), object)),
		}
	}
	var mu sync.Mutex
	reserveCalls := 0
	releaseCalls := [4]int{}
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: xrefEntries}, ResolverOptions{
		MaxCachedObjects: 4,
		MaxCachedBytes:   1 << 20,
		ReserveCachedBytes: func(int64) (func(), error) {
			mu.Lock()
			reserveCalls++
			lease := reserveCalls
			mu.Unlock()
			return func() {
				mu.Lock()
				releaseCalls[lease-1]++
				mu.Unlock()
				if lease == 1 {
					panic("first evicted cache lease release panic")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	first, err := resolver.Resolve(Reference{ObjectNumber: 1})
	if err != nil {
		t.Fatalf("Resolve first object: %v", err)
	}
	for number := uint32(2); number <= 3; number++ {
		if _, err := resolver.Resolve(Reference{ObjectNumber: number}); err != nil {
			t.Fatalf("Resolve object %d: %v", number, err)
		}
	}

	// Make the fourth insertion require evicting all three existing entries.
	// The first detached callback panics, but later callbacks must still run.
	resolver.opts.MaxCachedBytes = estimateIndirectObjectSize(first)
	func() {
		defer func() {
			if got := recover(); got != "first evicted cache lease release panic" {
				t.Fatalf("Resolve fourth object panic = %v, want first eviction release panic", got)
			}
		}()
		if _, err := resolver.Resolve(Reference{ObjectNumber: 4}); err != nil {
			t.Fatalf("Resolve fourth object: %v", err)
		}
	}()

	if resolver.CachedObjects() != 1 {
		t.Fatalf("cached objects after multi-entry eviction = %d, want 1", resolver.CachedObjects())
	}
	if resolver.CachedBytes() != estimateIndirectObjectSize(first) {
		t.Fatalf("cached bytes after multi-entry eviction = %d, want %d", resolver.CachedBytes(), estimateIndirectObjectSize(first))
	}
	mu.Lock()
	gotReserveCalls, gotReleases := reserveCalls, releaseCalls
	mu.Unlock()
	if gotReserveCalls != 4 || gotReleases != [4]int{1, 1, 1, 0} {
		t.Fatalf("leases after multi-entry eviction = reserves %d, releases %v; want 4 and [1 1 1 0]", gotReserveCalls, gotReleases)
	}
	if got, err := resolver.Resolve(Reference{ObjectNumber: 4}); err != nil || got.ObjectNumber != 4 {
		t.Fatalf("replacement cache lookup = (object %d, %v), want object 4", got.ObjectNumber, err)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close after multi-entry eviction: %v", err)
	}
	mu.Lock()
	gotReleases = releaseCalls
	mu.Unlock()
	if gotReleases != [4]int{1, 1, 1, 1} {
		t.Fatalf("lease releases after Close = %v, want [1 1 1 1]", gotReleases)
	}
}

func TestObjectResolverCloseDuringEvictionReleasePanicReleasesReplacement(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj")
	reader := &blockingReaderAt{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
		data:    data,
	}
	releaseEntered := make(chan struct{})
	allowReleasePanic := make(chan struct{})
	var mu sync.Mutex
	reserveCalls := 0
	releaseCalls := [2]int{}
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(strings.Index(string(data), "1 0 obj"))},
		2: {Kind: XRefInUse, Offset: uint64(strings.Index(string(data), "2 0 obj"))},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveCachedBytes: func(int64) (func(), error) {
			mu.Lock()
			reserveCalls++
			lease := reserveCalls
			mu.Unlock()
			return func() {
				mu.Lock()
				releaseCalls[lease-1]++
				mu.Unlock()
				if lease == 1 {
					close(releaseEntered)
					<-allowReleasePanic
					panic("evicted cache lease release panic")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("Resolve first object: %v", err)
	}

	resolver.source = reader
	leaderDone := make(chan any, 1)
	go func() {
		defer func() { leaderDone <- recover() }()
		if _, err := resolver.Resolve(Reference{ObjectNumber: 2}); err != nil {
			panic(err)
		}
	}()
	select {
	case <-reader.started:
	case <-time.After(time.Second):
		t.Fatal("leader did not enter the second object's source read")
	}

	waiterCtx := &resolverWaiterContext{
		Context:   context.Background(),
		secondErr: make(chan struct{}),
	}
	type resolveResult struct {
		object IndirectObject
		err    error
	}
	waiterDone := make(chan resolveResult, 1)
	go func() {
		object, err := resolver.ResolveContext(waiterCtx, Reference{ObjectNumber: 2})
		waiterDone <- resolveResult{object: object, err: err}
	}()
	select {
	case <-waiterCtx.secondErr:
	case <-time.After(time.Second):
		t.Fatal("waiter did not reach the in-flight lookup")
	}
	resolver.mu.Lock()
	resolver.mu.Unlock()
	close(reader.release)

	select {
	case <-releaseEntered:
	case <-time.After(time.Second):
		t.Fatal("evicted lease release callback was not entered")
	}

	// Close must detach and release the replacement lease even while the
	// producer is still executing the old entry's blocked release callback.
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close during eviction release callback: %v", err)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after concurrent Close = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	select {
	case got := <-waiterDone:
		if got.err != nil || got.object.ObjectNumber != 2 {
			t.Fatalf("in-flight waiter result after Close = (object %d, %v), want object 2 without error", got.object.ObjectNumber, got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("in-flight waiter was blocked by Close or the eviction release callback")
	}

	close(allowReleasePanic)
	select {
	case got := <-leaderDone:
		if got != "evicted cache lease release panic" {
			t.Fatalf("leader panic = %v, want eviction release panic", got)
		}
	case <-time.After(time.Second):
		t.Fatal("leader did not propagate the eviction release panic")
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close after eviction release panic: %v", err)
	}

	mu.Lock()
	gotReserveCalls, gotReleases := reserveCalls, releaseCalls
	mu.Unlock()
	if gotReserveCalls != 2 || gotReleases != [2]int{1, 1} {
		t.Fatalf("lease callbacks after concurrent Close = reserves %d, releases %v; want 2 and [1 1]", gotReserveCalls, gotReleases)
	}
}

func TestObjectResolverSkipsCacheWhenParentBudgetRejectsEntry(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) { return nil, fmt.Errorf("parent cache budget exhausted") },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("cache admission failure must not fail object resolution: %v", err)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("object cached despite parent budget rejection: objects=%d bytes=%d", resolver.CachedObjects(), resolver.CachedBytes())
	}
}

func TestObjectResolverPreservesParserResourceLimit(t *testing.T) {
	data := []byte("7 0 obj [[null]] endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{
			7: {Kind: XRefInUse, Offset: 0},
		},
	}, ResolverOptions{Parser: ParserOptions{MaxDepth: 1}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = resolver.Resolve(Reference{ObjectNumber: 7})
	if !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("Resolve error = %v, want syntax.ErrResourceLimit", err)
	}
}

func TestDecodedObjectStreamReservationPanicReleasesWaitersAndBudget(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	reserveEntered := make(chan struct{})
	allowPanic := make(chan struct{})
	resolver.opts.ReserveDecodedBytes = func(int64) (func(), error) {
		close(reserveEntered)
		<-allowPanic
		panic("decoded reservation panic")
	}
	key := Reference{ObjectNumber: 10}
	stream := Stream{Data: []byte("5 0 42")}
	producerDone := make(chan any, 1)
	go func() {
		defer func() { producerDone <- recover() }()
		_, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		if acquireErr == nil {
			release()
		}
	}()
	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter decoded reservation callback")
	}

	waiterDone := make(chan error, 1)
	go func() {
		_, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		if acquireErr == nil {
			release()
		}
		waiterDone <- acquireErr
	}()
	deadline := time.After(time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[key]
		attached := call != nil && call.refs == 2
		resolver.mu.Unlock()
		if attached {
			break
		}
		select {
		case <-deadline:
			t.Fatal("waiter did not attach to panicking producer")
		case <-time.After(time.Millisecond):
		}
	}
	close(allowPanic)
	select {
	case got := <-producerDone:
		if got != "decoded reservation panic" {
			t.Fatalf("producer panic = %v, want decoded reservation panic", got)
		}
	case <-time.After(time.Second):
		t.Fatal("producer did not propagate reservation panic")
	}
	select {
	case got := <-waiterDone:
		if got == nil || !strings.Contains(got.Error(), "decode panicked") {
			t.Fatalf("waiter error = %v, want decoded stream panic error", got)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter remained blocked after decoded reservation panic")
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	remainingBudget := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingBudget != 0 {
		t.Fatalf("decoded byte budget after reservation panic = %d, want 0", remainingBudget)
	}
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remainingCalls != 0 {
		t.Fatalf("decoded in-flight calls after reservation panic = %d, want 0", remainingCalls)
	}
}

func TestDecodedObjectStreamReservationPanicAfterReentrantCloseReleasesWaitersAndBudget(t *testing.T) {
	reserveEntered := make(chan struct{})
	allowPanic := make(chan struct{})
	var resolver *ObjectResolver
	var closeCalls int
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			closeCalls++
			if closeErr := resolver.Close(); closeErr != nil {
				return nil, closeErr
			}
			close(reserveEntered)
			<-allowPanic
			panic("decoded reservation panic after close")
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	key := Reference{ObjectNumber: 26}
	stream := Stream{Data: []byte("5 0 42")}
	producerDone := make(chan any, 1)
	go func() {
		defer func() { producerDone <- recover() }()
		_, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		if acquireErr == nil {
			release()
		}
	}()
	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter decoded reservation callback")
	}

	waiterDone := make(chan error, 1)
	go func() {
		_, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		if acquireErr == nil {
			release()
		}
		waiterDone <- acquireErr
	}()
	deadline := time.After(time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[key]
		attached := call != nil && call.refs == 2
		resolver.mu.Unlock()
		if attached {
			break
		}
		select {
		case <-deadline:
			t.Fatal("waiter did not attach to producer")
		case <-time.After(time.Millisecond):
		}
	}
	close(allowPanic)

	select {
	case got := <-producerDone:
		if got != "decoded reservation panic after close" {
			t.Fatalf("producer panic = %v, want decoded reservation panic after close", got)
		}
	case <-time.After(time.Second):
		t.Fatal("producer did not propagate reservation panic")
	}
	select {
	case got := <-waiterDone:
		if got == nil || !strings.Contains(got.Error(), "decode panicked") {
			t.Fatalf("waiter error = %v, want decoded stream panic error", got)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter remained blocked after reservation panic")
	}
	if closeCalls != 1 {
		t.Fatalf("resolver Close calls from reservation callback = %d, want 1", closeCalls)
	}

	resolver.mu.Lock()
	closed := resolver.closed
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if !closed {
		t.Fatal("reservation callback did not close the resolver")
	}
	if remainingCalls != 0 {
		t.Fatalf("decoded in-flight calls after reservation panic = %d, want 0", remainingCalls)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	remainingBudget := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingBudget != 0 {
		t.Fatalf("decoded byte budget after reservation panic = %d, want 0", remainingBudget)
	}
}

func TestDecodedObjectStreamReleasePanicAfterReentrantCloseIsNotRetried(t *testing.T) {
	var resolver *ObjectResolver
	var releaseCalls int
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			return func() {
				releaseCalls++
				if closeErr := resolver.Close(); closeErr != nil {
					panic(closeErr)
				}
				panic("decoded release panic after close")
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, release, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 27}, Stream{Data: []byte("5 0 42")})
	if err != nil {
		t.Fatal(err)
	}

	func() {
		defer func() {
			if got := recover(); got != "decoded release panic after close" {
				t.Fatalf("release panic = %v, want decoded release panic after close", got)
			}
		}()
		release()
	}()
	// sync.Once must mark the release complete even when the callback panics.
	// A repeated lease release must not retry the parent callback.
	release()
	if releaseCalls != 1 {
		t.Fatalf("external release callback calls = %d, want 1", releaseCalls)
	}

	resolver.mu.Lock()
	closed := resolver.closed
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if !closed {
		t.Fatal("release callback did not close the resolver")
	}
	if remainingCalls != 0 {
		t.Fatalf("decoded in-flight calls after release panic = %d, want 0", remainingCalls)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	remainingBudget := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingBudget != 0 {
		t.Fatalf("decoded byte budget after release panic = %d, want 0", remainingBudget)
	}
}

func TestDecodedObjectStreamReleasePanicReturnsLocalBudget(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			return func() { panic("decoded release panic") }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, release, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 10}, Stream{Data: []byte("5 0 42")})
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if got := recover(); got != "decoded release panic" {
				t.Fatalf("release panic = %v, want decoded release panic", got)
			}
		}()
		release()
	}()
	resolver.decodedObjectStreamBudget.mu.Lock()
	remainingBudget := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingBudget != 0 {
		t.Fatalf("decoded byte budget after release panic = %d, want 0", remainingBudget)
	}
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remainingCalls != 0 {
		t.Fatalf("decoded in-flight calls after release panic = %d, want 0", remainingCalls)
	}
}

func TestObjectResolverReadReservationFailureReleasesSlotAndRetries(t *testing.T) {
	data := []byte("0123456789abcdef0123456789abcdef")
	var (
		mu           sync.Mutex
		reserveCalls int
		releaseCalls int
	)
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
		InitialReadBytes:       32,
		MaxConcurrentReadBytes: 32,
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			mu.Lock()
			defer mu.Unlock()
			reserveCalls++
			if reserveCalls == 1 {
				return nil, fmt.Errorf("parent read budget exhausted")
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

	_, _, readErr, release := resolver.readAtWindowContext(context.Background(), 32, 0, true)
	if readErr == nil || !strings.Contains(readErr.Error(), "parent read budget exhausted") {
		t.Fatalf("first source read error = %v, want parent read budget error", readErr)
	}
	release()
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("local reservations after parent budget failure = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
	mu.Lock()
	gotReserveCalls, gotReleaseCalls := reserveCalls, releaseCalls
	mu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 0 {
		t.Fatalf("external reservations after failure = %d/%d, want 1/0", gotReserveCalls, gotReleaseCalls)
	}

	got, n, readErr, release := resolver.readAtWindowContext(context.Background(), 32, 0, true)
	if readErr != nil {
		t.Fatalf("source read after parent budget recovery: %v", readErr)
	}
	if n != len(data) || !bytes.Equal(got, data) {
		t.Fatalf("retried source read = (%d bytes, %q), want (%d bytes, %q)", n, got, len(data), data)
	}
	resolver.readBudget.mu.Lock()
	used = resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 32 || len(resolver.readSlots) != 1 {
		t.Fatalf("local reservations during retried read = (%d bytes, %d slots), want (32, 1)", used, len(resolver.readSlots))
	}
	release()
	resolver.readBudget.mu.Lock()
	used = resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("local reservations after retried read release = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
	mu.Lock()
	gotReserveCalls, gotReleaseCalls = reserveCalls, releaseCalls
	mu.Unlock()
	if gotReserveCalls != 2 || gotReleaseCalls != 1 {
		t.Fatalf("external reservations after retry = %d/%d, want 2/1", gotReserveCalls, gotReleaseCalls)
	}
}

func TestObjectResolverPartialReaderAtErrorRetainsReadLeaseUntilRelease(t *testing.T) {
	readErr := errors.New("partial source read failed")
	data := []byte("partial!")
	reserveCalls, releaseCalls := 0, 0
	resolver, err := NewObjectResolver(dataAndErrorReaderAt{data: data, err: readErr}, 32, XRefTable{}, ResolverOptions{
		InitialReadBytes:       32,
		MaxConcurrentReadBytes: 32,
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			reserveCalls++
			return func() { releaseCalls++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	got, n, gotErr, release := resolver.readAtWindowContext(context.Background(), 32, 0, true)
	if !errors.Is(gotErr, readErr) {
		t.Fatalf("partial ReaderAt error = %v, want %v", gotErr, readErr)
	}
	if n != len(data) || !bytes.Equal(got[:n], data) {
		t.Fatalf("partial ReaderAt result = (%d, %q), want (%d, %q)", n, got[:n], len(data), data)
	}
	if release == nil {
		t.Fatal("partial read returned a nil release callback")
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 32 || len(resolver.readSlots) != 1 {
		t.Fatalf("local reservations before release = (%d bytes, %d slots), want (32, 1)", used, len(resolver.readSlots))
	}
	if reserveCalls != 1 || releaseCalls != 0 {
		t.Fatalf("external reservations before release = %d/%d, want 1/0", reserveCalls, releaseCalls)
	}

	release()
	resolver.readBudget.mu.Lock()
	used = resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("local reservations after release = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
	if reserveCalls != 1 || releaseCalls != 1 {
		t.Fatalf("external reservations after release = %d/%d, want 1/1", reserveCalls, releaseCalls)
	}
}

func TestObjectResolverPartialReaderAtErrorKeepsSlotUntilLeaseRelease(t *testing.T) {
	readErr := errors.New("partial source read failed")
	reserveCalls, releaseCalls := 0, 0
	resolver, err := NewObjectResolver(dataAndErrorReaderAt{data: []byte("partial!"), err: readErr}, 32, XRefTable{}, ResolverOptions{
		InitialReadBytes:       32,
		MaxConcurrentReadBytes: 32,
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			reserveCalls++
			return func() { releaseCalls++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, _, firstErr, releaseFirst := resolver.readAtWindowContext(context.Background(), 32, 0, true)
	if !errors.Is(firstErr, readErr) {
		t.Fatalf("first partial ReaderAt error = %v, want %v", firstErr, readErr)
	}

	// Probe the occupied slot without scheduling a goroutine or relying on a
	// timing window: a non-waiting read must fail before reserving parent bytes.
	_, n, blockedErr, releaseBlocked := resolver.readAtWindowContext(context.Background(), 32, 0, false)
	if blockedErr == nil || !strings.Contains(blockedErr.Error(), "cannot acquire a concurrent read slot") {
		releaseBlocked()
		t.Fatalf("read with retained partial-read lease = (%d, %v), want concurrent-slot rejection", n, blockedErr)
	}
	releaseBlocked()
	if reserveCalls != 1 || releaseCalls != 0 {
		t.Fatalf("external reservations while first lease retained = %d/%d, want 1/0", reserveCalls, releaseCalls)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 32 || len(resolver.readSlots) != 1 {
		t.Fatalf("local reservations while first lease retained = (%d bytes, %d slots), want (32, 1)", used, len(resolver.readSlots))
	}

	releaseFirst()
	_, _, secondErr, releaseSecond := resolver.readAtWindowContext(context.Background(), 32, 0, true)
	if !errors.Is(secondErr, readErr) {
		t.Fatalf("second partial ReaderAt error = %v, want %v", secondErr, readErr)
	}
	if releaseSecond == nil {
		t.Fatal("second partial read returned a nil release callback")
	}
	releaseSecond()

	if reserveCalls != 2 || releaseCalls != 2 {
		t.Fatalf("external reservations after both leases released = %d/%d, want 2/2", reserveCalls, releaseCalls)
	}
	resolver.readBudget.mu.Lock()
	used = resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("local reservations after both leases released = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
}

func TestObjectResolverNormalizesShortReaderAtWithoutError(t *testing.T) {
	data := []byte("short")
	reserveCalls, releaseCalls := 0, 0
	resolver, err := NewObjectResolver(shortReadWithoutErrorReaderAt{data: data}, 32, XRefTable{}, ResolverOptions{
		InitialReadBytes:       32,
		MaxConcurrentReadBytes: 32,
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			reserveCalls++
			return func() { releaseCalls++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	got, n, readErr, release := resolver.readAtWindowContext(context.Background(), 32, 0, true)
	if !errors.Is(readErr, io.ErrUnexpectedEOF) {
		t.Fatalf("short ReaderAt error = %v, want io.ErrUnexpectedEOF", readErr)
	}
	if n != len(data) || !bytes.Equal(got[:n], data) {
		t.Fatalf("short ReaderAt result = (%d, %q), want (%d, %q)", n, got[:n], len(data), data)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 32 || len(resolver.readSlots) != 1 {
		t.Fatalf("reservations before release = (%d bytes, %d slots), want (32, 1)", used, len(resolver.readSlots))
	}
	if reserveCalls != 1 || releaseCalls != 0 {
		t.Fatalf("external reservations before release = %d/%d, want 1/0", reserveCalls, releaseCalls)
	}

	release()
	resolver.readBudget.mu.Lock()
	used = resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("reservations after release = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
	if reserveCalls != 1 || releaseCalls != 1 {
		t.Fatalf("external reservations after release = %d/%d, want 1/1", reserveCalls, releaseCalls)
	}
}

func TestObjectResolverRejectsInvalidReaderAtByteCount(t *testing.T) {
	tests := []struct {
		name string
		n    int
	}{
		{name: "negative count", n: -1},
		{name: "count exceeds buffer", n: 33},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reserveCalls, releaseCalls := 0, 0
			resolver, err := NewObjectResolver(invalidReadCountReaderAt{n: tc.n}, 32, XRefTable{}, ResolverOptions{
				InitialReadBytes:       32,
				MaxConcurrentReadBytes: 32,
				MaxConcurrentReads:     1,
				ReserveReadBytes: func(int64) (func(), error) {
					reserveCalls++
					return func() { releaseCalls++ }, nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}

			data, n, readErr, release := resolver.readAtWindowContext(context.Background(), 32, 0, true)
			if readErr == nil || !strings.Contains(readErr.Error(), "ReaderAt returned invalid byte count") {
				t.Fatalf("invalid ReaderAt count error = %v, want explicit byte-count error", readErr)
			}
			if data != nil || n != 0 {
				t.Fatalf("invalid ReaderAt result = (%d, %v), want (0, nil)", n, data)
			}
			if release == nil {
				t.Fatal("invalid ReaderAt result returned a nil release callback")
			}
			resolver.readBudget.mu.Lock()
			used := resolver.readBudget.used
			resolver.readBudget.mu.Unlock()
			if used != 32 || len(resolver.readSlots) != 1 {
				t.Fatalf("reservations before release = (%d bytes, %d slots), want (32, 1)", used, len(resolver.readSlots))
			}
			if reserveCalls != 1 || releaseCalls != 0 {
				t.Fatalf("external reservations before release = %d/%d, want 1/0", reserveCalls, releaseCalls)
			}

			release()
			release()
			resolver.readBudget.mu.Lock()
			used = resolver.readBudget.used
			resolver.readBudget.mu.Unlock()
			if used != 0 || len(resolver.readSlots) != 0 {
				t.Fatalf("reservations after release = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
			}
			if reserveCalls != 1 || releaseCalls != 1 {
				t.Fatalf("external reservations after release = %d/%d, want 1/1", reserveCalls, releaseCalls)
			}
		})
	}
}

func TestObjectResolverCanceledDuringReaderAtReleasesReadLease(t *testing.T) {
	data := []byte("0123456789abcdef0123456789abcdef")
	reader := &blockingReaderAt{started: make(chan struct{}, 1), release: make(chan struct{}), data: data}
	reserveCalls, releaseCalls := 0, 0
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{}, ResolverOptions{
		InitialReadBytes:       32,
		MaxConcurrentReadBytes: 32,
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			reserveCalls++
			return func() { releaseCalls++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type readResult struct {
		n       int
		err     error
		release func()
	}
	result := make(chan readResult, 1)
	go func() {
		_, n, readErr, release := resolver.readAtWindowContext(ctx, 32, 0, true)
		result <- readResult{n: n, err: readErr, release: release}
	}()
	select {
	case <-reader.started:
	case <-time.After(2 * time.Second):
		t.Fatal("source read did not enter ReaderAt")
	}
	cancel()
	select {
	case got := <-result:
		t.Fatalf("read returned before blocked ReaderAt was released: n=%d err=%v", got.n, got.err)
	case <-time.After(20 * time.Millisecond):
	}
	close(reader.release)
	var got readResult
	select {
	case got = <-result:
	case <-time.After(2 * time.Second):
		t.Fatal("source read did not finish after ReaderAt was released")
	}
	if !errors.Is(got.err, context.Canceled) {
		t.Fatalf("read error after cancellation during ReaderAt = %v, want context.Canceled", got.err)
	}
	if got.n != len(data) {
		t.Fatalf("ReaderAt byte count = %d, want %d", got.n, len(data))
	}
	if got.release == nil {
		t.Fatal("canceled read returned a nil release callback")
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 32 || len(resolver.readSlots) != 1 {
		t.Fatalf("local reservations before canceled-read release = (%d bytes, %d slots), want (32, 1)", used, len(resolver.readSlots))
	}
	if reserveCalls != 1 || releaseCalls != 0 {
		t.Fatalf("external reservations before canceled-read release = %d/%d, want 1/0", reserveCalls, releaseCalls)
	}
	got.release()
	resolver.readBudget.mu.Lock()
	used = resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("local reservations after canceled-read release = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
	if reserveCalls != 1 || releaseCalls != 1 {
		t.Fatalf("external reservations after canceled-read release = %d/%d, want 1/1", reserveCalls, releaseCalls)
	}
}

func TestObjectResolverCloseDuringExternalReadReservationPreservesAdmittedLease(t *testing.T) {
	data := []byte("source")
	reserveEntered := make(chan struct{})
	allowReserve := make(chan struct{})
	var callbackMu sync.Mutex
	reserveCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
		InitialReadBytes:       int64(len(data)),
		MaxObjectBytes:         int64(len(data)),
		MaxConcurrentReadBytes: int64(len(data)),
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reserveCalls++
			callbackMu.Unlock()
			close(reserveEntered)
			<-allowReserve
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

	type readResult struct {
		data    []byte
		n       int
		err     error
		release func()
	}
	done := make(chan readResult, 1)
	go func() {
		read, n, readErr, release := resolver.readAtWindowContext(context.Background(), int64(len(data)), 0, true)
		done <- readResult{data: read, n: n, err: readErr, release: release}
	}()
	select {
	case <-reserveEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("source read did not enter external reservation callback")
	}

	if err := resolver.Close(); err != nil {
		t.Fatalf("Close during external source-read reservation: %v", err)
	}
	close(allowReserve)

	var got readResult
	select {
	case got = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("admitted source read did not finish after Close")
	}
	if got.err != nil {
		t.Fatalf("source read after concurrent Close: %v", got.err)
	}
	if got.n != len(data) || !bytes.Equal(got.data[:got.n], data) {
		t.Fatalf("source read result = (%d, %q), want (%d, %q)", got.n, got.data[:got.n], len(data), data)
	}
	if got.release == nil {
		t.Fatal("successful source read returned a nil release callback")
	}

	callbackMu.Lock()
	gotReserveCalls, gotReleaseCalls := reserveCalls, releaseCalls
	callbackMu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 0 {
		t.Fatalf("external source reservation callbacks before lease release = (%d reserve, %d release), want (1, 0)", gotReserveCalls, gotReleaseCalls)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != int64(len(data)) {
		t.Fatalf("source read budget while admitted lease is active = %d, want %d", used, len(data))
	}
	if slots := len(resolver.readSlots); slots != 1 {
		t.Fatalf("source read slots while admitted lease is active = %d, want 1", slots)
	}

	got.release()
	callbackMu.Lock()
	gotReleaseCalls = releaseCalls
	callbackMu.Unlock()
	if gotReleaseCalls != 1 {
		t.Fatalf("external source reservation release calls = %d, want 1", gotReleaseCalls)
	}
	resolver.readBudget.mu.Lock()
	used = resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("source read budget after admitted lease release = %d, want 0", used)
	}
	if slots := len(resolver.readSlots); slots != 0 {
		t.Fatalf("source read slots after admitted lease release = %d, want 0", slots)
	}
}

func TestObjectResolverConcurrentCloseCompletesDuringPanickingEvictionRelease(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj")
	offset1 := bytes.Index(data, []byte("1 0 obj"))
	offset2 := bytes.Index(data, []byte("2 0 obj"))
	firstReleaseEntered := make(chan struct{})
	allowFirstRelease := make(chan struct{})
	var mu sync.Mutex
	releaseCalls := []int{0, 0}
	reservations := 0
	active := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{
			1: {Kind: XRefInUse, Offset: uint64(offset1)},
			2: {Kind: XRefInUse, Offset: uint64(offset2)},
		},
	}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveCachedBytes: func(int64) (func(), error) {
			mu.Lock()
			reservations++
			reservation := reservations
			active++
			mu.Unlock()
			return func() {
				mu.Lock()
				releaseCalls[reservation-1]++
				active--
				mu.Unlock()
				if reservation == 1 {
					close(firstReleaseEntered)
					<-allowFirstRelease
					panic("eviction release failed")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, number := range []uint32{1} {
		if _, err := resolver.Resolve(Reference{ObjectNumber: number}); err != nil {
			t.Fatalf("resolve object %d: %v", number, err)
		}
	}
	evictionDone := make(chan any, 1)
	go func() {
		defer func() { evictionDone <- recover() }()
		_, _ = resolver.Resolve(Reference{ObjectNumber: 2})
	}()
	select {
	case <-firstReleaseEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("eviction did not enter first lease release callback")
	}

	closeDone := make(chan error, 1)
	go func() { closeDone <- resolver.Close() }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close during blocked eviction release: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close waited for an external eviction release callback")
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after concurrent Close = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	mu.Lock()
	gotCalls := append([]int(nil), releaseCalls...)
	gotActive := active
	mu.Unlock()
	if gotCalls[0] != 1 || gotCalls[1] != 1 || gotActive != 0 {
		t.Fatalf("lease state while eviction callback is blocked: releases=%v active=%d, want [1 1] and 0", gotCalls, gotActive)
	}

	close(allowFirstRelease)
	select {
	case recovered := <-evictionDone:
		if recovered != "eviction release failed" {
			t.Fatalf("eviction panic = %v, want eviction release failed", recovered)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("eviction did not finish after release callback was unblocked")
	}
	mu.Lock()
	gotCalls = append([]int(nil), releaseCalls...)
	gotActive = active
	mu.Unlock()
	if gotCalls[0] != 1 || gotCalls[1] != 1 || gotActive != 0 {
		t.Fatalf("final lease state: releases=%v active=%d, want [1 1] and 0", gotCalls, gotActive)
	}
}

func TestObjectResolverEvictionReleaseCallbackCanCloseResolver(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj")
	offset1 := uint64(bytes.Index(data, []byte("1 0 obj")))
	offset2 := uint64(bytes.Index(data, []byte("2 0 obj")))
	var resolver *ObjectResolver
	var closeErr error
	var mu sync.Mutex
	reservations := 0
	releases := []int{0, 0}
	active := 0
	var err error
	resolver, err = NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: offset1},
		2: {Kind: XRefInUse, Offset: offset2},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveCachedBytes: func(int64) (func(), error) {
			mu.Lock()
			reservations++
			lease := reservations
			active++
			mu.Unlock()
			return func() {
				mu.Lock()
				releases[lease-1]++
				active--
				mu.Unlock()
				if lease == 1 {
					closeErr = resolver.Close()
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("resolve first object: %v", err)
	}

	type resolveResult struct {
		object IndirectObject
		err    error
	}
	done := make(chan resolveResult, 1)
	go func() {
		object, resolveErr := resolver.Resolve(Reference{ObjectNumber: 2})
		done <- resolveResult{object: object, err: resolveErr}
	}()
	var second IndirectObject
	select {
	case got := <-done:
		second = got.object
		err = got.err
	case <-time.After(time.Second):
		t.Fatal("Resolve deadlocked when eviction callback closed the resolver")
	}
	if err != nil || second.Value != (Null{}) {
		t.Fatalf("outer resolve object 2 = (%#v, %v), want null and nil", second.Value, err)
	}
	if closeErr != nil {
		t.Fatalf("reentrant Close from eviction callback: %v", closeErr)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after callback Close = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); !errors.Is(err, ErrObjectResolverClosed) {
		t.Fatalf("Resolve after callback Close error = %v, want ErrObjectResolverClosed", err)
	}

	mu.Lock()
	gotActive := active
	gotReleases := append([]int(nil), releases...)
	gotReservations := reservations
	mu.Unlock()
	if gotActive != 0 || gotReservations != 2 || gotReleases[0] != 1 || gotReleases[1] != 1 {
		t.Fatalf("lease state after callback Close: active=%d reservations=%d releases=%v, want 0, 2, [1 1]", gotActive, gotReservations, gotReleases)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
	mu.Lock()
	gotActive = active
	gotReleases = append([]int(nil), releases...)
	mu.Unlock()
	if gotActive != 0 || gotReleases[0] != 1 || gotReleases[1] != 1 {
		t.Fatalf("lease state after repeated Close: active=%d releases=%v, want 0 and [1 1]", gotActive, gotReleases)
	}
}

func TestObjectResolverEvictionReleaseCallbackCanReResolveEvictedObject(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj")
	offset1 := uint64(bytes.Index(data, []byte("1 0 obj")))
	offset2 := uint64(bytes.Index(data, []byte("2 0 obj")))
	var resolver *ObjectResolver
	var nestedObject IndirectObject
	var nestedErr error
	var nestedOnce sync.Once
	var mu sync.Mutex
	reservations := 0
	releases := []int{0, 0, 0}
	active := 0
	var err error
	resolver, err = NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: offset1},
		2: {Kind: XRefInUse, Offset: offset2},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveCachedBytes: func(int64) (func(), error) {
			mu.Lock()
			reservations++
			lease := reservations
			active++
			mu.Unlock()
			return func() {
				mu.Lock()
				releases[lease-1]++
				active--
				mu.Unlock()
				if lease == 1 {
					nestedOnce.Do(func() {
						// The evicted key is no longer cached. Re-entering
						// Resolve for it must safely create a fresh entry.
						nestedObject, nestedErr = resolver.Resolve(Reference{ObjectNumber: 1})
					})
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("resolve first object: %v", err)
	}

	type resolveResult struct {
		object IndirectObject
		err    error
	}
	outerDone := make(chan resolveResult, 1)
	go func() {
		object, resolveErr := resolver.Resolve(Reference{ObjectNumber: 2})
		outerDone <- resolveResult{object: object, err: resolveErr}
	}()
	var outerObject IndirectObject
	select {
	case got := <-outerDone:
		outerObject = got.object
		err = got.err
	case <-time.After(time.Second):
		t.Fatal("Resolve deadlocked while callback re-resolved its evicted key")
	}
	if err != nil || outerObject.Value != (Null{}) {
		t.Fatalf("outer resolve object 2 = (%#v, %v), want null and nil", outerObject.Value, err)
	}
	if nestedErr != nil || nestedObject.Value != (Null{}) {
		t.Fatalf("nested re-resolve object 1 = (%#v, %v), want null and nil", nestedObject.Value, nestedErr)
	}
	if resolver.CachedObjects() != 1 || resolver.CachedBytes() <= 0 {
		t.Fatalf("cache after re-resolve = (%d objects, %d bytes), want one retained object", resolver.CachedObjects(), resolver.CachedBytes())
	}

	mu.Lock()
	gotActive := active
	gotReleases := append([]int(nil), releases...)
	gotReservations := reservations
	mu.Unlock()
	if gotActive != 1 || gotReservations != 3 || gotReleases[0] != 1 || gotReleases[1] != 1 || gotReleases[2] != 0 {
		t.Fatalf("lease state after re-resolve: active=%d reservations=%d releases=%v, want 1, 3, [1 1 0]", gotActive, gotReservations, gotReleases)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close after re-resolve: %v", err)
	}
	mu.Lock()
	gotActive = active
	gotReleases = append([]int(nil), releases...)
	mu.Unlock()
	if gotActive != 0 || gotReleases[0] != 1 || gotReleases[1] != 1 || gotReleases[2] != 1 {
		t.Fatalf("lease state after Close: active=%d releases=%v, want 0 and [1 1 1]", gotActive, gotReleases)
	}
}

func TestObjectResolverEvictionReleaseCallbackCanReenterResolve(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj\n3 0 obj null endobj")
	offsets := []uint64{
		uint64(bytes.Index(data, []byte("1 0 obj"))),
		uint64(bytes.Index(data, []byte("2 0 obj"))),
		uint64(bytes.Index(data, []byte("3 0 obj"))),
	}
	var resolver *ObjectResolver
	var nestedObject IndirectObject
	var nestedErr error
	var mu sync.Mutex
	reservations := 0
	releases := []int{0, 0, 0}
	active := 0
	var err error
	resolver, err = NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: offsets[0]},
		2: {Kind: XRefInUse, Offset: offsets[1]},
		3: {Kind: XRefInUse, Offset: offsets[2]},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveCachedBytes: func(int64) (func(), error) {
			mu.Lock()
			reservations++
			lease := reservations
			active++
			mu.Unlock()
			return func() {
				mu.Lock()
				releases[lease-1]++
				active--
				mu.Unlock()
				if lease == 1 {
					// The first eviction callback re-enters Resolve. With a
					// one-entry cache, this nested resolution evicts lease 2.
					nestedObject, nestedErr = resolver.Resolve(Reference{ObjectNumber: 3})
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	first, err := resolver.Resolve(Reference{ObjectNumber: 1})
	if err != nil || first.Value != (Null{}) {
		t.Fatalf("resolve first object = (%#v, %v), want null and nil", first.Value, err)
	}

	type outerResult struct {
		object IndirectObject
		err    error
	}
	outerDone := make(chan outerResult, 1)
	go func() {
		object, resolveErr := resolver.Resolve(Reference{ObjectNumber: 2})
		outerDone <- outerResult{object: object, err: resolveErr}
	}()
	var second IndirectObject
	select {
	case got := <-outerDone:
		second = got.object
		err = got.err
	case <-time.After(time.Second):
		t.Fatal("outer Resolve deadlocked in reentrant cache eviction callback")
	}
	if err != nil || second.Value != (Null{}) {
		t.Fatalf("outer resolve second object = (%#v, %v), want null and nil", second.Value, err)
	}
	if nestedErr != nil || nestedObject.Value != (Null{}) {
		t.Fatalf("nested resolve third object = (%#v, %v), want null and nil", nestedObject.Value, nestedErr)
	}
	if resolver.CachedObjects() != 1 || resolver.CachedBytes() <= 0 {
		t.Fatalf("cache after nested eviction = (%d objects, %d bytes), want one retained object", resolver.CachedObjects(), resolver.CachedBytes())
	}

	mu.Lock()
	gotActive := active
	gotReleases := append([]int(nil), releases...)
	gotReservations := reservations
	mu.Unlock()
	if gotActive != 1 || gotReservations != 3 || gotReleases[0] != 1 || gotReleases[1] != 1 || gotReleases[2] != 0 {
		t.Fatalf("lease state after nested Resolve: active=%d reservations=%d releases=%v, want 1, 3, [1 1 0]", gotActive, gotReservations, gotReleases)
	}

	if err := resolver.Close(); err != nil {
		t.Fatalf("Close after nested Resolve: %v", err)
	}
	mu.Lock()
	gotActive = active
	gotReleases = append([]int(nil), releases...)
	mu.Unlock()
	if gotActive != 0 || gotReleases[0] != 1 || gotReleases[1] != 1 || gotReleases[2] != 1 {
		t.Fatalf("lease state after Close: active=%d releases=%v, want 0 and [1 1 1]", gotActive, gotReleases)
	}
}

func TestObjectResolverEvictionReleasePanicKeepsNewCacheEntryAvailable(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj")
	offset1 := bytes.Index(data, []byte("1 0 obj"))
	offset2 := bytes.Index(data, []byte("2 0 obj"))
	releaseEntered := make(chan struct{})
	allowRelease := make(chan struct{})
	var releaseOnce sync.Once
	var mu sync.Mutex
	reservations := 0
	releases := []int{0, 0}
	active := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(offset1)},
		2: {Kind: XRefInUse, Offset: uint64(offset2)},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveCachedBytes: func(int64) (func(), error) {
			mu.Lock()
			reservations++
			lease := reservations
			active++
			mu.Unlock()
			return func() {
				if lease == 1 {
					releaseOnce.Do(func() { close(releaseEntered) })
					<-allowRelease
				}
				mu.Lock()
				releases[lease-1]++
				active--
				mu.Unlock()
				if lease == 1 {
					panic("evicted cache lease release failed")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("resolve first object: %v", err)
	}

	type resolveResult struct {
		object     IndirectObject
		err        error
		panicValue any
	}
	producerDone := make(chan resolveResult, 1)
	go func() {
		result := resolveResult{}
		func() {
			defer func() { result.panicValue = recover() }()
			result.object, result.err = resolver.Resolve(Reference{ObjectNumber: 2})
		}()
		producerDone <- result
	}()
	select {
	case <-releaseEntered:
	case <-time.After(time.Second):
		t.Fatal("eviction did not enter the first lease release callback")
	}

	// The new cache entry and its completed in-flight result must be visible
	// before the detached external eviction callback is allowed to finish.
	waiterDone := make(chan resolveResult, 1)
	go func() {
		object, resolveErr := resolver.Resolve(Reference{ObjectNumber: 2})
		waiterDone <- resolveResult{object: object, err: resolveErr}
	}()
	select {
	case got := <-waiterDone:
		if got.err != nil {
			t.Fatalf("cache hit while eviction release is blocked: %v", got.err)
		}
		if got.object.Value != (Null{}) {
			t.Fatalf("cached object while eviction release is blocked = %#v, want null", got.object.Value)
		}
	case <-time.After(time.Second):
		t.Fatal("Resolve blocked behind the external eviction release callback")
	}
	if resolver.CachedObjects() != 1 || resolver.CachedBytes() <= 0 {
		t.Fatalf("cache while eviction release is blocked = (%d objects, %d bytes), want new entry retained", resolver.CachedObjects(), resolver.CachedBytes())
	}

	close(allowRelease)
	select {
	case got := <-producerDone:
		if got.panicValue != "evicted cache lease release failed" {
			t.Fatalf("producer Resolve panic = %v, want eviction release panic", got.panicValue)
		}
		if got.err != nil {
			t.Fatalf("producer Resolve error = %v, want panic rather than error", got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("producer Resolve did not finish after eviction callback was unblocked")
	}

	mu.Lock()
	gotActive := active
	gotReleases := append([]int(nil), releases...)
	gotReservations := reservations
	mu.Unlock()
	if gotActive != 1 || gotReservations != 2 || gotReleases[0] != 1 || gotReleases[1] != 0 {
		t.Fatalf("lease state after eviction panic: active=%d reservations=%d releases=%v, want 1, 2, [1 0]", gotActive, gotReservations, gotReleases)
	}
	if resolver.CachedObjects() != 1 || resolver.CachedBytes() <= 0 {
		t.Fatalf("cache after eviction panic = (%d objects, %d bytes), want new entry retained", resolver.CachedObjects(), resolver.CachedBytes())
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close after eviction release panic: %v", err)
	}
	mu.Lock()
	gotActive = active
	gotReleases = append([]int(nil), releases...)
	mu.Unlock()
	if gotActive != 0 || gotReleases[0] != 1 || gotReleases[1] != 1 {
		t.Fatalf("lease state after Close: active=%d releases=%v, want 0 and [1 1]", gotActive, gotReleases)
	}
}

func TestObjectResolverEvictionReleasePanicStillReleasesAllLeases(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj\n3 0 obj (" + strings.Repeat("a", 60) + ") endobj")
	offsets := []uint64{
		uint64(bytes.Index(data, []byte("1 0 obj"))),
		uint64(bytes.Index(data, []byte("2 0 obj"))),
		uint64(bytes.Index(data, []byte("3 0 obj"))),
	}
	var mu sync.Mutex
	reservations := 0
	active := 0
	releases := []int{0, 0, 0}
	resolver, err := NewObjectResolver(bytes.NewReader([]byte(data)), int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{
			1: {Kind: XRefInUse, Offset: offsets[0]},
			2: {Kind: XRefInUse, Offset: offsets[1]},
			3: {Kind: XRefInUse, Offset: offsets[2]},
		},
	}, ResolverOptions{
		MaxCachedObjects: 3,
		MaxCachedBytes:   400,
		ReserveCachedBytes: func(int64) (func(), error) {
			mu.Lock()
			reservations++
			lease := reservations
			active++
			mu.Unlock()
			return func() {
				mu.Lock()
				releases[lease-1]++
				active--
				mu.Unlock()
				if lease == 1 {
					panic("first eviction release failed")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, number := range []uint32{1, 2} {
		if _, err := resolver.Resolve(Reference{ObjectNumber: number}); err != nil {
			t.Fatalf("resolve object %d: %v", number, err)
		}
	}
	if resolver.CachedObjects() != 2 {
		t.Fatalf("cached objects before multi-entry eviction = %d, want 2", resolver.CachedObjects())
	}

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _ = resolver.Resolve(Reference{ObjectNumber: 3})
	}()
	if recovered != "first eviction release failed" {
		t.Fatalf("Resolve panic = %v, want first eviction release panic", recovered)
	}

	mu.Lock()
	gotActive := active
	gotReleases := append([]int(nil), releases...)
	gotReservations := reservations
	mu.Unlock()
	if gotActive != 1 || gotReleases[0] != 1 || gotReleases[1] != 1 || gotReservations != 3 {
		t.Fatalf("lease state after eviction panic: active=%d releases=%v reservations=%d, want 1, [1 1 0], 3", gotActive, gotReleases, gotReservations)
	}
	if resolver.CachedObjects() != 1 || resolver.CachedBytes() <= 0 {
		t.Fatalf("cache after eviction panic = (%d objects, %d bytes), want only new object retained", resolver.CachedObjects(), resolver.CachedBytes())
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 3}); err != nil {
		t.Fatalf("resolve newly cached object after eviction release panic: %v", err)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close after eviction release panic: %v", err)
	}
	mu.Lock()
	gotActive = active
	gotReleases = append([]int(nil), releases...)
	mu.Unlock()
	if gotActive != 0 || gotReleases[0] != 1 || gotReleases[1] != 1 || gotReleases[2] != 1 {
		t.Fatalf("lease state after Close: active=%d releases=%v, want 0 and [1 1 1]", gotActive, gotReleases)
	}
}

func TestObjectResolverConcurrentCloseDoesNotWaitForCacheReleaseCallback(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	releaseEntered := make(chan struct{})
	allowRelease := make(chan struct{})
	var releaseOnce sync.Once
	var callbackMu sync.Mutex
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{1: {Kind: XRefInUse, Offset: 0}},
	}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			return func() {
				callbackMu.Lock()
				releaseCalls++
				callbackMu.Unlock()
				releaseOnce.Do(func() { close(releaseEntered) })
				<-allowRelease
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("resolve cacheable object: %v", err)
	}

	firstCloseDone := make(chan error, 1)
	go func() { firstCloseDone <- resolver.Close() }()
	select {
	case <-releaseEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("first Close did not enter the external cache release callback")
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache while external release is blocked = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}

	secondCloseDone := make(chan error, 1)
	go func() { secondCloseDone <- resolver.Close() }()
	select {
	case err := <-secondCloseDone:
		if err != nil {
			t.Fatalf("concurrent second Close: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("concurrent Close waited for an external cache release callback")
	}
	callbackMu.Lock()
	gotReleaseCalls := releaseCalls
	callbackMu.Unlock()
	if gotReleaseCalls != 1 {
		t.Fatalf("external cache release callback calls while blocked = %d, want 1", gotReleaseCalls)
	}

	close(allowRelease)
	select {
	case err := <-firstCloseDone:
		if err != nil {
			t.Fatalf("first Close after release callback: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first Close did not finish after external release callback returned")
	}
	callbackMu.Lock()
	gotReleaseCalls = releaseCalls
	callbackMu.Unlock()
	if gotReleaseCalls != 1 {
		t.Fatalf("external cache release callback calls after both Close calls = %d, want exactly 1", gotReleaseCalls)
	}
}

func TestObjectResolverCacheReleaseCallbackCanReenterClose(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	var resolver *ObjectResolver
	var releaseCalls int
	var nestedCloseErr error
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{1: {Kind: XRefInUse, Offset: 0}},
	}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			return func() {
				releaseCalls++
				nestedCloseErr = resolver.Close()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("resolve cacheable object: %v", err)
	}
	if resolver.CachedObjects() != 1 {
		t.Fatalf("cached objects before Close = %d, want 1", resolver.CachedObjects())
	}

	closeDone := make(chan error, 1)
	go func() { closeDone <- resolver.Close() }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("outer Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close deadlocked when its cache release callback re-entered Close")
	}
	if nestedCloseErr != nil {
		t.Fatalf("reentrant Close from cache release callback: %v", nestedCloseErr)
	}
	if releaseCalls != 1 {
		t.Fatalf("cache lease release calls = %d, want exactly 1", releaseCalls)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after reentrant Close = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
	if releaseCalls != 1 {
		t.Fatalf("cache lease release calls after repeated Close = %d, want 1", releaseCalls)
	}
}

func TestObjectResolverCloseDoesNotWaitForExternalReadLeaseRelease(t *testing.T) {
	data := []byte("source")
	callbackEntered := make(chan struct{})
	allowCallbackReturn := make(chan struct{})
	var unblockOnce sync.Once
	unblockCallback := func() {
		unblockOnce.Do(func() { close(allowCallbackReturn) })
	}
	defer unblockCallback()

	var callbackMu sync.Mutex
	reserveCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
		InitialReadBytes:       int64(len(data)),
		MaxObjectBytes:         int64(len(data)),
		MaxConcurrentReadBytes: int64(len(data)),
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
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

	got, n, readErr, release := resolver.readAtWindowContext(context.Background(), int64(len(data)), 0, true)
	if readErr != nil {
		t.Fatalf("read source window: %v", readErr)
	}
	if n != len(data) || !bytes.Equal(got[:n], data) {
		t.Fatalf("read result = (%d, %q), want (%d, %q)", n, got[:n], len(data), data)
	}

	releaseDone := make(chan struct{})
	go func() {
		release()
		close(releaseDone)
	}()
	select {
	case <-callbackEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("external read-lease release callback did not start")
	}

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- resolver.Close()
	}()
	select {
	case closeErr := <-closeDone:
		if closeErr != nil {
			t.Fatalf("Close while external read-lease release callback is blocked: %v", closeErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Resolver.Close blocked behind the external read-lease release callback")
	}

	unblockCallback()
	select {
	case <-releaseDone:
	case <-time.After(5 * time.Second):
		t.Fatal("read-lease release did not finish after unblocking the external callback")
	}

	callbackMu.Lock()
	gotReserveCalls, gotReleaseCalls := reserveCalls, releaseCalls
	callbackMu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 1 {
		t.Fatalf("external read reservation callbacks = (%d reserve, %d release), want (1, 1)", gotReserveCalls, gotReleaseCalls)
	}
	resolver.readBudget.mu.Lock()
	remainingBudget := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if remainingBudget != 0 {
		t.Fatalf("source read budget after Close/release = %d, want 0", remainingBudget)
	}
	if remainingSlots := len(resolver.readSlots); remainingSlots != 0 {
		t.Fatalf("source read slots after Close/release = %d, want 0", remainingSlots)
	}
}

func TestObjectResolverReadLeaseReleaseCallbackCanReenterResolver(t *testing.T) {
	data := []byte("1 0 obj 42 endobj")
	var resolver *ObjectResolver
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		InitialReadBytes: 64,
		MaxObjectBytes:   64,
		ReserveReadBytes: func(int64) (func(), error) {
			return func() {
				releaseCalls++
				_ = resolver.CachedObjects()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.Resolve(Reference{ObjectNumber: 1})
		done <- resolveErr
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("resolve with reentrant read release callback: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("read release callback re-entering resolver deadlocked")
	}
	if releaseCalls != 1 {
		t.Fatalf("read release callback calls = %d, want 1", releaseCalls)
	}
}

func TestObjectResolverCanceledProducerDoesNotPoisonActiveWaiter(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	readerStarted := make(chan struct{}, 1)
	allowFirstRead := make(chan struct{})
	var readMu sync.Mutex
	readCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readMu.Lock()
		readCalls++
		call := readCalls
		readMu.Unlock()
		if call == 1 {
			readerStarted <- struct{}{}
			<-allowFirstRead
		}
		return bytes.NewReader(data).ReadAt(p, off)
	})
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		InitialReadBytes:       64,
		MaxObjectBytes:         64,
		MaxConcurrentReadBytes: 64,
		MaxConcurrentReads:     1,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := Reference{ObjectNumber: 7}

	producerCtx, cancelProducer := context.WithCancel(context.Background())
	defer cancelProducer()
	producerDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(producerCtx, ref)
		producerDone <- resolveErr
	}()
	select {
	case <-readerStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter ReaderAt")
	}

	waiterCtx := &resolverWaiterContext{
		Context:   context.Background(),
		secondErr: make(chan struct{}),
	}
	waiterDone := make(chan error, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(waiterCtx, ref)
		if resolveErr == nil && object.Value != (Null{}) {
			resolveErr = fmt.Errorf("waiter resolved value %#v, want null", object.Value)
		}
		waiterDone <- resolveErr
	}()
	select {
	case <-waiterCtx.secondErr:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not reach the in-flight lookup")
	}

	cancelProducer()
	close(allowFirstRead)
	select {
	case err := <-producerDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("producer error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled producer did not finish")
	}
	select {
	case err := <-waiterDone:
		if err != nil {
			t.Fatalf("active waiter inherited producer cancellation: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("active waiter did not retry after producer cancellation")
	}

	readMu.Lock()
	gotReadCalls := readCalls
	readMu.Unlock()
	if gotReadCalls != 2 {
		t.Fatalf("ReaderAt calls = %d, want canceled producer read plus waiter retry", gotReadCalls)
	}
	if resolver.CachedObjects() != 1 {
		t.Fatalf("cached objects after waiter retry = %d, want 1", resolver.CachedObjects())
	}
	resolver.mu.Lock()
	inflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("in-flight resolutions after waiter retry = %d, want 0", inflight)
	}
}

func TestObjectResolverRepeatedProducerCancellationRetriesIteratively(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	firstReadStarted := make(chan struct{}, 1)
	secondReadStarted := make(chan struct{}, 1)
	allowFirstRead := make(chan struct{})
	allowSecondRead := make(chan struct{})
	var readMu sync.Mutex
	readCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readMu.Lock()
		readCalls++
		call := readCalls
		readMu.Unlock()
		switch call {
		case 1:
			firstReadStarted <- struct{}{}
			<-allowFirstRead
		case 2:
			secondReadStarted <- struct{}{}
			<-allowSecondRead
		}
		return bytes.NewReader(data).ReadAt(p, off)
	})
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		InitialReadBytes:       64,
		MaxObjectBytes:         64,
		MaxConcurrentReadBytes: 64,
		MaxConcurrentReads:     1,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := Reference{ObjectNumber: 7}

	firstCtx, cancelFirst := context.WithCancel(context.Background())
	defer cancelFirst()
	firstDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(firstCtx, ref)
		firstDone <- resolveErr
	}()
	select {
	case <-firstReadStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("first producer did not enter ReaderAt")
	}

	secondCtx, cancelSecond := context.WithCancel(context.Background())
	defer cancelSecond()
	secondWaiter := &resolverWaiterContext{Context: secondCtx, secondErr: make(chan struct{})}
	secondDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(secondWaiter, ref)
		secondDone <- resolveErr
	}()
	select {
	case <-secondWaiter.secondErr:
	case <-time.After(2 * time.Second):
		t.Fatal("second caller did not join the first in-flight resolution")
	}
	resolver.mu.Lock()
	resolver.mu.Unlock()

	cancelFirst()
	close(allowFirstRead)
	select {
	case err := <-firstDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("first producer error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first canceled producer did not finish")
	}
	select {
	case <-secondReadStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("second caller did not retry as producer")
	}

	thirdWaiter := &resolverWaiterContext{Context: context.Background(), secondErr: make(chan struct{})}
	thirdDone := make(chan error, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(thirdWaiter, ref)
		if resolveErr == nil && object.Value != (Null{}) {
			resolveErr = fmt.Errorf("third caller resolved value %#v, want null", object.Value)
		}
		thirdDone <- resolveErr
	}()
	select {
	case <-thirdWaiter.secondErr:
	case <-time.After(2 * time.Second):
		t.Fatal("third caller did not join the second in-flight resolution")
	}
	resolver.mu.Lock()
	resolver.mu.Unlock()

	cancelSecond()
	close(allowSecondRead)
	select {
	case err := <-secondDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("second producer error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second canceled producer did not finish")
	}
	select {
	case err := <-thirdDone:
		if err != nil {
			t.Fatalf("third caller did not survive repeated producer cancellation: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("third caller did not retry after second producer cancellation")
	}

	readMu.Lock()
	gotReadCalls := readCalls
	readMu.Unlock()
	if gotReadCalls != 3 {
		t.Fatalf("ReaderAt calls = %d, want 3 after two canceled producers and one successful retry", gotReadCalls)
	}
	if resolver.CachedObjects() != 1 {
		t.Fatalf("cached objects = %d, want 1", resolver.CachedObjects())
	}
	resolver.mu.Lock()
	inflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("in-flight resolutions = %d, want 0", inflight)
	}
}

func TestObjectResolverAdmittedWaiterRetriesAfterClose(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	firstReadStarted := make(chan struct{}, 1)
	allowFirstRead := make(chan struct{})
	var readMu sync.Mutex
	readCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readMu.Lock()
		readCalls++
		call := readCalls
		readMu.Unlock()
		if call == 1 {
			firstReadStarted <- struct{}{}
			<-allowFirstRead
		}
		return bytes.NewReader(data).ReadAt(p, off)
	})
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		InitialReadBytes:       64,
		MaxObjectBytes:         64,
		MaxConcurrentReadBytes: 64,
		MaxConcurrentReads:     1,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := Reference{ObjectNumber: 7}

	producerCtx, cancelProducer := context.WithCancel(context.Background())
	defer cancelProducer()
	producerDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(producerCtx, ref)
		producerDone <- resolveErr
	}()
	select {
	case <-firstReadStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter ReaderAt")
	}

	waiterCtx := &gatedErrContext{
		Context: context.Background(),
		blockAt: 3,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	var releaseFirstRead sync.Once
	releaseFirst := func() { releaseFirstRead.Do(func() { close(allowFirstRead) }) }
	var releaseWaiterGate sync.Once
	releaseWaiter := func() { releaseWaiterGate.Do(func() { close(waiterCtx.release) }) }
	t.Cleanup(func() {
		releaseFirst()
		releaseWaiter()
	})
	waiterDone := make(chan error, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(waiterCtx, ref)
		if resolveErr == nil && object.Value != (Null{}) {
			resolveErr = fmt.Errorf("waiter resolved value %#v, want null", object.Value)
		}
		waiterDone <- resolveErr
	}()
	// Err calls one and two are the waiter's admission checks. Its third
	// call occurs after the original producer completes and before retry.
	admissionDeadline := time.After(2 * time.Second)
	for {
		select {
		case <-admissionDeadline:
			t.Fatal("waiter did not complete its admission checks")
		default:
		}
		waiterCtx.mu.Lock()
		calls := waiterCtx.calls
		waiterCtx.mu.Unlock()
		if calls >= 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}

	cancelProducer()
	releaseFirst()
	select {
	case err := <-producerDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("producer error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled producer did not finish")
	}
	select {
	case <-waiterCtx.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not reach post-producer context check")
	}

	if err := resolver.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	releaseWaiter()
	select {
	case err := <-waiterDone:
		if err != nil {
			t.Fatalf("admitted waiter failed to retry after Close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("admitted waiter did not finish after Close")
	}

	readMu.Lock()
	gotReadCalls := readCalls
	readMu.Unlock()
	if gotReadCalls != 2 {
		t.Fatalf("ReaderAt calls = %d, want 2", gotReadCalls)
	}
	if resolver.CachedObjects() != 0 {
		t.Fatalf("cached objects after Close = %d, want 0", resolver.CachedObjects())
	}
	resolver.mu.Lock()
	inflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("in-flight resolutions = %d, want 0", inflight)
	}
}

func TestObjectResolverCanceledResolveDuringReaderAtDoesNotCacheAndRetries(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	readerStarted := make(chan struct{}, 1)
	allowReaderReturn := make(chan struct{})
	var readMu sync.Mutex
	readCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readMu.Lock()
		readCalls++
		call := readCalls
		readMu.Unlock()
		if call == 1 {
			readerStarted <- struct{}{}
			<-allowReaderReturn
		}
		return bytes.NewReader(data).ReadAt(p, off)
	})

	var reservationMu sync.Mutex
	reserveCalls, releaseCalls := 0, 0
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		InitialReadBytes:       64,
		MaxObjectBytes:         64,
		MaxConcurrentReadBytes: 64,
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			reservationMu.Lock()
			reserveCalls++
			reservationMu.Unlock()
			return func() {
				reservationMu.Lock()
				releaseCalls++
				reservationMu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resolveDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(ctx, Reference{ObjectNumber: 7})
		resolveDone <- resolveErr
	}()
	select {
	case <-readerStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("source read did not enter ReaderAt")
	}

	cancel()
	select {
	case resolveErr := <-resolveDone:
		t.Fatalf("canceled resolve returned while ReaderAt was blocked: %v", resolveErr)
	case <-time.After(20 * time.Millisecond):
	}

	resolver.readBudget.mu.Lock()
	usedBytes := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if usedBytes != 64 || len(resolver.readSlots) != 1 {
		t.Fatalf("read reservations while ReaderAt is blocked = (%d bytes, %d slots), want (64, 1)", usedBytes, len(resolver.readSlots))
	}
	reservationMu.Lock()
	gotReserveCalls, gotReleaseCalls := reserveCalls, releaseCalls
	reservationMu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 0 {
		t.Fatalf("external reservations while ReaderAt is blocked = %d/%d, want 1/0", gotReserveCalls, gotReleaseCalls)
	}

	close(allowReaderReturn)
	select {
	case err := <-resolveDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled resolve error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled resolve did not finish after ReaderAt returned")
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("canceled object was cached: objects=%d bytes=%d", resolver.CachedObjects(), resolver.CachedBytes())
	}
	resolver.mu.Lock()
	inflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("in-flight resolutions after cancellation = %d, want 0", inflight)
	}
	resolver.readBudget.mu.Lock()
	usedBytes = resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if usedBytes != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("read reservations after canceled resolve = (%d bytes, %d slots), want (0, 0)", usedBytes, len(resolver.readSlots))
	}
	reservationMu.Lock()
	gotReserveCalls, gotReleaseCalls = reserveCalls, releaseCalls
	reservationMu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 1 {
		t.Fatalf("external reservations after canceled resolve = %d/%d, want 1/1", gotReserveCalls, gotReleaseCalls)
	}

	object, err := resolver.ResolveContext(context.Background(), Reference{ObjectNumber: 7})
	if err != nil {
		t.Fatalf("retry after canceled in-flight read: %v", err)
	}
	if object.Value != (Null{}) {
		t.Fatalf("retried object value = %#v, want null", object.Value)
	}
	readMu.Lock()
	gotReadCalls := readCalls
	readMu.Unlock()
	if gotReadCalls != 2 {
		t.Fatalf("ReaderAt calls after retry = %d, want 2", gotReadCalls)
	}
	reservationMu.Lock()
	gotReserveCalls, gotReleaseCalls = reserveCalls, releaseCalls
	reservationMu.Unlock()
	if gotReserveCalls != 2 || gotReleaseCalls != 2 {
		t.Fatalf("external reservations after retry = %d/%d, want 2/2", gotReserveCalls, gotReleaseCalls)
	}
	if resolver.CachedObjects() != 1 {
		t.Fatalf("cached objects after successful retry = %d, want 1", resolver.CachedObjects())
	}
}

func TestObjectResolverConcurrentReaderAtCallsCloseResolver(t *testing.T) {
	data := []byte("1 0 obj (first) endobj\n2 0 obj (second) endobj")
	offset1 := strings.Index(string(data), "1 0 obj")
	offset2 := strings.Index(string(data), "2 0 obj")
	started := make(chan struct{}, 2)
	proceed := make(chan struct{})
	var resolver *ObjectResolver
	var mu sync.Mutex
	readCalls := 0
	releaseCalls := 0
	var closeErr error
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		mu.Lock()
		readCalls++
		call := readCalls
		mu.Unlock()
		started <- struct{}{}
		if call == 2 {
			closeErr = resolver.Close()
			close(proceed)
		} else {
			<-proceed
		}
		return bytes.NewReader(data).ReadAt(p, off)
	})
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(offset1)},
		2: {Kind: XRefInUse, Offset: uint64(offset2)},
	}}, ResolverOptions{
		InitialReadBytes:   64,
		MaxObjectBytes:     64,
		MaxConcurrentReads: 2,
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

	results := make(chan error, 2)
	for _, number := range []uint32{1, 2} {
		go func(number uint32) {
			_, resolveErr := resolver.Resolve(Reference{ObjectNumber: number})
			results <- resolveErr
		}(number)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("both independent ReaderAt calls did not start")
		}
	}
	for i := 0; i < 2; i++ {
		select {
		case err := <-results:
			if err != nil {
				t.Fatalf("admitted resolve after concurrent ReaderAt Close: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("in-flight resolve did not finish after concurrent Close")
		}
	}
	mu.Lock()
	gotReadCalls, gotReleaseCalls := readCalls, releaseCalls
	mu.Unlock()
	if closeErr != nil {
		t.Fatalf("Close from concurrent ReaderAt: %v", closeErr)
	}
	if gotReadCalls != 2 || gotReleaseCalls != 2 {
		t.Fatalf("ReaderAt/release calls = %d/%d, want 2/2", gotReadCalls, gotReleaseCalls)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after concurrent ReaderAt Close = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
}

func TestObjectResolverReaderAtCanCloseResolver(t *testing.T) {
	data := []byte("1 0 obj 42 endobj")
	var resolver *ObjectResolver
	readCalls := 0
	releaseCalls := 0
	var closeErr error
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readCalls++
		closeErr = resolver.Close()
		return bytes.NewReader(data).ReadAt(p, off)
	})
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		InitialReadBytes: 64,
		MaxObjectBytes:   64,
		ReserveReadBytes: func(int64) (func(), error) {
			return func() { releaseCalls++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.Resolve(Reference{ObjectNumber: 1})
		done <- resolveErr
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("resolve after ReaderAt closes resolver: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("ReaderAt calling Close deadlocked")
	}
	if closeErr != nil {
		t.Fatalf("Close from ReaderAt: %v", closeErr)
	}
	if readCalls != 1 || releaseCalls != 1 {
		t.Fatalf("ReaderAt/release calls = %d/%d, want 1/1", readCalls, releaseCalls)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after ReaderAt Close = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
}

func TestObjectResolverReadLeaseReleaseCallbackCanCloseResolver(t *testing.T) {
	data := []byte("1 0 obj 42 endobj")
	var resolver *ObjectResolver
	releaseCalls := 0
	var closeErr error
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		InitialReadBytes: 64,
		MaxObjectBytes:   64,
		ReserveReadBytes: func(int64) (func(), error) {
			return func() {
				releaseCalls++
				closeErr = resolver.Close()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.Resolve(Reference{ObjectNumber: 1})
		done <- resolveErr
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("resolve with reentrant Close callback: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("read release callback calling Close deadlocked")
	}
	if closeErr != nil {
		t.Fatalf("Close from read release callback: %v", closeErr)
	}
	if releaseCalls != 1 {
		t.Fatalf("read release callback calls = %d, want 1", releaseCalls)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after callback Close = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
}

func TestObjectResolverReadLeaseConcurrentReleaseWaitsForCallback(t *testing.T) {
	data := []byte("source")
	callbackStarted := make(chan struct{})
	allowCallbackReturn := make(chan struct{})
	var callbackMu sync.Mutex
	callbackCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
		InitialReadBytes:       int64(len(data)),
		MaxObjectBytes:         int64(len(data)),
		MaxConcurrentReadBytes: int64(len(data)),
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			return func() {
				callbackMu.Lock()
				callbackCalls++
				callbackMu.Unlock()
				close(callbackStarted)
				<-allowCallbackReturn
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, release := resolver.readAtWindowContext(context.Background(), int64(len(data)), 0, true)

	const callers = 16
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(callers)
	for range callers {
		go func() {
			defer wg.Done()
			<-start
			release()
		}()
	}
	close(start)
	select {
	case <-callbackStarted:
	case <-time.After(time.Second):
		t.Fatal("external release callback did not start")
	}
	close(allowCallbackReturn)
	wg.Wait()

	callbackMu.Lock()
	calls := callbackCalls
	callbackMu.Unlock()
	if calls != 1 {
		t.Fatalf("external release callback calls = %d, want 1", calls)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("local read reservations after concurrent release = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
}

func TestObjectResolverReadLeaseReleasePanicIsNotRetried(t *testing.T) {
	data := []byte("source")
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
		InitialReadBytes:       int64(len(data)),
		MaxObjectBytes:         int64(len(data)),
		MaxConcurrentReadBytes: int64(len(data)),
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			return func() {
				releaseCalls++
				panic("release callback panic")
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, release := resolver.readAtWindowContext(context.Background(), int64(len(data)), 0, true)
	func() {
		defer func() {
			if got := recover(); got != "release callback panic" {
				t.Fatalf("first release panic = %v, want release callback panic", got)
			}
		}()
		release()
	}()

	// sync.Once must remember completion even when the callback panics.
	release()
	if releaseCalls != 1 {
		t.Fatalf("external release callback calls = %d, want 1", releaseCalls)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("local read reservations after repeated release = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
}

func TestObjectResolverReadLeaseCallbacksCannotLeakLocalBudgetOnPanic(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	t.Run("reservation panic", func(t *testing.T) {
		resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
			InitialReadBytes:       32,
			MaxConcurrentReadBytes: 64,
			ReserveReadBytes:       func(int64) (func(), error) { panic("read reservation panic") },
		})
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer func() {
				if got := recover(); got != "read reservation panic" {
					t.Fatalf("reservation panic = %v, want read reservation panic", got)
				}
			}()
			_, _, _, _ = resolver.readAtWindowContext(context.Background(), 32, 0, true)
		}()
		resolver.readBudget.mu.Lock()
		remaining := resolver.readBudget.used
		resolver.readBudget.mu.Unlock()
		if remaining != 0 || len(resolver.readSlots) != 0 {
			t.Fatalf("read reservations after callback panic = (%d bytes, %d slots), want (0, 0)", remaining, len(resolver.readSlots))
		}
	})
	t.Run("release panic", func(t *testing.T) {
		resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
			InitialReadBytes:       32,
			MaxConcurrentReadBytes: 64,
			ReserveReadBytes: func(int64) (func(), error) {
				return func() { panic("read release panic") }, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		_, _, _, release := resolver.readAtWindowContext(context.Background(), 32, 0, true)
		func() {
			defer func() {
				if got := recover(); got != "read release panic" {
					t.Fatalf("release panic = %v, want read release panic", got)
				}
			}()
			release()
		}()
		resolver.readBudget.mu.Lock()
		remaining := resolver.readBudget.used
		resolver.readBudget.mu.Unlock()
		if remaining != 0 || len(resolver.readSlots) != 0 {
			t.Fatalf("read reservations after release panic = (%d bytes, %d slots), want (0, 0)", remaining, len(resolver.readSlots))
		}
	})

	t.Run("ReaderAt panic", func(t *testing.T) {
		resolver, err := NewObjectResolver(panicReaderAt{value: "ReaderAt panic"}, 64, XRefTable{}, ResolverOptions{
			InitialReadBytes:       32,
			MaxConcurrentReadBytes: 64,
		})
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer func() {
				if got := recover(); got != "ReaderAt panic" {
					t.Fatalf("ReaderAt panic = %v, want original ReaderAt panic", got)
				}
			}()
			_, _, _, _ = resolver.readAtWindowContext(context.Background(), 32, 0, true)
		}()
		resolver.readBudget.mu.Lock()
		remaining := resolver.readBudget.used
		resolver.readBudget.mu.Unlock()
		if remaining != 0 || len(resolver.readSlots) != 0 {
			t.Fatalf("read reservations after ReaderAt panic = (%d bytes, %d slots), want (0, 0)", remaining, len(resolver.readSlots))
		}
	})

	t.Run("ReaderAt and release panic preserve ReaderAt panic", func(t *testing.T) {
		releaseCalls := 0
		resolver, err := NewObjectResolver(panicReaderAt{value: "original ReaderAt panic"}, 64, XRefTable{}, ResolverOptions{
			InitialReadBytes:       32,
			MaxConcurrentReadBytes: 64,
			ReserveReadBytes: func(int64) (func(), error) {
				return func() {
					releaseCalls++
					panic("secondary release panic")
				}, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer func() {
				if got := recover(); got != "original ReaderAt panic" {
					t.Fatalf("panic = %v, want original ReaderAt panic", got)
				}
			}()
			_, _, _, _ = resolver.readAtWindowContext(context.Background(), 32, 0, true)
		}()
		if releaseCalls != 1 {
			t.Fatalf("parent read lease release calls = %d, want exactly 1", releaseCalls)
		}
		resolver.readBudget.mu.Lock()
		remaining := resolver.readBudget.used
		resolver.readBudget.mu.Unlock()
		if remaining != 0 || len(resolver.readSlots) != 0 {
			t.Fatalf("read reservations after dual panic = (%d bytes, %d slots), want (0, 0)", remaining, len(resolver.readSlots))
		}
	})
}

func TestObjectResolverRejectsSelfReferentialObjectStreamWithoutDeadlock(t *testing.T) {
	data := []byte("5 0 obj null endobj")
	xref := XRefTable{Entries: map[uint32]XRefEntry{
		5: {Kind: XRefCompressed, ObjectStream: 5, ObjectStreamIndex: 0},
	}}
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.Resolve(Reference{ObjectNumber: 5, Generation: 0})
		done <- resolveErr
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "cannot contain itself") {
			t.Fatalf("resolve error = %v, want self-container rejection", err)
		}
	case <-time.After(time.Second):
		t.Fatal("self-referential object stream resolution deadlocked")
	}
}

func TestObjectResolverRejectsCompressedEntryWithStoredGeneration(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefCompressed, Generation: 1, ObjectStream: 8, ObjectStreamIndex: 0},
	}}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 7, Generation: 0}); err == nil || !strings.Contains(err.Error(), "compressed entries must store generation zero") {
		t.Fatalf("compressed entry generation error = %v, want explicit malformed-XRef rejection", err)
	}
}

func TestObjectResolverGenerationUpperBoundAndFreeTombstone(t *testing.T) {
	data := []byte("7 65535 obj null endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0, Generation: ^uint16(0)},
	}}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 7, Generation: ^uint16(0)}); err != nil {
		t.Fatalf("maximum-generation object should resolve: %v", err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 7, Generation: ^uint16(0) - 1}); err == nil || !strings.Contains(err.Error(), "generation mismatch") {
		t.Fatalf("stale reference error = %v, want generation mismatch", err)
	}
	freeResolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefFree, Generation: ^uint16(0)},
	}}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, generation := range []uint16{0, ^uint16(0)} {
		_, err := freeResolver.Resolve(Reference{ObjectNumber: 7, Generation: generation})
		if err == nil || !strings.Contains(err.Error(), "free in xref at generation 65535") {
			t.Fatalf("reference generation %d against free tombstone error = %v", generation, err)
		}
	}
}

func TestObjectResolverRejectsCompressedEntryWithInvalidObjectStreamState(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	tests := []struct {
		name        string
		streamEntry XRefEntry
		include     bool
		want        string
	}{
		{name: "missing container", want: "object stream 8 is not a normal in-use object"},
		{name: "free container", streamEntry: XRefEntry{Kind: XRefFree, Generation: 1}, include: true, want: "object stream 8 is not a normal in-use object"},
		{name: "compressed container", streamEntry: XRefEntry{Kind: XRefCompressed}, include: true, want: "object stream 8 is not a normal in-use object"},
		{name: "nonzero container generation", streamEntry: XRefEntry{Kind: XRefInUse, Generation: 1}, include: true, want: "object stream 8 must have generation zero"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			entries := map[uint32]XRefEntry{
				7: {Kind: XRefCompressed, ObjectStream: 8, ObjectStreamIndex: 0},
			}
			if tc.include {
				entries[8] = tc.streamEntry
			}
			resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: entries}, ResolverOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := resolver.Resolve(Reference{ObjectNumber: 7, Generation: 0}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("compressed object resolution error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestObjectResolverReadLeaseReleaseCallbackCanResolveAnotherObject(t *testing.T) {
	data := []byte("1 0 obj 42 endobj\n2 0 obj 84 endobj")
	offset1 := strings.Index(string(data), "1 0 obj")
	offset2 := strings.Index(string(data), "2 0 obj")
	var resolver *ObjectResolver
	var callbackMu sync.Mutex
	releaseCalls := 0
	var reentrantErr error
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(offset1)},
		2: {Kind: XRefInUse, Offset: uint64(offset2)},
	}}, ResolverOptions{
		InitialReadBytes:   64,
		MaxObjectBytes:     64,
		MaxConcurrentReads: 1,
		ReserveReadBytes: func(int64) (func(), error) {
			return func() {
				callbackMu.Lock()
				releaseCalls++
				call := releaseCalls
				callbackMu.Unlock()
				if call == 1 {
					_, reentrantErr = resolver.Resolve(Reference{ObjectNumber: 2})
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		object, resolveErr := resolver.Resolve(Reference{ObjectNumber: 1})
		if resolveErr == nil && object.Value != Number(42) {
			resolveErr = fmt.Errorf("outer resolve value = %#v, want 42", object.Value)
		}
		done <- resolveErr
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("outer resolve with reentrant read release callback: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("read release callback resolving another object deadlocked with one read slot")
	}
	if reentrantErr != nil {
		t.Fatalf("Resolve from read release callback: %v", reentrantErr)
	}
	callbackMu.Lock()
	gotReleaseCalls := releaseCalls
	callbackMu.Unlock()
	if gotReleaseCalls != 2 {
		t.Fatalf("read release callback calls = %d, want 2", gotReleaseCalls)
	}
	if resolver.CachedObjects() != 2 {
		t.Fatalf("cached objects after reentrant resolve = %d, want 2", resolver.CachedObjects())
	}
}

func TestDecodedObjectStreamReleaseCallbackCanCloseResolver(t *testing.T) {
	var resolver *ObjectResolver
	var releaseCalls int
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			return func() {
				releaseCalls++
				if err := resolver.Close(); err != nil {
					panic(err)
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, _, release, err := resolver.acquireDecodedObjectStream(
		context.Background(),
		Reference{ObjectNumber: 21},
		Stream{Data: []byte("5 0 42")},
	)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	go func() {
		release()
		close(released)
	}()
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("decoded release callback deadlocked while closing resolver")
	}

	resolver.mu.Lock()
	closed := resolver.closed
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if !closed {
		t.Fatal("resolver was not closed by decoded release callback")
	}
	if remainingCalls != 0 {
		t.Fatalf("decoded calls after re-entrant Close = %d, want 0", remainingCalls)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded budget after re-entrant Close = %d, want 0", used)
	}
	if releaseCalls != 1 {
		t.Fatalf("external decoded release callback calls = %d, want 1", releaseCalls)
	}
	release()
	if releaseCalls != 1 {
		t.Fatalf("external decoded release callback retried = %d calls, want 1", releaseCalls)
	}
}

func TestDecodedObjectStreamReleaseCallbackCanReacquireSameKey(t *testing.T) {
	var resolver *ObjectResolver
	var reservationCalls int
	var releaseCalls int
	key := Reference{ObjectNumber: 22}
	stream := Stream{Data: []byte("5 0 42")}
	var nestedRelease func()
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			reservationCalls++
			callNumber := reservationCalls
			return func() {
				releaseCalls++
				if callNumber != 1 {
					return
				}
				data, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
				if acquireErr != nil {
					panic(acquireErr)
				}
				if string(data) != "5 0 42" {
					panic(fmt.Sprintf("reentrant decoded payload = %q", data))
				}
				nestedRelease = release
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, _, release, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	go func() {
		release()
		close(released)
	}()
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("decoded release callback deadlocked while reacquiring the same key")
	}
	if nestedRelease == nil {
		t.Fatal("release callback did not acquire a replacement decoded lease")
	}
	nestedRelease()

	if reservationCalls != 2 {
		t.Fatalf("external decoded reservation calls = %d, want 2", reservationCalls)
	}
	if releaseCalls != 2 {
		t.Fatalf("external decoded reservation release calls = %d, want 2", releaseCalls)
	}
	resolver.mu.Lock()
	_, retained := resolver.decodedObjectStreams[key]
	resolver.mu.Unlock()
	if retained {
		t.Fatal("decoded in-flight entry remained after reentrant lease release")
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded budget after reentrant reacquire = %d, want 0", used)
	}
}

func TestDecodedObjectStreamCloseDuringExternalReservationPreservesAdmittedLease(t *testing.T) {
	reserveEntered := make(chan struct{})
	allowReserve := make(chan struct{})
	var releaseCalls int
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			close(reserveEntered)
			<-allowReserve
			return func() { releaseCalls++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	type acquireResult struct {
		data    []byte
		release func()
		err     error
	}
	done := make(chan acquireResult, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(
			context.Background(),
			Reference{ObjectNumber: 23},
			Stream{Data: []byte("5 0 42")},
		)
		done <- acquireResult{data: data, release: release, err: acquireErr}
	}()
	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		t.Fatal("decoded producer did not enter external reservation callback")
	}

	if err := resolver.Close(); err != nil {
		t.Fatalf("Close during decoded reservation: %v", err)
	}
	close(allowReserve)

	var got acquireResult
	select {
	case got = <-done:
	case <-time.After(time.Second):
		t.Fatal("admitted decoded producer did not finish after Close")
	}
	if got.err != nil {
		t.Fatalf("acquire decoded object stream after concurrent Close: %v", got.err)
	}
	if string(got.data) != "5 0 42" {
		t.Fatalf("decoded payload = %q, want %q", got.data, "5 0 42")
	}
	if got.release == nil {
		t.Fatal("successful decoded acquisition returned a nil release callback")
	}

	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 64 {
		t.Fatalf("decoded budget while admitted lease is active = %d, want 64", used)
	}
	if releaseCalls != 0 {
		t.Fatalf("external release calls before lease release = %d, want 0", releaseCalls)
	}

	got.release()
	if releaseCalls != 1 {
		t.Fatalf("external release calls after final lease release = %d, want 1", releaseCalls)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used = resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded budget after final lease release = %d, want 0", used)
	}
	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("decoded in-flight calls after final lease release = %d, want 0", remaining)
	}
}

func TestDecodedObjectStreamReservationCallbackCanCloseResolver(t *testing.T) {
	var resolver *ObjectResolver
	var closeCalls int
	var releaseCalls int
	var err error
	resolver, err = NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			closeCalls++
			if closeErr := resolver.Close(); closeErr != nil {
				return nil, closeErr
			}
			return func() { releaseCalls++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	data, _, release, err := resolver.acquireDecodedObjectStream(
		context.Background(),
		Reference{ObjectNumber: 24},
		Stream{Data: []byte("5 0 42")},
	)
	if err != nil {
		t.Fatalf("acquire decoded object stream after reservation callback closed resolver: %v", err)
	}
	if string(data) != "5 0 42" {
		t.Fatalf("decoded payload = %q, want %q", data, "5 0 42")
	}
	if closeCalls != 1 {
		t.Fatalf("resolver Close calls from reservation callback = %d, want 1", closeCalls)
	}
	if releaseCalls != 0 {
		t.Fatalf("external release calls before lease release = %d, want 0", releaseCalls)
	}

	resolver.mu.Lock()
	closed := resolver.closed
	resolver.mu.Unlock()
	if !closed {
		t.Fatal("reservation callback did not close the resolver")
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 64 {
		t.Fatalf("decoded budget while admitted lease is active = %d, want 64", used)
	}

	release()
	if releaseCalls != 1 {
		t.Fatalf("external release calls after final lease release = %d, want 1", releaseCalls)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used = resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded budget after final lease release = %d, want 0", used)
	}
	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("decoded in-flight calls after final lease release = %d, want 0", remaining)
	}
}

func TestDecodedObjectStreamReservationCallbackCloseErrorReleasesBudget(t *testing.T) {
	reservationErr := errors.New("decoded reservation rejected after close")
	var resolver *ObjectResolver
	var closeCalls int
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			closeCalls++
			if closeErr := resolver.Close(); closeErr != nil {
				return nil, closeErr
			}
			return nil, reservationErr
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, _, release, err := resolver.acquireDecodedObjectStream(
		context.Background(),
		Reference{ObjectNumber: 25},
		Stream{Data: []byte("5 0 42")},
	)
	if release == nil {
		t.Fatal("failed reservation returned a nil no-op release callback")
	}
	// The API returns a safe no-op release callback on acquisition errors.
	release()
	if !errors.Is(err, reservationErr) {
		t.Fatalf("acquire error = %v, want %v", err, reservationErr)
	}
	if closeCalls != 1 {
		t.Fatalf("resolver Close calls from reservation callback = %d, want 1", closeCalls)
	}

	resolver.mu.Lock()
	closed := resolver.closed
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if !closed {
		t.Fatal("reservation callback did not close the resolver")
	}
	if remaining != 0 {
		t.Fatalf("decoded in-flight calls after failed reservation = %d, want 0", remaining)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded budget after failed external reservation = %d, want 0", used)
	}
}

func TestDecodedObjectStreamConcurrentReleasePanicAfterReentrantCloseIsNotRetried(t *testing.T) {
	var resolver *ObjectResolver
	var releaseCalls int
	var callbackSawReleasedState bool
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			return func() {
				releaseCalls++
				resolver.mu.Lock()
				remainingCalls := len(resolver.decodedObjectStreams)
				resolver.mu.Unlock()
				resolver.decodedObjectStreamBudget.mu.Lock()
				remainingBudget := resolver.decodedObjectStreamBudget.used
				resolver.decodedObjectStreamBudget.mu.Unlock()
				callbackSawReleasedState = remainingCalls == 0 && remainingBudget == 0
				if closeErr := resolver.Close(); closeErr != nil {
					panic(closeErr)
				}
				panic("concurrent decoded release panic after close")
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, _, release, err := resolver.acquireDecodedObjectStream(
		context.Background(),
		Reference{ObjectNumber: 28},
		Stream{Data: []byte("5 0 42")},
	)
	if err != nil {
		t.Fatal(err)
	}

	const callers = 16
	started := make(chan struct{}, callers)
	results := make(chan any, callers)
	var wg sync.WaitGroup
	wg.Add(callers)
	for i := 0; i < callers; i++ {
		go func() {
			defer wg.Done()
			started <- struct{}{}
			defer func() { results <- recover() }()
			release()
		}()
	}
	for i := 0; i < callers; i++ {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("concurrent lease release callers did not start")
		}
	}
	wg.Wait()
	close(results)

	panicCount := 0
	for recovered := range results {
		if recovered != nil {
			panicCount++
			if recovered != "concurrent decoded release panic after close" {
				t.Fatalf("concurrent release panic = %v, want original external release panic", recovered)
			}
		}
	}
	if panicCount != 1 {
		t.Fatalf("concurrent release panic count = %d, want exactly 1", panicCount)
	}
	if releaseCalls != 1 {
		t.Fatalf("external decoded release callback calls = %d, want 1", releaseCalls)
	}
	if !callbackSawReleasedState {
		t.Fatal("external callback ran before decoded entry and local byte budget were released")
	}

	resolver.mu.Lock()
	closed := resolver.closed
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if !closed {
		t.Fatal("external release callback did not close the resolver")
	}
	if remainingCalls != 0 {
		t.Fatalf("decoded in-flight calls after concurrent release panic = %d, want 0", remainingCalls)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	remainingBudget := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingBudget != 0 {
		t.Fatalf("decoded byte budget after concurrent release panic = %d, want 0", remainingBudget)
	}

	// Calls after the panicking Once invocation must remain harmless.
	release()
	if releaseCalls != 1 {
		t.Fatalf("external decoded release callback retried after concurrent panic = %d calls, want 1", releaseCalls)
	}
}

func TestDecodedObjectStreamMultipleCanceledWaitersPreserveRemainingLeases(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Hold the full budget so the producer remains in-flight while all
	// consumers independently join and some of them cancel.
	if err := resolver.decodedObjectStreamBudget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}
	blockerHeld := true
	t.Cleanup(func() {
		if blockerHeld {
			resolver.decodedObjectStreamBudget.release(8)
		}
	})

	key := Reference{ObjectNumber: 31}
	stream := Stream{Data: []byte("payload")}
	type result struct {
		data    []byte
		release func()
		err     error
	}
	producer := make(chan result, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		producer <- result{data: data, release: release, err: acquireErr}
	}()

	deadline := time.Now().Add(time.Second)
	var call *decodedObjectStreamCall
	for {
		resolver.mu.Lock()
		call = resolver.decodedObjectStreams[key]
		resolver.mu.Unlock()
		if call != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("producer did not publish in-flight call")
		}
		time.Sleep(time.Millisecond)
	}

	const waiterCount = 8
	type waiter struct {
		cancel context.CancelFunc
		done   chan result
	}
	waiters := make([]waiter, waiterCount)
	for i := range waiters {
		ctx, cancel := context.WithCancel(context.Background())
		waiters[i] = waiter{cancel: cancel, done: make(chan result, 1)}
		go func(done chan result, ctx context.Context) {
			data, _, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
			done <- result{data: data, release: release, err: acquireErr}
		}(waiters[i].done, ctx)
	}

	deadline = time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		refs := call.refs
		resolver.mu.Unlock()
		if refs == waiterCount+1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("joined decoded lease references = %d, want %d", refs, waiterCount+1)
		}
		time.Sleep(time.Millisecond)
	}

	for i := 0; i < waiterCount; i += 2 {
		waiters[i].cancel()
		select {
		case got := <-waiters[i].done:
			if !errors.Is(got.err, context.Canceled) {
				t.Fatalf("canceled waiter %d error = %v, want context.Canceled", i, got.err)
			}
			if got.release != nil {
				got.release()
			}
		case <-time.After(time.Second):
			t.Fatalf("canceled waiter %d did not return", i)
		}
	}
	resolver.mu.Lock()
	remainingRefs := call.refs
	resolver.mu.Unlock()
	if remainingRefs != waiterCount/2+1 {
		t.Fatalf("references after canceling half the waiters = %d, want %d", remainingRefs, waiterCount/2+1)
	}

	resolver.decodedObjectStreamBudget.release(8)
	blockerHeld = false

	producerResult := <-producer
	if producerResult.err != nil {
		t.Fatalf("producer acquire: %v", producerResult.err)
	}
	if string(producerResult.data) != "payload" {
		t.Fatalf("producer payload = %q, want payload", producerResult.data)
	}
	for i := 1; i < waiterCount; i += 2 {
		select {
		case got := <-waiters[i].done:
			if got.err != nil {
				t.Fatalf("remaining waiter %d error: %v", i, got.err)
			}
			if len(got.data) == 0 || &got.data[0] != &producerResult.data[0] {
				t.Fatalf("remaining waiter %d did not share the producer payload", i)
			}
			got.release()
			waiters[i].cancel()
		case <-time.After(time.Second):
			t.Fatalf("remaining waiter %d did not receive the published lease", i)
		}
	}
	producerResult.release()

	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded budget after all active leases released = %d, want 0", used)
	}
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remainingCalls != 0 {
		t.Fatalf("decoded in-flight calls after all leases released = %d, want 0", remainingCalls)
	}
}

func TestDecodedObjectStreamProducerAndAllWaitersCancelTogether(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	key := Reference{ObjectNumber: 32}
	stream := Stream{Data: []byte("payload")}

	type result struct {
		err error
	}
	for iteration := 0; iteration < 32; iteration++ {
		if err := resolver.decodedObjectStreamBudget.acquire(context.Background(), 8); err != nil {
			t.Fatalf("iteration %d: hold decoded budget: %v", iteration, err)
		}

		producerCtx, cancelProducer := context.WithCancel(context.Background())
		waiterCtx, cancelWaiter := context.WithCancel(context.Background())
		producerDone := make(chan result, 1)
		waiterDone := make(chan result, 1)
		go func() {
			_, _, release, acquireErr := resolver.acquireDecodedObjectStream(producerCtx, key, stream)
			if release != nil {
				release()
			}
			producerDone <- result{err: acquireErr}
		}()

		deadline := time.Now().Add(time.Second)
		var call *decodedObjectStreamCall
		for {
			resolver.mu.Lock()
			call = resolver.decodedObjectStreams[key]
			resolver.mu.Unlock()
			if call != nil {
				break
			}
			if time.Now().After(deadline) {
				cancelProducer()
				cancelWaiter()
				resolver.decodedObjectStreamBudget.release(8)
				t.Fatalf("iteration %d: producer did not publish in-flight call", iteration)
			}
			time.Sleep(time.Millisecond)
		}

		go func() {
			_, _, release, acquireErr := resolver.acquireDecodedObjectStream(waiterCtx, key, stream)
			if release != nil {
				release()
			}
			waiterDone <- result{err: acquireErr}
		}()

		deadline = time.Now().Add(time.Second)
		for {
			resolver.mu.Lock()
			refs := call.refs
			resolver.mu.Unlock()
			if refs == 2 {
				break
			}
			if time.Now().After(deadline) {
				cancelProducer()
				cancelWaiter()
				resolver.decodedObjectStreamBudget.release(8)
				t.Fatalf("iteration %d: waiter did not join producer; refs = %d", iteration, refs)
			}
			time.Sleep(time.Millisecond)
		}

		// Cancel both contexts back-to-back after the waiter has definitely
		// retained its lease, exercising either select branch ordering.
		cancelWaiter()
		cancelProducer()

		for name, done := range map[string]<-chan result{
			"producer": producerDone,
			"waiter":   waiterDone,
		} {
			select {
			case got := <-done:
				if !errors.Is(got.err, context.Canceled) {
					t.Fatalf("iteration %d: %s error = %v, want context.Canceled", iteration, name, got.err)
				}
			case <-time.After(time.Second):
				t.Fatalf("iteration %d: %s did not return after cancellation", iteration, name)
			}
		}

		resolver.mu.Lock()
		remainingCalls := len(resolver.decodedObjectStreams)
		resolver.mu.Unlock()
		if remainingCalls != 0 {
			t.Fatalf("iteration %d: decoded in-flight calls after both cancellations = %d, want 0", iteration, remainingCalls)
		}

		resolver.decodedObjectStreamBudget.release(8)
		resolver.decodedObjectStreamBudget.mu.Lock()
		used := resolver.decodedObjectStreamBudget.used
		resolver.decodedObjectStreamBudget.mu.Unlock()
		if used != 0 {
			t.Fatalf("iteration %d: decoded budget after both cancellations = %d, want 0", iteration, used)
		}
		cancelProducer()
		cancelWaiter()
	}
}

func TestDecodedObjectStreamCanceledProducerRetryDoesNotRemoveReplacementCall(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	key := Reference{ObjectNumber: 33}
	stream := Stream{Data: []byte("5 0 42")}
	if err := resolver.decodedObjectStreamBudget.acquire(context.Background(), 8); err != nil {
		t.Fatalf("hold decoded budget: %v", err)
	}
	budgetHeld := true
	t.Cleanup(func() {
		if budgetHeld {
			resolver.decodedObjectStreamBudget.release(8)
		}
	})

	type result struct {
		data    []byte
		release func()
		err     error
	}
	producerCtx, cancelProducer := context.WithCancel(context.Background())
	defer cancelProducer()
	oldProducerDone := make(chan result, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(producerCtx, key, stream)
		oldProducerDone <- result{data: data, release: release, err: acquireErr}
	}()

	deadline := time.Now().Add(time.Second)
	var oldCall *decodedObjectStreamCall
	for {
		resolver.mu.Lock()
		oldCall = resolver.decodedObjectStreams[key]
		resolver.mu.Unlock()
		if oldCall != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("canceled producer did not publish its in-flight call")
		}
		time.Sleep(time.Millisecond)
	}

	waiterContext := &gatedErrContext{
		Context: context.Background(),
		blockAt: 2,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	var releaseWaiterOnce sync.Once
	releaseWaiter := func() {
		releaseWaiterOnce.Do(func() { close(waiterContext.release) })
	}
	t.Cleanup(releaseWaiter)
	oldWaiterDone := make(chan result, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(waiterContext, key, stream)
		oldWaiterDone <- result{data: data, release: release, err: acquireErr}
	}()

	deadline = time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		refs := oldCall.refs
		resolver.mu.Unlock()
		if refs == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("old producer/waiter references = %d, want 2", refs)
		}
		time.Sleep(time.Millisecond)
	}

	cancelProducer()
	select {
	case got := <-oldProducerDone:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("old producer error = %v, want context.Canceled", got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled old producer did not return")
	}
	select {
	case <-waiterContext.entered:
	case <-time.After(time.Second):
		t.Fatal("old waiter did not pause after observing producer completion")
	}

	resolver.mu.Lock()
	_, oldEntryRetained := resolver.decodedObjectStreams[key]
	resolver.mu.Unlock()
	if oldEntryRetained {
		t.Fatal("canceled producer left its old in-flight entry registered")
	}

	newProducerDone := make(chan result, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		newProducerDone <- result{data: data, release: release, err: acquireErr}
	}()
	deadline = time.Now().Add(time.Second)
	var newCall *decodedObjectStreamCall
	for {
		resolver.mu.Lock()
		newCall = resolver.decodedObjectStreams[key]
		resolver.mu.Unlock()
		if newCall != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("replacement producer did not publish a new in-flight call")
		}
		time.Sleep(time.Millisecond)
	}
	if newCall == oldCall {
		t.Fatal("replacement producer reused the canceled call")
	}

	// Let the old waiter release its reference and retry while the replacement
	// producer is still blocked on the held byte budget.
	releaseWaiter()
	deadline = time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		refs := newCall.refs
		current := resolver.decodedObjectStreams[key]
		resolver.mu.Unlock()
		if refs == 2 && current == newCall {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("replacement call state = refs %d, current=%p; want refs 2 and current %p", refs, current, newCall)
		}
		time.Sleep(time.Millisecond)
	}

	resolver.mu.Lock()
	oldRefs := oldCall.refs
	oldData := oldCall.data
	current := resolver.decodedObjectStreams[key]
	resolver.mu.Unlock()
	if oldRefs != 0 || oldData != nil {
		t.Fatalf("old canceled call after retry = refs %d, data %q; want refs 0 and nil data", oldRefs, oldData)
	}
	if current != newCall {
		t.Fatal("stale old-call cleanup removed the replacement in-flight entry")
	}

	resolver.decodedObjectStreamBudget.release(8)
	budgetHeld = false
	newProducer := <-newProducerDone
	if newProducer.err != nil {
		t.Fatalf("replacement producer acquire: %v", newProducer.err)
	}
	waiter := <-oldWaiterDone
	if waiter.err != nil {
		t.Fatalf("old waiter retry acquire: %v", waiter.err)
	}
	if string(newProducer.data) != "5 0 42" || string(waiter.data) != "5 0 42" {
		t.Fatalf("replacement payloads = %q and %q, want both %q", newProducer.data, waiter.data, "5 0 42")
	}
	if &newProducer.data[0] != &waiter.data[0] {
		t.Fatal("retried waiter did not join the replacement producer payload")
	}
	newProducer.release()
	waiter.release()

	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remainingCalls != 0 {
		t.Fatalf("decoded in-flight calls after replacement leases released = %d, want 0", remainingCalls)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded budget after replacement leases released = %d, want 0", used)
	}
}

func TestDecodedObjectStreamReservationFailureWakesWaitersAndAllowsRetry(t *testing.T) {
	reservationErr := errors.New("parent decoded budget temporarily exhausted")
	reserveEntered := make(chan struct{})
	allowReservationFailure := make(chan struct{})
	var releaseReservationGateOnce sync.Once
	releaseReservationGate := func() {
		releaseReservationGateOnce.Do(func() { close(allowReservationFailure) })
	}
	t.Cleanup(releaseReservationGate)
	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
			call := reservationCalls
			callbackMu.Unlock()
			if call == 1 {
				close(reserveEntered)
				<-allowReservationFailure
				return nil, reservationErr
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

	key := Reference{ObjectNumber: 34}
	stream := Stream{Data: []byte("5 0 42")}
	type result struct {
		data    []byte
		release func()
		err     error
	}
	producerDone := make(chan result, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		producerDone <- result{data: data, release: release, err: acquireErr}
	}()
	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter parent decoded reservation callback")
	}

	waiterDone := make(chan result, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		waiterDone <- result{data: data, release: release, err: acquireErr}
	}()
	deadline := time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[key]
		refs := 0
		if call != nil {
			refs = call.refs
		}
		resolver.mu.Unlock()
		if refs == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("waiter references = %d, want 2", refs)
		}
		time.Sleep(time.Millisecond)
	}

	releaseReservationGate()
	for label, done := range map[string]<-chan result{
		"producer": producerDone,
		"waiter":   waiterDone,
	} {
		select {
		case got := <-done:
			if !errors.Is(got.err, reservationErr) {
				t.Errorf("%s error = %v, want parent reservation error", label, got.err)
			}
			if got.release == nil {
				t.Errorf("%s returned nil release callback", label)
			}
		case <-time.After(time.Second):
			t.Errorf("%s did not wake after reservation failure", label)
		}
	}

	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("in-flight calls after shared reservation failure = %d, want 0", remaining)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("local decoded budget after reservation failure = %d, want 0", used)
	}

	data, _, release, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("retry after parent reservation failure: %v", err)
	}
	if string(data) != "5 0 42" {
		t.Fatalf("retry payload = %q, want %q", data, "5 0 42")
	}
	release()

	callbackMu.Lock()
	gotReservations := reservationCalls
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if gotReservations != 2 {
		t.Fatalf("parent reservation calls = %d, want 2", gotReservations)
	}
	if gotReleases != 1 {
		t.Fatalf("parent reservation release calls = %d, want 1", gotReleases)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used = resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("local decoded budget after successful retry = %d, want 0", used)
	}
}

// TestDecodedObjectStreamBudgetCancellationRacingWithGrantReleasesExactlyOnce
// verifies that a queued decoded-payload producer returns a grant when its
// context cancellation and the aggregate-budget grant become ready together.
func TestDecodedObjectStreamBudgetCancellationRacingWithGrantReleasesExactlyOnce(t *testing.T) {
	const iterations = 32
	for iteration := 0; iteration < iterations; iteration++ {
		reservationCalls := 0
		releaseCalls := 0
		resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
			MaxDecodedObjectStreamBytes:           8,
			MaxConcurrentDecodedObjectStreamBytes: 8,
			ReserveDecodedBytes: func(int64) (func(), error) {
				reservationCalls++
				return func() { releaseCalls++ }, nil
			},
		})
		if err != nil {
			t.Fatalf("iteration %d: create resolver: %v", iteration, err)
		}

		_, _, releaseFirst, err := resolver.acquireDecodedObjectStream(
			context.Background(),
			Reference{ObjectNumber: 70},
			Stream{Data: bytes.Repeat([]byte("a"), 8)},
		)
		if err != nil {
			t.Fatalf("iteration %d: acquire capacity-filling lease: %v", iteration, err)
		}

		ctx := &headerGrantCancelRaceContext{
			Context:       context.Background(),
			done:          make(chan struct{}),
			doneRequested: make(chan struct{}),
			allowDone:     make(chan struct{}),
		}
		type acquireResult struct {
			data    []byte
			call    *decodedObjectStreamCall
			release func()
			err     error
		}
		result := make(chan acquireResult, 1)
		go func() {
			data, call, release, acquireErr := resolver.acquireDecodedObjectStream(
				ctx,
				Reference{ObjectNumber: 71},
				Stream{Data: []byte("retry payload")},
			)
			result <- acquireResult{data: data, call: call, release: release, err: acquireErr}
		}()

		waitForSourceReadBudgetWaiters(t, resolver.decodedObjectStreamBudget, 1)
		select {
		case <-ctx.doneRequested:
		case <-time.After(time.Second):
			releaseFirst()
			t.Fatalf("iteration %d: decoded producer did not register its cancellation channel", iteration)
		}

		// The release grants the queued payload reservation while Done()
		// remains gated. Unblock both select cases only after both are ready.
		releaseFirst()
		close(ctx.done)
		close(ctx.allowDone)

		select {
		case got := <-result:
			if !errors.Is(got.err, context.Canceled) {
				if got.release != nil {
					got.release()
				}
				t.Fatalf("iteration %d: decoded acquire error = %v, want context.Canceled", iteration, got.err)
			}
			if got.data != nil || got.call != nil {
				t.Fatalf("iteration %d: canceled decoded acquire returned payload/call (%v, %p), want nil", iteration, got.data, got.call)
			}
			if got.release == nil {
				t.Fatalf("iteration %d: canceled decoded acquire returned nil release callback", iteration)
			}
			got.release()
		case <-time.After(time.Second):
			t.Fatalf("iteration %d: canceled decoded producer did not return", iteration)
		}

		resolver.decodedObjectStreamBudget.mu.Lock()
		used := resolver.decodedObjectStreamBudget.used
		waiters := len(resolver.decodedObjectStreamBudget.waiters)
		queueNil := resolver.decodedObjectStreamBudget.waiters == nil
		resolver.decodedObjectStreamBudget.mu.Unlock()
		resolver.mu.Lock()
		remainingCalls := len(resolver.decodedObjectStreams)
		resolver.mu.Unlock()
		if used != 0 || waiters != 0 || !queueNil || remainingCalls != 0 {
			t.Fatalf("iteration %d: decoded resources after grant/cancel race = (%d bytes, %d waiters, queue nil %t, %d calls), want (0, 0, true, 0)", iteration, used, waiters, queueNil, remainingCalls)
		}
		if reservationCalls != 1 || releaseCalls != 1 {
			t.Fatalf("iteration %d: parent reservation calls = %d/%d, want 1/1 for the first lease only", iteration, reservationCalls, releaseCalls)
		}
	}
}

func TestDecodedObjectStreamCancellationAfterDecodeBeforePublicationReleasesReservation(t *testing.T) {
	ctx := &cancelAfterErrContext{
		Context:  context.Background(),
		cancelAt: 4, // acquire, budget admission, decoder entry, then publication.
		done:     make(chan struct{}),
	}
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
		ReserveDecodedBytes: func(int64) (func(), error) {
			reservationCalls++
			return func() { releaseCalls++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	data, _, release, err := resolver.acquireDecodedObjectStream(ctx, Reference{ObjectNumber: 37}, Stream{
		Data: []byte("5 0 42"),
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("acquire error = %v, want context.Canceled", err)
	}
	if data != nil {
		t.Fatalf("canceled decode returned payload %q", data)
	}
	if release == nil {
		t.Fatal("canceled decode returned nil release callback")
	}
	release()

	if reservationCalls != 1 {
		t.Fatalf("external reservation calls = %d, want 1", reservationCalls)
	}
	if releaseCalls != 1 {
		t.Fatalf("external reservation releases = %d, want 1", releaseCalls)
	}
	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("decoded in-flight calls after cancellation = %d, want 0", remaining)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("local decoded budget after cancellation = %d, want 0", used)
	}
}

func TestDecodedObjectStreamProducerAndWaitersCancelDuringExternalReservation(t *testing.T) {
	const waiterCount = 4
	reserveEntered := make(chan struct{})
	allowReservationReturn := make(chan struct{})
	var releaseGateOnce sync.Once
	releaseGate := func() {
		releaseGateOnce.Do(func() { close(allowReservationReturn) })
	}
	t.Cleanup(releaseGate)

	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
			callbackMu.Unlock()
			close(reserveEntered)
			<-allowReservationReturn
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

	key := Reference{ObjectNumber: 36}
	stream := Stream{Data: []byte("5 0 42")}
	producerCtx, cancelProducer := context.WithCancel(context.Background())
	t.Cleanup(cancelProducer)
	type result struct {
		err error
	}
	producerDone := make(chan result, 1)
	go func() {
		_, _, release, acquireErr := resolver.acquireDecodedObjectStream(producerCtx, key, stream)
		if release != nil {
			release()
		}
		producerDone <- result{err: acquireErr}
	}()
	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter external decoded reservation callback")
	}

	type waiter struct {
		cancel context.CancelFunc
		done   chan result
	}
	waiters := make([]waiter, waiterCount)
	for i := range waiters {
		ctx, cancel := context.WithCancel(context.Background())
		waiters[i] = waiter{cancel: cancel, done: make(chan result, 1)}
		go func(done chan result, ctx context.Context) {
			_, _, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
			if release != nil {
				release()
			}
			done <- result{err: acquireErr}
		}(waiters[i].done, ctx)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[key]
		refs := 0
		if call != nil {
			refs = call.refs
		}
		resolver.mu.Unlock()
		if refs == waiterCount+1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("producer/waiter references = %d, want %d", refs, waiterCount+1)
		}
		time.Sleep(time.Millisecond)
	}

	for i := range waiters {
		waiters[i].cancel()
	}
	cancelProducer()
	releaseGate()

	select {
	case got := <-producerDone:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("producer error = %v, want context.Canceled", got.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("producer did not return after cancellation and reservation completion")
	}
	for i := range waiters {
		select {
		case got := <-waiters[i].done:
			if !errors.Is(got.err, context.Canceled) {
				t.Fatalf("waiter %d error = %v, want context.Canceled", i, got.err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("waiter %d did not return after cancellation", i)
		}
	}

	callbackMu.Lock()
	gotReservations := reservationCalls
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if gotReservations != 1 {
		t.Fatalf("external decoded reservation calls = %d, want 1", gotReservations)
	}
	if gotReleases != 1 {
		t.Fatalf("external decoded reservation release calls = %d, want 1", gotReleases)
	}

	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("decoded in-flight calls after all cancellations = %d, want 0", remaining)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("local decoded budget after all cancellations = %d, want 0", used)
	}
}

func TestDecodedObjectStreamCanceledProducerReleasesExternalReservationBeforeWaiterRetry(t *testing.T) {
	reserveEntered := make(chan struct{})
	allowReservationReturn := make(chan struct{})
	var releaseGateOnce sync.Once
	releaseGate := func() {
		releaseGateOnce.Do(func() { close(allowReservationReturn) })
	}
	t.Cleanup(releaseGate)

	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	secondReservationBeforeFirstRelease := false
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
			call := reservationCalls
			if call == 2 && releaseCalls != 1 {
				secondReservationBeforeFirstRelease = true
			}
			callbackMu.Unlock()
			if call == 1 {
				close(reserveEntered)
				<-allowReservationReturn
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

	key := Reference{ObjectNumber: 35}
	stream := Stream{Data: []byte("5 0 42")}
	producerCtx, cancelProducer := context.WithCancel(context.Background())
	t.Cleanup(cancelProducer)
	type result struct {
		data    []byte
		release func()
		err     error
	}
	producerDone := make(chan result, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(producerCtx, key, stream)
		producerDone <- result{data: data, release: release, err: acquireErr}
	}()
	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter external decoded reservation callback")
	}

	waiterDone := make(chan result, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		waiterDone <- result{data: data, release: release, err: acquireErr}
	}()
	deadline := time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[key]
		refs := 0
		if call != nil {
			refs = call.refs
		}
		resolver.mu.Unlock()
		if refs == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("producer/waiter references = %d, want 2", refs)
		}
		time.Sleep(time.Millisecond)
	}

	cancelProducer()
	releaseGate()

	select {
	case got := <-producerDone:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("canceled producer error = %v, want context.Canceled", got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("producer did not return after external reservation callback completed")
	}

	var waiterResult result
	select {
	case waiterResult = <-waiterDone:
		if waiterResult.err != nil {
			t.Fatalf("uncanceled waiter inherited producer cancellation: %v", waiterResult.err)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter did not retry after canceled producer released its external reservation")
	}
	if string(waiterResult.data) != "5 0 42" {
		t.Fatalf("waiter payload = %q, want %q", waiterResult.data, "5 0 42")
	}
	waiterResult.release()

	callbackMu.Lock()
	gotReservations := reservationCalls
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if gotReservations != 2 {
		t.Fatalf("external decoded reservation calls = %d, want 2", gotReservations)
	}
	if gotReleases != 2 {
		t.Fatalf("external decoded reservation release calls = %d, want 2", gotReleases)
	}
	if secondReservationBeforeFirstRelease {
		t.Fatal("replacement external reservation started before the canceled producer reservation was released")
	}

	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("decoded in-flight calls after retry lease release = %d, want 0", remaining)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("local decoded budget after canceled producer retry = %d, want 0", used)
	}
}

type cancelAtObjectStreamPublicationContext struct {
	context.Context
	mu               sync.Mutex
	calls            int
	canceled         bool
	publicationCheck chan struct{}
	allowPublication chan struct{}
	done             chan struct{}
	once             sync.Once
}

func (c *cancelAtObjectStreamPublicationContext) Err() error {
	c.mu.Lock()
	c.calls++
	call := c.calls
	canceled := c.canceled
	c.mu.Unlock()
	if canceled {
		return context.Canceled
	}
	if call == 5 { // acquire, two budget checks, decoder entry, then publication.
		close(c.publicationCheck)
		<-c.allowPublication
		c.mu.Lock()
		c.canceled = true
		c.mu.Unlock()
		c.once.Do(func() { close(c.done) })
		return context.Canceled
	}
	return nil
}

func (c *cancelAtObjectStreamPublicationContext) Done() <-chan struct{} {
	return c.done
}

func TestDecodedObjectStreamPostDecodeCancellationRetriesUncanceledWaiter(t *testing.T) {
	ctx := &cancelAtObjectStreamPublicationContext{
		Context:          context.Background(),
		publicationCheck: make(chan struct{}),
		allowPublication: make(chan struct{}),
		done:             make(chan struct{}),
	}
	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	secondReservationBeforeFirstRelease := false
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
			call := reservationCalls
			if call == 2 && releaseCalls != 1 {
				secondReservationBeforeFirstRelease = true
			}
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

	key := Reference{ObjectNumber: 38}
	stream := Stream{Data: []byte("5 0 42")}
	type result struct {
		data    []byte
		release func()
		err     error
	}
	producerDone := make(chan result, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
		producerDone <- result{data: data, release: release, err: acquireErr}
	}()
	select {
	case <-ctx.publicationCheck:
	case <-time.After(time.Second):
		t.Fatal("producer did not reach the post-decode publication check")
	}

	waiterDone := make(chan result, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		waiterDone <- result{data: data, release: release, err: acquireErr}
	}()
	deadline := time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[key]
		refs := 0
		if call != nil {
			refs = call.refs
		}
		resolver.mu.Unlock()
		if refs == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("producer/waiter references before publication = %d, want 2", refs)
		}
		time.Sleep(time.Millisecond)
	}
	close(ctx.allowPublication)

	select {
	case got := <-producerDone:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("canceled producer error = %v, want context.Canceled", got.err)
		}
		if got.data != nil {
			t.Fatalf("canceled producer returned payload %q", got.data)
		}
	case <-time.After(time.Second):
		t.Fatal("producer did not return after publication cancellation")
	}

	var waiterResult result
	select {
	case waiterResult = <-waiterDone:
		if waiterResult.err != nil {
			t.Fatalf("uncanceled waiter inherited producer cancellation: %v", waiterResult.err)
		}
	case <-time.After(time.Second):
		t.Fatal("uncanceled waiter did not retry after producer cancellation")
	}
	if string(waiterResult.data) != "5 0 42" {
		t.Fatalf("waiter payload = %q, want %q", waiterResult.data, "5 0 42")
	}
	if waiterResult.release == nil {
		t.Fatal("successful waiter returned nil release callback")
	}
	waiterResult.release()

	callbackMu.Lock()
	gotReservations := reservationCalls
	gotReleases := releaseCalls
	ordered := !secondReservationBeforeFirstRelease
	callbackMu.Unlock()
	if gotReservations != 2 || gotReleases != 2 {
		t.Fatalf("external decoded reservations/releases = %d/%d, want 2/2", gotReservations, gotReleases)
	}
	if !ordered {
		t.Fatal("replacement external reservation started before the canceled producer reservation was released")
	}

	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("decoded in-flight calls after waiter retry = %d, want 0", remaining)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("local decoded budget after waiter retry = %d, want 0", used)
	}
}

func TestDecodedObjectStreamReleasePanicWakesCanceledProducerWaiter(t *testing.T) {
	reserveEntered := make(chan struct{})
	allowReservationReturn := make(chan struct{})
	var reservationGateOnce sync.Once
	openReservation := func() {
		reservationGateOnce.Do(func() { close(allowReservationReturn) })
	}
	t.Cleanup(openReservation)
	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 16,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
			call := reservationCalls
			callbackMu.Unlock()
			if call == 1 {
				close(reserveEntered)
				<-allowReservationReturn
				return func() {
					callbackMu.Lock()
					releaseCalls++
					callbackMu.Unlock()
					panic("old decoded reservation release panic")
				}, nil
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

	key := Reference{ObjectNumber: 40}
	stream := Stream{Data: []byte("5 0 42")}
	producerCtx, cancelProducer := context.WithCancel(context.Background())
	t.Cleanup(cancelProducer)
	type result struct {
		data    []byte
		release func()
		err     error
	}
	producerDone := make(chan result, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(producerCtx, key, stream)
		producerDone <- result{data: data, release: release, err: acquireErr}
	}()
	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter external reservation callback")
	}

	newWaiter := func() (*gatedErrContext, <-chan result, <-chan any) {
		ctx := &gatedErrContext{
			Context: context.Background(),
			blockAt: 2,
			entered: make(chan struct{}),
			release: make(chan struct{}),
		}
		done := make(chan result, 1)
		panicked := make(chan any, 1)
		go func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					panicked <- recovered
				}
			}()
			data, _, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
			done <- result{data: data, release: release, err: acquireErr}
		}()
		return ctx, done, panicked
	}
	firstCtx, firstDone, firstPanic := newWaiter()
	secondCtx, _, secondPanic := newWaiter()
	var firstGateOnce, secondGateOnce sync.Once
	releaseFirstGate := func() { firstGateOnce.Do(func() { close(firstCtx.release) }) }
	releaseSecondGate := func() { secondGateOnce.Do(func() { close(secondCtx.release) }) }
	t.Cleanup(releaseFirstGate)
	t.Cleanup(releaseSecondGate)

	deadline := time.Now().Add(time.Second)
	var oldCall *decodedObjectStreamCall
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[key]
		refs := 0
		if call != nil {
			refs = call.refs
		}
		resolver.mu.Unlock()
		if refs == 3 {
			oldCall = call
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("producer/two waiter references = %d, want 3", refs)
		}
		time.Sleep(time.Millisecond)
	}

	cancelProducer()
	openReservation()
	select {
	case got := <-producerDone:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("canceled producer error = %v, want context.Canceled", got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("producer did not return after cancellation")
	}
	for name, ctx := range map[string]*gatedErrContext{"first": firstCtx, "second": secondCtx} {
		select {
		case <-ctx.entered:
		case <-time.After(time.Second):
			t.Fatalf("%s waiter did not reach its post-completion context check", name)
		}
	}

	releaseFirstGate()
	deadline = time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		refs := oldCall.refs
		resolver.mu.Unlock()
		if refs == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("remaining old-call references before final release = %d, want 1", refs)
		}
		time.Sleep(time.Millisecond)
	}

	releaseSecondGate()
	select {
	case got := <-secondPanic:
		if got != "old decoded reservation release panic" {
			t.Fatalf("final waiter panic = %v, want old decoded reservation release panic", got)
		}
	case <-time.After(time.Second):
		t.Fatal("final waiter did not propagate external release callback panic")
	}

	select {
	case got := <-firstDone:
		if got.err != nil {
			t.Fatalf("remaining waiter retry error after release panic = %v", got.err)
		}
		if string(got.data) != "5 0 42" {
			t.Fatalf("remaining waiter payload = %q, want %q", got.data, "5 0 42")
		}
		got.release()
	case got := <-firstPanic:
		t.Fatalf("remaining waiter panicked instead of retrying: %v", got)
	case <-time.After(time.Second):
		t.Fatal("remaining waiter stayed blocked after external release callback panic")
	}

	callbackMu.Lock()
	gotReservations := reservationCalls
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if gotReservations != 2 || gotReleases != 2 {
		t.Fatalf("external decoded reservations/releases = %d/%d, want 2/2", gotReservations, gotReleases)
	}
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remainingCalls != 0 {
		t.Fatalf("decoded in-flight calls after panic/retry = %d, want 0", remainingCalls)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("local decoded budget after panic/retry = %d, want 0", used)
	}
}

func TestDecodedObjectStreamCanceledProducerWaitsForAllWaiterLeasesBeforeRetry(t *testing.T) {
	reserveEntered := make(chan struct{})
	allowReservationReturn := make(chan struct{})
	var reservationGateOnce sync.Once
	openReservation := func() {
		reservationGateOnce.Do(func() { close(allowReservationReturn) })
	}
	t.Cleanup(openReservation)

	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	secondReservation := make(chan struct{})
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 16,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
			call := reservationCalls
			callbackMu.Unlock()
			if call == 1 {
				close(reserveEntered)
				<-allowReservationReturn
			} else if call == 2 {
				close(secondReservation)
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

	key := Reference{ObjectNumber: 39}
	stream := Stream{Data: []byte("5 0 42")}
	producerCtx, cancelProducer := context.WithCancel(context.Background())
	t.Cleanup(cancelProducer)
	type result struct {
		data    []byte
		release func()
		err     error
	}
	producerDone := make(chan result, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(producerCtx, key, stream)
		producerDone <- result{data: data, release: release, err: acquireErr}
	}()
	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter external decoded reservation callback")
	}

	newWaiter := func() (*gatedErrContext, <-chan result) {
		ctx := &gatedErrContext{
			Context: context.Background(),
			blockAt: 2,
			entered: make(chan struct{}),
			release: make(chan struct{}),
		}
		done := make(chan result, 1)
		go func() {
			data, _, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
			done <- result{data: data, release: release, err: acquireErr}
		}()
		return ctx, done
	}
	firstCtx, firstDone := newWaiter()
	secondCtx, secondDone := newWaiter()

	deadline := time.Now().Add(time.Second)
	var oldCall *decodedObjectStreamCall
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[key]
		refs := 0
		if call != nil {
			refs = call.refs
		}
		resolver.mu.Unlock()
		if refs == 3 {
			oldCall = call
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("producer/two waiter references = %d, want 3", refs)
		}
		time.Sleep(time.Millisecond)
	}

	cancelProducer()
	openReservation()
	select {
	case got := <-producerDone:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("canceled producer error = %v, want context.Canceled", got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("producer did not return after external reservation callback completed")
	}
	for name, ctx := range map[string]*gatedErrContext{"first": firstCtx, "second": secondCtx} {
		select {
		case <-ctx.entered:
		case <-time.After(time.Second):
			t.Fatalf("%s waiter did not reach its post-completion context check", name)
		}
	}

	close(firstCtx.release)
	deadline = time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		refs := oldCall.refs
		resolver.mu.Unlock()
		if refs == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("remaining old-call waiter references = %d, want 1", refs)
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-secondReservation:
		t.Fatal("replacement reservation started before the final old-call waiter released its lease")
	case <-time.After(50 * time.Millisecond):
	}

	close(secondCtx.release)
	var firstResult, secondResult result
	for name, target := range map[string]<-chan result{"first": firstDone, "second": secondDone} {
		select {
		case got := <-target:
			if got.err != nil {
				t.Fatalf("%s waiter retry error = %v", name, got.err)
			}
			if string(got.data) != "5 0 42" {
				t.Fatalf("%s waiter payload = %q, want %q", name, got.data, "5 0 42")
			}
			if name == "first" {
				firstResult = got
			} else {
				secondResult = got
			}
		case <-time.After(time.Second):
			t.Fatalf("%s waiter did not complete after all old leases were released", name)
		}
	}
	firstResult.release()
	secondResult.release()

	callbackMu.Lock()
	gotReservations := reservationCalls
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if gotReservations != 2 || gotReleases != 2 {
		t.Fatalf("external decoded reservations/releases = %d/%d, want 2/2", gotReservations, gotReleases)
	}
	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("decoded in-flight calls after both waiter retries = %d, want 0", remaining)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("local decoded budget after both waiter retries = %d, want 0", used)
	}
}

func TestObjectResolverReleasesCacheLeaseReturnedWithReservationError(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reservationErr := errors.New("parent cache reservation rejected")
	var mu sync.Mutex
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			return func() {
				mu.Lock()
				releaseCalls++
				mu.Unlock()
			}, reservationErr
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	got, err := resolver.Resolve(Reference{ObjectNumber: 1})
	if err != nil {
		t.Fatalf("cache reservation rejection must not fail object resolution: %v", err)
	}
	if got.Value != (Null{}) {
		t.Fatalf("resolved value = %#v, want null", got.Value)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("object cached after parent reservation rejection: objects=%d bytes=%d", resolver.CachedObjects(), resolver.CachedBytes())
	}

	mu.Lock()
	gotReleases := releaseCalls
	mu.Unlock()
	if gotReleases != 1 {
		t.Fatalf("cache reservation release calls = %d, want exactly 1", gotReleases)
	}
	resolver.mu.Lock()
	remainingInflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if remainingInflight != 0 {
		t.Fatalf("in-flight calls after rejected cache reservation = %d, want 0", remainingInflight)
	}
}

func TestDecodedObjectStreamReleasesLeaseReturnedWithReservationError(t *testing.T) {
	reservationErr := errors.New("parent decoded budget reservation rejected")
	var mu sync.Mutex
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
		ReserveDecodedBytes: func(int64) (func(), error) {
			return func() {
				mu.Lock()
				releaseCalls++
				mu.Unlock()
			}, reservationErr
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	key := Reference{ObjectNumber: 41}
	_, _, release, err := resolver.acquireDecodedObjectStream(context.Background(), key, Stream{Data: []byte("5 0 42")})
	if !errors.Is(err, reservationErr) {
		t.Fatalf("decoded reservation error = %v, want %v", err, reservationErr)
	}
	if release == nil {
		t.Fatal("failed decoded reservation returned a nil release function")
	}
	// The error path returns a harmless no-op release; it must not own the
	// external reservation that was already returned to the parent budget.
	release()

	mu.Lock()
	gotReleases := releaseCalls
	mu.Unlock()
	if gotReleases != 1 {
		t.Fatalf("external decoded reservation release calls = %d, want exactly 1", gotReleases)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("local decoded budget after rejected reservation = %d, want 0", used)
	}
	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("decoded in-flight entries after rejected reservation = %d, want 0", remaining)
	}
}

func TestObjectResolverReadReservationReleasesLeaseReturnedWithError(t *testing.T) {
	data := []byte("data")
	reservationErr := errors.New("parent read budget rejected")
	var mu sync.Mutex
	reserveCalls := 0
	releaseCalls := 0
	readCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		mu.Lock()
		readCalls++
		mu.Unlock()
		return bytes.NewReader(data).ReadAt(p, off)
	})
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{}, ResolverOptions{
		InitialReadBytes:       int64(len(data)),
		MaxObjectBytes:         int64(len(data)),
		MaxConcurrentReadBytes: int64(len(data)),
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			mu.Lock()
			reserveCalls++
			mu.Unlock()
			return func() {
				mu.Lock()
				releaseCalls++
				mu.Unlock()
			}, reservationErr
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	got, n, readErr, release := resolver.readAtWindowContext(context.Background(), int64(len(data)), 0, true)
	if !errors.Is(readErr, reservationErr) {
		t.Fatalf("read reservation error = %v, want %v", readErr, reservationErr)
	}
	if got != nil || n != 0 {
		t.Fatalf("read result = %q, %d; want nil, 0 when parent reservation fails", got, n)
	}
	if release == nil {
		t.Fatal("failed read reservation returned a nil release function")
	}
	release()

	mu.Lock()
	gotReserveCalls, gotReleaseCalls, gotReadCalls := reserveCalls, releaseCalls, readCalls
	mu.Unlock()
	if gotReserveCalls != 1 || gotReleaseCalls != 1 || gotReadCalls != 0 {
		t.Fatalf("reserve/release/ReaderAt calls = %d/%d/%d, want 1/1/0", gotReserveCalls, gotReleaseCalls, gotReadCalls)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("local read reservations after rejected parent lease = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
}

func TestObjectResolverReadReservationErrorReleasePanicReturnsLocalBudget(t *testing.T) {
	data := []byte("data")
	releasePanic := "parent read lease release panic"
	var mu sync.Mutex
	releaseCalls := 0
	readCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		mu.Lock()
		readCalls++
		mu.Unlock()
		return bytes.NewReader(data).ReadAt(p, off)
	})
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{}, ResolverOptions{
		InitialReadBytes:       int64(len(data)),
		MaxObjectBytes:         int64(len(data)),
		MaxConcurrentReadBytes: int64(len(data)),
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			return func() {
				mu.Lock()
				releaseCalls++
				mu.Unlock()
				panic(releasePanic)
			}, errors.New("parent read reservation rejected")
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	func() {
		defer func() {
			if got := recover(); got != releasePanic {
				t.Fatalf("release panic = %v, want %q", got, releasePanic)
			}
		}()
		_, _, _, _ = resolver.readAtWindowContext(context.Background(), int64(len(data)), 0, true)
	}()

	mu.Lock()
	gotReleaseCalls, gotReadCalls := releaseCalls, readCalls
	mu.Unlock()
	if gotReleaseCalls != 1 || gotReadCalls != 0 {
		t.Fatalf("release/ReaderAt calls = %d/%d, want 1/0", gotReleaseCalls, gotReadCalls)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("read reservations after release panic = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
}

func TestObjectResolverReadLeaseReleaseCallbackCanResolveAnotherObjectWithSingleSlot(t *testing.T) {
	data := []byte("1 0 obj 11 endobj\n2 0 obj 22 endobj")
	offset1 := strings.Index(string(data), "1 0 obj")
	offset2 := strings.Index(string(data), "2 0 obj")
	var resolver *ObjectResolver
	var releaseCalls int
	var nestedObject IndirectObject
	var nestedErr error
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(offset1)},
		2: {Kind: XRefInUse, Offset: uint64(offset2)},
	}}, ResolverOptions{
		InitialReadBytes:       64,
		MaxObjectBytes:         64,
		MaxConcurrentReads:     1,
		MaxConcurrentReadBytes: 64,
		ReserveReadBytes: func(int64) (func(), error) {
			return func() {
				releaseCalls++
				if releaseCalls == 1 {
					nestedObject, nestedErr = resolver.Resolve(Reference{ObjectNumber: 2})
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	first, err := resolver.Resolve(Reference{ObjectNumber: 1})
	if err != nil {
		t.Fatalf("resolve first object: %v", err)
	}
	if got, ok := first.Value.(Number); !ok || got != Number(11) {
		t.Fatalf("first object value = %#v, want 11", first.Value)
	}
	if nestedErr != nil {
		t.Fatalf("reentrant resolve from parent read release: %v", nestedErr)
	}
	if got, ok := nestedObject.Value.(Number); !ok || got != Number(22) {
		t.Fatalf("reentrant object value = %#v, want 22", nestedObject.Value)
	}
	if releaseCalls != 2 {
		t.Fatalf("parent read release calls = %d, want 2", releaseCalls)
	}
	if used := resolver.CachedObjects(); used != 2 {
		t.Fatalf("cached objects after reentrant resolves = %d, want 2", used)
	}
	resolver.readBudget.mu.Lock()
	usedBytes := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if usedBytes != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("local read reservations after reentrant resolves = (%d bytes, %d slots), want (0, 0)", usedBytes, len(resolver.readSlots))
	}
}

func TestDecodedObjectStreamReservationErrorReleasePanicWakesWaiters(t *testing.T) {
	reservationErr := errors.New("parent decoded budget reservation rejected")
	const waiterCount = 8
	reservationStarted := make(chan struct{})
	allowReservationReturn := make(chan struct{})
	var unblockOnce sync.Once
	unblockReservation := func() { unblockOnce.Do(func() { close(allowReservationReturn) }) }
	defer unblockReservation()

	var mu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
		ReserveDecodedBytes: func(int64) (func(), error) {
			mu.Lock()
			reservationCalls++
			mu.Unlock()
			close(reservationStarted)
			<-allowReservationReturn
			return func() {
				mu.Lock()
				releaseCalls++
				mu.Unlock()
				panic("decoded reservation error release panic")
			}, reservationErr
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	key := Reference{ObjectNumber: 43}
	producerPanic := make(chan any, 1)
	go func() {
		defer func() { producerPanic <- recover() }()
		_, _, _, _ = resolver.acquireDecodedObjectStream(context.Background(), key, Stream{Data: []byte("5 0 43")})
	}()
	<-reservationStarted

	waiterErrors := make(chan error, waiterCount)
	for i := 0; i < waiterCount; i++ {
		go func() {
			_, _, release, err := resolver.acquireDecodedObjectStream(context.Background(), key, Stream{Data: []byte("5 0 43")})
			if release != nil {
				release()
			}
			waiterErrors <- err
		}()
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.decodedObjectStreams[key]
		refs := 0
		if call != nil {
			refs = call.refs
		}
		resolver.mu.Unlock()
		if refs == waiterCount+1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("joined decoded-stream waiters = %d, want %d", refs-1, waiterCount)
		}
		time.Sleep(time.Millisecond)
	}

	unblockReservation()
	if got := <-producerPanic; got != "decoded reservation error release panic" {
		t.Fatalf("producer reservation release panic = %v, want decoded reservation error release panic", got)
	}
	for i := 0; i < waiterCount; i++ {
		err := <-waiterErrors
		if err == nil || !strings.Contains(err.Error(), "decoded reservation error release panic") {
			t.Fatalf("waiter %d error = %v, want decoded reservation release panic diagnostic", i, err)
		}
	}

	mu.Lock()
	gotReservations, gotReleases := reservationCalls, releaseCalls
	mu.Unlock()
	if gotReservations != 1 || gotReleases != 1 {
		t.Fatalf("external decoded reservations/releases = %d/%d, want 1/1", gotReservations, gotReleases)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("local decoded budget after waiter cleanup = %d, want 0", used)
	}
	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("decoded in-flight entries after waiter cleanup = %d, want 0", remaining)
	}
}

func TestDecodedObjectStreamReservationErrorReleasePanicCleansUpAndRetries(t *testing.T) {
	reservationErr := errors.New("parent decoded budget reservation rejected")
	var mu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
		ReserveDecodedBytes: func(int64) (func(), error) {
			mu.Lock()
			reservationCalls++
			call := reservationCalls
			mu.Unlock()
			if call == 1 {
				return func() {
					mu.Lock()
					releaseCalls++
					mu.Unlock()
					panic("decoded reservation error release panic")
				}, reservationErr
			}
			return nil, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	key := Reference{ObjectNumber: 42}
	func() {
		defer func() {
			if got := recover(); got != "decoded reservation error release panic" {
				t.Fatalf("reservation release panic = %v, want decoded reservation error release panic", got)
			}
		}()
		_, _, _, _ = resolver.acquireDecodedObjectStream(context.Background(), key, Stream{Data: []byte("5 0 42")})
	}()

	mu.Lock()
	gotReservations, gotReleases := reservationCalls, releaseCalls
	mu.Unlock()
	if gotReservations != 1 || gotReleases != 1 {
		t.Fatalf("external decoded reservations/releases after panic = %d/%d, want 1/1", gotReservations, gotReleases)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("local decoded budget after reservation release panic = %d, want 0", used)
	}
	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("decoded in-flight entries after reservation release panic = %d, want 0", remaining)
	}

	decoded, _, release, err := resolver.acquireDecodedObjectStream(context.Background(), key, Stream{Data: []byte("5 0 42")})
	if err != nil {
		t.Fatalf("retry after reservation release panic: %v", err)
	}
	if string(decoded) != "5 0 42" {
		t.Fatalf("retry decoded payload = %q, want %q", decoded, "5 0 42")
	}
	release()

	mu.Lock()
	gotReservations, gotReleases = reservationCalls, releaseCalls
	mu.Unlock()
	if gotReservations != 2 || gotReleases != 1 {
		t.Fatalf("external decoded reservations/releases after retry = %d/%d, want 2/1", gotReservations, gotReleases)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used = resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("local decoded budget after successful retry release = %d, want 0", used)
	}
	resolver.mu.Lock()
	remaining = len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("decoded in-flight entries after successful retry = %d, want 0", remaining)
	}
}

func TestObjectResolverAdmittedWaiterCancellationAfterClose(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	firstReadStarted := make(chan struct{}, 1)
	allowFirstRead := make(chan struct{})
	var readMu sync.Mutex
	readCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readMu.Lock()
		readCalls++
		call := readCalls
		readMu.Unlock()
		if call == 1 {
			firstReadStarted <- struct{}{}
			<-allowFirstRead
		}
		return bytes.NewReader(data).ReadAt(p, off)
	})
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		InitialReadBytes:       64,
		MaxObjectBytes:         64,
		MaxConcurrentReadBytes: 64,
		MaxConcurrentReads:     1,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := Reference{ObjectNumber: 7}

	producerCtx, cancelProducer := context.WithCancel(context.Background())
	defer cancelProducer()
	producerDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(producerCtx, ref)
		producerDone <- resolveErr
	}()
	select {
	case <-firstReadStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter ReaderAt")
	}

	waiterBaseCtx, cancelWaiter := context.WithCancel(context.Background())
	defer cancelWaiter()
	waiterCtx := &gatedErrContext{
		Context: waiterBaseCtx,
		blockAt: 3,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	var releaseFirstRead sync.Once
	releaseFirst := func() { releaseFirstRead.Do(func() { close(allowFirstRead) }) }
	var releaseWaiterGate sync.Once
	releaseWaiter := func() { releaseWaiterGate.Do(func() { close(waiterCtx.release) }) }
	t.Cleanup(func() {
		releaseFirst()
		releaseWaiter()
	})
	waiterDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(waiterCtx, ref)
		waiterDone <- resolveErr
	}()

	admissionDeadline := time.After(2 * time.Second)
	for {
		select {
		case <-admissionDeadline:
			t.Fatal("waiter did not complete its admission checks")
		default:
		}
		waiterCtx.mu.Lock()
		calls := waiterCtx.calls
		waiterCtx.mu.Unlock()
		if calls >= 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}

	cancelProducer()
	releaseFirst()
	select {
	case err := <-producerDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("producer error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled producer did not finish")
	}
	select {
	case <-waiterCtx.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not reach post-producer context check")
	}

	if err := resolver.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	cancelWaiter()
	releaseWaiter()
	select {
	case err := <-waiterDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled waiter did not finish after Close")
	}

	readMu.Lock()
	gotReadCalls := readCalls
	readMu.Unlock()
	if gotReadCalls != 1 {
		t.Fatalf("ReaderAt calls = %d, want 1 (canceled waiter must not retry)", gotReadCalls)
	}
	if resolver.CachedObjects() != 0 {
		t.Fatalf("cached objects after Close = %d, want 0", resolver.CachedObjects())
	}
	resolver.mu.Lock()
	inflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("in-flight resolutions = %d, want 0", inflight)
	}
}

func TestObjectResolverIndependentAdmittedWaitersAcrossClose(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	firstReadStarted := make(chan struct{}, 1)
	allowFirstRead := make(chan struct{})
	var releaseFirstOnce sync.Once
	releaseFirst := func() { releaseFirstOnce.Do(func() { close(allowFirstRead) }) }
	t.Cleanup(releaseFirst)
	var readMu sync.Mutex
	readCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readMu.Lock()
		readCalls++
		call := readCalls
		readMu.Unlock()
		if call == 1 {
			firstReadStarted <- struct{}{}
			<-allowFirstRead
		}
		return bytes.NewReader(data).ReadAt(p, off)
	})
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		InitialReadBytes:       64,
		MaxObjectBytes:         64,
		MaxConcurrentReadBytes: 64,
		MaxConcurrentReads:     1,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := Reference{ObjectNumber: 7}

	producerCtx, cancelProducer := context.WithCancel(context.Background())
	defer cancelProducer()
	producerDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(producerCtx, ref)
		producerDone <- resolveErr
	}()
	select {
	case <-firstReadStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter ReaderAt")
	}

	type waiter struct {
		ctx     *gatedErrContext
		cancel  context.CancelFunc
		done    chan error
		release func()
	}
	waiters := make([]waiter, 2)
	for i := range waiters {
		base, cancel := context.WithCancel(context.Background())
		ctx := &gatedErrContext{
			Context: base,
			blockAt: 3,
			entered: make(chan struct{}),
			release: make(chan struct{}),
		}
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(ctx.release) }) }
		waiters[i] = waiter{ctx: ctx, cancel: cancel, done: make(chan error, 1), release: release}
		t.Cleanup(func() {
			cancel()
			release()
		})
		go func(w *waiter) {
			_, resolveErr := resolver.ResolveContext(w.ctx, ref)
			w.done <- resolveErr
		}(&waiters[i])
	}

	admissionDeadline := time.After(2 * time.Second)
	for i := range waiters {
		for {
			select {
			case <-admissionDeadline:
				t.Fatalf("waiter %d did not complete admission checks", i)
			default:
			}
			waiters[i].ctx.mu.Lock()
			calls := waiters[i].ctx.calls
			waiters[i].ctx.mu.Unlock()
			if calls >= 2 {
				break
			}
			time.Sleep(time.Millisecond)
		}
	}
	resolver.mu.Lock()
	inflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 1 {
		t.Fatalf("in-flight resolutions before producer cancellation = %d, want 1", inflight)
	}

	cancelProducer()
	releaseFirst()
	select {
	case err := <-producerDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("producer error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled producer did not finish")
	}
	for i := range waiters {
		select {
		case <-waiters[i].ctx.entered:
		case <-time.After(2 * time.Second):
			t.Fatalf("waiter %d did not reach post-producer context check", i)
		}
	}

	if err := resolver.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waiters[0].cancel()
	waiters[0].release()
	waiters[1].release()
	for i := range waiters {
		select {
		case err := <-waiters[i].done:
			if i == 0 && !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled waiter error = %v, want context.Canceled", err)
			}
			if i == 1 && err != nil {
				t.Fatalf("active waiter failed to retry after Close: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("waiter %d did not finish after Close", i)
		}
	}

	readMu.Lock()
	gotReadCalls := readCalls
	readMu.Unlock()
	if gotReadCalls != 2 {
		t.Fatalf("ReaderAt calls = %d, want 2 (only the active waiter retries)", gotReadCalls)
	}
	if resolver.CachedObjects() != 0 {
		t.Fatalf("cached objects after Close = %d, want 0", resolver.CachedObjects())
	}
	resolver.mu.Lock()
	inflight = len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("in-flight resolutions = %d, want 0", inflight)
	}
}

func TestDecodedObjectStreamIndependentWaitersAcrossClose(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := resolver.decodedObjectStreamBudget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}
	blockerHeld := true
	t.Cleanup(func() {
		if blockerHeld {
			resolver.decodedObjectStreamBudget.release(8)
		}
	})

	key := Reference{ObjectNumber: 43}
	stream := Stream{Data: []byte("payload")}
	type result struct {
		data    []byte
		release func()
		err     error
	}
	producerCtx, cancelProducer := context.WithCancel(context.Background())
	t.Cleanup(cancelProducer)
	producerDone := make(chan result, 1)
	go func() {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(producerCtx, key, stream)
		producerDone <- result{data: data, release: release, err: acquireErr}
	}()
	deadline := time.Now().Add(time.Second)
	var original *decodedObjectStreamCall
	for {
		resolver.mu.Lock()
		original = resolver.decodedObjectStreams[key]
		resolver.mu.Unlock()
		if original != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("decoded producer did not publish its in-flight call")
		}
		time.Sleep(time.Millisecond)
	}

	type waiter struct {
		ctx     *gatedErrContext
		cancel  context.CancelFunc
		done    chan result
		release func()
	}
	waiters := make([]waiter, 2)
	for i := range waiters {
		base, cancel := context.WithCancel(context.Background())
		ctx := &gatedErrContext{
			Context: base,
			blockAt: 2,
			entered: make(chan struct{}),
			release: make(chan struct{}),
		}
		var releaseOnce sync.Once
		openGate := func() { releaseOnce.Do(func() { close(ctx.release) }) }
		waiters[i] = waiter{ctx: ctx, cancel: cancel, done: make(chan result, 1), release: openGate}
		t.Cleanup(func() {
			cancel()
			openGate()
		})
		go func(w *waiter) {
			data, _, release, acquireErr := resolver.acquireDecodedObjectStream(w.ctx, key, stream)
			w.done <- result{data: data, release: release, err: acquireErr}
		}(&waiters[i])
	}

	deadline = time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		refs := original.refs
		resolver.mu.Unlock()
		if refs == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("producer/two waiter references = %d, want 3", refs)
		}
		time.Sleep(time.Millisecond)
	}

	cancelProducer()
	select {
	case got := <-producerDone:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("producer error = %v, want context.Canceled", got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled decoded producer did not return")
	}
	for i := range waiters {
		select {
		case <-waiters[i].ctx.entered:
		case <-time.After(time.Second):
			t.Fatalf("waiter %d did not reach its post-completion context check", i)
		}
	}

	if err := resolver.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waiters[0].cancel()
	resolver.decodedObjectStreamBudget.release(8)
	blockerHeld = false
	for i := range waiters {
		waiters[i].release()
	}

	select {
	case got := <-waiters[0].done:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("canceled waiter error = %v, want context.Canceled", got.err)
		}
		if got.release != nil {
			got.release()
		}
	case <-time.After(time.Second):
		t.Fatal("canceled waiter did not finish after Close")
	}
	var active result
	select {
	case active = <-waiters[1].done:
		if active.err != nil {
			t.Fatalf("active admitted waiter failed to retry after Close: %v", active.err)
		}
	case <-time.After(time.Second):
		t.Fatal("active admitted waiter did not finish its retry after Close")
	}
	if string(active.data) != "payload" {
		t.Fatalf("active waiter payload = %q, want payload", active.data)
	}
	if active.release == nil {
		t.Fatal("active waiter returned a nil decoded lease release")
	}
	active.release()

	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("decoded in-flight calls after waiter completion = %d, want 0", remaining)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded budget after waiter completion = %d, want 0", used)
	}
}

func TestDecodedObjectStreamRetriesIterativelyAfterRepeatedProducerCancellation(t *testing.T) {
	const retries = 32
	allowReservations := make([]chan struct{}, retries+1)
	for i := range allowReservations {
		allowReservations[i] = make(chan struct{})
	}
	reservationEntered := make(chan int, retries+1)
	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           8,
		MaxConcurrentDecodedObjectStreamBytes: 8,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			call := reservationCalls
			reservationCalls++
			callbackMu.Unlock()
			reservationEntered <- call
			<-allowReservations[call]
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

	key := Reference{ObjectNumber: 44}
	stream := Stream{Data: []byte("payload")}
	type result struct {
		data    []byte
		release func()
		err     error
	}
	cancellations := make([]context.CancelFunc, retries+1)
	t.Cleanup(func() {
		for _, cancel := range cancellations {
			if cancel != nil {
				cancel()
			}
		}
		for _, allow := range allowReservations {
			select {
			case <-allow:
			default:
				close(allow)
			}
		}
	})

	currentCtx, currentCancel := context.WithCancel(context.Background())
	cancellations[0] = currentCancel
	currentDone := make(chan result, 1)
	go func(ctx context.Context) {
		data, _, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
		currentDone <- result{data: data, release: release, err: acquireErr}
	}(currentCtx)
	select {
	case call := <-reservationEntered:
		if call != 0 {
			t.Fatalf("first reservation call index = %d, want 0", call)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first producer did not enter external reservation callback")
	}

	for retry := 0; retry < retries; retry++ {
		nextCtx, nextCancel := context.WithCancel(context.Background())
		cancellations[retry+1] = nextCancel
		nextDone := make(chan result, 1)
		go func(ctx context.Context, done chan<- result) {
			data, _, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
			done <- result{data: data, release: release, err: acquireErr}
		}(nextCtx, nextDone)

		deadline := time.Now().Add(5 * time.Second)
		var oldCall *decodedObjectStreamCall
		for {
			resolver.mu.Lock()
			oldCall = resolver.decodedObjectStreams[key]
			refs := 0
			if oldCall != nil {
				refs = oldCall.refs
			}
			resolver.mu.Unlock()
			if refs == 2 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("retry %d waiter references = %d, want 2", retry, refs)
			}
			time.Sleep(time.Millisecond)
		}

		currentCancel()
		close(allowReservations[retry])
		select {
		case got := <-currentDone:
			if !errors.Is(got.err, context.Canceled) {
				t.Fatalf("producer at retry %d error = %v, want context.Canceled", retry, got.err)
			}
			if got.release != nil {
				got.release()
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("canceled producer at retry %d did not return", retry)
		}

		select {
		case call := <-reservationEntered:
			if call != retry+1 {
				t.Fatalf("reservation call index = %d, want %d", call, retry+1)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("waiter at retry %d did not become the next producer", retry)
		}
		currentCtx = nextCtx
		currentCancel = nextCancel
		currentDone = nextDone
	}

	close(allowReservations[retries])
	select {
	case got := <-currentDone:
		if got.err != nil {
			t.Fatalf("final producer after %d cancellations failed: %v", retries, got.err)
		}
		if string(got.data) != "payload" {
			t.Fatalf("final decoded payload = %q, want payload", got.data)
		}
		if got.release == nil {
			t.Fatal("final producer returned nil decoded lease release")
		}
		got.release()
	case <-time.After(5 * time.Second):
		t.Fatalf("final producer did not finish after %d cancellations", retries)
	}

	callbackMu.Lock()
	gotReservations := reservationCalls
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if gotReservations != retries+1 || gotReleases != retries+1 {
		t.Fatalf("external decoded reservations/releases = %d/%d, want %d/%d", gotReservations, gotReleases, retries+1, retries+1)
	}
	resolver.mu.Lock()
	remaining := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("decoded in-flight calls after repeated cancellation = %d, want 0", remaining)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded budget after repeated cancellation = %d, want 0", used)
	}
}

type budgetLockWaitContext struct {
	context.Context
	observed chan struct{}
	once     sync.Once
}

func (c *budgetLockWaitContext) Err() error {
	err := c.Context.Err()
	c.once.Do(func() { close(c.observed) })
	return err
}

func TestSourceReadBudgetAcquireHonorsCancellationWhileWaitingForMutex(t *testing.T) {
	for _, tc := range []struct {
		name    string
		acquire func(*sourceReadBudget, context.Context, int64) error
	}{
		{name: "blocking acquire", acquire: (*sourceReadBudget).acquire},
		{name: "nonblocking acquire", acquire: (*sourceReadBudget).tryAcquire},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget := newSourceReadBudget(8)
			budget.mu.Lock()

			base, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx := &budgetLockWaitContext{Context: base, observed: make(chan struct{})}
			done := make(chan error, 1)
			go func() { done <- tc.acquire(budget, ctx, 4) }()

			select {
			case <-ctx.observed:
			case <-time.After(time.Second):
				budget.mu.Unlock()
				t.Fatal("budget acquisition did not check context before waiting for mutex")
			}
			cancel()
			budget.mu.Unlock()

			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("acquire error = %v, want context.Canceled", err)
				}
			case <-time.After(time.Second):
				t.Fatal("canceled budget acquisition did not return")
			}

			budget.mu.Lock()
			used := budget.used
			budget.mu.Unlock()
			if used != 0 {
				t.Fatalf("reserved bytes after canceled acquisition = %d, want 0", used)
			}
		})
	}
}

func TestSourceReadBudgetRejectsInvalidReleaseWithoutCorruptingAccounting(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int64
	}{
		{name: "negative", size: -1},
		{name: "zero", size: 0},
		{name: "exceeds reservation", size: 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget := newSourceReadBudgetWithLabel(8, "test budget")
			if err := budget.acquire(context.Background(), 4); err != nil {
				t.Fatal(err)
			}
			budget.mu.Lock()
			waiters := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
			budget.mu.Unlock()

			func() {
				defer func() {
					if recovered := recover(); recovered == nil {
						t.Fatal("invalid release did not panic")
					}
				}()
				budget.release(tc.size)
			}()

			budget.mu.Lock()
			used := budget.used
			currentWaiters := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
			budget.mu.Unlock()
			if used != 4 {
				t.Fatalf("reserved bytes after rejected release = %d, want 4", used)
			}
			if len(currentWaiters) != len(waiters) {
				t.Fatalf("queued waiters after rejected release = %d, want %d", len(currentWaiters), len(waiters))
			}
			for i := range waiters {
				if currentWaiters[i] != waiters[i] {
					t.Fatal("rejected release modified the budget waiter queue")
				}
			}

			budget.release(4)
			if err := budget.acquire(context.Background(), 8); err != nil {
				t.Fatalf("budget was not reusable after valid release: %v", err)
			}
			budget.release(8)
		})
	}
}

// FuzzObjectResolverCompressedEntryXRefConsistency exercises the boundary
// between type-2 XRef entries and the referenced object-stream container.
// Successful resolutions must preserve the requested object identity; all
// malformed cross-reference/header combinations must fail without panicking.
func FuzzObjectResolverCompressedEntryXRefConsistency(f *testing.F) {
	f.Add(uint32(10), uint32(0), uint32(20), uint16(0), uint16(0))
	f.Add(uint32(10), uint32(1), uint32(20), uint16(0), uint16(0))
	f.Add(uint32(0), uint32(0), uint32(20), uint16(0), uint16(0))
	f.Add(uint32(10), uint32(0), uint32(19), uint16(0), uint16(0))
	f.Add(uint32(10), uint32(0), uint32(20), uint16(1), uint16(0))
	f.Add(uint32(10), uint32(0), uint32(20), uint16(0), uint16(1))

	f.Fuzz(func(t *testing.T, objectStreamNumber, objectStreamIndex, memberObjectNumber uint32, containerGeneration, compressedGeneration uint16) {
		header := []byte(fmt.Sprintf("%d 0 ", memberObjectNumber))
		payload := append(append([]byte(nil), header...), []byte("42")...)
		source := []byte(fmt.Sprintf(
			"10 0 obj\n<< /Type /ObjStm /N 1 /First %d /Length %d >>\nstream\n",
			len(header), len(payload),
		))
		source = append(source, payload...)
		source = append(source, []byte("\nendstream\nendobj\n")...)

		xref := XRefTable{Entries: map[uint32]XRefEntry{
			10: {Kind: XRefInUse, Offset: 0, Generation: containerGeneration},
			20: {
				Kind: XRefCompressed, ObjectStream: objectStreamNumber,
				ObjectStreamIndex: objectStreamIndex, Generation: compressedGeneration,
			},
		}}
		resolver, err := NewObjectResolver(bytes.NewReader(source), int64(len(source)), xref, ResolverOptions{
			MaxObjectBytes:                        1 << 20,
			MaxDecodedObjectStreamBytes:           1 << 20,
			MaxConcurrentDecodedObjectStreamBytes: 1 << 20,
		})
		if err != nil {
			t.Fatalf("NewObjectResolver() error = %v", err)
		}
		defer resolver.Close()

		object, err := resolver.Resolve(Reference{ObjectNumber: 20, Generation: 0})
		if err != nil {
			return
		}
		if object.ObjectNumber != 20 || object.Generation != 0 {
			t.Fatalf("resolved identity = %d %d, want 20 0", object.ObjectNumber, object.Generation)
		}
		if number, ok := object.Value.(Number); !ok || number != 42 {
			t.Fatalf("resolved value = %#v, want number 42", object.Value)
		}
	})
}

func TestObjectResolverCacheReservationCallbackCanCloseResolverBeforePublication(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	offset := uint64(bytes.Index(data, []byte("1 0 obj")))
	var resolver *ObjectResolver
	var closeErr error
	releaseCalls := 0

	var err error
	resolver, err = NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: offset},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			// The reservation callback runs before the in-flight result is
			// published. Closing here must prevent cache insertion without
			// losing the parsed result or leaking the acquired reservation.
			closeErr = resolver.Close()
			return func() {
				releaseCalls++
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	object, err := resolver.Resolve(Reference{ObjectNumber: 1})
	if err != nil {
		t.Fatalf("Resolve with reentrant reservation Close: %v", err)
	}
	if object.ObjectNumber != 1 || object.Value != (Null{}) {
		t.Fatalf("resolved object = (%d, %#v), want object 1 null", object.ObjectNumber, object.Value)
	}
	if closeErr != nil {
		t.Fatalf("Close from reservation callback: %v", closeErr)
	}
	if got := resolver.CachedObjects(); got != 0 {
		t.Fatalf("cached objects after reservation callback Close = %d, want 0", got)
	}
	if got := resolver.CachedBytes(); got != 0 {
		t.Fatalf("cached bytes after reservation callback Close = %d, want 0", got)
	}
	if releaseCalls != 1 {
		t.Fatalf("reservation release calls = %d, want 1", releaseCalls)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); !errors.Is(err, ErrObjectResolverClosed) {
		t.Fatalf("Resolve after reservation callback Close error = %v, want ErrObjectResolverClosed", err)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
	if releaseCalls != 1 {
		t.Fatalf("reservation release calls after repeated Close = %d, want 1", releaseCalls)
	}
}

func TestObjectResolverCloseDuringCacheReservationPanicReleasesInflightWaiters(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reservationEntered := make(chan struct{})
	allowPanic := make(chan struct{})
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			close(reservationEntered)
			<-allowPanic
			panic("cache reservation panic after Close")
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	producerDone := make(chan any, 1)
	go func() {
		defer func() { producerDone <- recover() }()
		_, _ = resolver.Resolve(Reference{ObjectNumber: 1})
	}()
	select {
	case <-reservationEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter cache reservation callback")
	}

	waiterCtx := &resolverWaiterContext{
		Context: context.Background(), secondErr: make(chan struct{}),
	}
	waiterDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(waiterCtx, Reference{ObjectNumber: 1})
		waiterDone <- resolveErr
	}()
	select {
	case <-waiterCtx.secondErr:
	case <-time.After(time.Second):
		t.Fatal("waiter did not join the in-flight resolution")
	}

	// The reservation callback runs outside resolver.mu. Close must finish
	// while the callback is blocked; its later panic must still publish an
	// error to the admitted waiter and remove the in-flight entry.
	closeDone := make(chan error, 1)
	go func() { closeDone <- resolver.Close() }()
	select {
	case closeErr := <-closeDone:
		if closeErr != nil {
			t.Fatalf("Close while reservation callback was blocked: %v", closeErr)
		}
	case <-time.After(time.Second):
		t.Fatal("Close waited for the external cache reservation callback")
	}
	close(allowPanic)

	select {
	case recovered := <-producerDone:
		if recovered != "cache reservation panic after Close" {
			t.Fatalf("producer panic = %v, want cache reservation panic after Close", recovered)
		}
	case <-time.After(time.Second):
		t.Fatal("producer did not propagate reservation callback panic")
	}
	select {
	case waiterErr := <-waiterDone:
		if waiterErr == nil || !strings.Contains(waiterErr.Error(), "resolution panicked: cache reservation panic after Close") {
			t.Fatalf("waiter error = %v, want published panic error", waiterErr)
		}
	case <-time.After(time.Second):
		t.Fatal("in-flight waiter remained blocked after reservation panic")
	}

	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after Close and reservation panic = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	resolver.mu.Lock()
	remainingInflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if remainingInflight != 0 {
		t.Fatalf("in-flight calls after Close and reservation panic = %d, want 0", remainingInflight)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); !errors.Is(err, ErrObjectResolverClosed) {
		t.Fatalf("Resolve after Close and reservation panic error = %v, want ErrObjectResolverClosed", err)
	}
}

func TestObjectResolverConcurrentCloseDuringCacheReservationPanic(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reservationEntered := make(chan struct{})
	allowPanic := make(chan struct{})
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			close(reservationEntered)
			<-allowPanic
			panic("cache reservation panic during concurrent Close")
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	producerDone := make(chan any, 1)
	go func() {
		defer func() { producerDone <- recover() }()
		_, _ = resolver.Resolve(Reference{ObjectNumber: 1})
	}()
	select {
	case <-reservationEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter cache reservation callback")
	}

	waiterCtx := &resolverWaiterContext{
		Context: context.Background(), secondErr: make(chan struct{}),
	}
	waiterDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(waiterCtx, Reference{ObjectNumber: 1})
		waiterDone <- resolveErr
	}()
	select {
	case <-waiterCtx.secondErr:
	case <-time.After(time.Second):
		t.Fatal("waiter did not join the in-flight resolution")
	}

	// Start repeated Close calls together while the external reservation
	// callback is still blocked. Every call must observe the closed state and
	// return without waiting for the callback or its eventual panic.
	const closeCallers = 3
	startClose := make(chan struct{})
	closeDone := make(chan error, closeCallers)
	for i := 0; i < closeCallers; i++ {
		go func() {
			<-startClose
			closeDone <- resolver.Close()
		}()
	}
	close(startClose)
	for i := 0; i < closeCallers; i++ {
		select {
		case closeErr := <-closeDone:
			if closeErr != nil {
				t.Fatalf("concurrent Close %d: %v", i+1, closeErr)
			}
		case <-time.After(time.Second):
			t.Fatalf("concurrent Close %d waited for the external cache reservation callback", i+1)
		}
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache while reservation callback is blocked = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}

	close(allowPanic)
	select {
	case recovered := <-producerDone:
		if recovered != "cache reservation panic during concurrent Close" {
			t.Fatalf("producer panic = %v, want original reservation panic", recovered)
		}
	case <-time.After(time.Second):
		t.Fatal("producer did not propagate reservation callback panic")
	}
	select {
	case waiterErr := <-waiterDone:
		if waiterErr == nil || !strings.Contains(waiterErr.Error(), "resolution panicked: cache reservation panic during concurrent Close") {
			t.Fatalf("waiter error = %v, want published original panic", waiterErr)
		}
	case <-time.After(time.Second):
		t.Fatal("in-flight waiter remained blocked after reservation panic")
	}

	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after concurrent Close and reservation panic = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	resolver.mu.Lock()
	remainingInflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if remainingInflight != 0 {
		t.Fatalf("in-flight calls after concurrent Close and reservation panic = %d, want 0", remainingInflight)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); !errors.Is(err, ErrObjectResolverClosed) {
		t.Fatalf("Resolve after concurrent Close and reservation panic error = %v, want ErrObjectResolverClosed", err)
	}
}

func TestObjectResolverConcurrentCloseDuringCacheReservationLeaseReleasePanic(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reservationEntered := make(chan struct{})
	allowReservation := make(chan struct{})
	var releaseMu sync.Mutex
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			close(reservationEntered)
			<-allowReservation
			return func() {
				releaseMu.Lock()
				releaseCalls++
				releaseMu.Unlock()
				panic("late cache lease release panic")
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	producerDone := make(chan any, 1)
	go func() {
		defer func() { producerDone <- recover() }()
		_, _ = resolver.Resolve(Reference{ObjectNumber: 1})
	}()
	select {
	case <-reservationEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter cache reservation callback")
	}

	waiterCtx := &resolverWaiterContext{
		Context: context.Background(), secondErr: make(chan struct{}),
	}
	type resolveResult struct {
		object IndirectObject
		err    error
	}
	waiterDone := make(chan resolveResult, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(waiterCtx, Reference{ObjectNumber: 1})
		waiterDone <- resolveResult{object: object, err: resolveErr}
	}()
	select {
	case <-waiterCtx.secondErr:
	case <-time.After(time.Second):
		t.Fatal("waiter did not join the in-flight resolution")
	}

	const closeCallers = 3
	startClose := make(chan struct{})
	closeDone := make(chan error, closeCallers)
	for i := 0; i < closeCallers; i++ {
		go func() {
			<-startClose
			closeDone <- resolver.Close()
		}()
	}
	close(startClose)
	for i := 0; i < closeCallers; i++ {
		select {
		case closeErr := <-closeDone:
			if closeErr != nil {
				t.Fatalf("concurrent Close %d: %v", i+1, closeErr)
			}
		case <-time.After(time.Second):
			t.Fatalf("concurrent Close %d waited for the external cache reservation callback", i+1)
		}
	}

	close(allowReservation)
	select {
	case recovered := <-producerDone:
		if recovered != "late cache lease release panic" {
			t.Fatalf("producer panic = %v, want late cache lease release panic", recovered)
		}
	case <-time.After(time.Second):
		t.Fatal("producer did not propagate late cache lease release panic")
	}
	select {
	case got := <-waiterDone:
		if got.err != nil {
			t.Fatalf("in-flight waiter error = %v, want published successful resolution", got.err)
		}
		if got.object.ObjectNumber != 1 || got.object.Value != (Null{}) {
			t.Fatalf("in-flight waiter object = (%d, %#v), want object 1 null", got.object.ObjectNumber, got.object.Value)
		}
	case <-time.After(time.Second):
		t.Fatal("in-flight waiter remained blocked after late lease release panic")
	}

	releaseMu.Lock()
	gotReleaseCalls := releaseCalls
	releaseMu.Unlock()
	if gotReleaseCalls != 1 {
		t.Fatalf("late cache lease release calls = %d, want exactly 1", gotReleaseCalls)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after concurrent Close and late release panic = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	resolver.mu.Lock()
	remainingInflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if remainingInflight != 0 {
		t.Fatalf("in-flight calls after concurrent Close and late release panic = %d, want 0", remainingInflight)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close after late lease release panic: %v", err)
	}
	releaseMu.Lock()
	gotReleaseCalls = releaseCalls
	releaseMu.Unlock()
	if gotReleaseCalls != 1 {
		t.Fatalf("late cache lease release calls after repeated Close = %d, want exactly 1", gotReleaseCalls)
	}
}

func TestObjectResolverCacheReservationPanicPreservesSurvivingWaiterAfterCancellation(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reservationEntered := make(chan struct{})
	allowPanic := make(chan struct{})
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			close(reservationEntered)
			<-allowPanic
			panic("cache reservation panic")
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	producerDone := make(chan any, 1)
	go func() {
		defer func() { producerDone <- recover() }()
		_, _ = resolver.Resolve(Reference{ObjectNumber: 1})
	}()
	select {
	case <-reservationEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter cache reservation callback")
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	canceledWaiterCtx := &resolverWaiterContext{
		Context: canceledCtx, secondErr: make(chan struct{}),
	}
	canceledWaiterDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(canceledWaiterCtx, Reference{ObjectNumber: 1})
		canceledWaiterDone <- resolveErr
	}()
	select {
	case <-canceledWaiterCtx.secondErr:
	case <-time.After(time.Second):
		t.Fatal("canceled waiter did not join the in-flight resolution")
	}

	survivorCtx := &resolverWaiterContext{
		Context: context.Background(), secondErr: make(chan struct{}),
	}
	survivorDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(survivorCtx, Reference{ObjectNumber: 1})
		survivorDone <- resolveErr
	}()
	select {
	case <-survivorCtx.secondErr:
	case <-time.After(time.Second):
		t.Fatal("surviving waiter did not join the in-flight resolution")
	}
	// Both waiter context checks run under resolver.mu. Reacquiring the mutex
	// proves both lookups have released it and are waiting on the same call.
	resolver.mu.Lock()
	resolver.mu.Unlock()

	cancel()
	select {
	case waiterErr := <-canceledWaiterDone:
		if !errors.Is(waiterErr, context.Canceled) {
			t.Fatalf("canceled waiter error = %v, want context.Canceled", waiterErr)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled waiter did not leave the in-flight call")
	}

	close(allowPanic)
	select {
	case recovered := <-producerDone:
		if recovered != "cache reservation panic" {
			t.Fatalf("producer panic = %v, want cache reservation panic", recovered)
		}
	case <-time.After(time.Second):
		t.Fatal("producer did not propagate reservation callback panic")
	}
	select {
	case waiterErr := <-survivorDone:
		if waiterErr == nil || !strings.Contains(waiterErr.Error(), "resolution panicked: cache reservation panic") {
			t.Fatalf("surviving waiter error = %v, want published reservation panic", waiterErr)
		}
	case <-time.After(time.Second):
		t.Fatal("surviving waiter remained blocked after reservation panic")
	}

	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after reservation panic = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	resolver.mu.Lock()
	remainingInflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if remainingInflight != 0 {
		t.Fatalf("in-flight calls after reservation panic = %d, want 0", remainingInflight)
	}
}

func TestObjectResolverCacheReservationPanicWakesWaitersAndAllowsRetry(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	ref := Reference{ObjectNumber: 1}
	reservationEntered := make(chan struct{})
	allowPanic := make(chan struct{})
	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
			call := reservationCalls
			callbackMu.Unlock()
			if call == 1 {
				close(reservationEntered)
				<-allowPanic
				panic("cache reservation panic")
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

	producerDone := make(chan any, 1)
	go func() {
		defer func() { producerDone <- recover() }()
		_, _ = resolver.Resolve(ref)
	}()

	select {
	case <-reservationEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter cache reservation callback")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waiterCtx := &observedDoneContext{Context: ctx, observed: make(chan struct{})}
	waiterDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(waiterCtx, ref)
		waiterDone <- resolveErr
	}()
	select {
	case <-waiterCtx.observed:
	case <-time.After(time.Second):
		t.Fatal("waiter did not join the in-flight resolution")
	}

	close(allowPanic)
	select {
	case recovered := <-producerDone:
		if recovered != "cache reservation panic" {
			t.Fatalf("producer panic = %v, want cache reservation panic", recovered)
		}
	case <-time.After(time.Second):
		t.Fatal("producer did not propagate reservation callback panic")
	}

	select {
	case waiterErr := <-waiterDone:
		if waiterErr == nil || !strings.Contains(waiterErr.Error(), "resolution panicked: cache reservation panic") {
			t.Fatalf("waiter error = %v, want published reservation panic", waiterErr)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter remained blocked after reservation callback panic")
	}

	object, err := resolver.Resolve(ref)
	if err != nil {
		t.Fatalf("retry after reservation callback panic: %v", err)
	}
	if object.ObjectNumber != 1 || object.Value != (Null{}) {
		t.Fatalf("retried object = (%d, %#v), want object 1 null", object.ObjectNumber, object.Value)
	}
	if got := resolver.CachedObjects(); got != 1 {
		t.Fatalf("cached objects after retry = %d, want 1", got)
	}

	callbackMu.Lock()
	gotReservations := reservationCalls
	callbackMu.Unlock()
	if gotReservations != 2 {
		t.Fatalf("reservation callback calls = %d, want 2", gotReservations)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	callbackMu.Lock()
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if gotReleases != 1 {
		t.Fatalf("reservation release calls = %d, want 1", gotReleases)
	}
}

func TestObjectResolverCacheReservationErrorReleasesReturnedLeaseAndRetriesUncached(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	ref := Reference{ObjectNumber: 1}
	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			defer callbackMu.Unlock()
			reservationCalls++
			if reservationCalls == 1 {
				return func() {
					callbackMu.Lock()
					releaseCalls++
					callbackMu.Unlock()
				}, errors.New("parent cache budget unavailable")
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

	object, err := resolver.Resolve(ref)
	if err != nil {
		t.Fatalf("Resolve with failed cache reservation: %v", err)
	}
	if object.ObjectNumber != 1 || object.Value != (Null{}) {
		t.Fatalf("resolved object = (%d, %#v), want object 1 null", object.ObjectNumber, object.Value)
	}
	if got := resolver.CachedObjects(); got != 0 {
		t.Fatalf("cached objects after reservation error = %d, want 0", got)
	}
	callbackMu.Lock()
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if gotReleases != 1 {
		t.Fatalf("release calls after reservation error = %d, want 1", gotReleases)
	}

	if _, err := resolver.Resolve(ref); err != nil {
		t.Fatalf("retry after cache reservation error: %v", err)
	}
	if got := resolver.CachedObjects(); got != 1 {
		t.Fatalf("cached objects after successful retry = %d, want 1", got)
	}
	callbackMu.Lock()
	gotReservations := reservationCalls
	callbackMu.Unlock()
	if gotReservations != 2 {
		t.Fatalf("reservation callback calls = %d, want 2", gotReservations)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	callbackMu.Lock()
	gotReleases = releaseCalls
	callbackMu.Unlock()
	if gotReleases != 2 {
		t.Fatalf("total release calls = %d, want 2", gotReleases)
	}
}

func TestObjectResolverCacheReservationErrorReleasePanicAllowsRetry(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	ref := Reference{ObjectNumber: 1}
	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
			call := reservationCalls
			callbackMu.Unlock()
			if call == 1 {
				return func() {
					callbackMu.Lock()
					releaseCalls++
					callbackMu.Unlock()
					panic("reservation rollback panic")
				}, errors.New("parent cache budget unavailable")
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

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _ = resolver.Resolve(ref)
	}()
	if recovered != "reservation rollback panic" {
		t.Fatalf("Resolve panic = %v, want reservation rollback panic", recovered)
	}
	if got := resolver.CachedObjects(); got != 0 {
		t.Fatalf("cached objects after rollback panic = %d, want 0", got)
	}

	object, err := resolver.Resolve(ref)
	if err != nil {
		t.Fatalf("retry after reservation rollback panic: %v", err)
	}
	if object.ObjectNumber != 1 || object.Value != (Null{}) {
		t.Fatalf("retried object = (%d, %#v), want object 1 null", object.ObjectNumber, object.Value)
	}
	if got := resolver.CachedObjects(); got != 1 {
		t.Fatalf("cached objects after retry = %d, want 1", got)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	callbackMu.Lock()
	gotReservations := reservationCalls
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if gotReservations != 2 {
		t.Fatalf("reservation callback calls = %d, want 2", gotReservations)
	}
	if gotReleases != 2 {
		t.Fatalf("reservation release calls = %d, want 2", gotReleases)
	}
}

func TestEstimateDictionaryAccountsForMapBucketOverhead(t *testing.T) {
	value := Dictionary{"K": Null{}}
	got := estimateDictionarySize(value)
	minimum := int64(320 + 64 + len("K") + 16)
	if got < minimum {
		t.Fatalf("dictionary estimate = %d, want at least %d for map header, bucket, key, and value", got, minimum)
	}

	large := make(Dictionary, 32)
	keyBytes := 0
	for i := 0; i < 32; i++ {
		key := fmt.Sprintf("Key%d", i)
		large[key] = Null{}
		keyBytes += len(key)
	}
	got = estimateDictionarySize(large)
	minimum = int64(320 + 32*64 + keyBytes + 32*16)
	if got < minimum {
		t.Fatalf("large dictionary estimate = %d, want at least %d for map storage and entries", got, minimum)
	}
}

func TestEstimateStreamTokenMetadataAccountsForMapBucketOverhead(t *testing.T) {
	stream := Stream{
		IntegerTokens: map[string]Token{
			"Length": {Raw: []byte("12")},
		},
		ArrayIntegerTokens: map[string][]Token{
			"W": {{Raw: []byte("0")}},
		},
		NestedIntegerTokens: map[string]Token{
			"DecodeParms.Predictor": {Raw: []byte("1")},
		},
	}
	got := estimateStreamTokenMetadataSize(stream)
	minimum := int64(3*320 + 3*64 + len("Length") + len("W") + len("DecodeParms.Predictor"))
	if got < minimum {
		t.Fatalf("stream token metadata estimate = %d, want at least %d for three map headers and buckets", got, minimum)
	}
}

func TestEstimateMapAccountingAcrossBucketGrowthBoundaries(t *testing.T) {
	for _, count := range []int{1, 8, 9, 16, 32, 64} {
		t.Run(fmt.Sprintf("entries_%d", count), func(t *testing.T) {
			dictionary := make(Dictionary, count)
			integerTokens := make(map[string]Token, count)
			arrayTokens := make(map[string][]Token, count)
			nestedTokens := make(map[string]Token, count)
			keyBytes := 0
			for i := 0; i < count; i++ {
				key := fmt.Sprintf("Key%d", i)
				keyBytes += len(key)
				dictionary[key] = Null{}
				integerTokens[key] = Token{}
				arrayTokens[key] = []Token{{}}
				nestedTokens[key] = Token{}
			}

			dictionaryMinimum := int64(320 + count*64 + keyBytes + count*16)
			if got := estimateDictionarySize(dictionary); got < dictionaryMinimum {
				t.Fatalf("dictionary estimate = %d, want at least %d for %d entries", got, dictionaryMinimum, count)
			}

			tokenSize := int64(unsafe.Sizeof(Token{}))
			for _, tc := range []struct {
				name   string
				stream Stream
			}{
				{name: "integer", stream: Stream{IntegerTokens: integerTokens}},
				{name: "array_integer", stream: Stream{ArrayIntegerTokens: arrayTokens}},
				{name: "nested_integer", stream: Stream{NestedIntegerTokens: nestedTokens}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					minimum := int64(320+count*64+keyBytes) + int64(count)*tokenSize
					if got := estimateStreamTokenMetadataSize(tc.stream); got < minimum {
						t.Fatalf("metadata estimate = %d, want at least %d for %d entries", got, minimum, count)
					}
				})
			}
		})
	}
}

func TestEstimateEmptyDictionaryMapStorage(t *testing.T) {
	if got := estimateDictionarySize(nil); got != 0 {
		t.Fatalf("nil dictionary estimate = %d, want 0", got)
	}
	if got := estimateDictionarySize(Dictionary{}); got < 64 {
		t.Fatalf("empty allocated dictionary estimate = %d, want map header allowance", got)
	}
}

func TestSourceReadBudgetRejectsWaiterQueueOverflow(t *testing.T) {
	budget := newSourceReadBudgetWithLabel(8, "test budget")
	budget.mu.Lock()
	budget.used = budget.limit
	budget.waiters = make([]*sourceReadBudgetWaiter, maxSourceReadBudgetWaiters)
	for i := range budget.waiters {
		budget.waiters[i] = &sourceReadBudgetWaiter{
			size:  1,
			ready: make(chan struct{}),
		}
	}
	budget.mu.Unlock()

	budget.mu.Lock()
	waiters := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()

	err := budget.acquire(context.Background(), 1)
	if err == nil || !strings.Contains(err.Error(), "waiter queue exceeds hard limit") {
		t.Fatalf("queue overflow error = %v, want hard-limit rejection", err)
	}

	budget.mu.Lock()
	used := budget.used
	currentWaiters := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if used != 8 {
		t.Fatalf("reserved bytes after queue overflow = %d, want 8", used)
	}
	if len(currentWaiters) != maxSourceReadBudgetWaiters {
		t.Fatalf("queued waiters after overflow = %d, want %d", len(currentWaiters), maxSourceReadBudgetWaiters)
	}
	for i := range waiters {
		if currentWaiters[i] != waiters[i] {
			t.Fatalf("queue overflow changed waiter at index %d", i)
		}
	}

	budget.mu.Lock()
	budget.waiters = nil
	budget.used = 0
	budget.mu.Unlock()

	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatalf("budget was not reusable after queue cleanup: %v", err)
	}
	budget.release(8)
	budget.mu.Lock()
	used = budget.used
	budget.mu.Unlock()
	if used != 0 {
		t.Fatalf("reserved bytes after recovery = %d, want 0", used)
	}
}

func TestSourceReadBudgetMaxInt64Boundary(t *testing.T) {
	const maxInt64 = int64(^uint64(0) >> 1)
	budget := newSourceReadBudget(maxInt64)
	ctx := context.Background()

	if err := budget.acquire(ctx, maxInt64); err != nil {
		t.Fatalf("acquire maximum int64 read budget: %v", err)
	}
	if got := budget.used; got != maxInt64 {
		t.Fatalf("used read bytes at maximum boundary = %d, want MaxInt64", got)
	}
	if err := budget.tryAcquire(ctx, 1); err == nil {
		t.Fatal("tryAcquire beyond maximum read budget succeeded, want rejection")
	}
	if got := budget.used; got != maxInt64 {
		t.Fatalf("used read bytes after rejected over-budget request = %d, want MaxInt64", got)
	}

	budget.release(maxInt64)
	if got := budget.used; got != 0 {
		t.Fatalf("used read bytes after maximum release = %d, want 0", got)
	}
	if err := budget.tryAcquire(ctx, maxInt64); err != nil {
		t.Fatalf("tryAcquire maximum int64 read budget after release: %v", err)
	}
	budget.release(maxInt64)
	if got := budget.used; got != 0 {
		t.Fatalf("used read bytes after second maximum release = %d, want 0", got)
	}
}

func TestSourceReadBudgetMaxInt64WaitersPreserveFIFO(t *testing.T) {
	const maxInt64 = int64(^uint64(0) >> 1)
	budget := newSourceReadBudget(maxInt64)
	ctx := context.Background()

	if err := budget.acquire(ctx, 2); err != nil {
		t.Fatalf("acquire initial bytes: %v", err)
	}
	firstReady := make(chan error, 1)
	go func() {
		firstReady <- budget.acquire(ctx, maxInt64-1)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 1)

	secondReady := make(chan error, 1)
	go func() {
		secondReady <- budget.acquire(ctx, 1)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 2)

	budget.release(1)
	select {
	case err := <-firstReady:
		if err != nil {
			t.Fatalf("acquire first MaxInt64-sized waiter: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("first waiter was not granted after capacity became available")
	}
	select {
	case err := <-secondReady:
		t.Fatalf("second waiter bypassed the first waiter: %v", err)
	default:
	}

	budget.release(maxInt64 - 1)
	select {
	case err := <-secondReady:
		if err != nil {
			t.Fatalf("acquire second waiter after first released: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("second waiter was not granted after first reservation was released")
	}
	budget.release(2)
	if got := budget.used; got != 0 {
		t.Fatalf("used read bytes after FIFO MaxInt64 waiter releases = %d, want 0", got)
	}
	if got := len(budget.waiters); got != 0 {
		t.Fatalf("queued waiters after FIFO MaxInt64 test = %d, want 0", got)
	}
}

func TestSourceReadBudgetMaxInt64CanceledHeadUnblocksFollower(t *testing.T) {
	const maxInt64 = int64(^uint64(0) >> 1)
	budget := newSourceReadBudget(maxInt64)
	if err := budget.acquire(context.Background(), 2); err != nil {
		t.Fatalf("acquire initial bytes: %v", err)
	}

	headCtx, cancelHead := context.WithCancel(context.Background())
	defer cancelHead()
	headReady := make(chan error, 1)
	go func() {
		headReady <- budget.acquire(headCtx, maxInt64-1)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 1)

	followerReady := make(chan error, 1)
	go func() {
		followerReady <- budget.acquire(context.Background(), 1)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 2)

	cancelHead()
	select {
	case err := <-headReady:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled head waiter error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled head waiter did not return")
	}

	select {
	case err := <-followerReady:
		if err != nil {
			t.Fatalf("follower was not granted after head cancellation: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("follower remained blocked after canceled head was removed")
	}

	budget.release(2)
	budget.release(1)
	if got := budget.used; got != 0 {
		t.Fatalf("used read bytes after canceled-head test = %d, want 0", got)
	}
	if got := len(budget.waiters); got != 0 {
		t.Fatalf("queued waiters after canceled-head test = %d, want 0", got)
	}
}

func TestSourceReadBudgetCanceledHeadGrantsFollowerFromPartialCapacity(t *testing.T) {
	budget := newSourceReadBudget(10)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}

	headCtx, cancelHead := context.WithCancel(context.Background())
	defer cancelHead()
	headDone := make(chan error, 1)
	go func() {
		headDone <- budget.acquire(headCtx, 6)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 1)

	followerAcquired := make(chan struct{})
	followerRelease := make(chan struct{})
	followerDone := make(chan error, 1)
	go func() {
		err := budget.acquire(context.Background(), 2)
		if err == nil {
			close(followerAcquired)
			<-followerRelease
			budget.release(2)
		}
		followerDone <- err
	}()
	waitForSourceReadBudgetWaiters(t, budget, 2)

	// Two bytes become available: enough for the follower, but not the
	// six-byte head. FIFO must keep the follower queued until head removal.
	budget.release(2)
	budget.mu.Lock()
	used := budget.used
	queued := len(budget.waiters)
	budget.mu.Unlock()
	if used != 6 || queued != 2 {
		t.Fatalf("state after partial release = (%d bytes, %d waiters), want (6, 2)", used, queued)
	}
	select {
	case <-followerAcquired:
		t.Fatal("follower bypassed the head while the head remained queued")
	default:
	}

	// Removing the blocked head must immediately re-run FIFO grants against
	// capacity already available; no additional release should be required.
	cancelHead()
	select {
	case err := <-headDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled head error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled head did not return")
	}
	select {
	case <-followerAcquired:
	case err := <-followerDone:
		t.Fatalf("follower acquisition failed: %v", err)
	case <-time.After(time.Second):
		t.Fatal("follower was not granted from capacity freed by head cancellation")
	}

	budget.mu.Lock()
	used = budget.used
	queued = len(budget.waiters)
	budget.mu.Unlock()
	if used != 8 || queued != 0 {
		t.Fatalf("state after follower grant = (%d bytes, %d waiters), want (8, 0)", used, queued)
	}

	close(followerRelease)
	select {
	case err := <-followerDone:
		if err != nil {
			t.Fatalf("follower completion error = %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("follower did not release its reservation")
	}
	budget.release(6)
	budget.mu.Lock()
	used = budget.used
	queued = len(budget.waiters)
	queueNil := budget.waiters == nil
	budget.mu.Unlock()
	if used != 0 || queued != 0 || !queueNil {
		t.Fatalf("final budget state = (%d bytes, %d waiters, queue nil %t), want (0, 0, true)", used, queued, queueNil)
	}
}

func TestSourceReadBudgetFullQueueHeadCancellationGrantsFirstFollower(t *testing.T) {
	const waiterCount = maxSourceReadBudgetWaiters
	const limit = int64(waiterCount + 1)
	budget := newSourceReadBudget(limit)
	if err := budget.acquire(context.Background(), limit); err != nil {
		t.Fatal(err)
	}

	type queuedWaiter struct {
		cancel context.CancelFunc
		done   chan error
	}
	waiters := make([]queuedWaiter, waiterCount)
	firstAcquired := make(chan struct{})
	firstRelease := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() {
		for i := range waiters {
			if waiters[i].cancel != nil {
				waiters[i].cancel()
			}
		}
		releaseOnce.Do(func() { close(firstRelease) })
	})

	headCtx, cancelHead := context.WithCancel(context.Background())
	waiters[0] = queuedWaiter{cancel: cancelHead, done: make(chan error, 1)}
	go func() {
		waiters[0].done <- budget.acquire(headCtx, 2)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 1)

	for i := 1; i < waiterCount; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		waiters[i] = queuedWaiter{cancel: cancel, done: make(chan error, 1)}
		if i == 1 {
			go func(done chan error, ctx context.Context) {
				err := budget.acquire(ctx, 1)
				if err == nil {
					close(firstAcquired)
					<-firstRelease
					budget.release(1)
				}
				done <- err
			}(waiters[i].done, ctx)
		} else {
			go func(done chan error, ctx context.Context) {
				done <- budget.acquire(ctx, 1)
			}(waiters[i].done, ctx)
		}
		waitForSourceReadBudgetWaiters(t, budget, i+1)
	}

	budget.mu.Lock()
	initial := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if len(initial) != waiterCount {
		t.Fatalf("initial waiter count = %d, want %d", len(initial), waiterCount)
	}

	// One free byte cannot satisfy the two-byte head, even though it can
	// satisfy every follower. FIFO keeps the entire full queue blocked.
	budget.release(1)
	budget.mu.Lock()
	used := budget.used
	queued := len(budget.waiters)
	budget.mu.Unlock()
	if used != limit-1 || queued != waiterCount {
		t.Fatalf("state after partial release = (%d bytes, %d waiters), want (%d, %d)", used, queued, limit-1, waiterCount)
	}
	select {
	case <-firstAcquired:
		t.Fatal("first follower bypassed the blocked head in a full queue")
	default:
	}

	// Canceling the head must immediately grant the first follower from the
	// already-free byte, while preserving all remaining waiter identities.
	cancelHead()
	select {
	case err := <-waiters[0].done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("head cancellation error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("head waiter did not return after cancellation")
	}
	select {
	case <-firstAcquired:
	case err := <-waiters[1].done:
		t.Fatalf("first follower acquisition failed: %v", err)
	case <-time.After(time.Second):
		t.Fatal("first follower was not granted after head cancellation")
	}

	budget.mu.Lock()
	used = budget.used
	remaining := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if used != limit {
		t.Fatalf("reserved bytes after first follower grant = %d, want %d", used, limit)
	}
	if len(remaining) != waiterCount-2 {
		t.Fatalf("remaining waiter count = %d, want %d", len(remaining), waiterCount-2)
	}
	for i, waiter := range remaining {
		if waiter != initial[i+2] {
			t.Fatalf("remaining waiter %d changed FIFO identity/order", i)
		}
	}

	// Drain every still-queued request by cancellation. The granted follower
	// remains the only additional reservation until its release gate opens.
	for i := 2; i < waiterCount; i++ {
		waiters[i].cancel()
		select {
		case err := <-waiters[i].done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("waiter %d cancellation error = %v, want context.Canceled", i, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("waiter %d did not return after cancellation", i)
		}
	}
	budget.mu.Lock()
	used = budget.used
	queued = len(budget.waiters)
	queueNil := budget.waiters == nil
	budget.mu.Unlock()
	if used != limit || queued != 0 || !queueNil {
		t.Fatalf("state after draining canceled followers = (%d bytes, %d waiters, queue nil %t), want (%d, 0, true)", used, queued, queueNil, limit)
	}

	releaseOnce.Do(func() { close(firstRelease) })
	select {
	case err := <-waiters[1].done:
		if err != nil {
			t.Fatalf("first follower completion error = %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("first follower did not release its reservation")
	}
	budget.release(limit - 1)
	budget.mu.Lock()
	used = budget.used
	queued = len(budget.waiters)
	queueNil = budget.waiters == nil
	budget.mu.Unlock()
	if used != 0 || queued != 0 || !queueNil {
		t.Fatalf("final budget state = (%d bytes, %d waiters, queue nil %t), want (0, 0, true)", used, queued, queueNil)
	}
}

func TestSourceReadBudgetFullQueueMiddleCancellationPreservesPartialCapacityFIFO(t *testing.T) {
	const waiterCount = maxSourceReadBudgetWaiters
	const limit = int64(waiterCount + 1)
	budget := newSourceReadBudget(limit)
	if err := budget.acquire(context.Background(), limit); err != nil {
		t.Fatal(err)
	}

	type queuedWaiter struct {
		cancel context.CancelFunc
		done   chan error
	}
	waiters := make([]queuedWaiter, waiterCount)
	contexts := make([]context.Context, waiterCount)
	firstAcquired := make(chan struct{})
	firstRelease := make(chan struct{})
	var releaseOnce sync.Once
	for i := range waiters {
		contexts[i], waiters[i].cancel = context.WithCancel(context.Background())
		waiters[i].done = make(chan error, 1)
	}
	t.Cleanup(func() {
		for i := range waiters {
			waiters[i].cancel()
		}
		releaseOnce.Do(func() { close(firstRelease) })
	})
	for i := range waiters {
		size := int64(1)
		if i == 0 {
			size = 2
		}
		if i == 1 {
			go func(done chan error, ctx context.Context) {
				err := budget.acquire(ctx, 1)
				if err == nil {
					close(firstAcquired)
					<-firstRelease
					budget.release(1)
				}
				done <- err
			}(waiters[i].done, contexts[i])
		} else {
			go func(done chan error, ctx context.Context, size int64) {
				done <- budget.acquire(ctx, size)
			}(waiters[i].done, contexts[i], size)
		}
		waitForSourceReadBudgetWaiters(t, budget, i+1)
	}

	budget.mu.Lock()
	initial := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if len(initial) != waiterCount {
		t.Fatalf("initial waiter count = %d, want %d", len(initial), waiterCount)
	}

	// Leave one byte free: the two-byte head remains blocked, so no
	// one-byte follower may be granted while a middle waiter is removed.
	budget.release(1)
	middle := waiterCount / 2
	waiters[middle].cancel()
	select {
	case err := <-waiters[middle].done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("middle waiter cancellation error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("middle waiter did not return after cancellation")
	}

	budget.mu.Lock()
	used := budget.used
	remaining := append([]*sourceReadBudgetWaiter(nil), budget.waiters...)
	budget.mu.Unlock()
	if used != limit-1 {
		t.Fatalf("reserved bytes after middle cancellation = %d, want %d", used, limit-1)
	}
	if len(remaining) != waiterCount-1 {
		t.Fatalf("waiter count after middle cancellation = %d, want %d", len(remaining), waiterCount-1)
	}
	for i, waiter := range remaining {
		want := initial[i]
		if i >= middle {
			want = initial[i+1]
		}
		if waiter != want {
			t.Fatalf("remaining waiter %d changed FIFO identity/order after middle cancellation", i)
		}
	}
	select {
	case err := <-waiters[1].done:
		t.Fatalf("follower was granted while the head remained blocked: %v", err)
	default:
	}

	// Removing the head exposes the already-free byte to the first follower.
	waiters[0].cancel()
	select {
	case err := <-waiters[0].done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("head waiter cancellation error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("head waiter did not return after cancellation")
	}
	select {
	case <-firstAcquired:
	case err := <-waiters[1].done:
		t.Fatalf("first follower acquisition error = %v, want nil", err)
	case <-time.After(time.Second):
		t.Fatal("first follower was not granted after head cancellation")
	}

	for i := 2; i < waiterCount; i++ {
		if i == middle {
			continue
		}
		waiters[i].cancel()
		select {
		case err := <-waiters[i].done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("waiter %d cancellation error = %v, want context.Canceled", i, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("waiter %d did not return after cancellation", i)
		}
	}

	budget.mu.Lock()
	used = budget.used
	queued := len(budget.waiters)
	queueNil := budget.waiters == nil
	budget.mu.Unlock()
	if used != limit || queued != 0 || !queueNil {
		t.Fatalf("state after queue drain = (%d bytes, %d waiters, queue nil %t), want (%d, 0, true)", used, queued, queueNil, limit)
	}

	releaseOnce.Do(func() { close(firstRelease) })
	select {
	case err := <-waiters[1].done:
		if err != nil {
			t.Fatalf("first follower completion error = %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("first follower did not release its reservation")
	}
	budget.release(limit - 1)
	budget.mu.Lock()
	used = budget.used
	queued = len(budget.waiters)
	queueNil = budget.waiters == nil
	budget.mu.Unlock()
	if used != 0 || queued != 0 || !queueNil {
		t.Fatalf("final budget state = (%d bytes, %d waiters, queue nil %t), want (0, 0, true)", used, queued, queueNil)
	}
}

func TestSourceReadBudgetCancellationRacingWithGrantReleasesReservation(t *testing.T) {
	for iteration := 0; iteration < 128; iteration++ {
		budget := newSourceReadBudget(2)
		if err := budget.acquire(context.Background(), 2); err != nil {
			t.Fatalf("iteration %d: reserve initial budget: %v", iteration, err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- budget.acquire(ctx, 1)
		}()
		waitForSourceReadBudgetWaiters(t, budget, 1)

		// Make cancellation and grant visible before the waiter can acquire
		// the mutex to inspect whether its reservation was already granted.
		budget.mu.Lock()
		cancel()
		budget.used--
		budget.grantWaitersLocked()
		budget.mu.Unlock()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("iteration %d: acquire error = %v, want context.Canceled", iteration, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("iteration %d: canceled granted waiter did not return", iteration)
		}

		budget.mu.Lock()
		used := budget.used
		queued := len(budget.waiters)
		queueNil := budget.waiters == nil
		budget.mu.Unlock()
		if used != 1 || queued != 0 || !queueNil {
			t.Fatalf("iteration %d: state after canceled grant = (%d bytes, %d waiters, queue nil %t), want (1, 0, true)", iteration, used, queued, queueNil)
		}

		budget.release(1)
		budget.mu.Lock()
		used = budget.used
		queued = len(budget.waiters)
		queueNil = budget.waiters == nil
		budget.mu.Unlock()
		if used != 0 || queued != 0 || !queueNil {
			t.Fatalf("iteration %d: final state = (%d bytes, %d waiters, queue nil %t), want (0, 0, true)", iteration, used, queued, queueNil)
		}
		cancel()
	}
}

func TestSourceReadBudgetCanceledGrantedHeadImmediatelyGrantsFollower(t *testing.T) {
	budget := newSourceReadBudget(4)
	if err := budget.acquire(context.Background(), 4); err != nil {
		t.Fatal(err)
	}

	headCtx := &cancelAfterErrContext{
		Context:  context.Background(),
		cancelAt: 3, // Initial check, locked admission check, then post-grant check.
		done:     make(chan struct{}),
	}
	headDone := make(chan error, 1)
	go func() {
		headDone <- budget.acquire(headCtx, 2)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 1)

	followerDone := make(chan error, 1)
	go func() {
		followerDone <- budget.acquire(context.Background(), 2)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 2)

	// Grant only the head. Its post-grant context check cancels it and must
	// return its reservation, which should immediately grant the follower.
	budget.release(2)
	select {
	case err := <-headDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("head acquire error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled granted head did not return")
	}

	select {
	case err := <-followerDone:
		if err != nil {
			t.Fatalf("follower acquire error = %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("follower was not granted after canceled head returned its reservation")
	}

	budget.mu.Lock()
	used := budget.used
	queued := len(budget.waiters)
	queueNil := budget.waiters == nil
	budget.mu.Unlock()
	if used != 4 || queued != 0 || !queueNil {
		t.Fatalf("state while follower holds reservation = (%d bytes, %d waiters, queue nil %t), want (4, 0, true)", used, queued, queueNil)
	}

	budget.release(2) // Follower reservation.
	budget.release(2) // Remaining original reservation.
	budget.mu.Lock()
	used = budget.used
	queued = len(budget.waiters)
	queueNil = budget.waiters == nil
	budget.mu.Unlock()
	if used != 0 || queued != 0 || !queueNil {
		t.Fatalf("final budget state = (%d bytes, %d waiters, queue nil %t), want (0, 0, true)", used, queued, queueNil)
	}
}

func TestSourceReadBudgetFullQueueCanceledGrantedHeadHandsOffToFollower(t *testing.T) {
	const waiterCount = maxSourceReadBudgetWaiters
	budget := newSourceReadBudget(1)
	if err := budget.acquire(context.Background(), 1); err != nil {
		t.Fatal(err)
	}

	type queuedWaiter struct {
		cancel context.CancelFunc
		done   chan error
	}
	waiters := make([]queuedWaiter, waiterCount)
	firstCtx := &cancelAfterErrContext{
		Context:  context.Background(),
		cancelAt: 3,
		done:     make(chan struct{}),
	}
	waiters[0].done = make(chan error, 1)
	go func() {
		waiters[0].done <- budget.acquire(firstCtx, 1)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 1)

	followerAcquired := make(chan struct{})
	followerRelease := make(chan struct{})
	var followerReleaseOnce sync.Once
	waiters[1].done = make(chan error, 1)
	go func() {
		err := budget.acquire(context.Background(), 1)
		if err == nil {
			close(followerAcquired)
			<-followerRelease
			budget.release(1)
		}
		waiters[1].done <- err
	}()
	waitForSourceReadBudgetWaiters(t, budget, 2)

	for i := 2; i < waiterCount; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		waiters[i] = queuedWaiter{cancel: cancel, done: make(chan error, 1)}
		go func(ctx context.Context, done chan error) {
			done <- budget.acquire(ctx, 1)
		}(ctx, waiters[i].done)
		waitForSourceReadBudgetWaiters(t, budget, i+1)
	}
	t.Cleanup(func() {
		for i := 2; i < waiterCount; i++ {
			waiters[i].cancel()
		}
		followerReleaseOnce.Do(func() { close(followerRelease) })
	})

	// Grant the head. Its post-grant context check cancels it, and returning
	// that reservation must immediately grant the first follower.
	budget.release(1)
	select {
	case err := <-waiters[0].done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("head acquire error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled granted head did not return")
	}
	select {
	case <-followerAcquired:
	case <-time.After(time.Second):
		t.Fatal("first follower was not granted reclaimed capacity")
	}

	for i := 2; i < waiterCount; i++ {
		waiters[i].cancel()
	}
	for i := 2; i < waiterCount; i++ {
		select {
		case err := <-waiters[i].done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("waiter %d error = %v, want context.Canceled", i, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("waiter %d did not return after cancellation", i)
		}
	}

	budget.mu.Lock()
	used := budget.used
	queued := len(budget.waiters)
	queueNil := budget.waiters == nil
	budget.mu.Unlock()
	if used != 1 || queued != 0 || !queueNil {
		t.Fatalf("state while first follower holds reservation = (%d bytes, %d waiters, queue nil %t), want (1, 0, true)", used, queued, queueNil)
	}

	followerReleaseOnce.Do(func() { close(followerRelease) })
	if err := <-waiters[1].done; err != nil {
		t.Fatalf("first follower result = %v, want nil", err)
	}
	budget.mu.Lock()
	used = budget.used
	queued = len(budget.waiters)
	queueNil = budget.waiters == nil
	budget.mu.Unlock()
	if used != 0 || queued != 0 || !queueNil {
		t.Fatalf("final budget state = (%d bytes, %d waiters, queue nil %t), want (0, 0, true)", used, queued, queueNil)
	}
}

func TestSourceReadBudgetRepeatedGrantedHeadCancellationHandsOffFIFO(t *testing.T) {
	budget := newSourceReadBudget(2)
	if err := budget.acquire(context.Background(), 2); err != nil {
		t.Fatal(err)
	}

	const waiterCount = 3
	waiters := make([]*cancelAfterErrContext, waiterCount)
	done := make([]chan error, waiterCount)
	var releaseOnce [waiterCount]sync.Once
	for i := range waiters {
		waiters[i] = &cancelAfterErrContext{
			Context:     context.Background(),
			cancelAt:    3,
			done:        make(chan struct{}),
			cancelReady: make(chan struct{}),
			allowCancel: make(chan struct{}),
		}
		done[i] = make(chan error, 1)
		go func(ctx *cancelAfterErrContext, result chan error) {
			result <- budget.acquire(ctx, 2)
		}(waiters[i], done[i])
		waitForSourceReadBudgetWaiters(t, budget, i+1)
	}
	t.Cleanup(func() {
		for i := range waiters {
			releaseOnce[i].Do(func() { close(waiters[i].allowCancel) })
		}
	})

	// A single external release grants only the head. Gate each post-grant
	// cancellation so the next FIFO handoff cannot race the state assertions.
	budget.release(2)
	for i := range waiters {
		select {
		case <-waiters[i].cancelReady:
		case <-time.After(time.Second):
			t.Fatalf("waiter %d did not reach its post-grant cancellation check", i)
		}
		releaseOnce[i].Do(func() { close(waiters[i].allowCancel) })
		select {
		case err := <-done[i]:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("waiter %d acquire error = %v, want context.Canceled", i, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("granted waiter %d did not return after cancellation", i)
		}

		if i < waiterCount-1 {
			select {
			case <-waiters[i+1].cancelReady:
			case <-time.After(time.Second):
				t.Fatalf("waiter %d was not granted after waiter %d returned its reservation", i+1, i)
			}
		}

		budget.mu.Lock()
		used := budget.used
		queued := len(budget.waiters)
		queueNil := budget.waiters == nil
		budget.mu.Unlock()
		if i < waiterCount-1 {
			wantQueued := waiterCount - i - 2
			wantQueueNil := wantQueued == 0
			if used != 2 || queued != wantQueued || queueNil != wantQueueNil {
				t.Fatalf("state after canceled waiter %d: used=%d queued=%d queueNil=%t, want 2/%d/%t", i, used, queued, queueNil, wantQueued, wantQueueNil)
			}
		} else if used != 0 || queued != 0 || !queueNil {
			t.Fatalf("final state after canceled waiter %d: used=%d queued=%d queueNil=%t, want 0/0/true", i, used, queued, queueNil)
		}
	}
}

// TestSourceReadBudgetBatchGrantCancellationKeepsSurvivorReservation verifies
// that canceling some waiters granted by one release returns only their
// reservations and does not reclaim capacity still held by a successful peer.
func TestSourceReadBudgetBatchGrantCancellationKeepsSurvivorReservation(t *testing.T) {
	budget := newSourceReadBudget(6)
	if err := budget.acquire(context.Background(), 6); err != nil {
		t.Fatal(err)
	}

	canceled := make([]*cancelAfterErrContext, 2)
	canceledDone := make([]chan error, len(canceled))
	var cancelOnce [2]sync.Once
	for i := range canceled {
		canceled[i] = &cancelAfterErrContext{
			Context:     context.Background(),
			cancelAt:    3,
			done:        make(chan struct{}),
			cancelReady: make(chan struct{}),
			allowCancel: make(chan struct{}),
		}
		canceledDone[i] = make(chan error, 1)
		go func(ctx *cancelAfterErrContext, result chan error) {
			result <- budget.acquire(ctx, 2)
		}(canceled[i], canceledDone[i])
		waitForSourceReadBudgetWaiters(t, budget, i+1)
	}

	survivorAcquired := make(chan struct{})
	survivorRelease := make(chan struct{})
	survivorDone := make(chan error, 1)
	go func() {
		err := budget.acquire(context.Background(), 2)
		if err == nil {
			close(survivorAcquired)
			<-survivorRelease
			budget.release(2)
		}
		survivorDone <- err
	}()
	waitForSourceReadBudgetWaiters(t, budget, 3)
	t.Cleanup(func() {
		for i := range canceled {
			cancelOnce[i].Do(func() { close(canceled[i].allowCancel) })
		}
		select {
		case <-survivorRelease:
		default:
			close(survivorRelease)
		}
	})

	// One release has enough capacity for all three requests. The two
	// cancellation gates pause their post-grant checks while the middle waiter
	// completes acquisition and retains its independent reservation.
	budget.release(6)
	for i := range canceled {
		select {
		case <-canceled[i].cancelReady:
		case <-time.After(time.Second):
			t.Fatalf("canceled waiter %d did not reach its post-grant check", i)
		}
	}
	select {
	case <-survivorAcquired:
	case err := <-survivorDone:
		t.Fatalf("surviving waiter failed to acquire: %v", err)
	case <-time.After(time.Second):
		t.Fatal("middle waiter was not granted in the same batch")
	}

	for i := range canceled {
		cancelOnce[i].Do(func() { close(canceled[i].allowCancel) })
		select {
		case err := <-canceledDone[i]:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled waiter %d error = %v, want context.Canceled", i, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("canceled waiter %d did not return", i)
		}
	}

	budget.mu.Lock()
	used := budget.used
	queued := len(budget.waiters)
	queueNil := budget.waiters == nil
	budget.mu.Unlock()
	if used != 2 || queued != 0 || !queueNil {
		t.Fatalf("state while survivor holds reservation: used=%d queued=%d queueNil=%t, want 2/0/true", used, queued, queueNil)
	}

	close(survivorRelease)
	select {
	case err := <-survivorDone:
		if err != nil {
			t.Fatalf("surviving waiter completion: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("surviving waiter did not release its reservation")
	}
	budget.mu.Lock()
	used = budget.used
	queued = len(budget.waiters)
	queueNil = budget.waiters == nil
	budget.mu.Unlock()
	if used != 0 || queued != 0 || !queueNil {
		t.Fatalf("final budget state: used=%d queued=%d queueNil=%t, want 0/0/true", used, queued, queueNil)
	}
}

func TestObjectResolverReadAtWindowPanicReleasesAllReservations(t *testing.T) {
	data := []byte("data")
	readPanic := "ReaderAt panic"
	releasePanic := "parent read lease release panic"
	var mu sync.Mutex
	readCalls := 0
	releaseCalls := 0
	reader := callbackReaderAt(func([]byte, int64) (int, error) {
		mu.Lock()
		readCalls++
		mu.Unlock()
		panic(readPanic)
	})
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{}, ResolverOptions{
		InitialReadBytes:       int64(len(data)),
		MaxObjectBytes:         int64(len(data)),
		MaxConcurrentReadBytes: int64(len(data)),
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			return func() {
				mu.Lock()
				releaseCalls++
				mu.Unlock()
				panic(releasePanic)
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	func() {
		defer func() {
			if got := recover(); got != readPanic {
				t.Fatalf("panic = %v, want original ReaderAt panic %q", got, readPanic)
			}
		}()
		_, _, _, _ = resolver.readAtWindowContext(context.Background(), int64(len(data)), 0, true)
	}()

	mu.Lock()
	gotReadCalls, gotReleaseCalls := readCalls, releaseCalls
	mu.Unlock()
	if gotReadCalls != 1 || gotReleaseCalls != 1 {
		t.Fatalf("ReaderAt/release callback calls = %d/%d, want 1/1", gotReadCalls, gotReleaseCalls)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	queued := len(resolver.readBudget.waiters)
	queueNil := resolver.readBudget.waiters == nil
	resolver.readBudget.mu.Unlock()
	if used != 0 || queued != 0 || !queueNil || len(resolver.readSlots) != 0 {
		t.Fatalf("resources after ReaderAt panic = (%d bytes, %d waiters, queue nil %t, %d slots), want (0, 0, true, 0)", used, queued, queueNil, len(resolver.readSlots))
	}
}

type notifyingDoneContext struct {
	context.Context
	doneCalled chan struct{}
	once       sync.Once
}

func (c *notifyingDoneContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.doneCalled) })
	return c.Context.Done()
}

func TestObjectStreamHeaderCanceledBuilderWakesWaiterToRetry(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{
			"Type":  Name("ObjStm"),
			"N":     Number(1),
			"First": Number(4),
		},
		Data: []byte("5 0 42"),
	}
	decoded, call, releaseLease, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer releaseLease()

	const headerReservation = int64(32)
	if err := resolver.objectStreamHeaderBudget.acquire(context.Background(), headerReservation); err != nil {
		t.Fatalf("occupy header budget: %v", err)
	}
	held := true
	defer func() {
		if held {
			resolver.objectStreamHeaderBudget.release(headerReservation)
		}
	}()

	builderBase, cancelBuilder := context.WithCancel(context.Background())
	defer cancelBuilder()
	builderDone := make(chan error, 1)
	go func() {
		_, err := resolver.acquireObjectStreamHeader(builderBase, call, stream, decoded, resolver.objectStreamOptions())
		builderDone <- err
	}()
	waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)

	waiterBase, cancelWaiter := context.WithCancel(context.Background())
	defer cancelWaiter()
	waiterCtx := &notifyingDoneContext{Context: waiterBase, doneCalled: make(chan struct{})}
	type headerResult struct {
		header *objectStreamHeader
		err    error
	}
	waiterDone := make(chan headerResult, 1)
	go func() {
		header, err := resolver.acquireObjectStreamHeader(waiterCtx, call, stream, decoded, resolver.objectStreamOptions())
		waiterDone <- headerResult{header: header, err: err}
	}()
	select {
	case <-waiterCtx.doneCalled:
	case <-time.After(time.Second):
		cancelBuilder()
		cancelWaiter()
		t.Fatal("header waiter did not reach the shared-build wait")
	}

	cancelBuilder()
	select {
	case err := <-builderDone:
		if !errors.Is(err, context.Canceled) {
			cancelWaiter()
			t.Fatalf("canceled header builder error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		cancelWaiter()
		t.Fatal("canceled header builder did not return")
	}

	// The waiter can be notified before the canceled builder's caller is
	// scheduled to return. Wait for its replacement build to reach budget
	// admission before inspecting the shared builder state.
	waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)
	call.headerMu.Lock()
	building := call.headerBuilding
	call.headerMu.Unlock()
	if building == nil {
		cancelWaiter()
		t.Fatal("waiting consumer did not become the replacement header builder")
	}

	resolver.objectStreamHeaderBudget.release(headerReservation)
	held = false
	select {
	case result := <-waiterDone:
		if result.err != nil {
			t.Fatalf("replacement header builder error: %v", result.err)
		}
		if result.header == nil || len(result.header.numbers) != 1 {
			t.Fatalf("replacement header = %#v, want one indexed object", result.header)
		}
	case <-time.After(time.Second):
		cancelWaiter()
		t.Fatal("replacement header builder did not finish after budget became available")
	}

	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	queued := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != objectStreamHeaderReservationSize(1) || queued != 0 {
		t.Fatalf("header budget after replacement builder completion = (%d bytes, %d waiters), want (%d, 0)", used, queued, objectStreamHeaderReservationSize(1))
	}
}

func TestObjectStreamHeaderWaiterCancellationDoesNotInterruptBuilder(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{
			"Type":  Name("ObjStm"),
			"N":     Number(1),
			"First": Number(4),
		},
		Data: []byte("5 0 42"),
	}
	decoded, call, releaseLease, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer releaseLease()

	const headerReservation = int64(32)
	if err := resolver.objectStreamHeaderBudget.acquire(context.Background(), headerReservation); err != nil {
		t.Fatalf("occupy header budget: %v", err)
	}
	held := true
	defer func() {
		if held {
			resolver.objectStreamHeaderBudget.release(headerReservation)
		}
	}()

	type headerResult struct {
		header *objectStreamHeader
		err    error
	}
	builderDone := make(chan headerResult, 1)
	go func() {
		header, err := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
		builderDone <- headerResult{header: header, err: err}
	}()
	waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)

	waiterBase, cancelWaiter := context.WithCancel(context.Background())
	waiterCtx := &notifyingDoneContext{Context: waiterBase, doneCalled: make(chan struct{})}
	waiterDone := make(chan error, 1)
	go func() {
		_, err := resolver.acquireObjectStreamHeader(waiterCtx, call, stream, decoded, resolver.objectStreamOptions())
		waiterDone <- err
	}()
	select {
	case <-waiterCtx.doneCalled:
	case <-time.After(time.Second):
		cancelWaiter()
		t.Fatal("header waiter did not reach the shared-build wait")
	}
	cancelWaiter()
	select {
	case err := <-waiterDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("waiting header acquire error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled header waiter did not return")
	}

	call.headerMu.Lock()
	building := call.headerBuilding
	call.headerMu.Unlock()
	if building == nil {
		t.Fatal("builder notification cleared while builder still waits for header budget")
	}

	resolver.objectStreamHeaderBudget.release(headerReservation)
	held = false
	select {
	case result := <-builderDone:
		if result.err != nil {
			t.Fatalf("header builder error after waiter cancellation: %v", result.err)
		}
		if result.header == nil || len(result.header.numbers) != 1 {
			t.Fatalf("builder header = %#v, want one indexed object", result.header)
		}
	case <-time.After(time.Second):
		t.Fatal("header builder did not finish after budget became available")
	}

	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	queued := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != objectStreamHeaderReservationSize(1) || queued != 0 {
		t.Fatalf("header budget after builder completion = (%d bytes, %d waiters), want (%d, 0)", used, queued, objectStreamHeaderReservationSize(1))
	}
}

func TestObjectStreamHeaderBudgetRetainedUntilFinalDecodedLease(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{
			"Type":  Name("ObjStm"),
			"N":     Number(1),
			"First": Number(4),
		},
		Data: []byte("5 0 42"),
	}
	key := Reference{ObjectNumber: 42}
	decoded, call, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("first decoded lease: %v", err)
	}
	if string(decoded) != "5 0 42" {
		t.Fatalf("decoded payload = %q, want %q", decoded, "5 0 42")
	}
	_, secondCall, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		releaseFirst()
		t.Fatalf("second decoded lease: %v", err)
	}
	if secondCall != call {
		t.Fatalf("decoded call = %p, want shared call %p", secondCall, call)
	}

	header, err := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
	if err != nil {
		releaseSecond()
		releaseFirst()
		t.Fatalf("acquire object-stream header: %v", err)
	}
	if header == nil || len(header.numbers) != 1 {
		releaseSecond()
		releaseFirst()
		t.Fatalf("parsed header = %#v, want one indexed object", header)
	}
	headerReservation := objectStreamHeaderReservationSize(1)
	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != headerReservation {
		t.Fatalf("header budget while leases active = %d, want %d", used, headerReservation)
	}

	releaseFirst()
	resolver.objectStreamHeaderBudget.mu.Lock()
	used = resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != headerReservation {
		t.Fatalf("header budget after first lease release = %d, want %d while second lease remains", used, headerReservation)
	}
	call.headerMu.Lock()
	retainedHeader := call.header
	retainedReservation := call.headerReservation
	call.headerMu.Unlock()
	if retainedHeader == nil || retainedReservation != headerReservation {
		t.Fatalf("shared header state after first release = (%p, %d), want retained header and %d bytes", retainedHeader, retainedReservation, headerReservation)
	}

	releaseSecond()
	resolver.objectStreamHeaderBudget.mu.Lock()
	used = resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("header budget after final decoded lease release = %d, want 0", used)
	}
	call.headerMu.Lock()
	retainedHeader = call.header
	retainedReservation = call.headerReservation
	call.headerMu.Unlock()
	if retainedHeader != nil || retainedReservation != 0 {
		t.Fatalf("header state after final decoded lease release = (%p, %d), want (nil, 0)", retainedHeader, retainedReservation)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if decodedUsed != 0 {
		t.Fatalf("decoded budget after final lease release = %d, want 0", decodedUsed)
	}
}

// TestObjectStreamHeaderCanceledBuilderWakesMultipleWaiters verifies that a
// canceled shared-header builder wakes every consumer, while exactly one
// consumer takes over construction and the others share its published result.
func TestObjectStreamHeaderBuilderRetainsDecodedLeaseWhileAnotherConsumerReleases(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	key := Reference{ObjectNumber: 42}
	firstDecoded, call, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("acquire first decoded lease: %v", err)
	}
	defer releaseFirst()

	secondDecoded, secondCall, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("acquire second decoded lease: %v", err)
	}
	defer releaseSecond()
	if secondCall != call || !bytes.Equal(secondDecoded, firstDecoded) {
		t.Fatal("two consumers did not share the decoded payload and call")
	}

	builderContext := &blockingErrResolverContext{
		Context: context.Background(),
		blockAt: 4, // Builder admission, budget admission/check, then parser entry.
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	var unblockOnce sync.Once
	unblock := func() { unblockOnce.Do(func() { close(builderContext.release) }) }

	type builderResult struct {
		header *objectStreamHeader
		err    error
	}
	builderDone := make(chan builderResult, 1)
	go func() {
		header, buildErr := resolver.acquireObjectStreamHeader(builderContext, call, stream, secondDecoded, resolver.objectStreamOptions())
		builderDone <- builderResult{header: header, err: buildErr}
	}()
	builderFinished := false
	defer func() {
		unblock()
		if !builderFinished {
			<-builderDone
		}
	}()
	select {
	case <-builderContext.entered:
	case <-time.After(time.Second):
		t.Fatal("header builder did not reach parser entry")
	}

	// Releasing a different consumer must not return either budget while the
	// builder's own decoded lease is still active.
	releaseFirst()
	resolver.mu.Lock()
	refs := call.refs
	retainedData := call.data
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	call.headerMu.Lock()
	building := call.headerBuilding
	reservation := call.headerReservation
	call.headerMu.Unlock()
	if refs != 1 || retainedData == nil || decodedUsed != 64 || headerUsed != objectStreamHeaderReservationSize(1) || headerWaiters != 0 || building == nil || reservation != 0 {
		t.Fatalf("resources while builder is paused after another lease release = (refs %d, data %v, decoded %d, header %d/%d, building %v, published reservation %d), want (1, retained, 64, %d/0, building, 0)",
			refs, retainedData != nil, decodedUsed, headerUsed, headerWaiters, building != nil, reservation, objectStreamHeaderReservationSize(1))
	}

	unblock()
	result := <-builderDone
	builderFinished = true
	if result.err != nil {
		t.Fatalf("header builder after other consumer release: %v", result.err)
	}
	if result.header == nil || len(result.header.numbers) != 1 || result.header.numbers[0] != 5 {
		t.Fatalf("header built after other consumer release = %#v, want one entry for object 5", result.header)
	}

	releaseSecond()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed = resolver.decodedObjectStreamBudget.used
	decodedWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed = resolver.objectStreamHeaderBudget.used
	headerWaiters = len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	call.headerMu.Lock()
	cachedHeader := call.header
	reservation = call.headerReservation
	call.headerMu.Unlock()
	if decodedUsed != 0 || decodedWaiters != 0 || headerUsed != 0 || headerWaiters != 0 || cachedHeader != nil || reservation != 0 {
		t.Fatalf("resources after final lease release = (decoded %d/%d, header %d/%d, cached %p, reservation %d), want all zero",
			decodedUsed, decodedWaiters, headerUsed, headerWaiters, cachedHeader, reservation)
	}
}

func TestObjectStreamHeaderCanceledBuilderWakesMultipleWaiters(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decoded, call, releaseLease, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer releaseLease()

	const headerReservation = int64(32)
	if err := resolver.objectStreamHeaderBudget.acquire(context.Background(), headerReservation); err != nil {
		t.Fatalf("occupy header budget: %v", err)
	}
	held := true
	defer func() {
		if held {
			resolver.objectStreamHeaderBudget.release(headerReservation)
		}
	}()

	builderCtx, cancelBuilder := context.WithCancel(context.Background())
	defer cancelBuilder()
	builderDone := make(chan error, 1)
	go func() {
		_, err := resolver.acquireObjectStreamHeader(builderCtx, call, stream, decoded, resolver.objectStreamOptions())
		builderDone <- err
	}()
	waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)

	type waiterResult struct {
		header *objectStreamHeader
		err    error
	}
	waiterContexts := make([]*notifyingDoneContext, 2)
	waiterResults := make([]chan waiterResult, 2)
	for i := range waiterContexts {
		base, cancel := context.WithCancel(context.Background())
		defer cancel()
		waiterContexts[i] = &notifyingDoneContext{Context: base, doneCalled: make(chan struct{})}
		waiterResults[i] = make(chan waiterResult, 1)
		ctx, result := waiterContexts[i], waiterResults[i]
		go func() {
			header, err := resolver.acquireObjectStreamHeader(ctx, call, stream, decoded, resolver.objectStreamOptions())
			result <- waiterResult{header: header, err: err}
		}()
	}
	for i, ctx := range waiterContexts {
		select {
		case <-ctx.doneCalled:
		case <-time.After(time.Second):
			cancelBuilder()
			t.Fatalf("header waiter %d did not reach the shared-build wait", i)
		}
	}

	cancelBuilder()
	select {
	case err := <-builderDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled header builder error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled header builder did not return")
	}

	// One awakened waiter becomes the replacement builder; the other remains
	// attached to that build and must receive the same published header.
	waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)
	call.headerMu.Lock()
	building := call.headerBuilding
	call.headerMu.Unlock()
	if building == nil {
		t.Fatal("no replacement header builder was published")
	}

	resolver.objectStreamHeaderBudget.release(headerReservation)
	held = false
	var sharedHeader *objectStreamHeader
	for i, result := range waiterResults {
		select {
		case got := <-result:
			if got.err != nil {
				t.Fatalf("header waiter %d error: %v", i, got.err)
			}
			if got.header == nil || len(got.header.numbers) != 1 {
				t.Fatalf("header waiter %d result = %#v, want one indexed object", i, got.header)
			}
			if sharedHeader == nil {
				sharedHeader = got.header
			} else if got.header != sharedHeader {
				t.Fatalf("header waiter %d received %p, want shared header %p", i, got.header, sharedHeader)
			}
		case <-time.After(time.Second):
			t.Fatalf("header waiter %d did not finish after budget release", i)
		}
	}

	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	queued := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != objectStreamHeaderReservationSize(1) || queued != 0 {
		t.Fatalf("header budget after shared retry = (%d bytes, %d waiters), want (%d, 0)", used, queued, objectStreamHeaderReservationSize(1))
	}
}

// TestObjectStreamHeaderRetryChainSurvivesSuccessiveBuilderCancellation
// verifies that a replacement builder can itself be canceled without stranding
// the remaining consumers or leaking the shared header reservation.
func TestObjectStreamHeaderRetryChainSurvivesSuccessiveBuilderCancellation(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decoded, call, releaseLease, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer releaseLease()

	const headerReservation = int64(32)
	if err := resolver.objectStreamHeaderBudget.acquire(context.Background(), headerReservation); err != nil {
		t.Fatalf("occupy header budget: %v", err)
	}
	held := true
	defer func() {
		if held {
			resolver.objectStreamHeaderBudget.release(headerReservation)
		}
	}()

	type headerResult struct {
		header *objectStreamHeader
		err    error
	}
	startBuilder := func(ctx context.Context) <-chan headerResult {
		done := make(chan headerResult, 1)
		go func() {
			header, err := resolver.acquireObjectStreamHeader(ctx, call, stream, decoded, resolver.objectStreamOptions())
			done <- headerResult{header: header, err: err}
		}()
		return done
	}
	awaitCanceled := func(t *testing.T, done <-chan headerResult, label string) {
		t.Helper()
		select {
		case result := <-done:
			if !errors.Is(result.err, context.Canceled) {
				t.Fatalf("%s error = %v, want context.Canceled", label, result.err)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s did not return after cancellation", label)
		}
	}

	originalCtx, cancelOriginal := context.WithCancel(context.Background())
	defer cancelOriginal()
	originalDone := startBuilder(originalCtx)
	waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)

	// Start only the first waiter so its takeover is deterministic.
	firstBase, cancelFirst := context.WithCancel(context.Background())
	defer cancelFirst()
	firstCtx := &notifyingDoneContext{Context: firstBase, doneCalled: make(chan struct{})}
	firstDone := startBuilder(firstCtx)
	select {
	case <-firstCtx.doneCalled:
	case <-time.After(time.Second):
		cancelOriginal()
		t.Fatal("first replacement waiter did not reach the shared-build wait")
	}
	cancelOriginal()
	awaitCanceled(t, originalDone, "original builder")
	waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)

	// The first waiter now owns the replacement build and is blocked on budget.
	// Queue two more consumers behind it before canceling this replacement.
	otherContexts := make([]*notifyingDoneContext, 2)
	otherResults := make([]<-chan headerResult, 2)
	for i := range otherContexts {
		base, cancel := context.WithCancel(context.Background())
		defer cancel()
		otherContexts[i] = &notifyingDoneContext{Context: base, doneCalled: make(chan struct{})}
		otherResults[i] = startBuilder(otherContexts[i])
	}
	for i, ctx := range otherContexts {
		select {
		case <-ctx.doneCalled:
		case <-time.After(time.Second):
			cancelFirst()
			t.Fatalf("remaining waiter %d did not reach the shared-build wait", i)
		}
	}

	cancelFirst()
	awaitCanceled(t, firstDone, "first replacement builder")
	waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)
	call.headerMu.Lock()
	building := call.headerBuilding
	call.headerMu.Unlock()
	if building == nil {
		t.Fatal("remaining consumers did not establish a second replacement build")
	}

	resolver.objectStreamHeaderBudget.release(headerReservation)
	held = false
	var sharedHeader *objectStreamHeader
	for i, done := range otherResults {
		select {
		case result := <-done:
			if result.err != nil {
				t.Fatalf("remaining waiter %d error: %v", i, result.err)
			}
			if result.header == nil || len(result.header.numbers) != 1 {
				t.Fatalf("remaining waiter %d header = %#v, want one indexed object", i, result.header)
			}
			if sharedHeader == nil {
				sharedHeader = result.header
			} else if result.header != sharedHeader {
				t.Fatalf("remaining waiter %d received header %p, want shared header %p", i, result.header, sharedHeader)
			}
		case <-time.After(time.Second):
			t.Fatalf("remaining waiter %d did not finish after budget release", i)
		}
	}

	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	queued := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != objectStreamHeaderReservationSize(1) || queued != 0 {
		t.Fatalf("header budget after retry chain = (%d bytes, %d waiters), want (%d, 0)", used, queued, objectStreamHeaderReservationSize(1))
	}
}

// TestObjectStreamHeaderWaiterCancellationPreservesOtherConsumers verifies
// that canceling one of several consumers does not interrupt the active
// builder or detach the other consumers from the shared header publication.
func TestObjectStreamHeaderWaiterCancellationPreservesOtherConsumers(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decoded, call, releaseLease, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer releaseLease()

	const headerReservation = int64(32)
	if err := resolver.objectStreamHeaderBudget.acquire(context.Background(), headerReservation); err != nil {
		t.Fatalf("occupy header budget: %v", err)
	}
	held := true
	defer func() {
		if held {
			resolver.objectStreamHeaderBudget.release(headerReservation)
		}
	}()

	type headerResult struct {
		header *objectStreamHeader
		err    error
	}
	builderDone := make(chan headerResult, 1)
	go func() {
		header, err := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
		builderDone <- headerResult{header: header, err: err}
	}()
	waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)

	contexts := make([]*notifyingDoneContext, 2)
	cancels := make([]context.CancelFunc, 2)
	results := make([]chan headerResult, 2)
	for i := range contexts {
		base, cancel := context.WithCancel(context.Background())
		cancels[i] = cancel
		contexts[i] = &notifyingDoneContext{Context: base, doneCalled: make(chan struct{})}
		results[i] = make(chan headerResult, 1)
		ctx, result := contexts[i], results[i]
		go func() {
			header, err := resolver.acquireObjectStreamHeader(ctx, call, stream, decoded, resolver.objectStreamOptions())
			result <- headerResult{header: header, err: err}
		}()
	}
	defer func() {
		for _, cancel := range cancels {
			cancel()
		}
	}()
	for i, ctx := range contexts {
		select {
		case <-ctx.doneCalled:
		case <-time.After(time.Second):
			t.Fatalf("header waiter %d did not reach the shared-build wait", i)
		}
	}

	cancels[0]()
	select {
	case result := <-results[0]:
		if !errors.Is(result.err, context.Canceled) {
			t.Fatalf("canceled waiter error = %v, want context.Canceled", result.err)
		}
		if result.header != nil {
			t.Fatalf("canceled waiter returned header %p, want nil", result.header)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled header waiter did not return")
	}

	call.headerMu.Lock()
	building := call.headerBuilding
	call.headerMu.Unlock()
	if building == nil {
		t.Fatal("canceling one waiter cleared the active builder notification")
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	queued := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if queued != 1 {
		t.Fatalf("header budget waiters after one consumer cancellation = %d, want 1 builder", queued)
	}

	resolver.objectStreamHeaderBudget.release(headerReservation)
	held = false
	var sharedHeader *objectStreamHeader
	for label, result := range []<-chan headerResult{builderDone, results[1]} {
		select {
		case got := <-result:
			if got.err != nil {
				t.Fatalf("remaining consumer %d error: %v", label, got.err)
			}
			if got.header == nil || len(got.header.numbers) != 1 {
				t.Fatalf("remaining consumer %d header = %#v, want one indexed object", label, got.header)
			}
			if sharedHeader == nil {
				sharedHeader = got.header
			} else if got.header != sharedHeader {
				t.Fatalf("remaining consumer %d received header %p, want shared header %p", label, got.header, sharedHeader)
			}
		case <-time.After(time.Second):
			t.Fatalf("remaining consumer %d did not finish after budget release", label)
		}
	}

	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	queued = len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != objectStreamHeaderReservationSize(1) || queued != 0 {
		t.Fatalf("header budget after surviving consumers = (%d bytes, %d waiters), want (%d, 0)", used, queued, objectStreamHeaderReservationSize(1))
	}
}

// TestObjectStreamHeaderParseFailureIsCachedWithoutRetainingBudget verifies
// that malformed immutable header data is reported consistently to later
// consumers and its temporary header-index reservation is returned.
func TestObjectStreamHeaderParseFailureIsCachedWithoutRetainingBudget(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 x 42"),
	}
	decoded, call, releaseLease, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer releaseLease()

	firstErrHeader, firstErr := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
	if firstErr == nil {
		t.Fatal("malformed object-stream header unexpectedly parsed")
	}
	if firstErrHeader != nil {
		t.Fatalf("header after parse failure = %#v, want nil", firstErrHeader)
	}
	if !strings.Contains(firstErr.Error(), "invalid object stream member offset") {
		t.Fatalf("header parse error = %v, want invalid member offset", firstErr)
	}

	call.headerMu.Lock()
	cachedErr := call.headerErr
	publishedHeader := call.header
	building := call.headerBuilding
	call.headerMu.Unlock()
	if cachedErr == nil || cachedErr != firstErr {
		t.Fatalf("cached header error = %v, want original error %v", cachedErr, firstErr)
	}
	if publishedHeader != nil || building != nil {
		t.Fatalf("header state after parse failure = (header %p, building %v), want (nil, nil)", publishedHeader, building)
	}

	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	queued := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != 0 || queued != 0 {
		t.Fatalf("header budget after parse failure = (%d bytes, %d waiters), want (0, 0)", used, queued)
	}

	secondHeader, secondErr := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
	if secondErr != firstErr {
		t.Fatalf("second header error = %v, want cached original error %v", secondErr, firstErr)
	}
	if secondHeader != nil {
		t.Fatalf("second header after cached failure = %#v, want nil", secondHeader)
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	used = resolver.objectStreamHeaderBudget.used
	queued = len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != 0 || queued != 0 {
		t.Fatalf("header budget after cached failure = (%d bytes, %d waiters), want (0, 0)", used, queued)
	}
}

// TestObjectStreamHeaderParseFailureBroadcastsCachedError verifies that
// consumers already waiting on a shared header build all observe the same
// permanent parse error when the builder publishes malformed header data.
func TestObjectStreamHeaderParseFailureBroadcastsCachedError(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 x 42"),
	}
	decoded, call, releaseLease, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer releaseLease()

	const headerReservation = int64(32)
	if err := resolver.objectStreamHeaderBudget.acquire(context.Background(), headerReservation); err != nil {
		t.Fatalf("occupy header budget: %v", err)
	}
	held := true
	defer func() {
		if held {
			resolver.objectStreamHeaderBudget.release(headerReservation)
		}
	}()

	type headerResult struct {
		header *objectStreamHeader
		err    error
	}
	builderDone := make(chan headerResult, 1)
	go func() {
		header, err := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
		builderDone <- headerResult{header: header, err: err}
	}()
	waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)

	const waiterCount = 3
	contexts := make([]*notifyingDoneContext, waiterCount)
	results := make([]chan headerResult, waiterCount)
	for i := range contexts {
		base, cancel := context.WithCancel(context.Background())
		defer cancel()
		contexts[i] = &notifyingDoneContext{Context: base, doneCalled: make(chan struct{})}
		results[i] = make(chan headerResult, 1)
		ctx, result := contexts[i], results[i]
		go func() {
			header, err := resolver.acquireObjectStreamHeader(ctx, call, stream, decoded, resolver.objectStreamOptions())
			result <- headerResult{header: header, err: err}
		}()
	}
	for i, ctx := range contexts {
		select {
		case <-ctx.doneCalled:
		case <-time.After(time.Second):
			t.Fatalf("header waiter %d did not reach the shared-build wait", i)
		}
	}

	resolver.objectStreamHeaderBudget.release(headerReservation)
	held = false
	var cachedErr error
	resultChannels := make([]<-chan headerResult, 0, waiterCount+1)
	resultChannels = append(resultChannels, builderDone)
	for _, result := range results {
		resultChannels = append(resultChannels, result)
	}
	for label, result := range resultChannels {
		select {
		case got := <-result:
			if got.err == nil || !strings.Contains(got.err.Error(), "invalid object stream member offset") {
				t.Fatalf("consumer %d error = %v, want invalid member offset", label, got.err)
			}
			if got.header != nil {
				t.Fatalf("consumer %d returned partial header %p, want nil", label, got.header)
			}
			if cachedErr == nil {
				cachedErr = got.err
			} else if got.err != cachedErr {
				t.Fatalf("consumer %d error = %p (%v), want cached error %p (%v)", label, got.err, got.err, cachedErr, cachedErr)
			}
		case <-time.After(time.Second):
			t.Fatalf("consumer %d did not finish after malformed header publication", label)
		}
	}

	call.headerMu.Lock()
	publishedHeader := call.header
	storedErr := call.headerErr
	building := call.headerBuilding
	call.headerMu.Unlock()
	if publishedHeader != nil || storedErr != cachedErr || building != nil {
		t.Fatalf("cached header state = (header %p, error %p, building %v), want (nil, %p, nil)", publishedHeader, storedErr, building, cachedErr)
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	queued := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != 0 || queued != 0 {
		t.Fatalf("header budget after broadcast parse failure = (%d bytes, %d waiters), want (0, 0)", used, queued)
	}
}

// TestObjectStreamHeaderParseFailureIsScopedToDecodedLease verifies that a
// cached permanent header error is discarded with the final decoded-stream
// lease, allowing a later decode for the same object-stream key to succeed.
func TestObjectStreamHeaderParseFailureIsScopedToDecodedLease(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	key := Reference{ObjectNumber: 42}
	malformed := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 x 42"),
	}
	decoded, failedCall, releaseFailedLease, err := resolver.acquireDecodedObjectStream(context.Background(), key, malformed)
	if err != nil {
		t.Fatalf("acquire malformed decoded stream: %v", err)
	}
	failedHeader, parseErr := resolver.acquireObjectStreamHeader(context.Background(), failedCall, malformed, decoded, resolver.objectStreamOptions())
	if parseErr == nil {
		t.Fatal("malformed object-stream header unexpectedly parsed")
	}
	if failedHeader != nil {
		t.Fatalf("header after malformed parse = %#v, want nil", failedHeader)
	}
	failedCall.headerMu.Lock()
	cachedErr := failedCall.headerErr
	failedCall.headerMu.Unlock()
	if cachedErr != parseErr {
		t.Fatalf("cached parse error = %v, want original error %v", cachedErr, parseErr)
	}

	releaseFailedLease()
	failedCall.headerMu.Lock()
	header := failedCall.header
	cachedErr = failedCall.headerErr
	building := failedCall.headerBuilding
	reservation := failedCall.headerReservation
	failedCall.headerMu.Unlock()
	if header != nil || cachedErr != nil || building != nil || reservation != 0 {
		t.Fatalf("failed call state after final lease = (header %p, error %v, building %v, reservation %d), want all cleared", header, cachedErr, building, reservation)
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	queued := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != 0 || queued != 0 {
		t.Fatalf("header budget after failed lease release = (%d bytes, %d waiters), want (0, 0)", used, queued)
	}

	valid := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	redecoded, replacementCall, releaseReplacementLease, err := resolver.acquireDecodedObjectStream(context.Background(), key, valid)
	if err != nil {
		t.Fatalf("acquire corrected decoded stream for same key: %v", err)
	}
	defer releaseReplacementLease()
	if replacementCall == failedCall {
		t.Fatal("replacement decode reused the failed decoded-stream call after its final lease was released")
	}
	header, err = resolver.acquireObjectStreamHeader(context.Background(), replacementCall, valid, redecoded, resolver.objectStreamOptions())
	if err != nil {
		t.Fatalf("parse corrected object-stream header after failed-call eviction: %v", err)
	}
	if header == nil || len(header.numbers) != 1 || header.numbers[0] != 5 || header.offsets[0] != 0 {
		t.Fatalf("replacement header = %#v, want one valid object entry (5, 0)", header)
	}
}

// TestObjectStreamHeaderParseFailureRetainedUntilFinalDecodedLease verifies
// that a cached header parse failure remains attached to a shared decoded
// call until every consumer has released its lease.
func TestObjectStreamHeaderParseFailureRetainedUntilFinalDecodedLease(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	key := Reference{ObjectNumber: 42}
	malformed := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 x 42"),
	}
	decoded, call, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), key, malformed)
	if err != nil {
		t.Fatalf("acquire first decoded lease: %v", err)
	}
	_, secondCall, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), key, malformed)
	if err != nil {
		releaseFirst()
		t.Fatalf("acquire second decoded lease: %v", err)
	}
	if secondCall != call {
		releaseFirst()
		releaseSecond()
		t.Fatalf("second decoded call = %p, want shared call %p", secondCall, call)
	}
	if string(decoded) != "5 x 42" {
		releaseFirst()
		releaseSecond()
		t.Fatalf("decoded payload = %q, want %q", decoded, "5 x 42")
	}

	header, parseErr := resolver.acquireObjectStreamHeader(context.Background(), call, malformed, decoded, resolver.objectStreamOptions())
	if parseErr == nil {
		releaseFirst()
		releaseSecond()
		t.Fatal("malformed object-stream header unexpectedly parsed")
	}
	if header != nil {
		releaseFirst()
		releaseSecond()
		t.Fatalf("header after malformed parse = %#v, want nil", header)
	}
	call.headerMu.Lock()
	cachedErr := call.headerErr
	building := call.headerBuilding
	call.headerMu.Unlock()
	if cachedErr != parseErr || building != nil {
		releaseFirst()
		releaseSecond()
		t.Fatalf("cached header state = (error %v, building %v), want original error and no builder", cachedErr, building)
	}

	releaseFirst()
	resolver.mu.Lock()
	retainedCall := resolver.decodedObjectStreams[key]
	refs := call.refs
	retainedData := call.data
	resolver.mu.Unlock()
	call.headerMu.Lock()
	retainedErr := call.headerErr
	retainedHeader := call.header
	retainedBuilding := call.headerBuilding
	retainedReservation := call.headerReservation
	call.headerMu.Unlock()
	if retainedCall != call || refs != 1 || len(retainedData) == 0 {
		releaseSecond()
		t.Fatalf("shared call after first lease release = (map %p, refs %d, data %d bytes), want same call, one lease, and retained data", retainedCall, refs, len(retainedData))
	}
	if retainedErr != parseErr || retainedHeader != nil || retainedBuilding != nil || retainedReservation != 0 {
		releaseSecond()
		t.Fatalf("cached header state after first lease release = (error %v, header %p, building %v, reservation %d), want cached error only", retainedErr, retainedHeader, retainedBuilding, retainedReservation)
	}

	// The remaining lease must still observe the same cached error without
	// starting another build or changing the shared call's accounting.
	header, secondErr := resolver.acquireObjectStreamHeader(context.Background(), call, malformed, retainedData, resolver.objectStreamOptions())
	if header != nil || secondErr != parseErr {
		releaseSecond()
		t.Fatalf("header result through remaining lease = (%#v, %v), want (nil, original error %v)", header, secondErr, parseErr)
	}

	releaseSecond()
	resolver.mu.Lock()
	retainedCall = resolver.decodedObjectStreams[key]
	refs = call.refs
	retainedData = call.data
	resolver.mu.Unlock()
	call.headerMu.Lock()
	retainedErr = call.headerErr
	retainedHeader = call.header
	retainedBuilding = call.headerBuilding
	retainedReservation = call.headerReservation
	call.headerMu.Unlock()
	if retainedCall != nil || refs != 0 || retainedData != nil {
		t.Fatalf("shared call after final lease release = (map %p, refs %d, data %v), want evicted call with no data", retainedCall, refs, retainedData)
	}
	if retainedErr != nil || retainedHeader != nil || retainedBuilding != nil || retainedReservation != 0 {
		t.Fatalf("cached header state after final lease release = (error %v, header %p, building %v, reservation %d), want all cleared", retainedErr, retainedHeader, retainedBuilding, retainedReservation)
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if headerUsed != 0 || headerWaiters != 0 || decodedUsed != 0 || decodedWaiters != 0 {
		t.Fatalf("budgets after final lease release = (header %d bytes/%d waiters, decoded %d bytes/%d waiters), want all zero", headerUsed, headerWaiters, decodedUsed, decodedWaiters)
	}
}

// TestDecodedObjectStreamLeaseReleaseIsIdempotent verifies that invoking one
// lease's release function more than once cannot consume another consumer's
// reference or release the shared decoded payload prematurely.
func TestObjectStreamHeaderBuilderSurvivesResolverCloseWhileWaitingForBudget(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decoded, call, releaseLease, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}

	const headerReservation = int64(32)
	if err := resolver.objectStreamHeaderBudget.acquire(context.Background(), headerReservation); err != nil {
		releaseLease()
		t.Fatalf("occupy header budget: %v", err)
	}
	held := true
	defer func() {
		if held {
			resolver.objectStreamHeaderBudget.release(headerReservation)
		}
		releaseLease()
	}()

	type headerResult struct {
		header *objectStreamHeader
		err    error
	}
	builderDone := make(chan headerResult, 1)
	go func() {
		header, err := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
		builderDone <- headerResult{header: header, err: err}
	}()
	waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)

	if err := resolver.Close(); err != nil {
		t.Fatalf("close resolver while header builder waits: %v", err)
	}
	call.headerMu.Lock()
	building := call.headerBuilding
	call.headerMu.Unlock()
	if building == nil {
		t.Fatal("resolver close cleared the admitted header builder")
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	queued := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != headerReservation || queued != 1 {
		t.Fatalf("header budget after close = (%d bytes, %d waiters), want (%d, 1)", used, queued, headerReservation)
	}

	resolver.objectStreamHeaderBudget.release(headerReservation)
	held = false
	select {
	case result := <-builderDone:
		if result.err != nil {
			t.Fatalf("admitted header builder failed after resolver close: %v", result.err)
		}
		if result.header == nil || len(result.header.numbers) != 1 || result.header.numbers[0] != 5 || result.header.offsets[0] != 0 {
			t.Fatalf("header after resolver close = %#v, want one entry (5, 0)", result.header)
		}
	case <-time.After(time.Second):
		t.Fatal("admitted header builder did not finish after header budget became available")
	}

	resolver.objectStreamHeaderBudget.mu.Lock()
	used = resolver.objectStreamHeaderBudget.used
	queued = len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != objectStreamHeaderReservationSize(1) || queued != 0 {
		t.Fatalf("header budget after header publication = (%d bytes, %d waiters), want (%d, 0)", used, queued, objectStreamHeaderReservationSize(1))
	}

	releaseLease()
	resolver.objectStreamHeaderBudget.mu.Lock()
	used = resolver.objectStreamHeaderBudget.used
	queued = len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != 0 || queued != 0 {
		t.Fatalf("header budget after final decoded lease release = (%d bytes, %d waiters), want (0, 0)", used, queued)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedQueued := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if decodedUsed != 0 || decodedQueued != 0 {
		t.Fatalf("decoded budget after final lease release = (%d bytes, %d waiters), want (0, 0)", decodedUsed, decodedQueued)
	}
}

func TestDecodedObjectStreamLeaseReleaseIsIdempotent(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	key := Reference{ObjectNumber: 43}
	stream := Stream{Data: []byte("shared decoded payload")}
	decoded, call, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("acquire first decoded lease: %v", err)
	}
	_, secondCall, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		releaseFirst()
		t.Fatalf("acquire second decoded lease: %v", err)
	}
	if secondCall != call {
		releaseFirst()
		releaseSecond()
		t.Fatalf("second decoded call = %p, want shared call %p", secondCall, call)
	}

	releaseFirst()
	releaseFirst()

	resolver.mu.Lock()
	retainedCall := resolver.decodedObjectStreams[key]
	refs := call.refs
	retainedData := call.data
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	waiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if retainedCall != call || refs != 1 || string(retainedData) != string(decoded) {
		releaseSecond()
		t.Fatalf("shared call after duplicate first release = (map %p, refs %d, data %q), want same call, one reference, and retained payload", retainedCall, refs, retainedData)
	}
	if used != 64 || waiters != 0 {
		releaseSecond()
		t.Fatalf("decoded budget after duplicate first release = (%d bytes, %d waiters), want (64, 0)", used, waiters)
	}

	releaseSecond()
	resolver.mu.Lock()
	retainedCall = resolver.decodedObjectStreams[key]
	refs = call.refs
	retainedData = call.data
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used = resolver.decodedObjectStreamBudget.used
	waiters = len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if retainedCall != nil || refs != 0 || retainedData != nil {
		t.Fatalf("shared call after final release = (map %p, refs %d, data %v), want evicted call with no payload", retainedCall, refs, retainedData)
	}
	if used != 0 || waiters != 0 {
		t.Fatalf("decoded budget after final release = (%d bytes, %d waiters), want (0, 0)", used, waiters)
	}
}

// TestDecodedObjectStreamConcurrentLeaseReleasesAreSafe verifies that
// independent consumers can return their shared decoded-stream leases
// concurrently without leaking references or releasing the shared budget
// more than once.
func TestDecodedObjectStreamConcurrentLeaseReleasesAreSafe(t *testing.T) {
	var releaseMu sync.Mutex
	externalReleases := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			return func() {
				releaseMu.Lock()
				externalReleases++
				releaseMu.Unlock()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	const consumers = 32
	key := Reference{ObjectNumber: 44}
	stream := Stream{Data: []byte("shared decoded payload")}
	leases := make([]func(), 0, consumers)
	var call *decodedObjectStreamCall
	var decoded []byte
	for i := 0; i < consumers; i++ {
		data, currentCall, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		if acquireErr != nil {
			for _, held := range leases {
				held()
			}
			t.Fatalf("acquire decoded lease %d: %v", i, acquireErr)
		}
		if i == 0 {
			call = currentCall
			decoded = data
		} else if currentCall != call || string(data) != string(decoded) {
			release()
			for _, held := range leases {
				held()
			}
			t.Fatalf("lease %d did not share the original decoded call and payload", i)
		}
		leases = append(leases, release)
	}
	for _, release := range leases {
		t.Cleanup(release)
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(len(leases))
	for _, release := range leases {
		release := release
		go func() {
			defer wg.Done()
			<-start
			release()
		}()
	}
	close(start)
	wg.Wait()

	resolver.mu.Lock()
	retainedCall := resolver.decodedObjectStreams[key]
	refs := call.refs
	retainedData := call.data
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	waiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	releaseMu.Lock()
	externalCount := externalReleases
	releaseMu.Unlock()

	if retainedCall != nil || refs != 0 || retainedData != nil {
		t.Fatalf("shared call after concurrent releases = (map %p, refs %d, data %v), want evicted call with no payload", retainedCall, refs, retainedData)
	}
	if used != 0 || waiters != 0 {
		t.Fatalf("decoded budget after concurrent releases = (%d bytes, %d waiters), want (0, 0)", used, waiters)
	}
	if externalCount != 1 {
		t.Fatalf("external decoded-budget releases = %d, want exactly one", externalCount)
	}
	select {
	case <-call.released:
	default:
		t.Fatal("final lease release did not signal completion")
	}
}

func TestDecodedObjectStreamFinalReleaseAllowsSameKeyAcquireDuringExternalCallback(t *testing.T) {
	callbackEntered := make(chan struct{})
	allowCallbackReturn := make(chan struct{})
	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	key := Reference{ObjectNumber: 45}
	stream := Stream{Data: []byte("shared payload")}
	var resolver *ObjectResolver
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
			call := reservationCalls
			callbackMu.Unlock()
			return func() {
				callbackMu.Lock()
				releaseCalls++
				callbackMu.Unlock()
				if call == 1 {
					close(callbackEntered)
					<-allowCallbackReturn
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, firstCall, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatal(err)
	}
	firstReleaseDone := make(chan struct{})
	go func() {
		releaseFirst()
		close(firstReleaseDone)
	}()
	select {
	case <-callbackEntered:
	case <-time.After(time.Second):
		t.Fatal("final release did not enter the external reservation callback")
	}

	// The resolver-owned reservation and old map entry must already be
	// released before the external callback returns. A same-key consumer can
	// therefore publish a distinct call while that callback is still blocked.
	secondData, secondCall, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		close(allowCallbackReturn)
		t.Fatalf("acquire same key while previous external release is blocked: %v", err)
	}
	if secondCall == firstCall {
		close(allowCallbackReturn)
		releaseSecond()
		t.Fatal("same-key acquisition reused the call whose final lease was released")
	}
	if string(secondData) != string(stream.Data) {
		close(allowCallbackReturn)
		releaseSecond()
		t.Fatalf("new decoded payload = %q, want %q", secondData, stream.Data)
	}

	close(allowCallbackReturn)
	select {
	case <-firstReleaseDone:
	case <-time.After(time.Second):
		releaseSecond()
		t.Fatal("previous final release did not finish after its callback was unblocked")
	}

	resolver.mu.Lock()
	retainedCall := resolver.decodedObjectStreams[key]
	refs := secondCall.refs
	retainedPayload := secondCall.data
	resolver.mu.Unlock()
	if retainedCall != secondCall || refs != 1 || string(retainedPayload) != string(secondData) {
		releaseSecond()
		t.Fatalf("new call after previous callback returned = (map %p, refs %d, payload %q), want retained second call with one lease", retainedCall, refs, retainedPayload)
	}

	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 64 {
		releaseSecond()
		t.Fatalf("decoded budget while second lease is active = %d, want 64", used)
	}

	releaseSecond()
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used = resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	callbackMu.Lock()
	gotReleaseCalls := releaseCalls
	callbackMu.Unlock()
	if remainingCalls != 0 || used != 0 || gotReleaseCalls != 2 {
		t.Fatalf("final state = (%d calls, %d budget bytes, %d external releases), want (0, 0, 2)", remainingCalls, used, gotReleaseCalls)
	}
}

func TestDecodedObjectStreamReleaseCallbackPanicDoesNotDamageSameKeyReplacement(t *testing.T) {
	callbackEntered := make(chan struct{})
	allowCallbackPanic := make(chan struct{})
	firstReleaseDone := make(chan any, 1)
	var callbackMu sync.Mutex
	reservationCalls := 0
	externalReleaseCalls := 0
	key := Reference{ObjectNumber: 46}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	var resolver *ObjectResolver
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
			call := reservationCalls
			callbackMu.Unlock()
			return func() {
				callbackMu.Lock()
				externalReleaseCalls++
				callbackMu.Unlock()
				if call != 1 {
					return
				}
				close(callbackEntered)
				<-allowCallbackPanic
				panic("old decoded lease release panic")
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	decoded, firstCall, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatal(err)
	}
	header, err := resolver.acquireObjectStreamHeader(context.Background(), firstCall, stream, decoded, resolver.objectStreamOptions())
	if err != nil {
		releaseFirst()
		t.Fatalf("acquire old object-stream header: %v", err)
	}
	if header == nil || len(header.numbers) != 1 {
		releaseFirst()
		t.Fatalf("old object-stream header = %#v, want one indexed object", header)
	}
	go func() {
		defer func() { firstReleaseDone <- recover() }()
		releaseFirst()
	}()
	select {
	case <-callbackEntered:
	case <-time.After(time.Second):
		t.Fatal("first final release did not enter the external callback")
	}

	secondData, secondCall, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		close(allowCallbackPanic)
		t.Fatalf("same-key acquisition while old release callback is blocked: %v", err)
	}
	if secondCall == firstCall {
		close(allowCallbackPanic)
		releaseSecond()
		t.Fatal("replacement acquisition reused the released call")
	}
	if string(secondData) != string(stream.Data) {
		close(allowCallbackPanic)
		releaseSecond()
		t.Fatalf("replacement payload = %q, want %q", secondData, stream.Data)
	}

	close(allowCallbackPanic)
	select {
	case recovered := <-firstReleaseDone:
		if recovered != "old decoded lease release panic" {
			releaseSecond()
			t.Fatalf("old release panic = %v, want callback panic", recovered)
		}
	case <-time.After(time.Second):
		releaseSecond()
		t.Fatal("old final release did not finish after callback panic")
	}

	select {
	case <-firstCall.released:
	default:
		releaseSecond()
		t.Fatal("old final release did not signal completion after callback panic")
	}

	resolver.mu.Lock()
	oldRefs := firstCall.refs
	oldPayload := firstCall.data
	retainedCall := resolver.decodedObjectStreams[key]
	refs := secondCall.refs
	retainedPayload := secondCall.data
	resolver.mu.Unlock()
	if oldRefs != 0 || oldPayload != nil {
		releaseSecond()
		t.Fatalf("old call after callback panic = (%d refs, payload %v), want fully released", oldRefs, oldPayload)
	}
	firstCall.headerMu.Lock()
	oldHeader := firstCall.header
	oldHeaderReservation := firstCall.headerReservation
	oldHeaderBuilding := firstCall.headerBuilding
	firstCall.headerMu.Unlock()
	if oldHeader != nil || oldHeaderReservation != 0 || oldHeaderBuilding != nil {
		releaseSecond()
		t.Fatalf("old header state after callback panic = (%p, %d, %v), want (nil, 0, nil)", oldHeader, oldHeaderReservation, oldHeaderBuilding)
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if headerUsed != 0 || headerWaiters != 0 {
		releaseSecond()
		t.Fatalf("header budget after callback panic = (%d bytes, %d waiters), want (0, 0)", headerUsed, headerWaiters)
	}
	if retainedCall != secondCall || refs != 1 || string(retainedPayload) != string(secondData) {
		releaseSecond()
		t.Fatalf("replacement after old callback panic = (map %p, refs %d, payload %q), want intact replacement", retainedCall, refs, retainedPayload)
	}

	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 64 {
		releaseSecond()
		t.Fatalf("decoded budget with replacement active = %d, want 64", used)
	}

	releaseSecond()
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used = resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	callbackMu.Lock()
	gotReservationCalls := reservationCalls
	gotExternalReleaseCalls := externalReleaseCalls
	callbackMu.Unlock()
	if remainingCalls != 0 || used != 0 || gotReservationCalls != 2 || gotExternalReleaseCalls != 2 {
		t.Fatalf("final state = (%d calls, %d budget bytes, %d reservations, %d external releases), want (0, 0, 2, 2)", remainingCalls, used, gotReservationCalls, gotExternalReleaseCalls)
	}
}

func TestDecodedObjectStreamConcurrentLeaseReleaseCallbackPanicRunsOnce(t *testing.T) {
	const releasers = 32
	callbackEntered := make(chan struct{})
	allowCallbackPanic := make(chan struct{})
	var callbackMu sync.Mutex
	callbackCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			return func() {
				callbackMu.Lock()
				callbackCalls++
				callbackMu.Unlock()
				close(callbackEntered)
				<-allowCallbackPanic
				panic("concurrent decoded release panic")
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	key := Reference{ObjectNumber: 47}
	_, call, release, err := resolver.acquireDecodedObjectStream(context.Background(), key, Stream{Data: []byte("payload")})
	if err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	type releaseResult struct{ panicValue any }
	results := make(chan releaseResult, releasers)
	for i := 0; i < releasers; i++ {
		go func() {
			<-start
			var panicValue any
			func() {
				defer func() { panicValue = recover() }()
				release()
			}()
			results <- releaseResult{panicValue: panicValue}
		}()
	}
	close(start)
	select {
	case <-callbackEntered:
	case <-time.After(time.Second):
		close(allowCallbackPanic)
		t.Fatal("concurrent release did not enter external callback")
	}
	close(allowCallbackPanic)

	panicCount := 0
	for i := 0; i < releasers; i++ {
		select {
		case result := <-results:
			if result.panicValue != nil {
				if result.panicValue != "concurrent decoded release panic" {
					t.Fatalf("release %d panic = %v, want callback panic", i, result.panicValue)
				}
				panicCount++
			}
		case <-time.After(time.Second):
			t.Fatalf("only %d of %d concurrent release calls returned", i, releasers)
		}
	}
	if panicCount != 1 {
		t.Fatalf("concurrent release panic count = %d, want exactly 1", panicCount)
	}
	callbackMu.Lock()
	gotCallbackCalls := callbackCalls
	callbackMu.Unlock()
	if gotCallbackCalls != 1 {
		t.Fatalf("external release callback calls = %d, want exactly 1", gotCallbackCalls)
	}

	select {
	case <-call.released:
	default:
		t.Fatal("final release did not signal completion after callback panic")
	}
	resolver.mu.Lock()
	refs := call.refs
	remaining := len(resolver.decodedObjectStreams)
	payload := call.data
	resolver.mu.Unlock()
	if refs != 0 || remaining != 0 || payload != nil {
		t.Fatalf("final call state = (%d refs, %d entries, payload %v), want (0, 0, nil)", refs, remaining, payload)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 {
		t.Fatalf("decoded budget after concurrent release panic = %d, want 0", used)
	}
}

func TestDecodedObjectStreamConcurrentDistinctLeaseReleasesSurviveCallbackPanic(t *testing.T) {
	const consumers = 32
	callbackEntered := make(chan struct{})
	allowCallbackPanic := make(chan struct{})
	var callbackMu sync.Mutex
	callbackCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			return func() {
				callbackMu.Lock()
				callbackCalls++
				callbackMu.Unlock()
				close(callbackEntered)
				<-allowCallbackPanic
				panic("distinct decoded lease release panic")
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	key := Reference{ObjectNumber: 48}
	stream := Stream{Data: []byte("shared payload")}
	leases := make([]func(), 0, consumers)
	var call *decodedObjectStreamCall
	for i := 0; i < consumers; i++ {
		_, current, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		if acquireErr != nil {
			for _, held := range leases {
				held()
			}
			t.Fatalf("acquire consumer %d: %v", i, acquireErr)
		}
		if call == nil {
			call = current
		} else if current != call {
			release()
			for _, held := range leases {
				held()
			}
			t.Fatalf("consumer %d did not share the decoded call", i)
		}
		leases = append(leases, release)
	}

	start := make(chan struct{})
	type releaseResult struct{ panicValue any }
	results := make(chan releaseResult, consumers)
	for _, release := range leases {
		release := release
		go func() {
			<-start
			var panicValue any
			func() {
				defer func() { panicValue = recover() }()
				release()
			}()
			results <- releaseResult{panicValue: panicValue}
		}()
	}
	close(start)
	select {
	case <-callbackEntered:
	case <-time.After(time.Second):
		close(allowCallbackPanic)
		t.Fatal("final distinct lease did not enter external callback")
	}
	close(allowCallbackPanic)

	panicCount := 0
	for i := 0; i < consumers; i++ {
		select {
		case result := <-results:
			if result.panicValue != nil {
				if result.panicValue != "distinct decoded lease release panic" {
					t.Fatalf("release %d panic = %v, want callback panic", i, result.panicValue)
				}
				panicCount++
			}
		case <-time.After(time.Second):
			t.Fatalf("only %d of %d distinct lease releases returned", i, consumers)
		}
	}
	if panicCount != 1 {
		t.Fatalf("distinct lease release panic count = %d, want exactly 1", panicCount)
	}
	callbackMu.Lock()
	gotCallbackCalls := callbackCalls
	callbackMu.Unlock()
	if gotCallbackCalls != 1 {
		t.Fatalf("external release callback calls = %d, want exactly 1", gotCallbackCalls)
	}

	select {
	case <-call.released:
	default:
		t.Fatal("final distinct lease release did not signal completion after callback panic")
	}
	resolver.mu.Lock()
	refs := call.refs
	remaining := len(resolver.decodedObjectStreams)
	payload := call.data
	resolver.mu.Unlock()
	if refs != 0 || remaining != 0 || payload != nil {
		t.Fatalf("decoded call after distinct lease releases = (%d refs, %d entries, payload %v), want (0, 0, nil)", refs, remaining, payload)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	waiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 || waiters != 0 {
		t.Fatalf("decoded budget after distinct lease release panic = (%d bytes, %d waiters), want (0, 0)", used, waiters)
	}
}

func TestDecodedObjectStreamReleasePanicWakesBudgetWaiter(t *testing.T) {
	callbackEntered := make(chan struct{})
	allowCallbackPanic := make(chan struct{})
	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
			reservation := reservationCalls
			callbackMu.Unlock()
			return func() {
				callbackMu.Lock()
				releaseCalls++
				callbackMu.Unlock()
				if reservation == 1 {
					close(callbackEntered)
					<-allowCallbackPanic
					panic("decoded release panic while budget waiter is pending")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	firstKey := Reference{ObjectNumber: 49}
	firstStream := Stream{Data: bytes.Repeat([]byte("a"), 64)}
	_, firstCall, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), firstKey, firstStream)
	if err != nil {
		t.Fatal(err)
	}

	secondKey := Reference{ObjectNumber: 50}
	secondStream := Stream{Data: []byte("other")}
	type acquireResult struct {
		data    []byte
		call    *decodedObjectStreamCall
		release func()
		err     error
	}
	waiterDone := make(chan acquireResult, 1)
	go func() {
		data, call, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), secondKey, secondStream)
		waiterDone <- acquireResult{data: data, call: call, release: release, err: acquireErr}
	}()

	deadline := time.Now().Add(time.Second)
	for {
		resolver.decodedObjectStreamBudget.mu.Lock()
		waiters := len(resolver.decodedObjectStreamBudget.waiters)
		used := resolver.decodedObjectStreamBudget.used
		resolver.decodedObjectStreamBudget.mu.Unlock()
		if waiters == 1 {
			if used != 64 {
				t.Fatalf("decoded budget while waiter is queued = %d, want 64", used)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("decoded budget waiters = %d, want one queued waiter", waiters)
		}
		time.Sleep(time.Millisecond)
	}

	firstReleaseDone := make(chan any, 1)
	go func() {
		defer func() { firstReleaseDone <- recover() }()
		releaseFirst()
	}()
	select {
	case <-callbackEntered:
	case <-time.After(time.Second):
		close(allowCallbackPanic)
		t.Fatal("final release did not enter the external callback")
	}

	var second acquireResult
	select {
	case second = <-waiterDone:
	case <-time.After(time.Second):
		close(allowCallbackPanic)
		t.Fatal("decoded budget waiter did not resume while external release callback was blocked")
	}
	if second.err != nil {
		close(allowCallbackPanic)
		t.Fatalf("budget waiter acquire error after local release = %v", second.err)
	}
	if second.call == nil || second.call == firstCall || string(second.data) != string(secondStream.Data) {
		close(allowCallbackPanic)
		second.release()
		t.Fatalf("budget waiter result = (call %p, data %q), want a distinct call with payload %q", second.call, second.data, secondStream.Data)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	waiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	// The decoded-stream budget reserves the configured per-stream ceiling,
	// not merely the current payload length, so a decode can grow up to its
	// bounded maximum without exceeding aggregate admission accounting.
	if used != 64 || waiters != 0 {
		close(allowCallbackPanic)
		second.release()
		t.Fatalf("decoded budget after waiter resumed = (%d bytes, %d waiters), want (64, 0)", used, waiters)
	}

	close(allowCallbackPanic)
	select {
	case panicValue := <-firstReleaseDone:
		if panicValue != "decoded release panic while budget waiter is pending" {
			second.release()
			t.Fatalf("first release panic = %v, want callback panic", panicValue)
		}
	case <-time.After(time.Second):
		second.release()
		t.Fatal("first release did not propagate external callback panic")
	}
	second.release()

	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	firstRefs := firstCall.refs
	firstData := firstCall.data
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used = resolver.decodedObjectStreamBudget.used
	waiters = len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	callbackMu.Lock()
	gotReservations := reservationCalls
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if remainingCalls != 0 || firstRefs != 0 || firstData != nil {
		t.Fatalf("decoded calls after waiter release = (%d entries, first refs %d, first data %v), want (0, 0, nil)", remainingCalls, firstRefs, firstData)
	}
	if used != 0 || waiters != 0 {
		t.Fatalf("decoded budget after waiter release = (%d bytes, %d waiters), want (0, 0)", used, waiters)
	}
	if gotReservations != 2 || gotReleases != 2 {
		t.Fatalf("external reservations/releases = %d/%d, want 2/2", gotReservations, gotReleases)
	}
}

// TestDecodedObjectStreamCanceledQueuedProducerAllowsSameKeyRetry verifies
// that canceling a producer blocked on aggregate decoded capacity wakes its
// same-key consumers, lets one retry after the old call is fully released,
// and does not leak either call's reservation.
func TestDecodedObjectStreamCanceledQueuedProducerSharesConcurrentSameKeyRetries(t *testing.T) {
	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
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

	firstKey := Reference{ObjectNumber: 51}
	_, _, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), firstKey, Stream{Data: bytes.Repeat([]byte("a"), 64)})
	if err != nil {
		t.Fatalf("acquire capacity-filling decoded stream: %v", err)
	}
	firstReleased := false
	t.Cleanup(func() {
		if !firstReleased {
			releaseFirst()
		}
	})

	secondKey := Reference{ObjectNumber: 52}
	secondStream := Stream{Data: []byte("retry payload")}
	producerCtx, cancelProducer := context.WithCancel(context.Background())
	defer cancelProducer()
	type acquireResult struct {
		data    []byte
		call    *decodedObjectStreamCall
		release func()
		err     error
	}
	producerDone := make(chan acquireResult, 1)
	go func() {
		data, call, release, acquireErr := resolver.acquireDecodedObjectStream(producerCtx, secondKey, secondStream)
		producerDone <- acquireResult{data: data, call: call, release: release, err: acquireErr}
	}()

	waitForWaiters := func(want int, description string) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for {
			resolver.decodedObjectStreamBudget.mu.Lock()
			got := len(resolver.decodedObjectStreamBudget.waiters)
			resolver.decodedObjectStreamBudget.mu.Unlock()
			if got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: decoded budget waiters = %d, want %d", description, got, want)
			}
			time.Sleep(time.Millisecond)
		}
	}
	waitForWaiters(1, "producer queued")

	resolver.mu.Lock()
	oldCall := resolver.decodedObjectStreams[secondKey]
	resolver.mu.Unlock()
	if oldCall == nil {
		t.Fatal("queued producer did not publish its in-progress call")
	}

	canceledFollowerCtx, cancelCanceledFollower := context.WithCancel(context.Background())
	defer cancelCanceledFollower()
	canceledFollowerDone := make(chan acquireResult, 1)
	go func() {
		data, call, release, acquireErr := resolver.acquireDecodedObjectStream(canceledFollowerCtx, secondKey, secondStream)
		canceledFollowerDone <- acquireResult{data: data, call: call, release: release, err: acquireErr}
	}()
	deadline := time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		refs := oldCall.refs
		resolver.mu.Unlock()
		if refs == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cancelable same-key follower did not join the queued producer call")
		}
		time.Sleep(time.Millisecond)
	}

	followerDone := make(chan acquireResult, 1)
	go func() {
		data, call, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), secondKey, secondStream)
		followerDone <- acquireResult{data: data, call: call, release: release, err: acquireErr}
	}()
	deadline = time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		refs := oldCall.refs
		resolver.mu.Unlock()
		if refs == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second same-key follower did not join the queued producer call")
		}
		time.Sleep(time.Millisecond)
	}

	// A follower canceled before producer completion must return its lease;
	// it must not prevent the remaining follower from retrying the same key.
	cancelCanceledFollower()
	select {
	case result := <-canceledFollowerDone:
		if !errors.Is(result.err, context.Canceled) {
			t.Fatalf("canceled same-key follower error = %v, want context cancellation", result.err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled same-key follower did not return")
	}
	deadline = time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		refs := oldCall.refs
		resolver.mu.Unlock()
		if refs == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("old call references after follower cancellation = %d, want 2", refs)
		}
		time.Sleep(time.Millisecond)
	}

	secondFollowerDone := make(chan acquireResult, 1)
	go func() {
		data, call, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), secondKey, secondStream)
		secondFollowerDone <- acquireResult{data: data, call: call, release: release, err: acquireErr}
	}()
	deadline = time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		refs := oldCall.refs
		resolver.mu.Unlock()
		if refs == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second surviving same-key follower did not join the queued producer call")
		}
		time.Sleep(time.Millisecond)
	}
	cancelProducer()
	select {
	case result := <-producerDone:
		if !errors.Is(result.err, context.Canceled) {
			t.Fatalf("queued producer error = %v, want context cancellation", result.err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled queued producer did not return")
	}

	// The follower must wait for the canceled producer's final lease release,
	// then publish a fresh same-key call and queue for capacity itself.
	deadline = time.Now().Add(time.Second)
	var retryCall *decodedObjectStreamCall
	for {
		resolver.mu.Lock()
		current := resolver.decodedObjectStreams[secondKey]
		if current != nil && current != oldCall {
			retryCall = current
		}
		resolver.mu.Unlock()
		if retryCall != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("same-key follower did not publish a replacement call after producer cancellation")
		}
		time.Sleep(time.Millisecond)
	}
	waitForWaiters(1, "same-key retry queued")
	deadline = time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		refs := retryCall.refs
		resolver.mu.Unlock()
		if refs == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("replacement call references = %d, want both surviving followers (2)", refs)
		}
		time.Sleep(time.Millisecond)
	}

	releaseFirst()
	firstReleased = true
	var retried acquireResult
	select {
	case retried = <-followerDone:
	case <-time.After(time.Second):
		t.Fatal("first same-key follower did not complete after capacity became available")
	}
	if retried.err != nil {
		t.Fatalf("first same-key retry acquire: %v", retried.err)
	}
	var retriedSecond acquireResult
	select {
	case retriedSecond = <-secondFollowerDone:
	case <-time.After(time.Second):
		retried.release()
		t.Fatal("second same-key follower did not complete after capacity became available")
	}
	if retriedSecond.err != nil {
		retried.release()
		t.Fatalf("second same-key retry acquire: %v", retriedSecond.err)
	}
	if retried.call != retryCall || retriedSecond.call != retryCall ||
		string(retried.data) != string(secondStream.Data) ||
		string(retriedSecond.data) != string(secondStream.Data) {
		retried.release()
		retriedSecond.release()
		t.Fatalf("same-key retry results = (%p, %q) and (%p, %q), want shared replacement call %p and payload %q",
			retried.call, retried.data, retriedSecond.call, retriedSecond.data, retryCall, secondStream.Data)
	}

	resolver.mu.Lock()
	oldRefs := oldCall.refs
	oldData := oldCall.data
	currentCall := resolver.decodedObjectStreams[secondKey]
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	waiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if oldRefs != 0 || oldData != nil || currentCall != retryCall {
		retried.release()
		t.Fatalf("calls after retry = (old refs %d, old data %v, current %p), want (0, nil, replacement %p)", oldRefs, oldData, currentCall, retryCall)
	}
	if used != 64 || waiters != 0 {
		retried.release()
		retriedSecond.release()
		t.Fatalf("decoded budget while retry leases are held = (%d bytes, %d waiters), want (64, 0)", used, waiters)
	}
	resolver.mu.Lock()
	replacementRefs := retryCall.refs
	resolver.mu.Unlock()
	if replacementRefs != 2 {
		retried.release()
		retriedSecond.release()
		t.Fatalf("replacement references while both leases are held = %d, want 2", replacementRefs)
	}

	retried.release()
	resolver.mu.Lock()
	replacementRefs = retryCall.refs
	currentCall = resolver.decodedObjectStreams[secondKey]
	remainingData := retryCall.data
	resolver.mu.Unlock()
	if replacementRefs != 1 || currentCall != retryCall || string(remainingData) != string(secondStream.Data) {
		retriedSecond.release()
		t.Fatalf("replacement after first follower release = (refs %d, current %p, data %q), want (1, %p, %q)",
			replacementRefs, currentCall, remainingData, retryCall, secondStream.Data)
	}
	retriedSecond.release()
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used = resolver.decodedObjectStreamBudget.used
	waiters = len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	callbackMu.Lock()
	gotReservations := reservationCalls
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if remainingCalls != 0 || used != 0 || waiters != 0 {
		t.Fatalf("state after same-key retry release = (%d calls, %d budget bytes, %d waiters), want all zero", remainingCalls, used, waiters)
	}
	if gotReservations != 2 || gotReleases != 2 {
		t.Fatalf("external reservations/releases = %d/%d, want 2/2 (canceled producer must not reserve externally)", gotReservations, gotReleases)
	}
}

// TestDecodedObjectStreamCanceledProducerRetryChainKeepsSurvivingFollower
// verifies that repeated cancellation of successive same-key retry producers
// wakes the remaining follower each time and never strands the shared lease.
func TestDecodedObjectStreamCanceledProducerRetryChainKeepsSurvivingFollower(t *testing.T) {
	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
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

	firstKey := Reference{ObjectNumber: 61}
	_, _, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), firstKey, Stream{Data: bytes.Repeat([]byte("a"), 64)})
	if err != nil {
		t.Fatalf("acquire capacity-filling decoded stream: %v", err)
	}
	firstReleased := false
	t.Cleanup(func() {
		if !firstReleased {
			releaseFirst()
		}
	})

	key := Reference{ObjectNumber: 62}
	stream := Stream{Data: []byte("retry chain payload")}
	type acquireResult struct {
		data    []byte
		call    *decodedObjectStreamCall
		release func()
		err     error
	}
	startAcquire := func(ctx context.Context) <-chan acquireResult {
		done := make(chan acquireResult, 1)
		go func() {
			data, call, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
			done <- acquireResult{data: data, call: call, release: release, err: acquireErr}
		}()
		return done
	}
	waitForWaiters := func(want int, label string) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for {
			resolver.decodedObjectStreamBudget.mu.Lock()
			got := len(resolver.decodedObjectStreamBudget.waiters)
			resolver.decodedObjectStreamBudget.mu.Unlock()
			if got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: decoded budget waiters = %d, want %d", label, got, want)
			}
			time.Sleep(time.Millisecond)
		}
	}
	waitForRefs := func(call *decodedObjectStreamCall, want int, label string) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for {
			resolver.mu.Lock()
			got := call.refs
			resolver.mu.Unlock()
			if got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: call refs = %d, want %d", label, got, want)
			}
			time.Sleep(time.Millisecond)
		}
	}
	waitForReplacement := func(previous *decodedObjectStreamCall, label string) *decodedObjectStreamCall {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for {
			resolver.mu.Lock()
			call := resolver.decodedObjectStreams[key]
			resolver.mu.Unlock()
			if call != nil && call != previous {
				waitForWaiters(1, label+" queued")
				waitForRefs(call, 1, label+" producer lease")
				return call
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: replacement call was not published", label)
			}
			time.Sleep(time.Millisecond)
		}
	}
	expectCanceled := func(done <-chan acquireResult, label string) {
		t.Helper()
		select {
		case result := <-done:
			if !errors.Is(result.err, context.Canceled) {
				t.Fatalf("%s error = %v, want context cancellation", label, result.err)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s did not return after cancellation", label)
		}
	}

	ctxA, cancelA := context.WithCancel(context.Background())
	ctxB, cancelB := context.WithCancel(context.Background())
	ctxC, cancelC := context.WithCancel(context.Background())
	ctxD, cancelD := context.WithCancel(context.Background())
	defer cancelA()
	defer cancelB()
	defer cancelC()
	defer cancelD()

	// Attempt 1: A owns the queued producer call; B joins as its survivor.
	doneA := startAcquire(ctxA)
	waitForWaiters(1, "first producer")
	resolver.mu.Lock()
	call1 := resolver.decodedObjectStreams[key]
	resolver.mu.Unlock()
	if call1 == nil {
		t.Fatal("first producer did not publish its call")
	}
	doneB := startAcquire(ctxB)
	waitForRefs(call1, 2, "first producer and follower")
	cancelA()
	expectCanceled(doneA, "first producer")
	call2 := waitForReplacement(call1, "second attempt")

	// Attempt 2: B is now the producer; C joins before B is canceled.
	doneC := startAcquire(ctxC)
	waitForRefs(call2, 2, "second producer and follower")
	cancelB()
	expectCanceled(doneB, "second-attempt producer")
	call3 := waitForReplacement(call2, "third attempt")

	// Attempt 3: C becomes producer; D joins and survives its cancellation.
	doneD := startAcquire(ctxD)
	waitForRefs(call3, 2, "third producer and follower")
	cancelC()
	expectCanceled(doneC, "third-attempt producer")
	call4 := waitForReplacement(call3, "fourth attempt")

	releaseFirst()
	firstReleased = true
	var final acquireResult
	select {
	case final = <-doneD:
	case <-time.After(time.Second):
		t.Fatal("final surviving follower did not acquire after capacity was released")
	}
	if final.err != nil {
		t.Fatalf("final retry acquire: %v", final.err)
	}
	if final.call != call4 || string(final.data) != string(stream.Data) {
		final.release()
		t.Fatalf("final retry = (%p, %q), want call %p and payload %q", final.call, final.data, call4, stream.Data)
	}
	final.release()

	for i, call := range []*decodedObjectStreamCall{call1, call2, call3} {
		resolver.mu.Lock()
		refs := call.refs
		data := call.data
		resolver.mu.Unlock()
		if refs != 0 || data != nil {
			t.Fatalf("canceled attempt %d retained (refs %d, data %v), want (0, nil)", i+1, refs, data)
		}
	}
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	waiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	callbackMu.Lock()
	gotReservations := reservationCalls
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if remainingCalls != 0 || used != 0 || waiters != 0 {
		t.Fatalf("final resolver state = (%d calls, %d budget bytes, %d waiters), want all zero", remainingCalls, used, waiters)
	}
	if gotReservations != 2 || gotReleases != 2 {
		t.Fatalf("external reservations/releases = %d/%d, want 2/2", gotReservations, gotReleases)
	}
}

// TestDecodedObjectStreamTimedOutFollowerDoesNotBlockSurvivingRetry verifies
// that a follower deadline releases its old-call lease while another follower
// remains able to retry after the queued producer is canceled.
func TestDecodedObjectStreamTimedOutFollowerDoesNotBlockSurvivingRetry(t *testing.T) {
	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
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

	firstKey := Reference{ObjectNumber: 71}
	_, _, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), firstKey, Stream{Data: bytes.Repeat([]byte("a"), 64)})
	if err != nil {
		t.Fatalf("acquire capacity-filling decoded stream: %v", err)
	}
	firstReleased := false
	t.Cleanup(func() {
		if !firstReleased {
			releaseFirst()
		}
	})

	key := Reference{ObjectNumber: 72}
	stream := Stream{Data: []byte("surviving retry payload")}
	producerCtx, cancelProducer := context.WithCancel(context.Background())
	defer cancelProducer()
	type acquireResult struct {
		data    []byte
		call    *decodedObjectStreamCall
		release func()
		err     error
	}
	startAcquire := func(ctx context.Context) <-chan acquireResult {
		done := make(chan acquireResult, 1)
		go func() {
			data, call, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
			done <- acquireResult{data: data, call: call, release: release, err: acquireErr}
		}()
		return done
	}
	waitForRefs := func(call *decodedObjectStreamCall, want int, label string) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for {
			resolver.mu.Lock()
			got := call.refs
			resolver.mu.Unlock()
			if got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: call refs = %d, want %d", label, got, want)
			}
			time.Sleep(time.Millisecond)
		}
	}
	waitForWaiters := func(want int, label string) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for {
			resolver.decodedObjectStreamBudget.mu.Lock()
			got := len(resolver.decodedObjectStreamBudget.waiters)
			resolver.decodedObjectStreamBudget.mu.Unlock()
			if got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: decoded budget waiters = %d, want %d", label, got, want)
			}
			time.Sleep(time.Millisecond)
		}
	}

	producerDone := startAcquire(producerCtx)
	waitForWaiters(1, "queued producer")
	resolver.mu.Lock()
	oldCall := resolver.decodedObjectStreams[key]
	resolver.mu.Unlock()
	if oldCall == nil {
		t.Fatal("queued producer did not publish its in-progress call")
	}

	followerCtx, cancelFollower := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancelFollower()
	timedOutFollowerDone := startAcquire(followerCtx)
	waitForRefs(oldCall, 2, "producer and deadline-bound follower")

	survivorDone := startAcquire(context.Background())
	waitForRefs(oldCall, 3, "producer and both followers")

	select {
	case result := <-timedOutFollowerDone:
		if !errors.Is(result.err, context.DeadlineExceeded) {
			t.Fatalf("deadline-bound follower error = %v, want deadline exceeded", result.err)
		}
	case <-time.After(time.Second):
		t.Fatal("deadline-bound follower did not return")
	}
	waitForRefs(oldCall, 2, "producer and surviving follower")

	cancelProducer()
	select {
	case result := <-producerDone:
		if !errors.Is(result.err, context.Canceled) {
			t.Fatalf("queued producer error = %v, want context cancellation", result.err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled queued producer did not return")
	}

	deadline := time.Now().Add(time.Second)
	var retryCall *decodedObjectStreamCall
	for {
		resolver.mu.Lock()
		current := resolver.decodedObjectStreams[key]
		resolver.mu.Unlock()
		if current != nil && current != oldCall {
			retryCall = current
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("surviving follower did not publish a replacement call")
		}
		time.Sleep(time.Millisecond)
	}
	waitForWaiters(1, "surviving follower retry")
	waitForRefs(retryCall, 1, "replacement producer lease")

	releaseFirst()
	firstReleased = true
	var retried acquireResult
	select {
	case retried = <-survivorDone:
	case <-time.After(time.Second):
		t.Fatal("surviving follower did not complete after capacity was released")
	}
	if retried.err != nil {
		t.Fatalf("surviving follower retry: %v", retried.err)
	}
	if retried.call != retryCall || string(retried.data) != string(stream.Data) {
		retried.release()
		t.Fatalf("surviving retry = (%p, %q), want call %p and payload %q", retried.call, retried.data, retryCall, stream.Data)
	}
	retried.release()

	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	oldRefs := oldCall.refs
	oldData := oldCall.data
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	waiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	callbackMu.Lock()
	gotReservations := reservationCalls
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if remainingCalls != 0 || oldRefs != 0 || oldData != nil || used != 0 || waiters != 0 {
		t.Fatalf("final resolver state = (%d calls, old refs %d, old data %v, %d budget bytes, %d waiters), want all zero/nil",
			remainingCalls, oldRefs, oldData, used, waiters)
	}
	if gotReservations != 2 || gotReleases != 2 {
		t.Fatalf("external reservations/releases = %d/%d, want 2/2", gotReservations, gotReleases)
	}
}

// TestDecodedObjectStreamCanceledFollowerDoesNotAbortSuccessfulProducer verifies
// that canceling a shared-call follower while the producer is inside its external
// reservation callback releases only the follower lease and does not abort the
// producer's successful publication.
func TestDecodedObjectStreamCanceledFollowerDoesNotAbortSuccessfulProducer(t *testing.T) {
	callbackEntered := make(chan struct{})
	unblockCallback := make(chan struct{})
	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
			callbackMu.Unlock()
			close(callbackEntered)
			<-unblockCallback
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

	key := Reference{ObjectNumber: 73}
	stream := Stream{Data: []byte("producer survives follower cancellation")}
	type acquireResult struct {
		data    []byte
		call    *decodedObjectStreamCall
		release func()
		err     error
	}
	startAcquire := func(ctx context.Context) <-chan acquireResult {
		done := make(chan acquireResult, 1)
		go func() {
			data, call, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
			done <- acquireResult{data: data, call: call, release: release, err: acquireErr}
		}()
		return done
	}

	producerDone := startAcquire(context.Background())
	callbackBlocked := false
	var producerRelease func()
	t.Cleanup(func() {
		if callbackBlocked {
			close(unblockCallback)
		}
		if producerRelease != nil {
			producerRelease()
			return
		}
		select {
		case result := <-producerDone:
			if result.release != nil {
				result.release()
			}
		case <-time.After(time.Second):
		}
	})
	select {
	case <-callbackEntered:
		callbackBlocked = true
	case <-time.After(time.Second):
		t.Fatal("producer did not enter external reservation callback")
	}

	followerCtx, cancelFollower := context.WithCancel(context.Background())
	followerDone := startAcquire(followerCtx)
	resolver.mu.Lock()
	call := resolver.decodedObjectStreams[key]
	resolver.mu.Unlock()
	if call == nil {
		t.Fatal("producer did not publish its in-flight shared call")
	}
	followerDeadline := time.Now().Add(time.Second)
	var refs int
	for {
		resolver.mu.Lock()
		current := resolver.decodedObjectStreams[key]
		refs = call.refs
		resolver.mu.Unlock()
		if current != call {
			t.Fatalf("shared call changed before follower admission: got %p, want %p", current, call)
		}
		if refs == 2 {
			break
		}
		if time.Now().After(followerDeadline) {
			t.Fatalf("shared call = %p with %d refs, want producer and follower leases", call, refs)
		}
		time.Sleep(time.Millisecond)
	}

	cancelFollower()
	select {
	case follower := <-followerDone:
		if !errors.Is(follower.err, context.Canceled) {
			t.Fatalf("canceled follower error = %v, want context cancellation", follower.err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled follower did not return while producer callback was blocked")
	}
	resolver.mu.Lock()
	refs = call.refs
	resolver.mu.Unlock()
	if refs != 1 {
		t.Fatalf("shared call refs after follower cancellation = %d, want 1", refs)
	}

	close(unblockCallback)
	callbackBlocked = false
	var producer acquireResult
	select {
	case producer = <-producerDone:
	case <-time.After(time.Second):
		t.Fatal("producer did not publish after external reservation callback returned")
	}
	if producer.err != nil {
		t.Fatalf("producer acquire: %v", producer.err)
	}
	producerRelease = producer.release
	if producer.call != call || string(producer.data) != string(stream.Data) {
		t.Fatalf("producer result = (%p, %q), want shared call %p and payload %q", producer.call, producer.data, call, stream.Data)
	}

	resolver.mu.Lock()
	current := resolver.decodedObjectStreams[key]
	refs = call.refs
	resolver.mu.Unlock()
	if current != call || refs != 1 {
		producerRelease()
		producerRelease = nil
		t.Fatalf("published call = %p with %d refs, want original call %p with 1 ref", current, refs, call)
	}
	producerRelease()
	producerRelease = nil

	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	finalRefs := call.refs
	finalData := call.data
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	waiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	callbackMu.Lock()
	gotReservations := reservationCalls
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if remainingCalls != 0 || finalRefs != 0 || finalData != nil || used != 0 || waiters != 0 {
		t.Fatalf("final state = (%d calls, %d refs, data %v, %d budget bytes, %d waiters), want all zero/nil",
			remainingCalls, finalRefs, finalData, used, waiters)
	}
	if gotReservations != 1 || gotReleases != 1 {
		t.Fatalf("external reservations/releases = %d/%d, want 1/1", gotReservations, gotReleases)
	}
}

// TestDecodedObjectStreamSuccessfulProducerSurvivesConcurrentFollowerCancellation
// verifies that canceling every follower concurrently cannot cancel or evict
// the producer's still-live shared decoded-stream lease.
func TestDecodedObjectStreamSuccessfulProducerSurvivesConcurrentFollowerCancellation(t *testing.T) {
	const followerCount = 16
	callbackEntered := make(chan struct{})
	unblockCallback := make(chan struct{})
	var callbackGate sync.Once
	releaseCallbackGate := func() {
		callbackGate.Do(func() { close(unblockCallback) })
	}
	t.Cleanup(releaseCallbackGate)

	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
			callbackMu.Unlock()
			close(callbackEntered)
			<-unblockCallback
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

	key := Reference{ObjectNumber: 74}
	stream := Stream{Data: []byte("producer remains live after every follower cancels")}
	type acquireResult struct {
		data    []byte
		call    *decodedObjectStreamCall
		release func()
		err     error
	}
	producerDone := make(chan acquireResult, 1)
	go func() {
		data, call, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		producerDone <- acquireResult{data: data, call: call, release: release, err: acquireErr}
	}()
	producerReceived := false
	var producerRelease func()
	t.Cleanup(func() {
		releaseCallbackGate()
		if producerRelease != nil {
			producerRelease()
			return
		}
		if !producerReceived {
			select {
			case result := <-producerDone:
				if result.release != nil {
					result.release()
				}
			case <-time.After(time.Second):
			}
		}
	})

	select {
	case <-callbackEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter external reservation callback")
	}

	type follower struct {
		cancel context.CancelFunc
		done   chan error
	}
	followers := make([]follower, followerCount)
	for i := range followers {
		ctx, cancel := context.WithCancel(context.Background())
		followers[i] = follower{cancel: cancel, done: make(chan error, 1)}
		go func(done chan error, ctx context.Context) {
			_, _, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
			if release != nil {
				release()
			}
			done <- acquireErr
		}(followers[i].done, ctx)
	}

	callDeadline := time.Now().Add(time.Second)
	var sharedCall *decodedObjectStreamCall
	for {
		resolver.mu.Lock()
		current := resolver.decodedObjectStreams[key]
		refs := 0
		if current != nil {
			refs = current.refs
		}
		resolver.mu.Unlock()
		if refs == followerCount+1 {
			sharedCall = current
			break
		}
		if time.Now().After(callDeadline) {
			t.Fatalf("producer/follower references = %d, want %d", refs, followerCount+1)
		}
		time.Sleep(time.Millisecond)
	}

	var cancelStart sync.WaitGroup
	cancelStart.Add(1)
	var cancelers sync.WaitGroup
	cancelers.Add(followerCount)
	for i := range followers {
		go func(f follower) {
			defer cancelers.Done()
			cancelStart.Wait()
			f.cancel()
		}(followers[i])
	}
	cancelStart.Done()
	cancelers.Wait()

	for i := range followers {
		select {
		case followerErr := <-followers[i].done:
			if !errors.Is(followerErr, context.Canceled) {
				t.Fatalf("follower %d error = %v, want context.Canceled", i, followerErr)
			}
		case <-time.After(time.Second):
			t.Fatalf("follower %d did not return after cancellation", i)
		}
	}
	resolver.mu.Lock()
	refsAfterCancel := sharedCall.refs
	resolver.mu.Unlock()
	if refsAfterCancel != 1 {
		t.Fatalf("shared call refs after all follower cancellations = %d, want producer's single lease", refsAfterCancel)
	}

	releaseCallbackGate()
	var producer acquireResult
	select {
	case producer = <-producerDone:
		producerReceived = true
	case <-time.After(time.Second):
		t.Fatal("producer did not complete after reservation callback returned")
	}
	if producer.err != nil {
		t.Fatalf("producer acquire after follower cancellations: %v", producer.err)
	}
	producerRelease = producer.release
	if producer.call != sharedCall || string(producer.data) != string(stream.Data) {
		t.Fatalf("producer result = (%p, %q), want shared call %p and payload %q", producer.call, producer.data, sharedCall, stream.Data)
	}
	producerRelease()
	producerRelease = nil

	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	finalRefs := sharedCall.refs
	finalData := sharedCall.data
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	waiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	callbackMu.Lock()
	gotReservations := reservationCalls
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if remainingCalls != 0 || finalRefs != 0 || finalData != nil || used != 0 || waiters != 0 {
		t.Fatalf("final state = (%d calls, %d refs, data %v, %d budget bytes, %d waiters), want all zero/nil",
			remainingCalls, finalRefs, finalData, used, waiters)
	}
	if gotReservations != 1 || gotReleases != 1 {
		t.Fatalf("external reservations/releases = %d/%d, want 1/1", gotReservations, gotReleases)
	}
}

// TestDecodedObjectStreamFollowerCancellationRacingWithPublicationBalancesLeases
// exercises the shared-call completion/cancellation select boundary with many
// followers and verifies that either outcome returns exactly one lease.
func TestDecodedObjectStreamFollowerCancellationRacingWithPublicationBalancesLeases(t *testing.T) {
	const followerCount = 32
	callbackEntered := make(chan struct{})
	unblockCallback := make(chan struct{})
	var callbackGate sync.Once
	releaseCallbackGate := func() {
		callbackGate.Do(func() { close(unblockCallback) })
	}
	t.Cleanup(releaseCallbackGate)

	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
			callbackMu.Unlock()
			close(callbackEntered)
			<-unblockCallback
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

	key := Reference{ObjectNumber: 75}
	stream := Stream{Data: []byte("publication and follower cancellation race")}
	type acquireResult struct {
		data    []byte
		call    *decodedObjectStreamCall
		release func()
		err     error
	}
	producerDone := make(chan acquireResult, 1)
	go func() {
		data, call, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		producerDone <- acquireResult{data: data, call: call, release: release, err: acquireErr}
	}()
	var producerRelease func()
	producerReceived := false
	t.Cleanup(func() {
		releaseCallbackGate()
		if producerRelease != nil {
			producerRelease()
			return
		}
		if !producerReceived {
			select {
			case result := <-producerDone:
				if result.release != nil {
					result.release()
				}
			case <-time.After(time.Second):
			}
		}
	})

	select {
	case <-callbackEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter external reservation callback")
	}

	type follower struct {
		cancel context.CancelFunc
		done   chan acquireResult
	}
	followers := make([]follower, followerCount)
	for i := range followers {
		ctx, cancel := context.WithCancel(context.Background())
		followers[i] = follower{cancel: cancel, done: make(chan acquireResult, 1)}
		go func(done chan acquireResult, ctx context.Context) {
			data, call, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
			done <- acquireResult{data: data, call: call, release: release, err: acquireErr}
		}(followers[i].done, ctx)
	}

	deadline := time.Now().Add(time.Second)
	var sharedCall *decodedObjectStreamCall
	for {
		resolver.mu.Lock()
		current := resolver.decodedObjectStreams[key]
		refs := 0
		if current != nil {
			refs = current.refs
		}
		resolver.mu.Unlock()
		if refs == followerCount+1 {
			sharedCall = current
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("producer/follower references = %d, want %d", refs, followerCount+1)
		}
		time.Sleep(time.Millisecond)
	}

	startRace := make(chan struct{})
	var racers sync.WaitGroup
	racers.Add(followerCount + 1)
	for i := range followers {
		go func(f follower) {
			defer racers.Done()
			<-startRace
			f.cancel()
		}(followers[i])
	}
	go func() {
		defer racers.Done()
		<-startRace
		releaseCallbackGate()
	}()
	close(startRace)
	racers.Wait()

	canceled := 0
	succeeded := 0
	for i := range followers {
		select {
		case result := <-followers[i].done:
			switch {
			case errors.Is(result.err, context.Canceled):
				canceled++
				// Error results carry a no-op release callback; the reference
				// count below verifies that cancellation returned the follower lease.
			case result.err == nil:
				succeeded++
				if result.call != sharedCall || string(result.data) != string(stream.Data) {
					t.Fatalf("successful follower %d returned call %p and payload %q", i, result.call, result.data)
				}
				if result.release == nil {
					t.Fatalf("successful follower %d returned nil release callback", i)
				}
				result.release()
			default:
				t.Fatalf("follower %d returned unexpected error: %v", i, result.err)
			}
		case <-time.After(time.Second):
			t.Fatalf("follower %d did not finish publication/cancellation race", i)
		}
	}
	if canceled+succeeded != followerCount {
		t.Fatalf("follower outcomes = %d canceled + %d successful, want %d total", canceled, succeeded, followerCount)
	}
	resolver.mu.Lock()
	refsAfterFollowers := sharedCall.refs
	resolver.mu.Unlock()
	if refsAfterFollowers != 1 {
		t.Fatalf("shared call refs after follower completion = %d, want producer's single lease", refsAfterFollowers)
	}

	var producer acquireResult
	select {
	case producer = <-producerDone:
		producerReceived = true
	case <-time.After(time.Second):
		t.Fatal("producer did not finish after external reservation callback returned")
	}
	if producer.err != nil {
		t.Fatalf("producer acquire: %v", producer.err)
	}
	producerRelease = producer.release
	if producer.call != sharedCall || string(producer.data) != string(stream.Data) {
		t.Fatalf("producer result = (%p, %q), want shared call %p and payload %q", producer.call, producer.data, sharedCall, stream.Data)
	}
	producerRelease()
	producerRelease = nil

	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	finalRefs := sharedCall.refs
	finalData := sharedCall.data
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	waiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	callbackMu.Lock()
	gotReservations := reservationCalls
	gotReleases := releaseCalls
	callbackMu.Unlock()
	if remainingCalls != 0 || finalRefs != 0 || finalData != nil || used != 0 || waiters != 0 {
		t.Fatalf("final state = (%d calls, %d refs, data %v, %d budget bytes, %d waiters), want all zero/nil",
			remainingCalls, finalRefs, finalData, used, waiters)
	}
	if gotReservations != 1 || gotReleases != 1 {
		t.Fatalf("external reservations/releases = %d/%d, want 1/1", gotReservations, gotReleases)
	}
}

func TestDecodedObjectStreamConcurrentFollowerReleasesPreserveProducerLease(t *testing.T) {
	const followerCount = 32
	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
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

	key := Reference{ObjectNumber: 76}
	stream := Stream{Data: []byte("producer lease must survive every follower release")}
	producerData, producerCall, producerRelease, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("acquire producer lease: %v", err)
	}
	producerHeld := true
	t.Cleanup(func() {
		if producerHeld {
			producerRelease()
		}
	})

	followerReleases := make([]func(), 0, followerCount)
	for i := 0; i < followerCount; i++ {
		data, call, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		if acquireErr != nil {
			for _, held := range followerReleases {
				held()
			}
			t.Fatalf("acquire follower lease %d: %v", i, acquireErr)
		}
		if call != producerCall || string(data) != string(producerData) {
			release()
			for _, held := range followerReleases {
				held()
			}
			t.Fatalf("follower %d did not share producer call and payload", i)
		}
		followerReleases = append(followerReleases, release)
	}

	start := make(chan struct{})
	var releases sync.WaitGroup
	releases.Add(len(followerReleases))
	for _, release := range followerReleases {
		release := release
		go func() {
			defer releases.Done()
			<-start
			release()
		}()
	}
	close(start)
	releases.Wait()

	resolver.mu.Lock()
	retainedCall := resolver.decodedObjectStreams[key]
	refsAfterFollowers := producerCall.refs
	retainedData := producerCall.data
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	usedAfterFollowers := resolver.decodedObjectStreamBudget.used
	waitersAfterFollowers := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	callbackMu.Lock()
	reservationsBeforeProducerRelease := reservationCalls
	releasesBeforeProducerRelease := releaseCalls
	callbackMu.Unlock()

	if retainedCall != producerCall || refsAfterFollowers != 1 || string(retainedData) != string(producerData) {
		t.Fatalf("shared call after follower releases = (map %p, refs %d, payload %q), want producer call, one ref, and retained payload",
			retainedCall, refsAfterFollowers, retainedData)
	}
	if usedAfterFollowers != 64 || waitersAfterFollowers != 0 {
		t.Fatalf("decoded budget after follower releases = (%d bytes, %d waiters), want (64, 0)",
			usedAfterFollowers, waitersAfterFollowers)
	}
	if reservationsBeforeProducerRelease != 1 || releasesBeforeProducerRelease != 0 {
		t.Fatalf("external reservations/releases before producer release = %d/%d, want 1/0",
			reservationsBeforeProducerRelease, releasesBeforeProducerRelease)
	}

	producerRelease()
	producerHeld = false
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	finalRefs := producerCall.refs
	finalData := producerCall.data
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	finalBudget := resolver.decodedObjectStreamBudget.used
	finalWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	callbackMu.Lock()
	finalReservations := reservationCalls
	finalReleases := releaseCalls
	callbackMu.Unlock()
	if remainingCalls != 0 || finalRefs != 0 || finalData != nil || finalBudget != 0 || finalWaiters != 0 {
		t.Fatalf("final state = (%d calls, %d refs, data %v, %d budget bytes, %d waiters), want all zero/nil",
			remainingCalls, finalRefs, finalData, finalBudget, finalWaiters)
	}
	if finalReservations != 1 || finalReleases != 1 {
		t.Fatalf("final external reservations/releases = %d/%d, want 1/1", finalReservations, finalReleases)
	}
}

func TestDecodedObjectStreamConcurrentFollowerAcquisitionsAndReleasesPreserveProducerLease(t *testing.T) {
	const followerCount = 32
	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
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

	key := Reference{ObjectNumber: 77}
	stream := Stream{Data: []byte("concurrent followers must retain the producer lease")}
	producerData, producerCall, producerRelease, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("acquire producer lease: %v", err)
	}
	producerHeld := true
	t.Cleanup(func() {
		if producerHeld {
			producerRelease()
		}
	})

	type acquireResult struct {
		data    []byte
		call    *decodedObjectStreamCall
		release func()
		err     error
	}
	start := make(chan struct{})
	results := make(chan acquireResult, followerCount)
	var acquisitions sync.WaitGroup
	acquisitions.Add(followerCount)
	for i := 0; i < followerCount; i++ {
		go func() {
			defer acquisitions.Done()
			<-start
			data, call, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
			results <- acquireResult{data: data, call: call, release: release, err: acquireErr}
		}()
	}
	close(start)
	acquisitions.Wait()

	followerReleases := make([]func(), 0, followerCount)
	acquireResults := make([]acquireResult, followerCount)
	for i := range acquireResults {
		acquireResults[i] = <-results
		if acquireResults[i].release != nil {
			followerReleases = append(followerReleases, acquireResults[i].release)
		}
	}
	t.Cleanup(func() {
		for _, release := range followerReleases {
			release()
		}
	})
	for i, result := range acquireResults {
		if result.err != nil {
			t.Fatalf("acquire concurrent follower %d: %v", i, result.err)
		}
		if result.call != producerCall || string(result.data) != string(producerData) || result.release == nil {
			t.Fatalf("follower %d did not receive the shared call, payload, and lease", i)
		}
	}

	resolver.mu.Lock()
	retainedCall := resolver.decodedObjectStreams[key]
	refsAfterAcquisitions := producerCall.refs
	resolver.mu.Unlock()
	if retainedCall != producerCall || refsAfterAcquisitions != followerCount+1 {
		t.Fatalf("shared call after concurrent acquisitions = (%p, %d refs), want (%p, %d refs)",
			retainedCall, refsAfterAcquisitions, producerCall, followerCount+1)
	}

	startReleases := make(chan struct{})
	var releases sync.WaitGroup
	releases.Add(len(followerReleases))
	for _, release := range followerReleases {
		release := release
		go func() {
			defer releases.Done()
			<-startReleases
			release()
		}()
	}
	close(startReleases)
	releases.Wait()

	resolver.mu.Lock()
	retainedCall = resolver.decodedObjectStreams[key]
	refsAfterReleases := producerCall.refs
	retainedData := producerCall.data
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	usedAfterReleases := resolver.decodedObjectStreamBudget.used
	waitersAfterReleases := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	callbackMu.Lock()
	reservationsBeforeProducerRelease := reservationCalls
	releasesBeforeProducerRelease := releaseCalls
	callbackMu.Unlock()

	if retainedCall != producerCall || refsAfterReleases != 1 || string(retainedData) != string(producerData) {
		t.Fatalf("shared call after follower releases = (%p, %d refs, %q), want producer call, one ref, and retained payload",
			retainedCall, refsAfterReleases, retainedData)
	}
	if usedAfterReleases != 64 || waitersAfterReleases != 0 {
		t.Fatalf("decoded budget after follower releases = (%d bytes, %d waiters), want (64, 0)",
			usedAfterReleases, waitersAfterReleases)
	}
	if reservationsBeforeProducerRelease != 1 || releasesBeforeProducerRelease != 0 {
		t.Fatalf("external reservations/releases before producer release = %d/%d, want 1/0",
			reservationsBeforeProducerRelease, releasesBeforeProducerRelease)
	}

	producerRelease()
	producerHeld = false
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	finalRefs := producerCall.refs
	finalData := producerCall.data
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	finalBudget := resolver.decodedObjectStreamBudget.used
	finalWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	callbackMu.Lock()
	finalReservations := reservationCalls
	finalReleases := releaseCalls
	callbackMu.Unlock()
	if remainingCalls != 0 || finalRefs != 0 || finalData != nil || finalBudget != 0 || finalWaiters != 0 {
		t.Fatalf("final state = (%d calls, %d refs, data %v, %d budget bytes, %d waiters), want all zero/nil",
			remainingCalls, finalRefs, finalData, finalBudget, finalWaiters)
	}
	if finalReservations != 1 || finalReleases != 1 {
		t.Fatalf("final external reservations/releases = %d/%d, want 1/1", finalReservations, finalReleases)
	}
}

func TestDecodedObjectStreamFinalLeaseReleaseRacesWithSameKeyAcquire(t *testing.T) {
	const iterations = 64
	key := Reference{ObjectNumber: 78}
	stream := Stream{Data: []byte("shared payload")}

	for iteration := 0; iteration < iterations; iteration++ {
		var callbackMu sync.Mutex
		reservations := 0
		externalReleases := 0
		resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
			MaxDecodedObjectStreamBytes:           64,
			MaxConcurrentDecodedObjectStreamBytes: 64,
			ReserveDecodedBytes: func(int64) (func(), error) {
				callbackMu.Lock()
				reservations++
				callbackMu.Unlock()
				return func() {
					callbackMu.Lock()
					externalReleases++
					callbackMu.Unlock()
				}, nil
			},
		})
		if err != nil {
			t.Fatalf("iteration %d: create resolver: %v", iteration, err)
		}

		firstData, firstCall, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		if err != nil {
			t.Fatalf("iteration %d: acquire initial lease: %v", iteration, err)
		}
		if string(firstData) != string(stream.Data) {
			releaseFirst()
			t.Fatalf("iteration %d: initial payload = %q, want %q", iteration, firstData, stream.Data)
		}

		start := make(chan struct{})
		releaseDone := make(chan struct{})
		type acquireResult struct {
			data    []byte
			call    *decodedObjectStreamCall
			release func()
			err     error
		}
		acquired := make(chan acquireResult, 1)
		go func() {
			<-start
			releaseFirst()
			close(releaseDone)
		}()
		go func() {
			<-start
			data, call, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
			acquired <- acquireResult{data: data, call: call, release: release, err: acquireErr}
		}()
		close(start)

		result := <-acquired
		<-releaseDone
		if result.err != nil {
			t.Fatalf("iteration %d: acquire racing lease release: %v", iteration, result.err)
		}
		if result.release == nil || string(result.data) != string(stream.Data) {
			if result.release != nil {
				result.release()
			}
			t.Fatalf("iteration %d: racing acquisition returned payload %q and release %v", iteration, result.data, result.release != nil)
		}

		resolver.mu.Lock()
		retainedCall := resolver.decodedObjectStreams[key]
		firstRefs := firstCall.refs
		firstPayload := firstCall.data
		secondRefs := result.call.refs
		secondPayload := result.call.data
		resolver.mu.Unlock()
		resolver.decodedObjectStreamBudget.mu.Lock()
		used := resolver.decodedObjectStreamBudget.used
		waiters := len(resolver.decodedObjectStreamBudget.waiters)
		resolver.decodedObjectStreamBudget.mu.Unlock()

		if result.call == firstCall {
			if retainedCall != firstCall || firstRefs != 1 || string(firstPayload) != string(stream.Data) {
				result.release()
				t.Fatalf("iteration %d: same-call race state = (map %p, refs %d, payload %q), want original call with one live lease",
					iteration, retainedCall, firstRefs, firstPayload)
			}
		} else {
			if retainedCall != result.call || firstRefs != 0 || firstPayload != nil || secondRefs != 1 || string(secondPayload) != string(stream.Data) {
				result.release()
				t.Fatalf("iteration %d: replacement-call race state = (map %p, old refs %d/payload %v, new refs %d/payload %q), want clean old call and one live replacement lease",
					iteration, retainedCall, firstRefs, firstPayload, secondRefs, secondPayload)
			}
		}
		if used != 64 || waiters != 0 {
			result.release()
			t.Fatalf("iteration %d: decoded budget state = (%d bytes, %d waiters), want (64, 0)", iteration, used, waiters)
		}

		result.release()
		resolver.mu.Lock()
		remainingCalls := len(resolver.decodedObjectStreams)
		finalRefs := result.call.refs
		finalPayload := result.call.data
		resolver.mu.Unlock()
		resolver.decodedObjectStreamBudget.mu.Lock()
		finalBudget := resolver.decodedObjectStreamBudget.used
		finalWaiters := len(resolver.decodedObjectStreamBudget.waiters)
		resolver.decodedObjectStreamBudget.mu.Unlock()
		callbackMu.Lock()
		finalReservations := reservations
		finalReleases := externalReleases
		callbackMu.Unlock()
		if remainingCalls != 0 || finalRefs != 0 || finalPayload != nil || finalBudget != 0 || finalWaiters != 0 {
			t.Fatalf("iteration %d: final state = (%d calls, %d refs, payload %v, %d budget bytes, %d waiters), want all zero/nil",
				iteration, remainingCalls, finalRefs, finalPayload, finalBudget, finalWaiters)
		}
		if finalReservations == 0 || finalReservations != finalReleases {
			t.Fatalf("iteration %d: external reservations/releases = %d/%d, want equal nonzero counts",
				iteration, finalReservations, finalReleases)
		}
	}
}

func TestDecodedObjectStreamClosePreservesAdmittedSameKeyFollowerLease(t *testing.T) {
	reserveEntered := make(chan struct{})
	allowReserve := make(chan struct{})
	var allowOnce sync.Once
	unblockReserve := func() { allowOnce.Do(func() { close(allowReserve) }) }
	t.Cleanup(unblockReserve)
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
			close(reserveEntered)
			<-allowReserve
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

	key := Reference{ObjectNumber: 86}
	stream := Stream{Data: []byte("admitted shared payload")}
	type result struct {
		data    []byte
		call    *decodedObjectStreamCall
		release func()
		err     error
	}
	producerDone := make(chan result, 1)
	go func() {
		data, call, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		producerDone <- result{data: data, call: call, release: release, err: acquireErr}
	}()
	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter external decoded reservation callback")
	}

	resolver.mu.Lock()
	original := resolver.decodedObjectStreams[key]
	resolver.mu.Unlock()
	if original == nil {
		t.Fatal("producer did not publish its in-flight decoded call")
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close during admitted decoded producer: %v", err)
	}

	followerDone := make(chan result, 1)
	go func() {
		data, call, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		followerDone <- result{data: data, call: call, release: release, err: acquireErr}
	}()
	var refs int
	deadline := time.After(time.Second)
	for {
		resolver.mu.Lock()
		refs = original.refs
		retained := resolver.decodedObjectStreams[key] == original
		resolver.mu.Unlock()
		if retained && refs == 2 {
			break
		}
		select {
		case <-deadline:
			unblockReserve()
			t.Fatalf("post-Close admitted follower state = (retained %v, refs %d), want (true, 2)", retained, refs)
		case <-time.After(time.Millisecond):
		}
	}

	unblockReserve()
	var producer, follower result
	select {
	case producer = <-producerDone:
	case <-time.After(time.Second):
		t.Fatal("admitted producer did not finish after Close")
	}
	select {
	case follower = <-followerDone:
	case <-time.After(time.Second):
		if producer.release != nil {
			producer.release()
		}
		t.Fatal("admitted same-key follower did not finish after Close")
	}
	if producer.err != nil || follower.err != nil {
		if producer.release != nil {
			producer.release()
		}
		if follower.release != nil {
			follower.release()
		}
		t.Fatalf("producer/follower errors after Close = %v / %v, want nil", producer.err, follower.err)
	}
	if producer.call != original || follower.call != original || string(producer.data) != string(stream.Data) || string(follower.data) != string(stream.Data) {
		producer.release()
		follower.release()
		t.Fatalf("post-Close leases did not share the original payload and call")
	}

	resolver.mu.Lock()
	refs = original.refs
	resolver.mu.Unlock()
	if refs != 2 {
		producer.release()
		follower.release()
		t.Fatalf("shared decoded lease refs after publication = %d, want 2", refs)
	}
	producer.release()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used := resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 64 {
		follower.release()
		t.Fatalf("decoded budget after producer release = %d, want 64 for admitted follower", used)
	}
	follower.release()

	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	remainingRefs := original.refs
	remainingPayload := original.data
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used = resolver.decodedObjectStreamBudget.used
	waiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	callbackMu.Lock()
	finalReserveCalls := reserveCalls
	finalReleaseCalls := releaseCalls
	callbackMu.Unlock()
	if remainingCalls != 0 || remainingRefs != 0 || remainingPayload != nil || used != 0 || waiters != 0 {
		t.Fatalf("final admitted-close state = (%d calls, %d refs, payload %v, %d budget bytes, %d waiters), want all zero/nil",
			remainingCalls, remainingRefs, remainingPayload, used, waiters)
	}
	if finalReserveCalls != 1 || finalReleaseCalls != 1 {
		t.Fatalf("external reservation/release callbacks = %d/%d, want 1/1", finalReserveCalls, finalReleaseCalls)
	}
}

func TestDecodedObjectStreamClosePreservesProducerDuringFollowerCancellationPublicationRace(t *testing.T) {
	const followerCount = 32
	reserveEntered := make(chan struct{})
	allowReserve := make(chan struct{})
	var allowOnce sync.Once
	unblockReserve := func() { allowOnce.Do(func() { close(allowReserve) }) }
	t.Cleanup(unblockReserve)

	var callbackMu sync.Mutex
	reservationCalls := 0
	releaseCalls := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		ReserveDecodedBytes: func(int64) (func(), error) {
			callbackMu.Lock()
			reservationCalls++
			callbackMu.Unlock()
			close(reserveEntered)
			<-allowReserve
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

	key := Reference{ObjectNumber: 87}
	stream := Stream{Data: []byte("close and follower cancellation race")}
	type acquireResult struct {
		data    []byte
		call    *decodedObjectStreamCall
		release func()
		err     error
	}
	producerDone := make(chan acquireResult, 1)
	go func() {
		data, call, release, acquireErr := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		producerDone <- acquireResult{data: data, call: call, release: release, err: acquireErr}
	}()
	select {
	case <-reserveEntered:
	case <-time.After(time.Second):
		t.Fatal("producer did not enter external decoded reservation callback")
	}

	resolver.mu.Lock()
	original := resolver.decodedObjectStreams[key]
	resolver.mu.Unlock()
	if original == nil {
		t.Fatal("producer did not publish its in-flight decoded call")
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close during admitted decoded producer: %v", err)
	}

	startFollowers := make(chan struct{})
	followerResults := make(chan acquireResult, followerCount)
	cancelFollowers := make([]context.CancelFunc, followerCount)
	var followers sync.WaitGroup
	followers.Add(followerCount)
	for i := 0; i < followerCount; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		cancelFollowers[i] = cancel
		go func(ctx context.Context) {
			defer followers.Done()
			<-startFollowers
			data, call, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
			followerResults <- acquireResult{data: data, call: call, release: release, err: acquireErr}
		}(ctx)
	}
	close(startFollowers)

	deadline := time.After(time.Second)
	for {
		resolver.mu.Lock()
		refs := original.refs
		retained := resolver.decodedObjectStreams[key] == original
		resolver.mu.Unlock()
		if retained && refs == followerCount+1 {
			break
		}
		select {
		case <-deadline:
			unblockReserve()
			for _, cancel := range cancelFollowers {
				cancel()
			}
			t.Fatalf("post-Close follower state = (retained %v, refs %d), want (true, %d)", retained, refs, followerCount+1)
		case <-time.After(time.Millisecond):
		}
	}

	// Race successful producer publication against cancellation of every
	// admitted follower. Either select outcome is valid, but no follower may
	// consume the producer's lease or invalidate its eventual payload.
	startRace := make(chan struct{})
	go func() {
		<-startRace
		unblockReserve()
	}()
	go func() {
		<-startRace
		for _, cancel := range cancelFollowers {
			cancel()
		}
	}()
	close(startRace)

	var producer acquireResult
	select {
	case producer = <-producerDone:
	case <-time.After(time.Second):
		for _, cancel := range cancelFollowers {
			cancel()
		}
		t.Fatal("producer did not publish after external reservation was released")
	}
	if producer.err != nil || producer.call != original || producer.release == nil || string(producer.data) != string(stream.Data) {
		if producer.release != nil {
			producer.release()
		}
		for _, cancel := range cancelFollowers {
			cancel()
		}
		t.Fatalf("producer publication after Close/cancellation race = (call %p, release %v, data %q, err %v), want original successful call",
			producer.call, producer.release != nil, producer.data, producer.err)
	}
	producerHeld := true
	t.Cleanup(func() {
		if producerHeld {
			producer.release()
		}
	})
	followers.Wait()

	var followerErr error
	for i := 0; i < followerCount; i++ {
		result := <-followerResults
		if result.err != nil {
			if !errors.Is(result.err, context.Canceled) && followerErr == nil {
				followerErr = fmt.Errorf("follower %d error = %v, want context.Canceled or successful publication", i, result.err)
			}
			// The acquisition API returns an inert release closure on errors.
			// A canceled follower must not retain a call or decoded payload.
			if result.call != nil || result.data != nil {
				if followerErr == nil {
					followerErr = fmt.Errorf("canceled follower %d retained call %p or payload %q", i, result.call, result.data)
				}
			}
			if result.release != nil {
				result.release()
			}
			continue
		}
		if result.call != original || result.release == nil || string(result.data) != string(stream.Data) {
			if result.release != nil {
				result.release()
			}
			if followerErr == nil {
				followerErr = fmt.Errorf("successful follower %d did not receive the original call and payload", i)
			}
			continue
		}
		result.release()
	}
	if followerErr != nil {
		t.Fatal(followerErr)
	}
	for _, cancel := range cancelFollowers {
		cancel()
	}

	resolver.mu.Lock()
	retainedCall := resolver.decodedObjectStreams[key]
	refsAfterFollowers := original.refs
	retainedData := original.data
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	usedAfterFollowers := resolver.decodedObjectStreamBudget.used
	waitersAfterFollowers := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	callbackMu.Lock()
	reservationsBeforeProducerRelease := reservationCalls
	releasesBeforeProducerRelease := releaseCalls
	callbackMu.Unlock()

	if retainedCall != original || refsAfterFollowers != 1 || string(retainedData) != string(stream.Data) {
		t.Fatalf("call after follower cancellation/publication race = (map %p, refs %d, payload %q), want original producer call with one lease",
			retainedCall, refsAfterFollowers, retainedData)
	}
	if usedAfterFollowers != 64 || waitersAfterFollowers != 0 {
		t.Fatalf("budget after follower cancellation/publication race = (%d bytes, %d waiters), want (64, 0)",
			usedAfterFollowers, waitersAfterFollowers)
	}
	if reservationsBeforeProducerRelease != 1 || releasesBeforeProducerRelease != 0 {
		t.Fatalf("external reservations/releases before producer release = %d/%d, want 1/0",
			reservationsBeforeProducerRelease, releasesBeforeProducerRelease)
	}

	producer.release()
	producerHeld = false
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	finalRefs := original.refs
	finalData := original.data
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	finalBudget := resolver.decodedObjectStreamBudget.used
	finalWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	callbackMu.Lock()
	finalReservations := reservationCalls
	finalReleases := releaseCalls
	callbackMu.Unlock()
	if remainingCalls != 0 || finalRefs != 0 || finalData != nil || finalBudget != 0 || finalWaiters != 0 {
		t.Fatalf("final Close/cancellation state = (%d calls, %d refs, data %v, %d budget bytes, %d waiters), want all zero/nil",
			remainingCalls, finalRefs, finalData, finalBudget, finalWaiters)
	}
	if finalReservations != 1 || finalReleases != 1 {
		t.Fatalf("final external reservations/releases = %d/%d, want 1/1", finalReservations, finalReleases)
	}
}

// TestDecodedObjectStreamCanceledAcquireRacesFinalLeaseRelease verifies that
// cancellation cannot strand a lease when a same-key acquisition races the
// eviction of the previous call's final lease.
func TestDecodedObjectStreamCanceledAcquireRacesFinalLeaseRelease(t *testing.T) {
	const iterations = 64
	key := Reference{ObjectNumber: 91}
	stream := Stream{Data: []byte("canceled acquire race payload")}

	for iteration := 0; iteration < iterations; iteration++ {
		var callbackMu sync.Mutex
		reservations := 0
		externalReleases := 0
		resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
			MaxDecodedObjectStreamBytes:           64,
			MaxConcurrentDecodedObjectStreamBytes: 64,
			ReserveDecodedBytes: func(int64) (func(), error) {
				callbackMu.Lock()
				reservations++
				callbackMu.Unlock()
				return func() {
					callbackMu.Lock()
					externalReleases++
					callbackMu.Unlock()
				}, nil
			},
		})
		if err != nil {
			t.Fatalf("iteration %d: create resolver: %v", iteration, err)
		}

		_, oldCall, releaseOld, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
		if err != nil {
			t.Fatalf("iteration %d: acquire initial lease: %v", iteration, err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		start := make(chan struct{})
		releaseDone := make(chan struct{})
		cancelDone := make(chan struct{})
		type acquireResult struct {
			data    []byte
			call    *decodedObjectStreamCall
			release func()
			err     error
		}
		acquired := make(chan acquireResult, 1)
		go func() {
			<-start
			releaseOld()
			close(releaseDone)
		}()
		go func() {
			<-start
			data, call, release, acquireErr := resolver.acquireDecodedObjectStream(ctx, key, stream)
			acquired <- acquireResult{data: data, call: call, release: release, err: acquireErr}
		}()
		go func() {
			<-start
			cancel()
			close(cancelDone)
		}()
		close(start)

		result := <-acquired
		<-releaseDone
		<-cancelDone
		if result.err != nil && !errors.Is(result.err, context.Canceled) {
			t.Fatalf("iteration %d: canceled racing acquisition error = %v, want context.Canceled or success", iteration, result.err)
		}
		if result.err == nil && (result.call == nil || result.release == nil || string(result.data) != string(stream.Data)) {
			if result.release != nil {
				result.release()
			}
			t.Fatalf("iteration %d: successful racing acquisition returned call %p, release %v, payload %q",
				iteration, result.call, result.release != nil, result.data)
		}
		if result.err != nil {
			if result.call != nil || result.data != nil {
				if result.release != nil {
					result.release()
				}
				t.Fatalf("iteration %d: canceled acquisition retained call %p or payload %q", iteration, result.call, result.data)
			}
			if result.release != nil {
				result.release()
			}
		}

		resolver.mu.Lock()
		retainedCall := resolver.decodedObjectStreams[key]
		oldRefs := oldCall.refs
		oldPayload := oldCall.data
		var activeRefs int
		var activePayload []byte
		if retainedCall != nil {
			activeRefs = retainedCall.refs
			activePayload = retainedCall.data
		}
		resolver.mu.Unlock()
		resolver.decodedObjectStreamBudget.mu.Lock()
		used := resolver.decodedObjectStreamBudget.used
		waiters := len(resolver.decodedObjectStreamBudget.waiters)
		resolver.decodedObjectStreamBudget.mu.Unlock()

		if result.err != nil {
			if retainedCall != nil || oldRefs != 0 || oldPayload != nil || used != 0 || waiters != 0 {
				t.Fatalf("iteration %d: canceled final-release state = (map %p, old refs %d/payload %v, budget %d, waiters %d), want empty state",
					iteration, retainedCall, oldRefs, oldPayload, used, waiters)
			}
		} else {
			if retainedCall != result.call || activeRefs != 1 || string(activePayload) != string(stream.Data) || used != 64 || waiters != 0 {
				t.Fatalf("iteration %d: successful final-release state = (map %p, refs %d, payload %q, budget %d, waiters %d), want one live lease",
					iteration, retainedCall, activeRefs, activePayload, used, waiters)
			}
			if result.call == oldCall {
				if oldRefs != 1 || string(oldPayload) != string(stream.Data) {
					result.release()
					t.Fatalf("iteration %d: joined old call = (%d refs, payload %q), want one retained lease", iteration, oldRefs, oldPayload)
				}
			} else if oldRefs != 0 || oldPayload != nil {
				result.release()
				t.Fatalf("iteration %d: replaced old call = (%d refs, payload %v), want fully released", iteration, oldRefs, oldPayload)
			}
			result.release()
		}

		resolver.mu.Lock()
		remainingCalls := len(resolver.decodedObjectStreams)
		oldFinalRefs := oldCall.refs
		oldFinalPayload := oldCall.data
		resolver.mu.Unlock()
		resolver.decodedObjectStreamBudget.mu.Lock()
		finalBudget := resolver.decodedObjectStreamBudget.used
		finalWaiters := len(resolver.decodedObjectStreamBudget.waiters)
		resolver.decodedObjectStreamBudget.mu.Unlock()
		callbackMu.Lock()
		finalReservations := reservations
		finalReleases := externalReleases
		callbackMu.Unlock()
		if remainingCalls != 0 || finalBudget != 0 || finalWaiters != 0 {
			t.Fatalf("iteration %d: final state = (%d calls, %d budget bytes, %d waiters), want all zero", iteration, remainingCalls, finalBudget, finalWaiters)
		}
		if oldFinalRefs != 0 || oldFinalPayload != nil {
			t.Fatalf("iteration %d: old call final state = (%d refs, payload %v), want fully released", iteration, oldFinalRefs, oldFinalPayload)
		}
		if finalReservations == 0 || finalReservations != finalReleases {
			t.Fatalf("iteration %d: external reservations/releases = %d/%d, want equal nonzero counts",
				iteration, finalReservations, finalReleases)
		}
	}
}

// TestObjectStreamHeaderBudgetCancellationAcrossKeysDoesNotLeak verifies that
// a header builder blocked behind another decoded call's retained header
// reservation releases its queue entry when canceled and can retry after the
// other call's final lease returns the shared budget.
func TestObjectStreamHeaderBudgetCancellationAcrossKeysDoesNotLeak(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 128,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	firstDecoded, firstCall, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire first decoded stream: %v", err)
	}
	firstHeader, err := resolver.acquireObjectStreamHeader(context.Background(), firstCall, stream, firstDecoded, resolver.objectStreamOptions())
	if err != nil {
		releaseFirst()
		t.Fatalf("build first object-stream header: %v", err)
	}
	if firstHeader == nil || len(firstHeader.numbers) != 1 {
		releaseFirst()
		t.Fatalf("first header = %#v, want one indexed object", firstHeader)
	}

	secondDecoded, secondCall, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 43}, stream)
	if err != nil {
		releaseFirst()
		t.Fatalf("acquire second decoded stream: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	secondDone := make(chan error, 1)
	go func() {
		_, err := resolver.acquireObjectStreamHeader(ctx, secondCall, stream, secondDecoded, resolver.objectStreamOptions())
		secondDone <- err
	}()
	waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)
	cancel()
	select {
	case err := <-secondDone:
		if !errors.Is(err, context.Canceled) {
			releaseSecond()
			releaseFirst()
			t.Fatalf("second header build error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		releaseSecond()
		releaseFirst()
		t.Fatal("second header builder did not return after cancellation")
	}

	secondCall.headerMu.Lock()
	secondHeader := secondCall.header
	secondErr := secondCall.headerErr
	secondBuilding := secondCall.headerBuilding
	secondReservation := secondCall.headerReservation
	secondCall.headerMu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	queued := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if secondHeader != nil || secondErr != nil || secondBuilding != nil || secondReservation != 0 {
		releaseSecond()
		releaseFirst()
		t.Fatalf("canceled second call header state = (header %p, error %v, building %v, reservation %d), want empty state", secondHeader, secondErr, secondBuilding, secondReservation)
	}
	if used != objectStreamHeaderReservationSize(1) || queued != 0 {
		releaseSecond()
		releaseFirst()
		t.Fatalf("header budget after cancellation = (%d bytes, %d waiters), want (%d, 0)", used, queued, objectStreamHeaderReservationSize(1))
	}

	releaseFirst()
	resolver.objectStreamHeaderBudget.mu.Lock()
	used = resolver.objectStreamHeaderBudget.used
	queued = len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != 0 || queued != 0 {
		releaseSecond()
		t.Fatalf("header budget after first call's final lease = (%d bytes, %d waiters), want (0, 0)", used, queued)
	}

	secondHeader, err = resolver.acquireObjectStreamHeader(context.Background(), secondCall, stream, secondDecoded, resolver.objectStreamOptions())
	if err != nil {
		releaseSecond()
		t.Fatalf("retry second header build after budget becomes available: %v", err)
	}
	if secondHeader == nil || len(secondHeader.numbers) != 1 || secondHeader.numbers[0] != 5 || secondHeader.offsets[0] != 0 {
		releaseSecond()
		t.Fatalf("retried second header = %#v, want one valid entry (5, 0)", secondHeader)
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	used = resolver.objectStreamHeaderBudget.used
	queued = len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != objectStreamHeaderReservationSize(1) || queued != 0 {
		releaseSecond()
		t.Fatalf("header budget after retry = (%d bytes, %d waiters), want (%d, 0)", used, queued, objectStreamHeaderReservationSize(1))
	}

	releaseSecond()
	resolver.objectStreamHeaderBudget.mu.Lock()
	used = resolver.objectStreamHeaderBudget.used
	queued = len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedQueued := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if used != 0 || queued != 0 || decodedUsed != 0 || decodedQueued != 0 {
		t.Fatalf("final budgets = (header %d/%d, decoded %d/%d), want all zero", used, queued, decodedUsed, decodedQueued)
	}
}

func TestObjectStreamHeaderBuilderCancellationAfterResolverCloseReleasesWaiter(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decoded, call, releaseLease, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}

	const headerReservation = int64(32)
	if err := resolver.objectStreamHeaderBudget.acquire(context.Background(), headerReservation); err != nil {
		releaseLease()
		t.Fatalf("occupy header budget: %v", err)
	}
	held := true
	defer func() {
		if held {
			resolver.objectStreamHeaderBudget.release(headerReservation)
		}
		releaseLease()
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type headerResult struct {
		header *objectStreamHeader
		err    error
	}
	builderDone := make(chan headerResult, 1)
	go func() {
		header, err := resolver.acquireObjectStreamHeader(ctx, call, stream, decoded, resolver.objectStreamOptions())
		builderDone <- headerResult{header: header, err: err}
	}()
	waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)

	if err := resolver.Close(); err != nil {
		t.Fatalf("close resolver while header builder waits: %v", err)
	}
	call.headerMu.Lock()
	building := call.headerBuilding
	call.headerMu.Unlock()
	if building == nil {
		t.Fatal("resolver close cleared the admitted header builder before cancellation")
	}

	cancel()
	select {
	case result := <-builderDone:
		if !errors.Is(result.err, context.Canceled) {
			t.Fatalf("canceled header builder error = %v, want context.Canceled", result.err)
		}
		if result.header != nil {
			t.Fatalf("canceled header builder returned header %#v, want nil", result.header)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled header builder did not leave the header budget wait")
	}

	call.headerMu.Lock()
	building = call.headerBuilding
	header := call.header
	headerErr := call.headerErr
	call.headerMu.Unlock()
	if building != nil || header != nil || headerErr != nil {
		t.Fatalf("header state after cancellation = (building %v, header %#v, error %v), want all empty", building != nil, header, headerErr)
	}

	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	queued := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != headerReservation || queued != 0 {
		t.Fatalf("header budget after cancellation = (%d bytes, %d waiters), want (%d, 0)", used, queued, headerReservation)
	}

	resolver.objectStreamHeaderBudget.release(headerReservation)
	held = false
	releaseLease()
	resolver.objectStreamHeaderBudget.mu.Lock()
	used = resolver.objectStreamHeaderBudget.used
	queued = len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != 0 || queued != 0 {
		t.Fatalf("header budget after final lease release = (%d bytes, %d waiters), want (0, 0)", used, queued)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedQueued := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if decodedUsed != 0 || decodedQueued != 0 {
		t.Fatalf("decoded budget after final lease release = (%d bytes, %d waiters), want (0, 0)", decodedUsed, decodedQueued)
	}
}

func TestObjectStreamHeaderBuilderCancellationAfterBudgetGrantReleasesReservation(t *testing.T) {
	ctx := &cancelAfterErrContext{
		Context:  context.Background(),
		cancelAt: 4, // Builder admission, budget admission, locked budget check, then header parsing.
		done:     make(chan struct{}),
	}
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decoded, call, releaseLease, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer releaseLease()

	header, err := resolver.acquireObjectStreamHeader(ctx, call, stream, decoded, resolver.objectStreamOptions())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("header builder error = %v, want context.Canceled", err)
	}
	if header != nil {
		t.Fatalf("canceled header builder returned %#v, want nil", header)
	}
	if ctx.checks != 6 {
		t.Fatalf("context Err checks = %d, want cancellation at check 4 plus two publication checkpoints", ctx.checks)
	}

	call.headerMu.Lock()
	building := call.headerBuilding
	cachedHeader := call.header
	cachedErr := call.headerErr
	headerReservation := call.headerReservation
	call.headerMu.Unlock()
	if building != nil || cachedHeader != nil || cachedErr != nil || headerReservation != 0 {
		t.Fatalf("header state after post-grant cancellation = (building %v, header %#v, error %v, reservation %d), want all empty", building != nil, cachedHeader, cachedErr, headerReservation)
	}

	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	queued := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != 0 || queued != 0 {
		t.Fatalf("header budget after post-grant cancellation = (%d bytes, %d waiters), want (0, 0)", used, queued)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedQueued := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if decodedUsed != 64 || decodedQueued != 0 {
		t.Fatalf("decoded budget while producer lease remains = (%d bytes, %d waiters), want (64, 0)", decodedUsed, decodedQueued)
	}

	releaseLease()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed = resolver.decodedObjectStreamBudget.used
	decodedQueued = len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if decodedUsed != 0 || decodedQueued != 0 {
		t.Fatalf("decoded budget after final lease release = (%d bytes, %d waiters), want (0, 0)", decodedUsed, decodedQueued)
	}
}

func TestObjectStreamHeaderBuilderCancellationAfterParseBeforePublicationReleasesReservation(t *testing.T) {
	ctx := &cancelAfterErrContext{
		Context:  context.Background(),
		cancelAt: 7, // acquire entry, budget entry/admission, parser entry/loop/exit, then publication check.
		done:     make(chan struct{}),
	}
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decoded, call, releaseLease, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer releaseLease()

	header, err := resolver.acquireObjectStreamHeader(ctx, call, stream, decoded, resolver.objectStreamOptions())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("header builder error = %v, want context.Canceled", err)
	}
	if header != nil {
		t.Fatalf("canceled header builder returned %#v, want nil", header)
	}
	if ctx.checks != 9 {
		t.Fatalf("context Err checks = %d, want cancellation at check 7 plus two publication checkpoints", ctx.checks)
	}

	call.headerMu.Lock()
	building := call.headerBuilding
	cachedHeader := call.header
	cachedErr := call.headerErr
	headerReservation := call.headerReservation
	call.headerMu.Unlock()
	if building != nil || cachedHeader != nil || cachedErr != nil || headerReservation != 0 {
		t.Fatalf("header state after pre-publication cancellation = (building %v, header %#v, error %v, reservation %d), want all empty", building != nil, cachedHeader, cachedErr, headerReservation)
	}

	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	queued := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != 0 || queued != 0 {
		t.Fatalf("header budget after pre-publication cancellation = (%d bytes, %d waiters), want (0, 0)", used, queued)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedQueued := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if decodedUsed != 64 || decodedQueued != 0 {
		t.Fatalf("decoded budget while producer lease remains = (%d bytes, %d waiters), want (64, 0)", decodedUsed, decodedQueued)
	}

	releaseLease()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed = resolver.decodedObjectStreamBudget.used
	decodedQueued = len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if decodedUsed != 0 || decodedQueued != 0 {
		t.Fatalf("decoded budget after final lease release = (%d bytes, %d waiters), want (0, 0)", decodedUsed, decodedQueued)
	}
}

func TestObjectStreamHeaderBuilderCancellationDuringHeaderScanReleasesReservation(t *testing.T) {
	ctx := &cancelAfterErrContext{
		Context:  context.Background(),
		cancelAt: 6, // Builder admission, budget admission/check, parser entry, first pair, then second pair.
		done:     make(chan struct{}),
	}
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(2),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(2), "First": Number(8)},
		Data:       []byte("5 0 6 1 xy"),
	}
	decoded, call, releaseLease, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer releaseLease()

	header, err := resolver.acquireObjectStreamHeader(ctx, call, stream, decoded, resolver.objectStreamOptions())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("header builder error = %v, want context.Canceled", err)
	}
	if header != nil {
		t.Fatalf("canceled header builder returned %#v, want nil", header)
	}
	if ctx.checks != 8 {
		t.Fatalf("context Err checks = %d, want cancellation at check 6 plus two publication checkpoints", ctx.checks)
	}

	call.headerMu.Lock()
	building := call.headerBuilding
	cachedHeader := call.header
	cachedErr := call.headerErr
	headerReservation := call.headerReservation
	call.headerMu.Unlock()
	if building != nil || cachedHeader != nil || cachedErr != nil || headerReservation != 0 {
		t.Fatalf("header state after mid-scan cancellation = (building %v, header %#v, error %v, reservation %d), want all empty", building != nil, cachedHeader, cachedErr, headerReservation)
	}

	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	queued := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != 0 || queued != 0 {
		t.Fatalf("header budget after mid-scan cancellation = (%d bytes, %d waiters), want (0, 0)", used, queued)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedQueued := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if decodedUsed != 64 || decodedQueued != 0 {
		t.Fatalf("decoded budget while producer lease remains = (%d bytes, %d waiters), want (64, 0)", decodedUsed, decodedQueued)
	}

	releaseLease()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed = resolver.decodedObjectStreamBudget.used
	decodedQueued = len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if decodedUsed != 0 || decodedQueued != 0 {
		t.Fatalf("decoded budget after final lease release = (%d bytes, %d waiters), want (0, 0)", decodedUsed, decodedQueued)
	}
}

func TestObjectStreamHeaderBuilderSurvivesResolverCloseAfterBudgetGrant(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decoded, call, releaseLease, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer releaseLease()

	ctx := &closeResolverOnContextCheck{
		Context:  context.Background(),
		resolver: resolver,
		closeAt:  4, // Builder admission, budget admission/check, then parser entry.
	}
	header, err := resolver.acquireObjectStreamHeader(ctx, call, stream, decoded, resolver.objectStreamOptions())
	if err != nil {
		t.Fatalf("header builder after resolver Close: %v", err)
	}
	if header == nil || len(header.numbers) != 1 || header.numbers[0] != 5 || header.offsets[0] != 0 {
		t.Fatalf("header after resolver Close = %#v, want one valid member", header)
	}
	if ctx.checks < ctx.closeAt {
		t.Fatalf("context Err checks = %d, want at least %d checks including resolver Close", ctx.checks, ctx.closeAt)
	}
	resolver.mu.Lock()
	closed := resolver.closed
	resolver.mu.Unlock()
	if !closed {
		t.Fatal("resolver was not closed at parser entry")
	}

	call.headerMu.Lock()
	cachedHeader := call.header
	cachedErr := call.headerErr
	building := call.headerBuilding
	reservation := call.headerReservation
	call.headerMu.Unlock()
	if cachedHeader != header || cachedErr != nil || building != nil || reservation != objectStreamHeaderReservationSize(1) {
		t.Fatalf("published header state = (same header %v, error %v, building %v, reservation %d), want (true, nil, nil, %d)", cachedHeader == header, cachedErr, building != nil, reservation, objectStreamHeaderReservationSize(1))
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if headerUsed != objectStreamHeaderReservationSize(1) || headerWaiters != 0 {
		t.Fatalf("header budget while decoded lease remains = (%d bytes, %d waiters), want (%d, 0)", headerUsed, headerWaiters, objectStreamHeaderReservationSize(1))
	}

	releaseLease()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed = resolver.objectStreamHeaderBudget.used
	headerWaiters = len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if headerUsed != 0 || headerWaiters != 0 || decodedUsed != 0 || decodedWaiters != 0 {
		t.Fatalf("budgets after final lease release = (header %d/%d, decoded %d/%d), want all zero", headerUsed, headerWaiters, decodedUsed, decodedWaiters)
	}
}

func TestObjectStreamHeaderBuilderCancellationAfterBudgetGrantAndResolverClose(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decoded, call, releaseLease, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer releaseLease()

	ctx := &closeAndCancelResolverContext{
		Context:  context.Background(),
		resolver: resolver,
		cancelAt: 4, // Builder admission, budget admission/check, then parser entry.
		done:     make(chan struct{}),
	}
	header, err := resolver.acquireObjectStreamHeader(ctx, call, stream, decoded, resolver.objectStreamOptions())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("header builder error = %v, want context.Canceled", err)
	}
	if header != nil {
		t.Fatalf("canceled header builder returned %#v, want nil", header)
	}
	if ctx.checks != 6 {
		t.Fatalf("context Err checks = %d, want cancellation at check 4 plus two publication checkpoints", ctx.checks)
	}
	resolver.mu.Lock()
	closed := resolver.closed
	resolver.mu.Unlock()
	if !closed {
		t.Fatal("resolver was not closed when context canceled")
	}

	call.headerMu.Lock()
	building := call.headerBuilding
	cachedHeader := call.header
	cachedErr := call.headerErr
	reservation := call.headerReservation
	call.headerMu.Unlock()
	if building != nil || cachedHeader != nil || cachedErr != nil || reservation != 0 {
		t.Fatalf("header state after close and cancellation = (building %v, header %#v, error %v, reservation %d), want all empty", building != nil, cachedHeader, cachedErr, reservation)
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if headerUsed != 0 || headerWaiters != 0 {
		t.Fatalf("header budget after close and cancellation = (%d bytes, %d waiters), want (0, 0)", headerUsed, headerWaiters)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if decodedUsed != 64 || decodedWaiters != 0 {
		t.Fatalf("decoded budget while producer lease remains = (%d bytes, %d waiters), want (64, 0)", decodedUsed, decodedWaiters)
	}

	releaseLease()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed = resolver.decodedObjectStreamBudget.used
	decodedWaiters = len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if decodedUsed != 0 || decodedWaiters != 0 {
		t.Fatalf("decoded budget after final lease release = (%d bytes, %d waiters), want (0, 0)", decodedUsed, decodedWaiters)
	}
}

func TestObjectStreamHeaderBuilderPanicReleasesReservation(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decoded, call, releaseLease, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer releaseLease()

	ctx := &panicAtErrResolverContext{
		Context: context.Background(),
		panicAt: 5, // Panic at the first lexer check, after header-index allocation.
	}
	var recovered any
	func() {
		defer func() {
			recovered = recover()
		}()
		_, _ = resolver.acquireObjectStreamHeader(ctx, call, stream, decoded, resolver.objectStreamOptions())
	}()
	if recovered != "object-stream header parser panic" {
		t.Fatalf("header builder panic = %v, want injected header-scan panic", recovered)
	}
	if ctx.checks != 5 {
		t.Fatalf("context Err checks = %d, want panic during header scanning after budget grant", ctx.checks)
	}

	call.headerMu.Lock()
	building := call.headerBuilding
	cachedHeader := call.header
	cachedErr := call.headerErr
	reservation := call.headerReservation
	call.headerMu.Unlock()
	if building != nil || cachedHeader != nil || cachedErr != nil || reservation != 0 {
		t.Fatalf("header state after panic = (building %v, header %#v, error %v, reservation %d), want all empty", building != nil, cachedHeader, cachedErr, reservation)
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if headerUsed != 0 || headerWaiters != 0 {
		t.Fatalf("header budget after panic = (%d bytes, %d waiters), want (0, 0)", headerUsed, headerWaiters)
	}
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if decodedUsed != 64 || decodedWaiters != 0 {
		t.Fatalf("decoded budget while producer lease remains = (%d bytes, %d waiters), want (64, 0)", decodedUsed, decodedWaiters)
	}

	releaseLease()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed = resolver.decodedObjectStreamBudget.used
	decodedWaiters = len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if decodedUsed != 0 || decodedWaiters != 0 {
		t.Fatalf("decoded budget after final lease release = (%d bytes, %d waiters), want (0, 0)", decodedUsed, decodedWaiters)
	}
}

func TestObjectStreamHeaderBuilderWaiterCancellationAndCloseDoNotBlockPanicRecovery(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decoded, call, releaseLease, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer releaseLease()

	builderContext := &gatedPanicAtErrResolverContext{
		Context:  context.Background(),
		resolver: resolver,
		panicAt:  4,
		entered:  make(chan struct{}),
		release:  make(chan struct{}),
	}
	var releaseBuilder sync.Once
	unblockBuilder := func() { releaseBuilder.Do(func() { close(builderContext.release) }) }
	defer unblockBuilder()

	type builderResult struct {
		panicValue any
	}
	builderDone := make(chan builderResult, 1)
	go func() {
		var recovered any
		func() {
			defer func() {
				recovered = recover()
			}()
			_, _ = resolver.acquireObjectStreamHeader(builderContext, call, stream, decoded, resolver.objectStreamOptions())
		}()
		builderDone <- builderResult{panicValue: recovered}
	}()

	select {
	case <-builderContext.entered:
	case <-time.After(time.Second):
		t.Fatal("header builder did not reach parser entry")
	}

	cancelingContext, cancelWaiter := context.WithCancel(context.Background())
	defer cancelWaiter()
	canceledWaiterContext := &observedDoneContext{
		Context:  cancelingContext,
		observed: make(chan struct{}),
	}
	activeWaiterContext := &observedDoneContext{
		Context:  context.Background(),
		observed: make(chan struct{}),
	}
	activeWaiterContext2 := &observedDoneContext{
		Context:  context.Background(),
		observed: make(chan struct{}),
	}
	type waiterResult struct {
		header *objectStreamHeader
		err    error
	}
	canceledWaiterDone := make(chan waiterResult, 1)
	activeWaiterDone := make(chan waiterResult, 1)
	activeWaiterDone2 := make(chan waiterResult, 1)
	go func() {
		header, err := resolver.acquireObjectStreamHeader(canceledWaiterContext, call, stream, decoded, resolver.objectStreamOptions())
		canceledWaiterDone <- waiterResult{header: header, err: err}
	}()
	go func() {
		header, err := resolver.acquireObjectStreamHeader(activeWaiterContext, call, stream, decoded, resolver.objectStreamOptions())
		activeWaiterDone <- waiterResult{header: header, err: err}
	}()
	go func() {
		header, err := resolver.acquireObjectStreamHeader(activeWaiterContext2, call, stream, decoded, resolver.objectStreamOptions())
		activeWaiterDone2 <- waiterResult{header: header, err: err}
	}()

	for i, ctx := range []*observedDoneContext{canceledWaiterContext, activeWaiterContext, activeWaiterContext2} {
		select {
		case <-ctx.observed:
		case <-time.After(time.Second):
			t.Fatalf("header waiter %d did not join the in-flight builder", i)
		}
	}

	cancelWaiter()
	select {
	case result := <-canceledWaiterDone:
		if !errors.Is(result.err, context.Canceled) {
			t.Fatalf("canceled header waiter error = %v, want context.Canceled", result.err)
		}
		if result.header != nil {
			t.Fatal("canceled header waiter unexpectedly received a header")
		}
	case <-time.After(time.Second):
		t.Fatal("canceled header waiter did not leave the in-flight build")
	}

	// Closing the resolver must not revoke the already-admitted decoded lease
	// or prevent its surviving header waiter from recovering the shared build.
	if err := resolver.Close(); err != nil {
		t.Fatalf("close resolver while admitted header waiters remain: %v", err)
	}

	unblockBuilder()
	select {
	case result := <-builderDone:
		if result.panicValue != "object-stream header parser panic" {
			t.Fatalf("header builder panic = %v, want injected parser-entry panic", result.panicValue)
		}
	case <-time.After(time.Second):
		t.Fatal("panicking header builder did not finish")
	}

	var published *objectStreamHeader
	for i, done := range []<-chan waiterResult{activeWaiterDone, activeWaiterDone2} {
		select {
		case result := <-done:
			if result.err != nil {
				t.Fatalf("active header waiter %d retry error = %v", i, result.err)
			}
			if result.header == nil {
				t.Fatalf("active header waiter %d retry returned nil header", i)
			}
			if published == nil {
				published = result.header
			} else if result.header != published {
				t.Fatalf("active header waiter %d received a different header instance", i)
			}
		case <-time.After(time.Second):
			t.Fatalf("active header waiter %d did not recover after the panicking builder exited", i)
		}
	}

	call.headerMu.Lock()
	building := call.headerBuilding
	header := call.header
	headerErr := call.headerErr
	reservation := call.headerReservation
	call.headerMu.Unlock()
	if building != nil || header == nil || header != published || headerErr != nil || reservation != objectStreamHeaderReservationSize(1) {
		t.Fatalf("header state after waiter recovery = (building %v, header %v, error %v, reservation %d), want (nil, published, nil, %d)", building != nil, header != nil, headerErr, reservation, objectStreamHeaderReservationSize(1))
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if headerUsed != objectStreamHeaderReservationSize(1) || headerWaiters != 0 {
		t.Fatalf("header budget after waiter recovery = (%d bytes, %d waiters), want (%d, 0)", headerUsed, headerWaiters, objectStreamHeaderReservationSize(1))
	}

	releaseLease()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed = resolver.objectStreamHeaderBudget.used
	headerWaiters = len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if headerUsed != 0 || headerWaiters != 0 || decodedUsed != 0 || decodedWaiters != 0 {
		t.Fatalf("budgets after final lease release = (header %d/%d, decoded %d/%d), want all zero", headerUsed, headerWaiters, decodedUsed, decodedWaiters)
	}
}

// TestObjectStreamHeaderBudgetCancellationRacingWithGrantReleasesExactlyOnce
// verifies that cancellation and a newly granted header reservation can
// become observable together without leaking or double-releasing capacity.

func TestObjectStreamHeaderPanicReleaseHandsReservationToQueuedKeyBeforeRetry(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 128,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decodedA, callA, releaseA, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire first decoded lease: %v", err)
	}
	defer releaseA()
	decodedB, callB, releaseB, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 43}, stream)
	if err != nil {
		t.Fatalf("acquire second decoded lease: %v", err)
	}
	defer releaseB()

	panicContext := &gatedPanicAtErrResolverContext{
		Context:  context.Background(),
		resolver: resolver,
		panicAt:  4,
		entered:  make(chan struct{}),
		release:  make(chan struct{}),
	}
	var unblock sync.Once
	unblockBuilder := func() { unblock.Do(func() { close(panicContext.release) }) }
	defer unblockBuilder()
	panicDone := make(chan any, 1)
	go func() {
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			_, _ = resolver.acquireObjectStreamHeader(panicContext, callA, stream, decodedA, resolver.objectStreamOptions())
		}()
		panicDone <- recovered
	}()
	select {
	case <-panicContext.entered:
	case <-time.After(time.Second):
		t.Fatal("first header builder did not reach parser entry")
	}

	activeContext := &observedDoneContext{Context: context.Background(), observed: make(chan struct{})}
	type headerResult struct {
		header *objectStreamHeader
		err    error
	}
	activeDone := make(chan headerResult, 1)
	go func() {
		header, err := resolver.acquireObjectStreamHeader(activeContext, callA, stream, decodedA, resolver.objectStreamOptions())
		activeDone <- headerResult{header: header, err: err}
	}()
	select {
	case <-activeContext.observed:
	case <-time.After(time.Second):
		t.Fatal("same-key waiter did not join the panicking builder")
	}

	otherDone := make(chan headerResult, 1)
	go func() {
		header, err := resolver.acquireObjectStreamHeader(context.Background(), callB, stream, decodedB, resolver.objectStreamOptions())
		otherDone <- headerResult{header: header, err: err}
	}()
	waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)

	unblockBuilder()
	select {
	case recovered := <-panicDone:
		if recovered != "object-stream header parser panic" {
			t.Fatalf("first builder panic = %v, want injected parser-entry panic", recovered)
		}
	case <-time.After(time.Second):
		t.Fatal("panicking first builder did not exit")
	}

	select {
	case result := <-otherDone:
		if result.err != nil || result.header == nil {
			t.Fatalf("queued different-key builder result = (%v, %v), want a valid header", result.header, result.err)
		}
	case <-time.After(time.Second):
		t.Fatal("different-key builder did not receive the released header reservation")
	}

	// The different key now owns the sole cached header reservation. The
	// original same-key waiter must remain queued until that lease is released.
	waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)
	releaseB()
	select {
	case result := <-activeDone:
		if result.err != nil || result.header == nil {
			t.Fatalf("same-key retry result = (%v, %v), want a valid header", result.header, result.err)
		}
	case <-time.After(time.Second):
		t.Fatal("same-key waiter did not retry after the other key released capacity")
	}
	releaseA()

	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed, headerWaiters := resolver.objectStreamHeaderBudget.used, len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed, decodedWaiters := resolver.decodedObjectStreamBudget.used, len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if headerUsed != 0 || headerWaiters != 0 || decodedUsed != 0 || decodedWaiters != 0 {
		t.Fatalf("budgets after panic handoff and final releases = (header %d/%d, decoded %d/%d), want all zero", headerUsed, headerWaiters, decodedUsed, decodedWaiters)
	}
}

func TestObjectStreamHeaderBudgetCancellationRacingWithGrantReleasesExactlyOnce(t *testing.T) {
	const iterations = 32
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	for iteration := 0; iteration < iterations; iteration++ {
		resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
			MaxDecodedObjectStreamBytes:           64,
			MaxConcurrentDecodedObjectStreamBytes: 128,
			MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
		})
		if err != nil {
			t.Fatalf("iteration %d: create resolver: %v", iteration, err)
		}

		firstDecoded, firstCall, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
		if err != nil {
			t.Fatalf("iteration %d: acquire first decoded lease: %v", iteration, err)
		}
		if _, err := resolver.acquireObjectStreamHeader(context.Background(), firstCall, stream, firstDecoded, resolver.objectStreamOptions()); err != nil {
			releaseFirst()
			t.Fatalf("iteration %d: build first header: %v", iteration, err)
		}

		secondDecoded, secondCall, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 43}, stream)
		if err != nil {
			releaseFirst()
			t.Fatalf("iteration %d: acquire second decoded lease: %v", iteration, err)
		}

		ctx := &headerGrantCancelRaceContext{
			Context:       context.Background(),
			done:          make(chan struct{}),
			doneRequested: make(chan struct{}),
			allowDone:     make(chan struct{}),
		}
		var unblockOnce sync.Once
		unblockCancellationWait := func() {
			unblockOnce.Do(func() {
				close(ctx.done)
				close(ctx.allowDone)
			})
		}
		defer unblockCancellationWait()
		builderDone := make(chan error, 1)
		go func() {
			_, err := resolver.acquireObjectStreamHeader(ctx, secondCall, stream, secondDecoded, resolver.objectStreamOptions())
			builderDone <- err
		}()
		waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)

		select {
		case <-ctx.doneRequested:
		case <-time.After(time.Second):
			releaseSecond()
			releaseFirst()
			t.Fatalf("iteration %d: header builder did not begin waiting for cancellation", iteration)
		}

		// Releasing the first call grants the queued reservation while Done()
		// is held, so both select cases become ready before acquire resumes.
		releaseFirst()
		unblockCancellationWait()

		select {
		case err := <-builderDone:
			if !errors.Is(err, context.Canceled) {
				releaseSecond()
				t.Fatalf("iteration %d: header builder error = %v, want context.Canceled", iteration, err)
			}
		case <-time.After(time.Second):
			releaseSecond()
			t.Fatalf("iteration %d: canceled header builder did not return", iteration)
		}

		secondCall.headerMu.Lock()
		header := secondCall.header
		headerErr := secondCall.headerErr
		building := secondCall.headerBuilding
		reservation := secondCall.headerReservation
		secondCall.headerMu.Unlock()
		resolver.objectStreamHeaderBudget.mu.Lock()
		headerUsed := resolver.objectStreamHeaderBudget.used
		headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
		resolver.objectStreamHeaderBudget.mu.Unlock()
		if header != nil || headerErr != nil || building != nil || reservation != 0 {
			releaseSecond()
			t.Fatalf("iteration %d: canceled header state = (header %p, error %v, building %v, reservation %d), want empty", iteration, header, headerErr, building, reservation)
		}
		if headerUsed != 0 || headerWaiters != 0 {
			releaseSecond()
			t.Fatalf("iteration %d: header budget after grant/cancel race = (%d bytes, %d waiters), want (0, 0)", iteration, headerUsed, headerWaiters)
		}

		releaseSecond()
		resolver.decodedObjectStreamBudget.mu.Lock()
		decodedUsed := resolver.decodedObjectStreamBudget.used
		decodedWaiters := len(resolver.decodedObjectStreamBudget.waiters)
		resolver.decodedObjectStreamBudget.mu.Unlock()
		if decodedUsed != 0 || decodedWaiters != 0 {
			t.Fatalf("iteration %d: decoded budget after final lease = (%d bytes, %d waiters), want (0, 0)", iteration, decodedUsed, decodedWaiters)
		}
	}
}

// This variant combines the simultaneous header-budget grant/cancellation race
// with resolver shutdown, and verifies Close preserves the surviving decoded lease.
func TestObjectStreamHeaderBudgetGrantCancellationAndResolverCloseRacePreservesActiveLease(t *testing.T) {
	const iterations = 32
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	for iteration := 0; iteration < iterations; iteration++ {
		resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
			MaxDecodedObjectStreamBytes:           64,
			MaxConcurrentDecodedObjectStreamBytes: 128,
			MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
		})
		if err != nil {
			t.Fatalf("iteration %d: create resolver: %v", iteration, err)
		}

		firstDecoded, firstCall, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
		if err != nil {
			t.Fatalf("iteration %d: acquire first decoded lease: %v", iteration, err)
		}
		if _, err := resolver.acquireObjectStreamHeader(context.Background(), firstCall, stream, firstDecoded, resolver.objectStreamOptions()); err != nil {
			releaseFirst()
			t.Fatalf("iteration %d: build first header: %v", iteration, err)
		}

		secondDecoded, secondCall, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 43}, stream)
		if err != nil {
			releaseFirst()
			t.Fatalf("iteration %d: acquire second decoded lease: %v", iteration, err)
		}

		ctx := &headerGrantCancelRaceContext{
			Context:       context.Background(),
			done:          make(chan struct{}),
			doneRequested: make(chan struct{}),
			allowDone:     make(chan struct{}),
		}
		var unblockOnce sync.Once
		unblockCancellationWait := func() {
			unblockOnce.Do(func() {
				close(ctx.done)
				close(ctx.allowDone)
			})
		}
		defer unblockCancellationWait()
		builderDone := make(chan error, 1)
		go func() {
			_, err := resolver.acquireObjectStreamHeader(ctx, secondCall, stream, secondDecoded, resolver.objectStreamOptions())
			builderDone <- err
		}()
		waitForSourceReadBudgetWaiters(t, resolver.objectStreamHeaderBudget, 1)

		select {
		case <-ctx.doneRequested:
		case <-time.After(time.Second):
			releaseSecond()
			releaseFirst()
			t.Fatalf("iteration %d: header builder did not begin waiting for cancellation", iteration)
		}

		// Releasing the first call grants the queued reservation while Done()
		// is held, so both select cases become ready before acquire resumes.
		releaseFirst()
		if err := resolver.Close(); err != nil {
			releaseSecond()
			t.Fatalf("iteration %d: close resolver during grant/cancel race: %v", iteration, err)
		}
		unblockCancellationWait()

		select {
		case err := <-builderDone:
			if !errors.Is(err, context.Canceled) {
				releaseSecond()
				t.Fatalf("iteration %d: header builder error = %v, want context.Canceled", iteration, err)
			}
		case <-time.After(time.Second):
			releaseSecond()
			t.Fatalf("iteration %d: canceled header builder did not return", iteration)
		}

		secondCall.headerMu.Lock()
		header := secondCall.header
		headerErr := secondCall.headerErr
		building := secondCall.headerBuilding
		reservation := secondCall.headerReservation
		secondCall.headerMu.Unlock()
		resolver.objectStreamHeaderBudget.mu.Lock()
		headerUsed := resolver.objectStreamHeaderBudget.used
		headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
		resolver.objectStreamHeaderBudget.mu.Unlock()
		if header != nil || headerErr != nil || building != nil || reservation != 0 {
			releaseSecond()
			t.Fatalf("iteration %d: canceled header state = (header %p, error %v, building %v, reservation %d), want empty", iteration, header, headerErr, building, reservation)
		}
		if headerUsed != 0 || headerWaiters != 0 {
			releaseSecond()
			t.Fatalf("iteration %d: header budget after grant/cancel race = (%d bytes, %d waiters), want (0, 0)", iteration, headerUsed, headerWaiters)
		}

		resolver.mu.Lock()
		closed := resolver.closed
		retainedCalls := len(resolver.decodedObjectStreams)
		resolver.mu.Unlock()
		if !closed || retainedCalls != 1 {
			releaseSecond()
			t.Fatalf("iteration %d: resolver close state = (closed %t, active decoded calls %d), want (true, 1)", iteration, closed, retainedCalls)
		}
		resolver.decodedObjectStreamBudget.mu.Lock()
		decodedWhileLeaseActive := resolver.decodedObjectStreamBudget.used
		resolver.decodedObjectStreamBudget.mu.Unlock()
		if decodedWhileLeaseActive != 64 {
			releaseSecond()
			t.Fatalf("iteration %d: decoded budget while admitted lease survives Close = %d, want 64", iteration, decodedWhileLeaseActive)
		}

		releaseSecond()
		resolver.decodedObjectStreamBudget.mu.Lock()
		decodedUsed := resolver.decodedObjectStreamBudget.used
		decodedWaiters := len(resolver.decodedObjectStreamBudget.waiters)
		resolver.decodedObjectStreamBudget.mu.Unlock()
		if decodedUsed != 0 || decodedWaiters != 0 {
			t.Fatalf("iteration %d: decoded budget after final lease = (%d bytes, %d waiters), want (0, 0)", iteration, decodedUsed, decodedWaiters)
		}
	}
}

// TestObjectStreamHeaderCachedResultStillHonorsConsumerCancellation verifies
// that a canceled consumer cannot use an already-cached header, while its
// cancellation does not invalidate the shared result or release another
// consumer's retained decoded-stream lease.
func TestObjectStreamHeaderCachedResultStillHonorsConsumerCancellation(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 128,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decoded, call, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire first decoded lease: %v", err)
	}
	secondDecoded, secondCall, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		releaseFirst()
		t.Fatalf("acquire second decoded lease: %v", err)
	}
	if secondCall != call || len(secondDecoded) != len(decoded) {
		releaseSecond()
		releaseFirst()
		t.Fatal("second consumer did not share the decoded object-stream call")
	}

	header, err := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
	if err != nil {
		releaseSecond()
		releaseFirst()
		t.Fatalf("build shared header: %v", err)
	}
	if header == nil || len(header.numbers) != 1 || header.numbers[0] != 5 {
		releaseSecond()
		releaseFirst()
		t.Fatalf("cached header = %#v, want one entry for object 5", header)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := resolver.acquireObjectStreamHeader(ctx, call, stream, decoded, resolver.objectStreamOptions())
	if !errors.Is(err, context.Canceled) {
		releaseSecond()
		releaseFirst()
		t.Fatalf("canceled cached-header lookup error = %v, want context.Canceled", err)
	}
	if got != nil {
		releaseSecond()
		releaseFirst()
		t.Fatalf("canceled cached-header lookup returned %p, want nil", got)
	}

	call.headerMu.Lock()
	cached := call.header
	reservation := call.headerReservation
	call.headerMu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if cached != header || reservation != objectStreamHeaderReservationSize(1) || headerUsed != objectStreamHeaderReservationSize(1) || headerWaiters != 0 {
		releaseSecond()
		releaseFirst()
		t.Fatalf("shared header after canceled lookup = (cached %p, reservation %d, budget %d, waiters %d), want (%p, %d, %d, 0)", cached, reservation, headerUsed, headerWaiters, header, objectStreamHeaderReservationSize(1), objectStreamHeaderReservationSize(1))
	}

	releaseFirst()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed = resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if headerUsed != objectStreamHeaderReservationSize(1) {
		releaseSecond()
		t.Fatalf("header budget after one of two leases released = %d, want %d", headerUsed, objectStreamHeaderReservationSize(1))
	}
	call.headerMu.Lock()
	cached = call.header
	call.headerMu.Unlock()
	if cached != header {
		releaseSecond()
		t.Fatalf("cached header after first lease release = %p, want %p", cached, header)
	}

	releaseSecond()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed = resolver.objectStreamHeaderBudget.used
	headerWaiters = len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	call.headerMu.Lock()
	cached = call.header
	reservation = call.headerReservation
	call.headerMu.Unlock()
	if cached != nil || reservation != 0 || headerUsed != 0 || headerWaiters != 0 || decodedUsed != 0 || decodedWaiters != 0 {
		t.Fatalf("resources after final lease = (header %p/%d, header budget %d/%d, decoded %d/%d), want all zero", cached, reservation, headerUsed, headerWaiters, decodedUsed, decodedWaiters)
	}
}

// TestObjectStreamHeaderCachedResultRemainsAvailableToAdmittedLeasesAfterClose
// verifies that Close does not invalidate a header retained by active decoded
// stream leases, and that the final lease still owns its cleanup.
func TestObjectStreamHeaderCachedResultRemainsAvailableToAdmittedLeasesAfterClose(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 128,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decoded, call, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire first decoded lease: %v", err)
	}
	secondDecoded, secondCall, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		releaseFirst()
		t.Fatalf("acquire second decoded lease: %v", err)
	}
	if secondCall != call || len(secondDecoded) != len(decoded) {
		releaseSecond()
		releaseFirst()
		t.Fatal("second consumer did not share the admitted decoded stream")
	}

	header, err := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
	if err != nil {
		releaseSecond()
		releaseFirst()
		t.Fatalf("build cached header before Close: %v", err)
	}
	if header == nil || len(header.numbers) != 1 || header.numbers[0] != 5 {
		releaseSecond()
		releaseFirst()
		t.Fatalf("cached header before Close = %#v, want one entry for object 5", header)
	}

	if err := resolver.Close(); err != nil {
		releaseSecond()
		releaseFirst()
		t.Fatalf("Close with admitted decoded leases: %v", err)
	}
	resolver.mu.Lock()
	closed := resolver.closed
	resolver.mu.Unlock()
	if !closed {
		releaseSecond()
		releaseFirst()
		t.Fatal("resolver did not enter closed state")
	}

	got, err := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
	if err != nil {
		releaseSecond()
		releaseFirst()
		t.Fatalf("read cached header through admitted lease after Close: %v", err)
	}
	if got != header {
		releaseSecond()
		releaseFirst()
		t.Fatalf("cached header after Close = %p, want original %p", got, header)
	}

	call.headerMu.Lock()
	cached := call.header
	reservation := call.headerReservation
	call.headerMu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if cached != header || reservation != objectStreamHeaderReservationSize(1) || headerUsed != objectStreamHeaderReservationSize(1) || headerWaiters != 0 || decodedUsed != 64 || decodedWaiters != 0 {
		releaseSecond()
		releaseFirst()
		t.Fatalf("resources after Close and cached lookup = (header %p/%d, header budget %d/%d, decoded budget %d/%d), want (%p/%d, %d/0, 64/0)", cached, reservation, headerUsed, headerWaiters, decodedUsed, decodedWaiters, header, objectStreamHeaderReservationSize(1), objectStreamHeaderReservationSize(1))
	}

	releaseFirst()
	call.headerMu.Lock()
	cached = call.header
	call.headerMu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed = resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if cached != header || headerUsed != objectStreamHeaderReservationSize(1) {
		releaseSecond()
		t.Fatalf("cached resources after first lease release = (header %p, budget %d), want (%p, %d)", cached, headerUsed, header, objectStreamHeaderReservationSize(1))
	}

	releaseSecond()
	call.headerMu.Lock()
	cached = call.header
	reservation = call.headerReservation
	call.headerMu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed = resolver.objectStreamHeaderBudget.used
	headerWaiters = len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed = resolver.decodedObjectStreamBudget.used
	decodedWaiters = len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if cached != nil || reservation != 0 || headerUsed != 0 || headerWaiters != 0 || decodedUsed != 0 || decodedWaiters != 0 || remainingCalls != 0 {
		t.Fatalf("resources after final post-Close lease = (header %p/%d, header budget %d/%d, decoded budget %d/%d, calls %d), want all zero", cached, reservation, headerUsed, headerWaiters, decodedUsed, decodedWaiters, remainingCalls)
	}
}

// observedErrContext reports after taking an Err snapshot, allowing tests to
// coordinate cancellation after a caller's initial check but before a lock.
type observedErrContext struct {
	context.Context
	observed chan struct{}
	once     sync.Once
}

type headerPublicationGateContext struct {
	context.Context
	mu       sync.Mutex
	checks   int
	gateAt   int
	observed chan struct{}
	allow    chan struct{}
	returned chan struct{}
}

func (c *headerPublicationGateContext) Err() error {
	c.mu.Lock()
	c.checks++
	gate := c.checks == c.gateAt
	if gate {
		close(c.observed)
	}
	c.mu.Unlock()
	if gate {
		<-c.allow
	}
	err := c.Context.Err()
	if gate {
		close(c.returned)
	}
	return err
}

func (c *observedErrContext) Err() error {
	err := c.Context.Err()
	c.once.Do(func() { close(c.observed) })
	return err
}

func TestObjectStreamHeaderCachedHitSurvivesOtherConsumerLeaseRelease(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 128,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	key := Reference{ObjectNumber: 42}
	firstDecoded, call, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("acquire first decoded lease: %v", err)
	}
	defer releaseFirst()
	secondDecoded, secondCall, releaseSecond, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("acquire second decoded lease: %v", err)
	}
	defer releaseSecond()
	if secondCall != call || !bytes.Equal(secondDecoded, firstDecoded) {
		t.Fatal("two consumers did not share the decoded payload and call")
	}

	cached, err := resolver.acquireObjectStreamHeader(context.Background(), call, stream, firstDecoded, resolver.objectStreamOptions())
	if err != nil {
		t.Fatalf("build cached header: %v", err)
	}
	if cached == nil || len(cached.numbers) != 1 || cached.numbers[0] != 5 {
		t.Fatalf("cached header = %#v, want one entry for object 5", cached)
	}

	ctx := &observedErrContext{Context: context.Background(), observed: make(chan struct{})}
	type result struct {
		header *objectStreamHeader
		err    error
	}
	done := make(chan result, 1)
	call.headerMu.Lock()
	go func() {
		header, lookupErr := resolver.acquireObjectStreamHeader(ctx, call, stream, secondDecoded, resolver.objectStreamOptions())
		done <- result{header: header, err: lookupErr}
	}()
	locked := true
	defer func() {
		if locked {
			call.headerMu.Unlock()
			<-done
		}
	}()
	select {
	case <-ctx.observed:
	case <-time.After(time.Second):
		t.Fatal("cached-header consumer did not perform its initial context check")
	}

	// The second consumer has not yet passed the held header lock. Releasing
	// the first lease must preserve the shared cached index for that consumer.
	releaseFirst()
	resolver.mu.Lock()
	refs := call.refs
	retainedData := call.data
	resolver.mu.Unlock()
	stillCached := call.header
	reservation := call.headerReservation
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if refs != 1 || retainedData == nil || stillCached != cached || reservation != objectStreamHeaderReservationSize(1) || headerUsed != objectStreamHeaderReservationSize(1) || headerWaiters != 0 || decodedUsed != 64 || decodedWaiters != 0 {
		t.Fatalf("resources while cached lookup waits = (refs %d, data %v, header %p/%d budget %d/%d, decoded %d/%d), want (1, retained, %p/%d budget %d/0, 64/0)",
			refs, retainedData != nil, stillCached, reservation, headerUsed, headerWaiters, decodedUsed, decodedWaiters, cached, objectStreamHeaderReservationSize(1), objectStreamHeaderReservationSize(1))
	}

	call.headerMu.Unlock()
	locked = false
	var got result
	select {
	case got = <-done:
	case <-time.After(time.Second):
		t.Fatal("cached-header lookup did not finish after header lock release")
	}
	if got.err != nil || got.header != cached {
		t.Fatalf("cached-header lookup after other lease release = (%p, %v), want (%p, nil)", got.header, got.err, cached)
	}

	releaseSecond()
	call.headerMu.Lock()
	stillCached = call.header
	reservation = call.headerReservation
	call.headerMu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed = resolver.objectStreamHeaderBudget.used
	headerWaiters = len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed = resolver.decodedObjectStreamBudget.used
	decodedWaiters = len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if stillCached != nil || reservation != 0 || headerUsed != 0 || headerWaiters != 0 || decodedUsed != 0 || decodedWaiters != 0 || remainingCalls != 0 {
		t.Fatalf("resources after final lease release = (header %p/%d budget %d/%d, decoded %d/%d, calls %d), want all zero",
			stillCached, reservation, headerUsed, headerWaiters, decodedUsed, decodedWaiters, remainingCalls)
	}
}

func TestObjectStreamHeaderCleanupCannotDamageSameKeyReplacement(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 128,
		MaxConcurrentObjectStreamHeaderBytes:  2 * objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	key := Reference{ObjectNumber: 42}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	oldDecoded, oldCall, releaseOld, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("acquire old decoded lease: %v", err)
	}
	oldHeader, err := resolver.acquireObjectStreamHeader(context.Background(), oldCall, stream, oldDecoded, resolver.objectStreamOptions())
	if err != nil {
		releaseOld()
		t.Fatalf("build old cached header: %v", err)
	}
	if oldHeader == nil {
		releaseOld()
		t.Fatal("old header builder returned nil")
	}

	// Pause final-lease cleanup after it removes the old call from the key map
	// but before it clears that call's cached header and returns its budgets.
	oldCall.headerMu.Lock()
	releaseDone := make(chan struct{})
	go func() {
		releaseOld()
		close(releaseDone)
	}()
	oldHeaderLocked := true
	defer func() {
		if oldHeaderLocked {
			oldCall.headerMu.Unlock()
		}
		<-releaseDone
	}()

	deadline := time.Now().Add(time.Second)
	for {
		resolver.mu.Lock()
		oldRefs := oldCall.refs
		oldPayload := oldCall.data
		currentCall := resolver.decodedObjectStreams[key]
		resolver.mu.Unlock()
		if oldRefs == 0 && oldPayload == nil && currentCall == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("old call did not detach before header cleanup: refs %d, payload retained %v, mapped call %p", oldRefs, oldPayload != nil, currentCall)
		}
		time.Sleep(time.Millisecond)
	}

	newDecoded, newCall, releaseNew, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("acquire replacement for same key during old header cleanup: %v", err)
	}
	defer releaseNew()
	if newCall == oldCall || !bytes.Equal(newDecoded, stream.Data) {
		t.Fatalf("replacement call/payload = (%p, %q), want a distinct call and %q", newCall, newDecoded, stream.Data)
	}
	newHeader, err := resolver.acquireObjectStreamHeader(context.Background(), newCall, stream, newDecoded, resolver.objectStreamOptions())
	if err != nil {
		t.Fatalf("build replacement header while old cleanup is paused: %v", err)
	}
	if newHeader == nil || newHeader == oldHeader || len(newHeader.numbers) != 1 || newHeader.numbers[0] != 5 {
		t.Fatalf("replacement header = %#v, want a distinct one-entry header for object 5", newHeader)
	}

	resolver.mu.Lock()
	mappedCall := resolver.decodedObjectStreams[key]
	resolver.mu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if mappedCall != newCall || headerUsed != 2*objectStreamHeaderReservationSize(1) || headerWaiters != 0 || decodedUsed != 128 || decodedWaiters != 0 {
		t.Fatalf("state before old cleanup resumes = (map %p, header %d/%d, decoded %d/%d), want (%p, %d/0, 128/0)",
			mappedCall, headerUsed, headerWaiters, decodedUsed, decodedWaiters, newCall, 2*objectStreamHeaderReservationSize(1))
	}

	oldCall.headerMu.Unlock()
	oldHeaderLocked = false
	select {
	case <-releaseDone:
	case <-time.After(time.Second):
		t.Fatal("old final-lease cleanup did not finish after header lock release")
	}

	oldCall.headerMu.Lock()
	oldCached := oldCall.header
	oldReservation := oldCall.headerReservation
	oldCall.headerMu.Unlock()
	newCall.headerMu.Lock()
	newCached := newCall.header
	newReservation := newCall.headerReservation
	newCall.headerMu.Unlock()
	resolver.mu.Lock()
	mappedCall = resolver.decodedObjectStreams[key]
	newRefs := newCall.refs
	newPayload := newCall.data
	resolver.mu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed = resolver.objectStreamHeaderBudget.used
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed = resolver.decodedObjectStreamBudget.used
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if oldCached != nil || oldReservation != 0 || newCached != newHeader || newReservation != objectStreamHeaderReservationSize(1) || mappedCall != newCall || newRefs != 1 || !bytes.Equal(newPayload, newDecoded) || headerUsed != objectStreamHeaderReservationSize(1) || decodedUsed != 64 {
		t.Fatalf("state after old cleanup = (old %p/%d, new %p/%d, map %p, refs %d, payload %v, budgets %d/%d), want old cleared and replacement intact",
			oldCached, oldReservation, newCached, newReservation, mappedCall, newRefs, bytes.Equal(newPayload, newDecoded), headerUsed, decodedUsed)
	}

	releaseNew()
	resolver.mu.Lock()
	remainingCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed = resolver.objectStreamHeaderBudget.used
	headerWaiters = len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed = resolver.decodedObjectStreamBudget.used
	decodedWaiters = len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	newCall.headerMu.Lock()
	newCached = newCall.header
	newReservation = newCall.headerReservation
	newCall.headerMu.Unlock()
	if remainingCalls != 0 || headerUsed != 0 || headerWaiters != 0 || decodedUsed != 0 || decodedWaiters != 0 || newCached != nil || newReservation != 0 {
		t.Fatalf("resources after replacement release = (calls %d, header %d/%d, decoded %d/%d, cache %p/%d), want all zero",
			remainingCalls, headerUsed, headerWaiters, decodedUsed, decodedWaiters, newCached, newReservation)
	}
}

func TestObjectStreamHeaderCachedResultHonorsCancellationWhileWaitingForLock(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decoded, call, release, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer release()

	cached, err := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
	if err != nil {
		t.Fatalf("build cached header: %v", err)
	}
	if cached == nil {
		t.Fatal("header builder returned nil header")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	observed := &observedErrContext{Context: ctx, observed: make(chan struct{})}
	call.headerMu.Lock()
	type result struct {
		header *objectStreamHeader
		err    error
	}
	done := make(chan result, 1)
	go func() {
		header, err := resolver.acquireObjectStreamHeader(observed, call, stream, decoded, resolver.objectStreamOptions())
		done <- result{header: header, err: err}
	}()
	select {
	case <-observed.observed:
	case <-time.After(time.Second):
		call.headerMu.Unlock()
		t.Fatal("cached-header lookup did not perform its initial context check")
	}
	// Err has already returned the pre-cancellation snapshot. Keep the
	// resolver lock held until cancellation is visible, forcing the lookup
	// to observe cancellation only after it obtains the cached-header lock.
	cancel()
	call.headerMu.Unlock()

	select {
	case got := <-done:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("cached-header lookup error = %v, want context.Canceled", got.err)
		}
		if got.header != nil {
			t.Fatalf("canceled cached-header lookup returned %p, want nil", got.header)
		}
	case <-time.After(time.Second):
		t.Fatal("cached-header lookup did not return after lock release")
	}

	call.headerMu.Lock()
	stillCached := call.header
	reservation := call.headerReservation
	call.headerMu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	waiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if stillCached != cached || reservation != objectStreamHeaderReservationSize(1) || used != objectStreamHeaderReservationSize(1) || waiters != 0 {
		t.Fatalf("shared header after canceled cache hit = (%p, reservation %d, budget %d, waiters %d), want (%p, %d, %d, 0)", stillCached, reservation, used, waiters, cached, objectStreamHeaderReservationSize(1), objectStreamHeaderReservationSize(1))
	}
}

func TestObjectStreamHeaderCachedErrorHonorsCancellationWhileWaitingForLock(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 x 42"),
	}
	decoded, call, release, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer release()

	_, parseErr := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
	if parseErr == nil || !strings.Contains(parseErr.Error(), "invalid object stream member offset") {
		t.Fatalf("initial header parse error = %v, want invalid member offset", parseErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	observed := &observedErrContext{Context: ctx, observed: make(chan struct{})}
	call.headerMu.Lock()
	type result struct {
		header *objectStreamHeader
		err    error
	}
	done := make(chan result, 1)
	go func() {
		header, err := resolver.acquireObjectStreamHeader(observed, call, stream, decoded, resolver.objectStreamOptions())
		done <- result{header: header, err: err}
	}()
	select {
	case <-observed.observed:
	case <-time.After(time.Second):
		call.headerMu.Unlock()
		t.Fatal("cached-error lookup did not perform its initial context check")
	}
	cancel()
	call.headerMu.Unlock()

	select {
	case got := <-done:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("cached-error lookup error = %v, want context.Canceled instead of %v", got.err, parseErr)
		}
		if got.header != nil {
			t.Fatalf("canceled cached-error lookup returned %p, want nil", got.header)
		}
	case <-time.After(time.Second):
		t.Fatal("cached-error lookup did not return after lock release")
	}

	call.headerMu.Lock()
	cachedErr := call.headerErr
	header := call.header
	building := call.headerBuilding
	reservation := call.headerReservation
	call.headerMu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	used := resolver.objectStreamHeaderBudget.used
	waiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if cachedErr != parseErr || header != nil || building != nil || reservation != 0 || used != 0 || waiters != 0 {
		t.Fatalf("shared state after canceled cached-error lookup = (error %v, header %p, building %v, reservation %d, budget %d, waiters %d), want (original error, nil, nil, 0, 0, 0)", cachedErr, header, building, reservation, used, waiters)
	}
}

func TestObjectStreamHeaderBuilderHonorsCancellationWhileWaitingForPublicationLock(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decoded, call, release, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded lease: %v", err)
	}
	defer release()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gate := &headerPublicationGateContext{
		Context: ctx, gateAt: 7,
		observed: make(chan struct{}), allow: make(chan struct{}), returned: make(chan struct{}),
	}
	type result struct {
		header *objectStreamHeader
		err    error
	}
	done := make(chan result, 1)
	go func() {
		header, err := resolver.acquireObjectStreamHeader(gate, call, stream, decoded, resolver.objectStreamOptions())
		done <- result{header: header, err: err}
	}()

	select {
	case <-gate.observed:
	case <-time.After(time.Second):
		t.Fatal("header builder did not reach the pre-publication context check")
	}
	// The builder has completed parsing and is paused immediately before its
	// publication check. Hold headerMu so it must wait after that check.
	call.headerMu.Lock()
	close(gate.allow)
	select {
	case <-gate.returned:
	case <-time.After(time.Second):
		call.headerMu.Unlock()
		t.Fatal("header builder did not finish its pre-publication context check")
	}
	cancel()
	call.headerMu.Unlock()

	select {
	case got := <-done:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("header builder error = %v, want context.Canceled", got.err)
		}
		if got.header != nil {
			t.Fatalf("canceled header builder returned %#v, want nil", got.header)
		}
	case <-time.After(time.Second):
		t.Fatal("header builder did not return after publication lock release")
	}

	call.headerMu.Lock()
	building, cached, cachedErr, reservation := call.headerBuilding, call.header, call.headerErr, call.headerReservation
	call.headerMu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	used, waiters := resolver.objectStreamHeaderBudget.used, len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if building != nil || cached != nil || cachedErr != nil || reservation != 0 || used != 0 || waiters != 0 {
		t.Fatalf("state after canceled publication = (building %v, header %p, error %v, reservation %d, budget %d, waiters %d), want all empty", building != nil, cached, cachedErr, reservation, used, waiters)
	}

	retried, err := resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
	if err != nil {
		t.Fatalf("retry header build: %v", err)
	}
	if retried == nil {
		t.Fatal("retry header build returned nil")
	}
}

func TestDecodedObjectStreamBuilderHonorsCancellationWhileWaitingForPublicationLock(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	key := Reference{ObjectNumber: 42}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gate := &headerPublicationGateContext{
		Context: ctx, gateAt: 5,
		observed: make(chan struct{}), allow: make(chan struct{}), returned: make(chan struct{}),
	}
	type result struct {
		data    []byte
		call    *decodedObjectStreamCall
		release func()
		err     error
	}
	done := make(chan result, 1)
	go func() {
		data, call, release, err := resolver.acquireDecodedObjectStream(gate, key, stream)
		done <- result{data: data, call: call, release: release, err: err}
	}()

	select {
	case <-gate.observed:
	case <-time.After(time.Second):
		t.Fatal("decoded-stream builder did not reach its pre-publication context check")
	}
	// The fifth Err call is the builder's final check after decoding. Hold the
	// resolver mutex while allowing that check to return nil, then cancel before
	// the builder can acquire the publication lock.
	resolver.mu.Lock()
	close(gate.allow)
	select {
	case <-gate.returned:
	case <-time.After(time.Second):
		resolver.mu.Unlock()
		t.Fatal("decoded-stream builder did not finish its pre-publication context check")
	}
	cancel()
	resolver.mu.Unlock()

	var got result
	select {
	case got = <-done:
	case <-time.After(time.Second):
		t.Fatal("decoded-stream builder did not return after publication lock release")
	}
	if !errors.Is(got.err, context.Canceled) {
		t.Fatalf("decoded-stream builder error = %v, want context.Canceled", got.err)
	}
	if got.data != nil || got.call != nil {
		t.Fatalf("canceled decoded-stream builder published data %p and call %p, want neither", got.data, got.call)
	}

	resolver.mu.Lock()
	remainingCall := resolver.decodedObjectStreams[key]
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used, waiters := resolver.decodedObjectStreamBudget.used, len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingCall != nil || used != 0 || waiters != 0 {
		t.Fatalf("state after canceled publication = (call %p, budget %d, waiters %d), want (nil, 0, 0)", remainingCall, used, waiters)
	}

	retried, retryCall, release, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
	if err != nil {
		t.Fatalf("retry decoded-stream acquisition: %v", err)
	}
	if retryCall == nil || !bytes.Equal(retried, stream.Data) {
		t.Fatalf("retry decoded payload = %q, call %p; want %q and a shared call", retried, retryCall, stream.Data)
	}
	release()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used, waiters = resolver.decodedObjectStreamBudget.used, len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	resolver.mu.Lock()
	remainingCall = resolver.decodedObjectStreams[key]
	resolver.mu.Unlock()
	if remainingCall != nil || used != 0 || waiters != 0 {
		t.Fatalf("resources after retry release = (call %p, budget %d, waiters %d), want (nil, 0, 0)", remainingCall, used, waiters)
	}
}

func TestObjectResolverCanceledProducerAndAllWaitersLeaveNoInflightState(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	readerStarted := make(chan struct{}, 1)
	allowRead := make(chan struct{})
	var readMu sync.Mutex
	readCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readMu.Lock()
		readCalls++
		readMu.Unlock()
		readerStarted <- struct{}{}
		<-allowRead
		return bytes.NewReader(data).ReadAt(p, off)
	})
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		InitialReadBytes:       64,
		MaxObjectBytes:         64,
		MaxConcurrentReadBytes: 64,
		MaxConcurrentReads:     1,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := Reference{ObjectNumber: 7}

	producerCtx, cancelProducer := context.WithCancel(context.Background())
	defer cancelProducer()
	producerDone := make(chan error, 1)
	go func() {
		_, resolveErr := resolver.ResolveContext(producerCtx, ref)
		producerDone <- resolveErr
	}()
	select {
	case <-readerStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter ReaderAt")
	}

	type waiter struct {
		cancel context.CancelFunc
		done   chan error
	}
	waiters := make([]waiter, 2)
	for i := range waiters {
		waiterCtx, cancel := context.WithCancel(context.Background())
		observed := &resolverWaiterContext{Context: waiterCtx, secondErr: make(chan struct{})}
		done := make(chan error, 1)
		waiters[i] = waiter{cancel: cancel, done: done}
		go func() {
			_, resolveErr := resolver.ResolveContext(observed, ref)
			done <- resolveErr
		}()
		select {
		case <-observed.secondErr:
		case <-time.After(2 * time.Second):
			t.Fatalf("waiter %d did not join the in-flight resolution", i)
		}
	}

	resolver.mu.Lock()
	call := resolver.inflight[ref]
	if call == nil || call.waiters != len(waiters) {
		got := -1
		if call != nil {
			got = call.waiters
		}
		resolver.mu.Unlock()
		t.Fatalf("registered in-flight waiters = %d, want %d", got, len(waiters))
	}
	resolver.mu.Unlock()

	for i := range waiters {
		waiters[i].cancel()
	}
	for i := range waiters {
		select {
		case resolveErr := <-waiters[i].done:
			if !errors.Is(resolveErr, context.Canceled) {
				t.Fatalf("waiter %d error = %v, want context.Canceled", i, resolveErr)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("canceled waiter %d did not return", i)
		}
	}

	resolver.mu.Lock()
	remainingWaiters := call.waiters
	resolver.mu.Unlock()
	if remainingWaiters != 0 {
		t.Fatalf("in-flight waiter claims after cancellation = %d, want 0", remainingWaiters)
	}
	cancelProducer()
	close(allowRead)
	select {
	case resolveErr := <-producerDone:
		if !errors.Is(resolveErr, context.Canceled) {
			t.Fatalf("producer error = %v, want context.Canceled", resolveErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled producer did not finish after ReaderAt returned")
	}

	readMu.Lock()
	gotReadCalls := readCalls
	readMu.Unlock()
	if gotReadCalls != 1 {
		t.Fatalf("ReaderAt calls = %d, want only the canceled producer read", gotReadCalls)
	}
	if got := resolver.CachedObjects(); got != 0 {
		t.Fatalf("cached objects = %d, want 0 after every caller canceled", got)
	}
	resolver.mu.Lock()
	inflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("in-flight resolutions = %d, want 0", inflight)
	}
	resolver.readBudget.mu.Lock()
	used, queued := resolver.readBudget.used, len(resolver.readBudget.waiters)
	resolver.readBudget.mu.Unlock()
	if used != 0 || queued != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("read resources after all callers canceled = (bytes %d, queued %d, slots %d), want all zero", used, queued, len(resolver.readSlots))
	}
}

func TestObjectResolverCanceledWaitersDoNotCancelProducer(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	readerStarted := make(chan struct{}, 1)
	allowRead := make(chan struct{})
	var readMu sync.Mutex
	readCalls := 0
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		readMu.Lock()
		readCalls++
		readMu.Unlock()
		readerStarted <- struct{}{}
		<-allowRead
		return bytes.NewReader(data).ReadAt(p, off)
	})
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		InitialReadBytes:       64,
		MaxObjectBytes:         64,
		MaxConcurrentReadBytes: 64,
		MaxConcurrentReads:     1,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := Reference{ObjectNumber: 7}

	producerDone := make(chan error, 1)
	go func() {
		object, resolveErr := resolver.ResolveContext(context.Background(), ref)
		if resolveErr == nil && object.Value != (Null{}) {
			resolveErr = fmt.Errorf("producer resolved value %#v, want null", object.Value)
		}
		producerDone <- resolveErr
	}()
	select {
	case <-readerStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not enter ReaderAt")
	}

	type waiter struct {
		cancel context.CancelFunc
		done   chan error
	}
	waiters := make([]waiter, 2)
	for i := range waiters {
		waiterCtx, cancel := context.WithCancel(context.Background())
		observed := &resolverWaiterContext{Context: waiterCtx, secondErr: make(chan struct{})}
		done := make(chan error, 1)
		waiters[i] = waiter{cancel: cancel, done: done}
		go func() {
			_, resolveErr := resolver.ResolveContext(observed, ref)
			done <- resolveErr
		}()
		select {
		case <-observed.secondErr:
		case <-time.After(2 * time.Second):
			t.Fatalf("waiter %d did not join the producer's in-flight resolution", i)
		}
	}

	for i := range waiters {
		waiters[i].cancel()
	}
	for i := range waiters {
		select {
		case resolveErr := <-waiters[i].done:
			if !errors.Is(resolveErr, context.Canceled) {
				t.Fatalf("waiter %d error = %v, want context.Canceled", i, resolveErr)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("canceled waiter %d did not return", i)
		}
	}

	close(allowRead)
	select {
	case resolveErr := <-producerDone:
		if resolveErr != nil {
			t.Fatalf("producer was affected by waiter cancellation: %v", resolveErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not finish after waiters canceled")
	}

	if got := resolver.CachedObjects(); got != 1 {
		t.Fatalf("cached objects after producer success = %d, want 1", got)
	}
	if _, err := resolver.Resolve(ref); err != nil {
		t.Fatalf("cached lookup after all waiters canceled: %v", err)
	}
	readMu.Lock()
	gotReadCalls := readCalls
	readMu.Unlock()
	if gotReadCalls != 1 {
		t.Fatalf("ReaderAt calls = %d, want only the original producer read", gotReadCalls)
	}
	resolver.mu.Lock()
	inflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("in-flight resolutions = %d, want 0", inflight)
	}
}

// cancelAtResolverErrContext becomes canceled on one exact Err check. It is
// used to target the final readObject publication checkpoint deterministically.
type cancelAtResolverErrContext struct {
	context.Context
	cancelAt int
	checks   int
}

func (c *cancelAtResolverErrContext) Err() error {
	c.checks++
	if c.checks >= c.cancelAt {
		return context.Canceled
	}
	return nil
}

func TestObjectResolverReadObjectChecksCancellationBeforePublication(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	newResolver := func(t *testing.T, releases *int) *ObjectResolver {
		t.Helper()
		resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
			ReserveReadBytes: func(int64) (func(), error) {
				return func() { *releases++ }, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return resolver
	}

	var baselineReleases int
	baselineResolver := newResolver(t, &baselineReleases)
	baselineCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: int(^uint(0) >> 1)}
	object, _, err := baselineResolver.readObject(baselineCtx, Reference{ObjectNumber: 7}, 0)
	if err != nil {
		t.Fatalf("baseline readObject: %v", err)
	}
	if object.ObjectNumber != 7 {
		t.Fatalf("baseline object number = %d, want 7", object.ObjectNumber)
	}
	if baselineReleases != 1 {
		t.Fatalf("baseline read lease releases = %d, want 1", baselineReleases)
	}

	var canceledReleases int
	canceledResolver := newResolver(t, &canceledReleases)
	canceledCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: baselineCtx.checks}
	object, _, err = canceledResolver.readObject(canceledCtx, Reference{ObjectNumber: 7}, 0)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("readObject error = %v, want context.Canceled at final publication check", err)
	}
	if !reflect.ValueOf(object).IsZero() {
		t.Fatalf("readObject returned object %#v after final publication cancellation", object)
	}
	if canceledCtx.checks != canceledCtx.cancelAt {
		t.Fatalf("context checks = %d, want exact final check %d", canceledCtx.checks, canceledCtx.cancelAt)
	}
	if canceledReleases != 1 {
		t.Fatalf("canceled read lease releases = %d, want 1", canceledReleases)
	}
	canceledResolver.readBudget.mu.Lock()
	used := canceledResolver.readBudget.used
	canceledResolver.readBudget.mu.Unlock()
	if used != 0 || len(canceledResolver.readSlots) != 0 {
		t.Fatalf("read resources after canceled publication = (%d bytes, %d slots), want (0, 0)", used, len(canceledResolver.readSlots))
	}
}

// TestObjectResolverStreamLengthChecksCancellationBeforePublication measures
// the successful path, then cancels on the additional final resolver check.
func TestObjectResolverStreamLengthChecksCancellationBeforePublication(t *testing.T) {
	data := []byte("8 0 obj 4 endobj")
	newResolver := func(t *testing.T) *ObjectResolver {
		t.Helper()
		resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
			8: {Kind: XRefInUse, Offset: 0, Generation: 0},
		}}, ResolverOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return resolver
	}

	baselineCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: int(^uint(0) >> 1)}
	number, err := newResolver(t).resolveStreamLengthContext(baselineCtx, Reference{ObjectNumber: 8})
	if err != nil {
		t.Fatalf("baseline resolveStreamLengthContext: %v", err)
	}
	if number != 4 {
		t.Fatalf("baseline stream length = %v, want 4", number)
	}

	canceledCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: baselineCtx.checks}
	number, err = newResolver(t).resolveStreamLengthContext(canceledCtx, Reference{ObjectNumber: 8})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("resolveStreamLengthContext error = %v, want context.Canceled at final publication check", err)
	}
	if number != 0 {
		t.Fatalf("resolveStreamLengthContext returned %v after final publication cancellation, want zero", number)
	}
	if canceledCtx.checks != canceledCtx.cancelAt {
		t.Fatalf("context checks = %d, want exact final check %d", canceledCtx.checks, canceledCtx.cancelAt)
	}
}

// TestObjectResolverCacheHitChecksCancellationBeforePublication verifies that
// a cached value is not returned when cancellation arrives after the initial
// admission checks but before the cache-hit result is delivered.
func TestObjectResolverCacheHitChecksCancellationBeforePublication(t *testing.T) {
	data := []byte("7 0 obj null endobj")
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{
			7: {Kind: XRefInUse, Offset: 0, Generation: 0},
		},
	}, ResolverOptions{})
	if err != nil {
		t.Fatalf("NewObjectResolver() error = %v", err)
	}
	ref := Reference{ObjectNumber: 7, Generation: 0}
	cached, err := resolver.Resolve(ref)
	if err != nil {
		t.Fatalf("initial Resolve() error = %v", err)
	}
	if cached.Value != (Null{}) {
		t.Fatalf("initial cached value = %#v, want Null", cached.Value)
	}

	baselineCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: int(^uint(0) >> 1)}
	got, err := resolver.ResolveContext(baselineCtx, ref)
	if err != nil {
		t.Fatalf("baseline cached ResolveContext() error = %v", err)
	}
	if got.Value != (Null{}) {
		t.Fatalf("baseline cached value = %#v, want Null", got.Value)
	}
	if baselineCtx.checks != 3 {
		t.Fatalf("baseline context checks = %d, want 3 (initial admission, serialized admission, cache-hit delivery)", baselineCtx.checks)
	}

	canceledCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: baselineCtx.checks}
	got, err = resolver.ResolveContext(canceledCtx, ref)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cached ResolveContext() error = %v, want context.Canceled at cache publication", err)
	}
	if !reflect.ValueOf(got).IsZero() {
		t.Fatalf("cached ResolveContext() returned object %#v after cancellation", got)
	}
	if canceledCtx.checks != canceledCtx.cancelAt {
		t.Fatalf("context checks = %d, want exact cache publication check %d", canceledCtx.checks, canceledCtx.cancelAt)
	}
	if resolver.CachedObjects() != 1 {
		t.Fatalf("cached object count after canceled lookup = %d, want retained cache entry 1", resolver.CachedObjects())
	}
}

// TestObjectResolverInflightWaiterChecksCancellationBeforePublication verifies
// that a completed shared result is not delivered after the waiter's final
// cancellation check observes cancellation.
func TestObjectResolverInflightWaiterChecksCancellationBeforePublication(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte{0}), 1, XRefTable{}, ResolverOptions{})
	if err != nil {
		t.Fatalf("NewObjectResolver() error = %v", err)
	}
	ref := Reference{ObjectNumber: 7, Generation: 0}
	call := &resolveCall{
		done:   make(chan struct{}),
		object: IndirectObject{ObjectNumber: 7, Generation: 0, Value: Number(42)},
	}
	close(call.done)
	resolver.mu.Lock()
	resolver.inflight[ref] = call
	resolver.mu.Unlock()

	baselineCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: int(^uint(0) >> 1)}
	object, err := resolver.ResolveContext(baselineCtx, ref)
	if err != nil {
		t.Fatalf("baseline shared-result ResolveContext() error = %v", err)
	}
	if object.ObjectNumber != 7 || object.Value != Number(42) {
		t.Fatalf("baseline shared result = %#v, want object 7 value 42", object)
	}
	if baselineCtx.checks != 4 {
		t.Fatalf("baseline context checks = %d, want 4 (initial admission, serialized admission, wakeup, delivery)", baselineCtx.checks)
	}

	canceledCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: baselineCtx.checks}
	object, err = resolver.ResolveContext(canceledCtx, ref)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("shared-result ResolveContext() error = %v, want context.Canceled at delivery", err)
	}
	if !reflect.ValueOf(object).IsZero() {
		t.Fatalf("shared-result ResolveContext() returned object %#v after cancellation", object)
	}
	if canceledCtx.checks != canceledCtx.cancelAt {
		t.Fatalf("context checks = %d, want exact delivery check %d", canceledCtx.checks, canceledCtx.cancelAt)
	}
}

// TestDecodedObjectStreamWaiterChecksCancellationBeforePublication verifies
// that a completed shared decode is not handed to a waiter after its final
// delivery check observes cancellation, and that the acquired lease is freed.
func TestDecodedObjectStreamProducerCancellationOverridesDecodeError(t *testing.T) {
	key := Reference{ObjectNumber: 93}
	stream := Stream{
		Dictionary: Dictionary{"Filter": Name("UnsupportedDecodeFilter")},
		Data:       []byte("encoded"),
	}
	newResolver := func(t *testing.T) *ObjectResolver {
		t.Helper()
		resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
			MaxDecodedObjectStreamBytes:           64,
			MaxConcurrentDecodedObjectStreamBytes: 64,
		})
		if err != nil {
			t.Fatal(err)
		}
		return resolver
	}

	baselineCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: int(^uint(0) >> 1)}
	_, _, _, baselineErr := newResolver(t).acquireDecodedObjectStream(baselineCtx, key, stream)
	if baselineErr == nil || errors.Is(baselineErr, context.Canceled) {
		t.Fatalf("baseline decode error = %v, want structural filter error", baselineErr)
	}
	if baselineCtx.checks < 2 {
		t.Fatalf("baseline context checks = %d, want decode and publication checkpoints", baselineCtx.checks)
	}

	// The final two Err calls are the producer's pre-publication and
	// publication-lock checks. Cancel at the first of those checkpoints,
	// after the unsupported filter has already produced a structural error.
	cancelAt := baselineCtx.checks - 1
	canceledCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: cancelAt}
	resolver := newResolver(t)
	data, call, release, err := resolver.acquireDecodedObjectStream(canceledCtx, key, stream)
	if release != nil {
		release()
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("decoded stream acquisition error = %v, want context.Canceled (checks=%d, cancelAt=%d)", err, canceledCtx.checks, cancelAt)
	}
	if data != nil || call != nil {
		t.Fatalf("canceled producer returned data %p and call %p, want neither", data, call)
	}
	if canceledCtx.checks != cancelAt+1 {
		t.Fatalf("context checks = %d, want cancellation at pre-publication checkpoint %d followed by the lock-protected check", canceledCtx.checks, cancelAt)
	}

	resolver.mu.Lock()
	remainingCall := resolver.decodedObjectStreams[key]
	resolver.mu.Unlock()
	resolver.decodedObjectStreamBudget.mu.Lock()
	used, waiters := resolver.decodedObjectStreamBudget.used, len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	if remainingCall != nil || used != 0 || waiters != 0 {
		t.Fatalf("state after canceled decode = (call %p, budget %d, waiters %d), want (nil, 0, 0)", remainingCall, used, waiters)
	}

	// Also cancel at the second of the final two checks, after the producer
	// has passed its pre-lock check and is checking again under r.mu.
	lockCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: baselineCtx.checks}
	lockResolver := newResolver(t)
	lockData, lockCall, lockRelease, lockErr := lockResolver.acquireDecodedObjectStream(lockCtx, key, stream)
	if lockRelease != nil {
		lockRelease()
	}
	if !errors.Is(lockErr, context.Canceled) {
		t.Fatalf("publication-lock decode error = %v, want context.Canceled (checks=%d, cancelAt=%d)", lockErr, lockCtx.checks, lockCtx.cancelAt)
	}
	if lockData != nil || lockCall != nil {
		t.Fatalf("publication-lock cancellation returned data %p and call %p, want neither", lockData, lockCall)
	}
	if lockCtx.checks != lockCtx.cancelAt {
		t.Fatalf("publication-lock context checks = %d, want exact lock checkpoint %d", lockCtx.checks, lockCtx.cancelAt)
	}
	lockResolver.mu.Lock()
	lockRemainingCall := lockResolver.decodedObjectStreams[key]
	lockResolver.mu.Unlock()
	lockResolver.decodedObjectStreamBudget.mu.Lock()
	lockUsed, lockWaiters := lockResolver.decodedObjectStreamBudget.used, len(lockResolver.decodedObjectStreamBudget.waiters)
	lockResolver.decodedObjectStreamBudget.mu.Unlock()
	if lockRemainingCall != nil || lockUsed != 0 || lockWaiters != 0 {
		t.Fatalf("state after publication-lock cancellation = (call %p, budget %d, waiters %d), want (nil, 0, 0)", lockRemainingCall, lockUsed, lockWaiters)
	}
}

func TestDecodedObjectStreamErrorWaiterChecksCancellationBeforePublication(t *testing.T) {
	newSharedErrorCall := func(t *testing.T) (*ObjectResolver, Reference, *decodedObjectStreamCall) {
		t.Helper()
		resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{})
		if err != nil {
			t.Fatal(err)
		}
		key := Reference{ObjectNumber: 94}
		call := &decodedObjectStreamCall{
			done:     make(chan struct{}),
			released: make(chan struct{}),
			err:      errors.New("shared decode failed"),
			refs:     0,
		}
		close(call.done)
		resolver.mu.Lock()
		resolver.decodedObjectStreams[key] = call
		resolver.mu.Unlock()
		return resolver, key, call
	}
	assertReleased := func(t *testing.T, resolver *ObjectResolver, key Reference, call *decodedObjectStreamCall) {
		t.Helper()
		resolver.mu.Lock()
		remaining := resolver.decodedObjectStreams[key]
		refs := call.refs
		resolver.mu.Unlock()
		if remaining != nil || refs != 0 {
			t.Fatalf("shared error call after waiter release = (map %p, refs %d), want (nil, 0)", remaining, refs)
		}
		select {
		case <-call.released:
		default:
			t.Fatal("shared error call did not close released")
		}
	}

	baselineResolver, baselineKey, baselineCall := newSharedErrorCall(t)
	baselineCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: int(^uint(0) >> 1)}
	_, _, _, err := baselineResolver.acquireDecodedObjectStream(baselineCtx, baselineKey, Stream{})
	if err == nil || err.Error() != baselineCall.err.Error() {
		t.Fatalf("baseline shared decode error = %v, want %v", err, baselineCall.err)
	}
	if baselineCtx.checks != 3 {
		t.Fatalf("baseline context checks = %d, want 3 (admission, wakeup, error delivery)", baselineCtx.checks)
	}
	assertReleased(t, baselineResolver, baselineKey, baselineCall)

	canceledResolver, canceledKey, canceledCall := newSharedErrorCall(t)
	canceledCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: baselineCtx.checks}
	data, gotCall, release, err := canceledResolver.acquireDecodedObjectStream(canceledCtx, canceledKey, Stream{})
	if release != nil {
		release()
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("shared decode error waiter = %v, want context.Canceled at delivery", err)
	}
	if data != nil || gotCall != nil {
		t.Fatalf("canceled error waiter returned data %p and call %p, want neither", data, gotCall)
	}
	if canceledCtx.checks != canceledCtx.cancelAt {
		t.Fatalf("context checks = %d, want exact error-delivery check %d", canceledCtx.checks, canceledCtx.cancelAt)
	}
	assertReleased(t, canceledResolver, canceledKey, canceledCall)
}

func TestDecodedObjectStreamWaiterChecksCancellationBeforePublication(t *testing.T) {
	newSharedCall := func(t *testing.T) (*ObjectResolver, Reference, *decodedObjectStreamCall) {
		t.Helper()
		resolver, err := NewObjectResolver(bytes.NewReader([]byte{0}), 1, XRefTable{}, ResolverOptions{})
		if err != nil {
			t.Fatalf("NewObjectResolver() error = %v", err)
		}
		key := Reference{ObjectNumber: 9}
		call := &decodedObjectStreamCall{
			done:     make(chan struct{}),
			released: make(chan struct{}),
			data:     []byte("decoded payload"),
			// The producer has completed and released its lease; the waiter
			// below acquires the only remaining reference.
			refs: 0,
		}
		close(call.done)
		resolver.mu.Lock()
		resolver.decodedObjectStreams[key] = call
		resolver.mu.Unlock()
		return resolver, key, call
	}
	assertReleased := func(t *testing.T, resolver *ObjectResolver, key Reference, call *decodedObjectStreamCall) {
		t.Helper()
		resolver.mu.Lock()
		remaining := resolver.decodedObjectStreams[key]
		refs, data := call.refs, call.data
		resolver.mu.Unlock()
		if remaining != nil || refs != 0 || data != nil {
			t.Fatalf("shared decoded call after lease release = (map %p, refs %d, data %q), want (nil, 0, nil)", remaining, refs, data)
		}
		select {
		case <-call.released:
		default:
			t.Fatal("final decoded-stream lease did not close released")
		}
	}

	baselineResolver, baselineKey, baselineCall := newSharedCall(t)
	baselineCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: int(^uint(0) >> 1)}
	data, gotCall, release, err := baselineResolver.acquireDecodedObjectStream(baselineCtx, baselineKey, Stream{})
	if err != nil {
		t.Fatalf("baseline shared decode acquisition: %v", err)
	}
	if gotCall != baselineCall || string(data) != "decoded payload" {
		t.Fatalf("baseline shared result = (%p, %q), want (%p, decoded payload)", gotCall, data, baselineCall)
	}
	if baselineCtx.checks != 3 {
		t.Fatalf("baseline context checks = %d, want 3 (admission, wakeup, delivery)", baselineCtx.checks)
	}
	release()
	assertReleased(t, baselineResolver, baselineKey, baselineCall)

	canceledResolver, canceledKey, canceledCall := newSharedCall(t)
	canceledCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: baselineCtx.checks}
	data, gotCall, release, err = canceledResolver.acquireDecodedObjectStream(canceledCtx, canceledKey, Stream{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("shared decode acquisition error = %v, want context.Canceled at delivery", err)
	}
	if data != nil || gotCall != nil {
		t.Fatalf("canceled shared decode returned (%p, %p), want (nil, nil)", data, gotCall)
	}
	release()
	if canceledCtx.checks != canceledCtx.cancelAt {
		t.Fatalf("context checks = %d, want exact delivery check %d", canceledCtx.checks, canceledCtx.cancelAt)
	}
	assertReleased(t, canceledResolver, canceledKey, canceledCall)
}

// TestObjectResolverCompressedXRefValidationPrefersCancellation verifies
// cancellation takes precedence over early compressed-object xref diagnostics.
func TestObjectResolverCompressedContainerLookupErrorPrefersLateCancellation(t *testing.T) {
	compressedRef := Reference{ObjectNumber: 2, Generation: 0}
	entry := XRefEntry{Kind: XRefCompressed, ObjectStream: 9, ObjectStreamIndex: 0}
	newResolver := func(t *testing.T) *ObjectResolver {
		t.Helper()
		resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{
			Entries: map[uint32]XRefEntry{
				2: entry,
				9: {Kind: XRefInUse, Offset: 1, Generation: 0},
			},
		}, ResolverOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return resolver
	}

	baselineCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: int(^uint(0) >> 1)}
	_, _, baselineErr := newResolver(t).readCompressedObject(baselineCtx, compressedRef, entry)
	if baselineErr == nil || errors.Is(baselineErr, context.Canceled) {
		t.Fatalf("baseline compressed-object error = %v, want nested object-stream read error", baselineErr)
	}

	canceledCtx := &cancelAtResolverErrContext{
		Context:  context.Background(),
		cancelAt: baselineCtx.checks,
	}
	object, _, err := newResolver(t).readCompressedObject(canceledCtx, compressedRef, entry)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("readCompressedObject error = %v, want context.Canceled at nested lookup propagation (checks=%d, cancelAt=%d)", err, canceledCtx.checks, canceledCtx.cancelAt)
	}
	if !reflect.ValueOf(object).IsZero() {
		t.Fatalf("readCompressedObject returned %#v after cancellation, want zero object", object)
	}
	if canceledCtx.checks != canceledCtx.cancelAt {
		t.Fatalf("context checks = %d, want exact nested lookup propagation check %d", canceledCtx.checks, canceledCtx.cancelAt)
	}
}

func TestObjectResolverCompressedXRefValidationPrefersCancellation(t *testing.T) {
	compressedRef := Reference{ObjectNumber: 2, Generation: 0}
	tests := []struct {
		name      string
		ref       Reference
		entry     XRefEntry
		container *XRefEntry
	}{
		{
			name:  "self reference",
			ref:   Reference{ObjectNumber: 1, Generation: 0},
			entry: XRefEntry{Kind: XRefCompressed, ObjectStream: 1, ObjectStreamIndex: 0},
		},
		{
			name:  "missing container",
			ref:   compressedRef,
			entry: XRefEntry{Kind: XRefCompressed, ObjectStream: 9, ObjectStreamIndex: 0},
		},
		{
			name:      "container is not in use",
			ref:       compressedRef,
			entry:     XRefEntry{Kind: XRefCompressed, ObjectStream: 1, ObjectStreamIndex: 0},
			container: &XRefEntry{Kind: XRefFree, Generation: 0},
		},
		{
			name:      "container generation is nonzero",
			ref:       compressedRef,
			entry:     XRefEntry{Kind: XRefCompressed, ObjectStream: 1, ObjectStreamIndex: 0},
			container: &XRefEntry{Kind: XRefInUse, Generation: 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newResolver := func() *ObjectResolver {
				xref := XRefTable{Entries: make(map[uint32]XRefEntry)}
				if tt.container != nil {
					xref.Entries[1] = *tt.container
				}
				resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, xref, ResolverOptions{})
				if err != nil {
					t.Fatal(err)
				}
				return resolver
			}
			baselineCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: int(^uint(0) >> 1)}
			_, _, baselineErr := newResolver().readCompressedObject(baselineCtx, tt.ref, tt.entry)
			if baselineErr == nil || errors.Is(baselineErr, context.Canceled) {
				t.Fatalf("baseline error = %v, want structural xref error", baselineErr)
			}
			canceledCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: baselineCtx.checks}
			object, _, err := newResolver().readCompressedObject(canceledCtx, tt.ref, tt.entry)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("readCompressedObject error = %v, want context.Canceled (checks=%d, cancelAt=%d)", err, canceledCtx.checks, canceledCtx.cancelAt)
			}
			if !reflect.ValueOf(object).IsZero() {
				t.Fatalf("readCompressedObject returned %#v after cancellation, want zero object", object)
			}
			if canceledCtx.checks != canceledCtx.cancelAt {
				t.Fatalf("context checks = %d, want exact validation checkpoint %d", canceledCtx.checks, canceledCtx.cancelAt)
			}
		})
	}
}

// TestObjectResolverCompressedContainerTypePrefersCancellation verifies
// cancellation observed after resolving a non-stream container takes
// precedence over the structural type error.
func TestObjectResolverCompressedContainerTypePrefersCancellation(t *testing.T) {
	containerRef := Reference{ObjectNumber: 1, Generation: 0}
	compressedRef := Reference{ObjectNumber: 2, Generation: 0}
	newResolver := func(t *testing.T) *ObjectResolver {
		t.Helper()
		resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{
			Entries: map[uint32]XRefEntry{
				1: {Kind: XRefInUse, Generation: 0},
				2: {Kind: XRefCompressed, Generation: 0, ObjectStream: 1, ObjectStreamIndex: 0},
			},
		}, ResolverOptions{})
		if err != nil {
			t.Fatal(err)
		}
		resolver.mu.Lock()
		resolver.cache[containerRef] = resolver.lru.PushFront(cachedObject{
			ref: containerRef, object: IndirectObject{ObjectNumber: 1, Generation: 0, Value: Number(42)}, size: 1,
		})
		resolver.mu.Unlock()
		return resolver
	}

	entry := XRefEntry{Kind: XRefCompressed, ObjectStream: 1, ObjectStreamIndex: 0}
	baselineCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: int(^uint(0) >> 1)}
	_, _, baselineErr := newResolver(t).readCompressedObject(baselineCtx, compressedRef, entry)
	if baselineErr == nil || errors.Is(baselineErr, context.Canceled) {
		t.Fatalf("baseline container error = %v, want non-stream container error", baselineErr)
	}

	canceledCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: baselineCtx.checks}
	object, _, err := newResolver(t).readCompressedObject(canceledCtx, compressedRef, entry)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("readCompressedObject error = %v, want context.Canceled after container resolution (Err checks=%d, cancelAt=%d, baseline checks=%d)", err, canceledCtx.checks, canceledCtx.cancelAt, baselineCtx.checks)
	}
	if !reflect.ValueOf(object).IsZero() {
		t.Fatalf("readCompressedObject returned %#v after cancellation, want zero object", object)
	}
	if canceledCtx.checks != canceledCtx.cancelAt {
		t.Fatalf("context checks = %d, want exact post-resolution check %d", canceledCtx.checks, canceledCtx.cancelAt)
	}
}

// TestObjectResolverCompressedMetadataValidationPrefersCancellation verifies
// that cancellation observed after object-stream metadata inspection takes
// precedence over a malformed-stream diagnostic.
func TestObjectResolverCompressedMetadataValidationPrefersCancellation(t *testing.T) {
	containerRef := Reference{ObjectNumber: 1, Generation: 0}
	compressedRef := Reference{ObjectNumber: 2, Generation: 0}
	stream := Stream{Dictionary: Dictionary{"Type": Name("NotObjStm")}}
	newResolver := func(t *testing.T) *ObjectResolver {
		t.Helper()
		resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{
			Entries: map[uint32]XRefEntry{
				1: {Kind: XRefInUse, Generation: 0},
				2: {Kind: XRefCompressed, Generation: 0, ObjectStream: 1, ObjectStreamIndex: 0},
			},
		}, ResolverOptions{})
		if err != nil {
			t.Fatal(err)
		}
		resolver.mu.Lock()
		resolver.cache[containerRef] = resolver.lru.PushFront(cachedObject{
			ref: containerRef, object: IndirectObject{ObjectNumber: 1, Generation: 0, Value: stream}, size: 1,
		})
		resolver.mu.Unlock()
		return resolver
	}

	baselineCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: int(^uint(0) >> 1)}
	_, _, baselineErr := newResolver(t).readCompressedObject(baselineCtx, compressedRef, XRefEntry{
		Kind: XRefCompressed, ObjectStream: 1, ObjectStreamIndex: 0,
	})
	if baselineErr == nil || errors.Is(baselineErr, context.Canceled) {
		t.Fatalf("baseline metadata error = %v, want malformed object-stream metadata error", baselineErr)
	}

	canceledCtx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: baselineCtx.checks}
	object, _, err := newResolver(t).readCompressedObject(canceledCtx, compressedRef, XRefEntry{
		Kind: XRefCompressed, ObjectStream: 1, ObjectStreamIndex: 0,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("readCompressedObject error = %v, want context.Canceled after metadata validation (Err checks=%d, cancelAt=%d, baseline checks=%d)", err, canceledCtx.checks, canceledCtx.cancelAt, baselineCtx.checks)
	}
	if !reflect.ValueOf(object).IsZero() {
		t.Fatalf("readCompressedObject returned %#v after cancellation, want zero object", object)
	}
	if canceledCtx.checks != canceledCtx.cancelAt {
		t.Fatalf("context checks = %d, want exact post-validation check %d", canceledCtx.checks, canceledCtx.cancelAt)
	}
}

// TestObjectStreamHeaderBuilderCancellationOverridesValidationFailure verifies
// that a canceled builder does not publish a validation error as a shared
// cached result when cancellation arrives during metadata validation.
func TestObjectStreamHeaderBuilderCancellationOverridesValidationFailure(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{})
	if err != nil {
		t.Fatalf("NewObjectResolver() error = %v", err)
	}
	call := &decodedObjectStreamCall{
		done:     make(chan struct{}),
		released: make(chan struct{}),
		refs:     1,
	}
	stream := Stream{Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(0), "First": Number(0)}}
	ctx := &cancelAtResolverErrContext{Context: context.Background(), cancelAt: 3}

	header, err := resolver.acquireObjectStreamHeader(ctx, call, stream, nil, resolver.objectStreamOptions())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("header error = %v, want context.Canceled instead of metadata validation error", err)
	}
	if header != nil {
		t.Fatalf("canceled header builder returned %#v, want nil", header)
	}
	if ctx.checks != ctx.cancelAt {
		t.Fatalf("context checks = %d, want cancellation check %d", ctx.checks, ctx.cancelAt)
	}

	call.headerMu.Lock()
	cachedHeader, cachedErr := call.header, call.headerErr
	building, reservation := call.headerBuilding, call.headerReservation
	call.headerMu.Unlock()
	if cachedHeader != nil || cachedErr != nil || building != nil || reservation != 0 {
		t.Fatalf("header state after canceled validation = (header %p, error %v, building %v, reservation %d), want all empty", cachedHeader, cachedErr, building, reservation)
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	used, waiters := resolver.objectStreamHeaderBudget.used, len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != 0 || waiters != 0 {
		t.Fatalf("header budget after canceled validation = (%d bytes, %d waiters), want (0, 0)", used, waiters)
	}
}

// TestObjectResolverStreamLengthXRefValidationPrefersCancellation verifies
// cancellation takes precedence over early indirect stream-length xref errors.
func TestObjectResolverStreamLengthXRefValidationPrefersCancellation(t *testing.T) {
	tests := []struct {
		name    string
		entries map[uint32]XRefEntry
	}{
		{
			name:    "missing entry",
			entries: map[uint32]XRefEntry{},
		},
		{
			name: "entry is not in use",
			entries: map[uint32]XRefEntry{
				7: {Kind: XRefFree, Generation: 0},
			},
		},
		{
			name: "generation mismatch",
			entries: map[uint32]XRefEntry{
				7: {Kind: XRefInUse, Generation: 1, Offset: 0},
			},
		},
		{
			name: "offset outside source",
			entries: map[uint32]XRefEntry{
				7: {Kind: XRefInUse, Generation: 0, Offset: 1},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newResolver := func() *ObjectResolver {
				resolver, err := NewObjectResolver(bytes.NewReader([]byte{0}), 1, XRefTable{
					Entries: tt.entries,
				}, ResolverOptions{})
				if err != nil {
					t.Fatalf("NewObjectResolver() error = %v", err)
				}
				return resolver
			}

			ref := Reference{ObjectNumber: 7, Generation: 0}
			baselineCtx := &cancelAtResolverErrContext{
				Context:  context.Background(),
				cancelAt: int(^uint(0) >> 1),
			}
			_, baselineErr := newResolver().resolveStreamLengthContext(baselineCtx, ref)
			if baselineErr == nil || errors.Is(baselineErr, context.Canceled) {
				t.Fatalf("baseline stream-length error = %v, want structural xref error", baselineErr)
			}
			if baselineCtx.checks != 2 {
				t.Fatalf("baseline context checks = %d, want admission and xref-error checks", baselineCtx.checks)
			}

			canceledCtx := &cancelAtResolverErrContext{
				Context:  context.Background(),
				cancelAt: baselineCtx.checks,
			}
			length, err := newResolver().resolveStreamLengthContext(canceledCtx, ref)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("resolveStreamLengthContext() error = %v, want context.Canceled", err)
			}
			if length != 0 {
				t.Fatalf("resolveStreamLengthContext() returned %v after cancellation, want zero", length)
			}
			if canceledCtx.checks != canceledCtx.cancelAt {
				t.Fatalf("context checks = %d, want exact xref-error checkpoint %d", canceledCtx.checks, canceledCtx.cancelAt)
			}
		})
	}
}

// TestObjectResolverStreamLengthParseErrorPrefersCancellation verifies that a
// parser diagnostic is not returned when cancellation is observed immediately
// after the failed parse and read-window release.
func TestObjectResolverStreamLengthParseErrorPrefersCancellation(t *testing.T) {
	data := []byte("8 0 obj [")
	newResolver := func(t *testing.T) *ObjectResolver {
		t.Helper()
		resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{
			Entries: map[uint32]XRefEntry{
				8: {Kind: XRefInUse, Offset: 0, Generation: 0},
			},
		}, ResolverOptions{})
		if err != nil {
			t.Fatalf("NewObjectResolver() error = %v", err)
		}
		return resolver
	}

	ref := Reference{ObjectNumber: 8, Generation: 0}
	baselineCtx := &cancelAtResolverErrContext{
		Context:  context.Background(),
		cancelAt: int(^uint(0) >> 1),
	}
	_, baselineErr := newResolver(t).resolveStreamLengthContext(baselineCtx, ref)
	if baselineErr == nil || errors.Is(baselineErr, context.Canceled) {
		t.Fatalf("baseline stream-length parse error = %v, want parser diagnostic", baselineErr)
	}
	if baselineCtx.checks < 2 {
		t.Fatalf("baseline context checks = %d, want parser and post-parse checks", baselineCtx.checks)
	}

	canceledCtx := &cancelAtResolverErrContext{
		Context:  context.Background(),
		cancelAt: baselineCtx.checks,
	}
	length, err := newResolver(t).resolveStreamLengthContext(canceledCtx, ref)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("resolveStreamLengthContext() error = %v, want context.Canceled after parse failure", err)
	}
	if length != 0 {
		t.Fatalf("resolveStreamLengthContext() returned %v after cancellation, want zero", length)
	}
	if canceledCtx.checks != canceledCtx.cancelAt {
		t.Fatalf("context checks = %d, want exact post-parse checkpoint %d", canceledCtx.checks, canceledCtx.cancelAt)
	}
}

// TestObjectResolverStreamLengthValueValidationPrefersCancellation verifies
// cancellation wins over identity and scalar-value diagnostics after parsing.
func TestObjectResolverStreamLengthValueValidationPrefersCancellation(t *testing.T) {
	tests := []struct {
		name       string
		data       string
		objectNo   uint32
		generation uint16
	}{
		{
			name:       "identity mismatch",
			data:       "9 0 obj 4 endobj",
			objectNo:   8,
			generation: 0,
		},
		{
			name:       "non-number value",
			data:       "8 0 obj true endobj",
			objectNo:   8,
			generation: 0,
		},
		{
			name:       "non-integer number",
			data:       "8 0 obj 4.5 endobj",
			objectNo:   8,
			generation: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := []byte(tt.data)
			newResolver := func() *ObjectResolver {
				resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{
					Entries: map[uint32]XRefEntry{
						tt.objectNo: {Kind: XRefInUse, Offset: 0, Generation: tt.generation},
					},
				}, ResolverOptions{})
				if err != nil {
					t.Fatalf("NewObjectResolver() error = %v", err)
				}
				return resolver
			}

			ref := Reference{ObjectNumber: tt.objectNo, Generation: tt.generation}
			baselineCtx := &cancelAtResolverErrContext{
				Context:  context.Background(),
				cancelAt: int(^uint(0) >> 1),
			}
			_, baselineErr := newResolver().resolveStreamLengthContext(baselineCtx, ref)
			if baselineErr == nil || errors.Is(baselineErr, context.Canceled) {
				t.Fatalf("baseline stream-length validation error = %v, want structural validation error", baselineErr)
			}
			if baselineCtx.checks < 4 {
				t.Fatalf("baseline context checks = %d, want parsing and value-validation checkpoints", baselineCtx.checks)
			}

			canceledCtx := &cancelAtResolverErrContext{
				Context:  context.Background(),
				cancelAt: baselineCtx.checks,
			}
			length, err := newResolver().resolveStreamLengthContext(canceledCtx, ref)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("resolveStreamLengthContext() error = %v, want context.Canceled", err)
			}
			if length != 0 {
				t.Fatalf("resolveStreamLengthContext() returned %v after cancellation, want zero", length)
			}
			if canceledCtx.checks != canceledCtx.cancelAt {
				t.Fatalf("context checks = %d, want exact value-validation checkpoint %d", canceledCtx.checks, canceledCtx.cancelAt)
			}
		})
	}
}

// TestObjectResolverStreamLengthReadErrorsPreferCancellation verifies that
// cancellation observed after releasing a read window wins over zero-byte I/O
// failures and parser diagnostics accompanied by a non-EOF read error.
func TestObjectResolverStreamLengthReadErrorsPreferCancellation(t *testing.T) {
	readFailure := errors.New("injected stream-length read failure")
	tests := []struct {
		name     string
		source   io.ReaderAt
		size     int64
		wantBase error
		opts     ResolverOptions
	}{
		{
			name:     "zero-byte read without error",
			source:   invalidReadCountReaderAt{n: 0},
			size:     1,
			wantBase: io.ErrUnexpectedEOF,
		},
		{
			name:     "zero-byte read with error",
			source:   dataAndErrorReaderAt{err: readFailure},
			size:     1,
			wantBase: readFailure,
		},
		{
			name:   "EOF-limited parser diagnostic",
			source: bytes.NewReader([]byte("8 0 obj [")),
			size:   32,
			opts:   ResolverOptions{InitialReadBytes: 16, MaxObjectBytes: 16},
		},
		{
			name:   "object-size-limited parser diagnostic",
			source: bytes.NewReader([]byte("8 0 obj [ 1 2 3")),
			size:   32,
			opts:   ResolverOptions{InitialReadBytes: 8, MaxObjectBytes: 8},
		},
		{
			name: "partial parse with non-EOF read error",
			source: dataAndErrorReaderAt{
				data: []byte("8 0 obj ["),
				err:  readFailure,
			},
			size: int64(len("8 0 obj [")),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newResolver := func() *ObjectResolver {
				resolver, err := NewObjectResolver(tt.source, tt.size, XRefTable{
					Entries: map[uint32]XRefEntry{
						8: {Kind: XRefInUse, Offset: 0, Generation: 0},
					},
				}, tt.opts)
				if err != nil {
					t.Fatalf("NewObjectResolver() error = %v", err)
				}
				return resolver
			}

			ref := Reference{ObjectNumber: 8, Generation: 0}
			baselineCtx := &cancelAtResolverErrContext{
				Context:  context.Background(),
				cancelAt: int(^uint(0) >> 1),
			}
			_, baselineErr := newResolver().resolveStreamLengthContext(baselineCtx, ref)
			if baselineErr == nil || errors.Is(baselineErr, context.Canceled) {
				t.Fatalf("baseline stream-length error = %v, want I/O or parser diagnostic", baselineErr)
			}
			if tt.wantBase != nil && !errors.Is(baselineErr, tt.wantBase) {
				t.Fatalf("baseline stream-length error = %v, want %v", baselineErr, tt.wantBase)
			}

			canceledCtx := &cancelAtResolverErrContext{
				Context:  context.Background(),
				cancelAt: baselineCtx.checks,
			}
			length, err := newResolver().resolveStreamLengthContext(canceledCtx, ref)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("resolveStreamLengthContext() error = %v, want context.Canceled", err)
			}
			if length != 0 {
				t.Fatalf("resolveStreamLengthContext() returned %v after cancellation, want zero", length)
			}
			if canceledCtx.checks != canceledCtx.cancelAt {
				t.Fatalf("context checks = %d, want exact read-error checkpoint %d", canceledCtx.checks, canceledCtx.cancelAt)
			}
		})
	}
}

// TestObjectResolverReadErrorsPreferCancellation verifies cancellation wins
// over read and parse diagnostics after the source-window lease is released,
// and over object identity validation performed on a parsed object.
func TestObjectResolverReadErrorsPreferCancellation(t *testing.T) {
	readFailure := errors.New("injected object read failure")
	tests := []struct {
		name     string
		source   io.ReaderAt
		size     int64
		opts     ResolverOptions
		wantBase error
	}{
		{
			name:     "zero-byte read without error",
			source:   invalidReadCountReaderAt{n: 0},
			size:     1,
			wantBase: io.ErrUnexpectedEOF,
		},
		{
			name:     "zero-byte read with error",
			source:   dataAndErrorReaderAt{err: readFailure},
			size:     1,
			wantBase: readFailure,
		},
		{
			name:   "EOF-limited parser diagnostic",
			source: bytes.NewReader([]byte("8 0 obj [")),
			size:   int64(len("8 0 obj [")),
		},
		{
			name:   "object-size-limited parser diagnostic",
			source: bytes.NewReader([]byte("8 0 obj [ 1 2 3")),
			size:   int64(len("8 0 obj [ 1 2 3")),
			opts:   ResolverOptions{InitialReadBytes: 8, MaxObjectBytes: 8},
		},
		{
			name: "partial parse with non-EOF read error",
			source: dataAndErrorReaderAt{
				data: []byte("8 0 obj ["),
				err:  readFailure,
			},
			size: int64(len("8 0 obj [")),
		},
		{
			name:   "identity mismatch",
			source: bytes.NewReader([]byte("9 0 obj 4 endobj")),
			size:   int64(len("9 0 obj 4 endobj")),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newResolver := func() *ObjectResolver {
				resolver, err := NewObjectResolver(tt.source, tt.size, XRefTable{}, tt.opts)
				if err != nil {
					t.Fatalf("NewObjectResolver() error = %v", err)
				}
				return resolver
			}
			ref := Reference{ObjectNumber: 8, Generation: 0}

			baselineCtx := &cancelAtResolverErrContext{
				Context:  context.Background(),
				cancelAt: int(^uint(0) >> 1),
			}
			_, _, baselineErr := newResolver().readObject(baselineCtx, ref, 0)
			if baselineErr == nil || errors.Is(baselineErr, context.Canceled) {
				t.Fatalf("baseline readObject() error = %v, want structural read/parse diagnostic", baselineErr)
			}
			if tt.wantBase != nil && !errors.Is(baselineErr, tt.wantBase) {
				t.Fatalf("baseline readObject() error = %v, want %v", baselineErr, tt.wantBase)
			}
			if baselineCtx.checks == 0 {
				t.Fatal("baseline readObject() performed no context checks")
			}

			canceledCtx := &cancelAtResolverErrContext{
				Context:  context.Background(),
				cancelAt: baselineCtx.checks,
			}
			object, _, err := newResolver().readObject(canceledCtx, ref, 0)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("readObject() error = %v, want context.Canceled", err)
			}
			if !reflect.DeepEqual(object, IndirectObject{}) {
				t.Fatalf("readObject() returned object %#v after cancellation, want zero value", object)
			}
			if canceledCtx.checks != canceledCtx.cancelAt {
				t.Fatalf("context checks = %d, want exact diagnostic checkpoint %d", canceledCtx.checks, canceledCtx.cancelAt)
			}
		})
	}
}

// TestObjectResolverReadReservationErrorPrefersCancellation verifies that
// cancellation inside the external reservation callback wins over its error
// and that a lease returned together with that error is still released.
func TestObjectResolverReadReservationErrorPrefersCancellation(t *testing.T) {
	reservationErr := errors.New("injected external read reservation failure")
	reserveCalls, releaseCalls := 0, 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("data")), 4, XRefTable{}, ResolverOptions{
		InitialReadBytes:       4,
		MaxObjectBytes:         4,
		MaxConcurrentReadBytes: 4,
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			reserveCalls++
			return func() { releaseCalls++ }, reservationErr
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	resolver.opts.ReserveReadBytes = func(int64) (func(), error) {
		reserveCalls++
		cancel()
		return func() { releaseCalls++ }, reservationErr
	}

	data, n, readErr, release := resolver.readAtWindowContext(ctx, 4, 0, true)
	if !errors.Is(readErr, context.Canceled) {
		t.Fatalf("readAtWindowContext() error = %v, want context.Canceled", readErr)
	}
	if data != nil || n != 0 {
		t.Fatalf("read result = (%d, %v), want (0, nil)", n, data)
	}
	if release == nil {
		t.Fatal("read returned nil release callback")
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("local reservations after canceled callback = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
	if reserveCalls != 1 || releaseCalls != 1 {
		t.Fatalf("external reservations/releases = %d/%d, want 1/1", reserveCalls, releaseCalls)
	}
	// The returned no-op release must remain safe after callback cleanup.
	release()
	if releaseCalls != 1 {
		t.Fatalf("external release calls after returned release = %d, want 1", releaseCalls)
	}
}

// TestObjectResolverReadCancellationPrecedesInvalidReaderAtCount verifies that
// cancellation during ReaderAt wins over its invalid byte-count diagnostic.
func TestObjectResolverReadCancellationPrecedesInvalidReaderAtCount(t *testing.T) {
	reserveCalls, releaseCalls := 0, 0
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resolver, err := NewObjectResolver(cancelingInvalidReadCountReaderAt{cancel: cancel, n: -1}, 4, XRefTable{}, ResolverOptions{
		InitialReadBytes:       4,
		MaxObjectBytes:         4,
		MaxConcurrentReadBytes: 4,
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			reserveCalls++
			return func() { releaseCalls++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	data, n, readErr, release := resolver.readAtWindowContext(ctx, 4, 0, true)
	if !errors.Is(readErr, context.Canceled) {
		t.Fatalf("readAtWindowContext() error = %v, want context.Canceled", readErr)
	}
	if data != nil || n != -1 {
		t.Fatalf("read result = (%d, %v), want (-1, nil)", n, data)
	}
	if release == nil {
		t.Fatal("canceled read returned nil release callback")
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 4 || len(resolver.readSlots) != 1 {
		t.Fatalf("reservations before release = (%d bytes, %d slots), want (4, 1)", used, len(resolver.readSlots))
	}
	if reserveCalls != 1 || releaseCalls != 0 {
		t.Fatalf("external reservations before release = %d/%d, want 1/0", reserveCalls, releaseCalls)
	}
	release()
	resolver.readBudget.mu.Lock()
	used = resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("reservations after release = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
	if releaseCalls != 1 {
		t.Fatalf("external release calls = %d, want 1", releaseCalls)
	}
}

// TestObjectResolverReadAtWindowCanceledContextDoesNotLeakAcquiredSlot
// exercises the select race where both a free read slot and ctx.Done are
// ready. Regardless of which case select chooses, cancellation must win and
// any transiently acquired slot must be returned.
func TestObjectResolverReadAtWindowCanceledContextDoesNotLeakAcquiredSlot(t *testing.T) {
	var readCalls int
	resolver, err := NewObjectResolver(callbackReaderAt(func([]byte, int64) (int, error) {
		readCalls++
		return 4, nil
	}), 4, XRefTable{}, ResolverOptions{
		InitialReadBytes:       4,
		MaxObjectBytes:         4,
		MaxConcurrentReadBytes: 4,
		MaxConcurrentReads:     1,
	})
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 256; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		data, n, readErr, release := resolver.readAtWindowContext(ctx, 4, 0, true)
		release()
		if !errors.Is(readErr, context.Canceled) {
			t.Fatalf("iteration %d: read error = %v, want context.Canceled", i, readErr)
		}
		if data != nil || n != 0 {
			t.Fatalf("iteration %d: read result = (%v, %d), want (nil, 0)", i, data, n)
		}
		resolver.readBudget.mu.Lock()
		used := resolver.readBudget.used
		queued := len(resolver.readBudget.waiters)
		resolver.readBudget.mu.Unlock()
		if used != 0 || queued != 0 || len(resolver.readSlots) != 0 {
			t.Fatalf("iteration %d: resources = (%d bytes, %d waiters, %d slots), want (0, 0, 0)", i, used, queued, len(resolver.readSlots))
		}
	}
	if readCalls != 0 {
		t.Fatalf("ReaderAt calls = %d, want 0 for canceled contexts", readCalls)
	}
}

func TestObjectResolverReadAtWindowCancellationAfterAllocationSkipsReaderAt(t *testing.T) {
	data := []byte("data")
	ctx := &cancelAfterErrContext{
		Context:  context.Background(),
		cancelAt: 4, // Budget admission (2), pre-allocation check (1), then post-allocation.
		done:     make(chan struct{}),
	}
	var readCalls int
	reader := callbackReaderAt(func([]byte, int64) (int, error) {
		readCalls++
		return len(data), nil
	})
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{}, ResolverOptions{
		InitialReadBytes:       int64(len(data)),
		MaxObjectBytes:         int64(len(data)),
		MaxConcurrentReadBytes: int64(len(data)),
		MaxConcurrentReads:     1,
	})
	if err != nil {
		t.Fatal(err)
	}

	got, n, readErr, release := resolver.readAtWindowContext(ctx, int64(len(data)), 0, true)
	if !errors.Is(readErr, context.Canceled) {
		t.Fatalf("read error = %v, want context.Canceled", readErr)
	}
	if got != nil || n != 0 {
		t.Fatalf("read result = (%v, %d), want (nil, 0)", got, n)
	}
	release()
	if readCalls != 0 {
		t.Fatalf("ReaderAt calls = %d, want 0 after cancellation during allocation", readCalls)
	}

	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	queued := len(resolver.readBudget.waiters)
	queueNil := resolver.readBudget.waiters == nil
	resolver.readBudget.mu.Unlock()
	if used != 0 || queued != 0 || !queueNil || len(resolver.readSlots) != 0 {
		t.Fatalf("resources after cancellation = (%d bytes, %d waiters, queue nil %t, %d slots), want (0, 0, true, 0)", used, queued, queueNil, len(resolver.readSlots))
	}
}

func TestObjectResolverReadAtWindowPrechecksCancellationBeforeSlotSelect(t *testing.T) {
	budget := newSourceReadBudget(8)
	resolver := &ObjectResolver{
		readSlots:  make(chan struct{}, 1),
		readBudget: budget,
	}
	done := make(chan struct{})
	close(done)
	ctx := &canceledContextWithoutDoneObservation{
		Context: context.Background(),
		done:    done,
	}

	data, n, err, release := resolver.readAtWindowContext(ctx, 4, 0, true)
	release()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("readAtWindowContext error = %v, want context.Canceled", err)
	}
	if data != nil || n != 0 {
		t.Fatalf("readAtWindowContext result = (%v, %d), want (nil, 0)", data, n)
	}
	if ctx.doneCalls != 0 {
		t.Fatalf("context Done called %d times, want 0 before slot selection", ctx.doneCalls)
	}
	if slots := len(resolver.readSlots); slots != 0 {
		t.Fatalf("retained read slots = %d, want 0", slots)
	}
	budget.mu.Lock()
	used, waiters := budget.used, len(budget.waiters)
	budget.mu.Unlock()
	if used != 0 || waiters != 0 {
		t.Fatalf("read budget after precheck cancellation = (%d bytes, %d waiters), want (0, 0)", used, waiters)
	}
}

func TestObjectResolverReadAtWindowCancellationWhileWaitingForSlotDoesNotReserveBudget(t *testing.T) {
	budget := newSourceReadBudget(8)
	slots := make(chan struct{}, 1)
	slots <- struct{}{} // Hold the only slot so admission must wait for cancellation.
	resolver := &ObjectResolver{readSlots: slots, readBudget: budget}
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &observedDoneContext{Context: base, observed: make(chan struct{})}
	type result struct {
		data []byte
		n    int
		err  error
	}
	done := make(chan result, 1)
	go func() {
		data, n, err, release := resolver.readAtWindowContext(ctx, 4, 0, true)
		release()
		done <- result{data: data, n: n, err: err}
	}()

	select {
	case <-ctx.observed:
	case <-time.After(time.Second):
		t.Fatal("read-window admission did not begin waiting on the occupied slot")
	}
	cancel()
	select {
	case got := <-done:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("read-window error = %v, want context.Canceled", got.err)
		}
		if got.data != nil || got.n != 0 {
			t.Fatalf("read-window result = (%v, %d), want (nil, 0)", got.data, got.n)
		}
	case <-time.After(time.Second):
		t.Fatal("read-window admission did not return after cancellation")
	}

	budget.mu.Lock()
	used, waiters := budget.used, len(budget.waiters)
	budget.mu.Unlock()
	if used != 0 || waiters != 0 {
		t.Fatalf("read budget after slot-wait cancellation = (%d bytes, %d waiters), want (0, 0)", used, waiters)
	}
	if slots := len(resolver.readSlots); slots != 1 {
		t.Fatalf("occupied slot count after cancellation = %d, want original 1", slots)
	}
	<-resolver.readSlots
}

// TestObjectResolverReadAtWindowCancellationAfterSlotBeforeBudgetAdmission
// verifies that cancellation during budget admission returns a slot already
// acquired by read-window admission without retaining bytes or waiters.
func TestObjectResolverReadAtWindowCancellationAfterSlotBeforeBudgetAdmission(t *testing.T) {
	budget := newSourceReadBudget(8)
	slots := make(chan struct{}, 1)
	resolver := &ObjectResolver{readSlots: slots, readBudget: budget}
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &gatedErrContext{
		Context: base,
		blockAt: 2, // Initial read-window check is first; budget admission is second.
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	result := make(chan struct {
		data []byte
		n    int
		err  error
	}, 1)
	go func() {
		got, count, err, lease := resolver.readAtWindowContext(ctx, 4, 0, true)
		lease()
		result <- struct {
			data []byte
			n    int
			err  error
		}{got, count, err}
	}()

	select {
	case <-ctx.entered:
	case <-time.After(time.Second):
		t.Fatal("read-window admission did not reach byte-budget admission after acquiring its slot")
	}
	if slots := len(resolver.readSlots); slots != 1 {
		t.Fatalf("acquired slots while budget admission is gated = %d, want 1", slots)
	}
	cancel()
	close(ctx.release)

	select {
	case got := <-result:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("read-window error = %v, want context.Canceled", got.err)
		}
		if got.data != nil || got.n != 0 {
			t.Fatalf("read-window result = (%v, %d), want (nil, 0)", got.data, got.n)
		}
	case <-time.After(time.Second):
		t.Fatal("read-window admission did not return after cancellation")
	}

	budget.mu.Lock()
	used, waiters := budget.used, len(budget.waiters)
	budget.mu.Unlock()
	if used != 0 || waiters != 0 {
		t.Fatalf("read budget after post-slot cancellation = (%d bytes, %d waiters), want (0, 0)", used, waiters)
	}
	if slots := len(resolver.readSlots); slots != 0 {
		t.Fatalf("retained read slots after budget-admission cancellation = %d, want 0", slots)
	}
}

// TestObjectResolverReadAtWindowNonblockingBudgetRejectionReleasesSlot
// verifies that a nested/non-waiting read returns its transient concurrency
// slot when the aggregate byte budget cannot admit the request.
func TestObjectResolverReadAtWindowNonblockingBudgetRejectionReleasesSlot(t *testing.T) {
	budget := newSourceReadBudget(4)
	if err := budget.acquire(context.Background(), 4); err != nil {
		t.Fatal(err)
	}
	resolver := &ObjectResolver{
		source: callbackReaderAt(func([]byte, int64) (int, error) {
			t.Fatal("ReaderAt called after nonblocking budget rejection")
			return 0, nil
		}),
		readSlots:  make(chan struct{}, 1),
		readBudget: budget,
	}
	data, n, readErr, release := resolver.readAtWindowContext(context.Background(), 1, 0, false)
	release()
	if readErr == nil || !strings.Contains(readErr.Error(), "cannot fit remaining aggregate byte budget") {
		t.Fatalf("read-window error = %v, want nonblocking aggregate-budget rejection", readErr)
	}
	if data != nil || n != 0 {
		t.Fatalf("read-window result = (%v, %d), want (nil, 0)", data, n)
	}
	if slots := len(resolver.readSlots); slots != 0 {
		t.Fatalf("retained read slots after nonblocking budget rejection = %d, want 0", slots)
	}
	budget.mu.Lock()
	used, waiters := budget.used, len(budget.waiters)
	budget.mu.Unlock()
	if used != 4 || waiters != 0 {
		t.Fatalf("read budget after nonblocking rejection = (%d bytes, %d waiters), want (4, 0)", used, waiters)
	}
	budget.release(4)
	budget.mu.Lock()
	used = budget.used
	budget.mu.Unlock()
	if used != 0 {
		t.Fatalf("read budget after releasing original reservation = %d, want 0", used)
	}
}

type countedErrContext struct {
	context.Context
	mu      sync.Mutex
	count   int
	calls   chan int
	blockAt int
	entered chan struct{}
	release chan struct{}
}

func (c *countedErrContext) Err() error {
	c.mu.Lock()
	c.count++
	call := c.count
	c.mu.Unlock()
	select {
	case c.calls <- call:
	default:
	}
	if call == c.blockAt {
		close(c.entered)
		<-c.release
	}
	return c.Context.Err()
}

// TestObjectResolverReadAtWindowNonblockingCancellationAfterBudgetLock
// verifies that tryAcquire observes cancellation under the budget mutex and
// that the already-acquired read slot is returned.
func TestObjectResolverReadAtWindowNonblockingCancellationAfterBudgetLock(t *testing.T) {
	budget := newSourceReadBudget(4)
	budget.mu.Lock()
	resolver := &ObjectResolver{
		source: callbackReaderAt(func([]byte, int64) (int, error) {
			t.Fatal("ReaderAt called after nonblocking admission was canceled")
			return 0, nil
		}),
		readSlots:  make(chan struct{}, 1),
		readBudget: budget,
	}
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &countedErrContext{
		Context: base,
		calls:   make(chan int, 8),
		blockAt: 3, // read-window check, tryAcquire pre-lock, tryAcquire under-lock.
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	result := make(chan error, 1)
	go func() {
		_, _, err, release := resolver.readAtWindowContext(ctx, 1, 0, false)
		release()
		result <- err
	}()

	// Wait until tryAcquire has completed its pre-lock context check. The
	// budget mutex remains held, so the read slot must already be acquired
	// while the goroutine is blocked before the under-lock cancellation check.
	seenPreLockCheck := false
	deadline := time.After(time.Second)
	for !seenPreLockCheck {
		select {
		case call := <-ctx.calls:
			if call == 2 {
				seenPreLockCheck = true
			}
		case <-deadline:
			budget.mu.Unlock()
			cancel()
			close(ctx.release)
			t.Fatal("nonblocking admission did not reach tryAcquire pre-lock check")
		}
	}
	if slots := len(resolver.readSlots); slots != 1 {
		budget.mu.Unlock()
		cancel()
		close(ctx.release)
		t.Fatalf("read slots while budget mutex is held = %d, want 1", slots)
	}
	budget.mu.Unlock()

	select {
	case <-ctx.entered:
	case <-time.After(time.Second):
		cancel()
		close(ctx.release)
		t.Fatal("tryAcquire did not reach its under-lock cancellation check")
	}
	cancel()
	close(ctx.release)
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("nonblocking read error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("nonblocking read did not return after cancellation")
	}
	budget.mu.Lock()
	used, waiters := budget.used, len(budget.waiters)
	budget.mu.Unlock()
	if used != 0 || waiters != 0 {
		t.Fatalf("budget after under-lock cancellation = (%d bytes, %d waiters), want (0, 0)", used, waiters)
	}
	if slots := len(resolver.readSlots); slots != 0 {
		t.Fatalf("retained read slots after under-lock cancellation = %d, want 0", slots)
	}
}

// TestObjectResolverReadAtWindowNonblockingAdmissionPreservesQueuedWaiter
// verifies that a nested read cannot bypass an older request that is waiting
// for aggregate byte-budget capacity, even when the nested request would fit.
func TestObjectResolverReadAtWindowNonblockingAdmissionPreservesQueuedWaiter(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 4); err != nil {
		t.Fatal(err)
	}
	reserved := true
	defer func() {
		if reserved {
			budget.release(4)
		}
	}()

	waiterCtx, cancelWaiter := context.WithCancel(context.Background())
	defer cancelWaiter()
	waiterResult := make(chan error, 1)
	go func() {
		waiterResult <- budget.acquire(waiterCtx, 5)
	}()

	deadline := time.After(time.Second)
	for {
		budget.mu.Lock()
		used, queued := budget.used, len(budget.waiters)
		budget.mu.Unlock()
		if used == 4 && queued == 1 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("large request did not queue: budget = (%d bytes, %d waiters), want (4, 1)", used, queued)
		default:
			time.Sleep(time.Millisecond)
		}
	}

	resolver := &ObjectResolver{
		source: callbackReaderAt(func([]byte, int64) (int, error) {
			t.Fatal("ReaderAt called after nested admission was rejected")
			return 0, nil
		}),
		readSlots:  make(chan struct{}, 1),
		readBudget: budget,
	}
	data, n, readErr, release := resolver.readAtWindowContext(context.Background(), 1, 0, false)
	release()
	if readErr == nil {
		t.Fatal("nested read unexpectedly bypassed the queued byte-budget waiter")
	}
	if data != nil || n != 0 {
		t.Fatalf("nested read result = (%v, %d), want (nil, 0)", data, n)
	}
	if slots := len(resolver.readSlots); slots != 0 {
		t.Fatalf("retained read slots after queued-waiter rejection = %d, want 0", slots)
	}

	budget.mu.Lock()
	used, queued := budget.used, len(budget.waiters)
	budget.mu.Unlock()
	if used != 4 || queued != 1 {
		t.Fatalf("budget after nested rejection = (%d bytes, %d waiters), want (4, 1)", used, queued)
	}

	budget.release(4)
	reserved = false
	select {
	case err := <-waiterResult:
		if err != nil {
			t.Fatalf("queued large request failed after capacity was released: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("queued large request was not granted after capacity was released")
	}
	budget.release(5)

	budget.mu.Lock()
	used, queued = budget.used, len(budget.waiters)
	budget.mu.Unlock()
	if used != 0 || queued != 0 {
		t.Fatalf("final budget = (%d bytes, %d waiters), want (0, 0)", used, queued)
	}
}

// TestObjectResolverReadLeaseReleaseCallbackCanReenterRead verifies that local
// read capacity is returned before the parent release callback runs. The
// callback performs another read with a one-slot, one-window resolver; this
// would deadlock if the outer lease still held either local reservation.
func TestObjectResolverReadLeaseReleaseCallbackCanReenterRead(t *testing.T) {
	data := []byte("data")
	var resolver *ObjectResolver
	reserveCalls, releaseCalls, readCalls := 0, 0, 0
	resolver, err := NewObjectResolver(callbackReaderAt(func(p []byte, _ int64) (int, error) {
		readCalls++
		return copy(p, data), nil
	}), int64(len(data)), XRefTable{}, ResolverOptions{
		InitialReadBytes:       int64(len(data)),
		MaxObjectBytes:         int64(len(data)),
		MaxConcurrentReadBytes: int64(len(data)),
		MaxConcurrentReads:     1,
		ReserveReadBytes: func(int64) (func(), error) {
			reserveCalls++
			return func() {
				releaseCalls++
				if releaseCalls != 1 {
					return
				}
				_, n, nestedErr, nestedRelease := resolver.readAtWindowContext(context.Background(), int64(len(data)), 0, true)
				if nestedErr != nil {
					t.Errorf("nested read error = %v", nestedErr)
					return
				}
				if n != len(data) {
					t.Errorf("nested read count = %d, want %d", n, len(data))
				}
				nestedRelease()
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, n, readErr, release := resolver.readAtWindowContext(context.Background(), int64(len(data)), 0, true)
	if readErr != nil {
		t.Fatalf("outer read error = %v", readErr)
	}
	if n != len(data) {
		t.Fatalf("outer read count = %d, want %d", n, len(data))
	}
	release()

	if reserveCalls != 2 || releaseCalls != 2 || readCalls != 2 {
		t.Fatalf("callback counts = reserve %d, release %d, ReaderAt %d; want 2/2/2", reserveCalls, releaseCalls, readCalls)
	}
	resolver.readBudget.mu.Lock()
	used, waiters := resolver.readBudget.used, len(resolver.readBudget.waiters)
	queueNil := resolver.readBudget.waiters == nil
	resolver.readBudget.mu.Unlock()
	if used != 0 || waiters != 0 || !queueNil || len(resolver.readSlots) != 0 {
		t.Fatalf("resources after reentrant release = (%d bytes, %d waiters, queue nil %t, %d slots), want (0, 0, true, 0)", used, waiters, queueNil, len(resolver.readSlots))
	}
}

// TestObjectResolverReadLeaseReleaseCancellationPreventsPublication verifies
// that cancellation triggered by the external lease release callback is
// observed after each window attempt has released its lease and before its
// parsed result is returned.
func TestObjectResolverReadLeaseReleaseCancellationPreventsPublication(t *testing.T) {
	t.Run("indirect object", func(t *testing.T) {
		data := []byte("7 0 obj null endobj")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		releases := 0
		resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{}, ResolverOptions{
			ReserveReadBytes: func(int64) (func(), error) {
				return func() {
					releases++
					cancel()
				}, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}

		object, _, err := resolver.readObject(ctx, Reference{ObjectNumber: 7}, 0)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("readObject error = %v, want context.Canceled after lease release", err)
		}
		if !reflect.ValueOf(object).IsZero() {
			t.Fatalf("readObject returned object %#v after release-triggered cancellation", object)
		}
		if releases != 1 {
			t.Fatalf("read lease releases = %d, want 1", releases)
		}
		resolver.readBudget.mu.Lock()
		used, waiters := resolver.readBudget.used, len(resolver.readBudget.waiters)
		resolver.readBudget.mu.Unlock()
		if used != 0 || waiters != 0 || len(resolver.readSlots) != 0 {
			t.Fatalf("read resources after cancellation = (%d bytes, %d waiters, %d slots), want (0, 0, 0)", used, waiters, len(resolver.readSlots))
		}
	})

	t.Run("indirect stream length", func(t *testing.T) {
		data := []byte("8 0 obj 4 endobj")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		releases := 0
		resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
			8: {Kind: XRefInUse, Offset: 0, Generation: 0},
		}}, ResolverOptions{
			ReserveReadBytes: func(int64) (func(), error) {
				return func() {
					releases++
					cancel()
				}, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}

		number, err := resolver.resolveStreamLengthContext(ctx, Reference{ObjectNumber: 8})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("resolveStreamLengthContext error = %v, want context.Canceled after lease release", err)
		}
		if number != 0 {
			t.Fatalf("resolveStreamLengthContext returned %v after release-triggered cancellation, want zero", number)
		}
		if releases != 1 {
			t.Fatalf("read lease releases = %d, want 1", releases)
		}
		resolver.readBudget.mu.Lock()
		used, waiters := resolver.readBudget.used, len(resolver.readBudget.waiters)
		resolver.readBudget.mu.Unlock()
		if used != 0 || waiters != 0 || len(resolver.readSlots) != 0 {
			t.Fatalf("read resources after cancellation = (%d bytes, %d waiters, %d slots), want (0, 0, 0)", used, waiters, len(resolver.readSlots))
		}
	})
}

// TestObjectResolverReadAtWindowContextPanicAfterReaderAtReleasesLease verifies
// that a panic from the post-I/O cancellation check cannot strand read
// reservations before ownership of the lease is returned to the caller.
func TestObjectResolverReadAtWindowContextPanicAfterReaderAtReleasesLease(t *testing.T) {
	data := []byte("data")
	newResolver := func(t *testing.T, releases *int) *ObjectResolver {
		t.Helper()
		resolver, err := NewObjectResolver(callbackReaderAt(func(p []byte, _ int64) (int, error) {
			return copy(p, data), nil
		}), int64(len(data)), XRefTable{}, ResolverOptions{
			InitialReadBytes:       int64(len(data)),
			MaxObjectBytes:         int64(len(data)),
			MaxConcurrentReadBytes: int64(len(data)),
			MaxConcurrentReads:     1,
			ReserveReadBytes: func(int64) (func(), error) {
				return func() { *releases++ }, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return resolver
	}

	var baselineReleases int
	baselineResolver := newResolver(t, &baselineReleases)
	baselineCtx := &panicAtErrResolverContext{Context: context.Background(), panicAt: int(^uint(0) >> 1)}
	_, n, readErr, release := baselineResolver.readAtWindowContext(baselineCtx, int64(len(data)), 0, true)
	if readErr != nil || n != len(data) {
		t.Fatalf("baseline read result = (%d, %v), want (%d, nil)", n, readErr, len(data))
	}
	release()
	if baselineReleases != 1 {
		t.Fatalf("baseline external lease releases = %d, want 1", baselineReleases)
	}

	var panicReleases int
	panicResolver := newResolver(t, &panicReleases)
	panicCtx := &panicAtErrResolverContext{Context: context.Background(), panicAt: baselineCtx.checks}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _, _, _ = panicResolver.readAtWindowContext(panicCtx, int64(len(data)), 0, true)
	}()
	if recovered != "object-stream header parser panic" {
		t.Fatalf("post-ReaderAt context panic = %v, want injected panic", recovered)
	}
	if panicCtx.checks != panicCtx.panicAt {
		t.Fatalf("context Err checks = %d, want panic at check %d", panicCtx.checks, panicCtx.panicAt)
	}
	if panicReleases != 1 {
		t.Fatalf("external lease releases after panic = %d, want 1", panicReleases)
	}
	panicResolver.readBudget.mu.Lock()
	used, waiters := panicResolver.readBudget.used, len(panicResolver.readBudget.waiters)
	panicResolver.readBudget.mu.Unlock()
	if used != 0 || waiters != 0 || len(panicResolver.readSlots) != 0 {
		t.Fatalf("read resources after context panic = (%d bytes, %d waiters, %d slots), want (0, 0, 0)", used, waiters, len(panicResolver.readSlots))
	}
}

// TestSourceReadBudgetAcquireContextPanicDoesNotLeakMutex verifies that a
// panic from Context.Err during the locked admission check cannot strand the
// aggregate read-budget mutex.
func TestSourceReadBudgetAcquireContextPanicDoesNotLeakMutex(t *testing.T) {
	budget := newSourceReadBudget(8)
	ctx := &panicAtErrResolverContext{Context: context.Background(), panicAt: 2}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_ = budget.acquire(ctx, 4)
	}()
	if recovered != "object-stream header parser panic" {
		t.Fatalf("acquire panic = %v, want injected context panic", recovered)
	}
	if ctx.checks != ctx.panicAt {
		t.Fatalf("context Err checks = %d, want panic at check %d", ctx.checks, ctx.panicAt)
	}

	// A successful follow-up admission proves the mutex was unlocked.
	if err := budget.acquire(context.Background(), 4); err != nil {
		t.Fatalf("follow-up acquire after panic = %v, want nil", err)
	}
	budget.release(4)
	budget.mu.Lock()
	used, waiters := budget.used, len(budget.waiters)
	budget.mu.Unlock()
	if used != 0 || waiters != 0 {
		t.Fatalf("budget after panic recovery = (%d bytes, %d waiters), want (0, 0)", used, waiters)
	}
}

type panicDoneResolverContext struct {
	context.Context
	doneRequested chan struct{}
	allowPanic    chan struct{}
}

func (c *panicDoneResolverContext) Done() <-chan struct{} {
	close(c.doneRequested)
	<-c.allowPanic
	panic("object-stream header parser panic")
}

// TestSourceReadBudgetAcquireDonePanicDoesNotQueueWaiter verifies that a
// panic from Context.Done removes a queued waiter and does not leak a grant.
func TestSourceReadBudgetAcquireDonePanicDoesNotQueueWaiter(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}
	ctx := &panicDoneResolverContext{
		Context:       context.Background(),
		doneRequested: make(chan struct{}),
		allowPanic:    make(chan struct{}),
	}
	result := make(chan any, 1)
	go func() {
		defer func() { result <- recover() }()
		_ = budget.acquire(ctx, 4)
	}()
	waitForSourceReadBudgetWaiters(t, budget, 1)
	select {
	case <-ctx.doneRequested:
	case <-time.After(time.Second):
		t.Fatal("acquire did not enter Context.Done")
	}
	close(ctx.allowPanic)
	select {
	case recovered := <-result:
		if recovered != "object-stream header parser panic" {
			t.Fatalf("acquire panic = %v, want injected Done panic", recovered)
		}
	case <-time.After(time.Second):
		t.Fatal("Done panic did not return")
	}
	budget.mu.Lock()
	used, waiters := budget.used, len(budget.waiters)
	budget.mu.Unlock()
	if used != 8 || waiters != 0 {
		t.Fatalf("budget after Done panic = (%d bytes, %d waiters), want (8, 0)", used, waiters)
	}
	budget.release(8)
	if err := budget.acquire(context.Background(), 4); err != nil {
		t.Fatalf("follow-up acquire after Done panic = %v, want nil", err)
	}
	budget.release(4)
}

// TestSourceReadBudgetAcquireGrantedContextPanicReleasesReservation verifies
// that a panic from Context.Err after a queued waiter is granted returns the
// reservation before propagating the panic.
func TestSourceReadBudgetAcquireGrantedContextPanicReleasesReservation(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}

	ctx := &panicAtErrResolverContext{Context: context.Background(), panicAt: 3}
	type acquireResult struct {
		err        error
		panicValue any
	}
	result := make(chan acquireResult, 1)
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				result <- acquireResult{panicValue: recovered}
			}
		}()
		result <- acquireResult{err: budget.acquire(ctx, 4)}
	}()
	waitForSourceReadBudgetWaiters(t, budget, 1)
	budget.release(8)

	select {
	case outcome := <-result:
		if outcome.panicValue != "object-stream header parser panic" || outcome.err != nil {
			t.Fatalf("post-grant acquire result = (%v, %v), want injected context panic", outcome.err, outcome.panicValue)
		}
	case <-time.After(time.Second):
		t.Fatal("post-grant context panic did not return")
	}
	if ctx.checks != ctx.panicAt {
		t.Fatalf("context Err checks = %d, want panic at check %d", ctx.checks, ctx.panicAt)
	}

	budget.mu.Lock()
	used, waiters := budget.used, len(budget.waiters)
	budget.mu.Unlock()
	if used != 0 || waiters != 0 {
		t.Fatalf("budget after post-grant panic = (%d bytes, %d waiters), want (0, 0)", used, waiters)
	}
	if err := budget.acquire(context.Background(), 4); err != nil {
		t.Fatalf("follow-up acquire after post-grant panic = %v, want nil", err)
	}
	budget.release(4)
}

func TestObjectResolverReadAtWindowCancellationOverridesInvalidSize(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("data")), 4, XRefTable{}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	for _, size := range []int64{0, -1} {
		t.Run(fmt.Sprintf("size_%d", size), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			data, n, readErr, release := resolver.readAtWindowContext(ctx, size, 0, true)
			release()
			if !errors.Is(readErr, context.Canceled) {
				t.Fatalf("readAtWindowContext error = %v, want context.Canceled", readErr)
			}
			if data != nil || n != 0 {
				t.Fatalf("readAtWindowContext result = (%v, %d), want (nil, 0)", data, n)
			}
			if slots := len(resolver.readSlots); slots != 0 {
				t.Fatalf("retained read slots = %d, want 0", slots)
			}
			resolver.readBudget.mu.Lock()
			used, waiters := resolver.readBudget.used, len(resolver.readBudget.waiters)
			resolver.readBudget.mu.Unlock()
			if used != 0 || waiters != 0 {
				t.Fatalf("read budget after canceled invalid request = (%d bytes, %d waiters), want (0, 0)", used, waiters)
			}
		})
	}
}

// TestObjectResolverReadAtWindowNonblockingSlotRejectionPrefersCancellation
// verifies cancellation is rechecked when a nested read cannot acquire a slot.
func TestObjectResolverReadAtWindowNonblockingSlotRejectionPrefersCancellation(t *testing.T) {
	readCalls := 0
	resolver := &ObjectResolver{
		source: callbackReaderAt(func([]byte, int64) (int, error) {
			readCalls++
			return 0, nil
		}),
		readSlots:  make(chan struct{}, 1),
		readBudget: newSourceReadBudget(4),
	}
	resolver.readSlots <- struct{}{} // Keep the only slot occupied.
	ctx := &cancelAfterErrContext{
		Context:  context.Background(),
		cancelAt: 2, // Initial check is active; the rejection-boundary check cancels.
		done:     make(chan struct{}),
	}

	data, n, readErr, release := resolver.readAtWindowContext(ctx, 1, 0, false)
	release()
	if !errors.Is(readErr, context.Canceled) {
		t.Fatalf("readAtWindowContext error = %v, want context.Canceled", readErr)
	}
	if data != nil || n != 0 {
		t.Fatalf("read result = (%v, %d), want (nil, 0)", data, n)
	}
	if readCalls != 0 {
		t.Fatalf("ReaderAt calls = %d, want 0", readCalls)
	}
	if slots := len(resolver.readSlots); slots != 1 {
		t.Fatalf("occupied read slots after rejection = %d, want original 1", slots)
	}
	resolver.readBudget.mu.Lock()
	used, waiters := resolver.readBudget.used, len(resolver.readBudget.waiters)
	resolver.readBudget.mu.Unlock()
	if used != 0 || waiters != 0 {
		t.Fatalf("read budget after rejected request = (%d bytes, %d waiters), want (0, 0)", used, waiters)
	}
	<-resolver.readSlots
}

// TestObjectResolverReadAtWindowBudgetRejectionPrefersLateCancellation
// verifies cancellation racing with a returned budget error wins at the
// read-window boundary and the already-acquired slot is returned.
func TestObjectResolverReadAtWindowBudgetRejectionPrefersLateCancellation(t *testing.T) {
	budget := newSourceReadBudget(4)
	if err := budget.acquire(context.Background(), 4); err != nil {
		t.Fatal(err)
	}
	resolver := &ObjectResolver{
		source: callbackReaderAt(func([]byte, int64) (int, error) {
			t.Fatal("ReaderAt called after aggregate budget rejection")
			return 0, nil
		}),
		readSlots:  make(chan struct{}, 1),
		readBudget: budget,
	}
	ctx := &cancelAfterErrContext{
		Context:  context.Background(),
		cancelAt: 5, // read entry, tryAcquire precheck, locked check, budget-error check, then boundary recheck.
		done:     make(chan struct{}),
	}

	data, n, readErr, release := resolver.readAtWindowContext(ctx, 1, 0, false)
	release()
	if !errors.Is(readErr, context.Canceled) {
		t.Fatalf("readAtWindowContext error = %v, want context.Canceled", readErr)
	}
	if data != nil || n != 0 {
		t.Fatalf("read result = (%v, %d), want (nil, 0)", data, n)
	}
	if slots := len(resolver.readSlots); slots != 0 {
		t.Fatalf("retained read slots after budget rejection = %d, want 0", slots)
	}
	budget.mu.Lock()
	used, waiters := budget.used, len(budget.waiters)
	budget.mu.Unlock()
	if used != 4 || waiters != 0 {
		t.Fatalf("budget after rejected request = (%d bytes, %d waiters), want (4, 0)", used, waiters)
	}
	budget.release(4)
}

// sourceBudgetLockCheckingContext detects Context.Err calls made while the
// source budget mutex is held and can cancel at a selected checkpoint.
type sourceBudgetLockCheckingContext struct {
	context.Context
	mu       *sync.Mutex
	checks   int
	cancelAt int
}

func (c *sourceBudgetLockCheckingContext) Err() error {
	c.checks++
	if c.checks > 1 {
		if !c.mu.TryLock() {
			return errors.New("Context.Err called while source read budget mutex is held")
		}
		c.mu.Unlock()
	}
	if c.cancelAt != 0 && c.checks == c.cancelAt {
		return context.Canceled
	}
	return c.Context.Err()
}

// TestSourceReadBudgetChecksContextOutsideMutex verifies both immediate
// admission paths invoke caller-provided Context methods only after unlocking.
func TestSourceReadBudgetChecksContextOutsideMutex(t *testing.T) {
	for _, acquire := range []struct {
		name string
		fn   func(*sourceReadBudget, context.Context, int64) error
	}{
		{name: "tryAcquire", fn: func(b *sourceReadBudget, ctx context.Context, size int64) error {
			return b.tryAcquire(ctx, size)
		}},
		{name: "acquire", fn: func(b *sourceReadBudget, ctx context.Context, size int64) error {
			return b.acquire(ctx, size)
		}},
	} {
		t.Run(acquire.name, func(t *testing.T) {
			budget := newSourceReadBudget(8)
			ctx := &sourceBudgetLockCheckingContext{Context: context.Background(), mu: &budget.mu}
			if err := acquire.fn(budget, ctx, 4); err != nil {
				t.Fatalf("admission error = %v, want nil", err)
			}
			budget.mu.Lock()
			used := budget.used
			budget.mu.Unlock()
			if used != 4 {
				t.Fatalf("reserved bytes = %d, want 4", used)
			}
			budget.release(4)
		})
	}
}

// TestSourceReadBudgetRollsBackGrantOnPostAdmissionCancellation verifies a
// cancellation observed after immediate admission returns the reservation.
func TestSourceReadBudgetRollsBackGrantOnPostAdmissionCancellation(t *testing.T) {
	for _, acquire := range []struct {
		name string
		fn   func(*sourceReadBudget, context.Context, int64) error
	}{
		{name: "tryAcquire", fn: func(b *sourceReadBudget, ctx context.Context, size int64) error {
			return b.tryAcquire(ctx, size)
		}},
		{name: "acquire", fn: func(b *sourceReadBudget, ctx context.Context, size int64) error {
			return b.acquire(ctx, size)
		}},
	} {
		t.Run(acquire.name, func(t *testing.T) {
			budget := newSourceReadBudget(8)
			ctx := &sourceBudgetLockCheckingContext{Context: context.Background(), mu: &budget.mu, cancelAt: 2}
			if err := acquire.fn(budget, ctx, 4); !errors.Is(err, context.Canceled) {
				t.Fatalf("admission error = %v, want context.Canceled", err)
			}
			budget.mu.Lock()
			used, waiters := budget.used, len(budget.waiters)
			budget.mu.Unlock()
			if used != 0 || waiters != 0 {
				t.Fatalf("budget after canceled grant = (%d bytes, %d waiters), want (0, 0)", used, waiters)
			}
		})
	}
}

// TestSourceReadBudgetAcquirePostAdmissionContextPanicRemovesWaiter verifies
// a panic from Context.Err after queue admission cannot strand the waiter.
func TestSourceReadBudgetAcquirePostAdmissionContextPanicRemovesWaiter(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}
	ctx := &panicAtErrResolverContext{Context: context.Background(), panicAt: 2}
	result := make(chan any, 1)
	go func() {
		defer func() { result <- recover() }()
		_ = budget.acquire(ctx, 8)
	}()
	select {
	case recovered := <-result:
		if recovered != "object-stream header parser panic" {
			t.Fatalf("post-admission panic = %v, want injected Context.Err panic", recovered)
		}
	case <-time.After(time.Second):
		t.Fatal("post-admission Context.Err panic did not return")
	}
	if ctx.checks != 2 {
		t.Fatalf("Context.Err checks = %d, want 2", ctx.checks)
	}
	budget.mu.Lock()
	used, waiters, queueNil := budget.used, len(budget.waiters), budget.waiters == nil
	budget.mu.Unlock()
	if used != 8 || waiters != 0 || !queueNil {
		t.Fatalf("budget after post-admission panic = (%d bytes, %d waiters, queue nil %t), want (8, 0, true)", used, waiters, queueNil)
	}
	budget.release(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatalf("follow-up acquire after panic cleanup = %v, want nil", err)
	}
	budget.release(8)
}

// TestSourceReadBudgetAcquirePostAdmissionPanicAfterConcurrentGrantReleasesReservation
// verifies that a queued waiter whose post-admission Context.Err panics after
// a concurrent grant returns the granted reservation exactly once.
func TestSourceReadBudgetAcquirePostAdmissionPanicAfterConcurrentGrantReleasesReservation(t *testing.T) {
	budget := newSourceReadBudget(8)
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatal(err)
	}

	ctx := &gatedPanicAtErrResolverContext{
		Context: context.Background(),
		panicAt: 2,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	result := make(chan any, 1)
	go func() {
		defer func() { result <- recover() }()
		_ = budget.acquire(ctx, 8)
	}()

	waitForSourceReadBudgetWaiters(t, budget, 1)
	select {
	case <-ctx.entered:
	case <-time.After(time.Second):
		t.Fatal("acquire did not reach the post-admission Context.Err checkpoint")
	}

	// Grant the queued waiter while its Context.Err callback is blocked.
	budget.release(8)
	budget.mu.Lock()
	usedAfterGrant, waitersAfterGrant := budget.used, len(budget.waiters)
	budget.mu.Unlock()
	if usedAfterGrant != 8 || waitersAfterGrant != 0 {
		t.Fatalf("budget immediately after concurrent grant = (%d bytes, %d waiters), want (8, 0)", usedAfterGrant, waitersAfterGrant)
	}

	close(ctx.release)
	select {
	case recovered := <-result:
		if recovered != "object-stream header parser panic" {
			t.Fatalf("post-admission Context.Err panic = %v, want injected panic", recovered)
		}
	case <-time.After(time.Second):
		t.Fatal("post-admission Context.Err panic did not return after concurrent grant")
	}
	if ctx.checks != 2 {
		t.Fatalf("Context.Err checks = %d, want 2", ctx.checks)
	}

	budget.mu.Lock()
	used, waiters := budget.used, len(budget.waiters)
	budget.mu.Unlock()
	if used != 0 || waiters != 0 {
		t.Fatalf("budget after panic cleanup = (%d bytes, %d waiters), want (0, 0)", used, waiters)
	}
	if err := budget.acquire(context.Background(), 8); err != nil {
		t.Fatalf("follow-up acquire after concurrent-grant panic = %v, want nil", err)
	}
	budget.release(8)
}

// panicDoneDecodedWaiterContext panics when a shared decode waiter asks for Done.
type panicDoneDecodedWaiterContext struct{ context.Context }

func (panicDoneDecodedWaiterContext) Done() <-chan struct{} {
	panic("decoded-stream waiter Done panic")
}

type panicErrDecodedWaiterContext struct {
	context.Context
	checks int
}

func (c *panicErrDecodedWaiterContext) Err() error {
	c.checks++
	if c.checks == 2 {
		panic("decoded-stream waiter Err panic")
	}
	return c.Context.Err()
}

func TestAcquireDecodedObjectStreamWaiterPanicReleasesLease(t *testing.T) {
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	for _, tt := range []struct {
		name string
		ctx  func() context.Context
		want any
	}{
		{
			name: "Done panic before shared result selection",
			ctx: func() context.Context {
				return panicDoneDecodedWaiterContext{Context: context.Background()}
			},
			want: "decoded-stream waiter Done panic",
		},
		{
			name: "Err panic while delivering completed shared result",
			ctx: func() context.Context {
				return &panicErrDecodedWaiterContext{Context: context.Background()}
			},
			want: "decoded-stream waiter Err panic",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			externalReleases := 0
			resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
				MaxDecodedObjectStreamBytes:           64,
				MaxConcurrentDecodedObjectStreamBytes: 64,
				ReserveDecodedBytes: func(int64) (func(), error) {
					return func() { externalReleases++ }, nil
				},
			})
			if err != nil {
				t.Fatalf("NewObjectResolver: %v", err)
			}
			key := Reference{ObjectNumber: 42}
			decoded, call, releaseFirst, err := resolver.acquireDecodedObjectStream(context.Background(), key, stream)
			if err != nil {
				t.Fatalf("acquire producer lease: %v", err)
			}
			if !bytes.Equal(decoded, stream.Data) || call == nil || call.refs != 1 {
				releaseFirst()
				t.Fatalf("initial shared state = (payload %q, call %p, refs %d), want payload and one reference", decoded, call, call.refs)
			}

			var recovered any
			func() {
				defer func() { recovered = recover() }()
				_, _, _, _ = resolver.acquireDecodedObjectStream(tt.ctx(), key, stream)
			}()
			if recovered != tt.want {
				releaseFirst()
				t.Fatalf("waiter panic = %v, want %v", recovered, tt.want)
			}

			resolver.mu.Lock()
			refs := call.refs
			payloadRetained := call.data != nil
			mapped := resolver.decodedObjectStreams[key] == call
			resolver.mu.Unlock()
			resolver.decodedObjectStreamBudget.mu.Lock()
			used, waiters := resolver.decodedObjectStreamBudget.used, len(resolver.decodedObjectStreamBudget.waiters)
			resolver.decodedObjectStreamBudget.mu.Unlock()
			if refs != 1 || !payloadRetained || !mapped || used != 64 || waiters != 0 || externalReleases != 0 {
				releaseFirst()
				t.Fatalf("state after waiter panic = (refs %d, payload %t, mapped %t, budget %d/%d, external releases %d), want (1, true, true, 64/0, 0)",
					refs, payloadRetained, mapped, used, waiters, externalReleases)
			}

			releaseFirst()
			resolver.mu.Lock()
			remainingCalls := len(resolver.decodedObjectStreams)
			resolver.mu.Unlock()
			resolver.decodedObjectStreamBudget.mu.Lock()
			used, waiters = resolver.decodedObjectStreamBudget.used, len(resolver.decodedObjectStreamBudget.waiters)
			resolver.decodedObjectStreamBudget.mu.Unlock()
			if remainingCalls != 0 || used != 0 || waiters != 0 || externalReleases != 1 {
				t.Fatalf("resources after final producer release = (calls %d, budget %d/%d, external releases %d), want (0, 0/0, 1)",
					remainingCalls, used, waiters, externalReleases)
			}
		})
	}
}

type headerBudgetPanicAtErrResolverContext struct {
	context.Context
	checks  int
	panicAt int
	value   string
}

func (c *headerBudgetPanicAtErrResolverContext) Err() error {
	c.checks++
	if c.checks == c.panicAt {
		panic(c.value)
	}
	return c.Context.Err()
}

func TestObjectStreamHeaderBudgetContextPanicDoesNotDoubleRelease(t *testing.T) {
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
		MaxDecodedObjectStreamBytes:           64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes:  objectStreamHeaderReservationSize(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("5 0 42"),
	}
	decoded, call, release, err := resolver.acquireDecodedObjectStream(context.Background(), Reference{ObjectNumber: 42}, stream)
	if err != nil {
		t.Fatalf("acquire decoded stream: %v", err)
	}
	defer release()

	const panicValue = "header budget post-grant context panic"
	ctx := &headerBudgetPanicAtErrResolverContext{
		Context: context.Background(),
		panicAt: 3, // header entry, budget precheck, then post-grant checkpoint.
		value:   panicValue,
	}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _ = resolver.acquireObjectStreamHeader(ctx, call, stream, decoded, resolver.objectStreamOptions())
	}()
	if recovered != panicValue {
		t.Fatalf("header builder panic = %v, want original Context.Err panic %q", recovered, panicValue)
	}
	if ctx.checks != 3 {
		t.Fatalf("Context.Err checks = %d, want 3", ctx.checks)
	}

	call.headerMu.Lock()
	building := call.headerBuilding
	header := call.header
	headerErr := call.headerErr
	reservation := call.headerReservation
	call.headerMu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	used, waiters := resolver.objectStreamHeaderBudget.used, len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if building != nil || header != nil || headerErr != nil || reservation != 0 || used != 0 || waiters != 0 {
		t.Fatalf("header state after Context panic = (building %v, header %p, error %v, reservation %d, budget %d/%d), want empty and zero",
			building != nil, header, headerErr, reservation, used, waiters)
	}

	header, err = resolver.acquireObjectStreamHeader(context.Background(), call, stream, decoded, resolver.objectStreamOptions())
	if err != nil {
		t.Fatalf("retry header build after Context panic: %v", err)
	}
	if header == nil {
		t.Fatal("retry header build returned nil header")
	}
	resolver.objectStreamHeaderBudget.mu.Lock()
	used, waiters = resolver.objectStreamHeaderBudget.used, len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	if used != objectStreamHeaderReservationSize(1) || waiters != 0 {
		t.Fatalf("header budget after successful retry = (%d bytes, %d waiters), want (%d, 0)", used, waiters, objectStreamHeaderReservationSize(1))
	}
}

func TestObjectResolverReadLeaseReleaseCallbackCanReenterDifferentReference(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj")
	secondOffset := strings.Index(string(data), "2 0 obj")
	var resolver *ObjectResolver
	reserveCalls := 0
	releaseCalls := 0
	var nestedObject IndirectObject
	var nestedErr error

	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
		2: {Kind: XRefInUse, Offset: uint64(secondOffset)},
	}}, ResolverOptions{
		InitialReadBytes:       32,
		MaxObjectBytes:         32,
		MaxConcurrentReads:     1,
		MaxConcurrentReadBytes: 32,
		ReserveReadBytes: func(int64) (func(), error) {
			reserveCalls++
			call := reserveCalls
			return func() {
				releaseCalls++
				if call == 1 {
					// The resolver must return its local read slot and byte
					// reservation before invoking a parent release callback.
					nestedObject, nestedErr = resolver.Resolve(Reference{ObjectNumber: 2})
				}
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
	done := make(chan resolveResult, 1)
	go func() {
		object, err := resolver.Resolve(Reference{ObjectNumber: 1})
		done <- resolveResult{object: object, err: err}
	}()
	select {
	case got := <-done:
		if got.err != nil || got.object.ObjectNumber != 1 {
			t.Fatalf("outer Resolve result = (object %d, %v), want object 1", got.object.ObjectNumber, got.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("read lease release callback deadlocked while resolving another reference")
	}

	if nestedErr != nil || nestedObject.ObjectNumber != 2 {
		t.Fatalf("re-entrant Resolve result = (object %d, %v), want object 2", nestedObject.ObjectNumber, nestedErr)
	}
	if reserveCalls != 2 || releaseCalls != 2 {
		t.Fatalf("parent read leases reserved/released = %d/%d, want 2/2", reserveCalls, releaseCalls)
	}
	if got := resolver.CachedObjects(); got != 2 {
		t.Fatalf("cached objects after re-entrant read release = %d, want 2", got)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	queued := len(resolver.readBudget.waiters)
	resolver.readBudget.mu.Unlock()
	if used != 0 || queued != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("read resources after re-entrant release = (%d bytes, %d waiters, %d slots), want (0, 0, 0)", used, queued, len(resolver.readSlots))
	}
}

func TestObjectResolverCompressedStageErrorsPreferLateCancellation(t *testing.T) {
	compressedRef := Reference{ObjectNumber: 2, Generation: 0}
	containerRef := Reference{ObjectNumber: 1, Generation: 0}
	tests := []struct {
		name   string
		stream Stream
	}{
		{
			name: "decode error",
			stream: Stream{
				Dictionary: Dictionary{
					"Type": Name("ObjStm"), "N": Number(1), "First": Number(4),
					"Filter": Name("FlateDecode"),
				},
				Data: []byte("not a zlib stream"),
			},
		},
		{
			name: "header index error",
			stream: Stream{
				Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
				Data:       []byte("x x "),
			},
		},
		{
			name: "member parse error",
			stream: Stream{
				Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
				Data:       []byte("2 0 ?"),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newResolver := func() *ObjectResolver {
				resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{
					Entries: map[uint32]XRefEntry{
						1: {Kind: XRefInUse, Generation: 0},
						2: {Kind: XRefCompressed, Generation: 0, ObjectStream: 1, ObjectStreamIndex: 0},
					},
				}, ResolverOptions{})
				if err != nil {
					t.Fatal(err)
				}
				resolver.mu.Lock()
				resolver.cache[containerRef] = resolver.lru.PushFront(cachedObject{
					ref: containerRef,
					object: IndirectObject{
						ObjectNumber: 1, Generation: 0, Value: tt.stream,
					},
					size: 1,
				})
				resolver.mu.Unlock()
				return resolver
			}

			baselineCtx := &cancelAtResolverErrContext{
				Context:  context.Background(),
				cancelAt: int(^uint(0) >> 1),
			}
			_, _, baselineErr := newResolver().readCompressedObject(baselineCtx, compressedRef, XRefEntry{
				Kind: XRefCompressed, ObjectStream: 1, ObjectStreamIndex: 0,
			})
			if baselineErr == nil || errors.Is(baselineErr, context.Canceled) {
				t.Fatalf("baseline error = %v, want stage-specific structural error", baselineErr)
			}

			canceledCtx := &cancelAtResolverErrContext{
				Context:  context.Background(),
				cancelAt: baselineCtx.checks,
			}
			object, _, err := newResolver().readCompressedObject(canceledCtx, compressedRef, XRefEntry{
				Kind: XRefCompressed, ObjectStream: 1, ObjectStreamIndex: 0,
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("readCompressedObject error = %v, want context.Canceled at outer stage-error boundary (checks=%d, cancelAt=%d, baseline=%d)", err, canceledCtx.checks, canceledCtx.cancelAt, baselineCtx.checks)
			}
			if !reflect.ValueOf(object).IsZero() {
				t.Fatalf("readCompressedObject returned %#v after cancellation, want zero object", object)
			}
			if canceledCtx.checks != canceledCtx.cancelAt {
				t.Fatalf("context checks = %d, want exact outer stage-error checkpoint %d", canceledCtx.checks, canceledCtx.cancelAt)
			}
		})
	}
}


func TestObjectResolverCompressedMemberAdmissionFailureCancellationReleasesObjectStreamLeases(t *testing.T) {
	compressedRef := Reference{ObjectNumber: 2, Generation: 0}
	containerRef := Reference{ObjectNumber: 1, Generation: 0}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("2 0 /Foo"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const admissionFailure = "compressed member parser admission rejected"
	admissions := 0
	releases := 0
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{
		Entries: map[uint32]XRefEntry{
			1: {Kind: XRefInUse, Generation: 0},
			2: {Kind: XRefCompressed, Generation: 0, ObjectStream: 1, ObjectStreamIndex: 0},
		},
	}, ResolverOptions{
		MaxDecodedObjectStreamBytes:          64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes: objectStreamHeaderReservationSize(1),
		ReserveParserAllocationUnits: func(uint64) (func(), error) {
			admissions++
			cancel()
			return func() { releases++ }, errors.New(admissionFailure)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	resolver.mu.Lock()
	resolver.cache[containerRef] = resolver.lru.PushFront(cachedObject{
		ref: containerRef,
		object: IndirectObject{
			ObjectNumber: 1, Generation: 0, Value: stream,
		},
		size: 1,
	})
	resolver.mu.Unlock()

	object, callerLease, err := resolver.readCompressedObject(ctx, compressedRef, XRefEntry{
		Kind: XRefCompressed, ObjectStream: 1, ObjectStreamIndex: 0,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("compressed-member error = %v, want context.Canceled to override admission failure", err)
	}
	if !reflect.ValueOf(object).IsZero() || callerLease != nil {
		t.Fatalf("failed compressed-member result = (object %#v, lease %v), want zero object and nil lease", object, callerLease != nil)
	}
	if admissions != 1 || releases != 1 {
		t.Fatalf("partial parser admission accounting = (%d admissions, %d releases), want (1, 1)", admissions, releases)
	}

	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.mu.Lock()
	decodedCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if decodedUsed != 0 || decodedWaiters != 0 || headerUsed != 0 || headerWaiters != 0 || decodedCalls != 0 {
		t.Fatalf("object-stream resources after failed member admission = (decoded %d/%d, header %d/%d, calls %d), want all zero", decodedUsed, decodedWaiters, headerUsed, headerWaiters, decodedCalls)
	}
}

func TestObjectResolverCompressedMemberAdmissionPanicReleasesObjectStreamLeases(t *testing.T) {
	compressedRef := Reference{ObjectNumber: 2, Generation: 0}
	containerRef := Reference{ObjectNumber: 1, Generation: 0}
	stream := Stream{
		Dictionary: Dictionary{"Type": Name("ObjStm"), "N": Number(1), "First": Number(4)},
		Data:       []byte("2 0 [ /Foo /Bar ]"),
	}
	const admissionPanic = "compressed member parser admission panic"
	admissions := 0
	releases := 0
	containerReleases := 0
	containerOwner := newParserAllocationOwner(func() { containerReleases++ })
	resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{
		Entries: map[uint32]XRefEntry{
			1: {Kind: XRefInUse, Generation: 0},
			2: {Kind: XRefCompressed, Generation: 0, ObjectStream: 1, ObjectStreamIndex: 0},
		},
	}, ResolverOptions{
		MaxDecodedObjectStreamBytes:          64,
		MaxConcurrentDecodedObjectStreamBytes: 64,
		MaxConcurrentObjectStreamHeaderBytes: objectStreamHeaderReservationSize(1),
		ReserveParserAllocationUnits: func(uint64) (func(), error) {
			admissions++
			if admissions == 2 {
				panic(admissionPanic)
			}
			return func() { releases++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	resolver.mu.Lock()
	resolver.cache[containerRef] = resolver.lru.PushFront(cachedObject{
		ref: containerRef,
		object: IndirectObject{
			ObjectNumber: 1, Generation: 0, Value: stream,
		},
		size: 1,
		owner: containerOwner,
	})
	resolver.mu.Unlock()

	func() {
		defer func() {
			if recovered := recover(); recovered != admissionPanic {
				t.Fatalf("compressed-member admission panic = %v, want %q", recovered, admissionPanic)
			}
		}()
		_, _, _ = resolver.readCompressedObject(context.Background(), compressedRef, XRefEntry{
			Kind: XRefCompressed, ObjectStream: 1, ObjectStreamIndex: 0,
		})
	}()
	if admissions != 2 || releases != 1 {
		t.Fatalf("parser admission/release callbacks = (%d, %d), want (2, 1) after second-admission panic", admissions, releases)
	}

	resolver.decodedObjectStreamBudget.mu.Lock()
	decodedUsed := resolver.decodedObjectStreamBudget.used
	decodedWaiters := len(resolver.decodedObjectStreamBudget.waiters)
	resolver.decodedObjectStreamBudget.mu.Unlock()
	resolver.objectStreamHeaderBudget.mu.Lock()
	headerUsed := resolver.objectStreamHeaderBudget.used
	headerWaiters := len(resolver.objectStreamHeaderBudget.waiters)
	resolver.objectStreamHeaderBudget.mu.Unlock()
	resolver.mu.Lock()
	decodedCalls := len(resolver.decodedObjectStreams)
	resolver.mu.Unlock()
	if decodedUsed != 0 || decodedWaiters != 0 || headerUsed != 0 || headerWaiters != 0 || decodedCalls != 0 {
		t.Fatalf("object-stream resources after member admission panic = (decoded %d/%d, header %d/%d, calls %d), want all zero", decodedUsed, decodedWaiters, headerUsed, headerWaiters, decodedCalls)
	}

	containerOwner.mu.Lock()
	containerRefs := containerOwner.refs
	containerReleased := containerOwner.released
	containerOwner.mu.Unlock()
	if containerRefs != 1 || containerReleased {
		t.Fatalf("container parser owner after member panic = (refs %d, released %v), want cache's sole reference", containerRefs, containerReleased)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close after member admission panic: %v", err)
	}
	if containerReleases != 1 {
		t.Fatalf("container parser owner releases after Close = %d, want exactly 1", containerReleases)
	}
}

func TestEstimateStreamTokenMetadataIncludesUnusedArraySliceCapacity(t *testing.T) {
	visibleOnly := make([]Token, 1, 4)
	withRetainedTail := make([]Token, 1, 4)
	tail := withRetainedTail[:cap(withRetainedTail)]
	tailRaw := make([]byte, 1, 4096)
	tailBytes := make([]byte, 1, 2048)
	tail[1] = Token{Raw: tailRaw, Bytes: tailBytes}

	withoutTail := Stream{ArrayIntegerTokens: map[string][]Token{"W": visibleOnly}}
	withTail := Stream{ArrayIntegerTokens: map[string][]Token{"W": withRetainedTail}}
	base := estimateStreamTokenMetadataSize(withoutTail)
	got := estimateStreamTokenMetadataSize(withTail)
	minimum := int64(cap(tailRaw) + cap(tailBytes))
	if got < base+minimum {
		t.Fatalf("stream token metadata estimate = %d, want at least %d + retained tail buffers %d", got, base, minimum)
	}
}

func TestEstimateNestedStreamSizeIncludesTokenMetadata(t *testing.T) {
	raw := make([]byte, 2, 4096)
	decoded := make([]byte, 1, 2048)
	arrayRaw := make([]byte, 3, 1024)
	arrayTokens := make([]Token, 1, 8)
	arrayTokens[0] = Token{Raw: arrayRaw}
	stream := Stream{
		IntegerTokens:       map[string]Token{"Length": {Raw: raw, Bytes: decoded}},
		ArrayIntegerTokens:  map[string][]Token{"W": arrayTokens},
		NestedIntegerTokens: map[string]Token{"DecodeParms.Predictor": {Raw: make([]byte, 1, 512)}},
	}
	metadataMinimum := int64(cap(raw) + cap(decoded) + cap(arrayRaw) + cap(arrayTokens)*int(unsafe.Sizeof(Token{})) + 512)
	plainStream := Stream{Dictionary: Dictionary{}, Data: stream.Data}
	plainSize := estimateObjectSize(plainStream)
	streamSize := estimateObjectSize(stream)
	if streamSize < plainSize+metadataMinimum {
		t.Fatalf("nested stream estimate = %d, want at least plain stream %d + token metadata %d", streamSize, plainSize, metadataMinimum)
	}

	arraySize := estimateObjectSize(Array{stream})
	plainArraySize := estimateObjectSize(Array{plainStream})
	if arraySize < plainArraySize+metadataMinimum {
		t.Fatalf("array estimate = %d, want at least plain array %d + token metadata %d", arraySize, plainArraySize, metadataMinimum)
	}

	dictionarySize := estimateObjectSize(Dictionary{"Nested": stream})
	plainDictionarySize := estimateObjectSize(Dictionary{"Nested": plainStream})
	if dictionarySize < plainDictionarySize+metadataMinimum {
		t.Fatalf("dictionary estimate = %d, want at least plain dictionary %d + token metadata %d", dictionarySize, plainDictionarySize, metadataMinimum)
	}
}

func TestObjectResolverReleasesParserAllocationLeaseOnCacheEviction(t *testing.T) {
	first := []byte("1 0 obj null endobj\n")
	second := []byte("2 0 obj null endobj")
	data := append(append([]byte(nil), first...), second...)
	var admitted, released uint64
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0, Generation: 0},
		2: {Kind: XRefInUse, Offset: uint64(len(first)), Generation: 0},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted += units
			return func() { released += units }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("resolve first object: %v", err)
	}
	firstActive := admitted - released
	wantObjectPAU := uint64(parserPAUObjectNode + parserPAUByte*parserAllocationUnits(len("null")))
	if firstActive != wantObjectPAU {
		t.Fatalf("first cached object PAU = %d, want object node plus retained ValueToken.Raw bytes (%d)", firstActive, wantObjectPAU)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 2}); err != nil {
		t.Fatalf("resolve second object: %v", err)
	}
	secondActive := admitted - released
	if secondActive != wantObjectPAU {
		t.Fatalf("active PAU after cache eviction = %d, want only second object's retained PAU %d", secondActive, wantObjectPAU)
	}
	if resolver.CachedObjects() != 1 {
		t.Fatalf("cached objects after eviction = %d, want 1", resolver.CachedObjects())
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("close resolver: %v", err)
	}
	if admitted != released {
		t.Fatalf("PAU after Close: admitted=%d released=%d", admitted, released)
	}
}




// TestObjectResolverCacheOwnerLeaseSurvivesEvictionAndClose verifies that a
// caller reference retained from a cache entry outlives both LRU eviction and
// resolver shutdown, and that the parser reservation is released only after
// the caller relinquishes its final reference.
func TestObjectResolverCacheOwnerLeaseSurvivesEvictionAndClose(t *testing.T) {
	first := []byte("1 0 obj null endobj\n")
	second := []byte("2 0 obj null endobj")
	data := append(append([]byte(nil), first...), second...)
	var admitted, released uint64
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0, Generation: 0},
		2: {Kind: XRefInUse, Offset: uint64(len(first)), Generation: 0},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted += units
			return func() { released += units }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("resolve first object: %v", err)
	}

	resolver.mu.Lock()
	element := resolver.cache[Reference{ObjectNumber: 1}]
	if element == nil {
		resolver.mu.Unlock()
		t.Fatal("first object is not cached")
	}
	owner := element.Value.(cachedObject).owner
	callerRelease, ok := owner.lease()
	resolver.mu.Unlock()
	if !ok {
		t.Fatal("could not retain caller lease from cache entry")
	}

	if _, err := resolver.Resolve(Reference{ObjectNumber: 2}); err != nil {
		callerRelease()
		t.Fatalf("resolve second object and evict first: %v", err)
	}
	wantObjectPAU := uint64(parserPAUObjectNode + parserPAUByte*parserAllocationUnits(len("null")))
	if active := admitted - released; active != 2*wantObjectPAU {
		t.Fatalf("active PAU after eviction = %d, want both caller-held first and cached second objects (%d)", active, 2*wantObjectPAU)
	}

	if err := resolver.Close(); err != nil {
		callerRelease()
		t.Fatalf("close resolver: %v", err)
	}
	if active := admitted - released; active != wantObjectPAU {
		t.Fatalf("active PAU after Close = %d, want only caller-held first object (%d)", active, wantObjectPAU)
	}
	callerRelease()
	callerRelease()
	if admitted != released {
		t.Fatalf("PAU after caller release: admitted=%d released=%d", admitted, released)
	}
}

func TestObjectResolverStreamDataCopyFailurePrefersLateCancellation(t *testing.T) {
	const payload = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789!@#$%^&"
	data := []byte(fmt.Sprintf("7 0 obj << /Length %d >> stream\n%s\nendstream endobj", len(payload), payload))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var admitted, released uint64
	var sawCopyAdmission bool
	var readLeaseActive bool
	var readLeaseReleases int
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveReadBytes: func(int64) (func(), error) {
			readLeaseActive = true
			return func() {
				readLeaseActive = false
				readLeaseReleases++
			}, nil
		},
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			if units == uint64(len(payload)) {
				sawCopyAdmission = true
				cancel()
				return nil, ErrResourceLimit
			}
			admitted += units
			return func() { released += units }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	object, err := resolver.ResolveContext(ctx, Reference{ObjectNumber: 7})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ResolveContext error = %v, want context.Canceled", err)
	}
	if object.ObjectNumber != 0 || object.Generation != 0 || object.Value != nil || object.Offset != 0 || object.End != 0 {
		t.Fatalf("ResolveContext returned partial object %#v after cancellation", object)
	}
	if !sawCopyAdmission {
		t.Fatal("Stream.Data copy allocation admission was not reached")
	}
	if admitted != released {
		t.Fatalf("parser allocation accounting = %d admitted, %d released", admitted, released)
	}
	if readLeaseActive || readLeaseReleases != 1 {
		t.Fatalf("source read lease state = active %v, releases %d; want inactive and exactly one release", readLeaseActive, readLeaseReleases)
	}
	resolver.readBudget.mu.Lock()
	used := resolver.readBudget.used
	resolver.readBudget.mu.Unlock()
	if used != 0 || len(resolver.readSlots) != 0 {
		t.Fatalf("source read budget after canceled copy = (%d bytes, %d slots), want (0, 0)", used, len(resolver.readSlots))
	}
}

func TestObjectResolverBudgetsStreamDataCopyWhileReadWindowIsHeld(t *testing.T) {
	const payload = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789!@#$%^&"
	data := []byte(fmt.Sprintf("7 0 obj << /Length %d >> stream\n%s\nendstream endobj", len(payload), payload))
	sourceWindowHeld := false
	sawDataCopyAdmission := false
	var sourceWindow []byte
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		n, readErr := bytes.NewReader(data).ReadAt(p, off)
		if n > 0 {
			sourceWindow = p[:n]
		}
		return n, readErr
	})
	var admitted, released uint64
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		7: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveReadBytes: func(int64) (func(), error) {
			sourceWindowHeld = true
			return func() { sourceWindowHeld = false }, nil
		},
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted += units
			if units == uint64(len(payload)) {
				sawDataCopyAdmission = sourceWindowHeld
			}
			return func() { released += units }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	object, err := resolver.Resolve(Reference{ObjectNumber: 7})
	if err != nil {
		t.Fatalf("resolve stream object: %v", err)
	}
	stream, ok := object.Value.(Stream)
	if !ok {
		t.Fatalf("resolved value = %T, want Stream", object.Value)
	}
	if !sawDataCopyAdmission {
		t.Fatal("Stream.Data copy was not admitted while its ReaderAt source window was held")
	}
	start := bytes.Index(sourceWindow, []byte(payload))
	if start < 0 {
		t.Fatal("stream payload not found in captured ReaderAt window")
	}
	sourceWindow[start] = 'X'
	if string(stream.Data) != payload {
		t.Fatalf("detached stream data changed with source: got %q, want %q", stream.Data, payload)
	}
	if sourceWindowHeld {
		t.Fatal("ReaderAt source window remained held after Resolve returned")
	}
	if err := resolver.Close(); err != nil {
		t.Fatal(err)
	}
	if released != admitted {
		t.Fatalf("parser allocation releases = %d, admissions = %d", released, admitted)
	}
}

// TestParserAllocationOwnerSharesAndReleasesReferences verifies that the
// producer, cache, and caller can independently own the same parser lease.
func TestParserAllocationOwnerSharesAndReleasesReferences(t *testing.T) {
	var mu sync.Mutex
	releases := 0
	owner := newParserAllocationOwner(func() {
		mu.Lock()
		releases++
		mu.Unlock()
		panic("final parser allocation owner release panic")
	})

	const callers = 32
	handles := make([]func(), callers)
	for i := range handles {
		handle, ok := owner.lease()
		if !ok {
			t.Fatalf("lease %d: retain failed", i)
		}
		handles[i] = handle
	}
	// Drop the producer's reference. The independent caller leases must keep
	// the underlying parser reservation alive.
	owner.releaseReference()
	mu.Lock()
	if releases != 0 {
		t.Fatalf("reservation released with %d caller leases outstanding", releases)
	}
	mu.Unlock()

	var wg sync.WaitGroup
	panicResults := make(chan any, callers)
	for _, handle := range handles {
		handle := handle
		wg.Add(1)
		go func() {
			defer wg.Done()
			func() {
				defer func() {
					if recovered := recover(); recovered != nil {
						panicResults <- recovered
					}
				}()
				handle()
			}()
			// A panicking final callback must not prevent this handle's
			// idempotent second invocation from being exercised.
			handle()
		}()
	}
	wg.Wait()
	close(panicResults)

	panicCount := 0
	for recovered := range panicResults {
		panicCount++
		if recovered != "final parser allocation owner release panic" {
			t.Errorf("release panic = %v, want final parser allocation owner release panic", recovered)
		}
	}
	if panicCount != 1 {
		t.Fatalf("concurrent final release panic count = %d, want exactly one", panicCount)
	}

	mu.Lock()
	defer mu.Unlock()
	if releases != 1 {
		t.Fatalf("reservation release count = %d, want 1", releases)
	}
}
func TestParserAllocationOwnerFinalReleaseRunsOutsideLock(t *testing.T) {
	var owner *parserAllocationOwner
	called := false
	owner = newParserAllocationOwner(func() {
		called = true
		if owner.retain() {
			t.Fatal("retain succeeded from final release callback")
		}
	})
	owner.releaseReference()
	if !called {
		t.Fatal("final release callback was not invoked")
	}
}

// TestParserAllocationOwnerLeaseRemainsIdempotentWhenReleasePanics verifies
// that a panicking final reservation callback is consumed exactly once and
// cannot be re-entered by invoking the same caller lease again.
func TestParserAllocationOwnerLeaseRemainsIdempotentWhenReleasePanics(t *testing.T) {
	calls := 0
	owner := newParserAllocationOwner(func() {
		calls++
		panic("reservation release failed")
	})
	handle, ok := owner.lease()
	if !ok {
		t.Fatal("lease: retain failed")
	}
	// Drop the producer's initial reference so releasing the caller lease
	// exercises the final callback (and its panic) on this invocation.
	owner.releaseReference()

	func() {
		defer func() {
			if recovered := recover(); recovered != "reservation release failed" {
				t.Fatalf("first release panic = %v, want reservation release failed", recovered)
			}
		}()
		handle()
	}()

	// sync.Once must consider the release consumed even when its callback
	// panics. A second invocation must therefore be a no-op.
	handle()
	if calls != 1 {
		t.Fatalf("reservation callback calls = %d, want 1", calls)
	}
	if owner.retain() {
		t.Fatal("retain succeeded after the panicking final release")
	}
}

func TestObjectResolverCacheEvictionSeparatesParserAndCacheReleases(t *testing.T) {
	resolver := &ObjectResolver{
		opts:  ResolverOptions{MaxCachedObjects: 1, MaxCachedBytes: 1 << 20},
		cache: make(map[Reference]*list.Element),
		lru:   list.New(),
	}
	var parserReleases, cacheReleases int
	resolver.mu.Lock()
	owner1 := newParserAllocationOwner(func() { parserReleases++ })
	releases := resolver.cacheObjectLocked(
		Reference{ObjectNumber: 1},
		IndirectObject{ObjectNumber: 1, Value: String("first")},
		owner1,
		func() { cacheReleases++ },
	)
	callerRelease, ok := owner1.lease()
	if !ok { t.Fatal("failed to retain caller parser lease") }
	owner1.releaseReference()
	resolver.mu.Unlock()
	runCacheReservationReleases(releases)

	resolver.mu.Lock()
	owner2 := newParserAllocationOwner(func() { parserReleases++ })
	releases = resolver.cacheObjectLocked(
		Reference{ObjectNumber: 2},
		IndirectObject{ObjectNumber: 2, Value: String("second")},
		owner2,
		func() { cacheReleases++ },
	)
	owner2.releaseReference()
	resolver.mu.Unlock()
	runCacheReservationReleases(releases)
	if parserReleases != 0 || cacheReleases != 1 {
		t.Fatalf("eviction releases = parser %d, cache %d; want parser held by caller and cache released", parserReleases, cacheReleases)
	}
	callerRelease()
	if parserReleases != 1 || cacheReleases != 1 {
		t.Fatalf("caller release counts = parser %d, cache %d; want 1 each", parserReleases, cacheReleases)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if parserReleases != 2 || cacheReleases != 2 {
		t.Fatalf("Close releases = parser %d, cache %d; want 2 each", parserReleases, cacheReleases)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
	if parserReleases != 2 || cacheReleases != 2 {
		t.Fatalf("second Close repeated releases = parser %d, cache %d", parserReleases, cacheReleases)
	}
}


func TestObjectResolverResolveWithLeaseSurvivesEvictionAndClose(t *testing.T) {
	first := []byte("1 0 obj null endobj\n")
	second := []byte("2 0 obj null endobj")
	data := append(append([]byte(nil), first...), second...)
	var admitted, released uint64
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0, Generation: 0},
		2: {Kind: XRefInUse, Offset: uint64(len(first)), Generation: 0},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted += units
			return func() { released += units }, nil
		},
	})
	if err != nil { t.Fatal(err) }
	_, release, err := resolver.ResolveWithLease(Reference{ObjectNumber: 1})
	if err != nil { t.Fatalf("ResolveWithLease: %v", err) }
	if release == nil { t.Fatal("successful leased resolve returned nil release") }
	if _, err := resolver.Resolve(Reference{ObjectNumber: 2}); err != nil {
		release()
		t.Fatalf("resolve second object: %v", err)
	}
	want := uint64(parserPAUObjectNode + parserPAUByte*parserAllocationUnits(len("null")))
	if active := admitted - released; active != 2*want {
		t.Fatalf("active PAU after eviction = %d, want %d", active, 2*want)
	}
	if err := resolver.Close(); err != nil { release(); t.Fatal(err) }
	if active := admitted - released; active != want {
		t.Fatalf("active PAU after Close = %d, want caller lease %d", active, want)
	}
	release()
	release()
	if admitted != released { t.Fatalf("PAU after idempotent release: admitted=%d released=%d", admitted, released) }
}

func TestObjectResolverResolveWithLeaseOnCacheHit(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	var admitted, released uint64
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0, Generation: 0},
	}}, ResolverOptions{
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted += units
			return func() { released += units }, nil
		},
	})
	if err != nil { t.Fatal(err) }
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil { t.Fatal(err) }
	_, release, err := resolver.ResolveWithLease(Reference{ObjectNumber: 1})
	if err != nil { t.Fatal(err) }
	if release == nil { t.Fatal("cache-hit lease is nil") }
	if err := resolver.Close(); err != nil { release(); t.Fatal(err) }
	if admitted == released { t.Fatal("cache hit lease did not retain parser allocation after Close") }
	release()
	if admitted != released { t.Fatalf("PAU after cache-hit release: admitted=%d released=%d", admitted, released) }
}

func TestObjectResolverResolveWithLeaseForUncachedObject(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	var admitted, released uint64
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0, Generation: 0},
	}}, ResolverOptions{
		MaxCachedBytes: 1,
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted += units
			return func() { released += units }, nil
		},
	})
	if err != nil { t.Fatal(err) }
	_, release, err := resolver.ResolveWithLease(Reference{ObjectNumber: 1})
	if err != nil { t.Fatal(err) }
	if release == nil { t.Fatal("uncached lease is nil") }
	if admitted == released { t.Fatal("uncached parser allocation was released before caller release") }
	release()
	if admitted != released { t.Fatalf("PAU after uncached release: admitted=%d released=%d", admitted, released) }
}


func TestObjectResolverConcurrentLeaseWaitersAndCancellation(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	started := make(chan struct{})
	unblock := make(chan struct{})
	var startOnce sync.Once
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		startOnce.Do(func() {
			close(started)
			<-unblock
		})
		return bytes.NewReader(data).ReadAt(p, off)
	})
	var admitted, released uint64
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0, Generation: 0},
	}}, ResolverOptions{
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted += units
			return func() { released += units }, nil
		},
	})
	if err != nil { t.Fatal(err) }

	type result struct {
		release func()
		err error
	}
	producerResult := make(chan result, 1)
	go func() {
		_, release, resolveErr := resolver.ResolveWithLease(Reference{ObjectNumber: 1})
		producerResult <- result{release: release, err: resolveErr}
	}()
	<-started

	cancelBase, cancel := context.WithCancel(context.Background())
	canceledContext := &resolverWaiterContext{Context: cancelBase, secondErr: make(chan struct{})}
	activeContext := &resolverWaiterContext{Context: context.Background(), secondErr: make(chan struct{})}
	canceledResult := make(chan result, 1)
	activeResult := make(chan result, 1)
	go func() {
		_, release, resolveErr := resolver.ResolveContextWithLease(canceledContext, Reference{ObjectNumber: 1})
		canceledResult <- result{release: release, err: resolveErr}
	}()
	go func() {
		_, release, resolveErr := resolver.ResolveContextWithLease(activeContext, Reference{ObjectNumber: 1})
		activeResult <- result{release: release, err: resolveErr}
	}()
	<-canceledContext.secondErr
	<-activeContext.secondErr

	deadline := time.Now().Add(5 * time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.inflight[Reference{ObjectNumber: 1}]
		waiters := 0
		if call != nil { waiters = call.waiters }
		resolver.mu.Unlock()
		if waiters == 2 { break }
		if time.Now().After(deadline) { t.Fatal("waiters did not join the in-flight producer") }
		time.Sleep(time.Millisecond)
	}
	cancel()
	canceled := <-canceledResult
	if !errors.Is(canceled.err, context.Canceled) {
		t.Fatalf("canceled waiter error = %v, want context.Canceled", canceled.err)
	}
	if canceled.release != nil { t.Fatal("canceled waiter received a lease") }

	close(unblock)
	producer := <-producerResult
	active := <-activeResult
	if producer.err != nil || producer.release == nil {
		t.Fatalf("producer result: release=%v err=%v", producer.release != nil, producer.err)
	}
	if active.err != nil || active.release == nil {
		t.Fatalf("active waiter result: release=%v err=%v", active.release != nil, active.err)
	}
	producer.release()
	if err := resolver.Close(); err != nil { t.Fatal(err) }
	if admitted == released { t.Fatal("active waiter lease did not survive producer release and Close") }
	active.release()
	active.release()
	if admitted != released {
		t.Fatalf("parser allocation leaked after waiter release: admitted=%d released=%d", admitted, released)
	}
}


// TestObjectResolverLeasedProducerPanicReleasesParserOwnerAndUnblocksWaiter
// verifies a panic from the external cache-reservation callback does not leak
// the parser allocation lease or strand an in-flight leased waiter.
func TestObjectResolverLeasedProducerPanicReleasesParserOwnerAndUnblocksWaiter(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	started := make(chan struct{})
	unblock := make(chan struct{})
	var startOnce sync.Once
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		startOnce.Do(func() {
			close(started)
			<-unblock
		})
		return bytes.NewReader(data).ReadAt(p, off)
	})

	var admitted, released uint64
	resolver, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0, Generation: 0},
	}}, ResolverOptions{
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted += units
			return func() { released += units }, nil
		},
		ReserveCachedBytes: func(int64) (func(), error) {
			panic("cache reservation panic")
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	type resolveResult struct {
		release func()
		err     error
	}
	producerPanic := make(chan any, 1)
	go func() {
		defer func() { producerPanic <- recover() }()
		_, release, resolveErr := resolver.ResolveWithLease(Reference{ObjectNumber: 1})
		if release != nil {
			release()
		}
		if resolveErr != nil {
			panic(fmt.Sprintf("unexpected producer error: %v", resolveErr))
		}
	}()
	<-started

	waiterResult := make(chan resolveResult, 1)
	go func() {
		_, release, resolveErr := resolver.ResolveWithLease(Reference{ObjectNumber: 1})
		waiterResult <- resolveResult{release: release, err: resolveErr}
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.inflight[Reference{ObjectNumber: 1}]
		waiters := 0
		if call != nil {
			waiters = call.waiters
		}
		resolver.mu.Unlock()
		if waiters == 1 {
			break
		}
		if time.Now().After(deadline) {
			close(unblock)
			t.Fatal("leased waiter did not join the in-flight producer")
		}
		time.Sleep(time.Millisecond)
	}

	close(unblock)
	if got := <-producerPanic; got != "cache reservation panic" {
		t.Fatalf("producer panic = %v, want cache reservation panic", got)
	}
	waiter := <-waiterResult
	if waiter.release != nil {
		waiter.release()
		t.Fatal("waiter received a lease after producer panic")
	}
	if waiter.err == nil || !strings.Contains(waiter.err.Error(), "cache reservation panic") {
		t.Fatalf("waiter error = %v, want producer panic diagnostic", waiter.err)
	}
	if got := resolver.CachedObjects(); got != 0 {
		t.Fatalf("cached objects after producer panic = %d, want 0", got)
	}
	if admitted == 0 || admitted != released {
		t.Fatalf("parser allocation accounting after producer panic: admitted=%d released=%d", admitted, released)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close after producer panic: %v", err)
	}
	if admitted != released {
		t.Fatalf("parser allocation accounting after Close: admitted=%d released=%d", admitted, released)
	}
}


// TestObjectResolverLeasedPublicationContextPanicReleasesProducerAndWaiterClaims
// verifies that a Context.Err panic at the publication boundary relinquishes
// parser and cache reservations and wakes every leased waiter without handing
// out a stale caller lease.
func TestObjectResolverLeasedPublicationContextPanicReleasesProducerAndWaiterClaims(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reservationEntered := make(chan struct{})
	allowReservation := make(chan struct{})
	ctx := &panicAfterCacheReservationContext{Context: context.Background()}
	var admitted, parserReleased uint64
	var cacheReleases int
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			admitted += units
			return func() { parserReleased += units }, nil
		},
		ReserveCachedBytes: func(int64) (func(), error) {
			close(reservationEntered)
			<-allowReservation
			return func() { cacheReleases++ }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	type resolveResult struct {
		release func()
		err     error
	}
	producerDone := make(chan any, 1)
	go func() {
		defer func() { producerDone <- recover() }()
		_, release, resolveErr := resolver.ResolveContextWithLease(ctx, Reference{ObjectNumber: 1})
		if resolveErr != nil {
			panic(fmt.Sprintf("unexpected producer error: %v", resolveErr))
		}
		if release != nil {
			release()
		}
	}()
	select {
	case <-reservationEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("producer did not enter cache reservation callback")
	}

	waiterDone := make(chan resolveResult, 1)
	go func() {
		_, release, resolveErr := resolver.ResolveWithLease(Reference{ObjectNumber: 1})
		waiterDone <- resolveResult{release: release, err: resolveErr}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.inflight[Reference{ObjectNumber: 1}]
		waiters := 0
		if call != nil {
			waiters = call.waiters
		}
		resolver.mu.Unlock()
		if waiters == 1 {
			break
		}
		if time.Now().After(deadline) {
			close(allowReservation)
			t.Fatal("leased waiter did not join the producer before publication")
		}
		time.Sleep(time.Millisecond)
	}

	// The producer has completed parsing and obtained both reservations.
	// The next publication Context.Err call must panic after this callback.
	ctx.reserved = true
	close(allowReservation)
	select {
	case recovered := <-producerDone:
		if recovered != "resolver publication context panic under mutex" {
			t.Fatalf("producer panic = %v, want publication context panic", recovered)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("producer did not propagate publication Context.Err panic")
	}
	waiter := <-waiterDone
	if waiter.release != nil {
		waiter.release()
		t.Fatal("waiter received a lease after publication panic")
	}
	if waiter.err == nil || !strings.Contains(waiter.err.Error(), "resolver publication context panic under mutex") {
		t.Fatalf("waiter error = %v, want publication panic diagnostic", waiter.err)
	}
	if admitted == 0 || admitted != parserReleased {
		t.Fatalf("parser allocation accounting after publication panic: admitted=%d released=%d", admitted, parserReleased)
	}
	if cacheReleases != 1 {
		t.Fatalf("cache reservation releases after publication panic = %d, want exactly 1", cacheReleases)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after publication panic = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	resolver.mu.Lock()
	inflight := len(resolver.inflight)
	resolver.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("in-flight calls after publication panic = %d, want 0", inflight)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("Close after publication panic: %v", err)
	}
	if admitted != parserReleased || cacheReleases != 1 {
		t.Fatalf("releases after Close: parser admitted=%d released=%d, cache releases=%d", admitted, parserReleased, cacheReleases)
	}
}


// TestObjectResolverIndirectStreamLengthUsesParserAllocationLease verifies
// that the nested scalar parse participates in the caller's PAU lifetime.
func TestObjectResolverIndirectStreamLengthUsesParserAllocationLease(t *testing.T) {
	data := []byte("8 0 obj 4 endobj")
	offset := bytes.Index(data, []byte("8 0 obj"))
	var admitted, released uint64
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{
		Entries: map[uint32]XRefEntry{
			8: {Kind: XRefInUse, Offset: uint64(offset), Generation: 0},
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

	lease := newParserAllocationLease(resolverParserAllocationAdmission(resolver.opts.ReserveParserAllocationUnits))
	got, err := resolver.resolveStreamLengthWithLeaseContext(
		context.Background(),
		Reference{ObjectNumber: 8, Generation: 0},
		lease,
	)
	if err != nil {
		lease.Release()
		t.Fatalf("resolve indirect stream length: %v", err)
	}
	if got != 4 {
		lease.Release()
		t.Fatalf("resolved length = %v, want 4", got)
	}
	if admitted == 0 {
		lease.Release()
		t.Fatal("nested stream-length parser did not reserve parser allocation units")
	}
	if released >= admitted {
		lease.Release()
		t.Fatalf("nested parser reservations were not retained by the caller lease: admitted=%d released=%d", admitted, released)
	}

	lease.Release()
	if released != admitted {
		t.Fatalf("parser allocation reservations after lease release: admitted=%d released=%d", admitted, released)
	}
}


func TestObjectResolverCallerParserLeaseSurvivesPanickingCloseCacheRelease(t *testing.T) {
	const (
		cacheReleasePanic  = "external cache release panic"
		parserReleasePanic = "final parser allocation release panic"
	)
	resolver := &ObjectResolver{
		opts:  ResolverOptions{MaxCachedObjects: 1, MaxCachedBytes: 1 << 20},
		cache: make(map[Reference]*list.Element),
		lru:   list.New(),
	}
	parserReleaseCalls := 0
	cacheReleaseCalls := 0
	owner := newParserAllocationOwner(func() {
		parserReleaseCalls++
		panic(parserReleasePanic)
	})
	ref := Reference{ObjectNumber: 1}

	resolver.mu.Lock()
	releases := resolver.cacheObjectLocked(
		ref,
		IndirectObject{ObjectNumber: 1, Value: String("leased")},
		owner,
		func() {
			cacheReleaseCalls++
			panic(cacheReleasePanic)
		},
	)
	callerRelease, ok := owner.lease()
	if !ok {
		resolver.mu.Unlock()
		t.Fatal("could not retain caller parser-allocation lease")
	}
	owner.releaseReference()
	resolver.mu.Unlock()
	runCacheReservationReleases(releases)

	var closePanic any
	func() {
		defer func() { closePanic = recover() }()
		_ = resolver.Close()
	}()
	if closePanic != cacheReleasePanic {
		t.Fatalf("Close panic = %v, want external cache-release panic %q", closePanic, cacheReleasePanic)
	}
	if parserReleaseCalls != 0 {
		t.Fatalf("parser allocation released during Close despite caller lease: calls=%d", parserReleaseCalls)
	}
	if cacheReleaseCalls != 1 {
		t.Fatalf("external cache release calls after Close = %d, want 1", cacheReleaseCalls)
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("cache after panicking Close = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}

	var callerPanic any
	func() {
		defer func() { callerPanic = recover() }()
		callerRelease()
	}()
	if callerPanic != parserReleasePanic {
		t.Fatalf("caller lease panic = %v, want final parser-release panic %q", callerPanic, parserReleasePanic)
	}
	callerRelease()
	if parserReleaseCalls != 1 || cacheReleaseCalls != 1 {
		t.Fatalf("final release counts = parser %d, cache %d; want exactly one each", parserReleaseCalls, cacheReleaseCalls)
	}
	if err := resolver.Close(); err != nil {
		t.Fatalf("repeated Close after release panics: %v", err)
	}
	if parserReleaseCalls != 1 || cacheReleaseCalls != 1 {
		t.Fatalf("repeated Close retried releases: parser %d, cache %d", parserReleaseCalls, cacheReleaseCalls)
	}
}


func TestObjectResolverEvictionReleasePanicPreservesLeasedWaiterAndParserOwnership(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj")
	started := make(chan struct{})
	unblock := make(chan struct{})
	var startOnce sync.Once
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		startOnce.Do(func() {
			close(started)
			<-unblock
		})
		return bytes.NewReader(data).ReadAt(p, off)
	})

	var mu sync.Mutex
	cacheReservations := 0
	cacheReleases := [2]int{}
	var parserAdmitted, parserReleased uint64
	parserReleaseCalls := 0
	panicOnParserRelease := false
	releaseEntered := make(chan struct{})
	allowReleasePanic := make(chan struct{})
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(strings.Index(string(data), "1 0 obj"))},
		2: {Kind: XRefInUse, Offset: uint64(strings.Index(string(data), "2 0 obj"))},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			mu.Lock()
			parserAdmitted += units
			mu.Unlock()
			return func() {
				mu.Lock()
				parserReleased += units
				parserReleaseCalls++
				shouldPanic := panicOnParserRelease
				mu.Unlock()
				if shouldPanic {
					panic("final parser allocation release panic")
				}
			}, nil
		},
		ReserveCachedBytes: func(int64) (func(), error) {
			mu.Lock()
			cacheReservations++
			reservation := cacheReservations
			mu.Unlock()
			return func() {
				mu.Lock()
				cacheReleases[reservation-1]++
				mu.Unlock()
				if reservation == 1 {
					close(releaseEntered)
					<-allowReleasePanic
					panic("evicted cache lease release panic")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("Resolve seed object: %v", err)
	}
	resolver.source = reader

	type leasedResult struct {
		release func()
		err     error
	}
	producerPanic := make(chan any, 1)
	go func() {
		defer func() { producerPanic <- recover() }()
		_, release, resolveErr := resolver.ResolveContextWithLease(
			context.Background(), Reference{ObjectNumber: 2},
		)
		if release != nil {
			release()
		}
		if resolveErr != nil {
			panic(fmt.Sprintf("unexpected producer error: %v", resolveErr))
		}
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		close(unblock)
		t.Fatal("producer did not enter the target object's source read")
	}

	waiterContext := &resolverWaiterContext{
		Context:   context.Background(),
		secondErr: make(chan struct{}),
	}
	waiterDone := make(chan leasedResult, 1)
	go func() {
		_, release, resolveErr := resolver.ResolveContextWithLease(
			waiterContext, Reference{ObjectNumber: 2},
		)
		waiterDone <- leasedResult{release: release, err: resolveErr}
	}()
	select {
	case <-waiterContext.secondErr:
	case <-time.After(time.Second):
		close(unblock)
		t.Fatal("leased waiter did not reach the in-flight lookup")
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.inflight[Reference{ObjectNumber: 2}]
		waiters := 0
		if call != nil {
			waiters = call.waiters
		}
		resolver.mu.Unlock()
		if waiters == 1 {
			break
		}
		if time.Now().After(deadline) {
			close(unblock)
			t.Fatal("leased waiter did not join the producer")
		}
		time.Sleep(time.Millisecond)
	}

	close(unblock)
	select {
	case <-releaseEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("evicted cache release callback was not entered")
	}

	var waiter leasedResult
	select {
	case waiter = <-waiterDone:
	case <-time.After(time.Second):
		close(allowReleasePanic)
		t.Fatal("leased waiter was blocked by the detached eviction callback")
	}
	if waiter.err != nil || waiter.release == nil {
		close(allowReleasePanic)
		t.Fatalf("leased waiter result: release=%v err=%v, want independent lease", waiter.release != nil, waiter.err)
	}

	close(allowReleasePanic)
	select {
	case recovered := <-producerPanic:
		if recovered != "evicted cache lease release panic" {
			waiter.release()
			t.Fatalf("producer panic = %v, want eviction release panic", recovered)
		}
	case <-time.After(5 * time.Second):
		waiter.release()
		t.Fatal("producer did not propagate the eviction release panic")
	}

	mu.Lock()
	gotReservations := cacheReservations
	gotCacheReleases := cacheReleases
	gotAdmitted, gotReleased := parserAdmitted, parserReleased
	mu.Unlock()
	if gotReservations != 2 || gotCacheReleases != [2]int{1, 0} {
		waiter.release()
		t.Fatalf("cache reservation/release counts = %d/%v, want 2/[1 0]", gotReservations, gotCacheReleases)
	}
	if gotAdmitted == 0 || gotReleased >= gotAdmitted {
		waiter.release()
		t.Fatalf("parser ownership after producer panic = admitted %d, released %d; want retained cache and waiter references", gotAdmitted, gotReleased)
	}
	if resolver.CachedObjects() != 1 {
		waiter.release()
		t.Fatalf("cached objects after eviction panic = %d, want replacement entry retained", resolver.CachedObjects())
	}

	if err := resolver.Close(); err != nil {
		waiter.release()
		t.Fatalf("Close after eviction panic: %v", err)
	}
	mu.Lock()
	gotReleased = parserReleased
	gotCacheReleases = cacheReleases
	mu.Unlock()
	if gotReleased >= gotAdmitted {
		waiter.release()
		t.Fatalf("parser allocation released by Close despite active waiter lease: admitted %d, released %d", gotAdmitted, gotReleased)
	}
	if gotCacheReleases != [2]int{1, 1} {
		waiter.release()
		t.Fatalf("cache releases after Close = %v, want [1 1]", gotCacheReleases)
	}

	mu.Lock()
	panicOnParserRelease = true
	mu.Unlock()

	var parserReleasePanic any
	func() {
		defer func() { parserReleasePanic = recover() }()
		waiter.release()
	}()
	if parserReleasePanic != "final parser allocation release panic" {
		t.Fatalf("final waiter release panic = %v, want parser allocation release panic", parserReleasePanic)
	}
	waiter.release()
	mu.Lock()
	gotAdmitted, gotReleased = parserAdmitted, parserReleased
	gotCacheReleases = cacheReleases
	mu.Unlock()
	if gotAdmitted != gotReleased {
		t.Fatalf("parser allocations after panicking waiter release = admitted %d released %d", gotAdmitted, gotReleased)
	}
	if gotCacheReleases != [2]int{1, 1} {
		t.Fatalf("cache callbacks after waiter release = %v, want [1 1]", gotCacheReleases)
	}
}

func TestObjectResolverEvictionReleasePanicReleasesCanceledLeaseWaiterOnly(t *testing.T) {
	data := []byte("1 0 obj null endobj\n2 0 obj null endobj")
	started := make(chan struct{})
	unblock := make(chan struct{})
	var startOnce sync.Once
	reader := callbackReaderAt(func(p []byte, off int64) (int, error) {
		startOnce.Do(func() {
			close(started)
			<-unblock
		})
		return bytes.NewReader(data).ReadAt(p, off)
	})

	var mu sync.Mutex
	cacheReservations := 0
	cacheReleases := [2]int{}
	var parserAdmitted, parserReleased uint64
	releaseEntered := make(chan struct{})
	allowReleasePanic := make(chan struct{})
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: uint64(strings.Index(string(data), "1 0 obj"))},
		2: {Kind: XRefInUse, Offset: uint64(strings.Index(string(data), "2 0 obj"))},
	}}, ResolverOptions{
		MaxCachedObjects: 1,
		ReserveParserAllocationUnits: func(units uint64) (func(), error) {
			mu.Lock()
			parserAdmitted += units
			mu.Unlock()
			return func() {
				mu.Lock()
				parserReleased += units
				mu.Unlock()
			}, nil
		},
		ReserveCachedBytes: func(int64) (func(), error) {
			mu.Lock()
			cacheReservations++
			reservation := cacheReservations
			mu.Unlock()
			return func() {
				mu.Lock()
				cacheReleases[reservation-1]++
				mu.Unlock()
				if reservation == 1 {
					close(releaseEntered)
					<-allowReleasePanic
					panic("evicted cache lease release panic")
				}
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("Resolve seed object: %v", err)
	}
	resolver.source = reader

	producerPanic := make(chan any, 1)
	go func() {
		defer func() { producerPanic <- recover() }()
		_, release, resolveErr := resolver.ResolveContextWithLease(context.Background(), Reference{ObjectNumber: 2})
		if release != nil {
			release()
		}
		if resolveErr != nil {
			panic(fmt.Sprintf("unexpected producer error: %v", resolveErr))
		}
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		close(unblock)
		t.Fatal("producer did not enter target source read")
	}

	canceledBase, cancel := context.WithCancel(context.Background())
	defer cancel()
	canceledContext := &resolverWaiterDeliveryContext{
		Context:     canceledBase,
		joined:      make(chan struct{}),
		deliver:     make(chan struct{}),
		allowDelivery: make(chan struct{}),
	}
	activeContext := &resolverWaiterContext{Context: context.Background(), secondErr: make(chan struct{})}
	type result struct {
		release func()
		err     error
	}
	canceledDone := make(chan result, 1)
	activeDone := make(chan result, 1)
	go func() {
		_, release, resolveErr := resolver.ResolveContextWithLease(canceledContext, Reference{ObjectNumber: 2})
		canceledDone <- result{release: release, err: resolveErr}
	}()
	go func() {
		_, release, resolveErr := resolver.ResolveContextWithLease(activeContext, Reference{ObjectNumber: 2})
		activeDone <- result{release: release, err: resolveErr}
	}()
	for name, signal := range map[string]<-chan struct{}{
		"canceled": canceledContext.joined,
		"active": activeContext.secondErr,
	} {
		select {
		case <-signal:
		case <-time.After(time.Second):
			close(unblock)
			t.Fatalf("%s waiter did not join in-flight lookup", name)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		resolver.mu.Lock()
		call := resolver.inflight[Reference{ObjectNumber: 2}]
		waiters := 0
		if call != nil {
			waiters = call.waiters
		}
		resolver.mu.Unlock()
		if waiters == 2 {
			break
		}
		if time.Now().After(deadline) {
			close(unblock)
			t.Fatalf("waiter claims = %d, want 2", waiters)
		}
		time.Sleep(time.Millisecond)
	}

	close(unblock)
	select {
	case <-releaseEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("evicted cache release callback was not entered")
	}
	// Hold the canceled waiter at its final context checkpoint. The producer
	// has published the result, but cancellation is ordered before lease delivery.
	select {
	case <-canceledContext.deliver:
	case <-time.After(time.Second):
		close(canceledContext.allowDelivery)
		t.Fatal("canceled waiter did not reach the result-delivery checkpoint")
	}
	cancel()
	close(canceledContext.allowDelivery)
	var canceled result
	select {
	case canceled = <-canceledDone:
	case <-time.After(time.Second):
		close(allowReleasePanic)
		t.Fatal("canceled waiter did not abandon its published lease")
	}
	if !errors.Is(canceled.err, context.Canceled) || canceled.release != nil {
		close(allowReleasePanic)
		t.Fatalf("canceled waiter result: release=%v err=%v, want context.Canceled without lease", canceled.release != nil, canceled.err)
	}
	var active result
	select {
	case active = <-activeDone:
	case <-time.After(time.Second):
		close(allowReleasePanic)
		t.Fatal("active waiter was blocked by detached cache release")
	}
	if active.err != nil || active.release == nil {
		close(allowReleasePanic)
		t.Fatalf("active waiter result: release=%v err=%v, want independent lease", active.release != nil, active.err)
	}

	close(allowReleasePanic)
	select {
	case recovered := <-producerPanic:
		if recovered != "evicted cache lease release panic" {
			active.release()
			t.Fatalf("producer panic = %v, want eviction release panic", recovered)
		}
	case <-time.After(5 * time.Second):
		active.release()
		t.Fatal("producer did not propagate eviction release panic")
	}
	mu.Lock()
	gotReservations, gotCacheReleases := cacheReservations, cacheReleases
	gotAdmitted, gotReleased := parserAdmitted, parserReleased
	mu.Unlock()
	if gotReservations != 2 || gotCacheReleases != [2]int{1, 0} {
		active.release()
		t.Fatalf("cache reservation/release counts = %d/%v, want 2/[1 0]", gotReservations, gotCacheReleases)
	}
	if gotReleased >= gotAdmitted {
		active.release()
		t.Fatalf("parser allocation prematurely released: admitted=%d released=%d", gotAdmitted, gotReleased)
	}
	if err := resolver.Close(); err != nil {
		active.release()
		t.Fatalf("Close: %v", err)
	}
	mu.Lock()
	gotReleased = parserReleased
	gotCacheReleases = cacheReleases
	mu.Unlock()
	if gotReleased >= gotAdmitted {
		active.release()
		t.Fatalf("Close released parser allocation with active waiter: admitted=%d released=%d", gotAdmitted, gotReleased)
	}
	if gotCacheReleases != [2]int{1, 1} {
		active.release()
		t.Fatalf("cache releases after Close = %v, want [1 1]", gotCacheReleases)
	}
	active.release()
	active.release()
	mu.Lock()
	gotAdmitted, gotReleased = parserAdmitted, parserReleased
	mu.Unlock()
	if gotAdmitted != gotReleased {
		t.Fatalf("parser allocations after active waiter release = admitted %d released %d", gotAdmitted, gotReleased)
	}
}
