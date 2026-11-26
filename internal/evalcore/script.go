package evalcore

import (
	"encoding/json"
	"github.com/winterstim/tonelab/internal/codemode"
)

func ScriptSteps(value json.RawMessage) []codemode.Step {
	var script codemode.ScriptResult
	if json.Unmarshal(value, &script) != nil {
		return nil
	}
	return script.Steps
}

type AnswerAlternatives []string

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
