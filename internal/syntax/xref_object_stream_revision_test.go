package syntax

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func xrefSharedObjectStreamMembersFixture() ([]byte, uint64) {
	data := []byte("%PDF-1.7\n")
	objectStreamOffset := len(data)
	members := []byte("5 0 6 4 42 84")
	objectStreamHeader := fmt.Sprintf(
		"10 0 obj\n<< /Type /ObjStm /N 2 /First 8 /Length %d >>\nstream\n",
		len(members),
	)
	data = append(data, []byte(objectStreamHeader)...)
	data = append(data, members...)
	data = append(data, []byte("\nendstream\nendobj\n")...)

	xrefOffset := len(data)
	records := []byte{
		0, 0, 0, 0, 0, 0xff, 0xff, // object 0: free-list head
		2, 0, 0, 0, 10, 0, 0, // object 5: object stream 10, member index 0
		2, 0, 0, 0, 10, 0, 1, // object 6: object stream 10, member index 1
		1, byte(objectStreamOffset >> 24), byte(objectStreamOffset >> 16), byte(objectStreamOffset >> 8), byte(objectStreamOffset), 0, 0,
	}
	xrefHeader := fmt.Sprintf(
		"11 0 obj\n<< /Type /XRef /Size 12 /W [1 4 2] /Index [0 1 5 2 10 2] /Length %d >>\nstream\n",
		5*7,
	)
	xrefObjectOffset := xrefOffset + len(xrefHeader)
	records = append(records,
		1, byte(xrefObjectOffset>>24), byte(xrefObjectOffset>>16), byte(xrefObjectOffset>>8), byte(xrefObjectOffset), 0, 0,
	)
	data = append(data, []byte(xrefHeader)...)
	data = append(data, records...)
	data = append(data, []byte("\nendstream\nendobj\n")...)
	data = append(data, []byte(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", xrefObjectOffset))...)
	return data, uint64(xrefObjectOffset)
}

func TestObjectResolverResolvesMultipleMembersAndReleasesSharedDecodedPayload(t *testing.T) {
	data, startXRef := xrefSharedObjectStreamMembersFixture()
	xref, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), startXRef, XRefFileOptions{})
	if err != nil {
		t.Fatalf("ParseXRefChain() error = %v", err)
	}
	resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), xref, ResolverOptions{
		MaxDecodedObjectStreamBytes:           1024,
		MaxConcurrentDecodedObjectStreamBytes: 1024,
	})
	if err != nil {
		t.Fatalf("NewObjectResolver() error = %v", err)
	}
	for _, tc := range []struct {
		objectNumber uint32
		want         Number
	}{
		{objectNumber: 5, want: Number(42)},
		{objectNumber: 6, want: Number(84)},
	} {
		resolved, err := resolver.Resolve(Reference{ObjectNumber: tc.objectNumber, Generation: 0})
		if err != nil {
			t.Fatalf("Resolve(object %d) error = %v", tc.objectNumber, err)
		}
		if resolved.Value != tc.want {
			t.Fatalf("object %d value = %#v, want %#v", tc.objectNumber, resolved.Value, tc.want)
		}
		resolver.mu.Lock()
		remainingDecoded := len(resolver.decodedObjectStreams)
		resolver.mu.Unlock()
		if remainingDecoded != 0 {
			t.Fatalf("decoded object-stream calls after resolving object %d = %d, want 0", tc.objectNumber, remainingDecoded)
		}
		resolver.decodedObjectStreamBudget.mu.Lock()
		used := resolver.decodedObjectStreamBudget.used
		resolver.decodedObjectStreamBudget.mu.Unlock()
		if used != 0 {
			t.Fatalf("decoded object-stream budget after resolving object %d = %d, want 0", tc.objectNumber, used)
		}
	}
	if got := resolver.CachedObjects(); got != 3 {
		t.Fatalf("cached objects after resolving two members and their container = %d, want 3", got)
	}
}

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
		1, byte(xrefStreamOffset>>24), byte(xrefStreamOffset>>16), byte(xrefStreamOffset>>8), byte(xrefStreamOffset), 0, 0, // object 11: XRef stream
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

func xrefObjectStreamLatestOverrideFixture(kind XRefEntryKind) ([]byte, uint64) {
	data, previousOffset := xrefObjectStreamRevisionFixture("5 0 ", "99")
	var newestXRef string
	if kind == XRefInUse {
		objectOffset := len(data)
		data = append(data, []byte("5 0 obj\n77\nendobj\n")...)
		newestXRef = fmt.Sprintf(
			"xref\n0 1\n0000000000 65535 f\n5 1\n%010d 00000 n\ntrailer << /Size 12 /Prev %d >>\n",
			objectOffset, previousOffset,
		)
	} else {
		newestXRef = fmt.Sprintf(
			"xref\n0 1\n0000000005 65535 f\n5 1\n0000000000 00001 f\ntrailer << /Size 12 /Prev %d >>\n",
			previousOffset,
		)
	}
	newestOffset := len(data)
	newestXRef += fmt.Sprintf("startxref\n%d\n%%%%EOF\n", newestOffset)
	data = append(data, []byte(newestXRef)...)
	return data, uint64(newestOffset)
}

func TestParseXRefChainCompressedMemberTransitionsToDirectOrFree(t *testing.T) {
	tests := []struct {
		name           string
		kind           XRefEntryKind
		wantValue      Number
		wantResolveErr string
	}{
		{name: "compressed to direct in-use", kind: XRefInUse, wantValue: Number(77)},
		{name: "compressed to free", kind: XRefFree, wantResolveErr: "is free"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, newestOffset := xrefObjectStreamLatestOverrideFixture(tc.kind)
			merged, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), newestOffset, XRefFileOptions{})
			if err != nil {
				t.Fatalf("ParseXRefChain() error = %v", err)
			}
			entry, ok := merged.Entries[5]
			if !ok || entry.Kind != tc.kind {
				t.Fatalf("merged object 5 entry = %#v, present=%v; want kind %v", entry, ok, tc.kind)
			}
			resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), merged, ResolverOptions{})
			if err != nil {
				t.Fatalf("NewObjectResolver() error = %v", err)
			}
			resolved, err := resolver.Resolve(Reference{ObjectNumber: 5, Generation: 0})
			if tc.wantResolveErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantResolveErr) {
					t.Fatalf("Resolve(object 5) error = %v, want substring %q", err, tc.wantResolveErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Resolve(object 5) error = %v", err)
			}
			if resolved.Value != tc.wantValue {
				t.Fatalf("resolved object 5 = %#v, want %#v", resolved.Value, tc.wantValue)
			}
		})
	}
}

func xrefObjectStreamContainerTransitionFixture(free bool) ([]byte, uint64) {
	data, previousOffset := xrefObjectStreamRevisionFixture("5 0 ", "99")
	var newestXRef string
	if free {
		newestXRef = fmt.Sprintf(
			"xref\n0 1\n%010d 65535 f\n10 1\n0000000000 00001 f\ntrailer << /Size 12 /Prev %d >>\n",
			10, previousOffset,
		)
	} else {
		containerOffset := len(data)
		data = append(data, []byte("10 0 obj\n<< /Type /Example >>\nendobj\n")...)
		newestXRef = fmt.Sprintf(
			"xref\n0 1\n0000000000 65535 f\n10 1\n%010d 00000 n\ntrailer << /Size 12 /Prev %d >>\n",
			containerOffset, previousOffset,
		)
	}
	newestOffset := len(data)
	newestXRef += fmt.Sprintf("startxref\n%d\n%%%%EOF\n", newestOffset)
	data = append(data, []byte(newestXRef)...)
	return data, uint64(newestOffset)
}

func TestParseXRefChainRejectsInheritedCompressedMemberWhenContainerIsUnavailable(t *testing.T) {
	tests := []struct {
		name string
		free bool
		want string
	}{
		{name: "container freed", free: true, want: "object stream 10 is not a normal in-use object"},
		{name: "container number reused by ordinary object", want: "object stream 10 is not a stream"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, newestOffset := xrefObjectStreamContainerTransitionFixture(tc.free)
			merged, err := ParseXRefChain(bytes.NewReader(data), int64(len(data)), newestOffset, XRefFileOptions{})
			if err != nil {
				t.Fatalf("ParseXRefChain() error = %v", err)
			}
			memberEntry, ok := merged.Entries[5]
			if !ok || memberEntry.Kind != XRefCompressed || memberEntry.ObjectStream != 10 {
				t.Fatalf("inherited compressed member entry = %#v, present=%v", memberEntry, ok)
			}
			containerEntry, ok := merged.Entries[10]
			if !ok {
				t.Fatal("latest container entry is missing")
			}
			if tc.free && containerEntry.Kind != XRefFree {
				t.Fatalf("container entry = %#v, want free", containerEntry)
			}
			if !tc.free && containerEntry.Kind != XRefInUse {
				t.Fatalf("reused container entry = %#v, want in-use", containerEntry)
			}
			resolver, err := NewObjectResolver(bytes.NewReader(data), int64(len(data)), merged, ResolverOptions{})
			if err != nil {
				t.Fatalf("NewObjectResolver() error = %v", err)
			}
			if _, err := resolver.Resolve(Reference{ObjectNumber: 5, Generation: 0}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Resolve(inherited compressed member) error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestParseXRefChainResolvesInheritedCompressedMemberFromLatestObjectStream(t *testing.T) {
	tests := []struct {
		name           string
		memberHeader   string
		memberValue    string
		wantValue      Number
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
			wantResolveErr: "contains object 6, want 5",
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
