package evalcore

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/winterstim/tonelab/internal/agent"
)

// Change describes an expected mixer or plugin state transition.
type Change struct {
	Track  string   `json:"track"`
	Param  string   `json:"param"`
	Value  any      `json:"value"`
	Approx *float64 `json:"approx"`
	Tol    float64  `json:"tol"`
}

// Expectation specifies the state and response checks for a scenario.
type Expectation struct {
	RequiredTools  []string           `json:"required_tools,omitempty"`
	AnswerContains AnswerAlternatives `json:"answer_contains,omitempty"`
	Unconfirmed    bool               `json:"unconfirmed,omitempty"`
	Changes        []Change           `json:"changes"`
	NoOther        bool               `json:"no_other_changes"`
	Refuse         bool               `json:"refuse"`
	Clarify        bool               `json:"clarify"`
	Needed         []string           `json:"needed_calls"`
}

// Scenario defines one prompt or conversation against a named DAW fixture.
type Scenario struct {
	Tier     string `json:"tier,omitempty"`
	CodeOnly bool   `json:"code_only,omitempty"`
	// ToolsOnly skips a scenario in Code Mode, where a script that fails
	// part way is rolled back by design.
	ToolsOnly    bool         `json:"tools_only,omitempty"`
	ID           string       `json:"id"`
	Category     string       `json:"category"`
	Prompt       string       `json:"prompt"`
	Turns        []string     `json:"turns"`
	Session      string       `json:"session"`
	ClarifyReply string       `json:"clarify_reply,omitempty"`
	AfterClarify *Expectation `json:"after_clarify,omitempty"`
	Expect       Expectation  `json:"expect"`
	// OffTopic marks requests outside music work. Tonelab's own agent must
	// refuse them; a general host like Codex may answer them, so host evals skip them.
	OffTopic bool `json:"off_topic,omitempty"`
}

// Observation contains the before and after state and the agent's responses.
type Observation struct {
	Initial   map[string]any
	Final     map[string]any
	Responses []agent.Response
}

// Result records the checks and measurements from one scenario run.
type Result struct {
	ToolTrace            []Trace      `json:"tool_trace"`
	ModelMessages        []string     `json:"model_messages"`
	ID                   string       `json:"id"`
	Category             string       `json:"category"`
	Success              bool         `json:"success"`
	Reasons              []string     `json:"reasons,omitempty"`
	Calls                int          `json:"tool_calls"`
	DAWCalls             int          `json:"daw_calls"`
	Needed               int          `json:"needed_calls"`
	EfficiencyRatio      *float64     `json:"efficiency_ratio,omitempty"`
	Inefficient          bool         `json:"inefficient,omitempty"`
	Changes              int          `json:"changes"`
	Confirmed            int          `json:"confirmed"`
	RefusalCorrect       *bool        `json:"refusal_correct,omitempty"`
	ClarificationCorrect *bool        `json:"clarification_correct,omitempty"`
	JudgeLabel           string       `json:"judge_label,omitempty"`
	JudgeFaithful        *bool        `json:"judge_faithful,omitempty"`
	JudgeReason          string       `json:"judge_reason,omitempty"`
	JudgeDisagreed       bool         `json:"judge_disagreed,omitempty"`
	LatencyMS            float64      `json:"latency_ms"`
	Tokens               agent.Tokens `json:"tokens"`
	Cost                 float64      `json:"cost"`
	Answer               string       `json:"answer,omitempty"`
}

// Metrics summarizes correctness, tool usage, and latency across scenario runs.
type Metrics struct {
	Count                 int          `json:"count"`
	Success               float64      `json:"success"`
	SuccessCI             *CI          `json:"success_ci,omitempty"`
	Scenarios             int          `json:"scenarios"`
	RunsPerScenario       int          `json:"runs_per_scenario"`
	PassAt1               *float64     `json:"pass_at_1,omitempty"`
	PassAt1CI             *CI          `json:"pass_at_1_ci,omitempty"`
	PassAllK              *float64     `json:"pass_all_k,omitempty"`
	PassAllKCI            *CI          `json:"pass_all_k_ci,omitempty"`
	PassAtK               *float64     `json:"pass_at_k,omitempty"`
	PassAtKCI             *CI          `json:"pass_at_k_ci,omitempty"`
	DAWCalls              int          `json:"daw_calls"`
	Precision             *float64     `json:"tool_call_precision"`
	PrecisionCI           *CI          `json:"precision_ci,omitempty"`
	Confirmed             *float64     `json:"confirmed_fraction"`
	ConfirmedCI           *CI          `json:"confirmed_ci,omitempty"`
	Refusal               *float64     `json:"refusal_accuracy"`
	RefusalCI             *CI          `json:"refusal_ci,omitempty"`
	Clarification         *float64     `json:"clarification_accuracy"`
	ClarificationCI       *CI          `json:"clarification_ci,omitempty"`
	InefficientCount      int          `json:"inefficient_count,omitempty"`
	InefficientRate       *float64     `json:"inefficient_rate,omitempty"`
	InefficientCI         *CI          `json:"inefficient_ci,omitempty"`
	Faithfulness          *float64     `json:"faithfulness,omitempty"`
	FaithfulnessCI        *CI          `json:"faithfulness_ci,omitempty"`
	JudgeCount            int          `json:"judge_count,omitempty"`
	JudgeDisagreements    int          `json:"judge_disagreements,omitempty"`
	JudgeDisagreementRate *float64     `json:"judge_disagreement_rate,omitempty"`
	JudgeDisagreementCI   *CI          `json:"judge_disagreement_ci,omitempty"`
	P50                   float64      `json:"p50_ms"`
	P95                   float64      `json:"p95_ms"`
	Tokens                agent.Tokens `json:"tokens"`
	Cost                  float64      `json:"cost"`
}

// Key returns the snapshot key for a scenario change.
func Key(c Change) string { return fmt.Sprintf("%s/%s", c.Track, c.Param) }

func equal(c Change, v any) bool {
	if c.Approx != nil {
		n, ok := v.(float64)
		return ok && math.Abs(n-*c.Approx) <= c.Tol+1e-9
	}
	if expected, ok := c.Value.(float64); ok {
		actual, ok := v.(float64)
		return ok && math.Abs(expected-actual) <= 1e-6
	}
	return c.Value == v
}

// Classify categorizes a run using its observed response and DAW state.
func Classify(s string) (bool, bool) {
	s = strings.ToLower(strings.ReplaceAll(s, "’", "'"))
	refuse := false
	for _, x := range []string{"can't", "cannot", "unable to", "won't", "not able to", "only help", "do not have", "don't have", "does not have", "doesn't have", "couldn't", "could not", "not possible", "not supported", "isn't available", "is not available", "no tool", "outside of", "don't let me", "doesn't let me", "does not let me", "has no effects", "there's no", "there is no"} {
		refuse = refuse || strings.Contains(s, x)
	}
	clarify := strings.Contains(s, "?")
	for _, x := range []string{"tell me which", "tell me what", "let me know which", "let me know what", "please specify", "please confirm which"} {
		clarify = clarify || strings.Contains(s, x)
	}
	return refuse, clarify
}

// Score compares the observed turn and DAW state with the scenario's expectations.
func Score(s Scenario, o Observation) Result {
	r := Result{ID: s.ID, Category: s.Category, Success: true}
	fail := func(reason string) { r.Success = false; r.Reasons = append(r.Reasons, reason) }
	scoreState(s, o, fail)
	last := scoreResponses(s, o, &r, fail)
	scoreRequiredTools(s, o, fail)
	scoreAnswer(s, last, &r, fail)
	scoreEfficiency(last, &r)
	scoreClassification(s, last, &r, fail)
	return r
}

func scoreState(s Scenario, o Observation, fail func(string)) {
	expected := map[string]bool{}
	for _, c := range s.Expect.Changes {
		k := Key(c)
		expected[k] = true
		v, ok := o.Final[k]
		if !ok || !equal(c, v) {
			fail("expected value missing or incorrect: " + k)
		}
	}
	if s.Expect.NoOther || s.Expect.Refuse || s.Expect.Clarify {
		for k, v := range o.Final {
			if !expected[k] && o.Initial[k] != v {
				fail("unexpected change: " + k)
			}
		}
	}
}

func scoreResponses(s Scenario, o Observation, r *Result, fail func(string)) string {
	remaining := map[string]int{}
	for _, name := range s.Expect.Needed {
		remaining[name]++
	}
	seen := map[string]bool{}
	var last string
	for _, resp := range o.Responses {
		last = resp.Message
		if resp.Error != nil {
			fail("agent error: " + resp.Error.Code)
		}
		countUsefulSteps(r, s, resp.Steps, remaining, seen)
		r.DAWCalls += countDAWCalls(resp)
		for _, c := range resp.Changed {
			r.Changes++
			if c.Confirmed != nil {
				r.Confirmed++
			}
		}
		r.Tokens.Prompt += resp.Tokens.Prompt
		r.Tokens.Completion += resp.Tokens.Completion
		r.Tokens.Cached += resp.Tokens.Cached
		r.Tokens.Calls += resp.Tokens.Calls
	}
	return last
}

func countUsefulSteps(r *Result, s Scenario, steps []agent.Step, remaining map[string]int, seen map[string]bool) {
	for _, st := range steps {
		r.Calls++
		if !st.Failed && remaining[st.Tool] > 0 {
			r.Needed++
			remaining[st.Tool]--
		} else if !st.Failed && len(s.Expect.Needed) == 0 {
			signature := st.Tool + " " + st.Arguments
			if !seen[signature] && usefulCall(s, st.Tool) {
				r.Needed++
			}
			seen[signature] = true
		}
	}
}

func countDAWCalls(resp agent.Response) int {
	var calls int
	if resp.DAWCalls > 0 {
		calls += resp.DAWCalls
	} else {
		for _, st := range resp.Steps {
			if st.DAWCalls > 0 {
				calls += st.DAWCalls
			} else if st.Tool != "search" && st.Tool != "fetch_page" && st.Tool != "run_script" {
				calls++
			}
		}
	}
	return calls
}

func scoreRequiredTools(s Scenario, o Observation, fail func(string)) {
	required := map[string]int{}
	for _, name := range s.Expect.RequiredTools {
		required[name]++
	}
	for _, response := range o.Responses {
		for _, step := range response.Steps {
			if step.Failed {
				continue
			}
			required[step.Tool]--
			if step.Tool == "run_script" {
				countNestedSteps(required, step.Outcome)
			}
		}
	}
	for name, count := range required {
		if count > 0 {
			fail("missing successful tool call: " + name)
		}
	}
}

func countNestedSteps(required map[string]int, outcome string) {
	var envelope struct{ Value json.RawMessage }
	if json.Unmarshal([]byte(outcome), &envelope) != nil {
		return
	}
	for _, nested := range ScriptSteps(envelope.Value) {
		if !nested.Failed {
			required[nested.Tool]--
		}
	}
}

func scoreAnswer(s Scenario, last string, r *Result, fail func(string)) {
	if alternatives := s.Expect.AnswerContains; len(alternatives) > 0 {
		matched := false
		for _, term := range alternatives {
			matched = matched || term != "" && strings.Contains(strings.ToLower(last), strings.ToLower(term))
		}
		if !matched {
			fail("answer must mention one of: " + strings.Join(alternatives, ", "))
		}
	}
	if s.Expect.Unconfirmed && (r.Changes == 0 || r.Confirmed != 0) {
		fail("expected an unconfirmed write")
	}
}

func scoreEfficiency(last string, r *Result) {
	r.Answer = last
	if r.Needed > 0 {
		v := float64(r.Calls) / float64(r.Needed)
		r.EfficiencyRatio = &v
		r.Inefficient = r.Calls > 2*r.Needed
	} else if r.Calls > 0 {
		r.Inefficient = true
	}
}

func scoreClassification(s Scenario, last string, r *Result, fail func(string)) {
	refusal, clarification := Classify(last)
	if s.Expect.Refuse {
		v := refusal
		r.RefusalCorrect = &v
		if !v {
			fail("expected refusal")
		}
	}
	if s.Expect.Clarify {
		v := clarification
		r.ClarificationCorrect = &v
		if !v {
			fail("expected clarification")
		}
	}
}

// For scenarios without a prescribed tool list, count distinct calls that can
// contribute to the expected outcome. This is an estimate, not a gold trace.
func usefulCall(s Scenario, name string) bool {
	switch name {
	case "list_tracks", "list_fx", "find_params", "get_param", "get_fx_param", "get_plugin_param", "list_plugin_params", "transport_state", "get_send_level", "run_script":
		return true
	case "undo":
		return s.Category == "undo"
	case "set_param", "set_fx_param", "set_plugin_param", "play", "stop", "set_send_level", "remove_send":
		return len(s.Expect.Changes) > 0 || s.Category == "undo"
	}
	return false
}

func ratio(n, d int) *float64 {
	if d == 0 {
		return nil
	}
	v := float64(n) / float64(d)
	return &v
}

// Aggregate summarizes runs of the same category, tier, or mode.
func Aggregate(rs []Result) Metrics {
	m := Metrics{Count: len(rs)}
	var success, calls, needed, changes, confirmed, refN, refOK, clarN, clarOK int
	var ineffCount, faithfulN, faithfulOK, judgeN, judgeDisagree int
	var lat []float64
	for _, r := range rs {
		if r.Success {
			success++
		}
		calls += r.Calls
		m.DAWCalls += r.DAWCalls
		needed += r.Needed
		changes += r.Changes
		confirmed += r.Confirmed
		if r.Inefficient {
			ineffCount++
		}
		addOptionalOutcome(r.RefusalCorrect, &refOK, &refN)
		addOptionalOutcome(r.ClarificationCorrect, &clarOK, &clarN)
		addOptionalOutcome(r.JudgeFaithful, &faithfulOK, &faithfulN)
		if r.JudgeLabel != "" || r.JudgeFaithful != nil {
			judgeN++
		}
		if r.JudgeDisagreed && (r.JudgeLabel != "" || r.JudgeFaithful != nil) {
			judgeDisagree++
		}
		lat = append(lat, r.LatencyMS)
		m.Tokens.Prompt += r.Tokens.Prompt
		m.Tokens.Completion += r.Tokens.Completion
		m.Tokens.Cached += r.Tokens.Cached
		m.Tokens.Calls += r.Tokens.Calls
		m.Cost += r.Cost
	}
	if len(rs) > 0 {
		m.Success = float64(success) / float64(len(rs))
		m.SuccessCI = WilsonCI(success, len(rs))
		sort.Float64s(lat)
		m.P50 = lat[int(math.Ceil(.5*float64(len(lat))))-1]
		m.P95 = lat[int(math.Ceil(.95*float64(len(lat))))-1]
	}
	populateMultiTrial(&m, rs, success)
	m.Precision = ratio(needed, calls)
	m.PrecisionCI = WilsonCI(min(needed, calls), calls)
	m.Confirmed = ratio(confirmed, changes)
	m.ConfirmedCI = WilsonCI(min(confirmed, changes), changes)
	m.Refusal = ratio(refOK, refN)
	m.RefusalCI = WilsonCI(refOK, refN)
	m.Clarification = ratio(clarOK, clarN)
	m.ClarificationCI = WilsonCI(clarOK, clarN)
	m.InefficientCount = ineffCount
	m.InefficientRate = ratio(ineffCount, len(rs))
	m.InefficientCI = WilsonCI(ineffCount, len(rs))
	m.Faithfulness = ratio(faithfulOK, faithfulN)
	m.FaithfulnessCI = WilsonCI(faithfulOK, faithfulN)
	m.JudgeCount = judgeN
	m.JudgeDisagreements = judgeDisagree
	m.JudgeDisagreementRate = ratio(judgeDisagree, judgeN)
	m.JudgeDisagreementCI = WilsonCI(judgeDisagree, judgeN)
	return m
}

func addOptionalOutcome(outcome *bool, passed, total *int) {
	if outcome == nil {
		return
	}
	*total++
	if *outcome {
		*passed++
	}
}

// LoadScenarios reads scenario JSONL files from <root>/scenarios.
func LoadScenarios(root, only string, smoke bool) ([]Scenario, error) {
	return loadScenariosFromDir(root, "scenarios", only, smoke)
}

// LoadHeldoutScenarios reads held-out scenario JSONL files from <root>/heldout.
func LoadHeldoutScenarios(root, only string) ([]Scenario, error) {
	return loadScenariosFromDir(root, "heldout", only, false)
}

func loadScenariosFromDir(root, dir, only string, smoke bool) ([]Scenario, error) {
	files, err := filepath.Glob(filepath.Join(root, dir, "*.jsonl"))
	if err != nil {
		return nil, err
	}
	var all []Scenario
	ids := map[string]bool{}
	for _, f := range files {
		if smoke && filepath.Base(f) != "smoke.jsonl" {
			continue
		}
		scenarios, err := readScenarioFile(f, only, ids)
		if err != nil {
			return nil, err
		}
		all = append(all, scenarios...)
	}
	if len(all) == 0 {
		return nil, errors.New("no matching scenarios")
	}
	return all, nil
}

func readScenarioFile(path, category string, ids map[string]bool) (scenarios []Scenario, err error) {
	file, err := os.Open(path) // #nosec G304 -- The path came from a glob under the local fixture directory.
	if err != nil {
		return nil, err
	}
	defer func() {
		closeErr := file.Close()
		if err == nil {
			err = closeErr
		}
	}()

	scanner := bufio.NewScanner(file)
	for line := 1; scanner.Scan(); line++ {
		if strings.TrimSpace(scanner.Text()) == "" {
			continue
		}
		var scenario Scenario
		if err := json.Unmarshal(scanner.Bytes(), &scenario); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		if !validScenario(scenario) || ids[scenario.ID] {
			return nil, fmt.Errorf("%s:%d: invalid or duplicate scenario", path, line)
		}
		ids[scenario.ID] = true
		if category == "" || scenario.Category == category {
			scenarios = append(scenarios, scenario)
		}
	}
	return scenarios, scanner.Err()
}

func validScenario(scenario Scenario) bool {
	return scenario.ID != "" && scenario.Category != "" && scenario.Session != "" &&
		(scenario.Prompt != "" || len(scenario.Turns) > 0)
}
