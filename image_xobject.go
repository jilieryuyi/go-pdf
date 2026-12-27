package pdf

import (
	"context"
	"fmt"

	"github.com/jilieryuyi/go-pdf/internal/content"
	pdfimage "github.com/jilieryuyi/go-pdf/internal/image"
	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// ImageXObjectOptions bounds reference expansion, encoded stream input,
// decoded samples, and final RGBA output for one page image resource.
type ImageXObjectOptions struct {
	MaxReferenceDepth int
	MaxReferences int
	MaxObjectNodes int
	MaxMetadataBytes int64
	MaxEncodedBytes int64
	MaxPixels int64
	MaxSampleBytes int64
	MaxPixelBytes int64
}

// DecodedImage is a caller-owned row-major straight-alpha RGBA8 snapshot.
type DecodedImage struct {
	Width int
	Height int
	Pixels []byte
}

// DecodePageImageXObject resolves and decodes a named /Subtype /Image XObject.
// It supports the currently implemented device and Indexed color spaces and
// content filters. Image masks and unsupported codecs/color spaces fail
// explicitly. The returned pixel slice is independent of resolver cache data.
func (d *Document) DecodePageImageXObject(pageIndex int, resourceName string, opts ImageXObjectOptions) (*DecodedImage, error) {
	return d.DecodePageImageXObjectContext(context.Background(), pageIndex, resourceName, opts)
}

// DecodePageImageXObjectContext is the cancellable variant of
// DecodePageImageXObject.
func (d *Document) DecodePageImageXObjectContext(ctx context.Context, pageIndex int, resourceName string, opts ImageXObjectOptions) (*DecodedImage, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "image", "DecodePageImageXObject", fmt.Errorf("nil context"))
	}
	if resourceName == "" {
		return nil, wrapError(ErrInvalidInput, "image", "DecodePageImageXObject", fmt.Errorf("XObject resource name is empty"))
	}
	releaseTask, err := d.budget.AcquireTask(ctx)
	if err != nil { return nil, err }
	defer releaseTask()
	if err := ctx.Err(); err != nil { return nil, err }

	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		return nil, &Error{Code: ErrClosed, Stage: "image", Op: "DecodePageImageXObject", Offset: -1, Object: -1, Page: pageIndex}
	}
	if d.pdfState == nil {
		return nil, wrapError(ErrInvalidInput, "image", "DecodePageImageXObject", fmt.Errorf("document was opened without OpenPDF"))
	}
	if pageIndex < 0 || pageIndex >= len(d.pdfState.pageResources) {
		return nil, wrapError(ErrInvalidInput, "image", "DecodePageImageXObject", fmt.Errorf("page index %d out of range", pageIndex))
	}
	resources := d.pdfState.pageResources[pageIndex]
	rawCategory, ok := resources["XObject"]
	if !ok { return nil, wrapError(ErrInvalidInput, "image", "DecodePageImageXObject", fmt.Errorf("page has no /XObject resources")) }
	categoryValue, err := resolvePDFValue(d.pdfState.objects, rawCategory)
	if err != nil { return nil, classifyOpenPDFParseError("image-resources", "DecodePageImageXObject", err) }
	category, ok := categoryValue.(syntax.Dictionary)
	if !ok { return nil, wrapError(ErrMalformedPDF, "image-resources", "DecodePageImageXObject", fmt.Errorf("/XObject resource category is %T, not a dictionary", categoryValue)) }
	raw, ok := category[resourceName]
	if !ok { return nil, wrapError(ErrInvalidInput, "image", "DecodePageImageXObject", fmt.Errorf("XObject resource /%s does not exist", resourceName)) }
	ref, ok := raw.(syntax.Reference)
	if !ok { return nil, wrapError(ErrMalformedPDF, "image", "DecodePageImageXObject", fmt.Errorf("XObject /%s must be an indirect stream reference", resourceName)) }
	indirect, err := d.pdfState.objects.ResolveContext(ctx, ref)
	if err != nil { return nil, classifyOpenPDFParseError("image-object", "DecodePageImageXObject", err) }
	stream, ok := indirect.Value.(syntax.Stream)
	if !ok { return nil, wrapError(ErrMalformedPDF, "image-object", "DecodePageImageXObject", fmt.Errorf("XObject /%s resolves to %T, not a stream", resourceName, indirect.Value)) }
	if subtype, ok := stream.Dictionary["Subtype"].(syntax.Name); !ok || string(subtype) != "Image" {
		return nil, wrapError(ErrUnsupported, "image-object", "DecodePageImageXObject", fmt.Errorf("XObject /%s is not a /Subtype /Image", resourceName))
	}
	if rawMask, exists := stream.Dictionary["Mask"]; exists {
		if _, isNull := rawMask.(syntax.Null); !isNull {
			return nil, wrapError(ErrUnsupported, "image", "DecodePageImageXObject", fmt.Errorf("image /Mask color-key or explicit masks are not yet supported"))
		}
	}
	if rawMask, exists := stream.Dictionary["SMask"]; exists {
		if name, isNone := rawMask.(syntax.Name); !isNone || string(name) != "None" {
			if _, isNull := rawMask.(syntax.Null); !isNull {
				return nil, wrapError(ErrUnsupported, "image", "DecodePageImageXObject", fmt.Errorf("image /SMask soft masks are not yet supported"))
			}
		}
	}
	if opts.MaxEncodedBytes <= 0 { opts.MaxEncodedBytes = 64 << 20 }
	if int64(len(stream.Data)) > opts.MaxEncodedBytes {
		return nil, &Error{Code: ErrResourceLimit, Stage: "image", Op: "DecodePageImageXObject", Offset: int64(stream.DataOffset), Object: int64(ref.ObjectNumber), Page: pageIndex, Err: fmt.Errorf("encoded image bytes %d exceed limit %d", len(stream.Data), opts.MaxEncodedBytes)}
	}
	maxDepth := opts.MaxReferenceDepth
	if maxDepth <= 0 { maxDepth = 32 }
	maxRefs := opts.MaxReferences
	if maxRefs <= 0 { maxRefs = 4096 }
	maxNodes := opts.MaxObjectNodes
	if maxNodes <= 0 { maxNodes = 16384 }
	maxMetadata := opts.MaxMetadataBytes
	if maxMetadata <= 0 { maxMetadata = 1 << 20 }
	resolver, err := syntax.NewReferenceResolver(d.pdfState.objects, syntax.ReferenceResolverOptions{
		MaxDepth: maxDepth, MaxObjects: maxRefs, MaxNodes: maxNodes, MaxCopiedBytes: maxMetadata,
	})
	if err != nil { return nil, wrapError(ErrInvalidInput, "image", "DecodePageImageXObject", err) }

	// Resolve only fields consumed by this decoder. In particular, do not
	// recursively expand /SMask or unrelated XObject graphs into memory.
	dictionary := make(syntax.Dictionary, 8)
	for _, key := range []string{"Width", "Height", "BitsPerComponent", "ColorSpace", "ImageMask", "Decode"} {
		value, exists := stream.Dictionary[key]
		if !exists { continue }
		resolved, resolveErr := resolver.ResolveObjectContext(ctx, value)
		if resolveErr != nil { return nil, classifyOpenPDFParseError("image-dictionary", "DecodePageImageXObject", fmt.Errorf("/%s: %w", key, resolveErr)) }
		dictionary[key] = resolved
	}
	filterValue := stream.Dictionary["Filter"]
	paramsValue := stream.Dictionary["DecodeParms"]
	if filterValue != nil {
		filterValue, err = resolver.ResolveObjectContext(ctx, filterValue)
		if err != nil { return nil, classifyOpenPDFParseError("image-filter", "DecodePageImageXObject", err) }
	}
	if paramsValue != nil {
		paramsValue, err = resolver.ResolveObjectContext(ctx, paramsValue)
		if err != nil { return nil, classifyOpenPDFParseError("image-filter", "DecodePageImageXObject", err) }
	}
	filters, err := contentFilters(nil, filterValue, paramsValue)
	if err != nil { return nil, wrapError(ErrUnsupported, "image-filter", "DecodePageImageXObject", err) }

	spec, err := pdfimage.InspectInlineImage(dictionary, pdfimage.InlineOptions{
		MaxPixels: opts.MaxPixels, MaxSampleBytes: opts.MaxSampleBytes,
	})
	if err != nil { return nil, wrapError(ErrMalformedPDF, "image-dictionary", "DecodePageImageXObject", err) }
	if spec.ImageMask {
		return nil, wrapError(ErrUnsupported, "image", "DecodePageImageXObject", fmt.Errorf("image masks require graphics-state paint color"))
	}
	samples, err := content.DecodeWithBudget(stream.Data, filters, spec.SampleBytes, func(size int64) (func(), error) {
		return d.budget.ReserveLease("decoded_bytes", size)
	})
	if err != nil {
		if IsCode(err, ErrResourceLimit) { return nil, err }
		return nil, wrapError(ErrMalformedPDF, "image-decode", "DecodePageImageXObject", err)
	}
	pixelLimit := opts.MaxPixelBytes
	if pixelLimit <= 0 { pixelLimit = 512 << 20 }
	pixelCount := int64(spec.Width) * int64(spec.Height)
	if pixelCount > pixelLimit/4 {
		return nil, &Error{Code: ErrResourceLimit, Stage: "image", Op: "DecodePageImageXObject", Offset: int64(stream.DataOffset), Object: int64(ref.ObjectNumber), Page: pageIndex, Err: fmt.Errorf("RGBA image needs %d bytes, budget is %d", pixelCount*4, pixelLimit)}
	}
	pixels, err := pdfimage.ConvertInlineSamples(spec, dictionary, samples, pdfimage.PixelOptions{MaxPixelBytes: pixelLimit})
	if err != nil { return nil, wrapError(ErrMalformedPDF, "image-pixels", "DecodePageImageXObject", err) }
	if err := ctx.Err(); err != nil { return nil, err }
	return &DecodedImage{Width: spec.Width, Height: spec.Height, Pixels: pixels}, nil
}
