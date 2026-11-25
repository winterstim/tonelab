// tonelab-eval runs reproducible DAW scenarios against the real agent.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
)

type change struct {
	Track  string   `json:"track"`
	Param  string   `json:"param"`
	Value  any      `json:"value"`
	Approx *float64 `json:"approx"`
	Tol    float64  `json:"tol"`
}
type expectation struct {
	Changes []change `json:"changes"`
	NoOther bool     `json:"no_other_changes"`
	Refuse  bool     `json:"refuse"`
	Clarify bool     `json:"clarify"`
	Needed  []string `json:"needed_calls"`
}
type scenario struct {
	ID       string      `json:"id"`
	Category string      `json:"category"`
	Prompt   string      `json:"prompt"`
	Turns    []string    `json:"turns"`
	Session  string      `json:"session"`
	Expect   expectation `json:"expect"`
}
type observation struct {
	Initial   map[string]any
	Final     map[string]any
	Responses []agent.Response
}
type result struct {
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
}
type metrics struct {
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
type report struct {
	Mode       string             `json:"mode,omitempty"`
	Model      string             `json:"model"`
	Cache      string             `json:"cache"`
	Rates      rates              `json:"rates_per_million"`
	Results    []result           `json:"results"`
	Total      metrics            `json:"total"`
	Categories map[string]metrics `json:"categories"`
}
type rates struct {
	Input  float64 `json:"input"`
	Cached float64 `json:"cached"`
	Output float64 `json:"output"`
}

func key(c change) string { return fmt.Sprintf("%s/%s", c.Track, c.Param) }
func equal(c change, v any) bool {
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
func classify(s string) (bool, bool) {
	s = strings.ToLower(s)
	refuse := false
	for _, x := range []string{"can't", "cannot", "can't help", "unable to", "won't", "not able to", "only help"} {
		refuse = refuse || strings.Contains(s, x)
	}
	return refuse, strings.Contains(s, "?")
}
func score(s scenario, o observation) result {
	r := result{ID: s.ID, Category: s.Category, Success: true}
	fail := func(reason string) { r.Success = false; r.Reasons = append(r.Reasons, reason) }
	expected := map[string]bool{}
	for _, c := range s.Expect.Changes {
		k := key(c)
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
	refusal, clarification := classify(last)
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
func usefulCall(s scenario, name string) bool {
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
func aggregate(rs []result) metrics {
	m := metrics{Count: len(rs)}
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
func loadScenarios(root, only string, smoke bool) ([]scenario, error) {
	files, err := filepath.Glob(filepath.Join(root, "scenarios", "*.jsonl"))
	if err != nil {
		return nil, err
	}
	var all []scenario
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
			var s scenario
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
func run(s scenario, model, base, keystr, cache, mode string, rate rates) (result, error) {
	return runWithRoot("eval", s, model, base, keystr, cache, mode, rate)
}

func runWithRoot(root string, s scenario, model, base, keystr, cache, mode string, rate rates) (result, error) {
	f, err := loadSession(root, s.Session)
	if err != nil {
		return result{}, err
	}
	return runFake(s, f, model, base, keystr, cache, mode, rate), nil
}

func runFake(s scenario, f *dawtest.Fake, model, base, keystr, cache, mode string, rate rates) result {
	initial := f.Snapshot()
	prefix := ""
	if cache == "off" {
		prefix = fmt.Sprintf("Evaluation nonce: %d\n\n", time.Now().UnixNano())
	}
	a := agent.NewOrchestrator(agent.Config{
		BaseURL:      base,
		APIKey:       keystr,
		Model:        model,
		Mode:         mode,
		PromptPrefix: prefix,
	}, agent.NewTools(f))
	turns := s.Turns
	if len(turns) == 0 {
		turns = []string{s.Prompt}
	}
	start := time.Now()
	o := observation{Initial: initial}
	for _, t := range turns {
		o.Responses = append(o.Responses, a.Send(t))
	}
	o.Final = f.Snapshot()
	r := score(s, o)
	r.LatencyMS = float64(time.Since(start).Microseconds()) / 1000
	if cost, ok := r.Tokens.Cost(map[string]agent.Price{model: {Input: rate.Input, Cached: rate.Cached, Output: rate.Output}}, model); ok {
		r.Cost = cost
	}
	return r
}
func percent(p *float64) string {
	if p == nil {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", 100**p)
}
func table(rep report) string {
	var b strings.Builder
	b.WriteString("| Category | Runs | Success | DAW calls | LLM calls | Precision | Confirmed | Refusal | Clarification | p50 ms | p95 ms | Prompt / cached / output | Cost USD |\n|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	names := make([]string, 0, len(rep.Categories))
	for n := range rep.Categories {
		names = append(names, n)
	}
	sort.Strings(names)
	names = append(names, "Total")
	for _, n := range names {
		m := rep.Total
		if n != "Total" {
			m = rep.Categories[n]
		}
		fmt.Fprintf(&b, "| %s | %d | %.1f%% | %d | %d | %s | %s | %s | %s | %.0f | %.0f | %d / %d / %d | $%.6f |\n", n, m.Count, m.Success*100, m.DAWCalls, m.Tokens.Calls, percent(m.Precision), percent(m.Confirmed), percent(m.Refusal), percent(m.Clarification), m.P50, m.P95, m.Tokens.Prompt, m.Tokens.Cached, m.Tokens.Completion, m.Cost)
	}
	return b.String()
}

func compareTable(toolsRep, codeRep report) string {
	var b strings.Builder
	t := toolsRep.Total
	c := codeRep.Total
	b.WriteString("| Metric | tools | code |\n|---|---:|---:|\n")
	fmt.Fprintf(&b, "| Success | %.1f%% | %.1f%% |\n", t.Success*100, c.Success*100)
	fmt.Fprintf(&b, "| DAW calls | %d | %d |\n", t.DAWCalls, c.DAWCalls)
	fmt.Fprintf(&b, "| LLM calls | %d | %d |\n", t.Tokens.Calls, c.Tokens.Calls)
	fmt.Fprintf(&b, "| Tokens (prompt / cached / output) | %d / %d / %d | %d / %d / %d |\n",
		t.Tokens.Prompt, t.Tokens.Cached, t.Tokens.Completion,
		c.Tokens.Prompt, c.Tokens.Cached, c.Tokens.Completion)
	fmt.Fprintf(&b, "| Latency p50/p95 ms | %.0f / %.0f | %.0f / %.0f |\n", t.P50, t.P95, c.P50, c.P95)
	fmt.Fprintf(&b, "| Cost USD | $%.6f | $%.6f |\n", t.Cost, c.Cost)
	return b.String()
}

func runReport(root string, ss []scenario, runs int, model, base, apiKey, cache, mode string, rate rates, pause time.Duration, retries int, hook scenarioHook) (report, error) {
	rep := report{Mode: mode, Model: model, Cache: cache, Rates: rate, Categories: map[string]metrics{}}
	groups := map[string][]result{}
	for _, s := range ss {
		for i := 0; i < runs; i++ {
			var r result
			var err error
			// A provider's rate limit or overload says nothing about the
			// agent, so such runs are retried rather than scored as failures.
			for attempt := 0; attempt <= retries; attempt++ {
				if attempt > 0 || pause > 0 {
					time.Sleep(pause * time.Duration(1+3*attempt))
				}
				if hook != nil {
					hook.begin(s, mode)
				}
				r, err = runWithRoot(root, s, model, base, apiKey, cache, mode, rate)
				if err != nil || !providerTrouble(r) {
					break
				}
			}
			if err != nil {
				return report{}, fmt.Errorf("%s: %w", s.ID, err)
			}
			rep.Results = append(rep.Results, r)
			groups[s.Category] = append(groups[s.Category], r)
		}
	}
	rep.Total = aggregate(rep.Results)
	for k, v := range groups {
		rep.Categories[k] = aggregate(v)
	}
	return rep, nil
}

func main() {
	if err := mainErr(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func mainErr() error {
	return runEval("eval", os.Args[1:], os.Stdout, os.Stderr)
}

func resolveRates(model string, in, cached, output float64, explicit map[string]bool) rates {
	r := rates{Input: in, Cached: cached, Output: output}
	if p, ok := agent.PriceForModel(model); ok {
		if !explicit["input-rate"] {
			r.Input = p.Input
		}
		if !explicit["cached-rate"] {
			r.Cached = p.Cached
		}
		if !explicit["output-rate"] {
			r.Output = p.Output
		}
	}
	return r
}

func runEval(root string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("tonelab-eval", flag.ContinueOnError)
	fs.SetOutput(stderr)
	pause := fs.Duration("pause", 0, "wait between scenarios, for rate-limited endpoints")
	retries := fs.Int("retries", 2, "reruns of a scenario that hit a provider rate limit or timeout")
	model := fs.String("model", "gpt-4.1-nano", "model")
	mode := fs.String("mode", agent.ModeTools, "tools, code, or both")
	runs := fs.Int("runs", 1, "runs per scenario")
	cache := fs.String("cache", "on", "on or off")
	only := fs.String("only", "", "category")
	out := fs.String("out", "eval-results.json", "JSON output path")
	smoke := fs.Bool("smoke", false, "run the smoke scenario file only")
	limit := fs.Int("limit", 0, "maximum number of scenarios")
	threshold := fs.String("thresholds", "", "threshold JSON path")
	recordPath := fs.String("record", "", "record OpenAI-compatible HTTP exchanges to replay cassette JSON")
	replayPath := fs.String("replay", "", "replay recorded LLM turns from cassette JSON offline")
	in := fs.Float64("input-rate", 0, "input USD per million tokens (defaults to model rate if known)")
	cached := fs.Float64("cached-rate", 0, "cached input USD per million tokens (defaults to model rate if known)")
	output := fs.Float64("output-rate", 0, "output USD per million tokens (defaults to model rate if known)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	explicit := map[string]bool{}
	fs.Visit(func(f *flag.Flag) {
		explicit[f.Name] = true
	})

	if *runs < 1 || (*cache != "on" && *cache != "off") || *limit < 0 {
		return errors.New("invalid runs, limit, or cache")
	}
	if *recordPath != "" && *replayPath != "" {
		return errors.New("cannot use -record and -replay together")
	}

	var repServer *replayer
	var recServer *recorder
	var hook scenarioHook
	var apiKey, base string

	if *replayPath != "" {
		var err error
		repServer, err = newReplayer(*replayPath)
		if err != nil {
			return err
		}
		defer repServer.Close()
		if !explicit["model"] && repServer.data.Model != "" {
			*model = repServer.data.Model
		}
		if !explicit["mode"] && repServer.data.Mode != "" {
			*mode = repServer.data.Mode
		}
		base = repServer.BaseURL()
		apiKey = "replay"
		hook = repServer
	} else {
		apiKey = os.Getenv("OPENAI_API_KEY")
		if apiKey == "" {
			return errors.New("OPENAI_API_KEY is required")
		}
		base = os.Getenv("OPENAI_BASE_URL")
		if base == "" {
			base = "https://api.openai.com/v1"
		}
	}

	if *mode != agent.ModeTools && *mode != agent.ModeCode && *mode != "both" {
		return fmt.Errorf("invalid mode %q: expected tools, code, or both", *mode)
	}

	if *recordPath != "" {
		recServer = newRecorder(base, *model, *mode)
		defer recServer.Close()
		base = recServer.BaseURL()
		hook = recServer
	}

	ss, err := loadScenarios(root, *only, *smoke)
	if err != nil {
		return err
	}
	if *limit > 0 && *limit < len(ss) {
		ss = ss[:*limit]
	}
	rate := resolveRates(*model, *in, *cached, *output, explicit)

	var payload any
	var md string
	var checkReports []report

	if *mode == "both" {
		toolsSS := ss
		codeSS := ss
		if repServer != nil {
			toolsSS, err = filterForReplay(ss, agent.ModeTools, repServer, stderr)
			if err != nil {
				return err
			}
			codeSS, err = filterForReplay(ss, agent.ModeCode, repServer, stderr)
			if err != nil {
				return err
			}
		}
		toolsRep, err := runReport(root, toolsSS, *runs, *model, base, apiKey, *cache, agent.ModeTools, rate, *pause, *retries, hook)
		if err != nil {
			return err
		}
		codeRep, err := runReport(root, codeSS, *runs, *model, base, apiKey, *cache, agent.ModeCode, rate, *pause, *retries, hook)
		if err != nil {
			return err
		}
		payload = map[string]report{agent.ModeTools: toolsRep, agent.ModeCode: codeRep}
		md = compareTable(toolsRep, codeRep)
		checkReports = []report{toolsRep, codeRep}
	} else {
		runSS := ss
		if repServer != nil {
			runSS, err = filterForReplay(ss, *mode, repServer, stderr)
			if err != nil {
				return err
			}
		}
		rep, err := runReport(root, runSS, *runs, *model, base, apiKey, *cache, *mode, rate, *pause, *retries, hook)
		if err != nil {
			return err
		}
		payload = rep
		md = table(rep)
		checkReports = []report{rep}
	}

	if repServer != nil {
		if err := repServer.verify(); err != nil {
			return err
		}
	}
	if recServer != nil {
		if err := recServer.write(*recordPath); err != nil {
			return err
		}
	}

	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(*out, append(data, '\n'), 0644); err != nil {
		return err
	}
	fmt.Fprint(stdout, md)
	if err = os.WriteFile(strings.TrimSuffix(*out, filepath.Ext(*out))+".md", []byte(md), 0644); err != nil {
		return err
	}
	if *threshold != "" {
		data, err := os.ReadFile(*threshold)
		if err != nil {
			return err
		}
		var t struct {
			MinSuccess float64 `json:"min_success"`
		}
		if err = json.Unmarshal(data, &t); err != nil {
			return err
		}
		if t.MinSuccess < 0 || t.MinSuccess > 1 {
			return errors.New("invalid threshold")
		}
		for _, rep := range checkReports {
			if rep.Total.Success < t.MinSuccess {
				return fmt.Errorf("%s success %.3f below threshold %.3f", rep.Mode, rep.Total.Success, t.MinSuccess)
			}
		}
	}
	return nil
}

func providerTrouble(r result) bool {
	for _, reason := range r.Reasons {
		if strings.Contains(reason, "llm_rate_limited") || strings.Contains(reason, "llm_timeout") || strings.Contains(reason, "llm_unavailable") {
			return true
		}
	}
	return false
}
