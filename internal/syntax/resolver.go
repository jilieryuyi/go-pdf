package syntax

import (
	"container/list"
	"context"
	"fmt"
	"io"
	"math"
	"sync"
)

const maxConcurrentSourceReads = 1024

// ResolverOptions bounds per-object reads and the number and estimated
// retained size of parsed objects in the cache.
type ResolverOptions struct {
	Parser                      ParserOptions
	InitialReadBytes            int64
	MaxObjectBytes              int64
	MaxCachedObjects            int
	MaxCachedBytes              int64
	MaxObjectStreamObjects      int
	MaxDecodedObjectStreamBytes int64
	// MaxConcurrentReads bounds simultaneous source ReaderAt calls. Values <= 0 use 64;
	// values above maxConcurrentSourceReads are rejected to prevent oversized semaphore allocation.
	MaxConcurrentReads int
}

type cachedObject struct {
	ref    Reference
	object IndirectObject
	size   int64
}

type resolveCall struct {
	done chan struct{}
	object IndirectObject
	err error
}

// ObjectResolver resolves indirect references using a previously parsed XRef.
type ObjectResolver struct {
	mu         sync.Mutex
	source     io.ReaderAt
	size       int64
	xref       XRefTable
	opts       ResolverOptions
	cache      map[Reference]*list.Element
	inflight   map[Reference]*resolveCall
	lru        *list.List
	cacheBytes int64
	readSlots  chan struct{}
}

// NewObjectResolver creates a bounded random-access resolver. The source must
// remain valid for the lifetime of the resolver.
func NewObjectResolver(source io.ReaderAt, size int64, xref XRefTable, opts ResolverOptions) (*ObjectResolver, error) {
	if source == nil || size <= 0 {
		return nil, fmt.Errorf("invalid object resolver source")
	}
	if opts.MaxObjectBytes <= 0 {
		opts.MaxObjectBytes = 16 << 20
	}
	if opts.MaxObjectBytes > int64(^uint(0)>>1) {
		opts.MaxObjectBytes = int64(^uint(0) >> 1)
	}
	if opts.InitialReadBytes <= 0 {
		opts.InitialReadBytes = 4 << 10
	}
	if opts.InitialReadBytes > opts.MaxObjectBytes {
		opts.InitialReadBytes = opts.MaxObjectBytes
	}
	if opts.MaxCachedObjects <= 0 {
		opts.MaxCachedObjects = 4096
	}
	if opts.MaxCachedBytes <= 0 {
		opts.MaxCachedBytes = 64 << 20
	}
	if opts.MaxConcurrentReads <= 0 {
		opts.MaxConcurrentReads = 64
	}
	if opts.MaxConcurrentReads > maxConcurrentSourceReads {
		return nil, fmt.Errorf("maximum concurrent source reads %d exceeds hard limit %d", opts.MaxConcurrentReads, maxConcurrentSourceReads)
	}
	entries := make(map[uint32]XRefEntry, len(xref.Entries))
	for number, entry := range xref.Entries {
		entries[number] = entry
	}
	xref.Entries = entries
	return &ObjectResolver{
		source: source, size: size, xref: xref, opts: opts,
		cache:    make(map[Reference]*list.Element),
		inflight: make(map[Reference]*resolveCall),
		lru:      list.New(),
		readSlots: make(chan struct{}, opts.MaxConcurrentReads),
	}, nil
}

// Resolve reads, parses, and identity-checks one indirect object. It starts
// with InitialReadBytes and doubles the ReaderAt window only when the parser
// needs more input. Every attempt is bounded by MaxObjectBytes and EOF. Results
// are cached by object number and generation using count- and byte-bounded LRU.
// Returned values (including Stream.Data) must be treated as read-only.
func (r *ObjectResolver) Resolve(ref Reference) (IndirectObject, error) {
	return r.ResolveContext(context.Background(), ref)
}

// ResolveContext resolves one indirect object and observes cancellation while
// waiting for concurrent work and between bounded read/parse attempts. A
// synchronous ReaderAt call already in progress cannot be interrupted.
func (r *ObjectResolver) ResolveContext(ctx context.Context, ref Reference) (IndirectObject, error) {
	if ctx == nil {
		return IndirectObject{}, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return IndirectObject{}, err
	}
	r.mu.Lock()
	if err := ctx.Err(); err != nil {
		r.mu.Unlock()
		return IndirectObject{}, err
	}
	if element, ok := r.cache[ref]; ok {
		r.lru.MoveToFront(element)
		object := element.Value.(cachedObject).object
		r.mu.Unlock()
		return object, nil
	}
	if call, ok := r.inflight[ref]; ok {
		r.mu.Unlock()
		select {
		case <-ctx.Done():
			return IndirectObject{}, ctx.Err()
		case <-call.done:
			if err := ctx.Err(); err != nil {
				return IndirectObject{}, err
			}
			return call.object, call.err
		}
	}
	call := &resolveCall{done: make(chan struct{})}
	r.inflight[ref] = call
	r.mu.Unlock()

	var object IndirectObject
	var resolveErr error
	entry, ok := r.xref.Entries[ref.ObjectNumber]
	switch {
	case !ok:
		resolveErr = fmt.Errorf("object %d is absent from xref", ref.ObjectNumber)
	case entry.Kind == XRefCompressed:
		if ref.Generation != 0 {
			resolveErr = fmt.Errorf("compressed object %d must have generation zero", ref.ObjectNumber)
		} else {
			object, resolveErr = r.readCompressedObject(ctx, ref, entry)
		}
	case entry.Kind != XRefInUse:
		resolveErr = fmt.Errorf("object %d is free in xref", ref.ObjectNumber)
	case entry.Generation != ref.Generation:
		resolveErr = fmt.Errorf("object %d generation mismatch: xref=%d reference=%d", ref.ObjectNumber, entry.Generation, ref.Generation)
	case entry.Offset >= uint64(r.size) || entry.Offset > math.MaxInt64 || entry.Offset > uint64(^uint(0)>>1):
		resolveErr = fmt.Errorf("object %d offset %d is outside file", ref.ObjectNumber, entry.Offset)
	default:
		object, resolveErr = r.readObject(ctx, ref, entry.Offset)
	}

	r.mu.Lock()
	// Recheck while holding the cache lock so cancellation cannot race with
	// publishing a newly resolved object into the shared cache.
	if err := ctx.Err(); err != nil {
		object = IndirectObject{}
		resolveErr = err
	}
	if resolveErr == nil {
		if element, ok := r.cache[ref]; ok {
			r.lru.MoveToFront(element)
			object = element.Value.(cachedObject).object
		} else {
			r.cacheObject(ref, object)
		}
	}
	call.object = object
	call.err = resolveErr
	delete(r.inflight, ref)
	close(call.done)
	r.mu.Unlock()
	return object, resolveErr
}

// readAtContext limits simultaneous source reads and lets queued callers cancel.
func (r *ObjectResolver) readAtContext(ctx context.Context, data []byte, offset int64) (int, error) {
	select {
	case r.readSlots <- struct{}{}:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	defer func() { <-r.readSlots }()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.source.ReadAt(data, offset)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return n, ctxErr
	}
	return n, err
}

func (r *ObjectResolver) readObject(ctx context.Context, ref Reference, offset uint64) (IndirectObject, error) {
	window := r.opts.InitialReadBytes
	for {
		if err := ctx.Err(); err != nil {
			return IndirectObject{}, err
		}
		data := make([]byte, int(window))
		n, readErr := r.readAtContext(ctx, data, int64(offset))
		if err := ctx.Err(); err != nil {
			return IndirectObject{}, err
		}
		if readErr != nil && readErr != io.EOF {
			return IndirectObject{}, fmt.Errorf("read object %d: %w", ref.ObjectNumber, readErr)
		}
		if n == 0 {
			return IndirectObject{}, io.ErrUnexpectedEOF
		}
		data = data[:n]

		object, parseErr := ParseIndirectObjectPrefixWithLengthResolver(data, r.opts.Parser, func(ref Reference) (Number, error) {
				return r.resolveStreamLengthContext(ctx, ref)
			})
		if parseErr == nil {
			if object.ObjectNumber != ref.ObjectNumber || object.Generation != ref.Generation {
				return IndirectObject{}, fmt.Errorf("object identity mismatch at offset %d: xref=%d %d, body=%d %d", offset, ref.ObjectNumber, ref.Generation, object.ObjectNumber, object.Generation)
			}
			if uint64(object.End) > uint64(n) {
				return IndirectObject{}, fmt.Errorf("object %d parsed range exceeds read window", ref.ObjectNumber)
			}
			base := int(offset)
			maxInt := int(^uint(0) >> 1)
			if object.Offset > maxInt-base || object.End > maxInt-base {
				return IndirectObject{}, fmt.Errorf("object %d source range exceeds platform integer range", ref.ObjectNumber)
			}
			if stream, ok := object.Value.(Stream); ok {
				if stream.DataOffset < 0 || stream.DataOffset > n || stream.DataOffset > maxInt-base {
					return IndirectObject{}, fmt.Errorf("object %d stream data offset exceeds source range", ref.ObjectNumber)
				}
				stream.DataOffset += base
				object.Value = stream
			}
			object.Offset += base
			object.End += base
			return object, nil
		}

		// A short ReaderAt read accompanied by EOF means the backing source
		// ended before its declared size; retrying with a larger window cannot
		// recover the missing bytes.
		if n < int(window) && readErr == io.EOF {
			return IndirectObject{}, fmt.Errorf("parse object %d at offset %d: %w", ref.ObjectNumber, offset, parseErr)
		}
		if window >= r.opts.MaxObjectBytes {
			return IndirectObject{}, fmt.Errorf("parse object %d at offset %d within %d-byte limit: %w", ref.ObjectNumber, offset, window, parseErr)
		}

		next := window * 2
		if next < window || next > r.opts.MaxObjectBytes {
			next = r.opts.MaxObjectBytes
		}
		if next <= window {
			return IndirectObject{}, fmt.Errorf("parse object %d at offset %d: %w", ref.ObjectNumber, offset, parseErr)
		}
		window = next
	}
}

// resolveStreamLength performs a bounded, non-recursive lookup for an indirect
// stream length. The target must be a numeric scalar; this avoids cyclic
// length dependencies deadlocking the per-reference in-flight resolver.
func (r *ObjectResolver) resolveStreamLength(ref Reference) (Number, error) {
	return r.resolveStreamLengthContext(context.Background(), ref)
}

func (r *ObjectResolver) resolveStreamLengthContext(ctx context.Context, ref Reference) (Number, error) {
	if ctx == nil {
		return 0, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	entry, ok := r.xref.Entries[ref.ObjectNumber]
	if !ok || entry.Kind != XRefInUse { return 0, fmt.Errorf("stream length object %d is not in use", ref.ObjectNumber) }
	if entry.Generation != ref.Generation { return 0, fmt.Errorf("stream length object %d generation mismatch", ref.ObjectNumber) }
	if entry.Offset >= uint64(r.size) || entry.Offset > math.MaxInt64 { return 0, fmt.Errorf("stream length object %d offset is outside file", ref.ObjectNumber) }
	remaining := r.size - int64(entry.Offset)
	window := r.opts.InitialReadBytes
	if window > r.opts.MaxObjectBytes { window = r.opts.MaxObjectBytes }
	if window > remaining { window = remaining }
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		data := make([]byte, int(window))
		n, readErr := r.readAtContext(ctx, data, int64(entry.Offset))
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if readErr != nil && readErr != io.EOF { return 0, fmt.Errorf("read stream length object %d: %w", ref.ObjectNumber, readErr) }
		if n == 0 { return 0, io.ErrUnexpectedEOF }
		object, parseErr := ParseIndirectObjectPrefix(data[:n], r.opts.Parser)
		if parseErr == nil {
			if object.ObjectNumber != ref.ObjectNumber || object.Generation != ref.Generation { return 0, fmt.Errorf("stream length object identity mismatch") }
			number, ok := object.Value.(Number)
			if !ok || number < 0 || math.Trunc(float64(number)) != float64(number) || float64(number) > float64(r.opts.MaxObjectBytes) { return 0, fmt.Errorf("stream length reference must resolve to an integer within %d bytes", r.opts.MaxObjectBytes) }
			return number, nil
		}
		if n < int(window) && readErr == io.EOF { return 0, fmt.Errorf("parse stream length object %d: %w", ref.ObjectNumber, parseErr) }
		if window >= r.opts.MaxObjectBytes || window >= remaining { return 0, fmt.Errorf("parse stream length object %d within %d-byte limit: %w", ref.ObjectNumber, window, parseErr) }
		next := window * 2
		if next < window || next > r.opts.MaxObjectBytes { next = r.opts.MaxObjectBytes }
		if next > remaining { next = remaining }
		if next <= window { return 0, fmt.Errorf("parse stream length object %d: %w", ref.ObjectNumber, parseErr) }
		window = next
	}
}

func (r *ObjectResolver) cacheObject(ref Reference, object IndirectObject) {
	retained := estimateIndirectObjectSize(object)
	// An entry larger than the entire cache budget is returned to the caller
	// but never retained. This avoids evicting the whole cache for one object.
	if retained > r.opts.MaxCachedBytes {
		return
	}
	for len(r.cache) >= r.opts.MaxCachedObjects || r.cacheBytes > r.opts.MaxCachedBytes-retained {
		oldest := r.lru.Back()
		if oldest == nil {
			break
		}
		cached := oldest.Value.(cachedObject)
		delete(r.cache, cached.ref)
		r.cacheBytes -= cached.size
		r.lru.Remove(oldest)
	}
	item := cachedObject{ref: ref, object: object, size: retained}
	r.cache[ref] = r.lru.PushFront(item)
	r.cacheBytes += retained
}

// CachedObjects reports the current number of retained parsed objects.
func (r *ObjectResolver) CachedObjects() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.cache)
}

// CachedBytes reports the estimated retained size of cached object values.
// It is a conservative accounting estimate, not an exact Go heap measurement.
func (r *ObjectResolver) CachedBytes() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cacheBytes
}

func estimateIndirectObjectSize(object IndirectObject) int64 {
	size := int64(64)
	switch value := object.Value.(type) {
	case Stream:
		size = addSaturated(size, estimateDictionarySize(value.Dictionary))
		size = addSaturated(size, int64(len(value.Data)))
	default:
		size = addSaturated(size, estimateObjectSize(object.Value))
	}
	return size
}

func estimateObjectSize(object Object) int64 {
	switch value := object.(type) {
	case nil, Null, Boolean, Number, Reference:
		return 16
	case Name:
		return addSaturated(24, int64(len(value)))
	case String:
		return addSaturated(24, int64(len(value)))
	case Array:
		size := addSaturated(24, saturatedMul(int64(len(value)), 16))
		for _, item := range value {
			size = addSaturated(size, estimateObjectSize(item))
		}
		return size
	case Dictionary:
		return estimateDictionarySize(value)
	case Stream:
		return addSaturated(64, addSaturated(estimateDictionarySize(value.Dictionary), int64(len(value.Data))))
	default:
		return 32
	}
}

func estimateDictionarySize(value Dictionary) int64 {
	size := addSaturated(64, saturatedMul(int64(len(value)), 32))
	for key, item := range value {
		size = addSaturated(size, int64(len(key)))
		size = addSaturated(size, estimateObjectSize(item))
	}
	return size
}

func addSaturated(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

func saturatedMul(a, b int64) int64 {
	if a <= 0 || b <= 0 {
		return 0
	}
	if a > math.MaxInt64/b {
		return math.MaxInt64
	}
	return a * b
}

// readCompressedObject resolves an object stored inside an /ObjStm.
func (r *ObjectResolver) readCompressedObject(ctx context.Context, ref Reference, entry XRefEntry) (IndirectObject, error) {
	streamEntry, ok := r.xref.Entries[entry.ObjectStream]
	if !ok || streamEntry.Kind != XRefInUse {
		return IndirectObject{}, fmt.Errorf("object stream %d is not a normal in-use object", entry.ObjectStream)
	}
	streamObject, err := r.ResolveContext(ctx, Reference{ObjectNumber: entry.ObjectStream, Generation: streamEntry.Generation})
	if err != nil {
		return IndirectObject{}, fmt.Errorf("resolve object stream %d: %w", entry.ObjectStream, err)
	}
	stream, ok := streamObject.Value.(Stream)
	if !ok {
		return IndirectObject{}, fmt.Errorf("object stream %d is not a stream", entry.ObjectStream)
	}
	value, err := parseObjectStream(stream, ref.ObjectNumber, entry.ObjectStreamIndex, ObjectStreamOptions{
		Parser:          r.opts.Parser,
		MaxObjects:      r.opts.MaxObjectStreamObjects,
		MaxDecodedBytes: r.opts.MaxDecodedObjectStreamBytes,
	})
	if err != nil {
		return IndirectObject{}, fmt.Errorf("read compressed object %d from object stream %d: %w", ref.ObjectNumber, entry.ObjectStream, err)
	}
	// Compressed members have no independent byte range in the source file.
	return IndirectObject{ObjectNumber: ref.ObjectNumber, Generation: 0, Value: value, Offset: -1, End: -1}, nil
}
