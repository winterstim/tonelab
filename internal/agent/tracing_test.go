package agent_test

import (
	"context"
	"strings"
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
	t.Cleanup(func() {
		otel.SetTracerProvider(previous)
		if err := provider.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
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
		op := strings.Fields(span.Name)[0]
		counts[op]++
		if op == "invoke_agent" {
			turnID = span.SpanContext.SpanID().String()
		}
		if op == "execute_tool" {
			toolID = span.SpanContext.SpanID().String()
			if span.Parent.SpanID().String() == "0000000000000000" {
				t.Error("tool has no parent")
			}
		}
	}
	if counts["invoke_agent"] != 1 || counts["chat"] != 2 || counts["execute_tool"] != 1 || counts["readback.confirm"] != 1 {
		t.Fatalf("span counts: %v", counts)
	}
	var sawTurn, sawUsage, sawTool bool
	for _, span := range spans {
		op := strings.Fields(span.Name)[0]
		attrs := map[string]any{}
		for _, a := range span.Attributes {
			attrs[string(a.Key)] = a.Value.AsInterface()
		}
		if op == "invoke_agent" && attrs["gen_ai.operation.name"] == "invoke_agent" && attrs["gen_ai.agent.name"] == "tonelab" && attrs["gen_ai.request.model"] == "test-model" {
			sawTurn = true
		}
		if op == "chat" {
			if span.Parent.SpanID().String() != turnID {
				t.Error("chat is not a child of invoke_agent")
			}
			for _, legacyKey := range []string{"tokens.prompt", "tokens.completion", "tokens.cached", "model"} {
				if _, exists := attrs[legacyKey]; exists {
					t.Errorf("unexpected legacy attribute %q on chat span", legacyKey)
				}
			}
			if attrs["gen_ai.operation.name"] == "chat" &&
				attrs["gen_ai.request.model"] == "test-model" &&
				attrs["gen_ai.usage.input_tokens"] == int64(100) &&
				attrs["gen_ai.usage.cache_read.input_tokens"] == int64(30) &&
				attrs["gen_ai.usage.output_tokens"] == int64(20) &&
				attrs["latency_ms"] != nil {
				sawUsage = true
			}
		}
		if op == "execute_tool" {
			if _, exists := attrs["tool.name"]; exists {
				t.Error("unexpected legacy attribute tool.name on execute_tool span")
			}
			if attrs["gen_ai.operation.name"] == "execute_tool" &&
				attrs["gen_ai.tool.name"] == "set_param" &&
				attrs["tool.status"] == "ok" &&
				attrs["tool.arguments"] == "param_name,track_id,value" {
				sawTool = true
			}
		}
		if strings.HasPrefix(span.Name, "execute_tool ") && span.Parent.SpanID().String() != turnID {
			t.Error("tool is not a child of the turn")
		}
		if span.Name == "readback.confirm" && span.Parent.SpanID().String() != toolID {
			t.Error("confirmation is not a child of the tool")
		}
	}
	if !sawTurn || !sawUsage || !sawTool {
		t.Fatalf("missing semconv attributes: turn=%t usage=%t tool=%t", sawTurn, sawUsage, sawTool)
	}
}

func TestApplySpans(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		otel.SetTracerProvider(previous)
		if err := provider.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})

	o := agent.NewOrchestrator(agent.Config{Model: "apply-model"}, agent.NewTools(newFakeDAW()))
	response := o.Apply([]agent.PlannedCall{{Tool: "set_param", Arguments: `{"track_id":1,"param_name":"mute","value":true}`}})
	if response.Error != nil {
		t.Fatal(response.Error)
	}

	spans := exporter.GetSpans()
	counts := map[string]int{}
	var turnID, toolID string
	for _, span := range spans {
		op := strings.Fields(span.Name)[0]
		counts[op]++
		if op == "invoke_agent" {
			turnID = span.SpanContext.SpanID().String()
		}
		if op == "execute_tool" {
			toolID = span.SpanContext.SpanID().String()
		}
	}
	if counts["invoke_agent"] != 1 || counts["execute_tool"] != 1 || counts["readback.confirm"] != 1 {
		t.Fatalf("apply span counts: %v", counts)
	}
	for _, span := range spans {
		op := strings.Fields(span.Name)[0]
		attrs := map[string]any{}
		for _, a := range span.Attributes {
			attrs[string(a.Key)] = a.Value.AsInterface()
		}
		switch op {
		case "invoke_agent":
			if attrs["gen_ai.operation.name"] != "invoke_agent" || attrs["gen_ai.request.model"] != "apply-model" {
				t.Fatalf("unexpected invoke_agent attrs: %v", attrs)
			}
		case "execute_tool":
			if span.Parent.SpanID().String() != turnID {
				t.Error("execute_tool is not a child of invoke_agent")
			}
			if attrs["gen_ai.operation.name"] != "execute_tool" || attrs["gen_ai.tool.name"] != "set_param" {
				t.Fatalf("unexpected execute_tool attrs: %v", attrs)
			}
		case "readback.confirm":
			if span.Parent.SpanID().String() != toolID {
				t.Error("readback.confirm is not a child of execute_tool")
			}
		}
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
