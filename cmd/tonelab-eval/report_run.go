package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/evalcore"
)

func runReport(root string, ss []scenario, runs int, model, base, apiKey, cache, mode string, rate rates, pause time.Duration, retries int, hook scenarioHook, judgeCfg *evalcore.JudgeConfig, stderr io.Writer) (report, error) {
	ss = scenariosForMode(ss, mode, stderr)

	rep := report{Mode: mode, Model: model, Cache: cache, Rates: rate, Categories: map[string]metrics{}}
	groups := map[string][]result{}
	tiers := map[string][]result{}
	troubled := 0
	for _, s := range ss {
		for i := 0; i < runs; i++ {
			r, err := runTrial(root, s, model, base, apiKey, cache, mode, rate, pause, retries, hook, judgeCfg, stderr)
			if err != nil {
				return report{}, err
			}
			// Several scenarios in a row that only hit provider limits mean
			// the quota is gone; waiting for hours scores nothing.
			troubled = consecutiveTrouble(r, troubled)
			if troubled >= 5 {
				return report{}, fmt.Errorf("stopped after %d scenarios in a row hit provider limits (quota exhausted?)", troubled)
			}
			writeEvalProgress(stderr, "%s %s calls=%d latency=%.0f ms\n", s.ID, map[bool]string{true: "pass", false: "fail"}[r.Success], r.Calls, r.LatencyMS)
			rep.Results = append(rep.Results, r)
			groups[s.Category] = append(groups[s.Category], r)
			if s.Tier != "" {
				tiers[s.Tier] = append(tiers[s.Tier], r)
			}
		}
	}
	rep.Tiers = make(map[string]metrics, len(tiers))
	for tier, results := range tiers {
		rep.Tiers[tier] = aggregate(results)
	}
	rep.Total = aggregate(rep.Results)
	for k, v := range groups {
		rep.Categories[k] = aggregate(v)
	}
	return rep, nil
}

func scenariosForMode(scenarios []scenario, mode string, stderr io.Writer) []scenario {
	filtered := make([]scenario, 0, len(scenarios))
	for _, scenario := range scenarios {
		if mode == agent.ModeCode && scenario.ToolsOnly || mode != agent.ModeCode && scenario.CodeOnly {
			continue
		}
		filtered = append(filtered, scenario)
	}
	if skipped := len(scenarios) - len(filtered); skipped > 0 {
		excluded := agent.ModeCode
		if mode == agent.ModeCode {
			excluded = agent.ModeTools
		}
		writeEvalProgress(stderr, "skipping %d %s-only scenarios\n", skipped, excluded)
	}
	return filtered
}

func consecutiveTrouble(r result, previous int) int {
	if providerTrouble(r) {
		return previous + 1
	}
	return 0
}

func writeEvalProgress(stderr io.Writer, format string, args ...any) {
	if stderr != nil {
		// Progress goes to stderr and may be discarded while the report is still written.
		fmt.Fprintf(stderr, format, args...) //nolint:errcheck
	}
}

func runTrial(root string, s scenario, model, base, apiKey, cache, mode string, rate rates, pause time.Duration, retries int, hook scenarioHook, judgeCfg *evalcore.JudgeConfig, stderr io.Writer) (result, error) {
	var r result
	var obs observation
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
		r, obs, err = runWithRootObs(root, s, model, base, apiKey, cache, mode, rate)
		if err != nil || !providerTrouble(r) {
			break
		}
	}
	if err != nil {
		return result{}, fmt.Errorf("%s: %w", s.ID, err)
	}
	if judgeCfg != nil {
		verdict, err := evalcore.Judge(context.Background(), *judgeCfg, s, obs, r)
		if err != nil {
			writeEvalProgress(stderr, "judge %s: %v (falling back to keyword classifier)\n", s.ID, err)
		} else {
			evalcore.ApplyJudge(s, &r, verdict)
		}
	}
	return r, nil
}
