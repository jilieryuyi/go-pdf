package pdf

import (
	"context"
	"errors"
	"fmt"

	"github.com/jilieryuyi/go-pdf/internal/content"
	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// ContentParseOptions bounds page content decoding and operator parsing.
type ContentParseOptions struct {
	MaxDecodedBytes int64
	MaxInlineImageBytes int
	MaxTokenBytes int
	MaxDepth int
	MaxOperands int
	MaxOperations int
	MaxObjects int
	MaxGraphicsStateDepth int
}

// ContentValueKind identifies a parsed PDF content operand value.
type ContentValueKind string

const (
	ContentNumber ContentValueKind = "number"
	ContentName ContentValueKind = "name"
	ContentString ContentValueKind = "string"
	ContentBoolean ContentValueKind = "boolean"
	ContentNull ContentValueKind = "null"
	ContentArray ContentValueKind = "array"
	ContentDictionary ContentValueKind = "dictionary"
)

// ContentValue is a public, recursively typed content-stream operand.
// Name and String bytes are preserved without assuming UTF-8.
type ContentValue struct {
	Kind ContentValueKind
	Number float64
	Bytes []byte
	Boolean bool
	Array []ContentValue
	Dictionary map[string]ContentValue
}

// ContentOperation contains an operator and its preceding operands. For BI, the
// inline-image dictionary and opaque image bytes are populated; the payload is
// not decoded into pixels by this parser.
type ContentOperation struct {
	Name string
	Operands []ContentValue
	Offset int
	InlineImageDictionary map[string]ContentValue
	InlineImageData []byte
}

// ParsePageContents decodes and parses a page's complete Contents sequence.
func (d *Document) ParsePageContents(pageIndex int, opts ContentParseOptions) ([]ContentOperation, error) {
	return d.ParsePageContentsContext(context.Background(), pageIndex, opts)
}

// ParsePageContentsContext is the cancellable variant of ParsePageContents.
func (d *Document) ParsePageContentsContext(ctx context.Context, pageIndex int, opts ContentParseOptions) ([]ContentOperation, error) {
	if ctx == nil { return nil, wrapError(ErrInvalidInput, "content", "ParsePageContents", fmt.Errorf("nil context")) }
	if err := ctx.Err(); err != nil { return nil, err }
	if d == nil { return nil, nilDocumentError("content", "ParsePageContents") }
	maxDecoded := opts.MaxDecodedBytes
	if maxDecoded < 0 { return nil, wrapError(ErrInvalidInput, "content", "ParsePageContents", fmt.Errorf("decoded-byte budget cannot be negative")) }
	if maxDecoded == 0 { maxDecoded = 64 << 20 }
	if opts.MaxInlineImageBytes < 0 || opts.MaxTokenBytes < 0 || opts.MaxDepth < 0 || opts.MaxOperands < 0 || opts.MaxOperations < 0 || opts.MaxObjects < 0 {
		return nil, wrapError(ErrInvalidInput, "content", "ParsePageContents", fmt.Errorf("content parser limits cannot be negative"))
	}
	decoded, err := d.DecodePageContentsContext(ctx, pageIndex, maxDecoded)
	if err != nil { return nil, err }
	operations, err := content.ParseContext(ctx, decoded, content.Options{
		MaxTokenBytes: opts.MaxTokenBytes,
		MaxDepth: opts.MaxDepth,
		MaxOperands: opts.MaxOperands,
		MaxOperations: opts.MaxOperations,
		MaxObjects: opts.MaxObjects,
		MaxInlineImageBytes: opts.MaxInlineImageBytes,
	})
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) { return nil, err }
		if errors.Is(err, content.ErrOperationLimit) || errors.Is(err, content.ErrObjectLimit) {
			return nil, wrapError(ErrResourceLimit, "content", "ParsePageContents", err)
		}
		return nil, wrapError(ErrMalformedPDF, "content", "ParsePageContents", err)
	}
	out := make([]ContentOperation, 0, len(operations))
	for _, operation := range operations {
		if err := ctx.Err(); err != nil { return nil, err }
		converted := ContentOperation{Name: operation.Name, Offset: operation.Offset, Operands: make([]ContentValue, 0, len(operation.Operands)), InlineImageData: operation.InlineImageData}
		if operation.InlineImageDictionary != nil {
			converted.InlineImageDictionary = make(map[string]ContentValue, len(operation.InlineImageDictionary))
			for key, item := range operation.InlineImageDictionary {
				if err := ctx.Err(); err != nil { return nil, err }
				value, err := publicContentValueContext(ctx, item)
				if err != nil {
					if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) { return nil, err }
					return nil, wrapError(ErrMalformedPDF, "content", "ParsePageContents", fmt.Errorf("inline image dictionary key %q: %w", key, err))
				}
				converted.InlineImageDictionary[key] = value
			}
		}
		for _, operand := range operation.Operands {
			if err := ctx.Err(); err != nil { return nil, err }
			value, err := publicContentValueContext(ctx, operand)
			if err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) { return nil, err }
				return nil, wrapError(ErrMalformedPDF, "content", "ParsePageContents", err)
			}
			converted.Operands = append(converted.Operands, value)
		}
		out = append(out, converted)
	}
	return out, nil
}

func publicContentValue(object syntax.Object) (ContentValue, error) {
	return publicContentValueContext(context.Background(), object)
}

func publicContentValueContext(ctx context.Context, object syntax.Object) (ContentValue, error) {
	if ctx == nil { return ContentValue{}, fmt.Errorf("nil context") }
	if err := ctx.Err(); err != nil { return ContentValue{}, err }
	switch value := object.(type) {
	case syntax.Number:
		return ContentValue{Kind: ContentNumber, Number: float64(value)}, nil
	case syntax.Name:
		return ContentValue{Kind: ContentName, Bytes: value}, nil
	case syntax.String:
		return ContentValue{Kind: ContentString, Bytes: value}, nil
	case syntax.Boolean:
		return ContentValue{Kind: ContentBoolean, Boolean: bool(value)}, nil
	case syntax.Null:
		return ContentValue{Kind: ContentNull}, nil
	case syntax.Array:
		out := ContentValue{Kind: ContentArray, Array: make([]ContentValue, 0, len(value))}
		for _, item := range value {
			if err := ctx.Err(); err != nil { return ContentValue{}, err }
			converted, err := publicContentValueContext(ctx, item)
			if err != nil { return ContentValue{}, err }
			out.Array = append(out.Array, converted)
		}
		return out, nil
	case syntax.Dictionary:
		out := ContentValue{Kind: ContentDictionary, Dictionary: make(map[string]ContentValue, len(value))}
		for key, item := range value {
			if err := ctx.Err(); err != nil { return ContentValue{}, err }
			converted, err := publicContentValueContext(ctx, item)
			if err != nil { return ContentValue{}, fmt.Errorf("dictionary key %q: %w", key, err) }
			out.Dictionary[key] = converted
		}
		return out, nil
	default:
		return ContentValue{}, fmt.Errorf("unsupported content operand type %T", object)
	}
}
