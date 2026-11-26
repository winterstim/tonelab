package evalfixture

import (
	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
)

// DemoCall records one tool invocation from the demo server.
type DemoCall struct {
	Step   agent.Step   `json:"step"`
	Result agent.Result `json:"result"`
}

// DemoState captures the demo's initial and final mixer state and its call trace.
type DemoState struct {
	Session   dawtest.Session    `json:"session"`
	Transport daw.TransportState `json:"transport"`
	Initial   map[string]any     `json:"initial"`
	Final     map[string]any     `json:"final"`
	Calls     []DemoCall         `json:"calls"`
}
