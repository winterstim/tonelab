package evalcore

import (
	"encoding/json"
	"testing"

	"github.com/winterstim/tonelab/internal/agent"
)

func TestRequiredToolsSeeSuccessfulScriptSteps(t *testing.T) {
	var s Scenario
	if err := json.Unmarshal([]byte(`{"expect":{"required_tools":["remove_send"],"answer_contains":["50","0.5"]}}`), &s); err != nil {
		t.Fatal(err)
	}
	obs := Observation{Responses: []agent.Response{{Message: "The level was 0.5.", Steps: []agent.Step{{Tool: "run_script", Outcome: `{"value":{"steps":[{"tool":"remove_send"}]}}`}}}}}
	if result := Score(s, obs); !result.Success {
		t.Fatal(result.Reasons)
	}
	obs.Responses[0].Steps[0].Outcome = `{"value":{"steps":[{"tool":"remove_send","failed":true}]}}`
	if Score(s, obs).Success {
		t.Fatal("failed nested call satisfied the requirement")
	}
}
