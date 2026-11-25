package daw

import (
	"fmt"
	"sort"

	"github.com/winterstim/tonelab/internal/midi"
)

// backends keeps DAW names out of application startup: registering one here
// is all it takes to make a backend selectable. Every backend reaches its
// DAW over a MIDI link.
var backends = map[string]func(midi.Link) Client{
	"flstudio": func(link midi.Link) Client { return NewFLStudio(link) },
}

// New takes a name so the choice of DAW is configuration rather than a
// decision compiled into the caller.
func New(name string, link midi.Link) (Client, error) {
	build, ok := backends[name]
	if !ok {
		return nil, fmt.Errorf("daw: no backend named %q (available: %v)", name, Backends())
	}
	return build(link), nil
}

// Backends is what a settings screen offers, so the list cannot drift from
// what is actually registered.
func Backends() []string {
	names := make([]string, 0, len(backends))
	for name := range backends {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
