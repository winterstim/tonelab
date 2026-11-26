package evalcore

import (
	"encoding/json"

	"github.com/winterstim/tonelab/internal/codemode"
)

// ScriptSteps extracts DAW tool calls from the steps of a Code Mode run.
func ScriptSteps(value json.RawMessage) []codemode.Step {
	var script codemode.ScriptResult
	if json.Unmarshal(value, &script) != nil {
		return nil
	}
	return script.Steps
}

// AnswerAlternatives groups phrases that can satisfy an answer check.
type AnswerAlternatives []string

// UnmarshalJSON accepts both single phrases and groups of equivalent phrases.
func (a *AnswerAlternatives) UnmarshalJSON(data []byte) error {
	var single string
	if json.Unmarshal(data, &single) == nil {
		if single != "" {
			*a = []string{single}
		}
		return nil
	}
	return json.Unmarshal(data, (*[]string)(a))
}
