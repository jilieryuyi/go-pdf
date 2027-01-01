package content

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// Options bounds content-stream tokenization and operation construction.
type Options struct {
	MaxTokenBytes       int
	MaxInlineImageBytes int
	MaxDepth            int
	MaxOperands         int
	MaxOperations       int
	MaxObjects          int
}

// Operation is one content-stream operator and its preceding operands.
// Offset is the byte offset of the operator token in the supplied stream.
// Inline-image fields are populated only for the BI operation.
// Content parser limits have hard ceilings even when callers request larger values.
// ErrOperationLimit reports that a content stream exceeded its configured operator-record limit.
var ErrOperationLimit = errors.New("content operation limit exceeded")

// ErrObjectLimit reports that a content stream exceeded its configured object limit.
var ErrObjectLimit = errors.New("content object limit exceeded")

const (
	maxTokenBytesBudget       = 16 << 20
	maxInlineImageBytesBudget = 64 << 20
	maxDepthBudget            = 256
	maxOperandsBudget         = 4096
	maxOperationsBudget       = 1 << 20
	maxObjectsBudget          = 1 << 20
)

type Operation struct {
	Name                   string
	Operands               []syntax.Object
	Offset                 int
	InlineImageDictionary  syntax.Dictionary
	InlineImageData        []byte
}

// normalizeOptions preserves smaller caller limits and clamps every dimension
// to a hard parser ceiling so configuration cannot disable resource protection.
func normalizeOptions(opts Options) Options {
	if opts.MaxTokenBytes <= 0 || opts.MaxTokenBytes > maxTokenBytesBudget {
		opts.MaxTokenBytes = maxTokenBytesBudget
	}
	if opts.MaxInlineImageBytes <= 0 || opts.MaxInlineImageBytes > maxInlineImageBytesBudget {
		opts.MaxInlineImageBytes = maxInlineImageBytesBudget
	}
	if opts.MaxDepth <= 0 {
		opts.MaxDepth = 64
	} else if opts.MaxDepth > maxDepthBudget {
		opts.MaxDepth = maxDepthBudget
	}
	if opts.MaxOperands <= 0 || opts.MaxOperands > maxOperandsBudget {
		opts.MaxOperands = maxOperandsBudget
	}
	if opts.MaxOperations <= 0 || opts.MaxOperations > maxOperationsBudget {
		opts.MaxOperations = maxOperationsBudget
	}
	if opts.MaxObjects <= 0 || opts.MaxObjects > maxObjectsBudget {
		opts.MaxObjects = maxObjectsBudget
	}
	return opts
}

// Parse converts a decoded PDF content stream into operator records.
// Inline image data is retained as opaque bytes and is not decoded here.
func Parse(data []byte, opts Options) ([]Operation, error) {
	return ParseContext(context.Background(), data, opts)
}

// ParseContext parses a content stream while observing cancellation during
// tokenization, recursive object construction, and inline-image data scanning.
// Cancellation is returned to the caller without leaving the lexer in a
// partially advanced state.
func ParseContext(ctx context.Context, data []byte, opts Options) ([]Operation, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	opts = normalizeOptions(opts)
	p := parser{lexer: syntax.NewLexer(data, syntax.LexerOptions{MaxTokenBytes: opts.MaxTokenBytes}), opts: opts, ctx: ctx}
	operations := make([]Operation, 0)
	operands := make([]syntax.Object, 0)
	for {
		token, err := p.next()
		if err != nil { return nil, err }
		switch token.Kind {
		case syntax.TokenEOF:
			if len(operands) != 0 { return nil, fmt.Errorf("content stream ends with %d unconsumed operands at byte %d", len(operands), token.Offset) }
			// The lexer checks cancellation while producing EOF. Check once more
			// at the public return boundary so a completed operation list is not
			// published if cancellation becomes observable during finalization.
			if err := p.checkContext(); err != nil { return nil, err }
			return operations, nil
		case syntax.TokenKeyword:
			switch {
			case bytes.Equal(token.Raw, []byte("true")):
				if len(operands) >= opts.MaxOperands { return nil, fmt.Errorf("content operand limit exceeds %d at byte %d", opts.MaxOperands, token.Offset) }
				if err := p.addObject(token.Offset); err != nil { return nil, err }
				operands, err = appendContentOperandContext(p.ctx, operands, syntax.Boolean(true), opts.MaxOperands)
				if err != nil { return nil, err }
			case bytes.Equal(token.Raw, []byte("false")):
				if len(operands) >= opts.MaxOperands { return nil, fmt.Errorf("content operand limit exceeds %d at byte %d", opts.MaxOperands, token.Offset) }
				if err := p.addObject(token.Offset); err != nil { return nil, err }
				operands, err = appendContentOperandContext(p.ctx, operands, syntax.Boolean(false), opts.MaxOperands)
				if err != nil { return nil, err }
			case bytes.Equal(token.Raw, []byte("null")):
				if len(operands) >= opts.MaxOperands { return nil, fmt.Errorf("content operand limit exceeds %d at byte %d", opts.MaxOperands, token.Offset) }
				if err := p.addObject(token.Offset); err != nil { return nil, err }
				operands, err = appendContentOperandContext(p.ctx, operands, syntax.Null{}, opts.MaxOperands)
				if err != nil { return nil, err }
			case bytes.Equal(token.Raw, []byte("BI")):
				if len(operations) >= opts.MaxOperations { return nil, fmt.Errorf("content operation limit exceeds %d: %w", opts.MaxOperations, ErrOperationLimit) }
				if len(operands) != 0 {
					return nil, fmt.Errorf("inline image BI at byte %d has %d preceding operands", token.Offset, len(operands))
				}
				dictionary, imageData, err := p.inlineImage(token.Offset)
				if err != nil { return nil, err }
				operations, err = appendContentOperationContext(p.ctx, operations, Operation{Name: "BI", Offset: token.Offset, InlineImageDictionary: dictionary, InlineImageData: imageData}, opts.MaxOperations)
				if err != nil {
					return nil, err
				}
			default:
				if len(operations) >= opts.MaxOperations { return nil, fmt.Errorf("content operation limit exceeds %d: %w", opts.MaxOperations, ErrOperationLimit) }
				// Transfer the operand slice to the completed operation. Reusing
				// its backing array would mutate operands already stored above.
				name, err := contentTokenStringContext(p.ctx, token.Raw)
				if err != nil {
					return nil, err
				}
				operations, err = appendContentOperationContext(p.ctx, operations, Operation{Name: name, Operands: operands, Offset: token.Offset}, opts.MaxOperations)
				if err != nil {
					return nil, err
				}
				operands = nil
			}
		default:
			if len(operands) >= opts.MaxOperands { return nil, fmt.Errorf("content operand limit exceeds %d at byte %d", opts.MaxOperands, token.Offset) }
			value, err := p.value(token, 0)
			if err != nil { return nil, err }
			operands, err = appendContentOperandContext(p.ctx, operands, value, opts.MaxOperands)
			if err != nil { return nil, err }
		}
	}
}

// appendContentOperandContext retains one top-level operand while keeping
// backing-array growth responsive to cancellation. Operand slices can retain
// nested arrays and dictionaries, so a replacement allocation is a meaningful
// resource boundary even though the operand count is independently bounded.
func appendContentOperandContext(ctx context.Context, operands []syntax.Object, operand syntax.Object, maxOperands int) ([]syntax.Object, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(operands) == cap(operands) {
		nextCapacity := cap(operands) * 2
		if nextCapacity == 0 {
			nextCapacity = 1
		}
		if nextCapacity > maxOperands {
			nextCapacity = maxOperands
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		grown := make([]syntax.Object, len(operands), nextCapacity)
		copy(grown, operands)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		operands = grown
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return append(operands, operand), nil
}

// appendContentArrayContext grows a nested PDF array with cancellation
// checkpoints around replacement allocation and copying.
// contentTokenStringContext checks cancellation around the byte-to-string
// copy used for retained operator names and dictionary keys. The conversion
// itself is indivisible.
func contentTokenStringContext(ctx context.Context, token []byte) (string, error) {
	if ctx == nil {
		return "", fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	value := string(token)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return value, nil
}

// contentDictionaryKeyContext retains the dictionary-specific call site while
// sharing the cancellation-aware byte-to-string conversion.
func contentDictionaryKeyContext(ctx context.Context, key []byte) (string, error) {
	return contentTokenStringContext(ctx, key)
}

func appendContentArrayContext(ctx context.Context, values syntax.Array, value syntax.Object, maxElements int) (syntax.Array, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(values) == cap(values) {
		nextCapacity := cap(values) * 2
		if nextCapacity == 0 {
			nextCapacity = 1
		}
		if nextCapacity > maxElements {
			nextCapacity = maxElements
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		grown := make(syntax.Array, len(values), nextCapacity)
		copy(grown, values)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		values = grown
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return append(values, value), nil
}

// setContentDictionaryEntryContext brackets Go's atomic map insertion with
// cancellation checks. Go does not expose dictionary/map bucket growth, so
// cancellation cannot be polled from inside the runtime's insertion operation.
func setContentDictionaryEntryContext(ctx context.Context, values syntax.Dictionary, key string, value syntax.Object) error {
	if ctx == nil {
		return fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	values[key] = value
	return ctx.Err()
}

func appendContentOperationContext(ctx context.Context, operations []Operation, operation Operation, maxOperations int) ([]Operation, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(operations) == cap(operations) {
		nextCapacity := cap(operations) * 2
		if nextCapacity == 0 {
			nextCapacity = 1
		}
		if nextCapacity > maxOperations {
			nextCapacity = maxOperations
		}
		// Operation records can retain large operand graphs. Check again at
		// the allocation boundary so cancellation after admission avoids the
		// potentially large replacement backing array.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		grown := make([]Operation, len(operations), nextCapacity)
		copy(grown, operations)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		operations = grown
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return append(operations, operation), nil
}

type parser struct {
	lexer *syntax.Lexer
	opts Options
	ctx context.Context
	objects int
}

func (p *parser) next() (syntax.Token, error) { return p.lexer.NextContext(p.ctx) }

func (p *parser) checkContext() error {
	if p.ctx == nil {
		return fmt.Errorf("nil context")
	}
	return p.ctx.Err()
}

func (p *parser) addObject(offset int) error {
	p.objects++
	if p.objects > p.opts.MaxObjects { return fmt.Errorf("content object limit exceeds %d at byte %d: %w", p.opts.MaxObjects, offset, ErrObjectLimit) }
	return nil
}

func (p *parser) inlineImage(offset int) (syntax.Dictionary, []byte, error) {
	if err := p.addObject(offset); err != nil { return nil, nil, err }
	if err := p.checkContext(); err != nil { return nil, nil, err }
	dictionary := make(syntax.Dictionary)
	for {
		allowMissingSeparator := inlineImageAllowsMissingIDSeparator(dictionary)
		if key, ok, err := p.lexer.NextInlineImageIDContext(p.ctx, allowMissingSeparator); err != nil {
			return nil, nil, err
		} else if ok {
			data, err := p.lexer.ReadInlineImageDataAfterIDContext(p.ctx, key, p.opts.MaxInlineImageBytes, allowMissingSeparator)
			if err != nil { return nil, nil, fmt.Errorf("inline image at byte %d: %w", offset, err) }
			return dictionary, data, nil
		}
		key, err := p.next()
		if err != nil { return nil, nil, err }
		if key.Kind == syntax.TokenEOF { return nil, nil, fmt.Errorf("inline image at byte %d has no ID operator", offset) }
		if key.Kind != syntax.TokenName { return nil, nil, fmt.Errorf("inline image dictionary key must be a name at byte %d", key.Offset) }
		if len(dictionary) >= p.opts.MaxOperands { return nil, nil, fmt.Errorf("inline image dictionary entry limit exceeds %d at byte %d", p.opts.MaxOperands, offset) }
		if err := p.addObject(key.Offset); err != nil { return nil, nil, err }
		name, err := contentDictionaryKeyContext(p.ctx, key.Bytes)
		if err != nil {
			return nil, nil, err
		}
		if _, exists := dictionary[name]; exists { return nil, nil, fmt.Errorf("duplicate inline image dictionary key %q at byte %d", name, key.Offset) }
		valueToken, err := p.next()
		if err != nil { return nil, nil, err }
		if valueToken.Kind == syntax.TokenEOF || valueToken.Kind == syntax.TokenKeyword && bytes.Equal(valueToken.Raw, []byte("ID")) {
			return nil, nil, fmt.Errorf("inline image dictionary key %q has no value at byte %d", name, key.Offset)
		}
		// The inline-image dictionary is itself the root container, so its
		// values begin one level below it, just like ordinary dictionaries.
		value, err := p.value(valueToken, 1)
		if err != nil { return nil, nil, fmt.Errorf("inline image dictionary key %q: %w", name, err) }
		if err := setContentDictionaryEntryContext(p.ctx, dictionary, name, value); err != nil {
			return nil, nil, err
		}
	}
}

func inlineImageAllowsMissingIDSeparator(dictionary syntax.Dictionary) bool {
	// The abbreviated key takes precedence when both forms are present.
	filter, ok := dictionary["F"]
	if !ok { filter = dictionary["Filter"] }
	var first syntax.Name
	switch value := filter.(type) {
	case syntax.Name:
		first = value
	case syntax.Array:
		if len(value) == 0 { return false }
		// Filter arrays are listed in decoding order. The first filter reads
		// the encoded bytes immediately following ID, so only it can use the
		// ASCIIHex/ASCII85 missing-separator exception.
		name, ok := value[0].(syntax.Name)
		if !ok { return false }
		first = name
	default:
		return false
	}
	switch {
	case bytes.Equal(first, []byte("AHx")), bytes.Equal(first, []byte("ASCIIHexDecode")), bytes.Equal(first, []byte("A85")), bytes.Equal(first, []byte("ASCII85Decode")):
		return true
	default:
		return false
	}
}

func (p *parser) value(token syntax.Token, depth int) (syntax.Object, error) {
	if err := p.addObject(token.Offset); err != nil { return nil, err }
	if depth > p.opts.MaxDepth || depth == p.opts.MaxDepth && (token.Kind == syntax.TokenArrayStart || token.Kind == syntax.TokenDictStart) {
		return nil, fmt.Errorf("content object nesting exceeds limit %d at byte %d", p.opts.MaxDepth, token.Offset)
	}
	switch token.Kind {
	case syntax.TokenNumber:
		return syntax.Number(token.Number), nil
	case syntax.TokenName:
		return syntax.Name(token.Bytes), nil
	case syntax.TokenLiteralString, syntax.TokenHexString:
		return syntax.String(token.Bytes), nil
	case syntax.TokenKeyword:
		switch {
		case bytes.Equal(token.Raw, []byte("true")): return syntax.Boolean(true), nil
		case bytes.Equal(token.Raw, []byte("false")): return syntax.Boolean(false), nil
		case bytes.Equal(token.Raw, []byte("null")): return syntax.Null{}, nil
		default: return nil, fmt.Errorf("unexpected keyword %q in content object at byte %d", token.Raw, token.Offset)
		}
	case syntax.TokenArrayStart:
		if err := p.checkContext(); err != nil { return nil, err }
		values := make(syntax.Array, 0)
		for {
			next, err := p.next()
			if err != nil { return nil, err }
			if next.Kind == syntax.TokenArrayEnd { return values, nil }
			if next.Kind == syntax.TokenEOF { return nil, fmt.Errorf("unterminated content array at byte %d", token.Offset) }
			if len(values) >= p.opts.MaxOperands { return nil, fmt.Errorf("content array element limit exceeds %d at byte %d", p.opts.MaxOperands, token.Offset) }
			value, err := p.value(next, depth+1)
			if err != nil { return nil, err }
			values, err = appendContentArrayContext(p.ctx, values, value, p.opts.MaxOperands)
			if err != nil { return nil, err }
		}
	case syntax.TokenDictStart:
		if err := p.checkContext(); err != nil { return nil, err }
		values := make(syntax.Dictionary)
		for {
			key, err := p.next()
			if err != nil { return nil, err }
			if key.Kind == syntax.TokenDictEnd { return values, nil }
			if key.Kind == syntax.TokenEOF { return nil, fmt.Errorf("unterminated content dictionary at byte %d", token.Offset) }
			if key.Kind != syntax.TokenName { return nil, fmt.Errorf("content dictionary key must be a name at byte %d", key.Offset) }
			if len(values) >= p.opts.MaxOperands { return nil, fmt.Errorf("content dictionary entry limit exceeds %d at byte %d", p.opts.MaxOperands, token.Offset) }
			if err := p.addObject(key.Offset); err != nil { return nil, err }
			name, err := contentDictionaryKeyContext(p.ctx, key.Bytes)
			if err != nil {
				return nil, err
			}
			if _, exists := values[name]; exists { return nil, fmt.Errorf("duplicate content dictionary key %q at byte %d", name, key.Offset) }
			raw, err := p.next()
			if err != nil { return nil, err }
			if raw.Kind == syntax.TokenEOF || raw.Kind == syntax.TokenDictEnd { return nil, fmt.Errorf("missing value for content dictionary key %q at byte %d", name, key.Offset) }
			value, err := p.value(raw, depth+1)
			if err != nil { return nil, err }
			if err := setContentDictionaryEntryContext(p.ctx, values, name, value); err != nil {
				return nil, err
			}
		}
	default:
		return nil, fmt.Errorf("unexpected content operand token at byte %d", token.Offset)
	}
}
