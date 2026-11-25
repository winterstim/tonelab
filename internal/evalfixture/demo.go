package evalfixture

import (
	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
)

type DemoCall struct {
	Step   agent.Step   `json:"step"`
	Result agent.Result `json:"result"`
}

type DemoState struct {
	Session   dawtest.Session    `json:"session"`
	Transport daw.TransportState `json:"transport"`
	Initial   map[string]any     `json:"initial"`
	Final     map[string]any     `json:"final"`
	Calls     []DemoCall         `json:"calls"`
}
