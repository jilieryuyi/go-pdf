package syntax

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func xrefObjectStreamRevisionFixture(memberHeader, memberValue string) ([]byte, uint64) {
	data := []byte("%PDF-1.7\n")
	oldObjectStreamOffset := len(data)
	oldMembers := []byte("5 0 42")
	oldObjectStream := fmt.Sprintf(
		"10 0 obj\n<< /Type /ObjStm /N 1 /First 4 /Length %d >>\nstream\n",
		len(oldMembers),
	)
	data = append(data, []byte(oldObjectStream)...)
	data = append(data, oldMembers...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	oldXRefOffset := len(data)
	records := []byte{
		0, 0, 0, 0, 0, 0xff, 0xff, // object 0: free-list head
		2, 0, 0, 0, 10, 0, 0, // object 5: compressed in object stream 10, index 0
		1, byte(oldObjectStreamOffset >> 24), byte(oldObjectStreamOffset >> 16), byte(oldObjectStreamOffset >> 8), byte(oldObjectStreamOffset), 0, 0, // object 10: old object stream
	}
	xrefStreamOffset := oldXRefOffset + len(fmt.Sprintf(
		"11 0 obj\n<< /Type /XRef /Size 12 /W [1 4 2] /Index [0 1 5 1 10 2] /Length %d >>\nstream\n",
		len(records)+7,
	))
	records = append(records,
		1, byte(xrefStreamOffset >> 24), byte(xrefStreamOffset >> 16), byte(xrefStreamOffset >> 8), byte(xrefStreamOffset), 0, 0, // object 11: XRef stream
	)
	xrefStream := fmt.Sprintf(
		"11 0 obj\n<< /Type /XRef /Size 12 /W [1 4 2] /Index [0 1 5 1 10 2] /Length %d >>\nstream\n",
		len(records),
	)
	data = append(data, []byte(xrefStream)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	newObjectStreamOffset := len(data)
	newMembers := []byte(memberHeader + memberValue)
	newObjectStream := fmt.Sprintf(
		"10 0 obj\n<< /Type /ObjStm /N 1 /First %d /Length %d >>\nstream\n",
		len(memberHeader), len(newMembers),
	)
	data = append(data, []byte(newObjectStream)...)
	data = append(data, newMembers...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	newXRefOffset := len(data)
	newXRef := fmt.Sprintf(
		"xref\n0 1\n0000000000 65535 f\n10 1\n%010d 00000 n\ntrailer << /Size 12 /Prev %d >>\nstartxref\n%d\n%%%%EOF\n",
		newObjectStreamOffset, oldXRefOffset, newXRefOffset,
	)
	data = append(data, []byte(newXRef)...)
	return data, uint64(newXRefOffset)
}

func TestParseXRefChainResolvesInheritedCompressedMemberFromLatestObjectStream(t *testing.T) {
	tests := []struct {
		name          string
		memberHeader  string
		memberValue   string
		wantValue     Number
		wantResolveErr string
	}{
		{
			name:         "same member identity with updated value",
			memberHeader: "5 0 ",
			memberValue:  "99",
			wantValue:    Number(99),
		},
		{
			name:           "member identity changed at inherited index",
			memberHeader:   "6 0 ",
			memberValue:    "99",
			wantResolveErr: "does not match expected object 5",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, newestOffset := xrefObjectStreamRevisionFixture(tc.memberHeader, tc.memberValue)
			merged, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), newestOffset, XRefFileOptions{})
			if err != nil {
				t.Fatalf("ParseXRefChain() error = %v", err)
			}
			memberEntry, ok := merged.Entries[5]
			if !ok || memberEntry.Kind != XRefCompressed || memberEntry.ObjectStream != 10 || memberEntry.ObjectStreamIndex != 0 {
				t.Fatalf("inherited compressed entry = %#v, present=%v", memberEntry, ok)
			}
			containerEntry, ok := merged.Entries[10]
			if !ok || containerEntry.Kind != XRefInUse || containerEntry.Generation != 0 {
				t.Fatalf("latest object-stream entry = %#v, present=%v", containerEntry, ok)
			}

			resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), merged, ResolverOptions{})
			if err != nil {
				t.Fatalf("NewObjectResolver() error = %v", err)
			}
			resolved, err := resolver.Resolve(Reference{ObjectNumber: 5, Generation: 0})
			if tc.wantResolveErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantResolveErr) {
					t.Fatalf("Resolve(inherited member) error = %v, want %q", err, tc.wantResolveErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Resolve(inherited member) error = %v", err)
			}
			if resolved.Value != tc.wantValue {
				t.Fatalf("inherited member value = %#v, want %#v", resolved.Value, tc.wantValue)
			}
		})
	}
}
