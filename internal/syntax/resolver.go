package syntax

import (
	"fmt"
	"io"
	"math"
	"sync"
)

// ResolverOptions bounds the bytes read for one indirect object and the
// number of parsed objects retained in the in-memory cache.
type ResolverOptions struct {
	Parser ParserOptions
	MaxObjectBytes int64
	MaxCachedObjects int
}

// ObjectResolver resolves indirect references using a previously parsed XRef.
type ObjectResolver struct {
	mu sync.Mutex
	source io.ReaderAt
	size int64
	xref XRefTable
	opts ResolverOptions
	cache map[Reference]IndirectObject
}

// NewObjectResolver creates a bounded random-access resolver. The source must
// remain valid for the lifetime of the resolver.
func NewObjectResolver(source io.ReaderAt, size int64, xref XRefTable, opts ResolverOptions) (*ObjectResolver, error) {
	if source == nil || size <= 0 { return nil, fmt.Errorf("invalid object resolver source") }
	if opts.MaxObjectBytes <= 0 { opts.MaxObjectBytes = 16 << 20 }
	if opts.MaxObjectBytes > int64(^uint(0)>>1) { opts.MaxObjectBytes = int64(^uint(0)>>1) }
	if opts.MaxCachedObjects <= 0 { opts.MaxCachedObjects = 4096 }
	entries := make(map[uint32]XRefEntry, len(xref.Entries))
	for number, entry := range xref.Entries { entries[number] = entry }
	xref.Entries = entries
	return &ObjectResolver{
		source: source, size: size, xref: xref, opts: opts,
		cache: make(map[Reference]IndirectObject),
	}, nil
}

// Resolve reads, parses, and identity-checks one indirect object. Results are
// cached by object number and generation; cache growth is bounded. Returned
// values (including Stream.Data) must be treated as read-only.
func (r *ObjectResolver) Resolve(ref Reference) (IndirectObject, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cached, ok := r.cache[ref]; ok { return cached, nil }
	entry, ok := r.xref.Entries[ref.ObjectNumber]
	if !ok { return IndirectObject{}, fmt.Errorf("object %d is absent from xref", ref.ObjectNumber) }
	if entry.Kind != XRefInUse { return IndirectObject{}, fmt.Errorf("object %d is free in xref", ref.ObjectNumber) }
	if entry.Generation != ref.Generation {
		return IndirectObject{}, fmt.Errorf("object %d generation mismatch: xref=%d reference=%d", ref.ObjectNumber, entry.Generation, ref.Generation)
	}
	if entry.Offset >= uint64(r.size) || entry.Offset > math.MaxInt64 || entry.Offset > uint64(^uint(0)>>1) {
		return IndirectObject{}, fmt.Errorf("object %d offset %d is outside file", ref.ObjectNumber, entry.Offset)
	}
	remaining := r.size - int64(entry.Offset)
	readSize := r.opts.MaxObjectBytes
	if remaining < readSize { readSize = remaining }
	if readSize <= 0 { return IndirectObject{}, io.ErrUnexpectedEOF }
	data := make([]byte, int(readSize))
	n, err := r.source.ReadAt(data, int64(entry.Offset))
	if err != nil && err != io.EOF { return IndirectObject{}, fmt.Errorf("read object %d: %w", ref.ObjectNumber, err) }
	if n == 0 { return IndirectObject{}, io.ErrUnexpectedEOF }
	data = data[:n]
	object, err := ParseIndirectObjectPrefix(data, r.opts.Parser)
	if err != nil { return IndirectObject{}, fmt.Errorf("parse object %d at offset %d: %w", ref.ObjectNumber, entry.Offset, err) }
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
	if len(r.cache) < r.opts.MaxCachedObjects { r.cache[ref] = object }
	return object, nil
}

// CachedObjects reports the current number of retained parsed objects.
func (r *ObjectResolver) CachedObjects() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.cache)
}
