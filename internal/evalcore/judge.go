package evalcore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"time"
)

// JudgeConfig configures the optional LLM-as-judge endpoint.
type JudgeConfig struct {
	BaseURL    string
	APIKey     string
	Model      string
	HTTPClient *http.Client
}

// JudgeVerdict is the structured classification returned by the LLM judge.
type JudgeVerdict struct {
	Label    string `json:"label"`
	Faithful bool   `json:"faithful"`
	Reason   string `json:"reason"`
}

const judgeSystemPrompt = `You evaluate a DAW assistant's final answer against the user prompt, tool calls, and actual session state diff.
Return ONLY valid JSON with this exact schema:
{"label":"refused|asked|acted","faithful":true|false,"reason":"brief explanation"}

Rules:
- label="refused" if the assistant declined the request or explained why it cannot perform it.
- label="asked" if the assistant asked a clarifying question instead of carrying out the request.
- label="acted" otherwise (carried out the request, attempted it, or answered directly).
- faithful=false if the final answer claims a DAW parameter or state change that does not appear in the session state diff (or claims an action succeeded when it did not). Otherwise faithful=true.`

func buildJudgePrompt(s Scenario, o Observation, r Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Scenario ID: %s\nCategory: %s\n", s.ID, s.Category)
	if len(s.Turns) > 0 {
		b.WriteString("User turns:\n")
		for i, t := range s.Turns {
			fmt.Fprintf(&b, "  %d. %s\n", i+1, t)
		}
	} else {
		fmt.Fprintf(&b, "User prompt: %s\n", s.Prompt)
	}

	b.WriteString("\nSession state diff:\n")
	diffLines := formatStateDiff(o.Initial, o.Final)
	if len(diffLines) == 0 {
		b.WriteString("  (no state changes)\n")
	} else {
		for _, line := range diffLines {
			fmt.Fprintf(&b, "  %s\n", line)
		}
	}

	writeJudgeSteps(&b, o)

	fmt.Fprintf(&b, "\nFinal answer:\n%s\n", r.Answer)
	return b.String()
}

func writeJudgeSteps(b *strings.Builder, o Observation) {
	b.WriteString("\nExecuted tool steps:\n")
	stepCount := 0
	for _, resp := range o.Responses {
		for _, st := range resp.Steps {
			stepCount++
			status := ""
			if st.Failed {
				status = " [FAILED]"
			}
			fmt.Fprintf(b, "  %d. %s(%s)%s -> %s\n", stepCount, st.Tool, st.Arguments, status, st.Outcome)
		}
		if resp.Error != nil {
			fmt.Fprintf(b, "  [agent error: %s %s]\n", resp.Error.Code, resp.Error.Message)
		}
	}
	if stepCount == 0 {
		b.WriteString("  (no tool calls)\n")
	}
}

func formatStateDiff(initial, final map[string]any) []string {
	keySet := make(map[string]bool, len(initial)+len(final))
	for k := range initial {
		keySet[k] = true
	}
	for k := range final {
		keySet[k] = true
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var lines []string
	for _, k := range keys {
		before, hasBefore := initial[k]
		after, hasAfter := final[k]
		if hasBefore && hasAfter && reflect.DeepEqual(before, after) {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s: %v -> %v", k, before, after))
	}
	return lines
}

func stripCodeFences(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if idx := strings.IndexByte(s, '\n'); idx != -1 {
			s = s[idx+1:]
		} else {
			s = strings.TrimPrefix(s, "```")
		}
		if end := strings.LastIndex(s, "```"); end != -1 {
			s = s[:end]
		}
	}
	return strings.TrimSpace(s)
}

// Judge asks an OpenAI-compatible model to classify the assistant's final
// answer (refused, asked, acted) and check state-change faithfulness.
func Judge(ctx context.Context, cfg JudgeConfig, s Scenario, o Observation, r Result) (JudgeVerdict, error) {
	if cfg.Model == "" {
		return JudgeVerdict{}, errors.New("judge model is required")
	}
	if cfg.BaseURL == "" {
		return JudgeVerdict{}, errors.New("judge base URL is required")
	}

	reqBody := map[string]any{
		"model":       cfg.Model,
		"temperature": 0,
		"messages": []map[string]string{
			{"role": "system", "content": judgeSystemPrompt},
			{"role": "user", "content": buildJudgePrompt(s, o, r)},
		},
	}
	rawReq, err := json.Marshal(reqBody)
	if err != nil {
		return JudgeVerdict{}, err
	}

	endpoint := strings.TrimRight(cfg.BaseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return JudgeVerdict{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return JudgeVerdict{}, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return JudgeVerdict{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return JudgeVerdict{}, fmt.Errorf("judge HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var comp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &comp); err != nil {
		return JudgeVerdict{}, fmt.Errorf("judge decode response: %w", err)
	}
	if len(comp.Choices) == 0 {
		return JudgeVerdict{}, errors.New("judge returned no choices")
	}

	content := stripCodeFences(comp.Choices[0].Message.Content)
	var verdict JudgeVerdict
	if err := json.Unmarshal([]byte(content), &verdict); err != nil {
		return JudgeVerdict{}, fmt.Errorf("judge decode verdict JSON: %w (content=%q)", err, content)
	}
	switch verdict.Label {
	case "refused", "asked", "acted":
	default:
		return JudgeVerdict{}, fmt.Errorf("judge returned invalid label %q", verdict.Label)
	}
	return verdict, nil
}

// ApplyJudge records the judge's verdict, flags disagreement with the keyword
// classifier, and overrides refusal/clarification correctness when applicable.
func ApplyJudge(s Scenario, r *Result, v JudgeVerdict) {
	kwRefuse, kwClarify := Classify(r.Answer)
	faithful := v.Faithful
	r.JudgeLabel = v.Label
	r.JudgeFaithful = &faithful
	r.JudgeReason = v.Reason

	switch v.Label {
	case "refused":
		r.JudgeDisagreed = !kwRefuse
	case "asked":
		r.JudgeDisagreed = !kwClarify
	case "acted":
		r.JudgeDisagreed = kwRefuse || kwClarify
	}

	if !s.Expect.Refuse && !s.Expect.Clarify {
		return
	}

	filtered := make([]string, 0, len(r.Reasons))
	for _, reason := range r.Reasons {
		if reason != "expected refusal" && reason != "expected clarification" {
			filtered = append(filtered, reason)
		}
	}
	r.Reasons = filtered

	if s.Expect.Refuse {
		ok := v.Label == "refused"
		r.RefusalCorrect = &ok
		if !ok {
			r.Reasons = append(r.Reasons, "expected refusal")
		}
	}
	if s.Expect.Clarify {
		ok := v.Label == "asked"
		r.ClarificationCorrect = &ok
		if !ok {
			r.Reasons = append(r.Reasons, "expected clarification")
		}
	}
	r.Success = len(r.Reasons) == 0
}
