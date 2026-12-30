package pdf

import (
	"fmt"
)

// ErrorCode classifies failures in a stable, machine-readable form.
// It also implements error so it can be used as an errors.Is target.
type ErrorCode string

// Error returns the stable machine-readable code.
func (c ErrorCode) Error() string { return string(c) }

const (
	ErrInvalidInput    ErrorCode = "invalid_input"
	ErrUnsupported     ErrorCode = "unsupported"
	ErrResourceLimit   ErrorCode = "resource_limit"
	ErrClosed          ErrorCode = "closed"
	ErrIO              ErrorCode = "io"
	ErrMalformedPDF    ErrorCode = "malformed_pdf"
	ErrPermission      ErrorCode = "permission"
	ErrInternal        ErrorCode = "internal"
)

// Error adds stage and location context without discarding the underlying cause.
type Error struct {
	Code   ErrorCode
	Stage  string
	Offset int64
	Object int64
	Page   int
	Op     string
	Err    error
}

func (e *Error) Error() string {
	if e == nil { return "<nil>" }
	where := ""
	if e.Stage != "" { where += " stage=" + e.Stage }
	if e.Op != "" { where += " operation=" + e.Op }
	if e.Offset >= 0 { where += fmt.Sprintf(" offset=%d", e.Offset) }
	if e.Object >= 0 { where += fmt.Sprintf(" object=%d", e.Object) }
	if e.Page >= 0 { where += fmt.Sprintf(" page=%d", e.Page) }
	if e.Err != nil { return fmt.Sprintf("pdf %s%s: %v", e.Code, where, e.Err) }
	return fmt.Sprintf("pdf %s%s", e.Code, where)
}

func (e *Error) Unwrap() error { if e == nil { return nil }; return e.Err }

// Is allows errors.Is(err, ErrResourceLimit) to match a classified PDF error.
func (e *Error) Is(target error) bool {
	if e == nil || target == nil {
		return false
	}
	code, ok := target.(ErrorCode)
	return ok && e.Code == code
}

// IsCode reports whether err (possibly wrapped) has the requested PDF error code.
func IsCode(err error, code ErrorCode) bool {
	// A high-level operation may add its own classification while preserving
	// a more specific cause (for example malformed_pdf wrapping resource_limit).
	// Inspect the complete unwrap tree rather than only the first *Error.
	pending := []error{err}
	for len(pending) > 0 {
		current := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if current == nil {
			continue
		}
		if target, ok := current.(*Error); ok && target.Code == code {
			return true
		}
		switch wrapped := current.(type) {
		case interface{ Unwrap() []error }:
			pending = append(pending, wrapped.Unwrap()...)
		case interface{ Unwrap() error }:
			pending = append(pending, wrapped.Unwrap())
		}
	}
	return false
}

func wrapError(code ErrorCode, stage, op string, err error) error {
	return &Error{Code: code, Stage: stage, Op: op, Offset: -1, Object: -1, Page: -1, Err: err}
}
