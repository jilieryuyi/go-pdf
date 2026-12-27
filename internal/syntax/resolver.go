package syntax

import (
	"container/list"
	"fmt"
	"io"
	"math"
	"sync"
)

// ResolverOptions bounds the bytes read for one indirect object and the
// number and estimated retained size of parsed objects in the cache.
type ResolverOptions struct {
	Parser           ParserOptions
	MaxObjectBytes   int64
	MaxCachedObjects int
	MaxCachedBytes   int64
}

type cachedObject struct {
	ref    Reference
	object IndirectObject
	size   int64
}

// ObjectResolver resolves indirect references using a previously parsed XRef.
type ObjectResolver struct {
	mu         sync.Mutex
	source     io.ReaderAt
	size       int64
	xref       XRefTable
	opts       ResolverOptions
	cache      map[Reference]*list.Element
	lru        *list.List
	cacheBytes int64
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
	if opts.MaxCachedObjects <= 0 {
		opts.MaxCachedObjects = 4096
	}
	if opts.MaxCachedBytes <= 0 {
		opts.MaxCachedBytes = 64 << 20
	}
	entries := make(map[uint32]XRefEntry, len(xref.Entries))
	for number, entry := range xref.Entries {
		entries[number] = entry
	}
	xref.Entries = entries
	return &ObjectResolver{
		source: source, size: size, xref: xref, opts: opts,
		cache: make(map[Reference]*list.Element),
		lru:   list.New(),
	}, nil
}

// Resolve reads, parses, and identity-checks one indirect object. Results are
// cached by object number and generation. The cache uses LRU eviction and
// enforces both object-count and estimated retained-byte limits. Returned
// values (including Stream.Data) must be treated as read-only.
func (r *ObjectResolver) Resolve(ref Reference) (IndirectObject, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if element, ok := r.cache[ref]; ok {
		r.lru.MoveToFront(element)
		return element.Value.(cachedObject).object, nil
	}
	entry, ok := r.xref.Entries[ref.ObjectNumber]
	if !ok {
		return IndirectObject{}, fmt.Errorf("object %d is absent from xref", ref.ObjectNumber)
	}
	if entry.Kind != XRefInUse {
		return IndirectObject{}, fmt.Errorf("object %d is free in xref", ref.ObjectNumber)
	}
	if entry.Generation != ref.Generation {
		return IndirectObject{}, fmt.Errorf("object %d generation mismatch: xref=%d reference=%d", ref.ObjectNumber, entry.Generation, ref.Generation)
	}
	if entry.Offset >= uint64(r.size) || entry.Offset > math.MaxInt64 || entry.Offset > uint64(^uint(0)>>1) {
		return IndirectObject{}, fmt.Errorf("object %d offset %d is outside file", ref.ObjectNumber, entry.Offset)
	}
	remaining := r.size - int64(entry.Offset)
	readSize := r.opts.MaxObjectBytes
	if remaining < readSize {
		readSize = remaining
	}
	if readSize <= 0 {
		return IndirectObject{}, io.ErrUnexpectedEOF
	}
	data := make([]byte, int(readSize))
	n, err := r.source.ReadAt(data, int64(entry.Offset))
	if err != nil && err != io.EOF {
		return IndirectObject{}, fmt.Errorf("read object %d: %w", ref.ObjectNumber, err)
	}
	if n == 0 {
		return IndirectObject{}, io.ErrUnexpectedEOF
	}
	data = data[:n]
	object, err := ParseIndirectObjectPrefix(data, r.opts.Parser)
	if err != nil {
		return IndirectObject{}, fmt.Errorf("parse object %d at offset %d: %w", ref.ObjectNumber, entry.Offset, err)
	}
	if object.ObjectNumber != ref.ObjectNumber || object.Generation != ref.Generation {
		return IndirectObject{}, fmt.Errorf("object identity mismatch at offset %d: xref=%d %d, body=%d %d", entry.Offset, ref.ObjectNumber, ref.Generation, object.ObjectNumber, object.Generation)
	}
	if uint64(object.End) > uint64(n) {
		return IndirectObject{}, fmt.Errorf("object %d parsed range exceeds read window", ref.ObjectNumber)
	}
	base := int(entry.Offset)
	maxInt := int(^uint(0) >> 1)
	if object.Offset > maxInt-base || object.End > maxInt-base {
		return IndirectObject{}, fmt.Errorf("object %d source range exceeds platform integer range", ref.ObjectNumber)
	}
	object.Offset += base
	object.End += base
	r.cacheObject(ref, object)
	return object, nil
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
	size := int64(64) // indirect-object and cache-entry bookkeeping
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
