package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/winterstim/tonelab/internal/codemode"
)

var scriptLogMu sync.Mutex
var credentialPrefix = regexp.MustCompile(`(?:sk-(?:proj-)?|gsk_|ghp_|xox[baprs]-)[A-Za-z0-9_-]{10,}`)

func logScript(script string, result codemode.ScriptResult) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, "Library", "Logs", "Tonelab")
	scriptLogMu.Lock()
	defer scriptLogMu.Unlock()
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, "scripts.jsonl")
	if info, e := os.Stat(path); e == nil && info.Size() >= 4<<20 {
		if err = os.Rename(path, path+".1"); err != nil {
			return err
		}
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	if err = file.Chmod(0600); err != nil {
		return err
	}
	body, err := json.Marshal(map[string]any{"time": time.Now().UTC(), "script": script, "result": result})
	if err != nil {
		return err
	}
	line := string(body)
	for _, item := range os.Environ() {
		name, value, _ := strings.Cut(item, "=")
		name = strings.ToUpper(name)
		if len(value) >= 8 && (strings.Contains(name, "API_KEY") || strings.Contains(name, "TOKEN") || strings.Contains(name, "SECRET")) {
			encoded, _ := json.Marshal(value)
			line = strings.ReplaceAll(line, string(encoded[1:len(encoded)-1]), "[redacted]")
		}
	}
	line = credentialPrefix.ReplaceAllString(line, "[redacted]")
	_, err = file.WriteString(line + "\n")
	return err
}
