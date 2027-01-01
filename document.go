package pdf

import (
	"fmt"
	"io"
	"os"
	"sync"
)

// Document is a lifecycle-managed handle to a PDF source. Open creates a
// source-only handle; OpenPDF additionally initializes the PDF object model
// and page geometry.
type Document struct {
	mu       sync.RWMutex
	source   io.ReaderAt
	size     int64
	closer   io.Closer
	closed    bool
	closing   bool
	closeDone chan struct{}
	budget    *Budget
	mode     ParseMode
	pdfState *pdfState
}

// Open opens a random-access PDF source without reading the entire file.
// The source must remain valid until Document.Close.
func Open(r io.ReaderAt, size int64, opts OpenOptions) (*Document, error) {
	if r == nil {
		return nil, wrapError(ErrInvalidInput, "open", "Open", fmt.Errorf("nil ReaderAt"))
	}
	if size < 0 {
		return nil, wrapError(ErrInvalidInput, "open", "Open", fmt.Errorf("negative source size"))
	}
	limits := opts.Limits.normalized()
	if size > limits.MaxFileBytes {
		return nil, &Error{
			Code: ErrResourceLimit, Stage: "open", Op: "Open",
			Offset: -1, Object: -1, Page: -1,
			Err: fmt.Errorf("file size %d exceeds limit %d", size, limits.MaxFileBytes),
		}
	}
	if opts.Context != nil {
		select {
		case <-opts.Context.Done():
			return nil, opts.Context.Err()
		default:
		}
	}
	return &Document{
		source: r, size: size, budget: NewBudget(limits), mode: opts.Mode,
	}, nil
}

// OpenFile opens a file using random access. The returned Document owns the file.
func OpenFile(path string, opts OpenOptions) (*Document, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, wrapError(ErrIO, "open", "OpenFile", err)
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, wrapError(ErrIO, "stat", "OpenFile", err)
	}
	doc, err := Open(f, st.Size(), opts)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	doc.closer = f
	return doc, nil
}

// nilDocumentError provides the consistent public-API error for a nil receiver.
func nilDocumentError(stage, op string) error {
	return wrapError(ErrInvalidInput, stage, op, fmt.Errorf("nil document"))
}

// Size returns the source size in bytes.
func (d *Document) Size() int64 {
	if d == nil {
		return 0
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.size
}

// Budget returns the document's resource accounting for diagnostics and extensions.
// It returns nil when called on a nil Document.
func (d *Document) Budget() *Budget {
	if d == nil {
		return nil
	}
	return d.budget
}

// Close releases resources owned by the document. It is safe to call repeatedly.
func (d *Document) Close() error {
	if d == nil {
		return wrapError(ErrInvalidInput, "document", "Document.Close", fmt.Errorf("nil document"))
	}

	d.mu.Lock()
	if d.closed {
		done := d.closeDone
		if d.closing {
			d.mu.Unlock()
			<-done
			return nil
		}
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	d.closing = true
	d.closeDone = make(chan struct{})
	done := d.closeDone
	state := d.pdfState
	closer := d.closer
	// Detach document-owned references before invoking cleanup callbacks. The
	// exclusive lock has drained admitted operations; callbacks must not run
	// under the lifecycle lock because an owned closer may call back into a
	// public Document method and otherwise deadlock trying to acquire its lock.
	d.pdfState = nil
	d.source = nil
	d.closer = nil
	d.mu.Unlock()

	defer func() {
		d.mu.Lock()
		d.closing = false
		close(done)
		d.mu.Unlock()
	}()

	var resolverPanic any
	if state != nil && state.objects != nil {
		func() {
			defer func() { resolverPanic = recover() }()
			_ = state.objects.Close()
		}()
	}
	var closeErr error
	var closerPanic any
	if closer != nil {
		func() {
			defer func() { closerPanic = recover() }()
			closeErr = closer.Close()
		}()
	}
	if resolverPanic != nil {
		panic(resolverPanic)
	}
	if closerPanic != nil {
		panic(closerPanic)
	}
	if closeErr != nil {
		return wrapError(ErrIO, "close", "Document.Close", closeErr)
	}
	return nil
}
// ReadAt performs a bounded random-access read from the underlying source.
func (d *Document) ReadAt(p []byte, off int64) (int, error) {
	if d == nil {
		return 0, wrapError(ErrInvalidInput, "io", "ReadAt", fmt.Errorf("nil document"))
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		return 0, &Error{
			Code: ErrClosed, Stage: "io", Op: "ReadAt",
			Offset: off, Object: -1, Page: -1,
		}
	}
	if off < 0 || off > d.size {
		return 0, wrapError(ErrInvalidInput, "io", "ReadAt", fmt.Errorf("offset out of range"))
	}

	// io.ReaderAt requires a zero-length read to succeed without consulting
	// the underlying ReaderAt, including when off is exactly at EOF.
	if len(p) == 0 {
		return 0, nil
	}

	requested := len(p)
	available := d.size - off
	shortAtEOF := int64(requested) > available
	if shortAtEOF {
		p = p[:available]
	}
	n, err := d.source.ReadAt(p, off)
	if err != nil && err != io.EOF {
		return n, wrapError(ErrIO, "io", "ReadAt", err)
	}
	if shortAtEOF && n == len(p) {
		return n, io.EOF
	}
	if n < len(p) && err == nil {
		return n, io.EOF
	}
	return n, err
}
