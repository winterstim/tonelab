package agent_test

import (
	"testing"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/agent/llmtest"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestTurnSpans(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(previous); _ = provider.Shutdown(t.Context()) })
	o, _ := newOrchestrator(t, newFakeDAW(),
		llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "1", Name: "set_param", Arguments: `{"track_id":2,"param_name":"volume","value":0.3}`}}},
		llmtest.Turn{Content: "Done", Usage: map[string]any{"prompt_tokens": 100, "completion_tokens": 20, "prompt_tokens_details": map[string]any{"cached_tokens": 30}}})
	if response := o.Send("lower the volume"); response.Error != nil {
		t.Fatal(response.Error)
	}
	spans := exporter.GetSpans()
	counts := map[string]int{}
	var turnID, toolID string
	for _, span := range spans {
		counts[span.Name]++
		if span.Name == "agent.turn" {
			turnID = span.SpanContext.SpanID().String()
		}
		if span.Name == "tool.call" {
			toolID = span.SpanContext.SpanID().String()
			if span.Parent.SpanID().String() == "0000000000000000" {
				t.Error("tool has no parent")
			}
		}
	}
	if counts["agent.turn"] != 1 || counts["llm.call"] != 2 || counts["tool.call"] != 1 || counts["readback.confirm"] != 1 {
		t.Fatalf("span counts: %v", counts)
	}
	var sawUsage, sawTool bool
	for _, span := range spans {
		attrs := map[string]any{}
		for _, a := range span.Attributes {
			attrs[string(a.Key)] = a.Value.AsInterface()
		}
		if span.Name == "llm.call" && attrs["tokens.prompt"] == int64(100) && attrs["tokens.cached"] == int64(30) && attrs["tokens.completion"] == int64(20) && attrs["model"] == "test-model" && attrs["latency_ms"] != nil {
			sawUsage = true
		}
		if span.Name == "tool.call" && attrs["tool.name"] == "set_param" && attrs["tool.status"] == "ok" && attrs["tool.arguments"] == "param_name,track_id,value" {
			sawTool = true
		}
		if span.Name == "tool.call" && span.Parent.SpanID().String() != turnID {
			t.Error("tool is not a child of the turn")
		}
		if span.Name == "readback.confirm" && span.Parent.SpanID().String() != toolID {
			t.Error("confirmation is not a child of the tool")
		}
	}
	if !sawUsage || !sawTool {
		t.Fatalf("missing usage or tool attributes: usage=%t tool=%t", sawUsage, sawTool)
	}
}

func TestTurnAndSharedSessionCost(t *testing.T) {
	usage := map[string]any{"prompt_tokens": 1000000, "completion_tokens": 500000, "prompt_tokens_details": map[string]any{"cached_tokens": 250000}}
	server := llmtest.New(t, llmtest.Turn{Content: "one", Usage: usage}, llmtest.Turn{Content: "two", Usage: usage}, llmtest.Turn{Content: "no usage"})
	config := agent.Config{BaseURL: server.BaseURL(), Model: "m", Prices: map[string]agent.Price{"m": {Input: 4, Cached: 1, Output: 8}}}
	live := agent.NewOrchestrator(config, agent.NewTools(newFakeDAW()))
	preview := agent.NewOrchestrator(config, agent.NewTools(newFakeDAW()))
	preview.ShareCosts(live)
	first := live.Send("one")
	second := preview.Send("two")
	if !first.CostKnown || first.Cost != 7.25 || first.SessionCost != 7.25 || !second.SessionCostKnown || second.SessionCost != 14.5 {
		t.Fatalf("costs: %+v %+v", first, second)
	}
	missing := live.Send("three")
	if missing.CostKnown || missing.SessionCostKnown {
		t.Fatalf("missing usage was treated as priced: %+v", missing)
	}
}
