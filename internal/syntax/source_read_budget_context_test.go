package syntax

import (
	"bytes"
	"strings"
	"testing"
)

func TestSourceReadBudgetRejectsNilContext(t *testing.T) {
	tests := []struct {
		name string
		call func(*sourceReadBudget) error
	}{
		{
			name: "tryAcquire",
			call: func(budget *sourceReadBudget) error {
				return budget.tryAcquire(nil, 1)
			},
		},
		{
			name: "acquire",
			call: func(budget *sourceReadBudget) error {
				return budget.acquire(nil, 1)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			budget := newSourceReadBudget(4)
			if err := tt.call(budget); err == nil {
				t.Fatal("nil context returned no error")
			}
			budget.mu.Lock()
			used := budget.used
			queued := len(budget.waiters)
			queueNil := budget.waiters == nil
			budget.mu.Unlock()
			if used != 0 || queued != 0 || !queueNil {
				t.Fatalf("budget state after nil-context rejection = (%d bytes, %d waiters, queue nil %t), want (0, 0, true)", used, queued, queueNil)
			}
		})
	}
}

func TestObjectResolverReadAtWindowRejectsNilContext(t *testing.T) {
	for _, waitForBudget := range []bool{false, true} {
		name := "nonblocking"
		if waitForBudget {
			name = "queued"
		}
		t.Run(name, func(t *testing.T) {
			resolver, err := NewObjectResolver(bytes.NewReader([]byte("data")), 4, XRefTable{}, ResolverOptions{})
			if err != nil {
				t.Fatalf("NewObjectResolver() error = %v", err)
			}
			data, n, readErr, release := resolver.readAtWindowContext(nil, 4, 0, waitForBudget)
			if readErr == nil || !strings.Contains(readErr.Error(), "nil context") {
				t.Fatalf("nil-context read error = %v, want nil-context error", readErr)
			}
			if data != nil || n != 0 {
				t.Fatalf("nil-context read result = (%v, %d), want (nil, 0)", data, n)
			}
			if release == nil {
				t.Fatal("nil-context read returned a nil release callback")
			}
			release()

			resolver.readBudget.mu.Lock()
			used := resolver.readBudget.used
			queued := len(resolver.readBudget.waiters)
			queueNil := resolver.readBudget.waiters == nil
			resolver.readBudget.mu.Unlock()
			if used != 0 || queued != 0 || !queueNil || len(resolver.readSlots) != 0 {
				t.Fatalf("resources after nil-context rejection = (%d bytes, %d waiters, queue nil %t, %d slots), want (0, 0, true, 0)", used, queued, queueNil, len(resolver.readSlots))
			}
		})
	}
}
