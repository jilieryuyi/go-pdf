package pdf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"

	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/content"
	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// PageInfo contains the page geometry needed by layout and rendering layers.
// Boxes use PDF user-space coordinates in [llx, lly, urx, ury] order.
type PageInfo struct {
	Index              int
	MediaBox           [4]float64
	CropBox            [4]float64
	Rotate             int
	UserUnit           float64
	ResourceNames      PageResourceNames
	ContentStreamCount int
}

// Validate checks the page geometry before it is used for layout or rendering.
// Boxes must be finite, non-degenerate rectangles; CropBox must be contained
// within MediaBox; rotation must be a multiple of 90 degrees; and UserUnit
// must satisfy the PDF limit.
func (p PageInfo) Validate() error {
	finite := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
	boxes := [...]struct {
		name string
		box  [4]float64
	}{{"MediaBox", p.MediaBox}, {"CropBox", p.CropBox}}
	for _, item := range boxes {
		for i, value := range item.box {
			if !finite(value) {
				return fmt.Errorf("%s coordinate %d is not finite", item.name, i)
			}
		}
		if item.box[2] <= item.box[0] || item.box[3] <= item.box[1] {
			return fmt.Errorf("%s has non-positive dimensions", item.name)
		}
	}
	if p.CropBox[0] < p.MediaBox[0] || p.CropBox[1] < p.MediaBox[1] ||
		p.CropBox[2] > p.MediaBox[2] || p.CropBox[3] > p.MediaBox[3] {
		return fmt.Errorf("CropBox is not contained in MediaBox")
	}
	if p.Rotate < 0 || p.Rotate >= 360 || p.Rotate%90 != 0 {
		return fmt.Errorf("Rotate must be a normalized angle in {0, 90, 180, 270}")
	}
	if !finite(p.UserUnit) || p.UserUnit <= 0 || p.UserUnit > 75000 {
		return fmt.Errorf("UserUnit must be finite and in the range (0, 75000]")
	}
	width := (p.CropBox[2] - p.CropBox[0]) * p.UserUnit
	height := (p.CropBox[3] - p.CropBox[1]) * p.UserUnit
	if !finite(width) || !finite(height) {
		return fmt.Errorf("scaled page dimensions overflow")
	}
	return nil
}

// DisplaySize returns the visible page dimensions in points after applying
// CropBox, UserUnit, and the page rotation. Call Validate before using values
// from an untrusted PageInfo.
func (p PageInfo) DisplaySize() (width, height float64) {
	width = (p.CropBox[2] - p.CropBox[0]) * p.UserUnit
	height = (p.CropBox[3] - p.CropBox[1]) * p.UserUnit
	if p.Rotate%180 != 0 {
		width, height = height, width
	}
	return width, height
}

// UserToDisplayMatrix maps PDF user-space coordinates to top-left-origin
// display coordinates in points. It applies CropBox translation, UserUnit,
// and the clockwise /Rotate value.
func (p PageInfo) UserToDisplayMatrix() geometry.Matrix {
	u := p.UserUnit
	llx, lly, urx, ury := p.CropBox[0], p.CropBox[1], p.CropBox[2], p.CropBox[3]
	switch p.Rotate {
	case 90:
		return geometry.Matrix{B: u, C: u, E: -lly * u, F: -llx * u}
	case 180:
		return geometry.Matrix{A: -u, D: u, E: urx * u, F: -lly * u}
	case 270:
		return geometry.Matrix{B: -u, C: -u, E: ury * u, F: urx * u}
	default:
		return geometry.Matrix{A: u, D: -u, E: -llx * u, F: ury * u}
	}
}

// UserToDisplayMatrixChecked returns the PDF user-space to display-space
// transform after validating all page geometry and the resulting coefficients.
// UserToDisplayMatrix remains available for compatibility with existing callers.
func (p PageInfo) UserToDisplayMatrixChecked() (geometry.Matrix, error) {
	if err := p.Validate(); err != nil {
		return geometry.Matrix{}, fmt.Errorf("invalid page geometry: %w", err)
	}
	matrix := p.UserToDisplayMatrix()
	for _, value := range [...]float64{matrix.A, matrix.B, matrix.C, matrix.D, matrix.E, matrix.F} {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return geometry.Matrix{}, fmt.Errorf("user-to-display transform overflows")
		}
	}
	return matrix, nil
}

// DisplayToUserMatrix returns the inverse display-to-user transform.
// Invalid page geometry is reported as a non-invertible transform.
// DisplayToUserMatrix preserves the legacy inverse behavior. Call
// DisplayToUserMatrixChecked when page geometry comes from untrusted input.
func (p PageInfo) DisplayToUserMatrix() (geometry.Matrix, bool) {
	return p.UserToDisplayMatrix().Inverse()
}

// DisplayToUserMatrixChecked returns the inverse only after validating page
// geometry and the forward transform.
func (p PageInfo) DisplayToUserMatrixChecked() (geometry.Matrix, error) {
	matrix, err := p.UserToDisplayMatrixChecked()
	if err != nil {
		return geometry.Matrix{}, err
	}
	inverse, ok := matrix.Inverse()
	if !ok {
		return geometry.Matrix{}, fmt.Errorf("user-to-display transform is not invertible")
	}
	return inverse, nil
}

// UserToDeviceMatrix maps PDF user-space coordinates to device pixels at dpi.
// The display coordinate system has its origin at the top-left.
func (p PageInfo) UserToDeviceMatrix(dpi float64) (geometry.Matrix, error) {
	if err := p.Validate(); err != nil {
		return geometry.Matrix{}, fmt.Errorf("invalid page geometry: %w", err)
	}
	if math.IsNaN(dpi) || math.IsInf(dpi, 0) || dpi <= 0 {
		return geometry.Matrix{}, fmt.Errorf("DPI must be a finite positive number")
	}
	scale := dpi / 72
	if math.IsInf(scale, 0) || math.IsNaN(scale) {
		return geometry.Matrix{}, fmt.Errorf("DPI scale overflows")
	}
	displayMatrix, err := p.UserToDisplayMatrixChecked()
	if err != nil {
		return geometry.Matrix{}, err
	}
	matrix := geometry.Matrix{A: scale, D: scale}.Mul(displayMatrix)
	for _, value := range [...]float64{matrix.A, matrix.B, matrix.C, matrix.D, matrix.E, matrix.F} {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return geometry.Matrix{}, fmt.Errorf("user-to-device transform overflows")
		}
	}
	return matrix, nil
}

// PageResourceNames lists resource names available to a page after inheritance.
// Names are returned as decoded PDF Name strings, sorted for deterministic output.
type PageResourceNames struct {
	Fonts       []string
	XObjects    []string
	ColorSpaces []string
	ExtGStates  []string
	Shadings    []string
	Patterns    []string
	Properties  []string
}

// pdfState is built only by OpenPDF after the trailer, Catalog, and page tree
// have been validated. It is immutable after publication.
type pdfState struct {
	xref          syntax.XRefTable
	objects       *syntax.ObjectResolver
	catalog       syntax.Dictionary
	pages         []PageInfo
	pageContents  [][]syntax.Reference
	pageResources []syntax.Dictionary
}

// OpenPDF opens and parses a PDF document using bounded random-access reads.
// Open remains available for callers that only need a retained ReaderAt source.
func OpenPDF(r io.ReaderAt, size int64, opts OpenOptions) (*Document, error) {
	doc, err := Open(r, size, opts)
	if err != nil {
		return nil, err
	}
	// Keep the resolver locally owned until pdfState is published. Several
	// validation steps below can fail after the resolver has retained cached
	// objects and their budget leases; Document.Close cannot release those
	// resources until the resolver is attached to pdfState.
	var objects *syntax.ObjectResolver
	fail := func(err error) (*Document, error) {
		if objects != nil {
			_ = objects.Close()
			objects = nil
		}
		_ = doc.Close()
		return nil, err
	}
	ctx := opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}

	xref, err := syntax.ParseXRefFile(r, size, syntax.XRefFileOptions{
		MaxTailBytes: 1 << 20,
		MaxSectionBytes: 16 << 20,
		MaxRevisions: opts.Limits.normalized().MaxRecursionDepth,
		MaxTotalEntries: int(minInt64(opts.Limits.normalized().MaxObjects, int64(maxIntValue()))),
		Table: syntax.XRefOptions{Parser: syntax.ParserOptions{
			MaxDepth: opts.Limits.normalized().MaxRecursionDepth,
			MaxObjects: int(minInt64(opts.Limits.normalized().MaxObjects, int64(maxIntValue()))),
			MaxStreamBytes: int(minInt64(opts.Limits.normalized().MaxDecodedBytes, int64(maxIntValue()))),
		}, MaxEntries: int(minInt64(opts.Limits.normalized().MaxObjects, int64(maxIntValue())))},
	})
	if err != nil {
		return fail(classifyOpenPDFParseError("xref", "OpenPDF", err))
	}
	if _, encrypted := xref.Trailer["Encrypt"]; encrypted {
		return fail(wrapError(ErrUnsupported, "encryption", "OpenPDF", fmt.Errorf("encrypted PDFs are not supported")))
	}
	objects, err = syntax.NewObjectResolver(r, size, xref, syntax.ResolverOptions{
		Parser: syntax.ParserOptions{
			MaxDepth: opts.Limits.normalized().MaxRecursionDepth,
			MaxObjects: int(minInt64(opts.Limits.normalized().MaxObjects, int64(maxIntValue()))),
			MaxStreamBytes: int(minInt64(opts.Limits.normalized().MaxDecodedBytes, int64(maxIntValue()))),
		},
		MaxObjectBytes: minInt64(16<<20, opts.Limits.normalized().MaxFileBytes),
		MaxCachedObjects: 4096,
		MaxCachedBytes: opts.Limits.normalized().MaxCachedBytes,
		MaxObjectStreamObjects: int(minInt64(opts.Limits.normalized().MaxObjects, int64(maxIntValue()))),
		MaxDecodedObjectStreamBytes: opts.Limits.normalized().MaxDecodedBytes,
		MaxConcurrentDecodedObjectStreamBytes: opts.Limits.normalized().MaxDecodedBytes,
		ReserveReadBytes: func(n int64) (func(), error) {
			return doc.budget.ReserveLease("read_bytes", n)
		},
		ReserveDecodedBytes: func(n int64) (func(), error) {
			return doc.budget.ReserveLease("decoded_bytes", n)
		},
		ReserveCachedBytes: func(n int64) (func(), error) {
			return doc.budget.ReserveLease("cache_bytes", n)
		},
	})
	if err != nil {
		return fail(classifyOpenPDFParseError("objects", "OpenPDF", err))
	}
	root, ok := xref.Trailer["Root"]
	if !ok {
		return fail(wrapError(ErrMalformedPDF, "catalog", "OpenPDF", fmt.Errorf("trailer has no /Root")))
	}
	if _, ok := root.(syntax.Reference); !ok {
		return fail(wrapError(ErrMalformedPDF, "catalog", "OpenPDF", fmt.Errorf("trailer /Root must be an indirect reference")))
	}
	catalogObject, err := resolvePDFValue(objects, root)
	if err != nil {
		// Resource exhaustion is an operational failure, not malformed input.
		// Preserve that classification at the OpenPDF boundary so callers can
		// reliably distinguish budget exhaustion from corrupt PDF structure.
		return fail(classifyOpenPDFParseError("catalog", "OpenPDF", err))
	}
	catalog, ok := catalogObject.(syntax.Dictionary)
	if !ok {
		return fail(wrapError(ErrMalformedPDF, "catalog", "OpenPDF", fmt.Errorf("/Root is not a dictionary")))
	}
	if typ, ok := catalog["Type"].(syntax.Name); !ok || string(typ) != "Catalog" {
		return fail(wrapError(ErrMalformedPDF, "catalog", "OpenPDF", fmt.Errorf("/Root dictionary is not /Type /Catalog")))
	}
	pagesRoot, ok := catalog["Pages"]
	if !ok {
		return fail(wrapError(ErrMalformedPDF, "pages", "OpenPDF", fmt.Errorf("Catalog has no /Pages")))
	}
	if doc.mode == StrictMode {
		if _, ok := pagesRoot.(syntax.Reference); !ok {
			return fail(wrapError(ErrMalformedPDF, "pages", "OpenPDF", fmt.Errorf("Catalog /Pages must be an indirect reference")))
		}
	}

	state := &pdfState{xref: xref, objects: objects, catalog: catalog}
	walker := pageTreeWalker{
		ctx: ctx,
		objects: objects,
		maxNodes: int(minInt64(opts.Limits.normalized().MaxObjects, int64(maxIntValue()))),
		maxDepth: opts.Limits.normalized().MaxRecursionDepth,
		mode: opts.Mode,
		seen: make(map[syntax.Reference]bool),
		pageContents: &state.pageContents,
		pageResources: &state.pageResources,
	}
	if err := walker.walk(pagesRoot, inheritedPageAttrs{}, &state.pages, 0, nil); err != nil {
		return fail(classifyOpenPDFParseError("pages", "OpenPDF", err))
	}
	doc.pdfState = state
	return doc, nil
}


func classifyOpenPDFParseError(stage, op string, err error) error {
	// Cancellation is a caller-controlled operational outcome, not evidence
	// that the PDF structure is malformed. Page-tree traversal checks Context
	// between nodes and can return either error during OpenPDF traversal.
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if IsCode(err, ErrResourceLimit) {
		return err
	}
	if errors.Is(err, syntax.ErrResourceLimit) {
		return wrapError(ErrResourceLimit, stage, op, err)
	}
	return wrapError(ErrMalformedPDF, stage, op, err)
}

// OpenPDFFile opens a PDF path and transfers file ownership to the Document.
func OpenPDFFile(path string, opts OpenOptions) (*Document, error) {
	doc, err := OpenFile(path, opts)
	if err != nil {
		return nil, err
	}
	parsed, err := OpenPDF(doc.source, doc.size, opts)
	if err != nil {
		_ = doc.Close()
		return nil, err
	}
	parsed.closer = doc.closer
	doc.closer = nil
	_ = doc.Close()
	return parsed, nil
}

// PageCount returns the number of leaf pages in a parsed PDF.
func (d *Document) PageCount() (int, error) {
	if d == nil { return 0, nilDocumentError("pages", "PageCount") }
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		return 0, &Error{Code: ErrClosed, Stage: "pages", Op: "PageCount", Offset: -1, Object: -1, Page: -1}
	}
	if d.pdfState == nil {
		return 0, wrapError(ErrInvalidInput, "pages", "PageCount", fmt.Errorf("document was opened without OpenPDF"))
	}
	return len(d.pdfState.pages), nil
}

// Page returns immutable page geometry for the zero-based page index.
func (d *Document) Page(index int) (PageInfo, error) {
	if d == nil { return PageInfo{}, nilDocumentError("pages", "Page") }
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		return PageInfo{}, &Error{Code: ErrClosed, Stage: "pages", Op: "Page", Offset: -1, Object: -1, Page: index}
	}
	if d.pdfState == nil {
		return PageInfo{}, wrapError(ErrInvalidInput, "pages", "Page", fmt.Errorf("document was opened without OpenPDF"))
	}
	if index < 0 || index >= len(d.pdfState.pages) {
		return PageInfo{}, wrapError(ErrInvalidInput, "pages", "Page", fmt.Errorf("page index %d out of range", index))
	}
	page := d.pdfState.pages[index]
	page.ResourceNames = clonePageResourceNames(page.ResourceNames)
	return page, nil
}

const maxPDFValueReferenceDepth = 128

func resolvePDFValueContext(ctx context.Context, objects *syntax.ObjectResolver, value syntax.Object) (syntax.Object, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	seen := make(map[syntax.Reference]struct{})
	for depth := 0; ; depth++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ref, ok := value.(syntax.Reference)
		if !ok {
			return value, nil
		}
		if depth >= maxPDFValueReferenceDepth {
			return nil, fmt.Errorf("indirect reference depth exceeds limit %d", maxPDFValueReferenceDepth)
		}
		if _, exists := seen[ref]; exists {
			return nil, fmt.Errorf("cyclic indirect reference %d %d", ref.ObjectNumber, ref.Generation)
		}
		seen[ref] = struct{}{}
		if objects == nil {
			return nil, fmt.Errorf("cannot resolve indirect reference %d %d without an object resolver", ref.ObjectNumber, ref.Generation)
		}
		resolved, err := objects.ResolveContext(ctx, ref)
		if err != nil {
			return nil, err
		}
		value = resolved.Value
	}
}

func resolvePDFValue(objects *syntax.ObjectResolver, value syntax.Object) (syntax.Object, error) {
	seen := make(map[syntax.Reference]struct{})
	for depth := 0; ; depth++ {
		ref, ok := value.(syntax.Reference)
		if !ok {
			return value, nil
		}
		if depth >= maxPDFValueReferenceDepth {
			return nil, fmt.Errorf("indirect reference depth exceeds limit %d", maxPDFValueReferenceDepth)
		}
		if _, exists := seen[ref]; exists {
			return nil, fmt.Errorf("cyclic indirect reference %d %d", ref.ObjectNumber, ref.Generation)
		}
		seen[ref] = struct{}{}
		if objects == nil {
			return nil, fmt.Errorf("cannot resolve indirect reference %d %d without an object resolver", ref.ObjectNumber, ref.Generation)
		}
		resolved, err := objects.Resolve(ref)
		if err != nil {
			return nil, err
		}
		value = resolved.Value
	}
}

type inheritedPageAttrs struct {
	mediaBox  syntax.Object
	cropBox   syntax.Object
	rotate    syntax.Object
	resources syntax.Object
}

type pageTreeWalker struct {
	ctx          context.Context
	objects      *syntax.ObjectResolver
	maxNodes     int
	maxDepth     int
	mode         ParseMode
	nodes        int
	seen         map[syntax.Reference]bool
	pageContents *[][]syntax.Reference
	pageResources *[]syntax.Dictionary
}

func pageTreeResourceLimitError(kind string, limit int) error {
	return &Error{
		Code: ErrResourceLimit, Stage: "pages", Op: "walkPageTree",
		Offset: -1, Object: -1, Page: -1,
		Err: fmt.Errorf("page tree %s limit exceeded: limit %d", kind, limit),
	}
}

func (w *pageTreeWalker) walk(value syntax.Object, inherited inheritedPageAttrs, pages *[]PageInfo, depth int, expectedParent *syntax.Reference) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if depth > w.maxDepth {
		return pageTreeResourceLimitError("depth", w.maxDepth)
	}
	if len(*pages) >= w.maxNodes {
		return pageTreeResourceLimitError("pages", w.maxNodes)
	}
	if w.nodes >= w.maxNodes {
		return pageTreeResourceLimitError("nodes", w.maxNodes)
	}
	w.nodes++
	var nodeRef *syntax.Reference
	if ref, ok := value.(syntax.Reference); ok {
		refCopy := ref
		nodeRef = &refCopy
		if w.seen[ref] {
			return fmt.Errorf("duplicate or cyclic page tree reference %d %d", ref.ObjectNumber, ref.Generation)
		}
		w.seen[ref] = true
		resolved, err := w.objects.ResolveContext(w.ctx, ref)
		if err != nil {
			return fmt.Errorf("resolve page tree node %d %d: %w", ref.ObjectNumber, ref.Generation, err)
		}
		value = resolved.Value
	}
	dict, ok := value.(syntax.Dictionary)
	if !ok {
		return fmt.Errorf("page tree node is %T, not a dictionary", value)
	}
	if raw, ok := dict["MediaBox"]; ok { inherited.mediaBox = raw }
	if raw, ok := dict["CropBox"]; ok { inherited.cropBox = raw }
	if raw, ok := dict["Rotate"]; ok { inherited.rotate = raw }
	if raw, ok := dict["Resources"]; ok { inherited.resources = raw }

	if w.mode == StrictMode {
		if expectedParent == nil {
			if _, exists := dict["Parent"]; exists { return fmt.Errorf("root page tree node must not have /Parent") }
		} else {
			parentValue, exists := dict["Parent"]
			if !exists { return fmt.Errorf("page tree child is missing /Parent") }
			parentRef, ok := parentValue.(syntax.Reference)
			if !ok || parentRef != *expectedParent { return fmt.Errorf("page tree /Parent %v does not match containing /Kids parent %v", parentValue, *expectedParent) }
		}
		if nodeRef == nil && expectedParent != nil { return fmt.Errorf("page tree child in /Kids must be an indirect reference") }
	}

	typ, _ := dict["Type"].(syntax.Name)
	if w.mode == StrictMode && expectedParent == nil && string(typ) != "Pages" {
		return fmt.Errorf("root page tree node must be /Type /Pages, got %q", string(typ))
	}
	switch string(typ) {
	case "Page":
		media, err := pageBox(w.ctx, w.objects, inherited.mediaBox)
		if err != nil { return fmt.Errorf("page %d MediaBox: %w", len(*pages), err) }
		crop := media
		if inherited.cropBox != nil {
			crop, err = pageBox(w.ctx, w.objects, inherited.cropBox)
			if err != nil { return fmt.Errorf("page %d CropBox: %w", len(*pages), err) }
			var intersects bool
			crop, intersects = intersectPageBoxes(media, crop)
			if !intersects { return fmt.Errorf("page %d CropBox does not intersect MediaBox", len(*pages)) }
		}
		rotate, err := pageRotation(w.ctx, w.objects, inherited.rotate)
		if err != nil { return fmt.Errorf("page %d Rotate: %w", len(*pages), err) }
		userUnit, err := pageUserUnit(w.ctx, w.objects, dict["UserUnit"])
		if err != nil { return fmt.Errorf("page %d UserUnit: %w", len(*pages), err) }
		resources, err := pageResourceNames(w.ctx, w.objects, inherited.resources)
		if err != nil { return fmt.Errorf("page %d Resources: %w", len(*pages), err) }
		resourceObject, err := resolvePDFValueContext(w.ctx, w.objects, inherited.resources)
		if err != nil { return fmt.Errorf("page %d Resources: %w", len(*pages), err) }
		resourceDict, ok := resourceObject.(syntax.Dictionary)
		if !ok && resourceObject != nil { return fmt.Errorf("page %d Resources is %T, not a dictionary", len(*pages), resourceObject) }
		contents, err := pageContentReferences(w.ctx, w.objects, dict["Contents"])
		if err != nil { return fmt.Errorf("page %d Contents: %w", len(*pages), err) }
		*pages = append(*pages, PageInfo{Index: len(*pages), MediaBox: media, CropBox: crop, Rotate: rotate, UserUnit: userUnit, ResourceNames: resources, ContentStreamCount: len(contents)})
		*w.pageContents = append(*w.pageContents, contents)
		if resourceDict == nil { resourceDict = make(syntax.Dictionary) }
		*w.pageResources = append(*w.pageResources, resourceDict)
		return nil
	case "Pages":
		kidsValue, exists := dict["Kids"]
		if !exists { return fmt.Errorf("Pages node has no /Kids") }
		kidsObject, err := resolvePDFValueContext(w.ctx, w.objects, kidsValue)
		if err != nil { return err }
		kids, ok := kidsObject.(syntax.Array)
		if !ok { return fmt.Errorf("Pages /Kids is %T, not an array", kidsObject) }
		pageStart := len(*pages)
		for i, kid := range kids {
			if err := w.walk(kid, inherited, pages, depth+1, nodeRef); err != nil {
				return fmt.Errorf("Pages /Kids[%d]: %w", i, err)
			}
		}
		if w.mode == StrictMode {
			countValue, exists := dict["Count"]
			if !exists { return fmt.Errorf("Pages node is missing /Count") }
			count, ok := countValue.(syntax.Number)
			actual := len(*pages) - pageStart
			if !ok || count < 0 || math.Trunc(float64(count)) != float64(count) { return fmt.Errorf("Pages /Count must be a non-negative integer, got %v", countValue) }
			if float64(count) != float64(actual) { return fmt.Errorf("Pages /Count is %v, but subtree contains %d leaf pages", count, actual) }
		}
		return nil
	default:
		return fmt.Errorf("page tree node has invalid /Type %q", string(typ))
	}
}

// PageContentStream returns a copy of one page content stream's encoded bytes.
// The stream is not filter-decoded; PageContentStreamInfo reports its filter
// names so callers can select an appropriate decoder.
type PageContentStreamInfo struct {
	Index   int
	Length  int
	Filters []string
}

// PageContentStreamInfo returns metadata for one encoded page content stream.
func (d *Document) PageContentStreamInfo(pageIndex, streamIndex int) (PageContentStreamInfo, error) {
	if d == nil { return PageContentStreamInfo{}, nilDocumentError("content", "PageContentStreamInfo") }
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed { return PageContentStreamInfo{}, &Error{Code: ErrClosed, Stage: "content", Op: "PageContentStreamInfo", Offset: -1, Object: -1, Page: pageIndex} }
	if d.pdfState == nil { return PageContentStreamInfo{}, wrapError(ErrInvalidInput, "content", "PageContentStreamInfo", fmt.Errorf("document was opened without OpenPDF")) }
	refs, err := pageContentRefsAt(d.pdfState, pageIndex)
	if err != nil { return PageContentStreamInfo{}, err }
	if streamIndex < 0 || streamIndex >= len(refs) { return PageContentStreamInfo{}, wrapError(ErrInvalidInput, "content", "PageContentStreamInfo", fmt.Errorf("content stream index out of range")) }
	object, err := d.pdfState.objects.Resolve(refs[streamIndex])
	if err != nil { return PageContentStreamInfo{}, classifyContentDecodeError("PageContentStreamInfo", err) }
	stream, ok := object.Value.(syntax.Stream)
	if !ok { return PageContentStreamInfo{}, wrapError(ErrMalformedPDF, "content", "PageContentStreamInfo", fmt.Errorf("page Contents reference is not a stream")) }
	decodedFilters, err := contentFilters(d.pdfState.objects, stream.Dictionary["Filter"], stream.Dictionary["DecodeParms"])
	if err != nil { return PageContentStreamInfo{}, classifyContentDecodeError("PageContentStreamInfo", err) }
	filters := make([]string, len(decodedFilters))
	for index, filter := range decodedFilters { filters[index] = filter.Name }
	return PageContentStreamInfo{Index: streamIndex, Length: len(stream.Data), Filters: filters}, nil
}

// PageContentStream returns encoded bytes for one page content stream.
// It deliberately returns a copy and does not silently decode filters.
func (d *Document) PageContentStream(pageIndex, streamIndex int) ([]byte, error) {
	if d == nil { return nil, nilDocumentError("content", "PageContentStream") }
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed { return nil, &Error{Code: ErrClosed, Stage: "content", Op: "PageContentStream", Offset: -1, Object: -1, Page: pageIndex} }
	if d.pdfState == nil { return nil, wrapError(ErrInvalidInput, "content", "PageContentStream", fmt.Errorf("document was opened without OpenPDF")) }
	refs, err := pageContentRefsAt(d.pdfState, pageIndex)
	if err != nil { return nil, classifyContentDecodeError("DecodePageContentStream", err) }
	if streamIndex < 0 || streamIndex >= len(refs) { return nil, wrapError(ErrInvalidInput, "content", "PageContentStream", fmt.Errorf("content stream index out of range")) }
	object, err := d.pdfState.objects.Resolve(refs[streamIndex])
	if err != nil { return nil, classifyContentDecodeError("PageContentStream", err) }
	stream, ok := object.Value.(syntax.Stream)
	if !ok { return nil, wrapError(ErrMalformedPDF, "content", "PageContentStream", fmt.Errorf("page Contents reference is not a stream")) }
	return append([]byte(nil), stream.Data...), nil
}

func clonePageResourceNames(in PageResourceNames) PageResourceNames {
	return PageResourceNames{
		Fonts: append([]string(nil), in.Fonts...),
		XObjects: append([]string(nil), in.XObjects...),
		ColorSpaces: append([]string(nil), in.ColorSpaces...),
		ExtGStates: append([]string(nil), in.ExtGStates...),
		Shadings: append([]string(nil), in.Shadings...),
		Patterns: append([]string(nil), in.Patterns...),
		Properties: append([]string(nil), in.Properties...),
	}
}

// DecodePageContentStream decodes one page stream with a caller-supplied
// decoded-byte budget. Only Flate, ASCIIHex, and ASCII85 filters are supported.
// DecodePageContentStream decodes one page content stream using a document task slot.
func (d *Document) DecodePageContentStream(pageIndex, streamIndex int, maxDecodedBytes int64) ([]byte, error) {
	return d.DecodePageContentStreamContext(context.Background(), pageIndex, streamIndex, maxDecodedBytes)
}

// DecodePageContentStreamContext is the cancellable variant of DecodePageContentStream.
// Context cancellation is honored while waiting for a document concurrency slot and
// throughout stream filter decoding after admission.
func (d *Document) DecodePageContentStreamContext(ctx context.Context, pageIndex, streamIndex int, maxDecodedBytes int64) ([]byte, error) {
	if ctx == nil { return nil, wrapError(ErrInvalidInput, "content", "DecodePageContentStream", fmt.Errorf("nil context")) }
	if d == nil { return nil, nilDocumentError("content", "DecodePageContentStream") }
	releaseTask, err := d.budget.AcquireTask(ctx)
	if err != nil { return nil, err }
	defer releaseTask()
	if err := ctx.Err(); err != nil { return nil, err }
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed { return nil, &Error{Code: ErrClosed, Stage: "content", Op: "DecodePageContentStream", Offset: -1, Object: -1, Page: pageIndex} }
	if d.pdfState == nil { return nil, wrapError(ErrInvalidInput, "content", "DecodePageContentStream", fmt.Errorf("document was opened without OpenPDF")) }
	if maxDecodedBytes <= 0 { return nil, wrapError(ErrInvalidInput, "content", "DecodePageContentStream", fmt.Errorf("decoded-byte budget must be positive")) }
	refs, err := pageContentRefsAt(d.pdfState, pageIndex)
	if err != nil { return nil, err }
	if streamIndex < 0 || streamIndex >= len(refs) { return nil, wrapError(ErrInvalidInput, "content", "DecodePageContentStream", fmt.Errorf("content stream index out of range")) }
	object, err := d.pdfState.objects.ResolveContext(ctx, refs[streamIndex])
	if err != nil { return nil, classifyContentDecodeError("DecodePageContentStream", err) }
	stream, ok := object.Value.(syntax.Stream)
	if !ok { return nil, wrapError(ErrMalformedPDF, "content", "DecodePageContentStream", fmt.Errorf("page Contents reference is not a stream")) }
	filters, err := contentFiltersContext(ctx, d.pdfState.objects, stream.Dictionary["Filter"], stream.Dictionary["DecodeParms"])
	if err != nil { return nil, classifyContentDecodeError("DecodePageContentStream", err) }
	decoded, releaseDecoded, err := content.DecodeWithBudgetLeaseContext(ctx, stream.Data, filters, maxDecodedBytes, func(n int64) (func(), error) {
		return d.budget.ReserveLease("decoded_bytes", n)
	})
	if err != nil { return nil, classifyContentDecodeError("DecodePageContentStream", err) }
	if releaseDecoded != nil { releaseDecoded() }
	return decoded, nil
}

// DecodePageContents decodes and concatenates every content stream for one page.
// A newline is inserted between streams, as required by PDF Contents-array
// semantics. The caller-supplied budget covers the final decoded byte sequence.
func (d *Document) DecodePageContents(pageIndex int, maxDecodedBytes int64) ([]byte, error) {
	return d.DecodePageContentsContext(context.Background(), pageIndex, maxDecodedBytes)
}

// DecodePageContentsContext is the cancellable variant of DecodePageContents.
// Context cancellation is honored while waiting for a document concurrency slot and
// immediately before document access; an admitted synchronous decode is not preempted.
func (d *Document) DecodePageContentsContext(ctx context.Context, pageIndex int, maxDecodedBytes int64) ([]byte, error) {
	if ctx == nil { return nil, wrapError(ErrInvalidInput, "content", "DecodePageContents", fmt.Errorf("nil context")) }
	if d == nil { return nil, nilDocumentError("content", "DecodePageContents") }
	releaseTask, err := d.budget.AcquireTask(ctx)
	if err != nil { return nil, err }
	defer releaseTask()
	if err := ctx.Err(); err != nil { return nil, err }
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed { return nil, &Error{Code: ErrClosed, Stage: "content", Op: "DecodePageContents", Offset: -1, Object: -1, Page: pageIndex} }
	if d.pdfState == nil { return nil, wrapError(ErrInvalidInput, "content", "DecodePageContents", fmt.Errorf("document was opened without OpenPDF")) }
	if maxDecodedBytes <= 0 { return nil, wrapError(ErrInvalidInput, "content", "DecodePageContents", fmt.Errorf("decoded-byte budget must be positive")) }
	refs, err := pageContentRefsAt(d.pdfState, pageIndex)
	if err != nil { return nil, classifyContentDecodeError("DecodePageContents", err) }
	var output []byte
	for index, ref := range refs {
		if err := ctx.Err(); err != nil { return nil, err }
		if index > 0 {
			var appendErr error
			output, appendErr = appendWithinDecodedBudget(output, []byte{'\n'}, maxDecodedBytes)
			if appendErr != nil { return nil, wrapError(ErrMalformedPDF, "content", "DecodePageContents", appendErr) }
		}
		object, err := d.pdfState.objects.ResolveContext(ctx, ref)
		if err != nil { return nil, classifyContentDecodeError("DecodePageContents", err) }
		stream, ok := object.Value.(syntax.Stream)
		if !ok { return nil, wrapError(ErrMalformedPDF, "content", "DecodePageContents", fmt.Errorf("Contents[%d] is not a stream", index)) }
		filters, err := contentFiltersContext(ctx, d.pdfState.objects, stream.Dictionary["Filter"], stream.Dictionary["DecodeParms"])
		if err != nil { return nil, classifyContentDecodeError("DecodePageContents", err) }
		remaining := maxDecodedBytes-int64(len(output))
		decodeBudget := remaining
		if decodeBudget == 0 { decodeBudget = 1 }
		// Keep the decoder's final-buffer lease until the decoded bytes have
		// been copied into the aggregate page buffer. Reserving only after
		// DecodeWithBudget returns leaves the newly allocated decoded slice
		// temporarily unaccounted and lets concurrent decodes exceed the
		// document-wide decoded-byte budget.
		decoded, releaseDecoded, err := content.DecodeWithBudgetLeaseContext(ctx, stream.Data, filters, decodeBudget, func(n int64) (func(), error) {
			return d.budget.ReserveLease("decoded_bytes", n)
		})
		if err != nil { return nil, classifyContentDecodeError("DecodePageContents", err) }
		var ctxErr error
		var appendErr error
		func() {
			// The caller's Context is external code and Err may panic. Keep the
			// decoded-byte lease scoped to this stream so every exit path, including
			// a Context panic, returns the reservation before the next stream.
			if releaseDecoded != nil { defer releaseDecoded() }
			ctxErr = ctx.Err()
			if ctxErr != nil { return }
			output, appendErr = appendWithinDecodedBudget(output, decoded, maxDecodedBytes)
		}()
		if ctxErr != nil { return nil, ctxErr }
		if appendErr != nil { return nil, wrapError(ErrMalformedPDF, "content", "DecodePageContents", appendErr) }
	}
	return output, nil
}

// classifyContentDecodeError preserves operational resource failures while
// classifying malformed filter data as malformed PDF content.
func classifyContentDecodeError(op string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) { return err }
	if IsCode(err, ErrResourceLimit) { return err }
	if errors.Is(err, syntax.ErrResourceLimit) || errors.Is(err, content.ErrDecodedByteLimit) {
		return wrapError(ErrResourceLimit, "content", op, err)
	}
	return wrapError(ErrMalformedPDF, "content", op, err)
}

// appendWithinDecodedBudget grows the concatenated page-content buffer without
// allowing its capacity to exceed the caller's decoded-byte ceiling.
func appendWithinDecodedBudget(dst, src []byte, limit int64) ([]byte, error) {
	if limit <= 0 || int64(len(dst)) > limit || int64(len(src)) > limit-int64(len(dst)) {
		return nil, fmt.Errorf("decoded page content exceeds byte budget %d", limit)
	}
	needed := len(dst) + len(src)
	if needed > cap(dst) {
		maxInt := maxIntValue()
		if limit < int64(maxInt) { maxInt = int(limit) }
		if needed > maxInt { return nil, fmt.Errorf("decoded page content exceeds platform allocation limit") }
		newCap := cap(dst) * 2
		if newCap < 256 { newCap = 256 }
		if newCap > maxInt || newCap < needed { newCap = needed }
		grown := make([]byte, len(dst), newCap)
		copy(grown, dst)
		dst = grown
	}
	return append(dst, src...), nil
}


func contentFilters(objects *syntax.ObjectResolver, filterValue, paramsValue syntax.Object) ([]content.Filter, error) {
	return contentFiltersContext(context.Background(), objects, filterValue, paramsValue)
}

// contentFiltersContext resolves every indirect filter and DecodeParms value
// through the caller Context so cancellation also covers metadata resolution.
func contentFiltersContext(ctx context.Context, objects *syntax.ObjectResolver, filterValue, paramsValue syntax.Object) ([]content.Filter, error) {
	if ctx == nil { return nil, fmt.Errorf("nil context") }
	if err := ctx.Err(); err != nil { return nil, err }
	if filterValue == nil {
		if paramsValue == nil { return nil, nil }
		resolvedParams, err := resolvePDFValueContext(ctx, objects, paramsValue)
		if err != nil { return nil, err }
		if _, ok := resolvedParams.(syntax.Null); ok { return nil, nil }
		return nil, fmt.Errorf("DecodeParms requires Filter")
	}
	resolved, err := resolvePDFValueContext(ctx, objects, filterValue)
	if err != nil { return nil, err }
	var names []syntax.Object
	switch value := resolved.(type) {
	case syntax.Name:
		names = []syntax.Object{value}
	case syntax.Array:
		names = value
	default:
		return nil, fmt.Errorf("stream Filter must be a Name or array of Names")
	}
	var params []syntax.Object
	if paramsValue != nil {
		resolvedParams, err := resolvePDFValueContext(ctx, objects, paramsValue)
		if err != nil { return nil, err }
		switch value := resolvedParams.(type) {
		case syntax.Null:
			params = make([]syntax.Object, len(names))
		case syntax.Dictionary:
			params = []syntax.Object{value}
		case syntax.Array:
			params = value
		default:
			return nil, fmt.Errorf("DecodeParms must be a dictionary, array, or null")
		}
	}
	if paramsValue != nil && len(params) != len(names) {
		return nil, fmt.Errorf("DecodeParms array length %d does not match Filter array length %d", len(params), len(names))
	}
	filters := make([]content.Filter, 0, len(names))
	for index, rawName := range names {
		if err := ctx.Err(); err != nil { return nil, err }
		resolvedName, err := resolvePDFValueContext(ctx, objects, rawName)
		if err != nil { return nil, fmt.Errorf("resolve Filter[%d]: %w", index, err) }
		name, ok := resolvedName.(syntax.Name)
		if !ok { return nil, fmt.Errorf("Filter[%d] must resolve to a Name", index) }
		filter := content.Filter{Name: string(name)}
		if len(params) != 0 && index < len(params) {
			paramObject := params[index]
			paramObject, err = resolvePDFValueContext(ctx, objects, paramObject)
			if err != nil { return nil, fmt.Errorf("resolve DecodeParms[%d]: %w", index, err) }
			if _, ok := paramObject.(syntax.Null); !ok && paramObject != nil {
				dict, ok := paramObject.(syntax.Dictionary)
				if !ok { return nil, fmt.Errorf("DecodeParms[%d] must be a dictionary or null", index) }
				for _, key := range []string{"Predictor", "Colors", "Columns", "BitsPerComponent", "EarlyChange"} {
					if err := setContentFilterParamContext(ctx, objects, &filter, dict, key); err != nil { return nil, err }
				}
			}
		}
		filters = append(filters, filter)
	}
	return filters, nil
}

func setContentFilterParam(objects *syntax.ObjectResolver, filter *content.Filter, dict syntax.Dictionary, key string) error {
	return setContentFilterParamContext(context.Background(), objects, filter, dict, key)
}

func setContentFilterParamContext(ctx context.Context, objects *syntax.ObjectResolver, filter *content.Filter, dict syntax.Dictionary, key string) error {
	if ctx == nil { return fmt.Errorf("nil context") }
	if err := ctx.Err(); err != nil { return err }
	raw, exists := dict[key]
	if !exists { return nil }
	resolved, err := resolvePDFValueContext(ctx, objects, raw)
	if err != nil { return fmt.Errorf("resolve DecodeParms /%s: %w", key, err) }
	number, ok := resolved.(syntax.Number)
	if !ok || math.Trunc(float64(number)) != float64(number) || number < 0 || number >= syntax.Number(maxIntValue()) {
		return fmt.Errorf("DecodeParms /%s must be a non-negative integer", key)
	}
	switch key {
	case "Predictor":
		value := int(number)
		if value != 1 && value != 2 && (value < 10 || value > 15) { return fmt.Errorf("DecodeParms /Predictor value %d is unsupported", value) }
		filter.Predictor = value
	case "Colors":
		if number < 1 { return fmt.Errorf("DecodeParms /Colors must be positive") }
		filter.Colors = int(number)
	case "Columns":
		if number < 1 { return fmt.Errorf("DecodeParms /Columns must be positive") }
		filter.Columns = int(number)
	case "BitsPerComponent":
		if number != 1 && number != 2 && number != 4 && number != 8 && number != 16 { return fmt.Errorf("DecodeParms /BitsPerComponent value %v is unsupported", number) }
		filter.BitsPerComponent = int(number)
	case "EarlyChange":
		if filter.Name != "LZWDecode" && filter.Name != "LZW" { return fmt.Errorf("DecodeParms /EarlyChange requires LZWDecode") }
		if number != 0 && number != 1 { return fmt.Errorf("DecodeParms /EarlyChange must be 0 or 1") }
		value := int(number)
		filter.EarlyChange = &value
	}
	return nil
}
func pageContentRefsAt(state *pdfState, pageIndex int) ([]syntax.Reference, error) {
	if pageIndex < 0 || pageIndex >= len(state.pageContents) {
		return nil, wrapError(ErrInvalidInput, "content", "PageContentStream", fmt.Errorf("page index %d out of range", pageIndex))
	}
	return state.pageContents[pageIndex], nil
}

func pageContentReferences(ctx context.Context, objects *syntax.ObjectResolver, value syntax.Object) ([]syntax.Reference, error) {
	if value == nil { return nil, nil }
	if _, ok := value.(syntax.Null); ok { return nil, nil }
	if ref, ok := value.(syntax.Reference); ok {
		resolved, err := objects.ResolveContext(ctx, ref)
		if err != nil { return nil, fmt.Errorf("resolve Contents reference: %w", err) }
		switch resolved.Value.(type) {
		case syntax.Stream:
			return []syntax.Reference{ref}, nil
		case syntax.Array:
			value = resolved.Value
		default:
			return nil, fmt.Errorf("Contents reference must resolve to a stream or array")
		}
	}
	switch item := value.(type) {
	case syntax.Reference:
		return []syntax.Reference{item}, nil
	case syntax.Array:
		refs := make([]syntax.Reference, 0, len(item))
		for i, child := range item {
			ref, ok := child.(syntax.Reference)
			if !ok { return nil, fmt.Errorf("Contents[%d] must be an indirect reference", i) }
			refs = append(refs, ref)
		}
		return refs, nil
	default:
		return nil, fmt.Errorf("Contents must be a stream reference or an array of references")
	}
}

func pageResourceNames(ctx context.Context, objects *syntax.ObjectResolver, value syntax.Object) (PageResourceNames, error) {
	var names PageResourceNames
	if value == nil { return names, nil }
	resolved, err := resolvePDFValueContext(ctx, objects, value)
	if err != nil { return names, err }
	dict, ok := resolved.(syntax.Dictionary)
	if !ok { return names, fmt.Errorf("Resources must resolve to a dictionary") }
	fields := []struct { key string; target *[]string }{
		{"Font", &names.Fonts}, {"XObject", &names.XObjects}, {"ColorSpace", &names.ColorSpaces},
		{"ExtGState", &names.ExtGStates}, {"Shading", &names.Shadings}, {"Pattern", &names.Patterns}, {"Properties", &names.Properties},
	}
	for _, field := range fields {
		raw, exists := dict[field.key]
		if !exists { continue }
		resolved, err := resolvePDFValueContext(ctx, objects, raw)
		if err != nil { return names, fmt.Errorf("/%s: %w", field.key, err) }
		category, ok := resolved.(syntax.Dictionary)
		if !ok { return names, fmt.Errorf("/%s must resolve to a dictionary", field.key) }
		for name := range category { *field.target = append(*field.target, name) }
		sort.Strings(*field.target)
	}
	return names, nil
}

func streamFilterNames(value syntax.Object) ([]string, error) {
	if value == nil { return nil, nil }
	toName := func(item syntax.Object) (string, error) {
		name, ok := item.(syntax.Name)
		if !ok { return "", fmt.Errorf("stream Filter entries must be names") }
		return string(name), nil
	}
	if name, ok := value.(syntax.Name); ok { return []string{string(name)}, nil }
	array, ok := value.(syntax.Array)
	if !ok { return nil, fmt.Errorf("stream Filter must be a name or array") }
	names := make([]string, 0, len(array))
	for _, item := range array { name, err := toName(item); if err != nil { return nil, err }; names = append(names, name) }
	return names, nil
}

func pageBox(ctx context.Context, objects *syntax.ObjectResolver, value syntax.Object) ([4]float64, error) {
	var box [4]float64
	if value == nil { return box, fmt.Errorf("required /MediaBox is missing") }
	resolved, err := resolvePDFValueContext(ctx, objects, value)
	if err != nil { return box, err }
	array, ok := resolved.(syntax.Array)
	if !ok || len(array) != 4 { return box, fmt.Errorf("box must be an array of four numbers") }
	for i, item := range array {
		number, ok := item.(syntax.Number)
		if !ok || math.IsNaN(float64(number)) || math.IsInf(float64(number), 0) {
			return box, fmt.Errorf("box coordinate %d is not a finite number", i)
		}
		box[i] = float64(number)
	}
	if box[2] <= box[0] || box[3] <= box[1] {
		return box, fmt.Errorf("box has non-positive dimensions")
	}
	return box, nil
}

// intersectPageBoxes returns the visible intersection of a page's CropBox
// and MediaBox. PDF viewers must not expose content outside the media bounds.
func intersectPageBoxes(media, crop [4]float64) ([4]float64, bool) {
	result := [4]float64{
		math.Max(media[0], crop[0]),
		math.Max(media[1], crop[1]),
		math.Min(media[2], crop[2]),
		math.Min(media[3], crop[3]),
	}
	return result, result[2] > result[0] && result[3] > result[1]
}

func pageRotation(ctx context.Context, objects *syntax.ObjectResolver, value syntax.Object) (int, error) {
	if value == nil { return 0, nil }
	resolved, err := resolvePDFValueContext(ctx, objects, value)
	if err != nil { return 0, err }
	number, ok := resolved.(syntax.Number)
	if !ok || math.Trunc(float64(number)) != float64(number) || math.Abs(float64(number)) > 1<<30 {
		return 0, fmt.Errorf("/Rotate must be an integer")
	}
	rotation := int(number) % 360
	if rotation < 0 { rotation += 360 }
	if rotation%90 != 0 { return 0, fmt.Errorf("/Rotate must be a multiple of 90 degrees") }
	return rotation, nil
}

// pageUserUnit reads the page-local /UserUnit value. Unlike page boxes and
// /Rotate, /UserUnit is not inherited through the page tree.
func pageUserUnit(ctx context.Context, objects *syntax.ObjectResolver, value syntax.Object) (float64, error) {
	if value == nil {
		return 1, nil
	}
	resolved, err := resolvePDFValueContext(ctx, objects, value)
	if err != nil {
		return 0, err
	}
	number, ok := resolved.(syntax.Number)
	if !ok || math.IsNaN(float64(number)) || math.IsInf(float64(number), 0) || number <= 0 || number > 75000 {
		return 0, fmt.Errorf("/UserUnit must be a finite number greater than 0 and no greater than 75000")
	}
	return float64(number), nil
}

func minInt64(a, b int64) int64 {
	if a < b { return a }
	return b
}

func maxIntValue() int {
	return int(^uint(0) >> 1)
}
