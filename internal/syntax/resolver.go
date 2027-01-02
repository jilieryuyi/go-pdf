package syntax

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"unsafe"
)

var ErrObjectResolverClosed = errors.New("object resolver is closed")

const (
	maxConcurrentSourceReads         = 1024
	maxSourceReadBudgetWaiters       = maxConcurrentSourceReads
	maxConcurrentSourceReadBytes     = int64(1 << 30)
	defaultConcurrentSourceReadBytes = int64(64 << 20)
)

// ResolverOptions bounds per-object reads and the number and estimated
// retained size of parsed objects in the cache. ReserveParserAllocationUnits
// currently follows cache ownership, not arbitrary caller retention: Resolve
// may return an object whose parser-allocation reservation is released after
// cache eviction, Close, or an uncached return. Callers must not interpret this
// callback as a lifetime tracker for values retained beyond those boundaries.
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
	// MaxConcurrentReadBytes bounds aggregate bytes allocated for simultaneous ReaderAt calls.
	// Values <= 0 use 64 MiB; values above 1 GiB are rejected.
	MaxConcurrentReadBytes int64
	// MaxConcurrentDecodedObjectStreamBytes bounds aggregate decoded /ObjStm payload memory.
	// Values <= 0 use 64 MiB; values above 1 GiB are rejected.
	MaxConcurrentDecodedObjectStreamBytes int64
	// MaxConcurrentObjectStreamHeaderBytes bounds aggregate /ObjStm header-index and bounded header-build scratch memory.
	// Values <= 0 use 64 MiB; values above 1 GiB are rejected.
	MaxConcurrentObjectStreamHeaderBytes int64
	// ReserveReadBytes optionally connects resolver-owned source-read windows
	// to a parent document budget. Its acquisition callback runs after this
	// resolver has acquired a read slot and local aggregate read-byte capacity.
	// It must not synchronously call Resolve or ResolveContext on this resolver:
	// a nested read can wait for the slot or local capacity held by the outer
	// operation. The returned release callback runs after both local resources
	// have been returned, without the resolver mutex held, and may re-enter
	// resolver methods. If acquisition returns both a release callback and an
	// error, the callback is invoked to roll back the partial parent reservation;
	// the read fails with the acquisition error. A release-callback panic is
	// propagated after resolver-owned capacity and the read slot are returned.
	ReserveReadBytes func(int64) (func(), error)
	// ReserveDecodedBytes runs before the shared decoded-object-stream call is
	// published. It must not synchronously call Resolve or ResolveContext on
	// this resolver: a same-key call waits for the decode whose reservation
	// callback has not returned, and a different-key call may wait for the
	// aggregate decoded-byte budget held by the outer operation. Its returned
	// release callback runs after the final lease is detached and may re-enter
	// resolver methods, including acquiring the same object-stream key. If
	// acquisition returns a release callback and an error, the callback rolls
	// back the partial parent reservation and the decode fails with that error.
	// A release-callback panic is propagated after resolver-owned capacity is
	// returned and shared-call waiters are unblocked.
	ReserveDecodedBytes func(int64) (func(), error)
	// ReserveCachedBytes optionally accounts retained cache entries in a parent budget.
	// The reservation callback runs without the resolver mutex held and may inspect
	// the cache or call Close. It must not synchronously call Resolve or ResolveContext
	// on this resolver: it runs before the current in-flight resolve is published.
	// If it closes the resolver, the current resolution is returned uncached and its
	// reservation is released. The returned release function also runs without the
	// mutex held, after publication or cache detachment, and may re-enter resolver methods.
	// If acquisition returns both a release callback and an error, the callback is
	// invoked to roll back the partial reservation and the object is returned uncached;
	// cache-budget rejection does not fail object resolution. A panic while releasing
	// detached cache leases is propagated after all callbacks in that batch are attempted.
	ReserveCachedBytes func(int64) (func(), error)
	// ReserveParserAllocationUnits optionally accounts weighted Parser/Lexer
	// allocations, including retained parsed object graphs. Admission must be
	// non-blocking because it runs while a source-read or decoded-object-stream
	// lease may be held. Successful parser allocations are reference-counted
	// independently between cache ownership and callers using ResolveWithLease
	// or ResolveContextWithLease. Cache ownership ends on eviction or Close;
	// a caller lease keeps parser allocations alive until its idempotent release
	// function is called. Legacy Resolve and ResolveContext do not return caller
	// leases, so callers retaining those results beyond cache ownership should
	// use the leased variants. Release callbacks run without resolver locks.
	ReserveParserAllocationUnits func(uint64) (func(), error)
}

func resolverParserAllocationAdmission(admit func(uint64) (func(), error)) parserAllocationAdmission {
	if admit == nil {
		return nil
	}
	return func(units parserAllocationUnits) (func(), error) {
		return admit(uint64(units))
	}
}

type cachedObject struct {
	ref          Reference
	object       IndirectObject
	size         int64
	owner        *parserAllocationOwner
	cacheRelease func()
}

// parserAllocationOwner shares one parser-allocation reservation across cache
// ownership and independent caller leases. It starts with one producer-owned
// reference; every additional owner must retain before the current owner drops
// its reference. The final callback always runs outside the owner mutex.
type parserAllocationOwner struct {
	mu       sync.Mutex
	refs     int
	release  func()
	released bool
}

func newParserAllocationOwner(release func()) *parserAllocationOwner {
	return &parserAllocationOwner{refs: 1, release: release}
}

// retain adds one reference unless final release has already begun.
func (o *parserAllocationOwner) retain() bool {
	if o == nil {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.released || o.refs <= 0 || o.refs == int(^uint(0)>>1) {
		return false
	}
	o.refs++
	return true
}

// lease creates an independently idempotent release handle.
func (o *parserAllocationOwner) lease() (func(), bool) {
	if !o.retain() {
		return nil, false
	}
	var once sync.Once
	return func() {
		once.Do(o.releaseReference)
	}, true
}

// releaseReference relinquishes one previously acquired reference. The
// final callback is marked consumed before it is invoked, so a callback panic
// cannot cause a later cleanup path to invoke it a second time.
func (o *parserAllocationOwner) releaseReference() {
	if o == nil {
		return
	}
	o.mu.Lock()
	if o.refs <= 0 {
		o.mu.Unlock()
		panic("parser allocation owner released without a reference")
	}
	o.refs--
	var release func()
	if o.refs == 0 {
		o.released = true
		release = o.release
		o.release = nil
	}
	o.mu.Unlock()
	if release != nil {
		release()
	}
}

type resolveWaiter struct {
	wantsLease bool
	release    func()
	abandoned  bool
	delivered  bool
}

type resolveCall struct {
	done             chan struct{}
	object           IndirectObject
	err              error
	producerCanceled bool
	waiters          int
	claims           []*resolveWaiter
}

type decodedObjectStreamCall struct {
	done              chan struct{}
	released          chan struct{}
	data              []byte
	err               error
	refs              int
	reserved          bool
	producerCanceled  bool
	releaseExternal   func()
	headerReservation int64

	headerMu       sync.Mutex
	headerBuilding chan struct{}
	header         *objectStreamHeader
	headerErr      error
}

// ObjectResolver resolves indirect references using a previously parsed XRef.
type ObjectResolver struct {
	mu                        sync.Mutex
	admissionMu               sync.Mutex
	source                    io.ReaderAt
	size                      int64
	xref                      XRefTable
	opts                      ResolverOptions
	cache                     map[Reference]*list.Element
	inflight                  map[Reference]*resolveCall
	lru                       *list.List
	cacheBytes                int64
	closed                    bool
	readSlots                 chan struct{}
	readBudget                *sourceReadBudget
	decodedObjectStreamBudget *sourceReadBudget
	objectStreamHeaderBudget  *sourceReadBudget
	decodedObjectStreams      map[Reference]*decodedObjectStreamCall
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
	if opts.MaxConcurrentReadBytes <= 0 {
		opts.MaxConcurrentReadBytes = defaultConcurrentSourceReadBytes
	}
	if opts.MaxConcurrentReadBytes > maxConcurrentSourceReadBytes {
		return nil, fmt.Errorf("maximum concurrent source read bytes %d exceeds hard limit %d", opts.MaxConcurrentReadBytes, maxConcurrentSourceReadBytes)
	}
	if opts.InitialReadBytes > opts.MaxConcurrentReadBytes {
		return nil, fmt.Errorf("initial read window %d exceeds concurrent source read byte budget %d", opts.InitialReadBytes, opts.MaxConcurrentReadBytes)
	}
	if opts.MaxObjectStreamObjects <= 0 {
		// Keep resolver preflight consistent with the standalone object-stream parser.
		opts.MaxObjectStreamObjects = 100000
	}
	if opts.MaxDecodedObjectStreamBytes <= 0 {
		opts.MaxDecodedObjectStreamBytes = 64 << 20
	}
	if opts.MaxConcurrentDecodedObjectStreamBytes <= 0 {
		// The implicit aggregate budget must accommodate at least one decode at
		// the configured per-stream ceiling. An explicitly supplied smaller
		// aggregate budget remains an error below.
		opts.MaxConcurrentDecodedObjectStreamBytes = 64 << 20
		if opts.MaxDecodedObjectStreamBytes > opts.MaxConcurrentDecodedObjectStreamBytes {
			opts.MaxConcurrentDecodedObjectStreamBytes = opts.MaxDecodedObjectStreamBytes
		}
	}
	if opts.MaxConcurrentDecodedObjectStreamBytes > maxConcurrentSourceReadBytes {
		return nil, fmt.Errorf("maximum concurrent decoded object-stream bytes %d exceeds hard limit %d", opts.MaxConcurrentDecodedObjectStreamBytes, maxConcurrentSourceReadBytes)
	}
	if opts.MaxConcurrentObjectStreamHeaderBytes <= 0 {
		opts.MaxConcurrentObjectStreamHeaderBytes = defaultConcurrentSourceReadBytes
	}
	if opts.MaxConcurrentObjectStreamHeaderBytes > maxConcurrentSourceReadBytes {
		return nil, fmt.Errorf("maximum concurrent object-stream header bytes %d exceeds hard limit %d", opts.MaxConcurrentObjectStreamHeaderBytes, maxConcurrentSourceReadBytes)
	}
	if opts.MaxDecodedObjectStreamBytes > opts.MaxConcurrentDecodedObjectStreamBytes {
		return nil, fmt.Errorf("per-object-stream decoded byte limit %d exceeds aggregate decoded object-stream budget %d", opts.MaxDecodedObjectStreamBytes, opts.MaxConcurrentDecodedObjectStreamBytes)
	}
	entries := make(map[uint32]XRefEntry, len(xref.Entries))
	for number, entry := range xref.Entries {
		entries[number] = entry
	}
	xref.Entries = entries
	return &ObjectResolver{
		source: source, size: size, xref: xref, opts: opts,
		cache:                     make(map[Reference]*list.Element),
		inflight:                  make(map[Reference]*resolveCall),
		lru:                       list.New(),
		readSlots:                 make(chan struct{}, opts.MaxConcurrentReads),
		readBudget:                newSourceReadBudget(opts.MaxConcurrentReadBytes),
		decodedObjectStreamBudget: newSourceReadBudgetWithLabel(opts.MaxConcurrentDecodedObjectStreamBytes, "decoded object-stream allocation"),
		objectStreamHeaderBudget:  newSourceReadBudgetWithLabel(opts.MaxConcurrentObjectStreamHeaderBytes, "object-stream header index allocation"),
		decodedObjectStreams:      make(map[Reference]*decodedObjectStreamCall),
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

// ResolveWithLease resolves an object and returns an idempotent release
// function that keeps parser-owned allocations alive independently of
// cache eviction and resolver shutdown. On error the release function is nil.
func (r *ObjectResolver) ResolveWithLease(ref Reference) (IndirectObject, func(), error) {
	return r.ResolveContextWithLease(context.Background(), ref)
}

// ResolveContext resolves one indirect object and observes cancellation while
// waiting for concurrent work and between bounded read/parse attempts. A
// synchronous ReaderAt call already in progress cannot be interrupted. The
// returned value is caller-usable, but parser-allocation accounting remains
// tied to cache ownership: an uncached result's parser lease is released before
// return, and a cached result's lease may be released by eviction or Close
// while the caller still retains the value. This method does not provide a
// caller-owned allocation lease. Context Err must not synchronously call
// Resolve or ResolveContext on this same resolver: it runs during serialized
// admission and publication, and such re-entry can deadlock on the admission
// gate.
func (r *ObjectResolver) ResolveContext(ctx context.Context, ref Reference) (IndirectObject, error) {
	object, _, err := r.resolveContext(ctx, ref, false, false)
	return object, err
}

// ResolveContextWithLease resolves an object and returns an idempotent
// release function for its parser-owned allocations. The release function is
// non-nil on success, including objects without parser-owned allocations.
func (r *ObjectResolver) ResolveContextWithLease(ctx context.Context, ref Reference) (IndirectObject, func(), error) {
	return r.resolveContext(ctx, ref, false, true)
}

// resolveContext admits nested work on behalf of an operation that was already
// admitted before Close. Such work may finish, but the closed check below still
// prevents it from starting a new top-level operation.
var errRetryObjectResolution = errors.New("retry object resolution")

func (r *ObjectResolver) resolveContext(ctx context.Context, ref Reference, admitted, wantsLease bool) (IndirectObject, func(), error) {
	for {
		object, release, err := r.resolveContextAttempt(ctx, ref, admitted, wantsLease)
		if err != errRetryObjectResolution {
			return object, release, err
		}
		// The previous producer's context was canceled before cache
		// reservation began. Retry iteratively under this caller's context;
		// preserve admission for work already participating in the operation.
		admitted = true
	}
}

// releaseResolveWaiter settles one independently tracked in-flight claim.
func (r *ObjectResolver) releaseResolveWaiter(call *resolveCall, claim *resolveWaiter, delivered bool) func() {
	r.mu.Lock()
	if call.waiters <= 0 || claim == nil || claim.abandoned || claim.delivered {
		r.mu.Unlock()
		panic("object resolver in-flight waiter released without a live claim")
	}
	call.waiters--
	var release func()
	if delivered {
		claim.delivered = true
		release = claim.release
		claim.release = nil
	} else {
		claim.abandoned = true
		release = claim.release
		claim.release = nil
	}
	r.mu.Unlock()
	return release
}

func (r *ObjectResolver) resolveContextAttempt(ctx context.Context, ref Reference, admitted, wantsLease bool) (IndirectObject, func(), error) {
	if ctx == nil {
		return IndirectObject{}, nil, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return IndirectObject{}, nil, err
	}

	var (
		admissionErr  error
		closed        bool
		cached        bool
		cachedValue   IndirectObject
		cachedRelease func()
		waitCall      *resolveCall
		waitClaim     *resolveWaiter
		call          *resolveCall
	)
	// Serialize the caller-context admission checkpoint with publication, but
	// never execute caller code while holding the resolver state mutex. This
	// preserves the old admission/publication ordering for in-flight waiters
	// without allowing a Context panic to strand r.mu.
	r.admissionMu.Lock()
	func() {
		defer r.admissionMu.Unlock()
		r.mu.Lock()
		closed = r.closed && !admitted
		r.mu.Unlock()
		if closed {
			return
		}
		if err := ctx.Err(); err != nil {
			admissionErr = err
			return
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.closed && !admitted {
			closed = true
			return
		}
		if element, ok := r.cache[ref]; ok {
			item := element.Value.(cachedObject)
			cachedValue = item.object
			if wantsLease && item.owner != nil {
				cachedRelease, _ = item.owner.lease()
			}
			r.lru.MoveToFront(element)
			cached = true
			return
		}
		if existing, ok := r.inflight[ref]; ok {
			if existing.waiters == int(^uint(0)>>1) {
				admissionErr = fmt.Errorf("object %d has too many in-flight resolution waiters", ref.ObjectNumber)
				return
			}
			existing.waiters++
			waitClaim = &resolveWaiter{wantsLease: wantsLease}
			existing.claims = append(existing.claims, waitClaim)
			waitCall = existing
			return
		}
		call = &resolveCall{done: make(chan struct{})}
		r.inflight[ref] = call
	}()
	if admissionErr != nil {
		return IndirectObject{}, nil, admissionErr
	}
	if closed {
		// Cancellation may arrive after the admission checkpoint but before
		// the closed-state diagnostic is returned. Preserve cancellation
		// priority at this terminal admission boundary.
		if err := ctx.Err(); err != nil {
			return IndirectObject{}, nil, err
		}
		return IndirectObject{}, nil, ErrObjectResolverClosed
	}
	if cached {
		// Context is caller-provided code; invoke it only after releasing the
		// resolver mutex so a panic cannot strand the lock. If it panics, the
		// deferred cleanup relinquishes the lease without masking that panic.
		if cachedRelease != nil {
			defer func() {
				if cachedRelease != nil {
					releaseReadPreservingPanic(recover(), cachedRelease)
				}
			}()
		}
		if err := ctx.Err(); err != nil {
			return IndirectObject{}, nil, err
		}
		if wantsLease && cachedRelease == nil {
			return cachedValue, func() {}, nil
		}
		release := cachedRelease
		cachedRelease = nil
		return cachedValue, release, nil
	}
	if waitCall != nil {
		// Keep the in-flight result claimed until this waiter has either
		// received it or abandoned the wait. Deferred cleanup covers every
		// return and panic path.
		defer func() {
			if waitClaim != nil {
				if release := r.releaseResolveWaiter(waitCall, waitClaim, false); release != nil {
					releaseReadPreservingPanic(recover(), release)
				}
			}
		}()
		select {
		case <-ctx.Done():
			return IndirectObject{}, nil, ctx.Err()
		case <-waitCall.done:
			if err := ctx.Err(); err != nil { return IndirectObject{}, nil, err }
			if waitCall.producerCanceled { return IndirectObject{}, nil, errRetryObjectResolution }
			if err := ctx.Err(); err != nil { return IndirectObject{}, nil, err }
			release := r.releaseResolveWaiter(waitCall, waitClaim, true)
			waitClaim = nil
			if waitCall.err != nil {
				if release != nil { release() }
				return IndirectObject{}, nil, waitCall.err
			}
			if wantsLease && release == nil { release = func() {} }
			return waitCall.object, release, nil
		}
	}

	var object IndirectObject
	var objectLease *parserAllocationLease
	var parserRelease func()
	var cacheRelease func()
	var parserOwner *parserAllocationOwner
	var producerRelease func()
	completed := false
	defer func() {
		if recovered := recover(); recovered != nil {
			if !completed {
				r.mu.Lock()
				if current, ok := r.inflight[ref]; ok && current == call {
					call.object = IndirectObject{}
					call.err = fmt.Errorf("object %d resolution panicked: %v", ref.ObjectNumber, recovered)
					delete(r.inflight, ref)
					close(call.done)
				}
				r.mu.Unlock()
			}
			// If a lease was acquired but not transferred into the cache, return
			// it without allowing a secondary release panic to mask the cause.
			if cacheRelease != nil {
				func() {
					defer func() { _ = recover() }()
					cacheRelease()
				}()
			}
			if parserRelease != nil {
				func() {
					defer func() { _ = recover() }()
					parserRelease()
				}()
			}
			if parserOwner != nil {
				func() { defer func() { _ = recover() }(); parserOwner.releaseReference() }()
			}
			if producerRelease != nil {
				func() { defer func() { _ = recover() }(); producerRelease() }()
			}
			if objectLease != nil {
				func() {
					defer func() { _ = recover() }()
					objectLease.Release()
				}()
			}
			panic(recovered)
		}
	}()

	var resolveErr error
	entry, ok := r.xref.Entries[ref.ObjectNumber]
	switch {
	case !ok:
		resolveErr = fmt.Errorf("object %d is absent from xref", ref.ObjectNumber)
	case entry.Kind == XRefCompressed:
		if entry.Generation != 0 {
			resolveErr = fmt.Errorf("compressed object %d has invalid XRef generation %d; compressed entries must store generation zero", ref.ObjectNumber, entry.Generation)
		} else if ref.Generation != 0 {
			resolveErr = fmt.Errorf("compressed object %d must have generation zero", ref.ObjectNumber)
		} else {
			object, objectLease, resolveErr = r.readCompressedObject(ctx, ref, entry)
		}
	case entry.Kind == XRefFree:
		resolveErr = fmt.Errorf("object %d is free in xref at generation %d (reference generation %d is stale)", ref.ObjectNumber, entry.Generation, ref.Generation)
	case entry.Kind != XRefInUse:
		resolveErr = fmt.Errorf("object %d has unsupported xref entry kind %d", ref.ObjectNumber, entry.Kind)
	case entry.Generation != ref.Generation:
		resolveErr = fmt.Errorf("object %d generation mismatch: xref=%d reference=%d", ref.ObjectNumber, entry.Generation, ref.Generation)
	case entry.Offset >= uint64(r.size) || entry.Offset > math.MaxInt64 || entry.Offset > uint64(^uint(0)>>1):
		resolveErr = fmt.Errorf("object %d offset %d is outside file", ref.ObjectNumber, entry.Offset)
	default:
		object, objectLease, resolveErr = r.readObject(ctx, ref, entry.Offset)
	}

	var cacheReserveErr error
	cacheReservationStarted := false
	if resolveErr == nil && r.opts.ReserveCachedBytes != nil {
		retained := estimateIndirectObjectSize(object)
		if retained <= r.opts.MaxCachedBytes {
			// Only an actual external reservation attempt changes waiter
			// cancellation semantics. Oversized objects bypass the callback
			// and remain eligible for the pre-reservation retry path.
			cacheReservationStarted = true
			cacheRelease, cacheReserveErr = r.opts.ReserveCachedBytes(retained)
		}
	}
	// Keep parser-owned allocations and the parent cache-byte reservation as
	// separate resources. Parser ownership can later be reference-counted for
	// caller leases; cache-byte accounting belongs only to the retained entry.
	if objectLease != nil {
		leaseToRelease := objectLease
		parserRelease = func() { leaseToRelease.Release() }
		objectLease = nil
	}
	if parserRelease != nil {
		parserOwner = newParserAllocationOwner(parserRelease)
		parserRelease = nil
	}

	var releases []func()
	// Serialize publication with admission while keeping caller Context methods
	// outside r.mu. Both locks are released by defers if Context.Err panics, so
	// the producer panic-recovery path can safely reacquire resolver state.
	r.admissionMu.Lock()
	func() {
		defer r.admissionMu.Unlock()
		contextErr := ctx.Err()
		// Observe cancellation that arrives while waiting for the state lock.
		// Briefly acquire/release it before the final Context call so arbitrary
		// caller code never executes while r.mu is held.
		r.mu.Lock()
		r.mu.Unlock()
		contextErr = ctx.Err()
		r.mu.Lock()
		defer r.mu.Unlock()
		// Publish the cache entry and in-flight result under one state lock.
		if contextErr != nil {
			object = IndirectObject{}
			resolveErr = contextErr
			// Before cache reservation starts, a canceled producer may have
			// abandoned the actual object read; active waiters can safely retry.
			// Once the external cache reservation callback has started, preserve
			// the established shared-call cancellation result for its waiters.
			call.producerCanceled = !cacheReservationStarted
		}
		var publishedOwner *parserAllocationOwner
		if resolveErr == nil {
			if element, ok := r.cache[ref]; ok {
				item := element.Value.(cachedObject)
				r.lru.MoveToFront(element)
				object = item.object
				publishedOwner = item.owner
			} else if !r.closed && cacheReserveErr == nil {
				releases = append(releases, r.cacheObjectLocked(ref, object, parserOwner, cacheRelease)...)
				cacheRelease = nil
				publishedOwner = parserOwner
			} else {
				publishedOwner = parserOwner
			}
		}
		if parserOwner != nil && publishedOwner != parserOwner {
			releases = append(releases, parserOwner.releaseReference)
			parserOwner = nil
		}
		if resolveErr == nil && wantsLease && publishedOwner != nil {
			producerRelease, _ = publishedOwner.lease()
		}
		for _, claim := range call.claims {
			if claim.wantsLease && !claim.abandoned && resolveErr == nil && publishedOwner != nil {
				claim.release, _ = publishedOwner.lease()
			}
		}
		if parserOwner != nil {
			releases = append(releases, parserOwner.releaseReference)
			parserOwner = nil
		}
		if cacheRelease != nil {
			releases = append(releases, cacheRelease)
			cacheRelease = nil
		}
		call.object = object
		call.err = resolveErr
		delete(r.inflight, ref)
		close(call.done)
		completed = true
	}()
	runCacheReservationReleases(releases)
	if resolveErr != nil {
		if producerRelease != nil { producerRelease() }
		return IndirectObject{}, nil, resolveErr
	}
	if wantsLease && producerRelease == nil { producerRelease = func() {} }
	return object, producerRelease, nil
}

// readAtWindowContext reserves aggregate read memory before allocating the buffer.
// readAtWindowContext reserves a read slot and aggregate buffer memory until
// parsing has finished and the caller releases the returned lease.
func (r *ObjectResolver) readAtWindowContext(ctx context.Context, size int64, offset int64, waitForBudget bool) ([]byte, int, error, func()) {
	if ctx == nil {
		return nil, 0, fmt.Errorf("nil context"), func() {}
	}
	// Cancellation takes precedence over read-window argument diagnostics,
	// matching the budget admission and later I/O failure boundaries.
	if err := ctx.Err(); err != nil {
		return nil, 0, err, func() {}
	}
	if size <= 0 || size > int64(^uint(0)>>1) {
		return nil, 0, fmt.Errorf("invalid source read window %d", size), func() {}
	}
	slotAcquired := false
	budgetAdmissionReturned := false
	// Budget admission invokes caller-provided Context methods. If one panics
	// after this read slot has been acquired, the budget helper can clean up
	// its own reservation but cannot return the resolver's separate slot.
	defer func() {
		if !budgetAdmissionReturned && slotAcquired {
			<-r.readSlots
		}
	}()
	if waitForBudget {
		select {
		case r.readSlots <- struct{}{}:
			slotAcquired = true
		case <-ctx.Done():
			return nil, 0, ctx.Err(), func() {}
		}
	} else {
		select {
		case r.readSlots <- struct{}{}:
			slotAcquired = true
		case <-ctx.Done():
			return nil, 0, ctx.Err(), func() {}
		default:
			if err := ctx.Err(); err != nil {
				return nil, 0, err, func() {}
			}
			return nil, 0, fmt.Errorf("nested source read cannot acquire a concurrent read slot"), func() {}
		}
	}
	var budgetErr error
	if waitForBudget {
		budgetErr = r.readBudget.acquire(ctx, size)
	} else {
		budgetErr = r.readBudget.tryAcquire(ctx, size)
	}
	budgetAdmissionReturned = true
	if budgetErr != nil {
		if slotAcquired {
			<-r.readSlots
		}
		// Cancellation can race with the budget helper's final admission
		// check and become observable after it returns. Recheck at this
		// ownership boundary so a budget diagnostic cannot mask cancellation.
		if err := ctx.Err(); err != nil {
			return nil, 0, err, func() {}
		}
		return nil, 0, budgetErr, func() {}
	}
	var releaseExternal func()
	var once sync.Once
	release := func() {
		once.Do(func() {
			// Return resolver-owned capacity before invoking the parent callback.
			// The callback may re-enter Resolve and need the same read slot or
			// byte budget; retaining either here can deadlock that nested read.
			r.readBudget.release(size)
			if slotAcquired {
				<-r.readSlots
			}
			if releaseExternal != nil {
				releaseExternal()
			}
		})
	}
	completed := false
	defer func() {
		if recovered := recover(); recovered != nil {
			// Preserve a panic from the reservation callback or ReaderAt even
			// if the parent's release callback also panics during cleanup.
			func() {
				defer func() { _ = recover() }()
				release()
			}()
			panic(recovered)
		}
		if !completed {
			release()
		}
	}()
	if r.opts.ReserveReadBytes != nil {
		releaseExternal, budgetErr = r.opts.ReserveReadBytes(size)
		// The external reservation callback may block or trigger cancellation.
		// Prefer cancellation to its error, while still releasing any lease it
		// returned alongside that error.
		if err := ctx.Err(); err != nil {
			release()
			return nil, 0, err, func() {}
		}
		if budgetErr != nil {
			release()
			return nil, 0, budgetErr, func() {}
		}
	}
	if err := ctx.Err(); err != nil {
		release()
		return nil, 0, err, func() {}
	}
	data := make([]byte, int(size))
	// Allocation can be expensive for large windows. Recheck cancellation
	// before entering external I/O so a cancellation during allocation does
	// not start a source read unnecessarily.
	if err := ctx.Err(); err != nil {
		release()
		return nil, 0, err, func() {}
	}
	n, err := r.source.ReadAt(data, offset)
	// ReaderAt is external code and may block before cancellation is observed.
	// Check the context before interpreting even an invalid byte count so an
	// I/O contract diagnostic cannot mask cancellation. Keep cleanup ownership
	// local until this check and validation finish: a panicking Context.Err
	// must not strand the read slot, byte reservation, or external lease.
	if ctxErr := ctx.Err(); ctxErr != nil {
		completed = true
		return nil, n, ctxErr, release
	}
	if n < 0 || n > len(data) {
		completed = true
		return nil, 0, fmt.Errorf("ReaderAt returned invalid byte count %d for %d-byte buffer", n, len(data)), release
	}
	// ReaderAt must report a non-nil error whenever it returns fewer bytes
	// than requested. Normalize a contract-violating short nil read so callers
	// cannot mistake incomplete source data for a successful read.
	if n < len(data) && err == nil {
		err = io.ErrUnexpectedEOF
	}
	completed = true
	return data, n, err, release
}

type sourceReadBudgetWaiter struct {
	size    int64
	ready   chan struct{}
	granted bool
}

type sourceReadBudget struct {
	label   string
	mu      sync.Mutex
	used    int64
	limit   int64
	waiters []*sourceReadBudgetWaiter
}

func newSourceReadBudget(limit int64) *sourceReadBudget {
	return newSourceReadBudgetWithLabel(limit, "source read window")
}

func newSourceReadBudgetWithLabel(limit int64, label string) *sourceReadBudget {
	return &sourceReadBudget{label: label, limit: limit}
}

// grantWaitersLocked grants reservations in arrival order. A large request at
// the head intentionally applies backpressure rather than allowing an
// unbounded stream of smaller requests to starve it.
func (b *sourceReadBudget) grantWaitersLocked() {
	for len(b.waiters) > 0 {
		waiter := b.waiters[0]
		if b.used > b.limit-waiter.size {
			return
		}
		b.waiters[0] = nil
		b.waiters = b.waiters[1:]
		if len(b.waiters) == 0 {
			b.waiters = nil
		}
		b.used += waiter.size
		waiter.granted = true
		close(waiter.ready)
	}
}

func (b *sourceReadBudget) tryAcquire(ctx context.Context, size int64) error {
	if ctx == nil {
		return fmt.Errorf("%s context is nil", b.label)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if size <= 0 || size > b.limit {
		return sourceReadBudgetContextError(ctx, fmt.Errorf("%s %d exceeds aggregate byte budget %d", b.label, size, b.limit))
	}

	var admissionErr error
	budgetFailure := false
	func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if len(b.waiters) != 0 || b.used > b.limit-size {
			admissionErr = fmt.Errorf("%s %d cannot fit remaining aggregate byte budget %d (used %d of %d; queued waiters %d)", b.label, size, b.limit-b.used, b.used, b.limit, len(b.waiters))
			budgetFailure = true
			return
		}
		b.used += size
	}()
	if budgetFailure {
		// Preserve a post-admission cancellation checkpoint without invoking
		// caller code while the budget mutex is held. Keep the final error
		// boundary check so cancellation racing with this checkpoint wins.
		if contextErr := ctx.Err(); contextErr != nil {
			return sourceReadBudgetContextError(ctx, contextErr)
		}
		return sourceReadBudgetContextError(ctx, admissionErr)
	}
	if admissionErr == nil {
		return b.checkContextAfterGrant(ctx, size)
	}
	return admissionErr
}

func sourceReadBudgetContextError(ctx context.Context, budgetErr error) error {
	if contextErr := ctx.Err(); contextErr != nil {
		return contextErr
	}
	return budgetErr
}

// checkContextAfterGrant observes cancellation only after the budget mutex has
// been released. If the caller is canceled (or its Context panics), return the
// just-acquired reservation before handing control back to the caller.
func (b *sourceReadBudget) checkContextAfterGrant(ctx context.Context, size int64) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			b.release(size)
			panic(recovered)
		}
	}()
	if err = ctx.Err(); err != nil {
		b.release(size)
	}
	return err
}

func (b *sourceReadBudget) acquire(ctx context.Context, size int64) error {
	if ctx == nil {
		return fmt.Errorf("%s context is nil", b.label)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if size <= 0 || size > b.limit {
		return sourceReadBudgetContextError(ctx, fmt.Errorf("%s %d exceeds aggregate byte budget %d", b.label, size, b.limit))
	}
	var waiter *sourceReadBudgetWaiter
	immediate := false
	budgetFailure := false
	admissionErr := func() error {
		b.mu.Lock()
		defer b.mu.Unlock()
		// Do not invoke caller-provided Context methods while holding the
		// budget mutex. The post-admission check below rolls back a grant if
		// cancellation became observable while this reservation was acquired.
		if len(b.waiters) == 0 && b.used <= b.limit-size {
			b.used += size
			immediate = true
			return nil
		}
		if len(b.waiters) >= maxSourceReadBudgetWaiters {
			budgetFailure = true
			return fmt.Errorf("%s waiter queue exceeds hard limit %d", b.label, maxSourceReadBudgetWaiters)
		}
		waiter = &sourceReadBudgetWaiter{size: size, ready: make(chan struct{})}
		b.waiters = append(b.waiters, waiter)
		b.grantWaitersLocked()
		return nil
	}()
	if admissionErr != nil {
		if budgetFailure {
			if contextErr := ctx.Err(); contextErr != nil {
				return sourceReadBudgetContextError(ctx, contextErr)
			}
			return sourceReadBudgetContextError(ctx, admissionErr)
		}
		return admissionErr
	}
	if immediate {
		return b.checkContextAfterGrant(ctx, size)
	}

	// The waiter is now visible to release operations. Check cancellation
	// outside the mutex before obtaining Done, rolling back either a queued
	// waiter or a reservation concurrently granted at this boundary.
	cleanupWaiter := func() {
		b.mu.Lock()
		granted := waiter.granted
		if !granted {
			for i, queued := range b.waiters {
				if queued == waiter {
					copy(b.waiters[i:], b.waiters[i+1:])
					b.waiters[len(b.waiters)-1] = nil
					b.waiters = b.waiters[:len(b.waiters)-1]
					if len(b.waiters) == 0 {
						b.waiters = nil
					}
					break
				}
			}
			b.grantWaitersLocked()
		}
		b.mu.Unlock()
		if granted {
			b.release(size)
		}
	}
	var postAdmissionErr error
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				cleanupWaiter()
				panic(recovered)
			}
		}()
		postAdmissionErr = ctx.Err()
	}()
	if postAdmissionErr != nil {
		cleanupWaiter()
		return postAdmissionErr
	}

	// Context implementations are external code. Obtain Done only after the
	// waiter is visible to observers, and undo the admission if Done panics.
	// A concurrent release may already have granted the waiter, in which case
	// the granted reservation must be returned instead of removing the waiter.
	var done <-chan struct{}
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				cleanupWaiter()
				panic(recovered)
			}
		}()
		done = ctx.Done()
	}()

	select {
	case <-waiter.ready:
		err := func() (err error) {
			defer func() {
				if recovered := recover(); recovered != nil {
					b.release(size)
					panic(recovered)
				}
			}()
			if err := ctx.Err(); err != nil {
				b.release(size)
				return err
			}
			return nil
		}()
		return err
	case <-done:
		b.mu.Lock()
		granted := waiter.granted
		if !granted {
			for i, queued := range b.waiters {
				if queued == waiter {
					copy(b.waiters[i:], b.waiters[i+1:])
					b.waiters[len(b.waiters)-1] = nil
					b.waiters = b.waiters[:len(b.waiters)-1]
					if len(b.waiters) == 0 {
						b.waiters = nil
					}
					break
				}
			}
			b.grantWaitersLocked()
		}
		b.mu.Unlock()
		if granted {
			b.release(size)
		}
		return ctx.Err()
	}
}

func (b *sourceReadBudget) release(size int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if size <= 0 || size > b.used {
		panic(fmt.Sprintf("%s release must be positive and no greater than reserved bytes: release=%d used=%d", b.label, size, b.used))
	}
	b.used -= size
	b.grantWaitersLocked()
}

// releasePreservingPanic returns a resource lease during stack unwinding
// without allowing a faulty release callback to mask the original panic.
func releasePreservingPanic(recovered any, release func()) {
	if recovered != nil {
		func() {
			defer func() { _ = recover() }()
			release()
		}()
		panic(recovered)
	}
	release()
}

// releaseReadPreservingPanic is kept as the read-window-specific spelling at
// call sites that release a ReaderAt lease.
func releaseReadPreservingPanic(recovered any, release func()) {
	releasePreservingPanic(recovered, release)
}

// contextErrPreservingReadLease ensures a caller-provided Context.Err panic
// cannot strand a read window that has already been acquired.
func contextErrPreservingReadLease(ctx context.Context, release func()) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			func() {
				defer func() { _ = recover() }()
				release()
			}()
			panic(recovered)
		}
	}()
	return ctx.Err()
}

func (r *ObjectResolver) readObject(ctx context.Context, ref Reference, offset uint64) (IndirectObject, *parserAllocationLease, error) {
	var activeLease *parserAllocationLease
	transferred := false
	defer func() {
		if recovered := recover(); recovered != nil {
			// A later resource-release panic can interrupt the return after
			// transferred is set but before the caller receives activeLease.
			// Settle that lease too, without replacing the original panic.
			if activeLease != nil {
				func() {
					defer func() { _ = recover() }()
					activeLease.Release()
				}()
			}
			panic(recovered)
		}
		if activeLease != nil && !transferred {
			activeLease.Release()
		}
	}()
	window := r.opts.InitialReadBytes
	for {
		if err := ctx.Err(); err != nil {
			return IndirectObject{}, nil, err
		}
		data, n, readErr, releaseRead := r.readAtWindowContext(ctx, window, int64(offset), true)
		if err := contextErrPreservingReadLease(ctx, releaseRead); err != nil {
			releaseRead()
			return IndirectObject{}, nil, err
		}
		if n == 0 {
			releaseRead()
			if err := ctx.Err(); err != nil {
				return IndirectObject{}, nil, err
			}
			if readErr != nil {
				return IndirectObject{}, nil, fmt.Errorf("read object %d: %w", ref.ObjectNumber, readErr)
			}
			return IndirectObject{}, nil, io.ErrUnexpectedEOF
		}
		data = data[:n]

		var object IndirectObject
		var parseErr error
		var cloneErr error
		// The parser lease survives this source-window scope on success and
		// is transferred to the resolver cache. Failure and retry paths release
		// it through the outer cleanup before another window is attempted.
		func() {
			defer func() { releaseReadPreservingPanic(recover(), releaseRead) }()
			activeLease = newParserAllocationLease(resolverParserAllocationAdmission(r.opts.ReserveParserAllocationUnits))
			object, parseErr = parseIndirectObjectWithAllocationLeaseContext(ctx, data, r.opts.Parser, false, func(ref Reference) (Number, error) {
				return r.resolveStreamLengthWithLeaseContext(ctx, ref, activeLease)
			}, activeLease)
			if parseErr != nil {
				return
			}
			// parseIndirectObjectWithAllocationLeaseContext already detached
			// ValueToken and Stream token metadata under this lease. Only
			// Stream.Data still aliases the ReaderAt window at this boundary.
			if stream, ok := object.Value.(Stream); ok && stream.Data != nil {
				stream.Data, cloneErr = copyBytesWithLeaseContext(ctx, stream.Data, activeLease)
				if cloneErr == nil {
					object.Value = stream
				}
			}
		}()
		if cloneErr != nil {
			// Stream-data detachment is part of parsing's publication boundary.
			// Cancellation may race with an allocation-admission failure; keep
			// cancellation precedence consistent with parseErr below.
			if err := ctx.Err(); err != nil {
				return IndirectObject{}, nil, err
			}
			return IndirectObject{}, nil, cloneErr
		}
		// Parsing and releasing the source window form a publication boundary
		// for both successful objects and parser diagnostics. Cancellation that
		// arrives during parsing must not be hidden by a structural error.
		if err := ctx.Err(); err != nil {
			return IndirectObject{}, nil, err
		}
		if parseErr == nil {
			// ReaderAt may legally return all bytes needed by this object together
			// with a non-EOF error when the requested window extends farther.
			// A complete object is usable; the unused tail is irrelevant.
			if object.ObjectNumber != ref.ObjectNumber || object.Generation != ref.Generation {
				if err := ctx.Err(); err != nil {
					return IndirectObject{}, nil, err
				}
				return IndirectObject{}, nil, fmt.Errorf("object identity mismatch at offset %d: xref=%d %d, body=%d %d", offset, ref.ObjectNumber, ref.Generation, object.ObjectNumber, object.Generation)
			}
			if uint64(object.End) > uint64(n) {
				if err := ctx.Err(); err != nil {
					return IndirectObject{}, nil, err
				}
				return IndirectObject{}, nil, fmt.Errorf("object %d parsed range exceeds read window", ref.ObjectNumber)
			}
			base := int(offset)
			maxInt := int(^uint(0) >> 1)
			if object.Offset > maxInt-base || object.End > maxInt-base {
				if err := ctx.Err(); err != nil {
					return IndirectObject{}, nil, err
				}
				return IndirectObject{}, nil, fmt.Errorf("object %d source range exceeds platform integer range", ref.ObjectNumber)
			}
			if stream, ok := object.Value.(Stream); ok {
				if stream.DataOffset < 0 || stream.DataOffset > n || stream.DataOffset > maxInt-base {
					if err := ctx.Err(); err != nil {
						return IndirectObject{}, nil, err
					}
					return IndirectObject{}, nil, fmt.Errorf("object %d stream data offset exceeds source range", ref.ObjectNumber)
				}
				stream.DataOffset += base
				object.Value = stream
			}
			object.Offset += base
			object.End += base
			// Parsing and detaching the source-window-backed tokens are complete.
			// Check once more at this boundary so cancellation during final
			// offset adjustment cannot publish a resolved object.
			if err := ctx.Err(); err != nil {
				return IndirectObject{}, nil, err
			}
			transferred = true
			return object, activeLease, nil
		}

		if readErr != nil && readErr != io.EOF {
			if err := ctx.Err(); err != nil {
				return IndirectObject{}, nil, err
			}
			return IndirectObject{}, nil, fmt.Errorf("read object %d: %w", ref.ObjectNumber, readErr)
		}

		// A short ReaderAt read accompanied by EOF means the backing source
		// ended before its declared size; retrying with a larger window cannot
		// recover the missing bytes.
		if n < int(window) && readErr == io.EOF {
			if err := ctx.Err(); err != nil {
				return IndirectObject{}, nil, err
			}
			return IndirectObject{}, nil, fmt.Errorf("parse object %d at offset %d: %w", ref.ObjectNumber, offset, parseErr)
		}
		if window >= r.opts.MaxObjectBytes {
			if err := ctx.Err(); err != nil {
				return IndirectObject{}, nil, err
			}
			return IndirectObject{}, nil, fmt.Errorf("parse object %d at offset %d within %d-byte limit: %w", ref.ObjectNumber, offset, window, parseErr)
		}

		next := window * 2
		if next < window || next > r.opts.MaxObjectBytes {
			next = r.opts.MaxObjectBytes
		}
		if next <= window {
			if err := ctx.Err(); err != nil {
				return IndirectObject{}, nil, err
			}
			return IndirectObject{}, nil, fmt.Errorf("parse object %d at offset %d: %w", ref.ObjectNumber, offset, parseErr)
		}
		activeLease.Release()
		activeLease = nil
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
	return r.resolveStreamLengthWithLeaseContext(ctx, ref, nil)
}

// resolveStreamLengthWithLeaseContext parses the referenced scalar with the
// caller's transient parser-allocation lease. The nested read window remains
// independently budgeted; its parser-owned objects and token buffers share the
// outer object's PAU lifetime and cannot escape that lifetime.
func (r *ObjectResolver) resolveStreamLengthWithLeaseContext(ctx context.Context, ref Reference, lease *parserAllocationLease) (Number, error) {
	if ctx == nil {
		return 0, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	entry, ok := r.xref.Entries[ref.ObjectNumber]
	if !ok || entry.Kind != XRefInUse {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		return 0, fmt.Errorf("stream length object %d is not in use", ref.ObjectNumber)
	}
	if entry.Generation != ref.Generation {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		return 0, fmt.Errorf("stream length object %d generation mismatch", ref.ObjectNumber)
	}
	if entry.Offset >= uint64(r.size) || entry.Offset > math.MaxInt64 {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		return 0, fmt.Errorf("stream length object %d offset is outside file", ref.ObjectNumber)
	}
	remaining := r.size - int64(entry.Offset)
	window := r.opts.InitialReadBytes
	if window > r.opts.MaxObjectBytes {
		window = r.opts.MaxObjectBytes
	}
	if window > remaining {
		window = remaining
	}
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		data, n, readErr, releaseRead := r.readAtWindowContext(ctx, window, int64(entry.Offset), false)
		if err := contextErrPreservingReadLease(ctx, releaseRead); err != nil {
			releaseRead()
			return 0, err
		}
		if n == 0 {
			releaseRead()
			// A zero-byte read is an error result too; recheck after releasing
			// the read-window lease so cancellation wins over I/O diagnostics.
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			if readErr != nil {
				return 0, fmt.Errorf("read stream length object %d: %w", ref.ObjectNumber, readErr)
			}
			return 0, io.ErrUnexpectedEOF
		}
		var object IndirectObject
		var parseErr error
		func() {
			defer func() { releaseReadPreservingPanic(recover(), releaseRead) }()
			object, parseErr = parseIndirectObjectWithAllocationLeaseContext(ctx, data[:n], r.opts.Parser, false, nil, lease)
		}()
		// Parsing can fail with a structural diagnostic at the same time that
		// the caller is canceled. Treat the parser's result as unpublished
		// until cancellation has been checked after releasing the read lease.
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if parseErr == nil {
			// A complete scalar object is valid even if ReaderAt also reports an
			// error for the unused remainder of the requested window.
			if object.ObjectNumber != ref.ObjectNumber || object.Generation != ref.Generation {
				if err := ctx.Err(); err != nil {
					return 0, err
				}
				return 0, fmt.Errorf("stream length object identity mismatch")
			}
			number, ok := object.Value.(Number)
			numericLength := float64(number)
			exactLength, tokenOK := exactUnsignedIntegerToken(object.ValueToken, math.MaxInt64)
			if !ok || !tokenOK || number < 0 || math.Trunc(numericLength) != numericLength || numericLength >= float64(math.MaxInt64) || uint64(number) != exactLength {
				if err := ctx.Err(); err != nil {
					return 0, err
				}
				return 0, fmt.Errorf("stream length reference must resolve to an integer within %d bytes", r.opts.MaxObjectBytes)
			}
			// Compare integer values, not float64-converted limits: limits above
			// 2^53 may round upward and otherwise admit a length beyond the budget.
			if int64(number) > r.opts.MaxObjectBytes {
				if err := ctx.Err(); err != nil {
					return 0, err
				}
				return 0, fmt.Errorf("stream length reference must resolve to an integer within %d bytes", r.opts.MaxObjectBytes)
			}
			// Parsing and scalar validation are complete; do not publish a
			// stream length if cancellation arrived during the validation work.
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			return number, nil
		}
		if readErr != nil && readErr != io.EOF {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			return 0, fmt.Errorf("read stream length object %d: %w", ref.ObjectNumber, readErr)
		}
		if n < int(window) && readErr == io.EOF {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			return 0, fmt.Errorf("parse stream length object %d: %w", ref.ObjectNumber, parseErr)
		}
		if window >= r.opts.MaxObjectBytes || window >= remaining {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			return 0, fmt.Errorf("parse stream length object %d within %d-byte limit: %w", ref.ObjectNumber, window, parseErr)
		}
		next := window * 2
		if next < window || next > r.opts.MaxObjectBytes {
			next = r.opts.MaxObjectBytes
		}
		if next > remaining {
			next = remaining
		}
		if next <= window {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			return 0, fmt.Errorf("parse stream length object %d: %w", ref.ObjectNumber, parseErr)
		}
		window = next
	}
}

// runCacheReservationReleases attempts every detached cache lease release.
// A faulty external callback must not prevent the remaining leases from being returned.
// The first panic is rethrown after all callbacks have had a chance to run.
func runCacheReservationReleases(releases []func()) {
	var firstPanic any
	for _, release := range releases {
		if release == nil {
			continue
		}
		func() {
			defer func() {
				if recovered := recover(); recovered != nil && firstPanic == nil {
					firstPanic = recovered
				}
			}()
			release()
		}()
	}
	if firstPanic != nil {
		panic(firstPanic)
	}
}

// cacheObjectLocked inserts an object while r.mu is held. It returns
// reservation releases for the caller to invoke only after dropping r.mu.
func (r *ObjectResolver) cacheObjectLocked(ref Reference, object IndirectObject, owner *parserAllocationOwner, cacheRelease func()) []func() {
	retained := estimateIndirectObjectSize(object)
	var releases []func()
	if retained > r.opts.MaxCachedBytes {
		if cacheRelease != nil { releases = append(releases, cacheRelease) }
		return releases
	}
	if owner != nil && !owner.retain() {
		panic("parser allocation owner could not be retained for cache")
	}
	for len(r.cache) >= r.opts.MaxCachedObjects || r.cacheBytes > r.opts.MaxCachedBytes-retained {
		oldest := r.lru.Back()
		if oldest == nil { break }
		cached := oldest.Value.(cachedObject)
		delete(r.cache, cached.ref)
		r.cacheBytes -= cached.size
		r.lru.Remove(oldest)
		if cached.owner != nil { releases = append(releases, cached.owner.releaseReference) }
		if cached.cacheRelease != nil { releases = append(releases, cached.cacheRelease) }
	}
	item := cachedObject{ref: ref, object: object, size: retained, owner: owner, cacheRelease: cacheRelease}
	r.cache[ref] = r.lru.PushFront(item)
	r.cacheBytes += retained
	return releases
}

// Close releases retained cache reservations and prevents further cache insertion.
// It is safe to call repeatedly.
func (r *ObjectResolver) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	releases := make([]func(), 0, len(r.cache))
	for element := r.lru.Back(); element != nil; {
		previous := element.Prev()
		cached := element.Value.(cachedObject)
		if cached.owner != nil {
			releases = append(releases, cached.owner.releaseReference)
		}
		if cached.cacheRelease != nil {
			releases = append(releases, cached.cacheRelease)
		}
		element = previous
	}
	r.cache = make(map[Reference]*list.Element)
	r.lru.Init()
	r.cacheBytes = 0
	r.mu.Unlock()

	// Reservation callbacks are supplied by the embedding document and may
	// re-enter the resolver. Never invoke them while holding r.mu.
	runCacheReservationReleases(releases)
	return nil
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
	size = addSaturated(size, int64(unsafe.Sizeof(Token{})))
	size = addSaturated(size, int64(cap(object.ValueToken.Raw)))
	size = addSaturated(size, int64(cap(object.ValueToken.Bytes)))
	switch value := object.Value.(type) {
	case Stream:
		size = addSaturated(size, estimateDictionarySize(value.Dictionary))
		size = addSaturated(size, int64(cap(value.Data)))
		size = addSaturated(size, estimateStreamTokenMetadataSize(value))
	default:
		size = addSaturated(size, estimateObjectSize(object.Value))
	}
	return size
}

// cloneStreamTokenMetadata detaches parser tokens from the source read window.
// Token.Raw and Token.Bytes are slices and may otherwise retain a much larger
// ReaderAt buffer than the token data itself.
func cloneStreamTokenMetadata(stream Stream) Stream {
	cloned, err := cloneStreamTokenMetadataContext(context.Background(), stream)
	if err != nil {
		panic(err)
	}
	return cloned
}

// cloneStreamForReadWindowContext detaches all Stream slices that refer to
// the parser's transient ReaderAt window before its read lease is released.
func cloneStreamForReadWindowContext(ctx context.Context, stream Stream) (Stream, error) {
	var err error
	stream.Data, err = cloneByteSliceContext(ctx, stream.Data)
	if err != nil {
		return Stream{}, err
	}
	return cloneStreamTokenMetadataContext(ctx, stream)
}

// cloneStreamTokenMetadataContext detaches parser tokens while observing
// cancellation between map entries and while copying token byte slices.
func cloneStreamTokenMetadataContext(ctx context.Context, stream Stream) (Stream, error) {
	var err error
	stream.IntegerTokens, err = cloneTokenMapContext(ctx, stream.IntegerTokens)
	if err != nil {
		return Stream{}, err
	}
	stream.ArrayIntegerTokens, err = cloneTokenSliceMapContext(ctx, stream.ArrayIntegerTokens)
	if err != nil {
		return Stream{}, err
	}
	stream.NestedIntegerTokens, err = cloneTokenMapContext(ctx, stream.NestedIntegerTokens)
	if err != nil {
		return Stream{}, err
	}
	if err := ctx.Err(); err != nil {
		return Stream{}, err
	}
	return stream, nil
}

func estimateStreamTokenMetadataSize(stream Stream) int64 {
	size := int64(0)
	addMapStorage := func(length int) {
		if length == 0 {
			size = addSaturated(size, 64)
			return
		}
		// A small Go map still owns a complete bucket. For larger maps,
		// 64 bytes per live entry conservatively covers bucket slack,
		// key/value slots, and overflow links.
		size = addSaturated(size, 320)
		size = addSaturated(size, saturatedMul(int64(length), 64))
	}
	addToken := func(token Token) {
		size = addSaturated(size, int64(unsafe.Sizeof(Token{})))
		size = addSaturated(size, int64(cap(token.Raw)))
		size = addSaturated(size, int64(cap(token.Bytes)))
	}
	if stream.IntegerTokens != nil {
		addMapStorage(len(stream.IntegerTokens))
	}
	for key, token := range stream.IntegerTokens {
		size = addSaturated(size, int64(len(key)))
		addToken(token)
	}
	if stream.ArrayIntegerTokens != nil {
		addMapStorage(len(stream.ArrayIntegerTokens))
	}
	for key, tokens := range stream.ArrayIntegerTokens {
		size = addSaturated(size, int64(len(key)))
		size = addSaturated(size, saturatedMul(int64(cap(tokens)), int64(unsafe.Sizeof(Token{}))))
		// Unused backing-array slots can still retain Raw/Bytes buffers.
		// Count every slot up to capacity, not only the visible slice length.
		for _, token := range tokens[:cap(tokens)] {
			// Token structs are included in the backing-slice capacity above.
			size = addSaturated(size, int64(cap(token.Raw)))
			size = addSaturated(size, int64(cap(token.Bytes)))
		}
	}
	if stream.NestedIntegerTokens != nil {
		addMapStorage(len(stream.NestedIntegerTokens))
	}
	for key, token := range stream.NestedIntegerTokens {
		size = addSaturated(size, int64(len(key)))
		addToken(token)
	}
	return size
}

func estimateObjectSize(object Object) int64 {
	switch value := object.(type) {
	case nil, Null, Boolean, Number, Reference:
		return 16
	case Name:
		return addSaturated(24, int64(cap(value)))
	case String:
		return addSaturated(24, int64(cap(value)))
	case Array:
		// Account for the full backing array: retaining a short slice can keep
		// a much larger parser allocation alive.
		size := addSaturated(24, saturatedMul(int64(cap(value)), 16))
		// A shortened slice can still retain references in its backing-array
		// tail. Account for every slot up to capacity, not only visible elements.
		for _, item := range value[:cap(value)] {
			size = addSaturated(size, estimateObjectSize(item))
		}
		return size
	case Dictionary:
		return estimateDictionarySize(value)
	case Stream:
		size := addSaturated(64, addSaturated(estimateDictionarySize(value.Dictionary), int64(cap(value.Data))))
		return addSaturated(size, estimateStreamTokenMetadataSize(value))
	default:
		return 32
	}
}

func estimateDictionarySize(value Dictionary) int64 {
	if value == nil {
		return 0
	}
	size := int64(64)
	if len(value) > 0 {
		// Include the map header and at least one complete bucket for small
		// dictionaries. The per-entry allowance covers bucket slack as the
		// map grows instead of assuming a packed 32-byte entry layout.
		size = addSaturated(320, saturatedMul(int64(len(value)), 64))
	}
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

const (
	objectStreamHeaderFixedOverhead  int64 = 1024
	objectStreamHeaderBytesPerMember int64 = 32
)

// objectStreamHeaderReservationSize includes fixed map/lexer scratch overhead
// as well as retained per-member indexes and duplicate-detection map capacity.
// The member count has already passed validateObjectStreamMetadata's hard cap.
func objectStreamHeaderReservationSize(memberCount uint64) int64 {
	return objectStreamHeaderFixedOverhead + int64(memberCount)*objectStreamHeaderBytesPerMember
}

// objectStreamOptions returns normalized limits for every object-stream
// validation and parse path, including resolvers assembled inside this package.
func (r *ObjectResolver) objectStreamOptions() ObjectStreamOptions {
	maxObjects := r.opts.MaxObjectStreamObjects
	if maxObjects <= 0 {
		maxObjects = 100000
	}
	maxDecodedBytes := r.opts.MaxDecodedObjectStreamBytes
	if maxDecodedBytes <= 0 {
		maxDecodedBytes = 64 << 20
	}
	return ObjectStreamOptions{
		Parser:          r.opts.Parser,
		MaxObjects:      maxObjects,
		MaxDecodedBytes: maxDecodedBytes,
	}
}

// acquireObjectStreamHeader shares one immutable parsed header among all
// consumers holding leases on the same decoded object-stream call. Canceled
// builders do not publish their error, allowing another waiter to retry.
func (r *ObjectResolver) acquireObjectStreamHeader(ctx context.Context, call *decodedObjectStreamCall, stream Stream, decoded []byte, opts ObjectStreamOptions) (*objectStreamHeader, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		call.headerMu.Lock()
		if call.header != nil {
			header := call.header
			call.headerMu.Unlock()
			// The initial context check may have preceded a wait for headerMu.
			// Recheck after acquiring the cached result so cancellation that
			// occurred while waiting cannot be bypassed by a cache hit.
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return header, nil
		}
		if call.headerErr != nil {
			err := call.headerErr
			call.headerMu.Unlock()
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			return nil, err
		}
		if building := call.headerBuilding; building != nil {
			call.headerMu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-building:
				continue
			}
		}
		building := make(chan struct{})
		call.headerBuilding = building
		call.headerMu.Unlock()

		var header *objectStreamHeader
		var reservation int64
		finished := false
		defer func() {
			if finished {
				return
			}
			recovered := recover()
			if reservation > 0 {
				amount := reservation
				reservation = 0
				r.objectStreamHeaderBudget.release(amount)
			}
			call.headerMu.Lock()
			if call.headerBuilding == building {
				call.headerBuilding = nil
				close(building)
			}
			call.headerMu.Unlock()
			if recovered != nil {
				panic(recovered)
			}
		}()

		n, _, err := validateObjectStreamMetadata(stream, 0, opts)
		if err == nil {
			requestedReservation := objectStreamHeaderReservationSize(n)
			err = r.objectStreamHeaderBudget.acquire(ctx, requestedReservation)
			if err != nil {
				// A failed, canceled, or panicking acquire owns no reservation;
				// the budget helper rolls back a grant before propagating panic.
				reservation = 0
				if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
					err = fmt.Errorf("%w: %v", ErrResourceLimit, err)
				}
			} else {
				// Transfer ownership only after acquire returns successfully.
				// If a Context method panics inside acquire, its own cleanup
				// returns the grant and this builder must not release it again.
				reservation = requestedReservation
			}
		}
		if err == nil {
			header, err = parseObjectStreamHeaderContext(ctx, stream, decoded, opts)
		}
		// Cancellation takes precedence over both successful parsing and a
		// validation/parse error observed while the caller was active. Check
		// before publishing either a header or a cached header error.
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}

		// Check once before contending for headerMu, then briefly acquire and
		// release it before the final Context checkpoint. This observes
		// cancellation that arrives while waiting for the publication lock,
		// without invoking caller code while that lock is held.
		call.headerMu.Lock()
		call.headerMu.Unlock()
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
			header = nil
		}
		call.headerMu.Lock()
		if err == nil {
			call.header = header
			call.headerReservation = reservation
			reservation = 0
		} else {
			// A parsed header is not a successful result when publication is
			// canceled. Do not return the unpublished local index to the caller.
			header = nil
			if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				call.headerErr = err
			}
		}
		call.headerBuilding = nil
		close(building)
		finished = true
		call.headerMu.Unlock()

		if reservation > 0 {
			amount := reservation
			reservation = 0
			r.objectStreamHeaderBudget.release(amount)
		}
		return header, err
	}
}

// acquireDecodedObjectStream returns a shared decoded payload and its lease.
func (r *ObjectResolver) acquireDecodedObjectStream(ctx context.Context, key Reference, stream Stream) ([]byte, *decodedObjectStreamCall, func(), error) {
	if ctx == nil {
		return nil, nil, func() {}, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, func() {}, err
	}

retry:
	r.mu.Lock()
	if call := r.decodedObjectStreams[key]; call != nil {
		if call.refs == int(^uint(0)>>1) {
			r.mu.Unlock()
			return nil, nil, func() {}, fmt.Errorf("object stream %d has too many active consumers", key.ObjectNumber)
		}
		call.refs++
		r.mu.Unlock()
		data, release, err, retryProducer := r.waitDecodedObjectStream(ctx, key, call)
		if retryProducer {
			// A canceled producer can have several waiters holding leases on
			// the old call. Do not reacquire a parent reservation until all
			// old-call leases have returned it.
			select {
			case <-call.released:
			case <-ctx.Done():
				return nil, nil, func() {}, ctx.Err()
			}
			if err := ctx.Err(); err != nil {
				return nil, nil, func() {}, err
			}
			goto retry
		}
		if err != nil {
			return nil, nil, func() {}, err
		}
		return data, call, release, nil
	}
	call := &decodedObjectStreamCall{done: make(chan struct{}), released: make(chan struct{}), refs: 1}
	r.decodedObjectStreams[key] = call
	r.mu.Unlock()

	published := false
	defer func() {
		if recovered := recover(); recovered != nil {
			// A panic before publication must wake waiters and return the
			// producer's lease. Panics from post-publication release callbacks
			// must not close the already-published channel or release twice.
			if !published {
				r.mu.Lock()
				if current := r.decodedObjectStreams[key]; current == call {
					call.err = fmt.Errorf("object stream %d decode panicked: %v", key.ObjectNumber, recovered)
					delete(r.decodedObjectStreams, key)
					close(call.done)
				}
				r.mu.Unlock()
				func() {
					defer func() { _ = recover() }()
					r.releaseDecodedObjectStream(key, call)
				}()
			}
			panic(recovered)
		}
	}()

	reservation := r.opts.MaxDecodedObjectStreamBytes
	if err := r.decodedObjectStreamBudget.acquire(ctx, reservation); err != nil {
		call.err = err
	} else {
		call.reserved = true
		if r.opts.ReserveDecodedBytes != nil {
			call.releaseExternal, call.err = r.opts.ReserveDecodedBytes(reservation)
			if call.err != nil {
				// A defensive parent-budget implementation may return a lease
				// together with an error. Detach it before invoking the callback
				// so panic cleanup cannot invoke the same release twice.
				releaseExternal := call.releaseExternal
				call.releaseExternal = nil
				r.decodedObjectStreamBudget.release(reservation)
				call.reserved = false
				if releaseExternal != nil {
					releaseExternal()
				}
			}
		}
		if call.err == nil {
			call.data, call.err = decodeObjectStreamDataContext(ctx, stream, r.opts.MaxDecodedObjectStreamBytes)
		}
	}
	// Check before contending for the resolver state mutex, then briefly
	// acquire and release it before the final Context checkpoint. This catches
	// cancellation that arrives while waiting for publication without running
	// caller code under r.mu (the panic cleanup path must reacquire that mutex).
	if ctxErr := ctx.Err(); ctxErr != nil {
		call.err = ctxErr
		call.producerCanceled = true
	}
	r.mu.Lock()
	r.mu.Unlock()
	if ctxErr := ctx.Err(); ctxErr != nil {
		// Cancellation takes precedence over both successful decoding and a
		// structural/decode error observed while the producer was active. Keep
		// the shared call marked as canceled so waiters can retry with live
		// contexts instead of inheriting a stale non-context failure.
		call.err = ctxErr
		call.producerCanceled = true
	}
	// Publish after the final caller-context checkpoint. Cancellation racing
	// after that checkpoint is ordered after this publication boundary.
	r.mu.Lock()
	close(call.done)
	if call.err != nil {
		delete(r.decodedObjectStreams, key)
	}
	published = true
	r.mu.Unlock()
	if call.err != nil {
		r.releaseDecodedObjectStream(key, call)
		return nil, nil, func() {}, call.err
	}
	return call.data, call, r.decodedObjectStreamRelease(key, call), nil
}

// waitDecodedObjectStream waits for a shared decode while owning one consumer
// reference. A Context method may panic, so every exit before lease transfer
// must return that reference during stack unwinding.
func (r *ObjectResolver) waitDecodedObjectStream(ctx context.Context, key Reference, call *decodedObjectStreamCall) (data []byte, release func(), err error, retryProducer bool) {
	leaseRelease := r.decodedObjectStreamRelease(key, call)
	defer func() {
		if recovered := recover(); recovered != nil {
			func() {
				defer func() { _ = recover() }()
				leaseRelease()
			}()
			panic(recovered)
		}
	}()

	select {
	case <-ctx.Done():
		err = ctx.Err()
		leaseRelease()
		return nil, nil, err, false
	case <-call.done:
		if err = ctx.Err(); err != nil {
			leaseRelease()
			return nil, nil, err, false
		}
		if call.err != nil {
			err = call.err
			retryProducer = call.producerCanceled
			leaseRelease()
			if retryProducer {
				return nil, nil, err, true
			}
			// Returning a shared decode error is also result publication.
			// Recheck after dropping this waiter's lease so cancellation
			// racing with error delivery retains precedence.
			if contextErr := ctx.Err(); contextErr != nil {
				return nil, nil, contextErr, false
			}
			return nil, nil, err, false
		}
		// A completed shared decode is still a result publication to this
		// waiter. Keep its lease while checking cancellation, and return the
		// lease immediately if cancellation wins at the delivery boundary.
		if err = ctx.Err(); err != nil {
			leaseRelease()
			return nil, nil, err, false
		}
		return call.data, leaseRelease, nil, false
	}
}

// decodedObjectStreamRelease returns an idempotent lease release function.
// A duplicated release must not decrement the shared consumer count twice.
func (r *ObjectResolver) decodedObjectStreamRelease(key Reference, call *decodedObjectStreamCall) func() {
	var once sync.Once
	return func() {
		once.Do(func() { r.releaseDecodedObjectStream(key, call) })
	}
}

func (r *ObjectResolver) releaseDecodedObjectStream(key Reference, call *decodedObjectStreamCall) {
	r.mu.Lock()
	if call == nil || call.refs <= 0 {
		r.mu.Unlock()
		panic("decoded object stream released without an active consumer")
	}
	call.refs--
	last := call.refs == 0
	releaseBudget := last && call.reserved
	var releaseExternal func()
	if last {
		// No consumer may still be parsing this payload after the final lease
		// is returned. Drop the call's reference immediately so a retained
		// completion record cannot keep the decoded allocation alive.
		call.data = nil
		if r.decodedObjectStreams[key] == call {
			delete(r.decodedObjectStreams, key)
		}
	}
	if releaseBudget {
		call.reserved = false
		releaseExternal = call.releaseExternal
		call.releaseExternal = nil
	}
	r.mu.Unlock()
	if last {
		// No lease can still be using the parsed header. Drop its bounded
		// index together with the decoded payload before releasing the budget.
		call.headerMu.Lock()
		call.header = nil
		call.headerErr = nil
		headerReservation := call.headerReservation
		call.headerReservation = 0
		call.headerMu.Unlock()
		if headerReservation > 0 {
			r.objectStreamHeaderBudget.release(headerReservation)
		}
		// Wake canceled-call waiters only after the parent reservation has
		// actually been returned. The defer also wakes them if that callback
		// panics, while preserving the callback panic for the releasing caller.
		defer close(call.released)
	}
	if releaseBudget {
		// Return resolver-owned capacity before invoking the parent callback.
		// The callback may re-enter the resolver and start another decode for
		// this key; retaining the local reservation until it returns could
		// deadlock that re-entrant decode against the just-released lease.
		r.decodedObjectStreamBudget.release(r.opts.MaxDecodedObjectStreamBytes)
		if releaseExternal != nil {
			releaseExternal()
		}
	}
}

func (r *ObjectResolver) readCompressedObject(ctx context.Context, ref Reference, entry XRefEntry) (IndirectObject, *parserAllocationLease, error) {
	var activeLease *parserAllocationLease
	transferred := false
	defer func() {
		if recovered := recover(); recovered != nil {
			// A later resource-release panic can interrupt the return after
			// transferred is set but before the caller receives activeLease.
			// Settle that lease too, without replacing the original panic.
			if activeLease != nil {
				func() {
					defer func() { _ = recover() }()
					activeLease.Release()
				}()
			}
			panic(recovered)
		}
		if activeLease != nil && !transferred {
			activeLease.Release()
		}
	}()
	// Give a self-reference an explicit diagnostic before the general
	// in-use-container check below. A compressed object cannot also be its
	// own in-use object-stream container.
	if entry.ObjectStream == ref.ObjectNumber {
		if err := ctx.Err(); err != nil {
			return IndirectObject{}, nil, err
		}
		return IndirectObject{}, nil, fmt.Errorf("compressed object %d cannot contain itself", ref.ObjectNumber)
	}
	streamEntry, ok := r.xref.Entries[entry.ObjectStream]
	if !ok || streamEntry.Kind != XRefInUse {
		if err := ctx.Err(); err != nil {
			return IndirectObject{}, nil, err
		}
		return IndirectObject{}, nil, fmt.Errorf("object stream %d is not a normal in-use object", entry.ObjectStream)
	}
	// A type-2 xref entry identifies an object stream by object number only;
	// PDF object-stream containers must have generation zero.
	if streamEntry.Generation != 0 {
		if err := ctx.Err(); err != nil {
			return IndirectObject{}, nil, err
		}
		return IndirectObject{}, nil, fmt.Errorf("object stream %d must have generation zero, got %d", entry.ObjectStream, streamEntry.Generation)
	}
	streamObject, releaseStream, err := r.resolveContext(ctx, Reference{ObjectNumber: entry.ObjectStream, Generation: streamEntry.Generation}, true, true)
	if err != nil {
		// The nested resolver may return a structural lookup/read error just
		// before caller cancellation becomes observable. Recheck at this
		// propagation boundary before wrapping the container error.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return IndirectObject{}, nil, ctxErr
		}
		return IndirectObject{}, nil, fmt.Errorf("resolve object stream %d: %w", entry.ObjectStream, err)
	}
	// The container remains live while its decoded payload and member are
	// consumed. Cache eviction or Close may detach cache ownership meanwhile,
	// so keep an independent parser-allocation lease for this local use.
	defer func() { releasePreservingPanic(recover(), releaseStream) }()
	stream, ok := streamObject.Value.(Stream)
	// Resolving the container is a publication boundary even when its value
	// has the wrong type. Prefer cancellation observed during resolution over
	// returning a structural error to the caller.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return IndirectObject{}, nil, ctxErr
	}
	if !ok {
		return IndirectObject{}, nil, fmt.Errorf("object stream %d is not a stream", entry.ObjectStream)
	}
	_, _, metadataErr := validateObjectStreamMetadata(stream, entry.ObjectStreamIndex, r.objectStreamOptions())
	// Metadata validation is allocation-free, but cancellation can still arrive
	// while resolving the container or inspecting its declaration. Prefer the
	// caller's cancellation over a validation error observed at this boundary.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return IndirectObject{}, nil, ctxErr
	}
	if metadataErr != nil {
		return IndirectObject{}, nil, fmt.Errorf("validate object stream %d metadata: %w", entry.ObjectStream, metadataErr)
	}
	decoded, decodedCall, release, err := r.acquireDecodedObjectStream(ctx, Reference{ObjectNumber: entry.ObjectStream, Generation: streamEntry.Generation}, stream)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return IndirectObject{}, nil, ctxErr
		}
		return IndirectObject{}, nil, fmt.Errorf("decode object stream %d: %w", entry.ObjectStream, err)
	}
	defer func() { releasePreservingPanic(recover(), release) }()
	opts := r.objectStreamOptions()
	header, err := r.acquireObjectStreamHeader(ctx, decodedCall, stream, decoded, opts)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return IndirectObject{}, nil, ctxErr
		}
		return IndirectObject{}, nil, fmt.Errorf("index object stream %d header: %w", entry.ObjectStream, err)
	}
	activeLease = newParserAllocationLease(resolverParserAllocationAdmission(r.opts.ReserveParserAllocationUnits))
	value, err := parseObjectStreamMemberWithAllocationLeaseContext(ctx, decoded, header, ref.ObjectNumber, entry.ObjectStreamIndex, opts, activeLease)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return IndirectObject{}, nil, ctxErr
		}
		return IndirectObject{}, nil, fmt.Errorf("read compressed object %d from object stream %d: %w", ref.ObjectNumber, entry.ObjectStream, err)
	}
	// The member parser checks cancellation before returning its value, but
	// resolving the container, sharing the decoded payload, and wrapping the
	// value into an indirect object are separate resolver work. Do not publish
	// the completed compressed object if cancellation arrived at this boundary.
	if err := ctx.Err(); err != nil {
		return IndirectObject{}, nil, err
	}
	// Compressed members have no independent byte range in the source file.
	transferred = true
	return IndirectObject{ObjectNumber: ref.ObjectNumber, Generation: 0, Value: value, Offset: -1, End: -1}, activeLease, nil
}
