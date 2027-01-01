package syntax

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func resolverForObjects(t *testing.T, objects ...string) *ObjectResolver {
	t.Helper()
	var data []byte
	entries := make(map[uint32]XRefEntry, len(objects))
	for i, source := range objects {
		number := uint32(i + 1)
		offset := len(data)
		data = append(data, source...)
		// PDF tokens must remain delimited when independently-authored object
		// fixtures are concatenated into one ReaderAt source.
		data = append(data, []byte{0x0A}...)
		entries[number] = XRefEntry{Kind: XRefInUse, Offset: uint64(offset)}
	}
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), XRefTable{Entries: entries}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return resolver
}

func TestReferenceResolverExpandsNestedAndRepeatedReferences(t *testing.T) {
	objects := resolverForObjects(t,
		"1 0 obj [2 0 R 2 0 R] endobj",
		"2 0 obj << /Value (ok) >> endobj",
	)
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := resolver.ResolveObject(Reference{ObjectNumber: 1})
	if err != nil {
		t.Fatal(err)
	}
	array, ok := got.(Array)
	if !ok || len(array) != 2 {
		t.Fatalf("resolved root = %#v", got)
	}
	for i, item := range array {
		dict, ok := item.(Dictionary)
		if !ok || string(dict["Value"].(String)) != "ok" {
			t.Fatalf("array item %d = %#v", i, item)
		}
	}
	if objects.CachedObjects() != 2 {
		t.Fatalf("cached objects = %d, want 2", objects.CachedObjects())
	}
}

func TestReferenceResolverCopiesStreamData(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj << /Length 3 >> stream\nabc\nendstream endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	got, err := resolver.ResolveObject(Reference{ObjectNumber: 1})
	if err != nil {
		t.Fatal(err)
	}
	stream, ok := got.(Stream)
	if !ok {
		t.Fatalf("resolved object has type %T, want syntax.Stream", got)
	}
	if string(stream.Data) != "abc" {
		t.Fatalf("resolved stream data = %q, want %q", stream.Data, "abc")
	}

	// Mutating the expanded result must not mutate ObjectResolver's cache.
	stream.Data[0] = 'X'
	cached, err := objects.Resolve(Reference{ObjectNumber: 1})
	if err != nil {
		t.Fatal(err)
	}
	cachedStream, ok := cached.Value.(Stream)
	if !ok {
		t.Fatalf("cached object has type %T, want syntax.Stream", cached.Value)
	}
	if string(cachedStream.Data) != "abc" {
		t.Fatalf("cached stream data changed to %q after mutating resolved copy", cachedStream.Data)
	}
}

func TestReferenceResolverEnforcesAggregateCopyBudget(t *testing.T) {
	objects := resolverForObjects(t,
		"1 0 obj << /Length 4 >> stream\nabcd\nendstream endobj",
		"2 0 obj (efgh) endobj",
	)
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxCopiedBytes: 7})
	if err != nil {
		t.Fatal(err)
	}
	_, err = resolver.ResolveObject(Array{
		Reference{ObjectNumber: 1},
		Reference{ObjectNumber: 2},
	})
	if err == nil || !strings.Contains(err.Error(), "copied byte budget exceeded") {
		t.Fatalf("copy budget error = %v, want copied byte budget exceeded", err)
	}
}

func TestReferenceResolverResolveObjectContextCancellation(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj (value) endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := resolver.ResolveObjectContext(ctx, Reference{ObjectNumber: 1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled resolution error = %v, want context.Canceled", err)
	}
	if objects.CachedObjects() != 0 {
		t.Fatalf("canceled before traversal but cached %d objects", objects.CachedObjects())
	}
	if _, err := resolver.ResolveObjectContext(nil, Null{}); err == nil || !strings.Contains(err.Error(), "nil context") {
		t.Fatalf("nil context error = %v", err)
	}
}

func TestReferenceResolverPropagatesContextCancellation(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	reader := &blockingReaderAt{started: make(chan struct{}, 1), release: make(chan struct{}), data: data}
	objects, err := NewObjectResolver(reader, int64(len(data)), XRefTable{Entries: map[uint32]XRefEntry{
		1: {Kind: XRefInUse, Offset: 0},
	}}, ResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := resolver.ResolveObjectContext(ctx, Reference{ObjectNumber: 1})
		done <- err
	}()
	<-reader.started
	cancel()
	close(reader.release)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("reference expansion error = %v, want context.Canceled", err)
	}
	if objects.CachedObjects() != 0 {
		t.Fatalf("canceled reference expansion cached %d objects", objects.CachedObjects())
	}
}

func TestReferenceResolverEnforcesNodeBudget(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj [1 2 3 4] endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxNodes: 4})
	if err != nil {
		t.Fatal(err)
	}
	_, err = resolver.ResolveObject(Reference{ObjectNumber: 1})
	if err == nil || !strings.Contains(err.Error(), "object graph node count exceeds limit") {
		t.Fatalf("node budget error = %v, want node count limit", err)
	}
}

func TestReferenceResolverPreflightsContainerNodeBudget(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxNodes: 2})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name  string
		value Object
	}{
		{name: "array", value: Array{Null{}, Null{}}},
		{name: "dictionary", value: Dictionary{"A": Null{}, "B": Null{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := referenceWalkState{}
			if _, err := resolver.walkContext(context.Background(), tc.value, 0, &state); err == nil || !strings.Contains(err.Error(), "object graph node count exceeds limit") {
				t.Fatalf("node budget error = %v, want node count limit", err)
			}
			if state.nodes != 1 {
				t.Fatalf("visited nodes after container preflight = %d, want only the container node", state.nodes)
			}
		})
	}
}

func TestReferenceResolverCancellationOverridesContainerNodeBudgetError(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxNodes: 2})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name  string
		value Object
	}{
		{name: "array", value: Array{Null{}, Null{}}},
		{name: "dictionary", value: Dictionary{"A": Null{}, "B": Null{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := &cancelAfterErrChecksContext{
				Context:     context.Background(),
				cancelAfter: 2,
			}
			resolved, err := resolver.ResolveObjectContext(ctx, tc.value)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("ResolveObjectContext() error = %v, want context.Canceled", err)
			}
			if resolved != nil {
				t.Fatalf("ResolveObjectContext() returned partial object %#v after cancellation", resolved)
			}
			if ctx.checks != 3 {
				t.Fatalf("context Err() checks = %d, want cancellation check after node-budget failure (3)", ctx.checks)
			}
		})
	}
}

func TestReferenceResolverCancellationOverridesTraversalLimitErrors(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{
		MaxDepth:  1,
		MaxObjects: 1,
		MaxNodes:  1,
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name  string
		value Object
		depth int
		state referenceWalkState
	}{
		{name: "node budget", value: Null{}, state: referenceWalkState{nodes: 1}},
		{name: "indirect reference depth", value: Reference{ObjectNumber: 1}, depth: 1},
		{name: "array depth", value: Array{}, depth: 1},
		{name: "dictionary depth", value: Dictionary{}, depth: 1},
		{name: "stream depth", value: Stream{}, depth: 1},
		{name: "indirect reference count", value: Reference{ObjectNumber: 1}, state: referenceWalkState{visited: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := &cancelAfterErrChecksContext{
				Context:     context.Background(),
				cancelAfter: 1,
			}
			resolved, err := resolver.walkContext(ctx, tc.value, tc.depth, &tc.state)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("walkContext() error = %v, want context.Canceled", err)
			}
			if resolved != nil {
				t.Fatalf("walkContext() returned partial object %#v after cancellation", resolved)
			}
			if ctx.checks != 2 {
				t.Fatalf("context Err() checks = %d, want cancellation check at traversal-limit boundary (2)", ctx.checks)
			}
		})
	}
}

func TestReferenceResolverChecksCancellationDuringTokenMetadataEntryCount(t *testing.T) {
	tokens := make([]Token, 128)
	integerTokens := make(map[string]Token, len(tokens))
	nestedTokens := make(map[string]Token, len(tokens))
	for i := range tokens {
		integerTokens[fmt.Sprintf("Length%d", i)] = Token{}
		nestedTokens[fmt.Sprintf("Nested%d", i)] = Token{}
	}
	for _, tc := range []struct {
		name   string
		stream Stream
	}{
		{name: "integer tokens", stream: Stream{IntegerTokens: integerTokens}},
		{name: "array integer tokens", stream: Stream{ArrayIntegerTokens: map[string][]Token{"Values": tokens}}},
		{name: "nested integer tokens", stream: Stream{NestedIntegerTokens: nestedTokens}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := &cancelAfterErrChecksContext{
				Context:     context.Background(),
				cancelAfter: 5,
			}
			_, err := streamTokenMetadataEntriesContext(ctx, tc.stream)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("metadata entry count error = %v, want context.Canceled", err)
			}
			if ctx.checks <= ctx.cancelAfter {
				t.Fatalf("context checks = %d, want cancellation during metadata entry count", ctx.checks)
			}
		})
	}
}

func TestReferenceResolverBoundsTokenMetadataEntriesBeforeCopy(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxTokenMetadataEntries: 1})
	if err != nil {
		t.Fatal(err)
	}

	_, err = resolver.ResolveObject(Stream{
		Dictionary: Dictionary{},
		Data:       []byte("payload"),
		IntegerTokens: map[string]Token{
			"Length": {},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "stream token metadata entry budget exceeded") {
		t.Fatalf("token metadata budget error = %v, want metadata entry limit", err)
	}

	// Empty token slices still consume map storage and therefore count.
	_, err = resolver.ResolveObject(Stream{
		Dictionary: Dictionary{},
		ArrayIntegerTokens: map[string][]Token{
			"First":  nil,
			"Second": nil,
		},
	})
	if err == nil || !strings.Contains(err.Error(), "stream token metadata entry budget exceeded") {
		t.Fatalf("empty-slice metadata budget error = %v, want metadata entry limit", err)
	}
}

func TestReferenceResolverCountsNestedTokenMetadataEntries(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxTokenMetadataEntries: 2})
	if err != nil {
		t.Fatal(err)
	}

	stream := Stream{
		Dictionary:          Dictionary{},
		NestedIntegerTokens: map[string]Token{"DecodeParms.Predictor": {}},
	}
	if _, err := resolver.ResolveObject(stream); err != nil {
		t.Fatalf("resolve nested token metadata at exact budget: %v", err)
	}

	resolver, err = NewReferenceResolver(objects, ReferenceResolverOptions{MaxTokenMetadataEntries: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.ResolveObject(stream); err == nil || !strings.Contains(err.Error(), "stream token metadata entry budget exceeded") {
		t.Fatalf("nested token metadata budget error = %v, want metadata entry limit", err)
	}
}

func TestReferenceResolverAggregatesTokenMetadataEntryBudget(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxTokenMetadataEntries: 3})
	if err != nil {
		t.Fatal(err)
	}

	input := Array{
		Stream{Dictionary: Dictionary{}, IntegerTokens: map[string]Token{"First": {}}},
		Stream{Dictionary: Dictionary{}, IntegerTokens: map[string]Token{"Second": {}}},
	}
	state := referenceWalkState{}
	_, err = resolver.walkContext(context.Background(), input, 0, &state)
	if err == nil || !strings.Contains(err.Error(), "stream token metadata entry budget exceeded") {
		t.Fatalf("aggregate token metadata budget error = %v, want metadata entry limit", err)
	}
	if state.tokenMetadataEntries != 2 {
		t.Fatalf("reserved metadata entries = %d, want first stream's 2 entries only", state.tokenMetadataEntries)
	}

	allowed, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxTokenMetadataEntries: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := allowed.ResolveObject(input[0]); err != nil {
		t.Fatalf("resolve at exact token metadata entry budget: %v", err)
	}
}

func TestReferenceResolverDetectsCycles(t *testing.T) {
	objects := resolverForObjects(t,
		"1 0 obj 2 0 R endobj",
		"2 0 obj 1 0 R endobj",
	)
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = resolver.ResolveObject(Reference{ObjectNumber: 1})
	if err == nil || !strings.Contains(err.Error(), "cyclic indirect reference") {
		t.Fatalf("cycle error = %v", err)
	}
}

func TestReferenceResolverEnforcesDepthAndObjectBudgets(t *testing.T) {
	objects := resolverForObjects(t,
		"1 0 obj 2 0 R endobj",
		"2 0 obj 3 0 R endobj",
		"3 0 obj (done) endobj",
	)
	depthLimited, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxDepth: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := depthLimited.ResolveObject(Reference{ObjectNumber: 1}); err == nil || !strings.Contains(err.Error(), "depth exceeds limit") {
		t.Fatalf("depth error = %v", err)
	}
	objectLimited, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxObjects: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := objectLimited.ResolveObject(Reference{ObjectNumber: 1}); err == nil || !strings.Contains(err.Error(), "reference count exceeds limit") {
		t.Fatalf("object budget error = %v", err)
	}
}

func TestReferenceResolverBoundsDirectContainerNesting(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxDepth: 8})
	if err != nil {
		t.Fatal(err)
	}

	cyclicArray := make(Array, 1)
	cyclicArray[0] = cyclicArray
	if _, err := resolver.ResolveObject(cyclicArray); err == nil || !strings.Contains(err.Error(), "object graph depth exceeds limit") {
		t.Fatalf("cyclic array error = %v, want object graph depth limit", err)
	}

	cyclicDictionary := make(Dictionary)
	cyclicDictionary["Self"] = cyclicDictionary
	if _, err := resolver.ResolveObject(cyclicDictionary); err == nil || !strings.Contains(err.Error(), "object graph depth exceeds limit") {
		t.Fatalf("cyclic dictionary error = %v, want object graph depth limit", err)
	}
}

func TestReferenceResolverRejectsNilResolverAndNilObject(t *testing.T) {
	if _, err := NewReferenceResolver(nil, ReferenceResolverOptions{}); err == nil {
		t.Fatal("expected nil resolver error")
	}
	objects := resolverForObjects(t, "1 0 obj null endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.ResolveObject(nil); err == nil {
		t.Fatal("expected nil object error")
	}
	_ = fmt.Sprint(objects)
}

func TestReferenceResolverPreservesStreamIntegerTokenMetadata(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj << /Length 3 /Values [1 2] /Filter /FlateDecode /DecodeParms << /Predictor 1.00000000000000001 >> >> stream\nabc\nendstream endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	got, err := resolver.ResolveObject(Reference{ObjectNumber: 1})
	if err != nil {
		t.Fatal(err)
	}
	stream, ok := got.(Stream)
	if !ok {
		t.Fatalf("resolved object has type %T, want syntax.Stream", got)
	}
	if stream.IntegerTokens == nil || stream.ArrayIntegerTokens == nil || stream.NestedIntegerTokens == nil {
		t.Fatalf("resolved stream lost lexical metadata: integer=%v array=%v nested=%v", stream.IntegerTokens, stream.ArrayIntegerTokens, stream.NestedIntegerTokens)
	}
	if _, err := decodeObjectStreamDataContext(context.Background(), stream, 1024); err == nil || !strings.Contains(err.Error(), "Predictor must be the exact integer 1") {
		t.Fatalf("decode copied stream error = %v, want exact Predictor integer rejection", err)
	}

	cached, err := objects.Resolve(Reference{ObjectNumber: 1})
	if err != nil {
		t.Fatal(err)
	}
	cachedStream := cached.Value.(Stream)
	copiedPredictor := stream.NestedIntegerTokens["DecodeParms.Predictor"]
	copiedPredictor.Raw[0] = '9'
	stream.NestedIntegerTokens["DecodeParms.Predictor"] = copiedPredictor
	copiedLength := stream.IntegerTokens["Length"]
	copiedLength.Raw[0] = '9'
	stream.IntegerTokens["Length"] = copiedLength
	copiedValues := stream.ArrayIntegerTokens["Values"]
	copiedValues[0].Raw[0] = '9'
	stream.ArrayIntegerTokens["Values"] = copiedValues

	if string(cachedStream.NestedIntegerTokens["DecodeParms.Predictor"].Raw) != "1.00000000000000001" {
		t.Fatal("mutating copied nested token changed cached stream metadata")
	}
	if string(cachedStream.IntegerTokens["Length"].Raw) != "3" {
		t.Fatal("mutating copied top-level token changed cached stream metadata")
	}
	if string(cachedStream.ArrayIntegerTokens["Values"][0].Raw) != "1" {
		t.Fatal("mutating copied array token changed cached stream metadata")
	}
}

func TestReferenceResolverCountsStreamTokenMetadataCopyBudget(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj << /Length 3 >> stream\nabc\nendstream endobj")
	limited, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxCopiedBytes: 3})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := limited.ResolveObject(Reference{ObjectNumber: 1}); err == nil || !strings.Contains(err.Error(), "copied byte budget exceeded") {
		t.Fatalf("stream metadata copy budget error = %v, want copied byte budget exceeded", err)
	}

	allowed, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxCopiedBytes: 4})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := allowed.ResolveObject(Reference{ObjectNumber: 1}); err != nil {
		t.Fatalf("stream copy at exact data-plus-token budget failed: %v", err)
	}
}

type cancelAfterErrChecksContext struct {
	context.Context
	cancelAfter int
	checks       int
}

func (ctx *cancelAfterErrChecksContext) Err() error {
	ctx.checks++
	if ctx.checks > ctx.cancelAfter {
		return context.Canceled
	}
	return nil
}

func TestReferenceResolverChecksCancellationDuringStreamMetadataTraversal(t *testing.T) {
	tokens := make([]Token, 128)
	integerTokens := make(map[string]Token, len(tokens))
	nestedTokens := make(map[string]Token, len(tokens))
	for i := range tokens {
		token := Token{Raw: []byte("123"), Bytes: []byte("123")}
		tokens[i] = token
		integerTokens[fmt.Sprintf("Length%d", i)] = token
		nestedTokens[fmt.Sprintf("Nested%d", i)] = token
	}
	for _, tc := range []struct {
		name   string
		stream Stream
	}{
		{name: "integer tokens", stream: Stream{IntegerTokens: integerTokens}},
		{name: "array integer tokens", stream: Stream{ArrayIntegerTokens: map[string][]Token{"Values": tokens}}},
		{name: "nested integer tokens", stream: Stream{NestedIntegerTokens: nestedTokens}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := &cancelAfterErrChecksContext{
				Context:     context.Background(),
				cancelAfter: 5,
			}
			_, err := streamTokenMetadataBytesContext(ctx, tc.stream)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("metadata traversal error = %v, want context.Canceled", err)
			}
			if ctx.checks <= ctx.cancelAfter {
				t.Fatalf("context checks = %d, want cancellation to be observed during traversal", ctx.checks)
			}
		})
	}
}

func TestReferenceResolverChecksCancellationDuringStreamMetadataCopy(t *testing.T) {
	tokens := make([]Token, 128)
	integerTokens := make(map[string]Token, len(tokens))
	nestedTokens := make(map[string]Token, len(tokens))
	for i := range tokens {
		token := Token{Raw: []byte("123"), Bytes: []byte("123")}
		tokens[i] = token
		integerTokens[fmt.Sprintf("Length%d", i)] = token
		nestedTokens[fmt.Sprintf("Nested%d", i)] = token
	}
	for _, tc := range []struct {
		name   string
		stream Stream
	}{
		{name: "integer tokens", stream: Stream{IntegerTokens: integerTokens}},
		{name: "array integer tokens", stream: Stream{ArrayIntegerTokens: map[string][]Token{"Values": tokens}}},
		{name: "nested integer tokens", stream: Stream{NestedIntegerTokens: nestedTokens}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := &cancelAfterErrChecksContext{
				Context:     context.Background(),
				cancelAfter: 2,
			}
			var err error
			switch {
			case tc.stream.IntegerTokens != nil:
				_, err = cloneTokenMapContext(ctx, tc.stream.IntegerTokens)
			case tc.stream.ArrayIntegerTokens != nil:
				_, err = cloneTokenSliceMapContext(ctx, tc.stream.ArrayIntegerTokens)
			case tc.stream.NestedIntegerTokens != nil:
				_, err = cloneTokenMapContext(ctx, tc.stream.NestedIntegerTokens)
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("metadata copy error = %v, want context.Canceled", err)
			}
			if ctx.checks <= ctx.cancelAfter {
				t.Fatalf("context checks = %d, want cancellation to be observed during copy", ctx.checks)
			}
		})
	}
}

func TestReferenceResolverChecksCancellationDuringLargeByteCopy(t *testing.T) {
	source := make([]byte, 96<<10)
	ctx := &cancelAfterErrChecksContext{
		Context:     context.Background(),
		cancelAfter: 2,
	}
	_, err := cloneByteSliceContext(ctx, source)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("byte copy error = %v, want context.Canceled", err)
	}
	if ctx.checks <= ctx.cancelAfter {
		t.Fatalf("context checks = %d, want cancellation to be observed during copy", ctx.checks)
	}
}

func TestReferenceResolverLegacyTokenCloneHelpersPreserveNilAndCapacity(t *testing.T) {
	if cloneToken(Token{}).Raw != nil {
		t.Fatal("cloneToken changed a nil Raw slice")
	}
	if cloneTokenMap(nil) != nil {
		t.Fatal("cloneTokenMap changed a nil map")
	}
	if cloneTokenSliceMap(nil) != nil {
		t.Fatal("cloneTokenSliceMap changed a nil map")
	}

	raw := make([]byte, 7, 32)
	decoded := make([]byte, 9, 48)
	cloned := cloneToken(Token{Raw: raw, Bytes: decoded})
	if len(cloned.Raw) != 7 || cap(cloned.Raw) != 7 || len(cloned.Bytes) != 9 || cap(cloned.Bytes) != 9 {
		t.Fatalf("legacy clone capacities = Raw %d/%d, Bytes %d/%d; want 7/7 and 9/9",
			len(cloned.Raw), cap(cloned.Raw), len(cloned.Bytes), cap(cloned.Bytes))
	}
}

func TestReferenceResolverCopyBudgetUsesExactBackingCapacities(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxCopiedBytes: 165})
	if err != nil {
		t.Fatal(err)
	}

	nameBytes := make([]byte, 33, 64)
	stringBytes := make([]byte, 33, 64)
	streamBytes := make([]byte, 33, 64)
	rawToken := make([]byte, 33, 64)
	decodedToken := make([]byte, 33, 64)
	for _, value := range [][]byte{nameBytes, stringBytes, streamBytes, rawToken, decodedToken} {
		copy(value, "0123456789abcdefghijklmnopqrstuv")
	}
	input := Array{
		Name(nameBytes),
		String(stringBytes),
		Stream{
			Dictionary: Dictionary{},
			Data:       streamBytes,
			IntegerTokens: map[string]Token{
				"Length": {Raw: rawToken, Bytes: decodedToken},
			},
		},
	}

	got, err := resolver.ResolveObject(input)
	if err != nil {
		t.Fatalf("resolve at exact copied-byte budget: %v", err)
	}
	array := got.(Array)
	copies := [][]byte{
		[]byte(array[0].(Name)),
		[]byte(array[1].(String)),
	}
	stream := array[2].(Stream)
	copies = append(copies, stream.Data)
	token := stream.IntegerTokens["Length"]
	copies = append(copies, token.Raw, token.Bytes)
	for i, copied := range copies {
		if len(copied) != 33 || cap(copied) != 33 {
			t.Errorf("copy %d has len/cap %d/%d, want 33/33", i, len(copied), cap(copied))
		}
	}

	// The expanded graph owns every byte slice independently of its input.
	nameBytes[0] = 'X'
	stringBytes[0] = 'X'
	streamBytes[0] = 'X'
	rawToken[0] = 'X'
	decodedToken[0] = 'X'
	for i, copied := range copies {
		if copied[0] == 'X' {
			t.Errorf("copy %d aliases its input", i)
		}
	}
}


func TestReferenceResolverChecksCancellationBeforeContainerAllocation(t *testing.T) {
	cases := []struct {
		name  string
		value Object
	}{
		{name: "array", value: Array{Number(1)}},
		{name: "dictionary", value: Dictionary{"A": Number(1)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resolver, err := NewReferenceResolver(resolverForObjects(t, "1 0 obj null endobj"), ReferenceResolverOptions{})
			if err != nil {
				t.Fatal(err)
			}
			ctx := &cancelAfterErrChecksContext{
				Context:     context.Background(),
				cancelAfter: 2,
			}
			_, err = resolver.ResolveObjectContext(ctx, tc.value)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("ResolveObjectContext() error = %v, want context.Canceled", err)
			}
			if ctx.checks != 3 {
				t.Fatalf("context Err() checks = %d, want cancellation at the pre-allocation check (3)", ctx.checks)
			}
		})
	}
}

func TestReferenceResolverBoundsEachTokenMetadataCollectionAtExactBudget(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	token := Token{Raw: []byte("7"), Bytes: []byte("7")}
	for _, tc := range []struct {
		name   string
		stream Stream
	}{
		{
			name:   "integer tokens",
			stream: Stream{Dictionary: Dictionary{}, IntegerTokens: map[string]Token{"Length": token}},
		},
		{
			name:   "array integer tokens",
			stream: Stream{Dictionary: Dictionary{}, ArrayIntegerTokens: map[string][]Token{"Values": {token}}},
		},
		{
			name:   "nested integer tokens",
			stream: Stream{Dictionary: Dictionary{}, NestedIntegerTokens: map[string]Token{"DecodeParms.Predictor": token}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exact, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxTokenMetadataEntries: 2})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := exact.ResolveObject(tc.stream); err != nil {
				t.Fatalf("resolve at exact two-entry budget: %v", err)
			}

			under, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxTokenMetadataEntries: 1})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := under.ResolveObject(tc.stream); err == nil || !strings.Contains(err.Error(), "stream token metadata entry budget exceeded") {
				t.Fatalf("one-entry budget error = %v, want metadata entry limit", err)
			}
		})
	}

	aggregate, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxTokenMetadataEntries: 5})
	if err != nil {
		t.Fatal(err)
	}
	input := Array{
		Stream{Dictionary: Dictionary{}, IntegerTokens: map[string]Token{"Length": token}},
		Stream{Dictionary: Dictionary{}, ArrayIntegerTokens: map[string][]Token{"Values": {token}}},
		Stream{Dictionary: Dictionary{}, NestedIntegerTokens: map[string]Token{"DecodeParms.Predictor": token}},
	}
	state := referenceWalkState{}
	if _, err := aggregate.walkContext(context.Background(), input, 0, &state); err == nil || !strings.Contains(err.Error(), "stream token metadata entry budget exceeded") {
		t.Fatalf("mixed collection aggregate budget error = %v, want metadata entry limit", err)
	}
	if state.tokenMetadataEntries != 4 {
		t.Fatalf("reserved mixed-collection metadata entries = %d, want 4", state.tokenMetadataEntries)
	}
}


func TestReferenceResolverChecksCancellationBeforeCopyAllocations(t *testing.T) {
	tests := []struct {
		name string
		run  func(context.Context) error
	}{
		{
			name: "byte slice",
			run: func(ctx context.Context) error {
				_, err := cloneByteSliceContext(ctx, make([]byte, 1<<20))
				return err
			},
		},
		{
			name: "token map",
			run: func(ctx context.Context) error {
				_, err := cloneTokenMapContext(ctx, map[string]Token{"Length": {Raw: []byte("1")}})
				return err
			},
		},
		{
			name: "token slice map",
			run: func(ctx context.Context) error {
				_, err := cloneTokenSliceMapContext(ctx, map[string][]Token{"Values": {{Raw: []byte("1")}}})
				return err
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := &cancelAfterErrChecksContext{
				Context:     context.Background(),
				cancelAfter: 1,
			}
			err := tc.run(ctx)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("copy error = %v, want context.Canceled", err)
			}
			if ctx.checks != 2 {
				t.Fatalf("context Err() checks = %d, want cancellation at the pre-allocation check (2)", ctx.checks)
			}
		})
	}
}

func TestReferenceResolverChecksCancellationBeforePublishingResolvedGraph(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	input := Array{Number(1)}
	baseline := &cancelAfterErrChecksContext{
		Context:     context.Background(),
		cancelAfter: 1 << 30,
	}
	resolved, err := resolver.ResolveObjectContext(baseline, input)
	if err != nil {
		t.Fatalf("baseline ResolveObjectContext() error = %v", err)
	}
	baselineArray, ok := resolved.(Array)
	if !ok || len(baselineArray) != 1 || baselineArray[0] != Number(1) {
		t.Fatalf("baseline resolved object = %#v, want %#v", resolved, input)
	}
	if baseline.checks == 0 {
		t.Fatal("baseline did not check context")
	}

	ctx := &cancelAfterErrChecksContext{
		Context:     context.Background(),
		cancelAfter: baseline.checks - 1,
	}
	resolved, err = resolver.ResolveObjectContext(ctx, input)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ResolveObjectContext() error = %v, want context.Canceled", err)
	}
	if resolved != nil {
		t.Fatalf("ResolveObjectContext() returned partial graph %#v after cancellation", resolved)
	}
	if ctx.checks != baseline.checks {
		t.Fatalf("context Err() checks = %d, want cancellation at final publication check %d", ctx.checks, baseline.checks)
	}
}


func TestReferenceResolverCancellationOverridesCopyAndMetadataBudgetErrors(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	for _, tc := range []struct {
		name        string
		value       Object
		options     ReferenceResolverOptions
		cancelAfter int
	}{
		{
			name:        "stream data copy budget",
			value:       Stream{Dictionary: Dictionary{}, Data: []byte("ab")},
			options:     ReferenceResolverOptions{MaxCopiedBytes: 1},
			cancelAfter: 3,
		},
		{
			name: "stream token metadata copy budget",
			value: Stream{
				Dictionary: Dictionary{},
				IntegerTokens: map[string]Token{
					"Length": {Raw: []byte("ab"), Bytes: []byte("cd")},
				},
			},
			options:     ReferenceResolverOptions{MaxCopiedBytes: 3},
			cancelAfter: 6,
		},
		{
			name: "stream token metadata entry budget",
			value: Stream{
				Dictionary:    Dictionary{},
				IntegerTokens: map[string]Token{"Length": {}},
			},
			options:     ReferenceResolverOptions{MaxTokenMetadataEntries: 1},
			cancelAfter: 8,
		},
		{
			name:        "name copy budget",
			value:       Name([]byte("ab")),
			options:     ReferenceResolverOptions{MaxCopiedBytes: 1},
			cancelAfter: 1,
		},
		{
			name:        "string copy budget",
			value:       String([]byte("ab")),
			options:     ReferenceResolverOptions{MaxCopiedBytes: 1},
			cancelAfter: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resolver, err := NewReferenceResolver(objects, tc.options)
			if err != nil {
				t.Fatal(err)
			}
			ctx := &cancelAfterErrChecksContext{
				Context:     context.Background(),
				cancelAfter: tc.cancelAfter,
			}
			state := referenceWalkState{active: make(map[Reference]struct{})}
			resolved, err := resolver.walkContext(ctx, tc.value, 0, &state)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("walkContext() error = %v, want context.Canceled", err)
			}
			if resolved != nil {
				t.Fatalf("walkContext() returned partial object %#v after cancellation", resolved)
			}
			if ctx.checks != tc.cancelAfter+1 {
				t.Fatalf("context Err() checks = %d, want %d (cancellation at budget-error boundary)", ctx.checks, tc.cancelAfter+1)
			}
		})
	}
}

func TestReferenceResolverCancellationOverridesNestedObjectErrors(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name  string
		value Object
	}{
		{name: "array element", value: Array{nil}},
		{name: "dictionary value", value: Dictionary{"Invalid": nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := &cancelAfterErrChecksContext{
				Context:     context.Background(),
				cancelAfter: 4,
			}
			state := referenceWalkState{active: make(map[Reference]struct{})}
			resolved, err := resolver.walkContext(ctx, tc.value, 0, &state)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("walkContext() error = %v, want context.Canceled instead of nested object error", err)
			}
			if resolved != nil {
				t.Fatalf("walkContext() returned partial object %#v after cancellation", resolved)
			}
			if ctx.checks != 5 {
				t.Fatalf("context Err() checks = %d, want cancellation check at container error boundary (5)", ctx.checks)
			}
		})
	}
}


func TestReferenceResolverCancellationOverridesStreamDictionaryError(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{MaxDepth: 1})
	if err != nil {
		t.Fatal(err)
	}
	ctx := &cancelAfterErrChecksContext{
		Context:     context.Background(),
		cancelAfter: 3,
	}
	state := referenceWalkState{active: make(map[Reference]struct{})}
	resolved, err := resolver.walkContext(ctx, Stream{Dictionary: Dictionary{}}, 0, &state)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("walkContext() error = %v, want context.Canceled instead of nested dictionary depth error", err)
	}
	if resolved != nil {
		t.Fatalf("walkContext() returned partial object %#v after cancellation", resolved)
	}
	if ctx.checks != 4 {
		t.Fatalf("context Err() checks = %d, want cancellation check at stream dictionary error boundary (4)", ctx.checks)
	}
}

func TestReferenceResolverCancellationOverridesObjectLookupError(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	missing := Reference{ObjectNumber: 2}

	// Measure the lookup-error path without cancellation so the second run
	// cancels precisely at the new boundary after ResolveContext returns.
	baseline := &cancelAfterErrChecksContext{
		Context:     context.Background(),
		cancelAfter: int(^uint(0) >> 1),
	}
	_, baselineErr := resolver.ResolveObjectContext(baseline, missing)
	if baselineErr == nil || !strings.Contains(baselineErr.Error(), "absent from xref") {
		t.Fatalf("baseline lookup error = %v, want absent-from-xref diagnostic", baselineErr)
	}

	ctx := &cancelAfterErrChecksContext{
		Context:     context.Background(),
		cancelAfter: baseline.checks - 1,
	}
	resolved, err := resolver.ResolveObjectContext(ctx, missing)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ResolveObjectContext() error = %v, want context.Canceled instead of lookup error", err)
	}
	if resolved != nil {
		t.Fatalf("ResolveObjectContext() returned partial object %#v after cancellation", resolved)
	}
	if ctx.checks != baseline.checks {
		t.Fatalf("context Err() checks = %d, want %d (cancellation at lookup-error boundary)", ctx.checks, baseline.checks)
	}
}

func TestReferenceResolverCancellationOverridesNilObjectError(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := &cancelAfterErrChecksContext{
		Context:     context.Background(),
		cancelAfter: 1,
	}
	state := referenceWalkState{active: make(map[Reference]struct{})}
	resolved, err := resolver.walkContext(ctx, nil, 0, &state)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("walkContext() error = %v, want context.Canceled instead of nil-object error", err)
	}
	if resolved != nil {
		t.Fatalf("walkContext() returned partial object %#v after cancellation", resolved)
	}
	if ctx.checks != 2 {
		t.Fatalf("context Err() checks = %d, want cancellation check at nil-object error boundary (2)", ctx.checks)
	}
}

func TestReferenceResolverCancellationOverridesCycleError(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ref := Reference{ObjectNumber: 1}
	ctx := &cancelAfterErrChecksContext{
		Context:     context.Background(),
		cancelAfter: 1,
	}
	state := referenceWalkState{
		active: map[Reference]struct{}{ref: {}},
	}

	resolved, err := resolver.walkContext(ctx, ref, 0, &state)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("walkContext() error = %v, want context.Canceled instead of cycle error", err)
	}
	if resolved != nil {
		t.Fatalf("walkContext() returned partial object %#v after cancellation", resolved)
	}
	if ctx.checks != 2 {
		t.Fatalf("context Err() checks = %d, want cancellation check at cycle-error boundary (2)", ctx.checks)
	}
}


func TestReferenceResolverPreservesNilAndEmptyContainers(t *testing.T) {
	objects := resolverForObjects(t, "1 0 obj null endobj")
	resolver, err := NewReferenceResolver(objects, ReferenceResolverOptions{})
	if err != nil { t.Fatal(err) }

	resolved, err := resolver.ResolveObject(Array(nil))
	if err != nil { t.Fatalf("resolve nil array: %v", err) }
	array, ok := resolved.(Array)
	if !ok || array != nil { t.Fatalf("resolved nil array = %#v (%T), want nil Array", resolved, resolved) }

	resolved, err = resolver.ResolveObject(Array{})
	if err != nil { t.Fatalf("resolve empty array: %v", err) }
	array, ok = resolved.(Array)
	if !ok || array == nil || len(array) != 0 { t.Fatalf("resolved empty array = %#v (%T), want non-nil empty Array", resolved, resolved) }

	resolved, err = resolver.ResolveObject(Dictionary(nil))
	if err != nil { t.Fatalf("resolve nil dictionary: %v", err) }
	dictionary, ok := resolved.(Dictionary)
	if !ok || dictionary != nil { t.Fatalf("resolved nil dictionary = %#v (%T), want nil Dictionary", resolved, resolved) }

	resolved, err = resolver.ResolveObject(Dictionary{})
	if err != nil { t.Fatalf("resolve empty dictionary: %v", err) }
	dictionary, ok = resolved.(Dictionary)
	if !ok || dictionary == nil || len(dictionary) != 0 { t.Fatalf("resolved empty dictionary = %#v (%T), want non-nil empty Dictionary", resolved, resolved) }

	resolved, err = resolver.ResolveObject(Stream{Dictionary: nil})
	if err != nil { t.Fatalf("resolve stream with nil dictionary: %v", err) }
	stream, ok := resolved.(Stream)
	if !ok || stream.Dictionary != nil { t.Fatalf("resolved stream dictionary = %#v, want nil", stream.Dictionary) }
}
