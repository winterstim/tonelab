package daw

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The FL script routes ops by prefix. An earlier, shorter prefix silently
// steals later ops (once "pl" swallowed every "plug" op), and Go tests
// never run the Python dispatcher, so check the order statically.
func TestFLScriptPrefixRoutesAreNotShadowed(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("flstudio/device_Tonelab.py")
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	for _, m := range regexp.MustCompile(`op\.startswith\("([a-z_]+)"\)`).FindAllStringSubmatch(string(src), -1) {
		prefix := m[1]
		for _, earlier := range seen {
			if earlier != prefix && strings.HasPrefix(prefix, earlier) {
				t.Errorf("route %q is unreachable: earlier route %q matches it first", prefix, earlier)
			}
		}
		seen = append(seen, prefix)
	}
}
