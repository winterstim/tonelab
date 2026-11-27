package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A 2026-07-28 client skips initialize: it asks server/discover and then
// sends each request with the protocol version in _meta.
func TestStatelessProtocolOverStdio(t *testing.T) {
	stdin, answers := startDemoServer(t)
	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{},"io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"}}`
	steps := []struct{ request, want string }{
		{`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{` + meta + `}}`, `"2026-07-28"`},
		{`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_tracks","arguments":{},` + meta + `}}`, "Guitar"},
	}
	for i, step := range steps {
		if _, err := fmt.Fprintln(stdin, step.request); err != nil {
			t.Fatal(err)
		}
		result := readResult(t, answers, i+1)
		if !strings.Contains(string(result), step.want) {
			t.Fatalf("answer %d lacks %s: %s", i+1, step.want, result)
		}
	}
}

func startDemoServer(t *testing.T) (io.Writer, *bufio.Scanner) {
	t.Helper()
	// Not t.Context: it is cancelled before cleanups run, which would kill
	// the server before it can exit on its own.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)                                      //nolint:usetesting // t.Context ends before cleanups run.
	cmd := exec.CommandContext(ctx, "go", "run", ".", "-demo", "-demo-session", "../../eval/sessions/basic.json") // #nosec G204 -- The test supplies the Go executable and its arguments.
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
	t.Cleanup(func() {
		if err := stdin.Close(); err != nil {
			t.Error(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
		cancel()
	})
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 1<<16), 1<<22)
	return stdin, scanner
}

func readResult(t *testing.T, answers *bufio.Scanner, id int) json.RawMessage {
	t.Helper()
	if !answers.Scan() {
		t.Fatalf("no answer to request %d: %v", id, answers.Err())
	}
	var response struct {
		ID     int             `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(answers.Bytes(), &response); err != nil || response.ID != id || len(response.Error) > 0 {
		t.Fatalf("response %s: %v", answers.Text(), err)
	}
	return response.Result
}
