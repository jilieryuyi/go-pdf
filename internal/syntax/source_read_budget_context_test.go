package syntax

import "testing"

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
