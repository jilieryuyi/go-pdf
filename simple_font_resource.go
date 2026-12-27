package pdf

import (
	"context"
	"errors"
	"fmt"

	"github.com/jilieryuyi/go-pdf/internal/font"
	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// PageSimpleFontOptions bounds indirect-object expansion for one simple-font
// resource. DefaultEncoding overrides the subtype-derived PDF default when
// non-zero.
type PageSimpleFontOptions struct {
	MaxReferenceDepth int
	MaxReferences     int
	MaxObjectNodes    int
	MaxCopiedBytes    int64
	DefaultEncoding  font.Encoding
}

// PageSimpleFont resolves and assembles a named simple-font page resource.
func (d *Document) PageSimpleFont(pageIndex int, resourceName string, opts PageSimpleFontOptions) (*font.SimpleFontResource, error) {
	return d.PageSimpleFontContext(context.Background(), pageIndex, resourceName, opts)
}

// PageSimpleFontContext is the cancellable variant of PageSimpleFont.
func (d *Document) PageSimpleFontContext(ctx context.Context, pageIndex int, resourceName string, opts PageSimpleFontOptions) (*font.SimpleFontResource, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "font", "PageSimpleFont", fmt.Errorf("nil context"))
	}
	if resourceName == "" {
		return nil, wrapError(ErrInvalidInput, "font", "PageSimpleFont", fmt.Errorf("font resource name is empty"))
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
		return nil, &Error{Code: ErrClosed, Stage: "font", Op: "PageSimpleFont", Offset: -1, Object: -1, Page: pageIndex}
	}
	if d.pdfState == nil {
		return nil, wrapError(ErrInvalidInput, "font", "PageSimpleFont", fmt.Errorf("document was opened without OpenPDF"))
	}
	if pageIndex < 0 || pageIndex >= len(d.pdfState.pageResources) {
		return nil, wrapError(ErrInvalidInput, "font", "PageSimpleFont", fmt.Errorf("page index %d out of range", pageIndex))
	}
	resources := d.pdfState.pageResources[pageIndex]
	rawFonts, exists := resources["Font"]
	if !exists {
		return nil, wrapError(ErrInvalidInput, "font", "PageSimpleFont", fmt.Errorf("page has no /Font resources"))
	}
	fontsObject, err := resolvePDFValue(d.pdfState.objects, rawFonts)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, classifyOpenPDFParseError("font-resources", "PageSimpleFont", err)
	}
	fonts, ok := fontsObject.(syntax.Dictionary)
	if !ok {
		return nil, wrapError(ErrMalformedPDF, "font-resources", "PageSimpleFont", fmt.Errorf("/Font resource is %T, not a dictionary", fontsObject))
	}
	rawFont, exists := fonts[resourceName]
	if !exists {
		return nil, wrapError(ErrInvalidInput, "font", "PageSimpleFont", fmt.Errorf("font resource /%s does not exist", resourceName))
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
		return nil, wrapError(ErrInvalidInput, "font", "PageSimpleFont", err)
	}
	resolvedFont, err := resolver.ResolveObjectContext(ctx, rawFont)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, classifyOpenPDFParseError("font-object", "PageSimpleFont", err)
	}
	dict, ok := resolvedFont.(syntax.Dictionary)
	if !ok {
		return nil, wrapError(ErrMalformedPDF, "font", "PageSimpleFont", fmt.Errorf("font resource /%s resolves to %T, not a dictionary", resourceName, resolvedFont))
	}

	defaultEncoding := opts.DefaultEncoding
	if defaultEncoding == 0 {
		subtype, _ := dict["Subtype"].(syntax.Name)
		baseFont, _ := dict["BaseFont"].(syntax.Name)
		switch {
		case string(baseFont) == "Symbol":
			defaultEncoding = font.Symbol
		case string(baseFont) == "ZapfDingbats":
			defaultEncoding = font.ZapfDingbats
		case string(subtype) == "TrueType":
			defaultEncoding = font.WinAnsi
		default:
			defaultEncoding = font.Standard
		}
	}
	resource, err := font.ParseSimpleFontDictionary(dict, defaultEncoding)
	if err != nil {
		return nil, classifyOpenPDFParseError("font-dictionary", "PageSimpleFont", err)
	}
	return resource, nil
}
