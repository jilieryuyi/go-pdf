package pdf

import (
	"bytes"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func TestDocumentNilReceiverMethods(t *testing.T) {
	var doc *Document

	if got := doc.Size(); got != 0 {
		t.Fatalf("nil document size = %d, want 0", got)
	}
	if got := doc.Budget(); got != nil {
		t.Fatalf("nil document budget = %v, want nil", got)
	}
	if err := doc.Close(); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("nil document close error = %v, want ErrInvalidInput", err)
	}
	if n, err := doc.ReadAt(make([]byte, 1), 0); n != 0 || !IsCode(err, ErrInvalidInput) {
		t.Fatalf("nil document ReadAt = (%d, %v), want (0, ErrInvalidInput)", n, err)
	}
}

func TestOpenUsesRandomAccessSource(t *testing.T) {
	src := bytes.NewReader([]byte("%PDF-1.7 sample"))
	doc, err := Open(src, int64(src.Len()), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	buf := make([]byte, 5)
	n, err := doc.ReadAt(buf, 0)
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if n != 5 || string(buf) != "%PDF-" {
		t.Fatalf("unexpected read: n=%d data=%q", n, buf)
	}
}

func TestDocumentClose(t *testing.T) {
	src := bytes.NewReader([]byte("data"))
	doc, err := Open(src, 4, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := doc.ReadAt(make([]byte, 1), 0); !IsCode(err, ErrClosed) {
		t.Fatalf("expected closed error, got %v", err)
	}
}

func TestReadAtPastEOFReturnsEOF(t *testing.T) {
	doc, err := Open(bytes.NewReader([]byte("abc")), 3, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	buf := make([]byte, 5)
	n, err := doc.ReadAt(buf, 0)
	if n != 3 || err != io.EOF {
		t.Fatalf("expected partial read with EOF, got n=%d err=%v", n, err)
	}
}

func TestDocumentReadAtValidatesOffsetsAndEmptyReads(t *testing.T) {
	doc, err := Open(bytes.NewReader([]byte("abc")), 3, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	if n, err := doc.ReadAt(nil, 3); n != 0 || err != nil {
		t.Fatalf("empty read at EOF = (%d, %v), want (0, nil)", n, err)
	}
	for _, off := range []int64{-1, 4} {
		if _, err := doc.ReadAt(make([]byte, 1), off); !IsCode(err, ErrInvalidInput) {
			t.Errorf("ReadAt offset %d error = %v, want ErrInvalidInput", off, err)
		}
	}
}

type blockingReaderAt struct {
	data    []byte
	entered chan struct{}
	release chan struct{}
}

func (r *blockingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	close(r.entered)
	<-r.release
	return bytes.NewReader(r.data).ReadAt(p, off)
}

func TestDocumentCloseWaitsForActiveRead(t *testing.T) {
	source := &blockingReaderAt{
		data:    []byte("data"),
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	doc, err := Open(source, int64(len(source.data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}

	readDone := make(chan error, 1)
	go func() {
		_, err := doc.ReadAt(make([]byte, 4), 0)
		readDone <- err
	}()
	<-source.entered

	closeDone := make(chan error, 1)
	go func() { closeDone <- doc.Close() }()
	select {
	case err := <-closeDone:
		t.Fatalf("Document.Close returned before active ReadAt completed: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	close(source.release)
	if err := <-readDone; err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if err := <-closeDone; err != nil {
		t.Fatalf("Document.Close: %v", err)
	}
	if doc.source != nil {
		t.Fatal("Document.Close retained source after active read drained")
	}
}

type blockingCloser struct {
	entered chan struct{}
	release chan struct{}
	mu      sync.Mutex
	calls   int
}

func (c *blockingCloser) Close() error {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	close(c.entered)
	<-c.release
	return nil
}

func (c *blockingCloser) closeCalls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func TestDocumentConcurrentCloseWaitsForFirstCloser(t *testing.T) {
	data := minimalPDFForOpenTest()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	closer := &blockingCloser{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	releaseCloser := func() {
		select {
		case <-closer.release:
		default:
			close(closer.release)
		}
	}
	defer releaseCloser()
	doc.closer = closer

	firstDone := make(chan error, 1)
	go func() { firstDone <- doc.Close() }()
	select {
	case <-closer.entered:
	case <-time.After(time.Second):
		t.Fatal("first Document.Close did not enter the owned closer")
	}

	secondDone := make(chan error, 1)
	go func() { secondDone <- doc.Close() }()
	select {
	case err := <-secondDone:
		t.Fatalf("concurrent Document.Close returned before first closer completed: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	releaseCloser()
	if err := <-firstDone; err != nil {
		t.Fatalf("first Document.Close: %v", err)
	}
	if err := <-secondDone; err != nil {
		t.Fatalf("second Document.Close: %v", err)
	}
	if got := closer.closeCalls(); got != 1 {
		t.Fatalf("owned closer calls = %d, want 1", got)
	}
	if doc.pdfState != nil || doc.source != nil || doc.closer != nil {
		t.Fatal("Document.Close retained parsed state, source, or closer")
	}
	if got := doc.Budget().Used("cache_bytes"); got != 0 {
		t.Fatalf("cache budget after concurrent Close = %d, want 0", got)
	}
}

type failingCloser struct {
	err   error
	calls int
}

func (c *failingCloser) Close() error {
	c.calls++
	return c.err
}

func TestDocumentClosePropagatesCloserErrorAfterReleasingState(t *testing.T) {
	data := minimalPDFForOpenTest()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if used := doc.Budget().Used("cache_bytes"); used <= 0 {
		t.Fatalf("cache budget before Close = %d, want retained resolver cache", used)
	}

	closeErr := errors.New("underlying close failure")
	closer := &failingCloser{err: closeErr}
	doc.closer = closer

	err = doc.Close()
	if !IsCode(err, ErrIO) {
		t.Fatalf("Document.Close error = %v, want ErrIO", err)
	}
	if !errors.Is(err, closeErr) {
		t.Fatalf("Document.Close error = %v, want underlying close error", err)
	}
	if closer.calls != 1 {
		t.Fatalf("owned closer calls = %d, want 1", closer.calls)
	}
	if doc.pdfState != nil || doc.source != nil || doc.closer != nil {
		t.Fatal("Document.Close retained parsed state, source, or closer after close error")
	}
	if used := doc.Budget().Used("cache_bytes"); used != 0 {
		t.Fatalf("cache budget after Close error = %d, want 0", used)
	}
	if err := doc.Close(); err != nil {
		t.Fatalf("idempotent second Close = %v, want nil", err)
	}
	if closer.calls != 1 {
		t.Fatalf("owned closer calls after second Close = %d, want 1", closer.calls)
	}
}

func TestDocumentCloseClosesOwnedSourceAfterResolverReleasePanic(t *testing.T) {
	data := minimalPDFForOpenTest()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.pdfState.objects.Close(); err != nil {
		t.Fatalf("close initial resolver: %v", err)
	}

	objectData := []byte("1 0 obj null endobj")
	resolver, err := syntax.NewObjectResolver(bytes.NewReader(objectData), int64(len(objectData)), syntax.XRefTable{
		Entries: map[uint32]syntax.XRefEntry{
			1: {Kind: syntax.XRefInUse, Offset: 0},
		},
	}, syntax.ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			return func() { panic("cache lease release panic") }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(syntax.Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("resolve cached object: %v", err)
	}
	doc.pdfState.objects = resolver

	closer := &failingCloser{}
	doc.closer = closer
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_ = doc.Close()
	}()
	if recovered != "cache lease release panic" {
		t.Fatalf("Document.Close panic = %v, want cache lease release panic", recovered)
	}
	if closer.calls != 1 {
		t.Fatalf("owned closer calls after resolver release panic = %d, want 1", closer.calls)
	}
	if doc.pdfState != nil || doc.source != nil || doc.closer != nil {
		t.Fatal("Document.Close retained parsed state, source, or closer after resolver release panic")
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("resolver cache after release panic = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	if err := doc.Close(); err != nil {
		t.Fatalf("repeated Close after resolver release panic: %v", err)
	}
	if closer.calls != 1 {
		t.Fatalf("owned closer calls after repeated Close = %d, want 1", closer.calls)
	}
}

type panickingCloser struct {
	panicValue any
	calls      int
}

func (c *panickingCloser) Close() error {
	c.calls++
	panic(c.panicValue)
}

func TestDocumentClosePreservesResolverPanicWhenOwnedCloserAlsoPanics(t *testing.T) {
	data := minimalPDFForOpenTest()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.pdfState.objects.Close(); err != nil {
		t.Fatalf("close initial resolver: %v", err)
	}

	objectData := []byte("1 0 obj null endobj")
	resolver, err := syntax.NewObjectResolver(bytes.NewReader(objectData), int64(len(objectData)), syntax.XRefTable{
		Entries: map[uint32]syntax.XRefEntry{
			1: {Kind: syntax.XRefInUse, Offset: 0},
		},
	}, syntax.ResolverOptions{
		ReserveCachedBytes: func(int64) (func(), error) {
			return func() { panic("resolver release panic") }, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(syntax.Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("resolve cached object: %v", err)
	}
	doc.pdfState.objects = resolver

	closer := &panickingCloser{panicValue: "source close panic"}
	doc.closer = closer
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_ = doc.Close()
	}()
	if recovered != "resolver release panic" {
		t.Fatalf("Document.Close panic = %v, want original resolver release panic", recovered)
	}
	if closer.calls != 1 {
		t.Fatalf("owned closer calls = %d, want 1", closer.calls)
	}
	if doc.pdfState != nil || doc.source != nil || doc.closer != nil {
		t.Fatal("Document.Close retained parsed state, source, or closer after cleanup panics")
	}
	if resolver.CachedObjects() != 0 || resolver.CachedBytes() != 0 {
		t.Fatalf("resolver cache after release panic = (%d objects, %d bytes), want empty", resolver.CachedObjects(), resolver.CachedBytes())
	}
	if err := doc.Close(); err != nil {
		t.Fatalf("repeated Close after cleanup panics: %v", err)
	}
	if closer.calls != 1 {
		t.Fatalf("owned closer calls after repeated Close = %d, want 1", closer.calls)
	}
}

func TestDocumentClosePropagatesOwnedCloserPanicAfterCleanup(t *testing.T) {
	data := minimalPDFForOpenTest()
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	closer := &panickingCloser{panicValue: "source close panic"}
	doc.closer = closer

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_ = doc.Close()
	}()
	if recovered != "source close panic" {
		t.Fatalf("Document.Close panic = %v, want source close panic", recovered)
	}
	if closer.calls != 1 {
		t.Fatalf("owned closer calls = %d, want 1", closer.calls)
	}
	if doc.pdfState != nil || doc.source != nil || doc.closer != nil {
		t.Fatal("Document.Close retained parsed state, source, or closer after closer panic")
	}
	if err := doc.Close(); err != nil {
		t.Fatalf("repeated Close after closer panic: %v", err)
	}
	if closer.calls != 1 {
		t.Fatalf("owned closer calls after repeated Close = %d, want 1", closer.calls)
	}
}

type reentrantReadCloser struct {
	doc     *Document
	readErr error
	calls   int
}

func (c *reentrantReadCloser) Close() error {
	c.calls++
	_, c.readErr = c.doc.ReadAt(make([]byte, 1), 0)
	return nil
}

func TestDocumentCloseAllowsOwnedCloserToCallDocumentMethods(t *testing.T) {
	doc, err := Open(bytes.NewReader([]byte("data")), 4, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	closer := &reentrantReadCloser{doc: doc}
	doc.closer = closer

	if err := doc.Close(); err != nil {
		t.Fatalf("Document.Close: %v", err)
	}
	if closer.calls != 1 {
		t.Fatalf("owned closer calls = %d, want 1", closer.calls)
	}
	if !IsCode(closer.readErr, ErrClosed) {
		t.Fatalf("ReadAt from owned closer = %v, want ErrClosed", closer.readErr)
	}
}

type blockingPanickingCloser struct {
	entered chan struct{}
	release chan struct{}
	calls   int
}

func (c *blockingPanickingCloser) Close() error {
	c.calls++
	close(c.entered)
	<-c.release
	panic("blocked source close panic")
}

func TestDocumentConcurrentCloseWaitsForCloserPanic(t *testing.T) {
	doc, err := Open(bytes.NewReader([]byte("data")), 4, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	closer := &blockingPanickingCloser{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	doc.closer = closer

	firstDone := make(chan any, 1)
	go func() {
		defer func() { firstDone <- recover() }()
		_ = doc.Close()
	}()
	select {
	case <-closer.entered:
	case <-time.After(time.Second):
		t.Fatal("first Document.Close did not enter the owned closer")
	}

	const waiterCount = 3
	waitersStarted := make(chan struct{}, waiterCount)
	waitersDone := make(chan error, waiterCount)
	for i := 0; i < waiterCount; i++ {
		go func() {
			waitersStarted <- struct{}{}
			waitersDone <- doc.Close()
		}()
	}
	for i := 0; i < waiterCount; i++ {
		<-waitersStarted
	}
	select {
	case err := <-waitersDone:
		t.Fatalf("concurrent Document.Close returned before panicking closer completed: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	close(closer.release)
	if recovered := <-firstDone; recovered != "blocked source close panic" {
		t.Fatalf("first Document.Close panic = %v, want blocked source close panic", recovered)
	}
	for i := 0; i < waiterCount; i++ {
		if err := <-waitersDone; err != nil {
			t.Fatalf("concurrent Document.Close waiter %d after first panic = %v, want nil", i, err)
		}
	}
	if closer.calls != 1 {
		t.Fatalf("owned closer calls = %d, want 1", closer.calls)
	}
	if doc.pdfState != nil || doc.source != nil || doc.closer != nil {
		t.Fatal("Document.Close retained parsed state, source, or closer after panic")
	}
}
