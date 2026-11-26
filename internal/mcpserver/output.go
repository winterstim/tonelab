package mcpserver

import (
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/winterstim/tonelab/internal/agent"
)

func outputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"value": map[string]any{},
			"error": map[string]any{
				"type":       "object",
				"required":   []string{"code", "message", "hint"},
				"properties": map[string]any{"code": map[string]any{"type": "string"}, "message": map[string]any{"type": "string"}, "hint": map[string]any{"type": "string"}},
			},
		},
	}
}

func toolOutput(result agent.Result) *mcp.CallToolResult {
	body := encode(result)
	var structured map[string]any
	if json.Unmarshal([]byte(body), &structured) != nil {
		structured = map[string]any{}
	}
	failure, ok := structured["error"].(map[string]any)
	if ok {
		hint := "Check the tool arguments and retry if the DAW is connected."
		if failure["code"] == "unknown_track" {
			hint = "Call list_tracks to see the valid track IDs."
		}
		failure["hint"] = hint
		if encoded, err := json.Marshal(structured); err == nil {
			body = string(encoded)
		}
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: body}}, StructuredContent: structured, IsError: ok}
}
