package dawtest

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

func TestSessionChangesAndUndo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(path, []byte(`{"tracks":[{"name":"Keys","volume":0.7,"pan":-1,"sends":{},"plugins":[{"name":"Delay","params":[{"name":"Mix","value":0.2,"display":"Off"}]}]},{"name":"Bus"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	tracks, err := f.Tracks(time.Second)
	if err != nil || tracks[1].Name != "Keys" {
		t.Fatalf("tracks: %v %v", tracks, err)
	}
	chain, err := f.FXChain(1, time.Second)
	if err != nil || chain[0].Params[0].Name != "Mix" || chain[0].Params[0].Kind != "switch" {
		t.Fatalf("chain: %v %v", chain, err)
	}
	if err = f.SetTrackSendVolume(1, 2, .4); err != nil {
		t.Fatal(err)
	}
	if got := f.session.Tracks[0].Sends["2"]; got != .4 {
		t.Fatalf("send level: %v", got)
	}
	if err = f.SetFXParam(1, 1, 1, .8); err != nil {
		t.Fatal(err)
	}
	if err = f.Undo(); err != nil {
		t.Fatal(err)
	}
	v, err := f.ReadFXParam(1, 1, 1, time.Second)
	if err != nil || v != .2 {
		t.Fatalf("undo effect: %v %v", v, err)
	}
	if err = f.Undo(); err != nil {
		t.Fatal(err)
	}
	if len(f.session.Tracks[0].Sends) != 0 {
		t.Fatal("send undo failed")
	}
	pan, err := f.ReadParam(1, "pan", time.Second)
	if err != nil || pan != float64(0) {
		t.Fatalf("pan: %v %v", pan, err)
	}
	if _, err = f.Tracks(0); !errors.Is(err, daw.ErrValueUnknown) {
		t.Fatalf("timeout: %v", err)
	}
}
