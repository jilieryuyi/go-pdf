package pdf

import (
	"context"
	"fmt"
	"io"
	"math"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// PageInfo contains the page geometry needed by layout and rendering layers.
// Boxes use PDF user-space coordinates in [llx, lly, urx, ury] order.
type PageInfo struct {
	Index    int
	MediaBox [4]float64
	CropBox  [4]float64
	Rotate   int
}

// pdfState is built only by OpenPDF after the trailer, Catalog, and page tree
// have been validated. It is immutable after publication.
type pdfState struct {
	xref    syntax.XRefTable
	objects *syntax.ObjectResolver
	catalog syntax.Dictionary
	pages   []PageInfo
}

// OpenPDF opens and parses a PDF document using bounded random-access reads.
// Open remains available for callers that only need a retained ReaderAt source.
func OpenPDF(r io.ReaderAt, size int64, opts OpenOptions) (*Document, error) {
	doc, err := Open(r, size, opts)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Document, error) {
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
		return fail(wrapError(ErrMalformedPDF, "xref", "OpenPDF", err))
	}
	objects, err := syntax.NewObjectResolver(r, size, xref, syntax.ResolverOptions{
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
	})
	if err != nil {
		return fail(wrapError(ErrMalformedPDF, "objects", "OpenPDF", err))
	}
	root, ok := xref.Trailer["Root"]
	if !ok {
		return fail(wrapError(ErrMalformedPDF, "catalog", "OpenPDF", fmt.Errorf("trailer has no /Root")))
	}
	catalogObject, err := resolvePDFValue(objects, root)
	if err != nil {
		return fail(wrapError(ErrMalformedPDF, "catalog", "OpenPDF", err))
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

	state := &pdfState{xref: xref, objects: objects, catalog: catalog}
	walker := pageTreeWalker{
		ctx: ctx,
		objects: objects,
		maxNodes: int(opts.Limits.normalized().MaxObjects),
		maxDepth: opts.Limits.normalized().MaxRecursionDepth,
		seen: make(map[syntax.Reference]bool),
	}
	if err := walker.walk(pagesRoot, inheritedPageAttrs{}, &state.pages, 0); err != nil {
		return fail(wrapError(ErrMalformedPDF, "pages", "OpenPDF", err))
	}
	doc.pdfState = state
	return doc, nil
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
	return d.pdfState.pages[index], nil
}

func resolvePDFValue(objects *syntax.ObjectResolver, value syntax.Object) (syntax.Object, error) {
	ref, ok := value.(syntax.Reference)
	if !ok {
		return value, nil
	}
	resolved, err := objects.Resolve(ref)
	if err != nil {
		return nil, err
	}
	return resolved.Value, nil
}

type inheritedPageAttrs struct {
	mediaBox syntax.Object
	cropBox syntax.Object
	rotate syntax.Object
}

type pageTreeWalker struct {
	ctx context.Context
	objects *syntax.ObjectResolver
	maxNodes int
	maxDepth int
	nodes int
	seen map[syntax.Reference]bool
}

func (w *pageTreeWalker) walk(value syntax.Object, inherited inheritedPageAttrs, pages *[]PageInfo, depth int) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if depth > w.maxDepth {
		return fmt.Errorf("page tree depth exceeds limit %d", w.maxDepth)
	}
	if len(*pages) >= w.maxNodes {
		return fmt.Errorf("page count exceeds object budget %d", w.maxNodes)
	}
	if w.nodes >= w.maxNodes {
		return fmt.Errorf("page tree node count exceeds object budget %d", w.maxNodes)
	}
	w.nodes++
	if w.nodes > w.maxDepth* w.maxNodes {
		return fmt.Errorf("page tree traversal budget exceeded")
	}
	if ref, ok := value.(syntax.Reference); ok {
		if w.seen[ref] {
			return fmt.Errorf("duplicate or cyclic page tree reference %d %d", ref.ObjectNumber, ref.Generation)
		}
		w.seen[ref] = true
		resolved, err := w.objects.Resolve(ref)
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

	typ, _ := dict["Type"].(syntax.Name)
	switch string(typ) {
	case "Page":
		media, err := pageBox(w.objects, inherited.mediaBox)
		if err != nil { return fmt.Errorf("page %d MediaBox: %w", len(*pages), err) }
		crop := media
		if inherited.cropBox != nil {
			crop, err = pageBox(w.objects, inherited.cropBox)
			if err != nil { return fmt.Errorf("page %d CropBox: %w", len(*pages), err) }
		}
		rotate, err := pageRotation(w.objects, inherited.rotate)
		if err != nil { return fmt.Errorf("page %d Rotate: %w", len(*pages), err) }
		*pages = append(*pages, PageInfo{Index: len(*pages), MediaBox: media, CropBox: crop, Rotate: rotate})
		return nil
	case "Pages":
		kidsValue, exists := dict["Kids"]
		if !exists { return fmt.Errorf("Pages node has no /Kids") }
		kidsObject, err := resolvePDFValue(w.objects, kidsValue)
		if err != nil { return err }
		kids, ok := kidsObject.(syntax.Array)
		if !ok { return fmt.Errorf("Pages /Kids is %T, not an array", kidsObject) }
		for i, kid := range kids {
			if err := w.walk(kid, inherited, pages, depth+1); err != nil {
				return fmt.Errorf("Pages /Kids[%d]: %w", i, err)
			}
		}
		return nil
	default:
		return fmt.Errorf("page tree node has invalid /Type %q", string(typ))
	}
}

func pageBox(objects *syntax.ObjectResolver, value syntax.Object) ([4]float64, error) {
	var box [4]float64
	if value == nil { return box, fmt.Errorf("required /MediaBox is missing") }
	resolved, err := resolvePDFValue(objects, value)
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

func pageRotation(objects *syntax.ObjectResolver, value syntax.Object) (int, error) {
	if value == nil { return 0, nil }
	resolved, err := resolvePDFValue(objects, value)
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

func minInt64(a, b int64) int64 {
	if a < b { return a }
	return b
}

func maxIntValue() int {
	return int(^uint(0) >> 1)
}
