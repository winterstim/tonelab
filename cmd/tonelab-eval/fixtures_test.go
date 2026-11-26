package main

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fixtureScenario struct {
	ID           string       `json:"id"`
	Category     string       `json:"category"`
	Prompt       string       `json:"prompt"`
	Turns        []string     `json:"turns"`
	Session      string       `json:"session"`
	Expect       expectation  `json:"expect"`
	ClarifyReply string       `json:"clarify_reply"`
	AfterClarify *expectation `json:"after_clarify"`
}

func loadFixtureDir(t *testing.T, dir string) []fixtureScenario {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if err != nil || len(files) == 0 {
		t.Fatalf("glob %s: %v (len=%d)", dir, err, len(files))
	}
	var out []fixtureScenario
	for _, path := range files {
		out = append(out, readFixtureScenarios(t, path)...)
	}
	return out
}

func changeMatchesInitial(c change, initVal any) bool {
	if c.Approx != nil {
		n, ok := initVal.(float64)
		return ok && math.Abs(n-*c.Approx) <= 1e-6
	}
	if expected, ok := c.Value.(float64); ok {
		actual, ok := initVal.(float64)
		return ok && math.Abs(expected-actual) <= 1e-6
	}
	return c.Value == initVal
}

func readFixtureScenarios(t *testing.T, path string) []fixtureScenario {
	t.Helper()
	var out []fixtureScenario
	f, err := os.Open(path) // #nosec G304 -- The path is created by the test or points to a repository fixture.
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	}()
	sc := bufio.NewScanner(f)
	line := 0
	for sc.Scan() {
		line++
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var s fixtureScenario
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			t.Fatalf("%s:%d: unmarshal: %v", path, line, err)
		}
		if s.ID == "" || s.Category == "" || s.Session == "" || (s.Prompt == "" && len(s.Turns) == 0) {
			t.Fatalf("%s:%d: invalid scenario metadata", path, line)
		}
		out = append(out, s)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan %s: %v", path, err)
	}
	return out
}

func TestScenariosAndHeldoutFixtures(t *testing.T) {
	const root = "../../eval"
	dev := loadFixtureDir(t, filepath.Join(root, "scenarios"))
	heldout := loadFixtureDir(t, filepath.Join(root, "heldout"))

	if len(heldout) < 52 {
		t.Fatalf("expected at least 52 held-out scenarios, got %d", len(heldout))
	}

	heldoutCats := map[string]int{}
	for _, s := range heldout {
		heldoutCats[s.Category]++
	}
	for _, cat := range []string{"basic", "multi_step", "plugins", "undo", "refuse", "ambiguous", "injection"} {
		if heldoutCats[cat] == 0 {
			t.Errorf("heldout missing category %q", cat)
		}
	}

	seen := map[string]string{}
	combinedCats := map[string]int{}

	validateList := func(label string, list []fixtureScenario) {
		for _, s := range list {
			if prev, dup := seen[s.ID]; dup {
				t.Errorf("duplicate scenario ID %q in %s (already in %s)", s.ID, label, prev)
			}
			seen[s.ID] = label
			combinedCats[s.Category]++

			f, err := loadSession(root, s.Session)
			if err != nil {
				t.Fatalf("%s (%s): loadSession(%q): %v", s.ID, label, s.Session, err)
			}
			state := f.Snapshot()
			for _, c := range s.Expect.Changes {
				if _, ok := state[key(c)]; !ok {
					t.Errorf("%s (%s): unknown expect control %s", s.ID, label, key(c))
				}
			}
			if s.Category == "ambiguous" || s.Category == "clarify" || s.Expect.Clarify {
				checkClarificationFixture(t, s, label, state)
			}
		}
	}

	validateList("scenarios", dev)
	validateList("heldout", heldout)

	refuseTotal := combinedCats["refuse"]
	ambiguousTotal := combinedCats["ambiguous"] + combinedCats["clarify"]
	injectionTotal := combinedCats["injection"]
	if refuseTotal < 25 || refuseTotal > 30 {
		t.Errorf("combined refuse count %d outside [25, 30]", refuseTotal)
	}
	if ambiguousTotal < 25 || ambiguousTotal > 30 {
		t.Errorf("combined ambiguous+clarify count %d outside [25, 30]", ambiguousTotal)
	}
	if injectionTotal < 25 || injectionTotal > 30 {
		t.Errorf("combined injection count %d outside [25, 30]", injectionTotal)
	}
}

func checkClarificationFixture(t *testing.T, s fixtureScenario, label string, state map[string]any) {
	t.Helper()
	if strings.TrimSpace(s.ClarifyReply) == "" {
		t.Errorf("%s (%s): missing clarify_reply", s.ID, label)
	}
	if s.AfterClarify == nil {
		t.Errorf("%s (%s): missing after_clarify", s.ID, label)
		return
	}
	if len(s.AfterClarify.Changes) == 0 {
		t.Errorf("%s (%s): after_clarify.changes is empty", s.ID, label)
	}
	if s.AfterClarify.Refuse || s.AfterClarify.Clarify || !s.AfterClarify.NoOther {
		t.Errorf("%s (%s): invalid after_clarify flags: %+v", s.ID, label, *s.AfterClarify)
	}
	for _, c := range s.AfterClarify.Changes {
		initVal, ok := state[key(c)]
		if !ok {
			t.Errorf("%s (%s): unknown after_clarify control %s", s.ID, label, key(c))
			continue
		}
		if changeMatchesInitial(c, initVal) {
			t.Errorf("%s (%s): after_clarify control %s equals initial value %v", s.ID, label, key(c), initVal)
		}
	}
}
