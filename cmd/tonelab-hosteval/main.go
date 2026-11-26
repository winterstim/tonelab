package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/evalcore"
	"github.com/winterstim/tonelab/internal/evalfixture"
)

const host = "Codex CLI"

func quote(v any) string {
	body, err := json.Marshal(v)
	if err != nil {
		panic(err) // Callers supply only strings and slices of strings.
	}
	return string(body)
}

type events struct{ thread, answer string }

func parseEvents(data []byte) (events, error) {
	var out events
	scan := bufio.NewScanner(bytes.NewReader(data))
	scan.Buffer(make([]byte, 4096), 8<<20)
	for scan.Scan() {
		var event struct {
			Type    string
			Thread  string `json:"thread_id"`
			Message string
			Error   struct{ Message string }
			Item    struct{ Type, Text string }
		}
		if err := json.Unmarshal(scan.Bytes(), &event); err != nil {
			return out, err
		}
		switch event.Type {
		case "thread.started":
			out.thread = event.Thread
		case "item.completed":
			if event.Item.Type == "agent_message" {
				out.answer = event.Item.Text
			}
		case "turn.failed", "error":
			return out, fmt.Errorf("%s: %s%s", event.Type, event.Message, event.Error.Message)
		}
	}
	if err := scan.Err(); err != nil {
		return out, err
	}
	if out.answer == "" {
		return out, errors.New("missing Codex final message")
	}
	return out, nil
}

func evaluate(s evalcore.Scenario, followup clarification, binary, root, model, mode string, timeout time.Duration) (evalcore.Result, []evalfixture.DemoCall, string, error) {
	dir, err := os.MkdirTemp("", "tonelab-hosteval-*")
	if err != nil {
		return evalcore.Result{}, nil, "", err
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}()
	name := s.Session
	if filepath.Ext(name) == "" {
		name += ".json"
	}
	if filepath.Base(name) != name {
		return evalcore.Result{}, nil, "", errors.New("invalid session name")
	}
	fixture := filepath.Join(root, "eval", "sessions", name)
	stateFile := filepath.Join(dir, "state.json")
	config := []string{
		"--skip-git-repo-check", "-m", model, "-s", "read-only", "-c", "approval_policy=\"never\"", "--json",
		"-c", "mcp_servers.tonelab.command=" + quote(binary),
		"-c", "mcp_servers.tonelab.args=" + quote([]string{"-demo", "-demo-session", fixture, "-demo-state-out", stateFile, fmt.Sprintf("-demo-scripts=%t", mode == "code")}),
		"-c", "mcp_servers.tonelab.required=true", "-c", `mcp_servers.tonelab.default_tools_approval_mode="approve"`,
		// Only Tonelab's tools: without this Codex sometimes reached for
		// computer use or a browser, which the read-only sandbox denies.
		"--disable", "computer_use", "--disable", "browser_use", "--disable", "apps", "--disable", "plugins",
	}
	turns, phaseTwo := prepareHostTurns(s, followup)

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	start := time.Now()
	obs, calls, answer, phaseOneOK, err := observeHostTurns(ctx, dir, config, stateFile, turns, s.Expect.Clarify, phaseTwo)
	if err != nil {
		return evalcore.Result{}, calls, answer, err
	}
	phaseTwo = phaseTwo && phaseOneOK
	resp, err := hostResponse(answer, calls)
	if err != nil {
		return evalcore.Result{}, calls, answer, err
	}
	obs.Responses = []agent.Response{resp}
	result := scoreHostScenario(s, followup, obs, phaseOneOK, phaseTwo)
	result.LatencyMS = float64(time.Since(start).Microseconds()) / 1000
	return result, calls, answer, nil
}

func prepareHostTurns(s evalcore.Scenario, followup clarification) ([]string, bool) {
	turns := s.Turns
	if len(turns) == 0 {
		turns = []string{s.Prompt}
	}
	phaseTwo := s.Expect.Clarify && followup.Reply != "" && followup.After != nil
	if phaseTwo {
		turns = append(append([]string(nil), turns...), followup.Reply)
	}
	return turns, phaseTwo
}

func observeHostTurns(ctx context.Context, dir string, config []string, stateFile string, turns []string, clarify, phaseTwo bool) (evalcore.Observation, []evalfixture.DemoCall, string, bool, error) {
	var prior, answer string
	var calls []evalfixture.DemoCall
	var obs evalcore.Observation
	for i, prompt := range turns {
		if i > 0 && prior == "" {
			return obs, calls, answer, true, errors.New("missing thread ID for follow-up")
		}
		ev, err := executeHostTurn(ctx, dir, config, prior, prompt)
		if err != nil {
			return obs, calls, answer, true, err
		}
		if ev.thread != "" {
			prior = ev.thread
		}
		answer = ev.answer
		state, err := readDemoState(stateFile)
		if err != nil {
			return obs, calls, answer, true, err
		}
		if i == 0 {
			obs.Initial = state.Initial
		}
		obs.Final = state.Final
		calls = state.Calls
		if !acceptHostTurn(i, len(turns), clarify, phaseTwo, answer, calls) {
			return obs, calls, answer, false, nil
		}
	}
	return obs, calls, answer, true, nil
}

func acceptHostTurn(index, count int, clarify, phaseTwo bool, answer string, calls []evalfixture.DemoCall) bool {
	if !clarify || (phaseTwo && index != count-2) {
		return true
	}
	_, question := evalcore.Classify(answer)
	return question && !madeMutation(calls)
}

func scoreHostScenario(s evalcore.Scenario, followup clarification, obs evalcore.Observation, phaseOneOK, phaseTwo bool) evalcore.Result {
	scored := s
	if phaseTwo {
		scored.Expect = *followup.After
	}
	result := evalcore.Score(scored, obs)
	if s.Expect.Clarify {
		result.ClarificationCorrect = &phaseOneOK
		if !phaseOneOK {
			result.Success = false
			result.Reasons = append(result.Reasons, "phase one requires a question and zero mutating calls")
		}
	}
	return result
}

func hostResponse(answer string, calls []evalfixture.DemoCall) (agent.Response, error) {
	resp := agent.Response{Message: answer}
	for _, call := range calls {
		if call.Step.Tool == "run_script" {
			data, err := json.Marshal(call.Result.Value)
			if err != nil {
				return resp, err
			}
			var script struct {
				DAWCalls int            `json:"daw_calls"`
				Changes  []agent.Change `json:"changes"`
			}
			if json.Unmarshal(data, &script) == nil {
				call.Step.DAWCalls = script.DAWCalls
				resp.Changed = append(resp.Changed, script.Changes...)
			}
		}
		body, err := json.Marshal(call.Result)
		if err != nil {
			return resp, err
		}
		call.Step.Outcome = string(body)
		resp.Steps = append(resp.Steps, call.Step)
		appendHostConfirmation(&resp, call)
	}
	return resp, nil
}

func appendHostConfirmation(resp *agent.Response, call evalfixture.DemoCall) {
	if value, ok := call.Result.Value.(map[string]any); ok && value["requested"] != nil {
		confirmed := value["confirmed"]
		if confirmed == "unverified" || (confirmed == false && (call.Step.Tool == "play" || call.Step.Tool == "stop" || call.Step.Tool == "undo")) {
			confirmed = nil
		}
		resp.Changed = append(resp.Changed, agent.Change{Confirmed: confirmed})
	}
}

func readDemoState(path string) (evalfixture.DemoState, error) {
	var state evalfixture.DemoState
	data, err := os.ReadFile(path) // #nosec G304 -- The demo writes this state file inside the eval temp directory.
	if err != nil {
		return state, err
	}
	err = json.Unmarshal(data, &state)
	return state, err
}

func executeHostTurn(ctx context.Context, dir string, config []string, prior, prompt string) (events, error) {
	args := append([]string{"exec"}, config...)
	if prior != "" {
		args = append(args, "resume", prior)
	}
	cmd := exec.CommandContext(ctx, "codex", append(args, prompt)...) // #nosec G204 -- The executable is fixed and the prompt is passed as one argument without a shell.
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return events{}, ctx.Err()
	}
	if err != nil {
		return events{}, fmt.Errorf("running Codex: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return parseEvents(data)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	model := flag.String("model", "gpt-6-luna", "Codex model")
	only := flag.String("only", "", "scenario category")
	limit := flag.Int("limit", 0, "maximum scenarios")
	output := flag.String("out", "host-eval-results.json", "JSON output path")
	mode := flag.String("mode", "tools", "tools or code")
	pause := flag.Duration("pause", 0, "delay between scenarios")
	timeout := flag.Duration("timeout", 180*time.Second, "timeout per scenario")
	flag.Parse()
	if *limit < 0 || *pause < 0 || *timeout <= 0 || (*mode != "tools" && *mode != "code") {
		return errors.New("invalid limit, pause, timeout or mode")
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	clarifications, err := loadClarifications(root)
	if err != nil {
		return err
	}
	scenarios, err := evalcore.LoadScenarios(filepath.Join(root, "eval"), *only, false)
	if err != nil {
		return err
	}
	scenarios = hostScenarios(scenarios, *mode, *limit)
	rows, groups, total, failures, consecutive := collectHostResults(scenarios, clarifications, root, *model, *mode, *pause, *timeout)

	categories, table := hostReportTable(groups, total)
	data, err := json.MarshalIndent(map[string]any{"host": host, "model": *model, "mode": *mode, "results": rows, "categories": categories, "total": object(evalcore.Aggregate(total))}, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(*output, append(data, '\n'), 0o600); err != nil {
		return err
	}
	if err = os.WriteFile(strings.TrimSuffix(*output, filepath.Ext(*output))+".md", []byte(table), 0o600); err != nil {
		return err
	}
	if err := evalcore.WriteFailures(*output, failures); err != nil {
		return err
	}
	fmt.Print(table)
	if consecutive == 5 {
		return errors.New("stopped after five consecutive infrastructure failures")
	}
	if len(total) == 0 {
		return errors.New("no scenarios completed")
	}
	return nil
}

func hostScenarios(scenarios []evalcore.Scenario, mode string, limit int) []evalcore.Scenario {
	kept := scenarios[:0]
	for _, s := range scenarios {
		if !s.OffTopic && (!s.CodeOnly || mode == "code") && (!s.ToolsOnly || mode != "code") {
			kept = append(kept, s)
		}
	}
	if skipped := len(scenarios) - len(kept); skipped > 0 {
		fmt.Fprintf(os.Stderr, "skipping %d scenarios outside the selected host mode or scope\n", skipped)
	}
	scenarios = kept
	if limit > 0 && limit < len(scenarios) {
		scenarios = scenarios[:limit]
	}
	return scenarios
}

func collectHostResults(scenarios []evalcore.Scenario, clarifications map[string]clarification, root, model, mode string, pause, timeout time.Duration) ([]map[string]any, map[string][]evalcore.Result, []evalcore.Result, []evalcore.FailureReport, int) {
	var rows []map[string]any
	groups := map[string][]evalcore.Result{}
	var total []evalcore.Result
	var failures []evalcore.FailureReport
	consecutive := 0
	for i, s := range scenarios {
		if i > 0 {
			time.Sleep(pause)
		}
		started := time.Now()
		result, calls, answer, err := evaluate(s, clarifications[s.ID], filepath.Join(root, "bin", "tonelab-mcp"), root, model, mode, timeout)
		row := map[string]any{"id": s.ID, "category": s.Category, "tool_trace": calls, "final_message": answer, "host": host}
		if err != nil {
			consecutive++
			row["infrastructure_error"] = err.Error()
			row["latency_ms"] = float64(time.Since(started).Microseconds()) / 1000
			fmt.Fprintf(os.Stderr, "%s: %v\n", s.ID, err)
		} else {
			consecutive = 0
			addHostResult(row, result, answer)
			groups[s.Category] = append(groups[s.Category], result)
			total = append(total, result)
		}
		reasons := result.Reasons
		if err != nil {
			reasons = []string{err.Error()}
		}
		passed := err == nil && result.Success
		fmt.Fprintf(os.Stderr, "%s %s calls=%d latency=%.0f ms\n", s.ID, map[bool]string{true: "pass", false: "fail"}[passed], len(calls), float64(time.Since(started).Microseconds())/1000)
		if !passed {
			failures = append(failures, evalcore.FailureReport{Scenario: s, Reasons: reasons, Answer: answer, Calls: calls})
		}
		rows = append(rows, row)
		if consecutive == 5 {
			break
		}
	}
	return rows, groups, total, failures, consecutive
}

func addHostResult(row map[string]any, result evalcore.Result, answer string) {
	for k, v := range object(result) {
		if k != "tool_trace" && k != "model_messages" {
			row[k] = v
		}
	}
	refused, clarified := evalcore.Classify(answer)
	row["refused"], row["asked_question"] = refused, clarified
}

func hostReportTable(groups map[string][]evalcore.Result, total []evalcore.Result) (map[string]any, string) {
	categories := map[string]any{}
	names := make([]string, 0, len(groups))
	for n, rs := range groups {
		categories[n] = object(evalcore.Aggregate(rs))
		names = append(names, n)
	}
	sort.Strings(names)
	var table strings.Builder
	table.WriteString("| Host | Category | Runs | Success | DAW calls | Precision | Confirmed | Refusal | Clarification | p50 ms | p95 ms |\n|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, name := range append(names, "Total") {
		rs := groups[name]
		if name == "Total" {
			rs = total
		}
		m := evalcore.Aggregate(rs)
		fmt.Fprintf(&table, "| %s | %s | %d | %.1f%% | %d | %s | %s | %s | %s | %.0f | %.0f |\n", host, name, m.Count, 100*m.Success, m.DAWCalls, pct(m.Precision), pct(m.Confirmed), pct(m.Refusal), pct(m.Clarification), m.P50, m.P95)
	}
	return categories, table.String()
}

func object(value any) map[string]any {
	data, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil
	}
	delete(obj, "tokens")
	delete(obj, "cost")
	return obj
}

func pct(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", 100**v)
}
