package pdf

import (
	"context"
	"errors"
	"fmt"
	"math"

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
	// MaxTotalPixelBytes bounds the sum of decoded RGBA bytes retained by one
	// image DisplayList builder. Zero selects DefaultMaxTotalImagePixelBytes.
	MaxTotalPixelBytes int64
}

// DefaultMaxTotalImagePixelBytes bounds retained decoded image data per
// DisplayList build, independently of the per-image pixel limit.
const DefaultMaxTotalImagePixelBytes int64 = 512 << 20

func totalImagePixelBudget(opts ImageXObjectOptions) (int64, error) {
	if opts.MaxTotalPixelBytes < 0 {
		return 0, fmt.Errorf("total image pixel-byte budget cannot be negative")
	}
	if opts.MaxTotalPixelBytes == 0 {
		return DefaultMaxTotalImagePixelBytes, nil
	}
	return opts.MaxTotalPixelBytes, nil
}

func imageOptionsWithRemainingPixelBudget(opts ImageXObjectOptions, remaining int64) (ImageXObjectOptions, error) {
	if remaining <= 0 {
		return opts, fmt.Errorf("total image pixel-byte budget exhausted")
	}
	if opts.MaxPixelBytes <= 0 || opts.MaxPixelBytes > remaining {
		opts.MaxPixelBytes = remaining
	}
	return opts, nil
}

// DecodedImage is a caller-owned row-major straight-alpha RGBA8 snapshot.
type DecodedImage struct {
	Width int
	Height int
	Pixels []byte
}


func (d *Document) pageXObjectSubtype(pageIndex int, resourceName string) (string, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		return "", &Error{Code: ErrClosed, Stage: "image", Op: "pageXObjectSubtype", Offset: -1, Object: -1, Page: pageIndex}
	}
	if d.pdfState == nil {
		return "", wrapError(ErrInvalidInput, "image", "pageXObjectSubtype", fmt.Errorf("document was opened without OpenPDF"))
	}
	if pageIndex < 0 || pageIndex >= len(d.pdfState.pageResources) {
		return "", wrapError(ErrInvalidInput, "image", "pageXObjectSubtype", fmt.Errorf("page index %d out of range", pageIndex))
	}
	resources := d.pdfState.pageResources[pageIndex]
	rawCategory, ok := resources["XObject"]
	if !ok {
		return "", wrapError(ErrInvalidInput, "image", "pageXObjectSubtype", fmt.Errorf("page has no /XObject resources"))
	}
	categoryValue, err := resolvePDFValue(d.pdfState.objects, rawCategory)
	if err != nil {
		return "", classifyOpenPDFParseError("image-resources", "pageXObjectSubtype", err)
	}
	category, ok := categoryValue.(syntax.Dictionary)
	if !ok {
		return "", wrapError(ErrMalformedPDF, "image-resources", "pageXObjectSubtype", fmt.Errorf("/XObject resource category is %T, not a dictionary", categoryValue))
	}
	raw, ok := category[resourceName]
	if !ok {
		return "", wrapError(ErrInvalidInput, "image", "pageXObjectSubtype", fmt.Errorf("XObject resource /%s does not exist", resourceName))
	}
	ref, ok := raw.(syntax.Reference)
	if !ok {
		return "", wrapError(ErrMalformedPDF, "image-resources", "pageXObjectSubtype", fmt.Errorf("XObject /%s must be an indirect stream reference", resourceName))
	}
	indirect, err := d.pdfState.objects.Resolve(ref)
	if err != nil {
		return "", classifyOpenPDFParseError("image-object", "pageXObjectSubtype", err)
	}
	stream, ok := indirect.Value.(syntax.Stream)
	if !ok {
		return "", wrapError(ErrMalformedPDF, "image-object", "pageXObjectSubtype", fmt.Errorf("XObject /%s resolves to %T, not a stream", resourceName, indirect.Value))
	}
	subtype, ok := stream.Dictionary["Subtype"].(syntax.Name)
	if !ok {
		return "", wrapError(ErrMalformedPDF, "image-object", "pageXObjectSubtype", fmt.Errorf("XObject /%s has no valid /Subtype", resourceName))
	}
	return string(subtype), nil
}

// DecodePageImageXObject resolves and decodes a named /Subtype /Image XObject.
// It supports the currently implemented device and Indexed color spaces,
// content filters, color-key masks, soft masks, and referenced stencil masks.
// A top-level stencil image still requires graphics-state paint color and is
// rejected by this standalone RGBA decoder. The returned pixels are independent
// of resolver cache data.
func (d *Document) DecodePageImageXObject(pageIndex int, resourceName string, opts ImageXObjectOptions) (*DecodedImage, error) {
	return d.DecodePageImageXObjectContext(context.Background(), pageIndex, resourceName, opts)
}

// DecodePageImageXObjectContext is the cancellable variant of
// DecodePageImageXObject.
func (d *Document) DecodePageImageXObjectContext(ctx context.Context, pageIndex int, resourceName string, opts ImageXObjectOptions) (*DecodedImage, error) {
	if d == nil {
		return nil, nilDocumentError("image", "DecodePageImageXObject")
	}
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
	return d.decodeImageXObjectStreamContext(ctx, stream, ref, pageIndex, resourceName, opts)
}

// decodeImageXObjectStreamContext decodes an already-resolved Image XObject.
// Keeping resource lookup outside this helper lets page and nested-Form
// resource scopes share identical validation, decoding, and memory budgets.
func imageDecodeContextError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return err
}

func classifyImageColorSpaceError(ctx context.Context, err error) error {
	if ctx == nil {
		return wrapError(ErrInvalidInput, "image-color-space", "DecodePageImageXObject", fmt.Errorf("nil context"))
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if IsCode(err, ErrResourceLimit) || IsCode(err, ErrUnsupported) {
		return err
	}
	return wrapError(ErrMalformedPDF, "image-color-space", "DecodePageImageXObject", err)
}

func (d *Document) decodeImageXObjectStreamContext(ctx context.Context, stream syntax.Stream, ref syntax.Reference, pageIndex int, resourceName string, opts ImageXObjectOptions) (*DecodedImage, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "image", "DecodePageImageXObject", fmt.Errorf("nil context"))
	}
	if err := ctx.Err(); err != nil { return nil, err }
	if subtype, ok := stream.Dictionary["Subtype"].(syntax.Name); !ok || string(subtype) != "Image" {
		return nil, wrapError(ErrUnsupported, "image-object", "DecodePageImageXObject", fmt.Errorf("XObject /%s is not a /Subtype /Image", resourceName))
	}
	// Resolve /Mask before classifying it: malformed scalar values must not be
	// confused with valid-but-unimplemented explicit image-mask streams.
	// An active /SMask takes precedence over /Mask. Otherwise resolve the
	// latter below and distinguish an unsupported image-mask stream from an
	// invalid value instead of reporting every non-array as malformed.
	softMaskOverridesColorKey := false
	if rawSoftMask, exists := stream.Dictionary["SMask"]; exists {
		if _, isReference := rawSoftMask.(syntax.Reference); isReference {
			softMaskOverridesColorKey = true
		}
	}
	if rawMask, exists := stream.Dictionary["SMask"]; exists {
		switch value := rawMask.(type) {
		case syntax.Null:
		case syntax.Name:
			if string(value) != "None" {
				return nil, wrapError(ErrMalformedPDF, "image-mask", "DecodePageImageXObject", fmt.Errorf("/SMask name must be /None"))
			}
		case syntax.Reference:
		default:
			return nil, wrapError(ErrMalformedPDF, "image-mask", "DecodePageImageXObject", fmt.Errorf("/SMask must be an indirect image reference, /None, or null"))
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

	// Resolve only fields consumed by this decoder in one bounded traversal.
	// In particular, do not expand /SMask or unrelated XObject graphs.
	rawMetadata := make(syntax.Dictionary, 9)
	for _, key := range []string{"Width", "Height", "BitsPerComponent", "ColorSpace", "ImageMask", "Decode", "Filter", "DecodeParms"} {
		if value, exists := stream.Dictionary[key]; exists { rawMetadata[key] = value }
	}
	// /SMask takes precedence over /Mask. Do not even traverse the lower-
	// priority value: it may contain a dangling reference or cyclic graph.
	if !softMaskOverridesColorKey {
		if value, exists := stream.Dictionary["Mask"]; exists {
			rawMetadata["Mask"] = value
		}
	}
	resolvedMetadata, err := resolver.ResolveObjectContext(ctx, rawMetadata)
	if err != nil {
		return nil, classifyOpenPDFParseError("image-dictionary", "DecodePageImageXObject", err)
	}
	dictionary, ok := resolvedMetadata.(syntax.Dictionary)
	if !ok { return nil, wrapError(ErrMalformedPDF, "image-dictionary", "DecodePageImageXObject", fmt.Errorf("resolved image metadata is %T, not a dictionary", resolvedMetadata)) }
	if !softMaskOverridesColorKey {
		if rawMask, exists := dictionary["Mask"]; exists {
			switch rawMask.(type) {
			case syntax.Null, syntax.Array, syntax.Stream:
			default:
				return nil, wrapError(ErrMalformedPDF, "image-mask", "DecodePageImageXObject", fmt.Errorf("/Mask must resolve to a color-key array, an image-mask stream, or null; got %T", rawMask))
			}
		}
	}
	var releasePalette func()
	if err := normalizeIndexedLookupStream(ctx, dictionary, maxMetadata, func(size int64) (func(), error) { return d.budget.ReserveLease("decoded_bytes", size) }, &releasePalette); err != nil {
		return nil, classifyImageColorSpaceError(ctx, err)
	}
	if releasePalette != nil {
		defer releasePalette()
	}
	filterValue, paramsValue := dictionary["Filter"], dictionary["DecodeParms"]
	if filterValue == nil && paramsValue != nil {
		if _, isNull := paramsValue.(syntax.Null); !isNull {
			return nil, wrapError(ErrMalformedPDF, "image-filter", "DecodePageImageXObject", fmt.Errorf("/DecodeParms requires /Filter"))
		}
	}
	filters, err := contentFilters(nil, filterValue, paramsValue)
	if err != nil { return nil, wrapError(ErrMalformedPDF, "image-filter", "DecodePageImageXObject", err) }
	for _, filter := range filters {
		switch filter.Name {
		case "FlateDecode", "Fl", "LZWDecode", "LZW", "RunLengthDecode", "RL", "ASCIIHexDecode", "AHx", "ASCII85Decode", "A85":
		default:
			return nil, wrapError(ErrUnsupported, "image-filter", "DecodePageImageXObject", fmt.Errorf("image filter %q is not supported", filter.Name))
		}
	}
	if err := validateImageDecodeParameters(filters, paramsValue); err != nil {
		return nil, wrapError(ErrMalformedPDF, "image-filter", "DecodePageImageXObject", err)
	}

	spec, err := pdfimage.InspectInlineImage(dictionary, pdfimage.InlineOptions{
		MaxPixels: opts.MaxPixels, MaxSampleBytes: opts.MaxSampleBytes,
	})
	if err != nil { return nil, wrapError(ErrMalformedPDF, "image-dictionary", "DecodePageImageXObject", err) }
	if spec.ImageMask {
		return nil, wrapError(ErrUnsupported, "image", "DecodePageImageXObject", fmt.Errorf("image masks require graphics-state paint color"))
	}
	samples, releaseSamples, err := content.DecodeWithBudgetLease(stream.Data, filters, spec.SampleBytes, func(size int64) (func(), error) {
		return d.budget.ReserveLease("decoded_bytes", size)
	})
	if ctxErr := imageDecodeContextError(ctx, err); ctxErr != nil {
		if releaseSamples != nil {
			releaseSamples()
		}
		return nil, ctxErr
	}
	if err != nil {
		if IsCode(err, ErrResourceLimit) { return nil, err }
		return nil, wrapError(ErrMalformedPDF, "image-decode", "DecodePageImageXObject", err)
	}
	// Keep the filter decoder's final-stage lease until conversion completes;
	// it was acquired before the sample buffer allocation.
	if releaseSamples != nil { defer releaseSamples() }
	pixelLimit := opts.MaxPixelBytes
	if pixelLimit <= 0 { pixelLimit = 512 << 20 }
	if int64(spec.Width) > pixelLimit/4/int64(spec.Height) {
		return nil, &Error{Code: ErrResourceLimit, Stage: "image", Op: "DecodePageImageXObject", Offset: int64(stream.DataOffset), Object: int64(ref.ObjectNumber), Page: pageIndex, Err: fmt.Errorf("RGBA image dimensions exceed byte budget %d", pixelLimit)}
	}
	pixels, err := pdfimage.ConvertInlineSamplesContext(ctx, spec, dictionary, samples, pdfimage.PixelOptions{MaxPixelBytes: pixelLimit})
	if ctxErr := imageDecodeContextError(ctx, err); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil { return nil, wrapError(ErrMalformedPDF, "image-pixels", "DecodePageImageXObject", err) }
	rawSoftMask, hasSoftMask := stream.Dictionary["SMask"]
	if !hasSoftMask {
		if explicitMask, ok := dictionary["Mask"].(syntax.Stream); ok {
			if err := applyImageExplicitMask(ctx, d, explicitMask, spec, pixels, opts, maxMetadata, maxDepth, maxRefs, maxNodes); err != nil {
				if ctxErr := imageDecodeContextError(ctx, err); ctxErr != nil { return nil, ctxErr }
				if IsCode(err, ErrMalformedPDF) || IsCode(err, ErrResourceLimit) || IsCode(err, ErrUnsupported) {
					return nil, err
				}
				return nil, wrapError(ErrMalformedPDF, "image-mask", "DecodePageImageXObject", err)
			}
		} else if err := applyImageColorKeyMaskForDecode(ctx, dictionary["Mask"], spec, samples, pixels); err != nil {
			return nil, err
		}
	} else {
		switch value := rawSoftMask.(type) {
		case syntax.Null:
			if err := applyImageColorKeyMaskForDecode(ctx, dictionary["Mask"], spec, samples, pixels); err != nil {
				return nil, err
			}
		case syntax.Name:
			if string(value) != "None" {
				return nil, wrapError(ErrMalformedPDF, "image-mask", "DecodePageImageXObject", fmt.Errorf("/SMask name must be /None"))
			}
			if err := applyImageColorKeyMaskForDecode(ctx, dictionary["Mask"], spec, samples, pixels); err != nil {
				return nil, err
			}
		case syntax.Reference:
			indirectMask, resolveErr := d.pdfState.objects.ResolveContext(ctx, value)
			if resolveErr != nil {
				return nil, classifyOpenPDFParseError("image-mask", "DecodePageImageXObject", resolveErr)
			}
			maskStream, ok := indirectMask.Value.(syntax.Stream)
			if !ok {
				return nil, wrapError(ErrMalformedPDF, "image-mask", "DecodePageImageXObject", fmt.Errorf("/SMask reference resolves to %T, not a stream", indirectMask.Value))
			}
			if err := applyImageSoftMask(ctx, d, maskStream, dictionary, spec, samples, pixels, opts, maxMetadata, maxDepth, maxRefs, maxNodes); err != nil {
				if ctxErr := imageDecodeContextError(ctx, err); ctxErr != nil { return nil, ctxErr }
				if IsCode(err, ErrResourceLimit) || IsCode(err, ErrUnsupported) { return nil, err }
				return nil, wrapError(ErrMalformedPDF, "image-mask", "DecodePageImageXObject", err)
			}
		default:
			return nil, wrapError(ErrMalformedPDF, "image-mask", "DecodePageImageXObject", fmt.Errorf("invalid /SMask value %T", rawSoftMask))
		}
	}

	return &DecodedImage{Width: spec.Width, Height: spec.Height, Pixels: pixels}, nil
}





 // validateImageSoftMaskMatte checks the structural and numeric constraints
 // that can be established without converting the parent image's source
 // components. Actual Matte unpremultiplication remains a separate operation
 // and must happen before color conversion and 8-bit quantization.
func validateImageSoftMaskMatte(raw syntax.Object, imageSpec pdfimage.InlineSpec) error {
	values, ok := raw.(syntax.Array)
	if !ok {
		return fmt.Errorf("/SMask /Matte must be an array")
	}
	expected := 0
	switch imageSpec.ColorSpace {
	case "DeviceGray", "DeviceRGB", "DeviceCMYK":
		expected = imageSpec.Components
	default:
		return wrapError(ErrUnsupported, "image-mask", "DecodePageImageXObject", fmt.Errorf("/SMask /Matte is not supported for %s color space", imageSpec.ColorSpace))
	}
	if expected <= 0 || len(values) != expected {
		return fmt.Errorf("/SMask /Matte must contain %d color components", expected)
	}
	for i, rawValue := range values {
		value, ok := rawValue.(syntax.Number)
		if !ok || math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return fmt.Errorf("/SMask /Matte[%d] must be a finite number", i)
		}
		if value < 0 || value > 1 {
			return fmt.Errorf("/SMask /Matte[%d] must be within the normalized color component range [0, 1]", i)
		}
	}
	return nil
}


 // restoreImageMattePixel reverses PDF soft-mask Matte preblending using the
 // parent's decoded source components, before device-color conversion and
 // RGBA8 quantization. Alpha-zero pixels have no visible color; use black
 // deterministically and avoid division by zero.
func imageMatteDecodeArray(dictionary syntax.Dictionary, spec pdfimage.InlineSpec) ([]float64, error) {
	decode := make([]float64, spec.Components*2)
	for i := 0; i < spec.Components; i++ { decode[i*2+1] = 1 }
	if raw, exists := dictionary["Decode"]; exists {
		values, ok := raw.(syntax.Array)
		if !ok || len(values) != len(decode) {
			return nil, fmt.Errorf("parent image /Decode must contain %d numbers for /Matte", len(decode))
		}
		for i, value := range values {
			number, ok := value.(syntax.Number)
			if !ok || math.IsNaN(float64(number)) || math.IsInf(float64(number), 0) {
				return nil, fmt.Errorf("parent image /Decode[%d] must be finite", i)
			}
			decode[i] = float64(number)
		}
	}
	return decode, nil
}

func restoreImageMattePixel(spec pdfimage.InlineSpec, samples []byte, x, y int, matte, decode []float64, alpha float64, rgba []byte) error {
	if len(rgba) != 4 || len(matte) != spec.Components || len(decode) != spec.Components*2 {
		return fmt.Errorf("invalid /Matte pixel component layout")
	}
	if alpha <= 0 {
		rgba[0], rgba[1], rgba[2] = 0, 0, 0
		return nil
	}
	if spec.RowBytes <= 0 || int64(len(samples)) != spec.SampleBytes {
		return fmt.Errorf("parent image sample buffer does not match /Matte image layout")
	}
	row := samples[int64(y)*spec.RowBytes : int64(y+1)*spec.RowBytes]
	var components [4]float64
	maxSample := float64((uint32(1) << uint(spec.BitsPerComponent)) - 1)
	if spec.BitsPerComponent == 16 { maxSample = 65535 }
	for component := 0; component < spec.Components; component++ {
		raw, err := readImagePackedSample(row, x, component, spec.Components, spec.BitsPerComponent)
		if err != nil { return err }
		value := decode[component*2] + float64(raw)/maxSample*(decode[component*2+1]-decode[component*2])
		components[component] = clampImageUnit(matte[component] + (value-matte[component])/alpha)
	}
	switch spec.ColorSpace {
	case "DeviceGray":
		value := byte(math.Round(components[0]*255))
		rgba[0], rgba[1], rgba[2] = value, value, value
	case "DeviceRGB":
		for i := 0; i < 3; i++ { rgba[i] = byte(math.Round(components[i]*255)) }
	case "DeviceCMYK":
		c, m, yellow, k := components[0], components[1], components[2], components[3]
		rgba[0] = byte(math.Round((1-math.Min(1, c+k))*255))
		rgba[1] = byte(math.Round((1-math.Min(1, m+k))*255))
		rgba[2] = byte(math.Round((1-math.Min(1, yellow+k))*255))
	default:
		return fmt.Errorf("/Matte restoration is unsupported for %s", spec.ColorSpace)
	}
	return nil
}

func readImagePackedSample(row []byte, pixel, component, components, bits int) (uint32, error) {
	if pixel < 0 || component < 0 || components <= 0 || component >= components ||
		bits != 1 && bits != 2 && bits != 4 && bits != 8 && bits != 16 {
		return 0, fmt.Errorf("invalid packed image sample coordinates")
	}
	sampleIndex := int64(pixel)*int64(components) + int64(component)
	if sampleIndex < 0 || sampleIndex > (int64(^uint64(0)>>1))/int64(bits) {
		return 0, fmt.Errorf("packed image sample offset overflows")
	}
	bitOffset := sampleIndex*int64(bits)
	if bitOffset < 0 || bitOffset+int64(bits) > int64(len(row))*8 {
		return 0, fmt.Errorf("packed image sample is outside row bounds")
	}
	if bits == 8 { return uint32(row[bitOffset/8]), nil }
	if bits == 16 {
		offset := int(bitOffset/8)
		return uint32(row[offset])<<8 | uint32(row[offset+1]), nil
	}
	var value uint32
	for bit := 0; bit < bits; bit++ {
		position := bitOffset+int64(bit)
		value = value<<1 | uint32((row[position/8]>>(7-uint(position%8)))&1)
	}
	return value, nil
}

func clampImageUnit(value float64) float64 {
	if value < 0 { return 0 }
	if value > 1 { return 1 }
	return value
}

// decodeImageSamplesWithBudgetLeaseContext releases a successfully acquired
// decoded-buffer lease if cancellation wins the race with filter decoding.
func decodeImageSamplesWithBudgetLeaseContext(ctx context.Context, data []byte, filters []content.Filter, maxOutputBytes int64, reserve func(int64) (func(), error)) ([]byte, func(), error) {
	if ctx == nil {
		return nil, nil, wrapError(ErrInvalidInput, "image-mask", "DecodePageImageXObject", fmt.Errorf("nil context"))
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	samples, release, err := content.DecodeWithBudgetLease(data, filters, maxOutputBytes, reserve)
	if ctxErr := imageDecodeContextError(ctx, err); ctxErr != nil {
		if release != nil { release() }
		return nil, nil, ctxErr
	}
	if err != nil {
		if release != nil { release() }
		return nil, nil, err
	}
	return samples, release, nil
}

// applyImageSoftMask decodes a grayscale /SMask image and applies its samples
// to the destination alpha channel. A supported /Matte is reversed from the
// parent's decoded source components before device-color conversion.
func applyImageSoftMask(ctx context.Context, d *Document, mask syntax.Stream, imageDictionary syntax.Dictionary, imageSpec pdfimage.InlineSpec, imageSamples, rgba []byte, opts ImageXObjectOptions, maxMetadata int64, maxDepth, maxRefs, maxNodes int) error {
	if subtype, ok := mask.Dictionary["Subtype"].(syntax.Name); !ok || string(subtype) != "Image" {
		return fmt.Errorf("/SMask must reference a /Subtype /Image stream")
	}
	raw := make(syntax.Dictionary, 10)
	for _, key := range []string{"Type", "Width", "Height", "BitsPerComponent", "ColorSpace", "Decode", "Filter", "DecodeParms", "Matte", "ImageMask"} {
		if value, exists := mask.Dictionary[key]; exists { raw[key] = value }
	}
	resolver, err := syntax.NewReferenceResolver(d.pdfState.objects, syntax.ReferenceResolverOptions{
		MaxDepth: maxDepth, MaxObjects: maxRefs,
		MaxNodes: maxNodes, MaxCopiedBytes: maxMetadata,
	})
	if err != nil { return err }
	resolved, err := resolver.ResolveObjectContext(ctx, raw)
	if err != nil { return fmt.Errorf("resolve /SMask dictionary: %w", err) }
	dictionary, ok := resolved.(syntax.Dictionary)
	if !ok { return fmt.Errorf("/SMask metadata resolved to %T", resolved) }
	if typeValue, exists := dictionary["Type"]; exists {
		name, ok := typeValue.(syntax.Name)
		if !ok || string(name) != "XObject" {
			return fmt.Errorf("/SMask /Type, when present, must be /XObject")
		}
	}
	// PDF 32000-1 Table 145 prohibits nested masks in a soft-mask image
	// dictionary. Presence is invalid even when the value is null.
	if _, exists := mask.Dictionary["Mask"]; exists {
		return fmt.Errorf("/SMask image dictionary must not contain /Mask")
	}
	if _, exists := mask.Dictionary["SMask"]; exists {
		return fmt.Errorf("/SMask image dictionary must not contain /SMask")
	}
	var matteComponents []float64
	var matteDecode []float64
	if matte, exists := dictionary["Matte"]; exists {
		if _, isNull := matte.(syntax.Null); !isNull {
			if err := validateImageSoftMaskMatte(matte, imageSpec); err != nil {
				return err
			}
			values := matte.(syntax.Array)
			matteComponents = make([]float64, len(values))
			for i, value := range values {
				matteComponents[i] = float64(value.(syntax.Number))
			}
			matteDecode, err = imageMatteDecodeArray(imageDictionary, imageSpec)
			if err != nil { return err }
		}
	}
	spec, err := pdfimage.InspectInlineImage(dictionary, pdfimage.InlineOptions{
		MaxPixels: opts.MaxPixels, MaxSampleBytes: opts.MaxSampleBytes,
	})
	if err != nil { return fmt.Errorf("validate /SMask image: %w", err) }
	if spec.Width != imageSpec.Width || spec.Height != imageSpec.Height {
		return fmt.Errorf("/SMask dimensions %dx%d do not match image %dx%d", spec.Width, spec.Height, imageSpec.Width, imageSpec.Height)
	}
	if spec.ImageMask {
		return fmt.Errorf("/SMask image dictionary must not set /ImageMask true")
	}
	if spec.ColorSpace != "DeviceGray" || spec.Components != 1 || spec.BitsPerComponent != 8 && spec.BitsPerComponent != 16 {
		return fmt.Errorf("/SMask must use 8-bit or 16-bit DeviceGray samples")
	}
	filterValue, paramsValue := dictionary["Filter"], dictionary["DecodeParms"]
	if filterValue == nil && paramsValue != nil {
		if _, isNull := paramsValue.(syntax.Null); !isNull { return fmt.Errorf("/SMask /DecodeParms requires /Filter") }
	}
	filters, err := contentFilters(nil, filterValue, paramsValue)
	if err != nil { return fmt.Errorf("/SMask filters: %w", err) }
	for _, filter := range filters {
		switch filter.Name {
		case "FlateDecode", "Fl", "LZWDecode", "LZW", "RunLengthDecode", "RL", "ASCIIHexDecode", "AHx", "ASCII85Decode", "A85":
		default: return wrapError(ErrUnsupported, "image-filter", "DecodePageImageXObject", fmt.Errorf("/SMask filter %q is unsupported", filter.Name))
		}
	}
	if err := validateImageDecodeParameters(filters, paramsValue); err != nil { return fmt.Errorf("/SMask DecodeParms: %w", err) }
	if int64(len(mask.Data)) > opts.MaxEncodedBytes && opts.MaxEncodedBytes > 0 {
		return &Error{Code: ErrResourceLimit, Stage: "image", Op: "DecodePageImageXObject", Err: fmt.Errorf("/SMask encoded bytes %d exceed limit %d", len(mask.Data), opts.MaxEncodedBytes)}
	}
	samples, release, err := decodeImageSamplesWithBudgetLeaseContext(ctx, mask.Data, filters, spec.SampleBytes, func(size int64) (func(), error) {
		return d.budget.ReserveLease("decoded_bytes", size)
	})
	if err != nil {
		if IsCode(err, ErrResourceLimit) { return err }
		return fmt.Errorf("decode /SMask samples: %w", err)
	}
	if release != nil { defer release() }
	if int64(len(samples)) != spec.SampleBytes { return fmt.Errorf("/SMask decoded sample length %d, expected %d", len(samples), spec.SampleBytes) }
	decode := []float64{0, 1}
	if rawDecode := dictionary["Decode"]; rawDecode != nil {
		array, ok := rawDecode.(syntax.Array)
		if !ok || len(array) != 2 { return fmt.Errorf("/SMask /Decode must contain two numbers") }
		for i, value := range array {
			number, ok := value.(syntax.Number)
			if !ok || math.IsNaN(float64(number)) || math.IsInf(float64(number), 0) { return fmt.Errorf("/SMask /Decode[%d] must be finite", i) }
			decode[i] = float64(number)
		}
	}
	maxSample := float64(255)
	if spec.BitsPerComponent == 16 { maxSample = 65535 }
	for y := 0; y < spec.Height; y++ {
		if err := ctx.Err(); err != nil { return err }
		row := samples[int64(y)*spec.RowBytes : int64(y+1)*spec.RowBytes]
		for x := 0; x < spec.Width; x++ {
			if x&4095 == 0 {
				if err := ctx.Err(); err != nil { return err }
			}
			var sample uint32
			if spec.BitsPerComponent == 8 { sample = uint32(row[x]) } else {
				offset := x*2
				sample = uint32(row[offset])<<8 | uint32(row[offset+1])
			}
			alpha := decode[0] + float64(sample)/maxSample*(decode[1]-decode[0])
			if alpha < 0 { alpha = 0 }; if alpha > 1 { alpha = 1 }
			pixelOffset := (y*spec.Width+x)*4
			if len(matteComponents) != 0 {
				if err := restoreImageMattePixel(imageSpec, imageSamples, x, y, matteComponents, matteDecode, alpha, rgba[pixelOffset:pixelOffset+4]); err != nil {
					return err
				}
			}
			rgba[pixelOffset+3] = byte(math.Round(alpha*255))
		}
	}
	return nil
}

// applyImageExplicitMask decodes a referenced one-bit image mask and
// multiplies its paint coverage into the destination alpha channel. Decoded
// sample 0 paints (opaque); decoded sample 1 does not paint (transparent).
func applyImageExplicitMask(ctx context.Context, d *Document, mask syntax.Stream, imageSpec pdfimage.InlineSpec, rgba []byte, opts ImageXObjectOptions, maxMetadata int64, maxDepth, maxRefs, maxNodes int) (result error) {
	// Keep the helper's error contract stable even when it is called from a
	// different decoding entry point: malformed mask metadata and dimensions
	// must always carry ErrMalformedPDF, while cancellation and resource or
	// codec limitations retain their original classifications.
	defer func() {
		if result == nil || IsCode(result, ErrMalformedPDF) || IsCode(result, ErrResourceLimit) || IsCode(result, ErrUnsupported) {
			return
		}
		if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(result, ctxErr) {
			return
		}
		result = wrapError(ErrMalformedPDF, "image-mask", "DecodePageImageXObject", result)
	}()
	if subtype, ok := mask.Dictionary["Subtype"].(syntax.Name); !ok || string(subtype) != "Image" {
		return fmt.Errorf("explicit /Mask stream must have /Subtype /Image")
	}
	raw := make(syntax.Dictionary, 8)
	for _, key := range []string{"Type", "Width", "Height", "BitsPerComponent", "ImageMask", "Decode", "Filter", "DecodeParms"} {
		if value, exists := mask.Dictionary[key]; exists { raw[key] = value }
	}
	resolver, err := syntax.NewReferenceResolver(d.pdfState.objects, syntax.ReferenceResolverOptions{
		MaxDepth: maxDepth, MaxObjects: maxRefs, MaxNodes: maxNodes, MaxCopiedBytes: maxMetadata,
	})
	if err != nil { return err }
	resolved, err := resolver.ResolveObjectContext(ctx, raw)
	if err != nil { return fmt.Errorf("resolve explicit /Mask dictionary: %w", err) }
	dictionary, ok := resolved.(syntax.Dictionary)
	if !ok { return fmt.Errorf("explicit /Mask metadata resolved to %T", resolved) }
	if typeValue, exists := dictionary["Type"]; exists {
		name, ok := typeValue.(syntax.Name)
		if !ok || string(name) != "XObject" { return fmt.Errorf("explicit /Mask /Type, when present, must be /XObject") }
	}
	spec, err := pdfimage.InspectInlineImage(dictionary, pdfimage.InlineOptions{
		MaxPixels: opts.MaxPixels, MaxSampleBytes: opts.MaxSampleBytes,
	})
	if err != nil { return fmt.Errorf("validate explicit /Mask image: %w", err) }
	if !spec.ImageMask || spec.BitsPerComponent != 1 || spec.Components != 1 {
		return fmt.Errorf("explicit /Mask must be a one-bit image mask")
	}
	if spec.Width != imageSpec.Width || spec.Height != imageSpec.Height {
		return wrapError(ErrMalformedPDF, "image-mask", "DecodePageImageXObject", fmt.Errorf("explicit /Mask dimensions %dx%d do not match image %dx%d", spec.Width, spec.Height, imageSpec.Width, imageSpec.Height))
	}
	if int64(len(mask.Data)) > opts.MaxEncodedBytes {
		return &Error{Code: ErrResourceLimit, Stage: "image", Op: "DecodePageImageXObject", Err: fmt.Errorf("explicit /Mask encoded bytes %d exceed limit %d", len(mask.Data), opts.MaxEncodedBytes)}
	}
	filterValue, paramsValue := dictionary["Filter"], dictionary["DecodeParms"]
	if filterValue == nil && paramsValue != nil {
		if _, isNull := paramsValue.(syntax.Null); !isNull { return fmt.Errorf("explicit /Mask /DecodeParms requires /Filter") }
	}
	filters, err := contentFilters(nil, filterValue, paramsValue)
	if err != nil { return fmt.Errorf("explicit /Mask filters: %w", err) }
	for _, filter := range filters {
		switch filter.Name {
		case "FlateDecode", "Fl", "LZWDecode", "LZW", "RunLengthDecode", "RL", "ASCIIHexDecode", "AHx", "ASCII85Decode", "A85":
		default: return wrapError(ErrUnsupported, "image-filter", "DecodePageImageXObject", fmt.Errorf("explicit /Mask filter %q is not supported", filter.Name))
		}
	}
	if err := validateImageDecodeParameters(filters, paramsValue); err != nil { return fmt.Errorf("explicit /Mask DecodeParms: %w", err) }
	samples, release, err := decodeImageSamplesWithBudgetLeaseContext(ctx, mask.Data, filters, spec.SampleBytes, func(size int64) (func(), error) {
		return d.budget.ReserveLease("decoded_bytes", size)
	})
	if err != nil {
		if IsCode(err, ErrResourceLimit) { return err }
		return fmt.Errorf("decode explicit /Mask samples: %w", err)
	}
	if release != nil { defer release() }
	if int64(len(samples)) != spec.SampleBytes { return fmt.Errorf("explicit /Mask decoded %d bytes, expected %d", len(samples), spec.SampleBytes) }
	decode := []float64{0, 1}
	if rawDecode := dictionary["Decode"]; rawDecode != nil {
		array, ok := rawDecode.(syntax.Array)
		if !ok || len(array) != 2 { return wrapError(ErrMalformedPDF, "image-mask", "DecodePageImageXObject", fmt.Errorf("explicit /Mask /Decode must contain two numbers")) }
		for i, value := range array {
			number, ok := value.(syntax.Number)
			if !ok || math.IsNaN(float64(number)) || math.IsInf(float64(number), 0) { return wrapError(ErrMalformedPDF, "image-mask", "DecodePageImageXObject", fmt.Errorf("explicit /Mask /Decode[%d] must be finite", i)) }
			decode[i] = float64(number)
		}
	}
	if !((decode[0] == 0 && decode[1] == 1) || (decode[0] == 1 && decode[1] == 0)) {
		return wrapError(ErrMalformedPDF, "image-mask", "DecodePageImageXObject", fmt.Errorf("explicit /Mask /Decode must be [0 1] or [1 0]"))
	}
	if len(rgba) != spec.Width*spec.Height*4 { return fmt.Errorf("RGBA buffer length does not match explicit /Mask dimensions") }
	for y := 0; y < spec.Height; y++ {
		if err := ctx.Err(); err != nil { return err }
		row := samples[int64(y)*spec.RowBytes : int64(y+1)*spec.RowBytes]
		for x := 0; x < spec.Width; x++ {
			if x&4095 == 0 { if err := ctx.Err(); err != nil { return err } }
			bitOffset := x
			if int64(bitOffset) >= int64(len(row))*8 { return fmt.Errorf("explicit /Mask sample is outside row bounds") }
			sample := float64((row[bitOffset/8] >> (7-uint(bitOffset%8))) & 1)
			decoded := decode[0] + sample*(decode[1]-decode[0])
			coverage := 1 - decoded
			if coverage < 0 { coverage = 0 }; if coverage > 1 { coverage = 1 }
			offset := (y*spec.Width+x)*4 + 3
			rgba[offset] = byte(math.Round(float64(rgba[offset])*coverage))
		}
	}
	return nil
}

// applyImageColorKeyMaskForDecode preserves cancellation and resource-limit
// errors from the row-wise color-key scan.
func applyImageColorKeyMaskForDecode(ctx context.Context, raw syntax.Object, spec pdfimage.InlineSpec, samples, rgba []byte) error {
	err := applyImageColorKeyMask(ctx, raw, spec, samples, rgba)
	if err == nil {
		return nil
	}
	if ctxErr := imageDecodeContextError(ctx, err); ctxErr != nil {
		return ctxErr
	}
	return wrapError(ErrMalformedPDF, "image-mask", "DecodePageImageXObject", err)
}

// applyImageColorKeyMask applies a PDF image color-key mask in-place. The
// ranges are compared against packed source samples before the /Decode array
// transform, as required by the image sample semantics. Pixels matching every
// component range become fully transparent; all other alpha values are kept.
func applyImageColorKeyMask(ctx context.Context, raw syntax.Object, spec pdfimage.InlineSpec, samples, rgba []byte) error {
	if raw == nil {
		return nil
	}
	if _, ok := raw.(syntax.Null); ok {
		return nil
	}
	ranges, ok := raw.(syntax.Array)
	if !ok {
		return fmt.Errorf("/Mask must be a color-key array or null")
	}
	if spec.ImageMask || spec.Components < 1 || len(ranges) != spec.Components*2 {
		return fmt.Errorf("color-key /Mask must contain %d component ranges", spec.Components*2)
	}
	maxSample := uint32((uint32(1) << uint(spec.BitsPerComponent)) - 1)
	if spec.BitsPerComponent == 16 {
		maxSample = 65535
	}
	var low, high [4]uint32
	for component := 0; component < spec.Components; component++ {
		for bound := 0; bound < 2; bound++ {
			value, ok := ranges[component*2+bound].(syntax.Number)
			if !ok || math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) ||
				value < 0 || value > syntax.Number(maxSample) || math.Trunc(float64(value)) != float64(value) {
				return fmt.Errorf("color-key /Mask range %d must be an integer sample from 0 through %d", component, maxSample)
			}
			if bound == 0 { low[component] = uint32(value) } else { high[component] = uint32(value) }
		}
		if low[component] > high[component] {
			return fmt.Errorf("color-key /Mask range %d is reversed", component)
		}
	}
	if len(rgba) != spec.Width*spec.Height*4 {
		return fmt.Errorf("RGBA buffer length does not match image dimensions")
	}
	for y := 0; y < spec.Height; y++ {
		if err := ctx.Err(); err != nil { return err }
		row := samples[int64(y)*spec.RowBytes : int64(y+1)*spec.RowBytes]
		for x := 0; x < spec.Width; x++ {
			matches := true
			for component := 0; component < spec.Components; component++ {
				sampleIndex := int64(x)*int64(spec.Components) + int64(component)
				bitOffset := sampleIndex * int64(spec.BitsPerComponent)
				if bitOffset < 0 || bitOffset+int64(spec.BitsPerComponent) > int64(len(row))*8 {
					return fmt.Errorf("color-key sample lies outside packed image row")
				}
				var sample uint32
				if spec.BitsPerComponent == 16 {
					offset := int(bitOffset / 8)
					sample = uint32(row[offset])<<8 | uint32(row[offset+1])
				} else {
					for bit := 0; bit < spec.BitsPerComponent; bit++ {
						position := bitOffset + int64(bit)
						sample = sample<<1 | uint32((row[position/8]>>(7-uint(position%8)))&1)
					}
				}
				if sample < low[component] || sample > high[component] { matches = false; break }
			}
			if matches { rgba[(y*spec.Width+x)*4+3] = 0 }
		}
	}
	return nil
}

// normalizeIndexedLookupStream decodes an Indexed color-space lookup stream
// before handing the palette to the pixel converter. The reference resolver
// has already expanded indirect objects and bounded metadata copies; this
// helper separately bounds filter output to the exact palette size.
func normalizeIndexedLookupStream(ctx context.Context, dictionary syntax.Dictionary, maxBytes int64, reserve func(int64) (func(), error), holdLease *func()) error {
	if ctx == nil {
		return fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	colorSpace, ok := dictionary["ColorSpace"].(syntax.Array)
	if !ok || len(colorSpace) != 4 {
		return nil
	}
	if name, ok := colorSpace[0].(syntax.Name); !ok || string(name) != "Indexed" {
		return nil
	}
	if _, ok := colorSpace[3].(syntax.String); ok {
		return nil
	}
	lookup, ok := colorSpace[3].(syntax.Stream)
	if !ok {
		return fmt.Errorf("Indexed lookup must be a string or stream, got %T", colorSpace[3])
	}
	base, ok := colorSpace[1].(syntax.Name)
	if !ok {
		return fmt.Errorf("Indexed base color space must be a name")
	}
	components := 0
	switch string(base) {
	case "DeviceGray", "G":
		components = 1
	case "DeviceRGB", "RGB":
		components = 3
	case "DeviceCMYK", "CMYK":
		components = 4
	default:
		return wrapError(ErrUnsupported, "image-color-space", "normalizeIndexedLookupStream", fmt.Errorf("Indexed lookup base color space %q is unsupported", base))
	}
	hival, ok := colorSpace[2].(syntax.Number)
	if !ok || hival < 0 || hival > 255 || float64(hival) != math.Trunc(float64(hival)) {
		return fmt.Errorf("Indexed hival must be an integer from 0 through 255")
	}
	expected := (int64(hival) + 1) * int64(components)
	if expected <= 0 || expected > maxBytes {
		return fmt.Errorf("Indexed lookup palette size %d exceeds metadata limit %d", expected, maxBytes)
	}
	filters, err := contentFilters(nil, lookup.Dictionary["Filter"], lookup.Dictionary["DecodeParms"])
	if err != nil {
		return fmt.Errorf("Indexed lookup filters: %w", err)
	}
	if err := validateImageDecodeParameters(filters, lookup.Dictionary["DecodeParms"]); err != nil {
		return fmt.Errorf("Indexed lookup DecodeParms: %w", err)
	}
	for _, filter := range filters {
		switch filter.Name {
		case "FlateDecode", "Fl", "LZWDecode", "LZW", "RunLengthDecode", "RL", "ASCIIHexDecode", "AHx", "ASCII85Decode", "A85":
		default:
			return wrapError(ErrUnsupported, "image-filter", "normalizeIndexedLookupStream", fmt.Errorf("Indexed lookup filter %q is not supported", filter.Name))
		}
	}
	decoded, release, err := content.DecodeWithBudgetLease(lookup.Data, filters, expected, reserve)
	if err != nil {
		return fmt.Errorf("decode Indexed lookup stream: %w", err)
	}
	if int64(len(decoded)) != expected {
		if release != nil { release() }
		return fmt.Errorf("Indexed lookup stream decoded to %d bytes, expected %d", len(decoded), expected)
	}
	if err := ctx.Err(); err != nil {
		if release != nil { release() }
		return err
	}
	colorSpace = append(syntax.Array(nil), colorSpace...)
	colorSpace[3] = syntax.String(decoded)
	dictionary["ColorSpace"] = colorSpace
	if holdLease != nil {
		*holdLease = release
	} else if release != nil {
		release()
	}
	return nil
}

func validateImageDecodeParameters(filters []content.Filter, value syntax.Object) error {
	if value == nil { return nil }
	var parameters []syntax.Object
	switch item := value.(type) {
	case syntax.Null:
		return nil
	case syntax.Dictionary:
		parameters = []syntax.Object{item}
	case syntax.Array:
		parameters = item
	default:
		return fmt.Errorf("/DecodeParms must be a dictionary, array, or null")
	}
	if len(parameters) != len(filters) {
		return fmt.Errorf("/DecodeParms has %d entries for %d filters", len(parameters), len(filters))
	}
	for index, raw := range parameters {
		if _, ok := raw.(syntax.Null); ok { continue }
		dict, ok := raw.(syntax.Dictionary)
		if !ok { return fmt.Errorf("/DecodeParms[%d] must be a dictionary or null", index) }
		for key := range dict {
			allowed := false
			switch filters[index].Name {
			case "FlateDecode", "Fl":
				switch key { case "Predictor", "Colors", "Columns", "BitsPerComponent": allowed = true }
			case "LZWDecode", "LZW":
				switch key { case "Predictor", "Colors", "Columns", "BitsPerComponent", "EarlyChange": allowed = true }
			}
			if !allowed { return fmt.Errorf("unsupported /DecodeParms key %q for filter %q", key, filters[index].Name) }
		}
	}
	return nil
}
