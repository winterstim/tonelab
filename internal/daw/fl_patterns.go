package daw

import (
	"fmt"
	"time"
)

var _ PatternClient = (*FLStudio)(nil)

func validatePattern(pattern int) error {
	if pattern < 1 {
		return fmt.Errorf("%w, got %d", ErrInvalidPattern, pattern)
	}
	return nil
}

// Patterns lists FL Studio patterns with active, length, color, and selection state.
func (f *FLStudio) Patterns(timeout time.Duration) ([]Pattern, error) {
	reply, err := f.ask(timeout, map[string]any{"op": "patlist"})
	if err != nil {
		return nil, err
	}
	rawList, _ := reply["patterns"].([]any)
	out := make([]Pattern, 0, len(rawList))
	for _, item := range rawList {
		entry, _ := item.(map[string]any)
		out = append(out, decodeFLPattern(entry))
	}
	return out, nil
}

// Pattern reads metadata for one 1-based pattern.
func (f *FLStudio) Pattern(pattern int, timeout time.Duration) (Pattern, error) {
	if err := validatePattern(pattern); err != nil {
		return Pattern{}, err
	}
	reply, err := f.ask(timeout, map[string]any{"op": "patget", "pattern": pattern})
	if err != nil {
		return Pattern{}, err
	}
	return decodeFLPattern(reply), nil
}

// SelectPattern selects or deselects one existing 1-based pattern.
func (f *FLStudio) SelectPattern(pattern int, selected bool) error {
	if err := validatePattern(pattern); err != nil {
		return err
	}
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "patselect", "pattern": pattern, "selected": selected})
	return err
}

// JumpToPattern switches the active pattern to an existing 1-based pattern.
func (f *FLStudio) JumpToPattern(pattern int) error {
	if err := validatePattern(pattern); err != nil {
		return err
	}
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "patjump", "pattern": pattern})
	return err
}

// CreatePattern selects/creates the next empty pattern in FL Studio.
func (f *FLStudio) CreatePattern(name string) (Pattern, error) {
	reply, err := f.ask(flReplyTimeout, map[string]any{"op": "patcreate", "name": name})
	if err != nil {
		return Pattern{}, err
	}
	return decodeFLPattern(reply), nil
}

// ClonePattern clones an existing 1-based pattern (or current active when 0).
func (f *FLStudio) ClonePattern(pattern int) (Pattern, error) {
	if pattern < 0 {
		return Pattern{}, fmt.Errorf("%w, got %d", ErrInvalidPattern, pattern)
	}
	req := map[string]any{"op": "patclone"}
	if pattern > 0 {
		req["pattern"] = pattern
	}
	reply, err := f.ask(flReplyTimeout, req)
	if err != nil {
		return Pattern{}, err
	}
	return decodeFLPattern(reply), nil
}

// RenamePattern sets a 1-based pattern's name.
func (f *FLStudio) RenamePattern(pattern int, name string) error {
	if err := validatePattern(pattern); err != nil {
		return err
	}
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "patname", "pattern": pattern, "name": name})
	return err
}

// SetPatternColor sets a 1-based pattern's #RRGGBB color.
func (f *FLStudio) SetPatternColor(pattern int, colorHex string) error {
	if err := validatePattern(pattern); err != nil {
		return err
	}
	bgr, err := ParseHexColor(colorHex)
	if err != nil {
		return err
	}
	_, err = f.ask(flReplyTimeout, map[string]any{"op": "patcolor", "pattern": pattern, "color": bgr})
	return err
}

func decodeFLPattern(entry map[string]any) Pattern {
	num, _ := numeric(entry["n"])
	name, _ := entry["name"].(string)
	active, _ := entry["active"].(bool)
	length, _ := numeric(entry["length"])
	colorInt, _ := numeric(entry["color"])
	selected, _ := entry["selected"].(bool)
	return Pattern{
		Number:   int(num),
		Name:     name,
		Active:   active,
		Length:   int(length),
		Color:    FormatHexColor(int(colorInt)),
		Selected: selected,
	}
}
