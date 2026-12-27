package syntax

import "testing"

func TestParseClassicXRefTable(t *testing.T) {
	src := []byte("xref\n0 3\n0000000000 65535 f\n0000000017 00000 n\n0000000081 00002 n\ntrailer\n<< /Size 3 /Root 1 0 R >>\n")
	got, err := ParseXRefTable(src, XRefOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Entries) != 3 {
		t.Fatalf("entry count = %d", len(got.Entries))
	}
	if e := got.Entries[0]; e.Kind != XRefFree || e.Generation != 65535 {
		t.Fatalf("free entry = %#v", e)
	}
	if e := got.Entries[1]; e.Kind != XRefInUse || e.Offset != 17 {
		t.Fatalf("object 1 entry = %#v", e)
	}
	if e := got.Entries[2]; e.Kind != XRefInUse || e.Offset != 81 || e.Generation != 2 {
		t.Fatalf("object 2 entry = %#v", e)
	}
	if got.Trailer["Size"] != Number(3) {
		t.Fatalf("trailer Size = %#v", got.Trailer["Size"])
	}
	if ref, ok := got.Trailer["Root"].(Reference); !ok || ref.ObjectNumber != 1 {
		t.Fatalf("trailer Root = %#v", got.Trailer["Root"])
	}
}

func TestParseXRefRejectsMalformedTables(t *testing.T) {
	cases := []string{
		"notxref",
		"xref\n0 1\n0000000000 65535 x\ntrailer << >>",
		"xref\n0 1\n0000000000 65536 f\ntrailer << >>",
		"xref\n4294967295 2\n0000000000 00000 n\n0000000001 00000 n\ntrailer << >>",
		"xref\n0 2\n0000000000 65535 f\ntrailer << >>",
		"xref\n0 1\n0000000000 65535 f\ntrailer [1 2]",
	}
	for _, src := range cases {
		if _, err := ParseXRefTable([]byte(src), XRefOptions{}); err == nil {
			t.Errorf("expected xref parse error for %q", src)
		}
	}
}

func TestParseXRefEnforcesEntryBudget(t *testing.T) {
	src := []byte("xref\n0 2\n0000000000 65535 f\n0000000001 00000 n\ntrailer << /Size 2 >>")
	if _, err := ParseXRefTable(src, XRefOptions{MaxEntries: 1}); err == nil {
		t.Fatal("expected xref entry budget error")
	}
}
