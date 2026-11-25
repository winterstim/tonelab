package agent

import "sync"

// Price is the price per million tokens in the endpoint's billing currency.
// Cached input tokens are a subset of prompt tokens.
type Price struct {
	Input  float64 `json:"input"`
	Cached float64 `json:"cached"`
	Output float64 `json:"output"`
}

// Cost returns the cost of reported usage. The boolean is false if the model
// has no configured price, so missing prices never masquerade as free usage.
func (t Tokens) Cost(prices map[string]Price, model string) (float64, bool) {
	p, ok := prices[model]
	if !ok || t.MissingUsage {
		return 0, false
	}
	cached := min(max(t.Cached, 0), max(t.Prompt, 0))
	return (float64(t.Prompt-cached)*p.Input + float64(cached)*p.Cached + float64(t.Completion)*p.Output) / 1e6, true
}

type costLedger struct {
	mu    sync.Mutex
	total float64
	known bool
}
