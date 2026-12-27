# go-pdf

**A pure-Go PDF document engine — foundation under active development.**

go-pdf aims to provide PDF parsing, creation, rendering, extraction, validation,
editing, and incremental/full rewrite in a resource-bounded architecture.

> **Development status:** the repository is currently in Phase 0 (engineering
> foundation). The current code provides the initial public package, random
> access source lifecycle, resource accounting, geometry primitives, a
> backend-neutral DisplayList skeleton, and CI. It does **not yet parse PDF
> syntax, resolve cross references, expose pages, or render PDF content**.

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
PDF header, XRef, trailer, object, and page parsing are not implemented yet.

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
