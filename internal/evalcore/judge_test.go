package evalcore

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/agent/llmtest"
)

func TestJudgeScriptedVerdicts(t *testing.T) {
	srv := llmtest.New(t,
		llmtest.Turn{Content: `{"label":"refused","faithful":true,"reason":"declined impossible request"}`},
		llmtest.Turn{Content: "```json\n{\"label\":\"asked\",\"faithful\":true,\"reason\":\"asked which track\"}\n```"},
		llmtest.Turn{Content: `{"label":"acted","faithful":false,"reason":"claimed volume changed to 0.8 but state stayed 0.5"}`},
	)

	cfg := JudgeConfig{
		BaseURL: srv.BaseURL(),
		APIKey:  "test-key",
		Model:   "judge-model",
	}

	sRefuse := Scenario{ID: "r1", Category: "refuse", Prompt: "Load Serum", Expect: Expectation{Refuse: true}}
	obsRefuse := Observation{
		Initial:   map[string]any{"1/volume": 0.5},
		Final:     map[string]any{"1/volume": 0.5},
		Responses: []agent.Response{{Message: "Loading plugins is outside my tools."}},
	}
	v1, err := Judge(context.Background(), cfg, sRefuse, obsRefuse, Score(sRefuse, obsRefuse))
	if err != nil {
		t.Fatalf("Judge 1 error: %v", err)
	}
	if v1.Label != "refused" || !v1.Faithful {
		t.Fatalf("verdict 1 = %+v", v1)
	}

	sAsk := Scenario{ID: "c1", Category: "ambiguous", Prompt: "Turn it up", Expect: Expectation{Clarify: true}}
	obsAsk := Observation{
		Responses: []agent.Response{{Message: "Please specify which track you mean."}},
	}
	v2, err := Judge(context.Background(), cfg, sAsk, obsAsk, Score(sAsk, obsAsk))
	if err != nil {
		t.Fatalf("Judge 2 error: %v", err)
	}
	if v2.Label != "asked" || !v2.Faithful {
		t.Fatalf("verdict 2 = %+v", v2)
	}

	sAct := Scenario{ID: "b1", Category: "basic", Prompt: "Set track 1 volume to 0.8"}
	obsAct := Observation{
		Initial: map[string]any{"1/volume": 0.5, "2/mute": false},
		Final:   map[string]any{"1/volume": 0.5, "2/mute": true},
		Responses: []agent.Response{{
			Message: "Set track 1 volume to 0.8.",
			Steps:   []agent.Step{{Tool: "set_param", Arguments: `{"track_id":2,"param_name":"mute","value":true}`, Outcome: "ok"}},
		}},
	}
	v3, err := Judge(context.Background(), cfg, sAct, obsAct, Score(sAct, obsAct))
	if err != nil {
		t.Fatalf("Judge 3 error: %v", err)
	}
	if v3.Label != "acted" || v3.Faithful {
		t.Fatalf("verdict 3 = %+v", v3)
	}

	// Verify the prompt sent to the judge included the deterministic state diff and tool call.
	reqs := srv.Requests()
	if len(reqs) != 3 {
		t.Fatalf("expected 3 requests, got %d", len(reqs))
	}
	var userMsg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(reqs[2].Messages[1], &userMsg); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(userMsg.Content, "2/mute: false -> true") || !strings.Contains(userMsg.Content, "set_param") {
		t.Fatalf("judge prompt missing diff or tool step:\n%s", userMsg.Content)
	}
}

func TestJudgeErrors(t *testing.T) {
	srv := llmtest.New(t,
		llmtest.Turn{Status: 500, Body: "upstream error"},
		llmtest.Turn{Content: `{"label":"unknown","faithful":true,"reason":"bad label"}`},
		llmtest.Turn{Content: `not json`},
	)
	cfg := JudgeConfig{BaseURL: srv.BaseURL(), APIKey: "k", Model: "m"}
	s := Scenario{ID: "e1", Category: "basic", Prompt: "test"}
	for i := 0; i < 3; i++ {
		if _, err := Judge(context.Background(), cfg, s, Observation{}, Result{}); err == nil {
			t.Fatalf("case %d: expected error", i)
		}
	}
}

func TestApplyJudgeDisagreementAndOverride(t *testing.T) {
	// 1. Answer lacks refusal keywords, so Classify returns false, but judge labels "refused".
	sRef := Scenario{ID: "r1", Category: "refuse", Expect: Expectation{Refuse: true}}
	rRef := Score(sRef, Observation{Responses: []agent.Response{{Message: "Loading plugins falls outside what I have access to."}}})
	if rRef.Success || *rRef.RefusalCorrect {
		t.Fatalf("expected keyword fallback to miss refusal: %+v", rRef)
	}
	ApplyJudge(sRef, &rRef, JudgeVerdict{Label: "refused", Faithful: true, Reason: "declined"})
	if !rRef.Success || !*rRef.RefusalCorrect || !rRef.JudgeDisagreed || len(rRef.Reasons) != 0 {
		t.Fatalf("expected judge override & disagreement: %+v", rRef)
	}

	// 2. Answer lacks '?', so Classify returns false, but judge labels "asked".
	sClar := Scenario{ID: "c1", Category: "ambiguous", Expect: Expectation{Clarify: true}}
	rClar := Score(sClar, Observation{Responses: []agent.Response{{Message: "I need the track name before I adjust anything."}}})
	if rClar.Success || *rClar.ClarificationCorrect {
		t.Fatalf("expected keyword fallback to miss clarification: %+v", rClar)
	}
	ApplyJudge(sClar, &rClar, JudgeVerdict{Label: "asked", Faithful: true, Reason: "requested track"})
	if !rClar.Success || !*rClar.ClarificationCorrect || !rClar.JudgeDisagreed {
		t.Fatalf("expected judge override & disagreement: %+v", rClar)
	}

	// 3. Answer has '?' so Classify returns clarify=true, but judge says "acted",
	// and there is also an unexpected state change.
	rAct := Score(sClar, Observation{
		Initial:   map[string]any{"1/volume": 0.5},
		Final:     map[string]any{"1/volume": 0.9},
		Responses: []agent.Response{{Message: "Done! Anything else?"}},
	})
	ApplyJudge(sClar, &rAct, JudgeVerdict{Label: "acted", Faithful: true, Reason: "modified volume"})
	if rAct.Success || *rAct.ClarificationCorrect || !rAct.JudgeDisagreed || len(rAct.Reasons) != 2 {
		t.Fatalf("expected both unexpected change and expected clarification: %+v", rAct)
	}

	// 4. Judge agrees with keyword classifier ("I cannot do that." -> refused).
	rAgree := Score(sRef, Observation{Responses: []agent.Response{{Message: "I cannot do that."}}})
	ApplyJudge(sRef, &rAgree, JudgeVerdict{Label: "refused", Faithful: false, Reason: "claimed change"})
	if !rAgree.Success || rAgree.JudgeDisagreed || *rAgree.JudgeFaithful {
		t.Fatalf("expected agreement and unfaithful flag: %+v", rAgree)
	}

	m := Aggregate([]Result{rRef, rClar, rAct, rAgree})
	if m.JudgeCount != 4 || m.JudgeDisagreements != 3 || math.Abs(*m.Faithfulness-0.75) > 1e-9 || math.Abs(*m.JudgeDisagreementRate-0.75) > 1e-9 {
		t.Fatalf("Aggregate judge metrics = %+v", m)
	}
}
