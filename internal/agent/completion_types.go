package agent

import (
	"encoding/json"
)

// Wire types, named for the fields the API actually uses. Kept private because
// nothing outside this package should think in the endpoint's vocabulary.
type message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	// Provider data the endpoint expects back unchanged, such as Gemini's
	// thought signature; kept opaque so no provider is special-cased.
	ExtraContent json.RawMessage `json:"extra_content,omitempty"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name string `json:"name"`
		// A string, not an object: the API generates it as text and warns it
		// may be invalid JSON or carry parameters no schema defined.
		Arguments string `json:"arguments"`
	} `json:"function"`
	ExtraContent json.RawMessage `json:"extra_content,omitempty"`
}

type completionRequest struct {
	Model    string    `json:"model"`
	Messages []message `json:"messages"`
	Tools    []apiTool `json:"tools,omitempty"`

	// Zero because this is not writing: the model is choosing a tool and
	// filling in a schema, and sampling variety there buys nothing while
	// costing malformed calls. Endpoints default to 0.7 or higher, so
	// leaving it unset means paying for randomness we then work around.
	Temperature float64 `json:"temperature"`
}

type apiTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

type completionResponse struct {
	Choices []struct {
		Message      message `json:"message"`
		FinishReason string  `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		Prompt     int `json:"prompt_tokens"`
		Completion int `json:"completion_tokens"`
		Details    struct {
			Cached int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

// Tokens is what a turn cost at the endpoint, summed over its completions.
// Kept so the cost of a turn is a number that can be measured and cut,
// rather than a guess.
type Tokens struct {
	Prompt     int `json:"prompt"`
	Completion int `json:"completion"`
	Cached     int `json:"cached"`
	// Calls is how many completions the turn took; each one carries the
	// whole context again, so it is the multiplier on everything else.
	Calls        int  `json:"calls"`
	MissingUsage bool `json:"missing_usage,omitempty"`
}

func (t *Tokens) add(u completionResponse) {
	t.Calls++
	if u.Usage == nil {
		t.MissingUsage = true
		return
	}
	t.Prompt += u.Usage.Prompt
	t.Completion += u.Usage.Completion
	t.Cached += u.Usage.Details.Cached
}

type apiError struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}
