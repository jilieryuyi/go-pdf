# go-pdf

**A pure-Go PDF document engine — foundation under active development.**

go-pdf aims to provide PDF parsing, creation, rendering, extraction, validation,
editing, and incremental/full rewrite in a resource-bounded architecture.

> **Development status:** Phase 0 foundation and substantial Phase 1 syntax
> work are in place. The internal syntax layer includes a byte-oriented Lexer,
> bounded object Parser, classic and stream XRef parsing, revision/hybrid
> merging, indirect Stream Length resolution, compressed object streams, and
> an XRef-backed random-access ObjectResolver. The explicit OpenPDF /
> OpenPDFFile APIs now connect these components to the Catalog and Page Tree
> and expose page count, inherited page geometry/resources, and bounded access to encoded page content streams. General content-stream
> interpretation, rendering, editing, and saving remain under development.

## Design priorities

- Random-access and streaming I/O; avoid reading entire documents into memory.
- Explicit resource limits for input size, objects, decoded data, caches, pixels,
  recursion, temporary storage, and concurrency.
- Structured errors and diagnostics with actionable context.
- A shared geometry and DisplayList foundation for raster, SVG, HTML, and print.
- Editing through tracked changes and transactions; incremental save and full
  rewrite are separate, testable paths.
- Compatibility, security, fuzzing, visual regression, and memory benchmarks
  are release requirements.

## Current foundation

- Image XObject decoding supports Indexed lookup streams, color-key `/Mask` arrays, DeviceGray `/SMask` alpha images (including `/Matte` restoration for DeviceGray/RGB/CMYK parents), and referenced one-bit stencil `/Mask` streams. Mask inputs use bounded filter decoding, encoded/decoded-byte budgets, dimension and polarity validation, and cancellation-aware cleanup. Unsupported codecs and color spaces remain explicit errors.

- `package pdf`: document source lifecycle, `Open`, `OpenFile`, `OpenPDF`, `OpenPDFFile`, `ReadAt`, `PageCount`, and `Page` geometry access.
- `Limits` / `Budget`: configurable resource accounting, including context-aware document task admission via `AcquireTask`, idempotent temporary-resource leases via `ReserveLease`, document-wide `MaxReadBytes`, retained resolver-cache leases, and active-task diagnostics.
- `Error` / `Diagnostic`: machine-readable failures and observations.
- `geometry`: points, rectangles, affine transforms, and inverse transforms.
- `display`: page-scoped backend-neutral command representation; standalone clip snapshots have independent depth and aggregate retained-geometry budgets.
- `internal/syntax`: byte-oriented Lexer and bounded Parser; direct and indirect
  Stream Length handling; classic/XRef Stream parsing; bounded startxref and
  /Prev revision traversal; hybrid /XRefStm merging; compressed /ObjStm objects;
  and bounded, cached, identity-checked indirect object resolution.
- GitHub Actions: Linux and Windows test/vet matrix on Go 1.23; Go-version breadth remains a follow-up.

## Quick start (foundation API)

```go
package main

import (
	"fmt"
	"log"

	pdf "github.com/jilieryuyi/go-pdf"
)

func main() {
	doc, err := pdf.OpenFile("input.pdf", pdf.OpenOptions{
		Limits: pdf.DefaultLimits(),
		Mode:   pdf.StrictMode,
	})
	if err != nil {
		log.Fatal(err)
	}
	defer doc.Close()
	fmt.Println("source bytes:", doc.Size())
}
```

The `Open` and `OpenFile` calls establish a bounded random-access source
handle. Use `OpenPDF` or `OpenPDFFile` when the document should be parsed:
these APIs resolve the XRef/trailer, Catalog, and Page Tree and expose inherited
MediaBox, CropBox, and Rotate values through `Page`. Content-stream execution and general resource decoding remain partial. A named
page Image XObject can be decoded to bounded RGBA pixels for supported filters
and device/Indexed color spaces, including color-key `/Mask` transparency,
referenced one-bit stencil `/Mask` streams, and 8/16-bit DeviceGray `/SMask`
alpha images. Non-null `/Matte` arrays are supported for DeviceGray, DeviceRGB,
and DeviceCMYK parent images, with source-component unpremultiplication before
color conversion. Explicit stencil masks validate dimensions and `/Decode`
polarity and share encoded/decoded-byte budgets. Image placement and
DisplayList emission are not yet implemented. Document modification is not yet implemented.

## Development

Requires Go 1.22 or newer.

```sh
go test ./...
go test -race ./...
go vet ./...
make check
```

See [the development plan](docs/DEVELOPMENT_PLAN.md) and
[architecture baseline](docs/ARCHITECTURE.md).


### Resolver cache budget

The XRef-backed resolver now bounds retained cache entries by both count
(default 4,096 objects) and estimated bytes (default 64 MiB), with LRU eviction.
Objects larger than the entire cache budget are returned without being cached.
The byte count is an accounting estimate rather than an exact Go heap measure;
per-object read-window allocation is still separately bounded by
`MaxObjectBytes` (default 16 MiB).


### Progressive object reads

`ObjectResolver` now starts each object read with a 4 KiB `ReaderAt` window
(default) and doubles it only when the object parser needs more input. The
window is capped by `MaxObjectBytes` (default 16 MiB) and the remaining file
length. Small objects therefore avoid allocating the former fixed 16 MiB
buffer. This is bounded progressive buffering, not yet zero-copy or streaming
consumption of large Stream payloads.


### Compressed object streams

The XRef-backed resolver resolves type-2 compressed entries from `/ObjStm` containers. It validates `/N`, `/First`, member offsets, object identity, and the XRef member index. It supports unfiltered or single `/FlateDecode` streams with a configurable decoded-byte budget (64 MiB by default). Predictors other than 1 and additional filter chains are rejected explicitly. Compressed members have no standalone source byte range and report Offset and End as -1.

### Hybrid cross-reference sections

Classic XRef tables with a trailer `/XRefStm` pointer merge entries from the supplemental XRef stream. The supplement is parsed directly as an XRef stream using a bounded section window; it is not recursively treated as another XRef section. Existing classic entries take precedence over supplemental entries when object numbers overlap.


### Parsed document and page-tree entry point

`OpenPDF` and `OpenPDFFile` build on the bounded syntax layer. They resolve
the trailer `/Root`, validate the Catalog and traverse the Pages tree with
cycle, depth, node-count, and context-cancellation guards. Page geometry
inherits `/MediaBox`, `/CropBox`, and `/Rotate` from ancestor Pages nodes.
`PageCount` returns the leaf-page count and `Page(index)` returns page geometry
and inherited resource-name inventories. `PageContentStreamInfo` and
`PageContentStream` expose one encoded content stream at a time. Bounded
Flate, ASCIIHex, and ASCII85 decoding is available through
`DecodePageContentStream`. `ParsePageContents` parses decoded operator
sequences, including opaque binary inline-image payloads; graphics and text
operators are still only partially interpreted by higher-level traces.


### Page resources and content stream access

Page-tree inheritance now includes the Resources dictionary. The public
`PageResourceNames` inventory reports names in Font, XObject, ColorSpace,
ExtGState, Shading, Pattern, and Properties categories. Page content may be a
single stream reference or an array (including an indirectly referenced array).
Use `PageContentStreamInfo` to inspect encoded length and filter names, then
`PageContentStream` to obtain a defensive copy of one encoded stream. The API
does not silently decode filters or concatenate streams; this keeps memory use
bounded to one stream per call and preserves the original encoded bytes.


### Content-stream operator parser

The internal `content` package now tokenizes decoded content streams into ordered
operator records with their operand objects and source offsets. It accepts
primitive, array, and dictionary operands, preserves unknown operators, and
bounds token size, nesting, operands, operation count, and inline-image bytes. Inline images (`BI`/`ID`/`EI`) are retained as opaque binary payloads with their inline dictionaries; a bounded whitespace/delimiter heuristic locates `EI` and resumes parsing subsequent operators. The public `Document.ParsePageContents` API composes stream-filter decoding,
Contents-array concatenation, and operator parsing. It also exposes bounded graphics-state and path semantic traces; see the sections below.

### Bounded stream filter decoding

The internal content package supports bounded FlateDecode (including
TIFF/PNG predictors), LZWDecode (including EarlyChange and predictors),
RunLengthDecode, ASCIIHexDecode, and ASCII85Decode filter chains. The public
Document.DecodePageContentStream method applies a caller-supplied decoded-byte
budget and reads one page stream at a time. Unsupported filters fail explicitly
rather than returning potentially incorrect bytes. CCITT, DCT/JPEG, JPX, and
JBIG2 codecs remain unsupported.

Page content arrays can be decoded and joined with a newline separator using
Document.DecodePageContents. Its byte budget applies to the final concatenated
sequence; decoding remains stream-by-stream rather than loading all encoded
streams into one intermediate buffer.

### Public page content operations

Document.ParsePageContents provides the first public bridge from a parsed page
to decoded content operators. It returns operator names, operand values, and
source offsets using public recursive ContentValue types. Decode, token,
nesting, operand, object, and operation budgets can be configured through
ContentParseOptions, including a per-inline-image byte budget. Inline image payloads are exposed as opaque bytes and are not yet decoded into image samples or rendered.


### Graphics-state tracing

The public `Document.TracePageGraphicsState` API currently applies the `q`, `Q`, and `cm`
operators, records the current transformation matrix and stack depth, and enforces a
configurable graphics-state stack limit. Other graphics and text operators are parsed but
not yet interpreted.


### Graphics-state attributes and ExtGState

The graphics-state trace interprets line width/cap/join, miter limit, dash pattern,
rendering intent, flatness, and stroke adjustment (`w`, `J`, `j`, `M`, `d`, `ri`,
`i`, and `SA`). Page-scoped `/ExtGState` resources can be resolved through
`PageExtGState` and applied by the `gs` operator. The implemented subset includes
line attributes, stroke/fill alpha constants, blend-mode names, overprint flags,
alpha-is-shape, text knockout, and rendering attributes. Missing dictionary keys
preserve the current graphics state. Soft-mask dictionaries and non-identity
transfer functions are rejected explicitly; no renderer consumes these attributes
yet.

Odd-length PDF dash arrays are repeated once before alternating dash/gap entries, as required by PDF semantics. Zero-length dash/gap entries are also handled without advancing path distance; adjacent on intervals are joined, including across closed-subpath seams. Ordinary strokes and zero-width hairline conversion share the same effective-period validation and phase handling. Path construction, painting semantics, and clipping requests are traced by `TracePagePaths`; actual path rasterization and clip-region boolean evaluation remain unimplemented.


### Path construction and painting trace

`Document.TracePagePaths` interprets PDF path construction operators
(`m`, `l`, `c`, `v`, `y`, `h`, `re`), path painting operators
(`S`, `s`, `f`, `F`, `f*`, `B`, `B*`, `b`, `b*`, `n`),
and clipping requests (`W`, `W*`). Path coordinates are transformed using
the CTM active when each segment is constructed. The trace records stroke,
fill, fill rule, and pending clip semantics in page-scoped `PathPaint` values.
Graphics-state nesting remains bounded. This is an intermediate semantic
representation only: curve flattening, stroke expansion, clip-region
intersection, and actual PNG/SVG rendering are not implemented yet.


### Flattened vector paths and display-list bridge

Cubic Bézier path segments can be adaptively flattened with
`PathPaint.Flatten(tolerance, maxSegments)`. The De Casteljau subdivision
uses a page-space tolerance and a hard segment/depth budget. Subpath boundaries
and closure are retained; PDF fill and clipping implicitly close open contours.

`Document.BuildPageDisplayList` converts page path traces into backend-neutral
`display.KindPath` commands with flattened contours, paint/fill-rule/clipping
flags, and conservative centerline bounds. Stroke expansion and execution of
clip intersections are still backend responsibilities and are not yet present.


### Polygon fill-rule evaluation

The geometry package exposes `geometry.ContainsPath` for flattened polygon
contours. It supports both PDF nonzero-winding and even-odd fill rules,
implicitly closes contours, and treats points on edges as inside.
The backend-neutral `display.Path` exposes `ContainsFillPoint` and
`ContainsClipPoint` helpers for evaluating one path's fill or pending clip.
Clip intersection with the previously active clip stack is not performed here.


### Clip stack and nested graphics state

The display package provides `display.ClipStack` to evaluate the intersection
of successive flattened clipping paths. It snapshots pushed paths, bounds both
clip depth and save depth, and supports `Save`/`Restore` for PDF graphics-state
nesting. An empty stack represents the unrestricted initial clip. This is a
point-query representation over polygonal contours, not a raster mask or a
general-purpose polygon boolean output.


### CI queue behavior

The workflow intentionally does not define a GitHub Actions concurrency group.
GitHub permits only one pending run per concurrency group and replaces an
older pending run when a newer run arrives. Removing that group prevents rapid
main-branch commits from cancelling the queued validation run. The workspace
preflight still checks the checkout root and `go.mod` before Go setup.


Path display commands retain PDF stroke state (`w`, `J`, `j`, `M`, `d`) across `q`/`Q`, resolve it at paint time, and carry conservative stroke-expanded bounds.


### Concurrent source-read budget

`ResolverOptions.MaxConcurrentReads` limits simultaneous source `ReaderAt`
calls (default 64). Values above 1,024 are rejected at resolver construction
to keep semaphore allocation bounded. This limit covers ordinary indirect
object reads and indirect stream-length lookups; parsing remains concurrent
after a source read completes.


### Aggregate concurrent source-read memory budget

ResolverOptions.MaxConcurrentReadBytes defaults to 64 MiB and limits the
aggregate allocation size of buffers used by simultaneous ReaderAt calls.
The resolver reserves bytes before allocating a read buffer and retains the
reservation through parsing and stream-payload detachment. Values above 1 GiB
are rejected. This is separate from MaxConcurrentReads (default 64) and
MaxObjectBytes (default 16 MiB); parsed objects and retained streams remain
subject to their own cache and object budgets.


The aggregate source-read reservation covers both the synchronous ReaderAt call
and the subsequent syntax parse of its returned window. This keeps the temporary
read-window budget active while Stream.Data may still alias that buffer.

Parsed stream payloads are detached into exact-length owned storage before the
temporary read-window reservation is released, preventing small cached streams
from retaining oversized progressive read buffers.

The MaxConcurrentReads slot is retained through parsing and stream-payload
detachment, so it also bounds simultaneous live parse windows rather than only
the duration of ReaderAt calls. Nested indirect stream-length reads fail fast
if they cannot acquire an additional slot or byte reservation.


### Aggregate decoded object-stream memory budget

ResolverOptions.MaxConcurrentDecodedObjectStreamBytes defaults to at least MaxDecodedObjectStreamBytes (and otherwise 64 MiB)
and bounds concurrent decoded /ObjStm payload allocations. Each compressed
object resolution reserves the per-stream MaxDecodedObjectStreamBytes ceiling
before decompression and releases it afterward. The aggregate budget must be
at least the per-stream limit. This intentionally conservative accounting
prevents concurrent decompressions from multiplying the configured per-stream
ceiling; header and member-index bookkeeping remain separately bounded by
MaxObjectStreamObjects.


Concurrent resolution of different compressed members from the same /ObjStm shares one in-flight decompression result. Its aggregate decoded-memory reservation remains held until every waiting member has completed parsing, after which the shared payload is released.


OpenPDF configures both the per-object-stream decoded-byte ceiling and its aggregate concurrent decoded-object-stream budget from the normalized document MaxDecodedBytes limit. This keeps the default 512 MiB document decode ceiling internally compatible while retaining the resolver's validation for explicitly mismatched low-level configurations.


DecodePageContents also caps the backing capacity of its concatenated output
buffer at the caller-supplied decoded-byte budget, not merely its logical length.
This does not include temporary allocations used internally by individual
filter stages.

Object-stream Flate decoding accumulates output in bounded chunks and caps the decoded payload slice capacity at the configured decoded-byte budget. This avoids possible backing-array over-allocation by io.ReadAll over a limited reader. The limit applies to the retained decoded payload; decoder internals and member-header bookkeeping are separate allocations.

Object-stream header parsing validates whether `/N` can fit inside `/First` before scanning, then retains only the requested member and its successor offset rather than allocating full member-number and offset arrays. Duplicate object numbers, offset ordering, and header completeness remain validated.

Resolver-driven Flate object-stream decoding observes request cancellation between bounded output reads and releases its aggregate decoded-stream reservation when canceled. A synchronous read already in progress remains non-interruptible and is checked immediately after it returns.

Resolver cache byte estimates now account for slice backing capacity in names, strings, arrays, and stream payloads, reducing undercounting when short parsed values retain larger allocations. `CachedBytes` remains an estimate rather than an exact heap measurement.

Resolver cache estimates now inspect Array backing slots through slice capacity, including references beyond the visible length that can remain alive after reslicing. This reduces undercounting of nested allocations retained by cached arrays.


Page-content filter chains account their live intermediate buffers against the document-wide decoded-byte budget, including overlapping PNG/TIFF Predictor buffers. Returned decoded byte slices remain caller-owned and are bounded by the requested per-call decoded-byte limit.


Content filter output capacity is reserved against the document decoded-byte budget before allocation. Flate output grows incrementally, with old and replacement buffer capacities both accounted during growth.


Page-content decoding observes the document's MaxConcurrentTasks limit. Existing synchronous methods remain available; DecodePageContentStreamContext and DecodePageContentsContext allow cancellation while waiting for a concurrency slot. Once admitted, decoding runs synchronously to completion.


### Stroke join predicate inputs

Round and miter join membership is determined from finite, non-zero segment directions and the shared vertex. The predicate does not require cached segment lengths or endpoints, so direct geometric queries remain valid with direction-only segment values. Rasterized path segments continue to be fully validated when constructed.


### Aggregate stroke geometry budget

`RasterizePathStrokeMask` now applies `StrokeRasterOptions.MaxGeometryElements`
(default 262,144) to the aggregate path and active-clip contour descriptors and
their points before copying geometry. Empty contours are charged too. This is
separate from the sample-evaluation budget and rejects oversized intermediate
geometry before modifying the caller's destination mask.


Closed two-point stroke contours are treated as closed, cap-free degenerate
subpaths; the closing edge does not create a second overlapping reverse segment.


### Predefined Type 0 identity CMaps

The font layer recognizes the predefined `Identity-H` and `Identity-V` Encoding CMaps. Both decode fixed two-byte big-endian character codes to the same numeric CID; the returned descriptor separately identifies vertical writing mode for `Identity-V`. Other predefined CMaps remain unsupported and are rejected explicitly. Vertical metrics and text positioning are not implemented by this mapping layer.


### CMap writing mode

The bounded CMap parser reads the PostScript `/WMode 0 def` and
`/WMode 1 def` declarations and exposes `CMap.WritingMode()` /
`CMap.IsVertical()`. An absent declaration uses horizontal mode. The
predefined `Identity-H` and `Identity-V` mappings report matching writing
mode metadata. This is encoding metadata only; vertical metrics and text
positioning are not yet implemented.


### CIDFont horizontal widths

The font layer includes a bounded parser for resolved CIDFont `/W` and `/DW` values. It supports both standard horizontal width forms, uses the PDF default width of 1000 when `/DW` is absent, and rejects malformed or overlapping ranges and excessive explicit entries. This is a font-metric primitive; PDF font dictionary/reference assembly and vertical metrics are not yet included.


### CIDFont vertical metrics

The font layer also parses bounded CIDFont `/W2` and `/DW2` vertical metrics, including both standard range forms, signed vertical displacements and origins, and the PDF default vertical metrics.

 
### Type 0 font runtime model

The font package provides a unified Type 0 runtime model that combines Encoding/ToUnicode mappings, CIDFont horizontal and vertical metrics, and an optional CID-to-GID map while preserving each identifier namespace.

 
### Type 0 PDF font dictionaries

The font package can assemble a Type 0 runtime resource from a fully resolved PDF font dictionary, including descendant CIDFont metadata, CMaps, CID metrics, and optional CID-to-GID mapping. Filtered streams are decoded through an explicit bounded callback.

 
### Page Type 0 font resources

Use `Document.PageType0Font(pageIndex, resourceName, opts)` to resolve a named Type 0 font from inherited page resources. The document resolves indirect objects and decodes font streams using its bounded PDF filter pipeline and shared resource budget.


### Type 0 text tracing

\`Document.TracePageText(pageIndex, PageTextOptions{})\` interprets common PDF text operators for Type 0 page fonts and returns glyph records with Unicode (when available), CID/GID, user-space positions, and text advances. This is a text extraction/layout primitive, not a complete glyph renderer.


Vertical Type 0 text events also expose \`GlyphOrigin\` (from the CID vertical origin metrics) separately from the text pen \`Origin\`, plus the active \`RenderingMode\`. Vertical character spacing is included in the vertical displacement.


The tracer also honors graphics-state \`q\`/\`Q\` save/restore for text-state parameters (font selection, spacing, scaling, leading, rise, and rendering mode). Text and line matrices are intentionally not restored by \`Q\`. Stack depth is bounded by \`ContentParseOptions.MaxGraphicsStateDepth\`.


Text glyph events now also include the active CTM and CTM-transformed origin, glyph origin, and advance (\`DeviceOrigin\`, \`DeviceGlyphOrigin\`, \`DeviceAdvance\`). The tracer interprets \`cm\` and includes CTM in the \`q\`/\`Q\` graphics-state stack. These are coordinates after the PDF CTM, not raster pixel coordinates.


### Bounded SFNT font directory access

The font package now provides `ParseSFNT(io.ReaderAt, size, options)` for
single-face SFNT directory inspection. It reads only the header and bounded
directory at open time; table data remains lazy and is fetched with
`ReadTable` under a configurable byte limit. Supported directory flavors are
TrueType, legacy Apple True, legacy Type 1, and OpenType/CFF. TTC collections
and table-specific parsing (including TrueType glyph outlines) are not yet
supported.


### TrueType horizontal metrics

The font package can parse the core TrueType `head`, `maxp`, `hhea`, and
`hmtx` tables through `ParseTrueTypeMetrics`. It validates table versions,
header fields and glyph/metric counts, and resolves each GID's horizontal
advance and left side bearing, including the shared-advance encoding used by
the compact `hmtx` format. TrueType `loca` and `glyf` outline decoding is
and bounded composite outline expansion are implemented; renderer integration remains separate.


### TrueType glyph offset indexing

The font package parses short and long TrueType `loca` tables through
`ParseTrueTypeLoca`, validates their offsets against the companion `glyf`
table, and exposes bounded per-GID byte ranges. This provides the index needed
for subsequent simple and composite glyph outline decoding.


TrueType font support includes bounded random-access reads for individual
SFNT table ranges and an initial simple-glyph decoder that returns contour
endpoints, design-unit points, and on-curve flags. Composite glyphs can be expanded through `ExpandTrueTypeGlyph` into the same point/contour model, then converted to quadratic paths. Direct renderer integration remains in progress.


### TrueType quadratic outline paths

Decoded simple glyph contours can be converted with `TrueTypeGlyphPath` into
backend-neutral move, line, quadratic Bézier, and close segments. The converter
implements implied on-curve midpoint rules for adjacent off-curve points and
keeps coordinates in font design units. Composite glyph expansion and direct
renderer integration remain in progress.


TrueType composite glyph component records are parsed with bounded component and instruction budgets. `ExpandTrueTypeGlyph` recursively resolves components, applies F2Dot14 transforms and XY/point-matching placement, and enforces cycle/depth/point/component limits. Expanded outlines can be passed to `TrueTypeGlyphPath`.



### Bounded fill-raster geometry

`RasterizePathFillMask` independently bounds aggregate fill and active-clip
geometry with `FillRasterOptions.MaxGeometryElements` (default 262,144
elements). The budget accounts for contour descriptors, active-clip
descriptors, and source points traversed by point-in-path predicates. It is
separate from both the sample-predicate budget and the worst-case point-visit
budget (`FillRasterOptions.MaxPointEvaluations`, default 64 Mi). This prevents
a small tile with extremely complex contours from causing unbounded traversal,
and prevents many samples over moderately complex contours from multiplying
into excessive CPU work. Geometry is
validated before per-tile polygon descriptor allocation and before the
destination mask is cleared; a budget rejection therefore preserves existing
destination bytes.



### Fill-raster geometry validation and fuzzing

Before allocating polygon views or clearing the destination mask,
`RasterizePathFillMask` rejects NaN and infinite coordinates in both fill
contours and active-clip contours. Rejected geometry leaves the destination
unchanged. The display package also includes a bounded fuzz target that
exercises finite contour inputs, optional active clips, and deterministic
repeat rasterization.


### Degenerate fill contours

Point-in-path evaluation ignores zero-area contours, including collinear
contours with three or more vertices and contours containing only repeated
vertices. Boundary-inclusive coverage remains in effect for non-degenerate
contours under both nonzero and even-odd fill rules.


### Numerically stable fill predicates

Point-in-path winding, even-odd ray crossings, and boundary inclusion share a
scaled orientation-sign predicate. Even-odd evaluation compares edge
orientation and vertical direction instead of constructing an intersection
coordinate, avoiding avoidable overflow for large finite coordinates and
underflow for very small finite geometry.


Fill orientation and zero-area checks normalize finite coordinates before subtraction, including opposite-sign extreme values. Regression coverage includes both PDF fill rules and coordinates near the floating-point limit.


Point-in-path regression coverage includes self-intersecting contours, horizontal edges, scan rays through vertices, and coincident contours under both PDF fill rules. Boundary and fill-rule semantics are tested independently.


Fill raster regression tests verify coverage invariance for repeated contour vertices and ensure degenerate active clipping contours exclude painted coverage.


Affine fill-raster regression tests compare fill and active-clip coverage under non-uniform scaling, rotation, reflection, and shear to ensure both use the same transformed sample coordinates.


Stroke dash-array entries also consume the aggregate stroke geometry budget. This bounds the cost of scanning large patterns and skipping zero-length dash/gap entries, including on empty paths.

### Type 0 text-showing operator coverage

The bounded `TracePageText` path handles `Tj`, `TJ`, and the PDF single-quote
and double-quote text-showing operators. Quote operators apply line leading
and, for the double-quote form, update word/character spacing before emitting
glyph events. This is still a Type 0 text-tracing subset, not a complete
content interpreter or a general simple-font text extractor.

### PDF simple-font Encoding parser

The internal font package parses resolved simple-font `/Encoding` names and
dictionary objects. It supports predefined 8-bit encoding vectors, optional
`/BaseEncoding`, and `/Differences` arrays with validated code resets and
glyph-name runs. Missing-encoding defaults remain explicit at the call site
because PDF font subtypes select different defaults. ToUnicode mappings take
precedence over glyph-name Unicode fallback. ParseSimpleFontDictionary then
combines the selected encoding with /BaseFont, /Subtype, /Widths, and
optional descriptor /MissingWidth metadata. The caller resolves indirect
references and supplies the subtype-specific default encoding; page-level
resource lookup and text-trace integration remain separate.

### PDF simple-font width metrics

The internal font package now provides a bounded 8-bit width table parser for
`/FirstChar`, `/LastChar`, `/Widths`, and descriptor `/MissingWidth`. Explicit
width ranges are checked for exact cardinality; other character codes use the
descriptor default or zero. This metric parser is also used by ParseSimpleFontDictionary to produce a
single document-independent simple-font resource model. Page-level resource
lookup and text extraction are still separate capabilities.


### Form-scoped font resources

Parsed Form XObjects expose `Document.FormSimpleFont(form, resourceName, opts)`
and `Document.FormType0Font(form, resourceName, opts)` for resolving fonts
from the Form's effective `/Resources /Font` dictionary. A Form that omits
`/Resources` uses its inherited caller scope. Cancellable Context variants are
available, and a Form snapshot is rejected if passed to a different Document.
These APIs assemble font resources only; recursive Form text tracing and glyph
DisplayList emission remain separate work.



### Page simple-font resources

Use `Document.PageSimpleFont(pageIndex, resourceName, PageSimpleFontOptions{})` to resolve a named simple font from inherited page resources. The API resolves indirect font, Encoding, and FontDescriptor objects under explicit traversal and copy budgets, then returns the parsed BaseFont metadata, effective 8-bit encoding, and width table. Defaults are selected by subtype, with Symbol and ZapfDingbats BaseFont exceptions; callers can set `DefaultEncoding` to override the default. `PageSimpleFontContext` provides cancellation. Simple-font text tracing and Type3 charproc rendering are not implied.


### Inline-image decoding and display rasterization

The internal image package validates inline-image dimensions, sample depths,
supported device/Indexed color spaces, and packed sample budgets. It reuses the
bounded content filter decoder for Flate, LZW, RunLength, ASCIIHex, and ASCII85,
then converts DeviceGray, DeviceRGB, DeviceCMYK, and Indexed samples to RGBA8
with Decode-array mapping and sub-byte row handling. DecodeInlineRGBA composes
those stages with separate compressed/sample and final-pixel memory limits.
JPEG-family/JBIG2 codecs, indirect/named color-space resolution, and image-mask
paint integration remain unsupported.

The display package provides immutable RGBAImage snapshots with a configurable defensive-copy byte budget and
RasterizeImageRGBA for nearest-neighbor affine sampling into bounded tiles with
straight-alpha source-over compositing. KindImage commands can carry this
image object. This is a display-layer primitive, not yet an end-to-end PDF
content interpreter connection for inline images or image XObjects.


### Bounded page Image XObject decoding

`Document.DecodePageImageXObject` resolves a named page `/XObject` resource,
validates that it is an indirect `/Subtype /Image` stream, and returns
caller-owned row-major RGBA8 pixels. The current subset supports DeviceGray,
DeviceRGB, DeviceCMYK, and Indexed sample conversion with the bounded Flate,
LZW, RunLength, ASCIIHex, and ASCII85 filter chain. Options independently bound
reference traversal, metadata copies, encoded stream bytes, pixel count,
decoded samples, and final RGBA bytes. Unsupported codecs, named resource color
spaces, image masks, `/Mask`, and `/SMask` fail explicitly. This API decodes
the image resource only; it does not yet interpret the content-stream `Do`
operator, placement CTM, interpolation, or emit a `display.KindImage` command.


### Form XObject invocation tracing

`Document.TracePageXObjectTree` recursively resolves page and Form-local
XObject `Do` operations, preserving invocation order, active CTM, subtype,
and nesting depth. Child records also retain the enclosing Form's
invocation-time `/BBox` and fixed `ClipTransform`; subsequent Form-local
matrix changes do not alter that clip metadata. Traversal is bounded by
depth, object count, decoded Form bytes, and context cancellation. This is
still a resource/placement trace: nested Form painting and recursive
DisplayList emission are not yet implemented.


### Nested Form clipping metadata

Recursive XObject trace records expose the complete enclosing Form clip stack
in outermost-to-innermost order through `FormXObjectTreeInvocation.Clips`.
Each entry carries the Form's local `/BBox` and the fixed transform captured
at invocation. The legacy `ClipBBox` and `ClipTransform` fields continue to
describe the nearest enclosing clip. This metadata preserves the constraints
needed by a future recursive painter; it does not itself rasterize or clip.


### Form vector path groundwork

Parsed Form XObjects can trace their own vector paths with the caller CTM and
Form `/Matrix` composed once, while the transformed Form `/BBox` remains an
active clip across graphics-state saves and restores. A path-only Form
DisplayList builder is available; nested XObjects, text, and page-level
recursive DisplayList integration remain separate unfinished work.


### Recursive Form path display list

A cancellable page-level API can recursively emit vector paths from nested
Form XObjects in hierarchical operator order and preserve ancestor Form
`/BBox` clipping. This is currently path-only: text, Image XObjects, and
ordinary ancestor path-clip propagation across nested `Do` calls remain
outside this API.


### Form paths in combined page display

The page Combined DisplayList now includes vector paths from recursively
invoked Form XObjects, in addition to page-level paths, text, and images.
Form subtree commands are ordered at their root page invocation and preserve
their BBox/Form-local clips. Form-local text and images, and ordinary path
clip propagation across nested Form invocations, remain in progress.


Form subtree commands carry a precomputed-clip marker so combined-list
assembly can intersect Form-local BBox clips with page clips without replacing
or duplicating the existing page path clip snapshots.

### Recursive Form image display

`BuildPageFormImageDisplayList` and its cancellable/display-space variants recursively emit Image XObjects referenced by page Forms and nested Forms. Image resources are resolved in each Form's own `/Resources` scope, nested CTMs are composed into page user space, and all enclosing Form `/BBox` clips are retained on the image command. The shared image decoder continues to enforce encoded, sample, pixel, and output limits.

This dedicated API currently emits Form-descendant images only. A unified, correctly interleaved Form path/text/image paint stream and propagation of ordinary Form path clipping across nested `Do` operators remain unfinished.

### Aggregate image-memory budget

Image DisplayList builders bound the total retained RGBA payload, not only each
individual image. Configure `ImageXObjectOptions.MaxTotalPixelBytes` to set the
per-build aggregate limit; zero selects the 512 MiB default. The combined page
builder shares one aggregate budget between page-level images and recursively
expanded Form images. This bounds retained image payloads in the resulting list;
it does not claim to bound every temporary allocation made by an image codec.


### Form XObject text tracing

Use `Document.TraceFormText(form, callerCTM, PageTextOptions{})` to interpret
text-state and text-show operators in a parsed Form stream. Font lookup uses
the Form's effective resource scope, including inherited resources when the
Form omits `/Resources`. The returned glyph events retain Form-local text
coordinates and expose a CTM/device position composed with the caller transform
and Form `/Matrix`. Form text tracing also captures the supported Form-local line graphics
state operators q/Q, cm, w, J, j, M, and d on each glyph event, including
restored state after Q. Form-local /ExtGState resource resolution and recursive
Form glyph-outline emission into the combined DisplayList remain separate work.

