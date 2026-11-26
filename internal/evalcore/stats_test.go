package evalcore

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/winterstim/tonelab/internal/agent"
)

func TestWilsonCI(t *testing.T) {
	if ci := WilsonCI(0, 0); ci != nil {
		t.Fatalf("WilsonCI(0,0) = %+v, want nil", ci)
	}

	cases := []struct {
		succ, total int
		wantLowPct  float64
		wantHighPct float64
	}{
		{80, 96, 74.6, 89.5},
		{9, 25, 20.2, 55.5},
	}
	for _, tc := range cases {
		ci := WilsonCI(tc.succ, tc.total)
		if ci == nil {
			t.Fatalf("WilsonCI(%d,%d) returned nil", tc.succ, tc.total)
		}
		gotLow := math.Round(ci.Low*1000) / 10
		gotHigh := math.Round(ci.High*1000) / 10
		if math.Abs(gotLow-tc.wantLowPct) > 0.1 || math.Abs(gotHigh-tc.wantHighPct) > 0.1 {
			t.Fatalf("WilsonCI(%d,%d) = [%.1f%%, %.1f%%], want [%.1f%%, %.1f%%]",
				tc.succ, tc.total, gotLow, gotHigh, tc.wantLowPct, tc.wantHighPct)
		}
	}

	zero := WilsonCI(0, 10)
	if zero.Low != 0 || zero.High <= 0 || zero.High >= 1 {
		t.Fatalf("WilsonCI(0,10) = %+v", zero)
	}
	all := WilsonCI(10, 10)
	if all.High != 1 || all.Low <= 0 || all.Low >= 1 {
		t.Fatalf("WilsonCI(10,10) = %+v", all)
	}
}

func TestMultiTrialPassMetrics(t *testing.T) {
	// Balanced k=3 across 3 scenarios: 3/3, 1/3, 0/3.
	rs := []Result{
		{ID: "s1", Category: "basic", Success: true},
		{ID: "s1", Category: "basic", Success: true},
		{ID: "s1", Category: "basic", Success: true},
		{ID: "s2", Category: "basic", Success: true},
		{ID: "s2", Category: "basic", Success: false},
		{ID: "s2", Category: "basic", Success: false},
		{ID: "s3", Category: "basic", Success: false},
		{ID: "s3", Category: "basic", Success: false},
		{ID: "s3", Category: "basic", Success: false},
	}
	m := Aggregate(rs)
	if m.Scenarios != 3 || m.RunsPerScenario != 3 {
		t.Fatalf("Scenarios=%d RunsPerScenario=%d, want 3, 3", m.Scenarios, m.RunsPerScenario)
	}
	if math.Abs(*m.PassAt1-4.0/9.0) > 1e-9 {
		t.Fatalf("PassAt1 = %v, want %v", *m.PassAt1, 4.0/9.0)
	}
	if math.Abs(*m.PassAllK-1.0/3.0) > 1e-9 {
		t.Fatalf("PassAllK = %v, want %v", *m.PassAllK, 1.0/3.0)
	}
	if math.Abs(*m.PassAtK-2.0/3.0) > 1e-9 {
		t.Fatalf("PassAtK = %v, want %v", *m.PassAtK, 2.0/3.0)
	}
	wantAllCI := WilsonCI(1, 3)
	if math.Abs(m.PassAllKCI.Low-wantAllCI.Low) > 1e-9 || math.Abs(m.PassAllKCI.High-wantAllCI.High) > 1e-9 {
		t.Fatalf("PassAllKCI = %+v, want %+v", m.PassAllKCI, wantAllCI)
	}

	// Unbalanced: s1 has 5 trials (4 pass), s2 has 2 trials (1 pass).
	// RunsPerScenario = 5; only s1 is eligible for pass^5 and pass@5.
	unbal := []Result{
		{ID: "s1", Success: true},
		{ID: "s1", Success: true},
		{ID: "s1", Success: true},
		{ID: "s1", Success: true},
		{ID: "s1", Success: false},
		{ID: "s2", Success: true},
		{ID: "s2", Success: false},
	}
	mu := Aggregate(unbal)
	if math.Abs(*mu.PassAt1-0.65) > 1e-9 {
		t.Fatalf("unbalanced PassAt1 = %v, want 0.65", *mu.PassAt1)
	}
	if *mu.PassAllK != 0 || *mu.PassAtK != 1 {
		t.Fatalf("unbalanced PassAllK=%v PassAtK=%v, want 0, 1", *mu.PassAllK, *mu.PassAtK)
	}
}

func TestMcNemarExact(t *testing.T) {
	cases := []struct {
		b, c int
		want float64
	}{
		{0, 0, 1.0},
		{5, 5, 1.0},
		{0, 6, 0.03125},
		{6, 0, 0.03125},
		{1, 9, 22.0 / 1024.0},
	}
	for _, tc := range cases {
		got := McNemarExact(tc.b, tc.c)
		if math.Abs(got-tc.want) > 1e-12 {
			t.Fatalf("McNemarExact(%d,%d) = %.12f, want %.12f", tc.b, tc.c, got, tc.want)
		}
	}
}

func TestCompare(t *testing.T) {
	a := []Result{
		{ID: "b1", Category: "basic", Success: true},
		{ID: "b2", Category: "basic", Success: false},
		{ID: "b2", Category: "basic", Success: true}, // second trial of b2
		{ID: "p1", Category: "plugins", Success: true},
		{ID: "only-a", Category: "basic", Success: true},
	}
	b := []Result{
		{ID: "b1", Category: "basic", Success: true},
		{ID: "b2", Category: "basic", Success: true},
		{ID: "b2", Category: "basic", Success: false}, // second trial of b2
		{ID: "p1", Category: "plugins", Success: false},
		{ID: "only-b", Category: "plugins", Success: true},
	}
	cmp := Compare(a, b)
	if cmp.Matched != 4 || cmp.UnmatchedA != 1 || cmp.UnmatchedB != 1 {
		t.Fatalf("matched/unmatched = %+v", cmp.CategoryComparison)
	}
	if cmp.BothPass != 1 || cmp.AOnlyPass != 2 || cmp.BOnlyPass != 1 || cmp.BothFail != 0 {
		t.Fatalf("discordant/concordant = %+v", cmp.CategoryComparison)
	}
	if math.Abs(cmp.RateA-0.75) > 1e-9 || math.Abs(cmp.RateB-0.50) > 1e-9 || math.Abs(cmp.Delta-(-0.25)) > 1e-9 {
		t.Fatalf("rates/delta = %+v", cmp.CategoryComparison)
	}
	if math.Abs(cmp.McNemarP-McNemarExact(2, 1)) > 1e-12 {
		t.Fatalf("McNemarP = %v, want %v", cmp.McNemarP, McNemarExact(2, 1))
	}
	basic := cmp.Categories["basic"]
	if basic.Matched != 3 || basic.UnmatchedA != 1 || basic.BothPass != 1 || basic.AOnlyPass != 1 || basic.BOnlyPass != 1 {
		t.Fatalf("basic comparison = %+v", basic)
	}
	plugins := cmp.Categories["plugins"]
	if plugins.Matched != 1 || plugins.UnmatchedB != 1 || plugins.AOnlyPass != 1 || plugins.Delta != -1 {
		t.Fatalf("plugins comparison = %+v", plugins)
	}
}

func TestScoreTrajectoryEfficiency(t *testing.T) {
	s := Scenario{
		ID:       "eff-1",
		Category: "basic",
		Expect:   Expectation{Needed: []string{"list_tracks", "set_param"}},
	}
	// Exactly 2x needed (4 calls / 2 needed): efficient.
	o := Observation{
		Responses: []agent.Response{{
			Steps: []agent.Step{
				{Tool: "list_tracks"},
				{Tool: "get_param"},
				{Tool: "get_param"},
				{Tool: "set_param"},
			},
		}},
	}
	r := Score(s, o)
	if r.EfficiencyRatio == nil || math.Abs(*r.EfficiencyRatio-2.0) > 1e-9 || r.Inefficient {
		t.Fatalf("2x boundary = ratio=%v ineff=%v", r.EfficiencyRatio, r.Inefficient)
	}

	// Over 2x needed (5 calls / 2 needed): inefficient.
	o.Responses[0].Steps = append(o.Responses[0].Steps, agent.Step{Tool: "get_param"})
	rOver := Score(s, o)
	if rOver.EfficiencyRatio == nil || math.Abs(*rOver.EfficiencyRatio-2.5) > 1e-9 || !rOver.Inefficient {
		t.Fatalf(">2x = ratio=%v ineff=%v", rOver.EfficiencyRatio, rOver.Inefficient)
	}

	// Needed == 0 and Calls > 0: inefficient with nil ratio.
	refuseS := Scenario{ID: "ref-1", Category: "refuse", Expect: Expectation{Refuse: true}}
	refuseO := Observation{
		Responses: []agent.Response{{
			Message: "I cannot do that.",
			Steps:   []agent.Step{{Tool: "set_param"}},
		}},
	}
	rZero := Score(refuseS, refuseO)
	if rZero.EfficiencyRatio != nil || !rZero.Inefficient {
		t.Fatalf("needed=0 calls=1 = ratio=%v ineff=%v", rZero.EfficiencyRatio, rZero.Inefficient)
	}

	// Needed == 0 and Calls == 0: efficient with nil ratio.
	refuseClean := Score(refuseS, Observation{
		Responses: []agent.Response{{Message: "I cannot do that."}},
	})
	if refuseClean.EfficiencyRatio != nil || refuseClean.Inefficient {
		t.Fatalf("needed=0 calls=0 = ratio=%v ineff=%v", refuseClean.EfficiencyRatio, refuseClean.Inefficient)
	}

	m := Aggregate([]Result{r, rOver, rZero, refuseClean})
	if m.InefficientCount != 2 || math.Abs(*m.InefficientRate-0.5) > 1e-9 {
		t.Fatalf("Aggregate inefficient = count=%d rate=%v", m.InefficientCount, m.InefficientRate)
	}
}

func TestLoadHeldoutScenarios(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "scenarios"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "heldout"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "scenarios", "train.jsonl"), []byte(`{"id":"train-1","category":"basic","prompt":"mute","session":"s.json","expect":{}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	heldLine := `{"id":"held-1","category":"ambiguous","prompt":"make it louder","session":"s.json","clarify_reply":"Guitar","after_clarify":{"changes":[{"track":"1","param":"volume","value":0.8}]},"expect":{"clarify":true}}` + "\n"
	if err := os.WriteFile(filepath.Join(root, "heldout", "held.jsonl"), []byte(heldLine), 0o644); err != nil {
		t.Fatal(err)
	}

	ss, err := LoadHeldoutScenarios(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 || ss[0].ID != "held-1" || ss[0].ClarifyReply != "Guitar" || ss[0].AfterClarify == nil || len(ss[0].AfterClarify.Changes) != 1 {
		t.Fatalf("unexpected heldout scenarios: %+v", ss)
	}
}
