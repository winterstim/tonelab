package dawtest

import (
	"fmt"
	"strings"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

var _ daw.PatternClient = (*Fake)(nil)

func (f *Fake) ensurePatterns() []Pattern {
	if len(f.session.Patterns) == 0 {
		return []Pattern{{Name: "Pattern 1", Length: 16, Color: "#5C7CFA", Selected: true}}
	}
	return f.session.Patterns
}

func (f *Fake) patternPtr(pattern int) (*Pattern, error) {
	if pattern < 1 {
		return nil, fmt.Errorf("%w, got %d", daw.ErrInvalidPattern, pattern)
	}
	if len(f.session.Patterns) == 0 {
		f.session.Patterns = f.ensurePatterns()
	}
	if pattern > len(f.session.Patterns) {
		return nil, daw.ErrValueUnknown
	}
	return &f.session.Patterns[pattern-1], nil
}

func (f *Fake) patternModel(idx int, p Pattern) daw.Pattern {
	length := p.Length
	if length == 0 {
		length = 16
	}
	color := p.Color
	if color == "" {
		color = "#5C7CFA"
	}
	return daw.Pattern{
		Number:   idx,
		Name:     p.Name,
		Active:   f.currentPattern() == idx,
		Length:   length,
		Color:    strings.ToUpper(color),
		Selected: p.Selected,
	}
}

// Patterns lists all simulated patterns.
func (f *Fake) Patterns(timeout time.Duration) ([]daw.Pattern, error) {
	if err := f.delay(timeout); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	pats := f.ensurePatterns()
	out := make([]daw.Pattern, len(pats))
	for i, p := range pats {
		out[i] = f.patternModel(i+1, p)
	}
	return out, nil
}

// Pattern returns metadata for one 1-based pattern.
func (f *Fake) Pattern(pattern int, timeout time.Duration) (daw.Pattern, error) {
	if pattern < 1 {
		return daw.Pattern{}, fmt.Errorf("%w, got %d", daw.ErrInvalidPattern, pattern)
	}
	if err := f.delay(timeout); err != nil {
		return daw.Pattern{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p, err := f.patternPtr(pattern)
	if err != nil {
		return daw.Pattern{}, err
	}
	return f.patternModel(pattern, *p), nil
}

// SelectPattern selects or deselects one existing pattern.
func (f *Fake) SelectPattern(pattern int, selected bool) error {
	if pattern < 1 {
		return fmt.Errorf("%w, got %d", daw.ErrInvalidPattern, pattern)
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	p, err := f.patternPtr(pattern)
	if err != nil {
		return err
	}
	f.snapshot()
	p.Selected = selected
	return nil
}

// JumpToPattern switches the active pattern.
func (f *Fake) JumpToPattern(pattern int) error {
	if pattern < 1 {
		return fmt.Errorf("%w, got %d", daw.ErrInvalidPattern, pattern)
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	p, err := f.patternPtr(pattern)
	if err != nil {
		return err
	}
	f.snapshot()
	f.activePattern = pattern
	p.Selected = true
	return nil
}

// CreatePattern creates and selects the next empty pattern (not undoable).
func (f *Fake) CreatePattern(name string) (daw.Pattern, error) {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.session.Patterns) == 0 {
		f.session.Patterns = f.ensurePatterns()
	}
	idx := len(f.session.Patterns) + 1
	if name == "" {
		name = fmt.Sprintf("Pattern %d", idx)
	}
	p := Pattern{Name: name, Length: 16, Color: "#5C7CFA", Selected: true}
	f.session.Patterns = append(f.session.Patterns, p)
	f.activePattern = idx
	f.patternCount = len(f.session.Patterns)
	return f.patternModel(idx, p), nil
}

// ClonePattern clones an existing pattern (not undoable).
func (f *Fake) ClonePattern(pattern int) (daw.Pattern, error) {
	if pattern < 0 {
		return daw.Pattern{}, fmt.Errorf("%w, got %d", daw.ErrInvalidPattern, pattern)
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.session.Patterns) == 0 {
		f.session.Patterns = f.ensurePatterns()
	}
	target := pattern
	if target == 0 {
		target = f.currentPattern()
	}
	src, err := f.patternPtr(target)
	if err != nil {
		return daw.Pattern{}, err
	}
	clone := *src
	if clone.Name != "" {
		clone.Name += " (clone)"
	}
	clone.Selected = true
	f.session.Patterns = append(f.session.Patterns, clone)
	idx := len(f.session.Patterns)
	f.activePattern = idx
	f.patternCount = idx
	return f.patternModel(idx, clone), nil
}

// RenamePattern sets a 1-based pattern's name.
func (f *Fake) RenamePattern(pattern int, name string) error {
	if pattern < 1 {
		return fmt.Errorf("%w, got %d", daw.ErrInvalidPattern, pattern)
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	p, err := f.patternPtr(pattern)
	if err != nil {
		return err
	}
	f.snapshot()
	p.Name = name
	return nil
}

// SetPatternColor sets a 1-based pattern's #RRGGBB color.
func (f *Fake) SetPatternColor(pattern int, colorHex string) error {
	if pattern < 1 {
		return fmt.Errorf("%w, got %d", daw.ErrInvalidPattern, pattern)
	}
	bgr, err := daw.ParseHexColor(colorHex)
	if err != nil {
		return err
	}
	normalized := daw.FormatHexColor(bgr)
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	p, err := f.patternPtr(pattern)
	if err != nil {
		return err
	}
	f.snapshot()
	p.Color = normalized
	return nil
}
