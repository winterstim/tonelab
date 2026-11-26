package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/winterstim/tonelab/internal/evalcore"
)

type comparableReport struct {
	Host    string            `json:"host,omitempty"`
	Model   string            `json:"model,omitempty"`
	Mode    string            `json:"mode,omitempty"`
	Results []evalcore.Result `json:"results"`
}

func loadComparableResults(path string) ([]evalcore.Result, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- The report path comes from a local CLI argument.
	if err != nil {
		return nil, err
	}
	var rep comparableReport
	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(rep.Results) == 0 {
		return nil, fmt.Errorf("%s: no results found", path)
	}
	return rep.Results, nil
}

func formatComparisonTable(cmp evalcore.Comparison) string {
	var b strings.Builder
	b.WriteString("| Category | Matched | A (95% CI) | B (95% CI) | Delta | Discordant (A/B) | McNemar p |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|\n")

	names := make([]string, 0, len(cmp.Categories))
	for k := range cmp.Categories {
		names = append(names, k)
	}
	sort.Strings(names)
	names = append(names, "Total")

	for _, name := range names {
		c := cmp.CategoryComparison
		if name != "Total" {
			c = cmp.Categories[name]
		}
		rateA, rateB := "—", "—"
		delta := "—"
		if c.Matched > 0 {
			ra, rb := c.RateA, c.RateB
			rateA = pctCI(&ra, c.RateACI)
			rateB = pctCI(&rb, c.RateBCI)
			delta = fmt.Sprintf("%+.1f pp", 100*c.Delta)
		}
		fmt.Fprintf(&b, "| %s | %d | %s | %s | %s | %d / %d | %.4f |\n",
			name, c.Matched, rateA, rateB, delta, c.AOnlyPass, c.BOnlyPass, c.McNemarP)
	}
	if cmp.UnmatchedA > 0 || cmp.UnmatchedB > 0 {
		fmt.Fprintf(&b, "\nUnmatched runs: A=%d, B=%d\n", cmp.UnmatchedA, cmp.UnmatchedB)
	}
	return b.String()
}

func runCompare(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("tonelab-eval compare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "", "optional JSON comparison output path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return errors.New("usage: tonelab-eval compare [-out diff.json] <a.json> <b.json>")
	}

	resA, err := loadComparableResults(fs.Arg(0))
	if err != nil {
		return err
	}
	resB, err := loadComparableResults(fs.Arg(1))
	if err != nil {
		return err
	}

	cmp := evalcore.Compare(resA, resB)
	if _, err := fmt.Fprint(stdout, formatComparisonTable(cmp)); err != nil {
		return err
	}

	if *out != "" {
		data, err := json.MarshalIndent(cmp, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(*out, append(data, '\n'), 0o600); err != nil {
			return err
		}
	}
	return nil
}
