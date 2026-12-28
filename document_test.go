package pdf

import (
	"bytes"
	"io"
	"testing"
)

func TestDocumentNilReceiverMethods(t *testing.T) {
	var doc *Document

	if got := doc.Size(); got != 0 {
		t.Fatalf("nil document size = %d, want 0", got)
	}
	if got := doc.Budget(); got != nil {
		t.Fatalf("nil document budget = %v, want nil", got)
	}
	if err := doc.Close(); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("nil document close error = %v, want ErrInvalidInput", err)
	}
	if n, err := doc.ReadAt(make([]byte, 1), 0); n != 0 || !IsCode(err, ErrInvalidInput) {
		t.Fatalf("nil document ReadAt = (%d, %v), want (0, ErrInvalidInput)", n, err)
	}
}

func TestOpenUsesRandomAccessSource(t *testing.T) {
	src := bytes.NewReader([]byte("%PDF-1.7 sample"))
	doc, err := Open(src, int64(src.Len()), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	buf := make([]byte, 5)
	n, err := doc.ReadAt(buf, 0)
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if n != 5 || string(buf) != "%PDF-" {
		t.Fatalf("unexpected read: n=%d data=%q", n, buf)
	}
}

func TestDocumentClose(t *testing.T) {
	src := bytes.NewReader([]byte("data"))
	doc, err := Open(src, 4, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := doc.ReadAt(make([]byte, 1), 0); !IsCode(err, ErrClosed) {
		t.Fatalf("expected closed error, got %v", err)
	}
}

func TestReadAtPastEOFReturnsEOF(t *testing.T) {
	doc, err := Open(bytes.NewReader([]byte("abc")), 3, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	buf := make([]byte, 5)
	n, err := doc.ReadAt(buf, 0)
	if n != 3 || err != io.EOF {
		t.Fatalf("expected partial read with EOF, got n=%d err=%v", n, err)
	}
}

func TestDocumentReadAtValidatesOffsetsAndEmptyReads(t *testing.T) {
	doc, err := Open(bytes.NewReader([]byte("abc")), 3, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	if n, err := doc.ReadAt(nil, 3); n != 0 || err != nil {
		t.Fatalf("empty read at EOF = (%d, %v), want (0, nil)", n, err)
	}
	for _, off := range []int64{-1, 4} {
		if _, err := doc.ReadAt(make([]byte, 1), off); !IsCode(err, ErrInvalidInput) {
			t.Errorf("ReadAt offset %d error = %v, want ErrInvalidInput", off, err)
		}
	}
}
