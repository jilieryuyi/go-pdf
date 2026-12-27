# go-pdf

**A pure-Go PDF document engine — foundation under active development.**

go-pdf aims to provide PDF parsing, creation, rendering, extraction, validation,
editing, and incremental/full rewrite in a resource-bounded architecture.

> **Development status:** Phase 0 foundation is in place and Phase 1 syntax
> work is underway. The repository now includes a byte-oriented PDF Lexer,
> bounded object Parser, classic XRef parsing and revision merging, and an
> XRef-backed random-access ObjectResolver with identity checks. The public
> Document.Open path is **not yet connected** to these syntax components;
> Catalog/Page Tree, indirect Stream Length, compressed object streams,
> general Stream decoding, and rendering remain unimplemented.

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

- `package pdf`: document source lifecycle, `Open`, `OpenFile`, `ReadAt`.
- `Limits` / `Budget`: configurable resource accounting.
- `Error` / `Diagnostic`: machine-readable failures and observations.
- `geometry`: points, rectangles, affine transforms, and inverse transforms.
- `display`: page-scoped backend-neutral command representation.
- `internal/syntax`: byte-oriented Lexer, PDF primitive/composite objects,
  bounded Parser, references, indirect objects, direct-`/Length` raw
  Stream parsing, classic XRef table parsing, bounded startxref discovery, a file-level classic XRef entry point, and
  /Prev revision-chain merging with aggregate entry budgets, and XRef-backed
  indirect object resolution with bounded reads and identity validation
  (XRef streams and bounded compressed object stream support are present; additional predictors and filters remain pending).
- GitHub Actions: Linux, Windows, and macOS test/vet matrix.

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

The current `Open` call establishes a bounded random-access source handle only;
the syntax package is not yet wired into `Document.Open`. PDF header validation,
XRef/trailer resolution, Stream parsing, Catalog/Page Tree, and page access are
still pending. Indirect Stream objects currently require a direct non-negative integer
`/Length`; indirect Length resolution, Filter decoding, and ReaderAt-backed
stream windows remain pending.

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

The XRef-backed resolver resolves type-2 compressed entries from /ObjStm containers. It validates /N, /First, the xref member index and object number, and supports unfiltered or single /FlateDecode streams with a configurable decoded-byte budget (64 MiB by default). Predictors other than 1 and additional filter chains are rejected explicitly. Compressed members have no standalone source byte range and report Offset and End as -1.


### Compressed object streams

The XRef-backed resolver resolves type-2 compressed entries from /ObjStm containers. It validates /N, /First, the xref member index and object number, and supports unfiltered or single /FlateDecode streams with a configurable decoded-byte budget (64 MiB by default). Predictors other than 1 and additional filter chains are rejected explicitly. Compressed members have no standalone source byte range and report Offset and End as -1.
