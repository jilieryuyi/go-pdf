package pdf

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func formNumber(value float64) ContentValue {
	return ContentValue{Kind: ContentNumber, Number: value}
}

func formName(value string) ContentValue {
	return ContentValue{Kind: ContentName, Bytes: []byte(value)}
}

func TestFormXObjectTraceInvocationsComposesMatricesAndRestoresState(t *testing.T) {
	form := &FormXObject{
		Matrix: geometry.Matrix{A: 2, D: 3, E: 5, F: 7},
		Operations: []ContentOperation{
			{Name: "Do", Offset: 1, Operands: []ContentValue{formName("First")}},
			{Name: "q", Offset: 10},
			{Name: "cm", Offset: 12, Operands: []ContentValue{
				formNumber(1), formNumber(0), formNumber(0), formNumber(1), formNumber(11), formNumber(13),
			}},
			{Name: "Do", Offset: 40, Operands: []ContentValue{formName("Nested")}},
			{Name: "Q", Offset: 50},
			{Name: "Do", Offset: 60, Operands: []ContentValue{formName("Last")}},
		},
	}
	caller := geometry.Matrix{A: 1, D: 1, E: 100, F: 200}
	got, err := form.TraceInvocations(caller, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("invocation count = %d, want 3", len(got))
	}
	if got[0].ResourceName != "First" || got[0].Offset != 1 || got[0].CTM != (geometry.Matrix{A: 2, D: 3, E: 105, F: 207}) {
		t.Fatalf("first invocation = %+v", got[0])
	}
	if got[1].ResourceName != "Nested" || got[1].Offset != 40 || got[1].CTM != (geometry.Matrix{A: 2, D: 3, E: 127, F: 246}) {
		t.Fatalf("nested invocation = %+v", got[1])
	}
	if got[2].ResourceName != "Last" || got[2].Offset != 60 || got[2].CTM != got[0].CTM {
		t.Fatalf("restored invocation = %+v, want CTM %+v", got[2], got[0].CTM)
	}
}

func TestFormXObjectTraceInvocationsRejectsMalformedStateAndLimits(t *testing.T) {
	tests := []struct {
		name string
		form *FormXObject
		limit int
		wantCode ErrorCode
	}{
		{name: "negative limit", form: &FormXObject{Matrix: geometry.Identity()}, limit: -1, wantCode: ErrInvalidInput},
		{name: "stack overflow", form: &FormXObject{Matrix: geometry.Identity(), Operations: []ContentOperation{{Name: "q"}, {Name: "q"}}}, limit: 1, wantCode: ErrResourceLimit},
		{name: "stack underflow", form: &FormXObject{Matrix: geometry.Identity(), Operations: []ContentOperation{{Name: "Q"}}}, limit: 1, wantCode: ErrMalformedPDF},
		{name: "unbalanced save", form: &FormXObject{Matrix: geometry.Identity(), Operations: []ContentOperation{{Name: "q"}}}, limit: 1, wantCode: ErrMalformedPDF},
		{name: "bad Do operand", form: &FormXObject{Matrix: geometry.Identity(), Operations: []ContentOperation{{Name: "Do", Operands: []ContentValue{formNumber(1)}}}}, limit: 1, wantCode: ErrMalformedPDF},
		{name: "bad cm operand", form: &FormXObject{Matrix: geometry.Identity(), Operations: []ContentOperation{{Name: "cm", Operands: []ContentValue{formNumber(1)}}}}, limit: 1, wantCode: ErrMalformedPDF},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.form.TraceInvocations(geometry.Identity(), tt.limit)
			if !IsCode(err, tt.wantCode) {
				t.Fatalf("TraceInvocations error = %v, want %s", err, tt.wantCode)
			}
		})
	}
}

func TestFormXObjectTraceInvocationsRejectsNonFiniteMatrices(t *testing.T) {
	form := &FormXObject{Matrix: geometry.Identity()}
	if _, err := form.TraceInvocations(geometry.Matrix{A: 1e308, D: 1e308}, 1); err == nil {
		t.Fatal("expected overflowing matrix composition to fail")
	}
}
