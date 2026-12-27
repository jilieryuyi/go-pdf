package pdf

// Severity classifies a diagnostic that does not necessarily stop processing.
type Severity uint8

const (
	SeverityInfo Severity = iota + 1
	SeverityWarning
	SeverityError
)

// Diagnostic is a stable, machine-readable observation about a document.
type Diagnostic struct {
	Severity Severity
	Code string
	Message string
	Stage string
	Offset int64
	Object int64
	Page int
}

// DiagnosticSink receives diagnostics emitted by parsing, repair, validation,
// and rendering operations. Implementations should be concurrency-safe if the
// caller shares them between operations.
type DiagnosticSink interface {
	Report(Diagnostic)
}

// DiagnosticFunc adapts a function to DiagnosticSink.
type DiagnosticFunc func(Diagnostic)

func (f DiagnosticFunc) Report(d Diagnostic) { f(d) }
