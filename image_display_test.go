package pdf

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestBuildPageImageDisplayListContextHonorsPreCanceledContextBeforeTracing(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] >>", []byte("q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = doc.BuildPageImageDisplayListContext(ctx, -1, ContentParseOptions{}, ImageXObjectOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled request error = %v, want context.Canceled before page tracing", err)
	}
}
