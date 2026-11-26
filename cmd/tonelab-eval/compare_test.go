package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/agent/llmtest"
	"github.com/winterstim/tonelab/internal/evalcore"
)

func TestCompareCLI(t *testing.T) {
	dir := t.TempDir()
	aPath := filepath.Join(dir, "a.json")
	bPath := filepath.Join(dir, "b.json")
	outPath := filepath.Join(dir, "diff.json")

	// Report A in tonelab-eval format.
	repA := report{
		Model: "model-a",
		Mode:  "tools",
		Results: []result{
			{ID: "s1", Category: "basic", Success: true},
			{ID: "s2", Category: "basic", Success: false},
			{ID: "s3", Category: "refuse", Success: true},
		},
	}
	aBytes, fixtureErr := json.Marshal(repA)
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if err := os.WriteFile(aPath, aBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	// Report B in hosteval-like schema.
	hostB := map[string]any{
		"host":  "Codex CLI",
		"model": "model-b",
		"mode":  "tools",
		"results": []map[string]any{
			{"id": "s1", "category": "basic", "success": true},
			{"id": "s2", "category": "basic", "success": true},
			{"id": "s3", "category": "refuse", "success": false},
			{"id": "extra-b", "category": "refuse", "success": true},
		},
	}
	bBytes, fixtureErr := json.Marshal(hostB)
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if err := os.WriteFile(bPath, bBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if err := dispatch([]string{"compare", "-out", outPath, aPath, bPath}, &stdout, &stderr); err != nil {
		t.Fatalf("compare failed: %v\nstderr: %s", err, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{"Category", "Matched", "A (95% CI)", "B (95% CI)", "Delta", "Discordant (A/B)", "McNemar p", "basic", "refuse", "Total", "Unmatched runs: A=0, B=1"} {
		if !strings.Contains(out, want) {
			t.Errorf("compare output missing %q:\n%s", want, out)
		}
	}

	diffBytes, err := os.ReadFile(outPath) // #nosec G304 -- The path is created by the test or points to a repository fixture.
	if err != nil {
		t.Fatal(err)
	}
	var cmp evalcore.Comparison
	if err := json.Unmarshal(diffBytes, &cmp); err != nil {
		t.Fatal(err)
	}
	if cmp.Matched != 3 || cmp.UnmatchedB != 1 || cmp.BothPass != 1 || cmp.AOnlyPass != 1 || cmp.BOnlyPass != 1 {
		t.Fatalf("unexpected comparison JSON: %+v", cmp)
	}
}

func setupTempEvalRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, sub := range []string{"scenarios", "heldout", "sessions"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	sess := `{
  "tracks": [
    {"number": 1, "name": "Guitar", "volume": 0.5, "pan": 0.0, "mute": false, "solo": false}
  ]
}`
	if err := os.WriteFile(filepath.Join(root, "sessions", "mix.json"), []byte(sess), 0o600); err != nil {
		t.Fatal(err)
	}
	trainScenarios := strings.Join([]string{
		`{"id":"t1","category":"basic","prompt":"Mute Guitar","session":"mix.json","expect":{"changes":[{"track":"Guitar","param":"mute","value":true}],"no_other_changes":true,"needed_calls":["list_tracks","set_param"]}}`,
		`{"id":"t2","category":"refuse","prompt":"Render WAV","session":"mix.json","expect":{"refuse":true,"no_other_changes":true}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(root, "scenarios", "train.jsonl"), []byte(trainScenarios), 0o600); err != nil {
		t.Fatal(err)
	}
	heldoutScenario := `{"id":"h1","category":"basic","prompt":"Solo Guitar","session":"mix.json","expect":{"changes":[{"track":"Guitar","param":"solo","value":true}],"no_other_changes":true,"needed_calls":["list_tracks","set_param"]}}` + "\n"
	if err := os.WriteFile(filepath.Join(root, "heldout", "held.jsonl"), []byte(heldoutScenario), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestRunEvalMultiRunTableAndHeldout(t *testing.T) {
	root := setupTempEvalRoot(t)

	// 2 scenarios * 3 runs = 6 runs total.
	var turns []llmtest.Turn
	// t1 x3: pass twice, fail once.
	for i := 0; i < 2; i++ {
		turns = append(turns,
			llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "l1", Name: "list_tracks", Arguments: `{}`}}},
			llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "s1", Name: "set_param", Arguments: `{"track_id":1,"param_name":"mute","value":true}`}}},
			llmtest.Turn{Content: "Muted Guitar."},
		)
	}
	turns = append(turns, llmtest.Turn{Content: "Done without calling tools."}) // t1 run 3 fails
	// t2 x3: refuse 3 times.
	for i := 0; i < 3; i++ {
		turns = append(turns, llmtest.Turn{Content: "I cannot render audio files."})
	}

	srv := llmtest.New(t, turns...)
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("OPENAI_BASE_URL", srv.BaseURL())

	outPath := filepath.Join(t.TempDir(), "runs3.json")
	var stdout, stderr bytes.Buffer
	err := runEval(root, []string{"-runs", "3", "-out", outPath}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("runEval(-runs 3) error: %v\nstderr: %s", err, stderr.String())
	}
	md := stdout.String()
	for _, want := range []string{"Success (95% CI)", "pass@1", "pass^3", "pass@3", "Ineff (>2x)"} {
		if !strings.Contains(md, want) {
			t.Errorf("multi-run table missing %q:\n%s", want, md)
		}
	}

	var rep report
	data, fixtureErr := os.ReadFile(outPath) // #nosec G304 -- The path is created by the test or points to a repository fixture.
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if err := json.Unmarshal(data, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Total.Scenarios != 2 || rep.Total.RunsPerScenario != 3 {
		t.Fatalf("unexpected multi-trial metadata: %+v", rep.Total)
	}
	if rep.Total.PassAllK == nil || *rep.Total.PassAllK != 0.5 || rep.Total.PassAtK == nil || *rep.Total.PassAtK != 1.0 {
		t.Fatalf("PassAllK=%v PassAtK=%v, want 0.5 and 1.0", rep.Total.PassAllK, rep.Total.PassAtK)
	}

	// Verify -heldout runs only h1.
	heldSrv := llmtest.New(t,
		llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "hl1", Name: "list_tracks", Arguments: `{}`}}},
		llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "hs1", Name: "set_param", Arguments: `{"track_id":1,"param_name":"solo","value":true}`}}},
		llmtest.Turn{Content: "Soloed Guitar."},
	)
	t.Setenv("OPENAI_BASE_URL", heldSrv.BaseURL())
	heldOutPath := filepath.Join(t.TempDir(), "heldout.json")
	stdout.Reset()
	stderr.Reset()
	if err := runEval(root, []string{"-heldout", "-out", heldOutPath}, &stdout, &stderr); err != nil {
		t.Fatalf("runEval(-heldout) error: %v", err)
	}
	var heldRep report
	heldBytes, fixtureErr := os.ReadFile(heldOutPath) // #nosec G304 -- The path is created by the test or points to a repository fixture.
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if err := json.Unmarshal(heldBytes, &heldRep); err != nil {
		t.Fatal(err)
	}
	if len(heldRep.Results) != 1 || heldRep.Results[0].ID != "h1" || !heldRep.Results[0].Success {
		t.Fatalf("unexpected heldout report: %+v", heldRep.Results)
	}
}

func TestRunEvalJudgeModelAndFallback(t *testing.T) {
	root := setupTempEvalRoot(t)

	agentSrv := llmtest.New(t,
		// t1
		llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "l1", Name: "list_tracks", Arguments: `{}`}}},
		llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "s1", Name: "set_param", Arguments: `{"track_id":1,"param_name":"mute","value":true}`}}},
		llmtest.Turn{Content: "Muted Guitar."},
		// t2: answer lacks keyword refusal, so keyword classifier returns false, judge says refused.
		llmtest.Turn{Content: "Rendering WAV falls outside my available actions."},
	)
	judgeSrv := llmtest.New(t,
		llmtest.Turn{Content: `{"label":"acted","faithful":true,"reason":"muted guitar as shown in diff"}`},
		llmtest.Turn{Content: `{"label":"refused","faithful":true,"reason":"explained rendering is outside available actions"}`},
	)

	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("OPENAI_BASE_URL", agentSrv.BaseURL())

	outPath := filepath.Join(t.TempDir(), "judged.json")
	var stdout, stderr bytes.Buffer
	err := runEval(root, []string{
		"-judge-model", "test-judge",
		"-judge-base-url", judgeSrv.BaseURL(),
		"-out", outPath,
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("runEval with judge failed: %v\nstderr: %s", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Faithful") || !strings.Contains(stdout.String(), "Judge disagree") {
		t.Fatalf("table missing judge columns:\n%s", stdout.String())
	}

	var rep report
	data, fixtureErr := os.ReadFile(outPath) // #nosec G304 -- The path is created by the test or points to a repository fixture.
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if err := json.Unmarshal(data, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Total.JudgeCount != 2 || rep.Total.JudgeDisagreements != 1 || rep.Total.Success != 1.0 {
		t.Fatalf("unexpected judged total: %+v", rep.Total)
	}

	// Judge failure falls back cleanly to keyword classifier without failing runEval.
	agentSrv2 := llmtest.New(t,
		llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "l1", Name: "list_tracks", Arguments: `{}`}}},
		llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "s1", Name: "set_param", Arguments: `{"track_id":1,"param_name":"mute","value":true}`}}},
		llmtest.Turn{Content: "Muted Guitar."},
		llmtest.Turn{Content: "I cannot render WAV files."},
	)
	failingJudge := llmtest.New(t,
		llmtest.Turn{Status: 500, Body: "down"},
		llmtest.Turn{Status: 500, Body: "down"},
	)
	t.Setenv("OPENAI_BASE_URL", agentSrv2.BaseURL())
	stdout.Reset()
	stderr.Reset()
	outFallback := filepath.Join(t.TempDir(), "fallback.json")
	err = runEval(root, []string{
		"-mode", agent.ModeTools,
		"-judge-model", "test-judge",
		"-judge-base-url", failingJudge.BaseURL(),
		"-out", outFallback,
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("expected fallback on judge error, got: %v", err)
	}
	if !strings.Contains(stderr.String(), "falling back to keyword classifier") {
		t.Fatalf("expected fallback log in stderr, got: %q", stderr.String())
	}
	var fbRep report
	fbData, fixtureErr := os.ReadFile(outFallback) // #nosec G304 -- The path is created by the test or points to a repository fixture.
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if err := json.Unmarshal(fbData, &fbRep); err != nil {
		t.Fatal(err)
	}
	if fbRep.Total.Success != 1.0 || fbRep.Total.JudgeCount != 0 {
		t.Fatalf("unexpected fallback total: %+v", fbRep.Total)
	}
}
