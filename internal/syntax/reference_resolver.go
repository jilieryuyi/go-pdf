package syntax

import (
	"context"
	"fmt"
	"math"
)

// ReferenceResolverOptions bounds recursive PDF object-graph traversal.
type ReferenceResolverOptions struct {
	// MaxDepth bounds recursive object-graph nesting, including direct
	// arrays/dictionaries/streams and indirect-reference expansion.
	// Values <= 0 use the default of 128.
	MaxDepth int
	// MaxObjects is the maximum number of references visited in one call.
	// Values <= 0 use the default of 100000.
	MaxObjects int
	// MaxCopiedBytes bounds the aggregate bytes copied from Name, String, and
	// Stream objects while expanding one object graph. Values <= 0 use 64 MiB.
	MaxCopiedBytes int64
	// MaxTokenMetadataEntries bounds aggregate Stream token-map entries and
	// Token records copied while expanding one object graph. Values <= 0 use
	// the default of 1,000,000.
	MaxTokenMetadataEntries int64
	// MaxNodes bounds the total PDF objects visited, including containers and
	// primitive values. Values <= 0 use the default of 1,000,000.
	MaxNodes int
}

// ReferenceResolver expands indirect references in parsed PDF object graphs.
// It does not mutate objects held by ObjectResolver's cache.
type ReferenceResolver struct {
	objects *ObjectResolver
	opts    ReferenceResolverOptions
}

// NewReferenceResolver creates a bounded reference traversal layer.
func NewReferenceResolver(objects *ObjectResolver, opts ReferenceResolverOptions) (*ReferenceResolver, error) {
	if objects == nil {
		return nil, fmt.Errorf("nil object resolver")
	}
	if opts.MaxDepth <= 0 {
		opts.MaxDepth = 128
	}
	if opts.MaxObjects <= 0 {
		opts.MaxObjects = 100000
	}
	if opts.MaxCopiedBytes <= 0 {
		opts.MaxCopiedBytes = 64 << 20
	}
	if opts.MaxTokenMetadataEntries <= 0 {
		opts.MaxTokenMetadataEntries = 1000000
	}
	if opts.MaxNodes <= 0 {
		opts.MaxNodes = 1000000
	}
	return &ReferenceResolver{objects: objects, opts: opts}, nil
}

// ResolveObject returns a recursively expanded copy of obj. Repeated references
// in separate branches are allowed; a reference encountered again on the
// current traversal path is reported as a cycle.
func (r *ReferenceResolver) ResolveObject(obj Object) (Object, error) {
	return r.ResolveObjectContext(context.Background(), obj)
}

// ResolveObjectContext expands obj while observing cancellation between object
// visits. Cancellation cannot interrupt an in-progress ReaderAt implementation
// or parser call; it is checked before and after each indirect-object lookup.
func (r *ReferenceResolver) ResolveObjectContext(ctx context.Context, obj Object) (Object, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	state := referenceWalkState{
		active: make(map[Reference]struct{}),
	}
	resolved, err := r.walkContext(ctx, obj, 0, &state)
	if err != nil {
		return nil, err
	}
	// A successful recursive walk is not publishable until cancellation is
	// checked once more. In particular, primitive leaves and the final child
	// of a container may finish immediately before cancellation is observed.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return resolved, nil
}

type referenceWalkState struct {
	active      map[Reference]struct{}
	visited     int
	nodes       int
	copiedBytes          int64
	tokenMetadataEntries int64
}

func (r *ReferenceResolver) ensureChildNodeBudget(count int, state *referenceWalkState) error {
	remaining := r.opts.MaxNodes - state.nodes
	if count > remaining {
		return fmt.Errorf("object graph node count exceeds limit %d", r.opts.MaxNodes)
	}
	return nil
}

func (state *referenceWalkState) reserveTokenMetadataEntries(count, limit int64) error {
	if count < 0 || state.tokenMetadataEntries > math.MaxInt64-count ||
		state.tokenMetadataEntries+count > limit {
		return fmt.Errorf("stream token metadata entry budget exceeded (limit %d entries)", limit)
	}
	state.tokenMetadataEntries += count
	return nil
}

func streamTokenMetadataEntriesContext(ctx context.Context, stream Stream) (int64, error) {
	var total int64
	add := func(count int64) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if count < 0 || total > math.MaxInt64-count {
			return fmt.Errorf("stream token metadata entry count overflows int64")
		}
		total += count
		return nil
	}
	for range stream.IntegerTokens {
		// Count both the map entry and its Token record.
		if err := add(2); err != nil {
			return 0, err
		}
	}
	for _, tokens := range stream.ArrayIntegerTokens {
		// Count the map entry even when its Token slice is empty.
		if err := add(1); err != nil {
			return 0, err
		}
		for range tokens {
			if err := add(1); err != nil {
				return 0, err
			}
		}
	}
	for range stream.NestedIntegerTokens {
		if err := add(2); err != nil {
			return 0, err
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return total, nil
}

func referenceWalkLimitError(ctx context.Context, limitErr error) error {
	if contextErr := ctx.Err(); contextErr != nil {
		return contextErr
	}
	return limitErr
}

func (r *ReferenceResolver) walkContext(ctx context.Context, obj Object, depth int, state *referenceWalkState) (Object, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	state.nodes++
	if state.nodes > r.opts.MaxNodes {
		return nil, referenceWalkLimitError(ctx, fmt.Errorf("object graph node count exceeds limit %d", r.opts.MaxNodes))
	}
	switch value := obj.(type) {
	case Reference:
		if depth >= r.opts.MaxDepth {
			return nil, referenceWalkLimitError(ctx, fmt.Errorf("indirect reference depth exceeds limit %d at object %d", r.opts.MaxDepth, value.ObjectNumber))
		}
		if _, exists := state.active[value]; exists {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("cyclic indirect reference at object %d generation %d", value.ObjectNumber, value.Generation)
		}
		state.visited++
		if state.visited > r.opts.MaxObjects {
			return nil, referenceWalkLimitError(ctx, fmt.Errorf("indirect reference count exceeds limit %d", r.opts.MaxObjects))
		}
		state.active[value] = struct{}{}
		resolved, err := r.objects.ResolveContext(ctx, value)
		if err != nil {
			delete(state.active, value)
			// A resolver diagnostic may have been produced just before caller
			// cancellation became observable. Preserve cancellation precedence
			// at the boundary where the lookup error leaves this traversal.
			if contextErr := ctx.Err(); contextErr != nil {
				return nil, contextErr
			}
			return nil, fmt.Errorf("resolve object %d generation %d: %w", value.ObjectNumber, value.Generation, err)
		}
		if err := ctx.Err(); err != nil {
			delete(state.active, value)
			return nil, err
		}
		result, err := r.walkContext(ctx, resolved.Value, depth+1, state)
		delete(state.active, value)
		return result, err
	case Array:
		if depth >= r.opts.MaxDepth {
			return nil, referenceWalkLimitError(ctx, fmt.Errorf("object graph depth exceeds limit %d", r.opts.MaxDepth))
		}
		if err := r.ensureChildNodeBudget(len(value), state); err != nil {
			if contextErr := ctx.Err(); contextErr != nil {
				return nil, contextErr
			}
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var result Array
		if value != nil {
			result = make(Array, len(value))
		}
		for i, item := range value {
			resolved, err := r.walkContext(ctx, item, depth+1, state)
			if err != nil {
				if contextErr := ctx.Err(); contextErr != nil {
					return nil, contextErr
				}
				return nil, fmt.Errorf("resolve array element %d: %w", i, err)
			}
			result[i] = resolved
		}
		return result, nil
	case Dictionary:
		if depth >= r.opts.MaxDepth {
			return nil, referenceWalkLimitError(ctx, fmt.Errorf("object graph depth exceeds limit %d", r.opts.MaxDepth))
		}
		if err := r.ensureChildNodeBudget(len(value), state); err != nil {
			if contextErr := ctx.Err(); contextErr != nil {
				return nil, contextErr
			}
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var result Dictionary
		if value != nil {
			result = make(Dictionary, len(value))
		}
		for key, item := range value {
			resolved, err := r.walkContext(ctx, item, depth+1, state)
			if err != nil {
				if contextErr := ctx.Err(); contextErr != nil {
					return nil, contextErr
				}
				return nil, fmt.Errorf("resolve dictionary key %q: %w", key, err)
			}
			result[key] = resolved
		}
		return result, nil
	case Stream:
		if depth >= r.opts.MaxDepth {
			return nil, referenceWalkLimitError(ctx, fmt.Errorf("object graph depth exceeds limit %d", r.opts.MaxDepth))
		}
		dictionary, err := r.walkContext(ctx, value.Dictionary, depth+1, state)
		if err != nil {
			if contextErr := ctx.Err(); contextErr != nil {
				return nil, contextErr
			}
			return nil, err
		}
		if err := state.reserveCopy(int64(len(value.Data)), r.opts.MaxCopiedBytes); err != nil {
			return nil, fmt.Errorf("copy stream data: %w", referenceWalkLimitError(ctx, err))
		}
		tokenBytes, err := streamTokenMetadataBytesContext(ctx, value)
		if err != nil {
			return nil, fmt.Errorf("copy stream token metadata: %w", err)
		}
		if err := state.reserveCopy(tokenBytes, r.opts.MaxCopiedBytes); err != nil {
			return nil, fmt.Errorf("copy stream token metadata: %w", referenceWalkLimitError(ctx, err))
		}
		metadataEntries, err := streamTokenMetadataEntriesContext(ctx, value)
		if err != nil {
			return nil, fmt.Errorf("count stream token metadata entries: %w", err)
		}
		if err := state.reserveTokenMetadataEntries(metadataEntries, r.opts.MaxTokenMetadataEntries); err != nil {
			return nil, referenceWalkLimitError(ctx, err)
		}
		data, err := cloneByteSliceContext(ctx, value.Data)
		if err != nil {
			return nil, fmt.Errorf("copy stream data: %w", err)
		}
		integerTokens, err := cloneTokenMapContext(ctx, value.IntegerTokens)
		if err != nil {
			return nil, fmt.Errorf("copy stream integer tokens: %w", err)
		}
		arrayIntegerTokens, err := cloneTokenSliceMapContext(ctx, value.ArrayIntegerTokens)
		if err != nil {
			return nil, fmt.Errorf("copy stream array integer tokens: %w", err)
		}
		nestedIntegerTokens, err := cloneTokenMapContext(ctx, value.NestedIntegerTokens)
		if err != nil {
			return nil, fmt.Errorf("copy stream nested integer tokens: %w", err)
		}
		return Stream{
			Dictionary:          dictionary.(Dictionary),
			Data:                data,
			DataOffset:          value.DataOffset,
			IntegerTokens:       integerTokens,
			ArrayIntegerTokens:  arrayIntegerTokens,
			NestedIntegerTokens: nestedIntegerTokens,
		}, nil
	case Name:
		if err := state.reserveCopy(int64(len(value)), r.opts.MaxCopiedBytes); err != nil {
			return nil, fmt.Errorf("copy name bytes: %w", referenceWalkLimitError(ctx, err))
		}
		cloned, err := cloneByteSliceContext(ctx, value)
		if err != nil {
			return nil, fmt.Errorf("copy name bytes: %w", err)
		}
		return Name(cloned), nil
	case String:
		if err := state.reserveCopy(int64(len(value)), r.opts.MaxCopiedBytes); err != nil {
			return nil, fmt.Errorf("copy string bytes: %w", referenceWalkLimitError(ctx, err))
		}
		cloned, err := cloneByteSliceContext(ctx, value)
		if err != nil {
			return nil, fmt.Errorf("copy string bytes: %w", err)
		}
		return String(cloned), nil
	case Null, Boolean, Number:
		return value, nil
	case nil:
		if contextErr := ctx.Err(); contextErr != nil {
			return nil, contextErr
		}
		return nil, fmt.Errorf("nil PDF object")
	default:
		return nil, fmt.Errorf("unsupported PDF object type %T", obj)
	}
}

func (state *referenceWalkState) reserveCopy(size, limit int64) error {
	if size < 0 || state.copiedBytes > math.MaxInt64-size || state.copiedBytes+size > limit {
		return fmt.Errorf("copied byte budget exceeded (limit %d bytes)", limit)
	}
	state.copiedBytes += size
	return nil
}

// cloneByteSliceContext detaches bytes with bounded cancellation latency.
func cloneByteSliceContext(ctx context.Context, source []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if source == nil {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cloned := make([]byte, len(source))
	const chunkSize = 32 << 10
	for offset := 0; offset < len(source); {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := offset + chunkSize
		if end > len(source) {
			end = len(source)
		}
		copy(cloned[offset:end], source[offset:end])
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		offset = end
	}
	return cloned, nil
}

func cloneTokenContext(ctx context.Context, token Token) (Token, error) {
	var err error
	token.Raw, err = cloneByteSliceContext(ctx, token.Raw)
	if err != nil {
		return Token{}, err
	}
	token.Bytes, err = cloneByteSliceContext(ctx, token.Bytes)
	if err != nil {
		return Token{}, err
	}
	if err := ctx.Err(); err != nil {
		return Token{}, err
	}
	return token, nil
}

func cloneTokenMapContext(ctx context.Context, source map[string]Token) (map[string]Token, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if source == nil {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cloned := make(map[string]Token, len(source))
	for key, token := range source {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		copied, err := cloneTokenContext(ctx, token)
		if err != nil {
			return nil, err
		}
		cloned[key] = copied
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return cloned, nil
}

func cloneTokenSliceMapContext(ctx context.Context, source map[string][]Token) (map[string][]Token, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if source == nil {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cloned := make(map[string][]Token, len(source))
	for key, tokens := range source {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var copied []Token
		if tokens != nil {
			copied = make([]Token, len(tokens))
		}
		for i, token := range tokens {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			copiedToken, err := cloneTokenContext(ctx, token)
			if err != nil {
				return nil, err
			}
			copied[i] = copiedToken
		}
		cloned[key] = copied
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return cloned, nil
}

// Legacy helpers remain available to ObjectResolver's cache-detachment path.
// Their background context cannot be canceled; the Context variants are used
// by ReferenceResolver when caller cancellation must be observed.
func cloneToken(token Token) Token {
	cloned, err := cloneTokenContext(context.Background(), token)
	if err != nil {
		panic(err)
	}
	return cloned
}

func cloneTokenMap(source map[string]Token) map[string]Token {
	cloned, err := cloneTokenMapContext(context.Background(), source)
	if err != nil {
		panic(err)
	}
	return cloned
}

func cloneTokenSliceMap(source map[string][]Token) map[string][]Token {
	cloned, err := cloneTokenSliceMapContext(context.Background(), source)
	if err != nil {
		panic(err)
	}
	return cloned
}

func streamTokenMetadataBytesContext(ctx context.Context, stream Stream) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	var total int64
	add := func(token Token) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, size := range []int{len(token.Raw), len(token.Bytes)} {
			if int64(size) > math.MaxInt64-total {
				return fmt.Errorf("token metadata byte count overflows int64")
			}
			total += int64(size)
		}
		return nil
	}
	for _, token := range stream.IntegerTokens {
		if err := add(token); err != nil {
			return 0, err
		}
	}
	for _, tokens := range stream.ArrayIntegerTokens {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		for _, token := range tokens {
			if err := add(token); err != nil {
				return 0, err
			}
		}
	}
	for _, token := range stream.NestedIntegerTokens {
		if err := add(token); err != nil {
			return 0, err
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return total, nil
}
