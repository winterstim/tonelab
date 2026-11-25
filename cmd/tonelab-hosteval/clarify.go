package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
	"github.com/winterstim/tonelab/internal/evalcore"
	"github.com/winterstim/tonelab/internal/evalfixture"
)

type clarification struct {
	Reply string                `json:"clarify_reply"`
	After *evalcore.Expectation `json:"after_clarify"`
}

func loadClarifications(root string) (map[string]clarification, error) {
	paths, err := filepath.Glob(filepath.Join(root, "eval", "scenarios", "*.jsonl"))
	if err != nil {
		return nil, err
	}
	out := map[string]clarification{}
	for _, path := range paths {
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		scan := bufio.NewScanner(file)
		for scan.Scan() {
			var row struct {
				ID string `json:"id"`
				clarification
			}
			if len(scan.Bytes()) == 0 {
				continue
			}
			if err = json.Unmarshal(scan.Bytes(), &row); err != nil {
				file.Close()
				return nil, err
			}
			out[row.ID] = row.clarification
		}
		err = scan.Err()
		file.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func madeMutation(calls []evalfixture.DemoCall) bool {
	for _, call := range calls {
		if call.Step.Tool == "run_script" {
			data, _ := json.Marshal(call.Result.Value)
			var result struct {
				Steps []struct {
					Tool string `json:"tool"`
				} `json:"steps"`
			}
			if json.Unmarshal(data, &result) == nil {
				for _, step := range result.Steps {
					if mutationNames[step.Tool] {
						return true
					}
				}
			}
		} else if mutationNames[call.Step.Tool] {
			return true
		}
	}
	return false
}

var mutationNames = func() map[string]bool {
	out := map[string]bool{}
	for _, def := range agent.NewTools(dawtest.NewFake()).MCPDefinitions() {
		out[def.Name] = def.Effect != agent.Reads
	}
	return out
}()
