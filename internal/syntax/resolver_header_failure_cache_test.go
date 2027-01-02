package syntax

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestObjectStreamHeaderPermanentFailuresAreCachedWithoutRetainingBudget(t *testing.T) {
	headerReservation := objectStreamHeaderReservationSize(1)
	tests := []struct {
		name        string
		headerLimit int64
		data        string
		wantLimit   bool
	}{
		{
			name:        "oversized header admission",
			headerLimit: headerReservation - 1,
			data:        "1 0 null",
			wantLimit:   true,
		},
		{
			name:        "malformed header parse",
			headerLimit: headerReservation,
			data:        "1 x null",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolver, err := NewObjectResolver(bytes.NewReader([]byte("x")), 1, XRefTable{}, ResolverOptions{
				MaxDecodedObjectStreamBytes:           4096,
				MaxConcurrentDecodedObjectStreamBytes: 4096,
				MaxConcurrentObjectStreamHeaderBytes:  tt.headerLimit,
			})
			if err != nil {
				t.Fatal(err)
			}

			stream := Stream{
				Dictionary: Dictionary{
					"Type":  Name("ObjStm"),
					"N":     Number(1),
					"First": Number(4),
				},
				Data: []byte(tt.data),
			}
			decoded, call, release, err := resolver.acquireDecodedObjectStream(
				context.Background(), Reference{ObjectNumber: 301}, stream,
			)
			if err != nil {
				t.Fatalf("acquire decoded object stream: %v", err)
			}
			defer release()

			_, firstErr := resolver.acquireObjectStreamHeader(
				context.Background(), call, stream, decoded, resolver.objectStreamOptions(),
			)
			if firstErr == nil {
				t.Fatal("first header acquisition unexpectedly succeeded")
			}
			if got := errors.Is(firstErr, ErrResourceLimit); got != tt.wantLimit {
				t.Fatalf("first error resource-limit classification = %v, want %v: %v", got, tt.wantLimit, firstErr)
			}

			call.headerMu.Lock()
			cachedErr := call.headerErr
			header := call.header
			building := call.headerBuilding
			call.headerMu.Unlock()
			if cachedErr == nil || cachedErr != firstErr || header != nil || building != nil {
				t.Fatalf("cached state after permanent failure = error %v, header %p, building %p; want original error only", cachedErr, header, building)
			}

			_, secondErr := resolver.acquireObjectStreamHeader(
				context.Background(), call, stream, decoded, resolver.objectStreamOptions(),
			)
			if secondErr != firstErr {
				t.Fatalf("second error = %v (%p), want cached first error %v (%p)", secondErr, secondErr, firstErr, firstErr)
			}

			resolver.objectStreamHeaderBudget.mu.Lock()
			used := resolver.objectStreamHeaderBudget.used
			waiters := len(resolver.objectStreamHeaderBudget.waiters)
			resolver.objectStreamHeaderBudget.mu.Unlock()
			if used != 0 || waiters != 0 {
				t.Fatalf("header budget after repeated permanent failure = used %d, waiters %d; want 0, 0", used, waiters)
			}
		})
	}
}
