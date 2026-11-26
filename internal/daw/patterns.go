package daw

import (
	"errors"
	"time"
)

// ErrInvalidPattern indicates a pattern index below 1 was provided.
var ErrInvalidPattern = errors.New("pattern number starts at 1")

// Pattern describes one FL Studio pattern slot.
type Pattern struct {
	Number   int    `json:"pattern_id"`
	Name     string `json:"name"`
	Active   bool   `json:"active"`
	Length   int    `json:"length_beats"`
	Color    string `json:"color"`
	Selected bool   `json:"selected"`
}

// PatternClient exposes FL Studio pattern inspection and editing.
type PatternClient interface {
	// Patterns lists non-default patterns (1-based) in the project.
	Patterns(timeout time.Duration) ([]Pattern, error)
	// Pattern returns one 1-based pattern's metadata.
	Pattern(pattern int, timeout time.Duration) (Pattern, error)
	// SelectPattern selects or deselects one 1-based pattern.
	SelectPattern(pattern int, selected bool) error
	// JumpToPattern activates and jumps to an existing 1-based pattern.
	JumpToPattern(pattern int) error
	// CreatePattern creates/selects the next empty pattern (not undoable) and returns it.
	CreatePattern(name string) (Pattern, error)
	// ClonePattern clones a 1-based pattern (not undoable) and returns the new pattern.
	ClonePattern(pattern int) (Pattern, error)
	// RenamePattern sets a pattern's name.
	RenamePattern(pattern int, name string) error
	// SetPatternColor sets a pattern's color (#RRGGBB).
	SetPatternColor(pattern int, colorHex string) error
}
