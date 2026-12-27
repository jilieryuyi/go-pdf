package pdf

import "context"

// ParseMode selects how malformed-but-common PDF constructs are handled.
type ParseMode uint8

const (
	StrictMode ParseMode = iota
	CompatibilityMode
	RepairMode
)

// OpenOptions configures document opening. A nil context is treated as Background.
type OpenOptions struct {
	Context context.Context
	Limits  Limits
	Mode    ParseMode
}

// SaveOptions describes the intended save strategy.
type SaveOptions struct {
	Incremental bool
	Limits      Limits
}
