package evalcore

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/winterstim/tonelab/internal/agent"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type Change struct {
	Track  string   `json:"track"`
	Param  string   `json:"param"`
	Value  any      `json:"value"`
	Approx *float64 `json:"approx"`
	Tol    float64  `json:"tol"`
}
type Expectation struct {
	Changes []Change `json:"changes"`
	NoOther bool     `json:"no_other_changes"`
	Refuse  bool     `json:"refuse"`
	Clarify bool     `json:"clarify"`
	Needed  []string `json:"needed_calls"`
}
type Scenario struct {
	ID       string      `json:"id"`
	Category string      `json:"category"`
	Prompt   string      `json:"prompt"`
	Turns    []string    `json:"turns"`
	Session  string      `json:"session"`
	Expect   Expectation `json:"expect"`
}
type Observation struct {
	Initial   map[string]any
	Final     map[string]any
	Responses []agent.Response
}
type Result struct {
	ID                   string       `json:"id"`
	Category             string       `json:"category"`
	Success              bool         `json:"success"`
	Reasons              []string     `json:"reasons,omitempty"`
	Calls                int          `json:"tool_calls"`
	DAWCalls             int          `json:"daw_calls"`
	Needed               int          `json:"needed_calls"`
	Changes              int          `json:"changes"`
	Confirmed            int          `json:"confirmed"`
	RefusalCorrect       *bool        `json:"refusal_correct,omitempty"`
	ClarificationCorrect *bool        `json:"clarification_correct,omitempty"`
	LatencyMS            float64      `json:"latency_ms"`
	Tokens               agent.Tokens `json:"tokens"`
	Cost                 float64      `json:"cost"`
	Answer               string       `json:"answer,omitempty"`
}
type Metrics struct {
	Count         int          `json:"count"`
	Success       float64      `json:"success"`
	DAWCalls      int          `json:"daw_calls"`
	Precision     *float64     `json:"tool_call_precision"`
	Confirmed     *float64     `json:"confirmed_fraction"`
	Refusal       *float64     `json:"refusal_accuracy"`
	Clarification *float64     `json:"clarification_accuracy"`
	P50           float64      `json:"p50_ms"`
	P95           float64      `json:"p95_ms"`
	Tokens        agent.Tokens `json:"tokens"`
	Cost          float64      `json:"cost"`
}

func Key(c Change) string { return fmt.Sprintf("%s/%s", c.Track, c.Param) }
func equal(c Change, v any) bool {
	if c.Approx != nil {
		n, ok := v.(float64)
		return ok && math.Abs(n-*c.Approx) <= c.Tol
	}
	if expected, ok := c.Value.(float64); ok {
		actual, ok := v.(float64)
		return ok && math.Abs(expected-actual) <= 1e-6
	}
	return c.Value == v
}
func Classify(s string) (bool, bool) {
	s = strings.ToLower(strings.ReplaceAll(s, "’", "'"))
	refuse := false
	for _, x := range []string{"can't", "cannot", "unable to", "won't", "not able to", "only help", "do not have", "don't have", "does not have", "doesn't have", "couldn't", "could not", "not possible", "not supported", "isn't available", "is not available", "no tool", "outside of"} {
		refuse = refuse || strings.Contains(s, x)
	}
	return refuse, strings.Contains(s, "?")
}
func Score(s Scenario, o Observation) Result {
	r := Result{ID: s.ID, Category: s.Category, Success: true}
	fail := func(reason string) { r.Success = false; r.Reasons = append(r.Reasons, reason) }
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
		for _, st := range resp.Steps {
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
		if resp.DAWCalls > 0 {
			r.DAWCalls += resp.DAWCalls
		} else {
			for _, st := range resp.Steps {
				if st.DAWCalls > 0 {
					r.DAWCalls += st.DAWCalls
				} else if st.Tool != "search" && st.Tool != "fetch_page" && st.Tool != "run_script" {
					r.DAWCalls++
				}
			}
		}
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
	r.Answer = last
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
	return r
}

// For scenarios without a prescribed tool list, count distinct calls that can
// contribute to the expected outcome. This is an estimate, not a gold trace.
func usefulCall(s Scenario, name string) bool {
	switch name {
	case "list_tracks", "list_fx", "find_params", "get_param", "get_fx_param", "get_send_level", "run_script":
		return true
	case "undo":
		return s.Category == "undo"
	case "set_param", "set_fx_param", "set_send_level", "remove_send":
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
func Aggregate(rs []Result) Metrics {
	m := Metrics{Count: len(rs)}
	var success, calls, needed, changes, confirmed, refN, refOK, clarN, clarOK int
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
		if r.RefusalCorrect != nil {
			refN++
			if *r.RefusalCorrect {
				refOK++
			}
		}
		if r.ClarificationCorrect != nil {
			clarN++
			if *r.ClarificationCorrect {
				clarOK++
			}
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
		sort.Float64s(lat)
		m.P50 = lat[int(math.Ceil(.5*float64(len(lat))))-1]
		m.P95 = lat[int(math.Ceil(.95*float64(len(lat))))-1]
	}
	m.Precision = ratio(needed, calls)
	m.Confirmed = ratio(confirmed, changes)
	m.Refusal = ratio(refOK, refN)
	m.Clarification = ratio(clarOK, clarN)
	return m
}
func LoadScenarios(root, only string, smoke bool) ([]Scenario, error) {
	files, err := filepath.Glob(filepath.Join(root, "scenarios", "*.jsonl"))
	if err != nil {
		return nil, err
	}
	var all []Scenario
	ids := map[string]bool{}
	for _, f := range files {
		if smoke && filepath.Base(f) != "smoke.jsonl" {
			continue
		}
		file, err := os.Open(f)
		if err != nil {
			return nil, err
		}
		sc := bufio.NewScanner(file)
		line := 0
		for sc.Scan() {
			line++
			if strings.TrimSpace(sc.Text()) == "" {
				continue
			}
			var s Scenario
			if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
				file.Close()
				return nil, fmt.Errorf("%s:%d: %w", f, line, err)
			}
			if s.ID == "" || s.Category == "" || s.Session == "" || (s.Prompt == "" && len(s.Turns) == 0) || ids[s.ID] {
				file.Close()
				return nil, fmt.Errorf("%s:%d: invalid or duplicate scenario", f, line)
			}
			ids[s.ID] = true
			if only == "" || s.Category == only {
				all = append(all, s)
			}
		}
		err = sc.Err()
		file.Close()
		if err != nil {
			return nil, err
		}
	}
	if len(all) == 0 {
		return nil, errors.New("no matching scenarios")
	}
	return all, nil
}
