package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestDemoStatusStartsWithoutMIDIOrExistingConfig(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "run", ".", "-demo", "-json", "status")
	cmd.Env = append(os.Environ(), "TONELAB_KEYCHAIN=off", "TONELAB_CONFIG="+filepath.Join(t.TempDir(), "config.json"))
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("demo status: %v", err)
	}
	var status struct{ Connected bool }
	if err = json.Unmarshal(output, &status); err != nil || !status.Connected {
		t.Fatalf("status %s: %v", output, err)
	}
}
