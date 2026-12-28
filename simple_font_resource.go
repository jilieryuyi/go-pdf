package pdf

import (
	"context"
	"errors"
	"fmt"

	"github.com/jilieryuyi/go-pdf/internal/content"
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
	MaxCMapBytes int64
	CMap font.CMapOptions
	MaxFontProgramBytes int64
	SFNT font.SFNTOptions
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
	if d == nil {
		return nil, nilDocumentError("font", "PageSimpleFont")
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
	return d.simpleFontFromResourcesLocked(ctx, resources, resourceName, opts, "PageSimpleFont")
}

func (d *Document) simpleFontFromResourcesLocked(ctx context.Context, resources syntax.Dictionary, resourceName string, opts PageSimpleFontOptions, op string) (*font.SimpleFontResource, error) {
	rawFonts, exists := resources["Font"]
	if !exists {
		return nil, wrapError(ErrInvalidInput, "font", op, fmt.Errorf("resource scope has no /Font resources"))
	}
	fontsObject, err := resolvePDFValue(d.pdfState.objects, rawFonts)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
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
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, classifyOpenPDFParseError("font-object", op, err)
	}
	dict, ok := resolvedFont.(syntax.Dictionary)
	if !ok {
		return nil, wrapError(ErrMalformedPDF, "font", op, fmt.Errorf("font resource /%s resolves to %T, not a dictionary", resourceName, resolvedFont))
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
		return nil, classifyOpenPDFParseError("font-dictionary", op, err)
	}
	if err := ctx.Err(); err != nil { return nil, err }
	if rawToUnicode, exists := dict["ToUnicode"]; exists {
		stream, ok := rawToUnicode.(syntax.Stream)
		if !ok {
			return nil, wrapError(ErrMalformedPDF, "font", op, fmt.Errorf("/ToUnicode must resolve to a stream, got %T", rawToUnicode))
		}
		maxCMapBytes := opts.MaxCMapBytes
		if maxCMapBytes <= 0 { maxCMapBytes = 8 << 20 }
		filters, err := contentFilters(d.pdfState.objects, stream.Dictionary["Filter"], stream.Dictionary["DecodeParms"])
		if err != nil { return nil, classifyOpenPDFParseError("font-tounicode-filter", op, err) }
		decoded, err := content.DecodeWithBudget(stream.Data, filters, maxCMapBytes, func(n int64) (func(), error) {
			return d.budget.ReserveLease("decoded_bytes", n)
		})
		if err != nil { return nil, classifyOpenPDFParseError("font-tounicode-decode", op, err) }
		cmapOpts := opts.CMap
		if cmapOpts.MaxInputBytes <= 0 && maxCMapBytes <= int64(^uint(0)>>1) { cmapOpts.MaxInputBytes = int(maxCMapBytes) }
		resource.ToUnicode, err = font.ParseCMap(decoded, cmapOpts)
		if err != nil { return nil, classifyOpenPDFParseError("font-tounicode-cmap", op, err) }
	}

	// FontFile2 is the embedded TrueType outline program. Type1 and Type3
	// programs use different formats and are not interpreted as SFNT data.
	if rawDescriptor, exists := dict["FontDescriptor"]; exists {
		descriptor, ok := rawDescriptor.(syntax.Dictionary)
		if !ok {
			return nil, wrapError(ErrMalformedPDF, "font", op, fmt.Errorf("/FontDescriptor must resolve to a dictionary, got %T", rawDescriptor))
		}
		if rawProgram, exists := descriptor["FontFile2"]; exists {
			if resource.Subtype != "TrueType" {
				return nil, wrapError(ErrMalformedPDF, "font", op, fmt.Errorf("/FontFile2 is only valid for a TrueType simple font, got /%s", resource.Subtype))
			}
			stream, ok := rawProgram.(syntax.Stream)
			if !ok {
				return nil, wrapError(ErrMalformedPDF, "font", op, fmt.Errorf("/FontFile2 must resolve to a stream, got %T", rawProgram))
			}
			maxProgramBytes := opts.MaxFontProgramBytes
			if maxProgramBytes <= 0 {
				maxProgramBytes = 64 << 20
			}
			filters, err := contentFilters(d.pdfState.objects, stream.Dictionary["Filter"], stream.Dictionary["DecodeParms"])
			if err != nil {
				return nil, classifyOpenPDFParseError("font-program-filter", op, err)
			}
			decoded, err := content.DecodeWithBudget(stream.Data, filters, maxProgramBytes, func(n int64) (func(), error) {
				return d.budget.ReserveLease("decoded_bytes", n)
			})
			if err != nil {
				return nil, classifyOpenPDFParseError("font-program-decode", op, err)
			}
			program, err := font.ParseTrueTypeFontProgram(decoded, opts.SFNT)
			if err != nil {
				return nil, classifyOpenPDFParseError("font-program-truetype", op, err)
			}
			resource.TrueTypeProgram = program
		}
	}
	return resource, nil
}

// FormSimpleFont resolves a named font from a parsed Form XObject's resource scope.
func (d *Document) FormSimpleFont(form *FormXObject, resourceName string, opts PageSimpleFontOptions) (*font.SimpleFontResource, error) {
	return d.FormSimpleFontContext(context.Background(), form, resourceName, opts)
}

// FormSimpleFontContext is the cancellable Form-scoped font resolver.
func (d *Document) FormSimpleFontContext(ctx context.Context, form *FormXObject, resourceName string, opts PageSimpleFontOptions) (*font.SimpleFontResource, error) {
	if ctx == nil { return nil, wrapError(ErrInvalidInput, "font", "FormSimpleFont", fmt.Errorf("nil context")) }
	if d == nil { return nil, nilDocumentError("font", "FormSimpleFont") }
	if form == nil { return nil, wrapError(ErrInvalidInput, "font", "FormSimpleFont", fmt.Errorf("nil Form XObject")) }
	if resourceName == "" { return nil, wrapError(ErrInvalidInput, "font", "FormSimpleFont", fmt.Errorf("font resource name is empty")) }
	releaseTask, err := d.budget.AcquireTask(ctx)
	if err != nil { return nil, err }
	defer releaseTask()
	if err := ctx.Err(); err != nil { return nil, err }
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed { return nil, &Error{Code: ErrClosed, Stage: "font", Op: "FormSimpleFont", Offset: -1, Object: -1, Page: -1} }
	if d.pdfState == nil { return nil, wrapError(ErrInvalidInput, "font", "FormSimpleFont", fmt.Errorf("document was opened without OpenPDF")) }
	if form.owner != d { return nil, wrapError(ErrInvalidInput, "font", "FormSimpleFont", fmt.Errorf("Form XObject does not belong to this document")) }
	return d.simpleFontFromResourcesLocked(ctx, form.resources, resourceName, opts, "FormSimpleFont")
}
