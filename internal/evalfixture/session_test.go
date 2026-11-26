package evalfixture

import (
	"path/filepath"
	"testing"
)

// Pan reads, writes and snapshots must agree on one scale: 0.5 is center.
func TestSessionPanScale(t *testing.T) {
	root := filepath.Join("..", "..", "eval")
	for name, track := range map[string]int{"default": 4, "basic": 1} {
		f, err := LoadSession(root, name)
		if err != nil {
			t.Fatal(err)
		}
		v, err := f.GetParam(track, "pan")
		if err != nil {
			t.Fatal(err)
		}
		if v != 0.5 {
			t.Fatalf("%s: centered pan reads %v, want 0.5", name, v)
		}
		if err := f.SetTrackPan(track, 0.25); err != nil {
			t.Fatal(err)
		}
		snap := f.Snapshot()
		for k, got := range snap {
			if filepath.Base(k) == "pan" && got != 0.5 && got != 0.25 {
				t.Fatalf("%s: unexpected pan %s=%v", name, k, got)
			}
		}
		if v, fixtureErr := f.GetParam(track, "pan"); fixtureErr != nil {
			t.Fatal(fixtureErr)
		} else if v != 0.25 {
			t.Fatalf("%s: pan after write reads %v, want 0.25", name, v)
		}
	}
}
