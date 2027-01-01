// Package pdf provides the public API for reading and creating PDF documents.
//
// The initial framework deliberately separates document lifecycle, resource
// accounting, diagnostics, geometry, and rendering representations. PDF syntax
// interpretation and serialization are added in subsequent implementation
// phases; unsupported operations return explicit errors rather than pretending
// to process document content.
package pdf
