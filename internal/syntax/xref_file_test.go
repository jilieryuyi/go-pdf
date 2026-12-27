package syntax

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestLocateStartXRef(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	xrefOffset := len(prefix)
	body := append(prefix, []byte("xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 >>\n")...)
	body = append(body, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", xrefOffset))...)
	got, err := LocateStartXRef(bytes.NewReader(body), int64(len(body)), 1024)
	if err != nil { t.Fatal(err) }
	if got != uint64(xrefOffset) { t.Fatalf("startxref = %d, want %d", got, xrefOffset) }
}

func TestParseXRefAtAndPrevChain(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldOffset := len(prefix)
	old := "xref\n0 2\n0000000000 65535 f\n0000000017 00000 n\ntrailer\n<< /Size 2 /Root 1 0 R >>\n"
	data := append(prefix, []byte(old)...)
	newOffset := len(data)
	newer := fmt.Sprintf("xref\n1 1\n0000000029 00001 n\ntrailer\n<< /Size 2 /Prev %d >>\n", oldOffset)
	data = append(data, []byte(newer)...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", newOffset))...)
	reader := bytes.NewReader(data)
	start, err := LocateStartXRef(reader, int64(len(data)), 1024)
	if err != nil { t.Fatal(err) }
	if start != uint64(newOffset) { t.Fatalf("startxref = %d, want %d", start, newOffset) }
	got, err := ParseXRefFile(reader, int64(len(data)), XRefFileOptions{})
	if err != nil { t.Fatal(err) }
	if e := got.Entries[1]; e.Offset != 29 || e.Generation != 1 {
		t.Fatalf("new revision did not override old entry: %#v", e)
	}
	if e := got.Entries[0]; e.Kind != XRefFree {
		t.Fatalf("older free entry missing: %#v", e)
	}
	if _, ok := got.Trailer["Root"].(Reference); !ok {
		t.Fatalf("older Root key not inherited: %#v", got.Trailer["Root"])
	}
	if got.Offset != newOffset { t.Fatalf("merged offset = %d, want %d", got.Offset, newOffset) }
}

func TestParseXRefChainRejectsPrevCycle(t *testing.T) {
	table := "xref\n0 1\n0000000000 65535 f\ntrailer << /Size 1 /Prev 0 >>\n"
	data := []byte(table + "startxref\n0\n%%EOF\n")
	if _, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), 0, XRefFileOptions{}); err == nil {
		t.Fatal("expected /Prev cycle error")
	}
}

func TestLocateStartXRefRejectsMissingAndOutOfRange(t *testing.T) {
	for _, src := range []string{
		"%PDF-1.7\n%%EOF",
		"startxref\n9999\n%%EOF",
		"startxref\nabc\n%%EOF",
	} {
		if _, err := LocateStartXRef(strings.NewReader(src), int64(len(src)), 1024); err == nil {
			t.Errorf("expected startxref error for %q", src)
		}
	}
}

func TestParseXRefChainEnforcesAggregateEntryBudget(t *testing.T) {
	prefix := []byte("%PDF-1.7\n")
	oldOffset := len(prefix)
	old := "xref\n0 2\n0000000000 65535 f\n0000000017 00000 n\ntrailer << /Size 2 >>\n"
	data := append(prefix, []byte(old)...)
	newOffset := len(data)
	newer := fmt.Sprintf("xref\n2 1\n0000000029 00000 n\ntrailer << /Size 3 /Prev %d >>\n", oldOffset)
	data = append(data, []byte(newer)...)
	if _, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), uint64(newOffset), XRefFileOptions{MaxTotalEntries: 2}); err == nil {
		t.Fatal("expected aggregate xref entry budget error")
	}
}
