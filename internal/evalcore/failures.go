package evalcore

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Trace records the arguments and outcome of a tool invocation.
type Trace struct {
	Tool      string `json:"tool"`
	Arguments string `json:"arguments"`
	Result    string `json:"result"`
	Failed    bool   `json:"failed"`
}

// FailureReport pairs a failing scenario with the evidence needed to replay it.
type FailureReport struct {
	Scenario Scenario
	Reasons  []string
	Answer   string
	Calls    any
}

// WriteFailures writes one JSONL record for each failed scenario.
func WriteFailures(output string, failures []FailureReport) error {
	var b strings.Builder
	b.WriteString("# Scenario failures\n")
	if len(failures) == 0 {
		b.WriteString("\nNo failures.\n")
	}
	for _, f := range failures {
		fmt.Fprintf(&b, "\n## %s\n\n", f.Scenario.ID)
		for _, reason := range f.Reasons {
			fmt.Fprintf(&b, "- %s\n", reason)
		}
		fmt.Fprintf(&b, "\n**Final answer**\n\n%s\n", f.Answer)
		turns := f.Scenario.Turns
		if len(turns) == 0 {
			turns = []string{f.Scenario.Prompt}
		}
		fmt.Fprintf(&b, "\n**Request**\n\n%s\n", strings.Join(turns, "\n\n"))
		data, err := json.MarshalIndent(f.Calls, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "\n**Tool calls**\n\n    %s\n", strings.ReplaceAll(string(data), "\n", "\n    "))
	}
	return os.WriteFile(strings.TrimSuffix(output, filepath.Ext(output))+".failures.md", []byte(b.String()), 0o600)
}
