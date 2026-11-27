package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/evalfixture"
)

func TestDemoServesMCPWithoutMIDI(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	state := filepath.Join(t.TempDir(), "state.json")
	fixture := "../../eval/sessions/basic.json"
	cmd := exec.CommandContext(ctx, "go", "run", ".", "-demo", "-demo-session", fixture, "-demo-state-out", state) // #nosec G204 -- The test supplies the Go executable and its arguments.
	cmd.Env = append(os.Environ(), "TONELAB_KEYCHAIN=off", "TONELAB_CONFIG="+filepath.Join(t.TempDir(), "config.json"))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stdin.Close(); err != nil {
			t.Error(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	_, err = fmt.Fprintln(stdin, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(stdout)
	if !scanner.Scan() {
		t.Fatalf("initialize response: %v", scanner.Err())
	}
	var response struct {
		ID     int             `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if err = json.Unmarshal(scanner.Bytes(), &response); err != nil || response.ID != 1 || len(response.Result) == 0 || len(response.Error) > 0 {
		t.Fatalf("response %s: %v", scanner.Text(), err)
	}
	if _, err := fmt.Fprintln(stdin, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintln(stdin, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"set_param","arguments":{"track_id":1,"param_name":"volume","value":0.27}}}`); err != nil {
		t.Fatal(err)
	}
	if !scanner.Scan() {
		t.Fatal("missing tool result")
	}
	data, err := os.ReadFile(state) // #nosec G304 -- The path is created by the test or points to a repository fixture.
	if err != nil {
		t.Fatal(err)
	}
	var snapshot evalfixture.DemoState
	if err = json.Unmarshal(data, &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Initial["Guitar/volume"] != 0.5 || snapshot.Final["Guitar/volume"] != 0.27 || len(snapshot.Calls) != 1 || snapshot.Calls[0].Step.Tool != "set_param" {
		t.Fatalf("unexpected snapshot: %+v", snapshot)
	}
}
