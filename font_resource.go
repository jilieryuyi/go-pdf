package pdf

import (
	"context"
	"errors"
	"fmt"

	"github.com/jilieryuyi/go-pdf/internal/content"
	"github.com/jilieryuyi/go-pdf/internal/font"
	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// PageType0FontOptions bounds recursive resource resolution and font stream
// decoding. Zero values use conservative document-oriented defaults.
type PageType0FontOptions struct {
	MaxReferenceDepth int
	MaxReferences     int
	MaxObjectNodes    int
	MaxCopiedBytes    int64
	MaxCMapBytes      int64
	MaxCIDToGIDBytes  int64
	MaxFontProgramBytes int64
	SFNT font.SFNTOptions
	CMap              font.CMapOptions
	Widths            font.CIDFontWidthOptions
	VerticalMetrics   font.CIDFontVerticalMetricsOptions
}

// PageType0Font resolves a named page Font resource and assembles it as a
// Type 0 font. Page resources are inherited during OpenPDF. All indirect
// references in the selected font object graph are expanded under explicit
// traversal and copy budgets; font streams are decoded with document accounting.
func (d *Document) PageType0Font(pageIndex int, resourceName string, opts PageType0FontOptions) (*font.Type0FontResource, error) {
	return d.PageType0FontContext(context.Background(), pageIndex, resourceName, opts)
}

// PageType0FontContext is the cancellable variant of PageType0Font.
func (d *Document) PageType0FontContext(ctx context.Context, pageIndex int, resourceName string, opts PageType0FontOptions) (*font.Type0FontResource, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "font", "PageType0Font", fmt.Errorf("nil context"))
	}
	if d == nil {
		return nil, nilDocumentError("font", "PageType0Font")
	}
	if resourceName == "" {
		return nil, wrapError(ErrInvalidInput, "font", "PageType0Font", fmt.Errorf("font resource name is empty"))
	}
	releaseTask, err := d.budget.AcquireTask(ctx)
	if err != nil {
		return nil, err
	}
	defer releaseTask()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		return nil, &Error{Code: ErrClosed, Stage: "font", Op: "PageType0Font", Offset: -1, Object: -1, Page: pageIndex}
	}
	if d.pdfState == nil {
		return nil, wrapError(ErrInvalidInput, "font", "PageType0Font", fmt.Errorf("document was opened without OpenPDF"))
	}
	if pageIndex < 0 || pageIndex >= len(d.pdfState.pageResources) {
		return nil, wrapError(ErrInvalidInput, "font", "PageType0Font", fmt.Errorf("page index %d out of range", pageIndex))
	}
	resources := d.pdfState.pageResources[pageIndex]
	return d.type0FontFromResourcesLocked(ctx, resources, resourceName, opts, "PageType0Font")
}

func (d *Document) type0FontFromResourcesLocked(ctx context.Context, resources syntax.Dictionary, resourceName string, opts PageType0FontOptions, op string) (*font.Type0FontResource, error) {
	rawFonts, exists := resources["Font"]
	if !exists {
		return nil, wrapError(ErrInvalidInput, "font", op, fmt.Errorf("resource scope has no /Font resources"))
	}
	fontsObject, err := resolvePDFValue(d.pdfState.objects, rawFonts)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) { return nil, err }
		return nil, classifyOpenPDFParseError("font-resources", op, err)
	}
	fonts, ok := fontsObject.(syntax.Dictionary)
	if !ok {
		return nil, wrapError(ErrMalformedPDF, "font-resources", op, fmt.Errorf("/Font resource is %T, not a dictionary", fontsObject))
	}
	rawFont, exists := fonts[resourceName]
	if !exists {
		return nil, wrapError(ErrInvalidInput, "font", op, fmt.Errorf("font resource /%s does not exist", resourceName))
	}

	maxDepth := opts.MaxReferenceDepth
	if maxDepth <= 0 { maxDepth = 64 }
	maxReferences := opts.MaxReferences
	if maxReferences <= 0 { maxReferences = 10000 }
	maxNodes := opts.MaxObjectNodes
	if maxNodes <= 0 { maxNodes = 100000 }
	maxCopied := opts.MaxCopiedBytes
	if maxCopied <= 0 { maxCopied = 64 << 20 }
	resolver, err := syntax.NewReferenceResolver(d.pdfState.objects, syntax.ReferenceResolverOptions{
		MaxDepth: maxDepth, MaxObjects: maxReferences,
		MaxNodes: maxNodes, MaxCopiedBytes: maxCopied,
	})
	if err != nil {
		return nil, wrapError(ErrInvalidInput, "font", op, err)
	}
	resolvedFont, err := resolver.ResolveObjectContext(ctx, rawFont)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) { return nil, err }
		return nil, classifyOpenPDFParseError("font-object", op, err)
	}
	dict, ok := resolvedFont.(syntax.Dictionary)
	if !ok {
		return nil, wrapError(ErrMalformedPDF, "font", op, fmt.Errorf("font resource /%s resolves to %T, not a dictionary", resourceName, resolvedFont))
	}

	decode := func(stream syntax.Stream, maxBytes int64) ([]byte, error) {
		if err := ctx.Err(); err != nil { return nil, err }
		filters, err := contentFilters(d.pdfState.objects, stream.Dictionary["Filter"], stream.Dictionary["DecodeParms"])
		if err != nil { return nil, err }
		return content.DecodeWithBudget(stream.Data, filters, maxBytes, func(n int64) (func(), error) {
			return d.budget.ReserveLease("decoded_bytes", n)
		})
	}
	resource, err := font.ParseType0FontDictionary(dict, font.Type0FontDictionaryOptions{
		MaxCMapBytes: opts.MaxCMapBytes,
		MaxCIDToGIDMapBytes: opts.MaxCIDToGIDBytes,
		MaxFontProgramBytes: opts.MaxFontProgramBytes,
		SFNT: opts.SFNT,
		CMap: opts.CMap, Widths: opts.Widths, VerticalMetrics: opts.VerticalMetrics,
		DecodeStream: decode,
	})
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) { return nil, err }
		return nil, classifyOpenPDFParseError("font-dictionary", op, err)
	}
	return resource, nil
}

// FormType0Font resolves a named font from a parsed Form XObject's resource scope.
func (d *Document) FormType0Font(form *FormXObject, resourceName string, opts PageType0FontOptions) (*font.Type0FontResource, error) {
	return d.FormType0FontContext(context.Background(), form, resourceName, opts)
}

// FormType0FontContext is the cancellable Form-scoped font resolver.
func (d *Document) FormType0FontContext(ctx context.Context, form *FormXObject, resourceName string, opts PageType0FontOptions) (*font.Type0FontResource, error) {
	if ctx == nil { return nil, wrapError(ErrInvalidInput, "font", "FormType0Font", fmt.Errorf("nil context")) }
	if d == nil { return nil, nilDocumentError("font", "FormType0Font") }
	if form == nil { return nil, wrapError(ErrInvalidInput, "font", "FormType0Font", fmt.Errorf("nil Form XObject")) }
	if resourceName == "" { return nil, wrapError(ErrInvalidInput, "font", "FormType0Font", fmt.Errorf("font resource name is empty")) }
	releaseTask, err := d.budget.AcquireTask(ctx)
	if err != nil { return nil, err }
	defer releaseTask()
	if err := ctx.Err(); err != nil { return nil, err }
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed { return nil, &Error{Code: ErrClosed, Stage: "font", Op: "FormType0Font", Offset: -1, Object: -1, Page: -1} }
	if d.pdfState == nil { return nil, wrapError(ErrInvalidInput, "font", "FormType0Font", fmt.Errorf("document was opened without OpenPDF")) }
	if form.owner != d { return nil, wrapError(ErrInvalidInput, "font", "FormType0Font", fmt.Errorf("Form XObject does not belong to this document")) }
	return d.type0FontFromResourcesLocked(ctx, form.resources, resourceName, opts, "FormType0Font")
}
