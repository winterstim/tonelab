package app

import (
	"errors"
	"log"

	"github.com/winterstim/tonelab/internal/config"
	"github.com/winterstim/tonelab/internal/daw"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
	"github.com/winterstim/tonelab/internal/midi"
)

// OpenDAW builds the configured backend over a virtual MIDI port, the one
// channel FL Studio's scripting sandbox allows. Nothing here names a DAW.
// The returned func releases the port.
func OpenDAW(settings config.Config) (daw.Client, func(), error) {
	if settings.DAW.Backend == "demo" {
		return dawtest.NewFake(), func() {}, nil
	}
	port, err := midi.Open("Tonelab")
	if err != nil {
		return nil, nil, err
	}
	client, err := daw.New(settings.DAW.Backend, port)
	if err != nil {
		return nil, nil, errors.Join(err, port.Close())
	}
	return client, func() {
		if err := port.Close(); err != nil {
			log.Printf("[tonelab] close MIDI port: %v", err)
		}
	}, nil
}
