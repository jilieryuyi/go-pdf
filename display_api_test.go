package pdf

import (
	"context"
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/font"
)

func TestDisplayBuildersRejectNilDocument(t *testing.T) {
	var doc *Document
	ctx := context.Background()
	builders := []struct {
		name string
		build func() error
	}{
		{"page image", func() error { _, err := doc.BuildPageImageDisplayListContext(ctx, 0, ContentParseOptions{}, ImageXObjectOptions{}); return err }},
		{"page image display-space", func() error { _, err := doc.BuildPageImageDisplayListForDisplay(0, ContentParseOptions{}, ImageXObjectOptions{}); return err }},
		{"Form image", func() error { _, err := doc.BuildPageFormImageDisplayListContext(ctx, 0, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16); return err }},
		{"Form image display-space", func() error { _, err := doc.BuildPageFormImageDisplayListForDisplayContext(ctx, 0, ContentParseOptions{}, ImageXObjectOptions{}, 8, 16); return err }},
		{"Form path", func() error { _, err := doc.BuildPageFormPathDisplayListContext(ctx, 0, ContentParseOptions{}, 0.1, 64, 8, 16); return err }},
		{"Form path display-space", func() error { _, err := doc.BuildPageFormPathDisplayListForDisplayContext(ctx, 0, ContentParseOptions{}, 0.1, 64, 8, 16); return err }},
		{"Form text", func() error { _, err := doc.buildPageFormTextDisplayListContext(ctx, 0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 64, geometry.Identity(), 8, 16); return err }},
	}
	for _, tc := range builders {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.build(); !IsCode(err, ErrInvalidInput) {
				t.Fatalf("error = %v, want ErrInvalidInput", err)
			}
		})
	}
}


func TestPageAndFormDisplayBuildersRejectNilDocument(t *testing.T) {
	var doc *Document
	builders := []struct {
		name string
		build func() error
	}{
		{"page paths", func() error { _, err := doc.BuildPageDisplayList(0, ContentParseOptions{}, 0.1, 64); return err }},
		{"page paths display-space", func() error { _, err := doc.BuildPageDisplayListForDisplay(0, ContentParseOptions{}, 0.1, 64); return err }},
		{"combined", func() error { _, err := doc.BuildPageCombinedDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 64); return err }},
		{"combined display-space", func() error { _, err := doc.BuildPageCombinedDisplayListForDisplay(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 64); return err }},
		{"page text", func() error { _, err := doc.BuildPageTextDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 64); return err }},
		{"page text display-space", func() error { _, err := doc.BuildPageTextDisplayListForDisplay(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 64); return err }},
		{"Form text", func() error { _, err := doc.BuildFormTextDisplayList(&FormXObject{}, geometry.Identity(), PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 64); return err }},
	}
	for _, tc := range builders {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.build(); !IsCode(err, ErrInvalidInput) {
				t.Fatalf("error = %v, want ErrInvalidInput", err)
			}
		})
	}
}

func TestPageDisplayBuildersValidateOptionsBeforeNilDocument(t *testing.T) {
	var doc *Document
	if _, err := doc.BuildPageDisplayList(0, ContentParseOptions{}, 0, 64); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("invalid flatten options error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.BuildPageCombinedDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0, 64); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("invalid combined options error = %v, want ErrInvalidInput", err)
	}
}
