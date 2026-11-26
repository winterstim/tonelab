package mcpserver

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// OTel GenAI MCP conventions, revision 373ff5fdee9cee1a2325f319c09d3ed9abc9904f.
// https://github.com/open-telemetry/semantic-conventions-genai/blob/373ff5fdee9cee1a2325f319c09d3ed9abc9904f/docs/gen-ai/mcp.md
func toolSpan(ctx context.Context, name string, meta map[string]any) (context.Context, trace.Span) {
	carrier := propagation.MapCarrier{}
	for _, key := range []string{"traceparent", "tracestate"} {
		if value, ok := meta[key].(string); ok {
			carrier[key] = value
		}
	}
	ctx = propagation.TraceContext{}.Extract(ctx, carrier)
	return otel.Tracer("tonelab/mcp").Start(ctx, "tools/call "+name, trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(attribute.String("mcp.method.name", "tools/call"), attribute.String("gen_ai.tool.name", name)))
}
