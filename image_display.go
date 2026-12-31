package pdf

import (
	"context"
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
)

// newPageImageRGBAContext transfers decoded pixel ownership only after
// checking cancellation on both sides of the potentially large RGBA wrapper.
func newPageImageRGBAContext(ctx context.Context, decoded *DecodedImage, opts display.RGBAImageOptions) (*display.RGBAImage, error) {
	if ctx == nil { return nil, wrapError(ErrInvalidInput, "display", "BuildPageImageDisplayList", fmt.Errorf("nil context")) }
	if err := ctx.Err(); err != nil { return nil, err }
	if decoded == nil { return nil, wrapError(ErrInvalidInput, "display", "BuildPageImageDisplayList", fmt.Errorf("nil decoded image")) }
	rgba, err := display.NewRGBAImageFromOwnedPixels(decoded.Width, decoded.Height, decoded.Pixels, opts)
	if err != nil { return nil, err }
	decoded.Pixels = nil
	if err := ctx.Err(); err != nil { return nil, err }
	return rgba, nil
}
// BuildPageImageDisplayList decodes page Image XObjects and emits image
// commands in content-stream order. Image samples use top-left row order;
// command transforms map those pixel-edge coordinates into PDF user space.
func (d *Document) BuildPageImageDisplayList(pageIndex int, contentOpts ContentParseOptions, imageOpts ImageXObjectOptions) (*display.List, error) {
	return d.buildPageImageDisplayListContext(context.Background(), pageIndex, contentOpts, imageOpts, geometry.Identity())
}

// BuildPageImageDisplayListForDisplay is the display-space counterpart. Image
// bounds remain in PDF user space; Transform carries the image-pixel-to-display
// mapping and ClipTransform carries the user-space-to-display mapping.
func (d *Document) BuildPageImageDisplayListForDisplay(pageIndex int, contentOpts ContentParseOptions, imageOpts ImageXObjectOptions) (*display.List, error) {
	page, err := d.Page(pageIndex)
	if err != nil {
		return nil, err
	}
	transform, err := page.UserToDisplayMatrixChecked()
	if err != nil {
		return nil, wrapError(ErrMalformedPDF, "display", "BuildPageImageDisplayListForDisplay", err)
	}
	return d.buildPageImageDisplayListContext(context.Background(), pageIndex, contentOpts, imageOpts, transform)
}

// BuildPageImageDisplayListContext is the cancellable variant of
// BuildPageImageDisplayList.
func (d *Document) BuildPageImageDisplayListContext(ctx context.Context, pageIndex int, contentOpts ContentParseOptions, imageOpts ImageXObjectOptions) (*display.List, error) {
	return d.buildPageImageDisplayListContext(ctx, pageIndex, contentOpts, imageOpts, geometry.Identity())
}

func (d *Document) buildPageImageDisplayListContext(ctx context.Context, pageIndex int, contentOpts ContentParseOptions, imageOpts ImageXObjectOptions, pageTransform geometry.Matrix) (*display.List, error) {
	if ctx == nil {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageImageDisplayList", fmt.Errorf("nil context"))
	}
	if d == nil {
		return nil, nilDocumentError("display", "BuildPageImageDisplayList")
	}
	// Honor cancellation before parsing page content or validating page state.
	// Tracing may decode content streams and allocate invocation state, so a
	// pre-canceled request must stop before starting that work.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !finiteMatrix(pageTransform) {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageImageDisplayList", fmt.Errorf("page transform must be finite"))
	}
	totalPixelBudget, err := totalImagePixelBudget(imageOpts)
	if err != nil {
		return nil, wrapError(ErrInvalidInput, "display", "BuildPageImageDisplayList", err)
	}
	usedPixelBytes := int64(0)
	invocations, err := d.TracePageImageXObjectInvocationsContext(ctx, pageIndex, contentOpts)
	// Tracing is not context-aware. Recheck immediately afterward so a
	// cancellation during parsing is not hidden by a trace error or an empty
	// invocation list.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	list := &display.List{Commands: make([]display.Command, 0, len(invocations))}
	for _, invocation := range invocations {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		subtype, err := d.pageXObjectSubtype(pageIndex, invocation.ResourceName)
		if err != nil {
			return nil, err
		}
		// Form XObjects have their own content streams and graphics-state
		// scope. They are intentionally not expanded by this image-only pass.
		if subtype == "Form" {
			continue
		}
		if subtype != "Image" {
			return nil, wrapError(ErrUnsupported, "display", "BuildPageImageDisplayList", fmt.Errorf("XObject /%s has unsupported subtype /%s", invocation.ResourceName, subtype))
		}
		boundedImageOpts, err := imageOptionsWithRemainingPixelBudget(imageOpts, totalPixelBudget-usedPixelBytes)
		if err != nil {
			return nil, wrapError(ErrResourceLimit, "display", "BuildPageImageDisplayList", err)
		}
		decoded, err := d.DecodePageImageXObjectContext(ctx, pageIndex, invocation.ResourceName, boundedImageOpts)
		if err != nil {
			return nil, err
		}
		imageMaxBytes := display.DefaultMaxRGBAImageBytes
		if imageOpts.MaxPixelBytes > 0 && imageOpts.MaxPixelBytes < int64(imageMaxBytes) {
			imageMaxBytes = int(imageOpts.MaxPixelBytes)
		}
		decodedPixelBytes := int64(len(decoded.Pixels))
		rgba, err := newPageImageRGBAContext(ctx, decoded, display.RGBAImageOptions{MaxBytes: imageMaxBytes})
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil { return nil, ctxErr }
			return nil, wrapError(ErrResourceLimit, "display", "BuildPageImageDisplayList", err)
		}

		// PDF image sample rows are ordered top-to-bottom, while the image
		// unit square has its origin at the lower-left. Flip the sample Y axis
		// as the pixel-edge coordinates are mapped through the active CTM.
		pixelToUser := invocation.CTM.Mul(geometry.Matrix{
			A: 1 / float64(decoded.Width),
			D: -1 / float64(decoded.Height),
			F: 1,
		})
		imageToTarget := pageTransform.Mul(pixelToUser)
		if !finiteMatrix(imageToTarget) {
			return nil, wrapError(ErrMalformedPDF, "display", "BuildPageImageDisplayList", fmt.Errorf("image /%s transform is non-finite", invocation.ResourceName))
		}
		if _, ok := imageToTarget.Inverse(); !ok {
			// A singular CTM paints no area. It is valid PDF graphics state,
			// but there is no rasterizable image command to emit.
			continue
		}

		corners := [...]geometry.Point{
			pixelToUser.Transform(geometry.Point{X: 0, Y: 0}),
			pixelToUser.Transform(geometry.Point{X: float64(decoded.Width), Y: 0}),
			pixelToUser.Transform(geometry.Point{X: float64(decoded.Width), Y: float64(decoded.Height)}),
			pixelToUser.Transform(geometry.Point{X: 0, Y: float64(decoded.Height)}),
		}
		bounds := geometry.Rect{
			Min: geometry.Point{X: math.Inf(1), Y: math.Inf(1)},
			Max: geometry.Point{X: math.Inf(-1), Y: math.Inf(-1)},
		}
		for _, point := range corners {
			if !finitePoint(point) {
				return nil, wrapError(ErrMalformedPDF, "display", "BuildPageImageDisplayList", fmt.Errorf("image /%s bounds are non-finite", invocation.ResourceName))
			}
			bounds.Min.X = math.Min(bounds.Min.X, point.X)
			bounds.Min.Y = math.Min(bounds.Min.Y, point.Y)
			bounds.Max.X = math.Max(bounds.Max.X, point.X)
			bounds.Max.Y = math.Max(bounds.Max.Y, point.Y)
		}
		usedPixelBytes += decodedPixelBytes
		list.Append(display.Command{
			Kind: display.KindImage,
			Bounds: bounds,
			Transform: imageToTarget,
			ClipTransform: pageTransform,
			Image: rgba,
			ContentOffset: invocation.Offset,
		})
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return list, nil
}
