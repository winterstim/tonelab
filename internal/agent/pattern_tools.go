package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/winterstim/tonelab/internal/daw"
)

type patternReadArgs struct {
	Action  string `json:"action"`
	Pattern int    `json:"pattern_id"`
}

type patternWriteArgs struct {
	Action  string  `json:"action"`
	Pattern int     `json:"pattern_id"`
	Name    *string `json:"name"`
	Color   *string `json:"color"`
	Enabled *bool   `json:"enabled"`
}

func patternDefinitions() []Tool {
	patProp := map[string]any{"type": "integer", "minimum": 1}
	return []Tool{
		{
			Name:        "pattern_read",
			Description: "Read FL Studio patterns (1-based pattern_id). Action list returns patterns; details returns one pattern.",
			Effect:      Reads,
			ReturnType:  `Array<Pattern> | Pattern`,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":     map[string]any{"type": "string", "enum": []string{"list", "details"}},
					"pattern_id": patProp,
					"cursor":     map[string]any{"type": "integer", "minimum": 0},
					"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
				},
				"required": []string{"action"},
			},
		},
		{
			Name:        "pattern",
			Description: "Control FL Studio patterns (select, jump, create, clone, rename, #RRGGBB color). create and clone are not undoable.",
			Effect:      Changes,
			ReturnType:  `{ pattern_id?: number; action: string; confirmed?: boolean; undoable?: boolean; read_back?: unknown; note?: string }`,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":     map[string]any{"type": "string", "enum": []string{"select", "jump", "create", "clone", "rename", "color"}},
					"pattern_id": patProp,
					"name":       map[string]any{"type": "string"},
					"color":      map[string]any{"type": "string", "description": "Hex color as #RRGGBB"},
					"enabled":    map[string]any{"type": "boolean"},
				},
				"required": []string{"action"},
			},
		},
	}
}

func (t *Tools) callPatternRead(args json.RawMessage) Result {
	source, ok := t.daw.(daw.PatternClient)
	if !ok {
		return failure("not_supported", "Pattern access is unavailable.")
	}
	var v patternReadArgs
	if json.Unmarshal(args, &v) != nil {
		return invalidArguments("Invalid pattern read arguments.")
	}
	switch v.Action {
	case "list":
		list, err := source.Patterns(listTimeout)
		if err != nil {
			return failure("daw_command_failed", err.Error())
		}
		res := paginate(args, list)
		res.UntrustedData = untrustedProjectDataNote
		return res
	case "details":
		if v.Pattern < 1 {
			return invalidArguments("pattern_id >= 1 is required.")
		}
		pat, err := source.Pattern(v.Pattern, readTimeout)
		if err != nil {
			return failure("daw_command_failed", err.Error())
		}
		return Result{Value: pat, UntrustedData: untrustedProjectDataNote}
	default:
		return invalidArguments("Unknown pattern_read action.")
	}
}

func (t *Tools) callPatternWrite(ctx context.Context, args json.RawMessage) Result {
	source, ok := t.daw.(daw.PatternClient)
	if !ok {
		return failure("not_supported", "Pattern access is unavailable.")
	}
	var v patternWriteArgs
	if json.Unmarshal(args, &v) != nil {
		return invalidArguments("Invalid pattern arguments.")
	}
	switch v.Action {
	case "create", "clone":
		return t.callPatternNonUndoable(source, v)
	case "select", "jump", "rename", "color":
		return t.callPatternUndoable(ctx, source, v)
	default:
		return invalidArguments("Unknown pattern action.")
	}
}

func (t *Tools) callPatternNonUndoable(source daw.PatternClient, v patternWriteArgs) Result {
	if v.Action == "clone" && v.Pattern < 0 {
		return invalidArguments("pattern_id must be >= 1.")
	}
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("%s pattern (not undoable)", v.Action)}}
	}
	var created daw.Pattern
	var err error
	if v.Action == "create" {
		name := ""
		if v.Name != nil {
			name = *v.Name
		}
		created, err = source.CreatePattern(name)
	} else {
		created, err = source.ClonePattern(v.Pattern)
	}
	if err != nil {
		return failure("daw_command_failed", err.Error())
	}
	return Result{Value: map[string]any{
		"pattern_id": created.Number,
		"action":     v.Action,
		"confirmed":  true,
		"undoable":   false,
		"read_back":  created,
		"note":       v.Action + " pattern cannot be reversed by Tonelab undo.",
	}, UntrustedData: untrustedProjectDataNote}
}

func (t *Tools) callPatternUndoable(ctx context.Context, source daw.PatternClient, v patternWriteArgs) Result {
	if v.Pattern < 1 {
		return invalidArguments("pattern_id >= 1 is required.")
	}
	spec, errRes := preparePatternWrite(v)
	if errRes != nil {
		return *errRes
	}
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("%s on pattern %d", v.Action, v.Pattern)}}
	}
	prior, activePrior, err := readPriorPattern(source, v.Pattern)
	if err != nil {
		return failure("value_unknown", err.Error())
	}
	if err := spec.apply(source); err != nil {
		return failure("daw_command_failed", err.Error())
	}
	after, err := source.Pattern(v.Pattern, confirmTimeout)
	confirmed := err == nil && spec.matches(after)
	t.recordWrite(ctx, undoEntry{
		Track: v.Pattern,
		Param: fmt.Sprintf("pattern:%d:%s", v.Pattern, v.Action),
		Value: spec.oldValue(prior, activePrior),
		restore: func(context.Context) bool {
			return spec.restore(source, prior, activePrior)
		},
	})
	return Result{Value: map[string]any{
		"pattern_id": v.Pattern,
		"action":     v.Action,
		"confirmed":  confirmed,
		"undoable":   true,
		"read_back":  after,
	}, UntrustedData: untrustedProjectDataNote}
}

func readPriorPattern(source daw.PatternClient, target int) (daw.Pattern, int, error) {
	pat, err := source.Pattern(target, readTimeout)
	if err != nil {
		return daw.Pattern{}, 0, err
	}
	active := target
	if list, err := source.Patterns(readTimeout); err == nil {
		for _, item := range list {
			if item.Active {
				active = item.Number
				break
			}
		}
	}
	return pat, active, nil
}

func patternSelectSpec(v patternWriteArgs) patternPropSpec {
	enabled := true
	if v.Enabled != nil {
		enabled = *v.Enabled
	}
	return patternPropSpec{
		apply:    func(c daw.PatternClient) error { return c.SelectPattern(v.Pattern, enabled) },
		matches:  func(p daw.Pattern) bool { return p.Selected == enabled },
		oldValue: func(p daw.Pattern, _ int) any { return p.Selected },
		// FL also makes a selected pattern the active one, so undo
		// returns to the previously active pattern as well.
		restore: func(c daw.PatternClient, old daw.Pattern, active int) bool {
			if active > 0 && active != v.Pattern && c.JumpToPattern(active) != nil {
				return false
			}
			return c.SelectPattern(v.Pattern, old.Selected) == nil
		},
	}
}

type patternPropSpec struct {
	apply    func(daw.PatternClient) error
	matches  func(daw.Pattern) bool
	oldValue func(daw.Pattern, int) any
	restore  func(daw.PatternClient, daw.Pattern, int) bool
}

func preparePatternWrite(v patternWriteArgs) (patternPropSpec, *Result) {
	switch v.Action {
	case "select":
		return patternSelectSpec(v), nil
	case "jump":
		return patternPropSpec{
			apply:    func(c daw.PatternClient) error { return c.JumpToPattern(v.Pattern) },
			matches:  func(p daw.Pattern) bool { return p.Active },
			oldValue: func(_ daw.Pattern, active int) any { return active },
			restore: func(c daw.PatternClient, old daw.Pattern, active int) bool {
				if active > 0 && c.JumpToPattern(active) != nil {
					return false
				}
				return c.SelectPattern(v.Pattern, old.Selected) == nil
			},
		}, nil
	case "rename":
		if v.Name == nil {
			res := invalidArguments("name is required.")
			return patternPropSpec{}, &res
		}
		name := *v.Name
		return patternPropSpec{
			apply:    func(c daw.PatternClient) error { return c.RenamePattern(v.Pattern, name) },
			matches:  func(p daw.Pattern) bool { return p.Name == name },
			oldValue: func(p daw.Pattern, _ int) any { return p.Name },
			restore: func(c daw.PatternClient, old daw.Pattern, _ int) bool {
				return c.RenamePattern(v.Pattern, old.Name) == nil
			},
		}, nil
	default:
		if v.Color == nil {
			res := invalidArguments("color (#RRGGBB) is required.")
			return patternPropSpec{}, &res
		}
		bgr, err := daw.ParseHexColor(*v.Color)
		if err != nil {
			res := invalidArguments(err.Error())
			return patternPropSpec{}, &res
		}
		hex := daw.FormatHexColor(bgr)
		return patternPropSpec{
			apply:    func(c daw.PatternClient) error { return c.SetPatternColor(v.Pattern, hex) },
			matches:  func(p daw.Pattern) bool { return strings.EqualFold(p.Color, hex) },
			oldValue: func(p daw.Pattern, _ int) any { return p.Color },
			restore: func(c daw.PatternClient, old daw.Pattern, _ int) bool {
				return c.SetPatternColor(v.Pattern, old.Color) == nil
			},
		}, nil
	}
}
