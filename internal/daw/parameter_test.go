package daw_test

import (
	"testing"

	"github.com/winterstim/tonelab/internal/daw"
)

// Keeps a parameter list out of every layer above, where a copy would drift
// and would be wrong for any DAW with a different set.
func TestParametersAreReportedByTheBackend(t *testing.T) {
	client, _ := newFL(t)

	params, err := daw.ParametersOf(client)
	if err != nil {
		t.Fatalf("ParametersOf returned an error: %v", err)
	}

	// The MVP set, each with the shape its value takes.
	want := map[string]daw.Kind{
		"volume": daw.Numeric,
		"pan":    daw.Numeric,
		"mute":   daw.Toggle,
		"solo":   daw.Toggle,
		"send":   daw.Numeric,
	}
	if len(params) != len(want) {
		t.Fatalf("expected %d parameters, got %d: %v", len(want), len(params), params)
	}
	for _, param := range params {
		kind, known := want[param.Name]
		if !known {
			t.Errorf("backend reported an unexpected parameter %q", param.Name)
			continue
		}
		if param.Kind != kind {
			t.Errorf("%s: expected kind %v, got %v", param.Name, kind, param.Kind)
		}
	}
}

// A caller must not edit the backend's description of itself through the
// slice it was handed.
func TestParametersCannotBeMutatedByCallers(t *testing.T) {
	client, _ := newFL(t)

	first, fixtureErr := daw.ParametersOf(client)
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	first[0].Name = "tampered"

	second, fixtureErr := daw.ParametersOf(client)
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if second[0].Name == "tampered" {
		t.Fatal("a caller mutated the backend's parameter list")
	}
}

// Readouts do not always space the unit off the number, measured: FL
// writes "75Hz" and "1.5sec", others "-6.0 dB". All of these are controls;
// a word alone is a position.
func TestKindOfTextReadsUnitsGluedToNumbers(t *testing.T) {
	for readout, want := range map[string]string{
		"75Hz": "", "4.0kHz": "", "1.5sec": "", "-6.0 dB": "", "50": "", "100%": "", "0.50": "",
		"Original": "discrete", "Hard": "discrete", "Off": "switch", "Bypassed": "switch", "": "",
	} {
		if got := daw.KindOfTextForTest(readout); got != want {
			t.Errorf("%q: got %q, want %q", readout, got, want)
		}
	}
}
