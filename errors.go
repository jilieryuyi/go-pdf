package pdf

import (
	"errors"
	"fmt"
)

// ErrorCode classifies failures in a stable, machine-readable form.
type ErrorCode string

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
	if e.Offset >= 0 { where += fmt.Sprintf(" offset=%d", e.Offset) }
	if e.Object >= 0 { where += fmt.Sprintf(" object=%d", e.Object) }
	if e.Page >= 0 { where += fmt.Sprintf(" page=%d", e.Page) }
	if e.Err != nil { return fmt.Sprintf("pdf %s%s: %v", e.Code, where, e.Err) }
	return fmt.Sprintf("pdf %s%s", e.Code, where)
}

func (e *Error) Unwrap() error { if e == nil { return nil }; return e.Err }

// IsCode reports whether err (possibly wrapped) has the requested PDF error code.
func IsCode(err error, code ErrorCode) bool {
	var target *Error
	return errors.As(err, &target) && target.Code == code
}

func wrapError(code ErrorCode, stage, op string, err error) error {
	return &Error{Code: code, Stage: stage, Op: op, Offset: -1, Object: -1, Page: -1, Err: err}
}
