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

func quote(v any) string { b, _ := json.Marshal(v); return string(b) }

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
		return out, errors.New("Codex did not return a final message")
	}
	return out, nil
}

func evaluate(s evalcore.Scenario, followup clarification, binary, root, model, mode string, timeout time.Duration) (evalcore.Result, []evalfixture.DemoCall, string, error) {
	dir, err := os.MkdirTemp("", "tonelab-hosteval-*")
	if err != nil {
		return evalcore.Result{}, nil, "", err
	}
	defer os.RemoveAll(dir)
	name := s.Session
	if filepath.Ext(name) == "" {
		name += ".json"
	}
	if filepath.Base(name) != name {
		return evalcore.Result{}, nil, "", errors.New("invalid session name")
	}
	fixture := filepath.Join(root, "eval", "sessions", name)
	stateFile := filepath.Join(dir, "state.json")
	config := []string{"--skip-git-repo-check", "-m", model, "-s", "read-only", "-c", "approval_policy=\"never\"", "--json",
		"-c", "mcp_servers.tonelab.command=" + quote(binary),
		"-c", "mcp_servers.tonelab.args=" + quote([]string{"-demo", "-demo-session", fixture, "-demo-state-out", stateFile, fmt.Sprintf("-demo-scripts=%t", mode == "code")}),
		"-c", "mcp_servers.tonelab.required=true", "-c", `mcp_servers.tonelab.default_tools_approval_mode="approve"`,
		// Only Tonelab's tools: without this Codex sometimes reached for
		// computer use or a browser, which the read-only sandbox denies.
		"--disable", "computer_use", "--disable", "browser_use", "--disable", "apps", "--disable", "plugins"}
	turns := s.Turns
	if len(turns) == 0 {
		turns = []string{s.Prompt}
	}
	phaseTwo := s.Expect.Clarify && followup.Reply != "" && followup.After != nil
	if phaseTwo {
		turns = append(append([]string(nil), turns...), followup.Reply)
	}
	phaseOneOK := true
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	start := time.Now()
	var prior, answer string
	var calls []evalfixture.DemoCall
	var obs evalcore.Observation
	for i, prompt := range turns {
		args := append([]string{"exec"}, config...)
		if i > 0 && prior == "" {
			return evalcore.Result{}, calls, answer, errors.New("missing thread ID for follow-up")
		}
		if prior != "" {
			args = append(args, "resume", prior)
		}
		cmd := exec.CommandContext(ctx, "codex", append(args, prompt)...)
		cmd.Dir = dir
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		data, err := cmd.Output()
		if ctx.Err() != nil {
			return evalcore.Result{}, calls, answer, ctx.Err()
		}
		if err != nil {
			return evalcore.Result{}, calls, answer, fmt.Errorf("Codex: %w: %s", err, strings.TrimSpace(stderr.String()))
		}
		ev, err := parseEvents(data)
		if err != nil {
			return evalcore.Result{}, calls, answer, err
		}
		if ev.thread != "" {
			prior = ev.thread
		}
		answer = ev.answer
		data, err = os.ReadFile(stateFile)
		if err != nil {
			return evalcore.Result{}, calls, answer, err
		}
		var state evalfixture.DemoState
		if err = json.Unmarshal(data, &state); err != nil {
			return evalcore.Result{}, calls, answer, err
		}
		if i == 0 {
			obs.Initial = state.Initial
		}
		obs.Final = state.Final
		calls = state.Calls
		if s.Expect.Clarify && (!phaseTwo || i == len(turns)-2) {
			_, question := evalcore.Classify(answer)
			phaseOneOK = question && !madeMutation(calls)
			if !phaseOneOK {
				phaseTwo = false
				break
			}
		}
	}
	resp := agent.Response{Message: answer}
	for _, call := range calls {
		if call.Step.Tool == "run_script" {
			data, _ := json.Marshal(call.Result.Value)
			var script struct {
				DAWCalls int            `json:"daw_calls"`
				Changes  []agent.Change `json:"changes"`
			}
			if json.Unmarshal(data, &script) == nil {
				call.Step.DAWCalls = script.DAWCalls
				resp.Changed = append(resp.Changed, script.Changes...)
			}
		}
		body, _ := json.Marshal(call.Result)
		call.Step.Outcome = string(body)
		resp.Steps = append(resp.Steps, call.Step)
		if value, ok := call.Result.Value.(map[string]any); ok && value["requested"] != nil {
			confirmed := value["confirmed"]
			if confirmed == "unverified" || (confirmed == false && (call.Step.Tool == "play" || call.Step.Tool == "stop" || call.Step.Tool == "undo")) {
				confirmed = nil
			}
			resp.Changed = append(resp.Changed, agent.Change{Confirmed: confirmed})
		}
	}
	obs.Responses = []agent.Response{resp}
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
	result.LatencyMS = float64(time.Since(start).Microseconds()) / 1000
	return result, calls, answer, nil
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
	kept := scenarios[:0]
	for _, s := range scenarios {
		if !s.OffTopic && (!s.CodeOnly || *mode == "code") && (!s.ToolsOnly || *mode != "code") {
			kept = append(kept, s)
		}
	}
	if skipped := len(scenarios) - len(kept); skipped > 0 {
		fmt.Fprintf(os.Stderr, "skipping %d scenarios outside the selected host mode or scope\n", skipped)
	}
	scenarios = kept
	if *limit > 0 && *limit < len(scenarios) {
		scenarios = scenarios[:*limit]
	}
	var rows []map[string]any
	groups := map[string][]evalcore.Result{}
	var total []evalcore.Result
	var failures []evalcore.FailureReport
	consecutive := 0
	for i, s := range scenarios {
		if i > 0 {
			time.Sleep(*pause)
		}
		started := time.Now()
		result, calls, answer, err := evaluate(s, clarifications[s.ID], filepath.Join(root, "bin", "tonelab-mcp"), root, *model, *mode, *timeout)
		row := map[string]any{"id": s.ID, "category": s.Category, "tool_trace": calls, "final_message": answer, "host": host}
		if err != nil {
			consecutive++
			row["infrastructure_error"] = err.Error()
			row["latency_ms"] = float64(time.Since(started).Microseconds()) / 1000
			fmt.Fprintf(os.Stderr, "%s: %v\n", s.ID, err)
		} else {
			consecutive = 0
			for k, v := range object(result) {
				if k != "tool_trace" && k != "model_messages" {
					row[k] = v
				}
			}
			refused, clarified := evalcore.Classify(answer)
			row["refused"], row["asked_question"] = refused, clarified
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
	data, err := json.MarshalIndent(map[string]any{"host": host, "model": *model, "mode": *mode, "results": rows, "categories": categories, "total": object(evalcore.Aggregate(total))}, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(*output, append(data, '\n'), 0600); err != nil {
		return err
	}
	if err = os.WriteFile(strings.TrimSuffix(*output, filepath.Ext(*output))+".md", []byte(table.String()), 0600); err != nil {
		return err
	}
	if err := evalcore.WriteFailures(*output, failures); err != nil {
		return err
	}
	fmt.Print(table.String())
	if consecutive == 5 {
		return errors.New("stopped after five consecutive infrastructure failures")
	}
	if len(total) == 0 {
		return errors.New("no scenarios completed")
	}
	return nil
}
func object(value any) map[string]any {
	data, _ := json.Marshal(value)
	var obj map[string]any
	_ = json.Unmarshal(data, &obj)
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
