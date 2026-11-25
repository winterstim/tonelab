package agent

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
	"go.opentelemetry.io/otel/trace"
)

// OpenTelemetry GenAI Semantic Conventions (Development status) as of spec v1.37.0:
// https://opentelemetry.io/docs/specs/semconv/gen-ai/
// https://github.com/open-telemetry/semantic-conventions/tree/v1.37.0/docs/gen-ai
const (
	agentTracerName = "tonelab/agent"

	spanInvokeAgent     = "invoke_agent"
	spanChat            = "chat"
	spanExecuteTool     = "execute_tool"
	spanReadbackConfirm = "readback.confirm"

	// genAIUsageCacheReadInputTokensKey follows the OpenTelemetry GenAI semantic
	// conventions for cached prompt tokens read (Development status, not yet in
	// otel/semconv/v1.37.0 generated constants).
	genAIUsageCacheReadInputTokensKey = attribute.Key("gen_ai.usage.cache_read.input_tokens")
)

func agentTracer() trace.Tracer {
	return otel.Tracer(agentTracerName, trace.WithSchemaURL(semconv.SchemaURL))
}

func startInvokeAgentSpan(ctx context.Context, model string) (context.Context, trace.Span) {
	attrs := []attribute.KeyValue{
		semconv.GenAIOperationNameInvokeAgent,
		semconv.GenAIAgentName("tonelab"),
	}
	if model != "" {
		attrs = append(attrs, semconv.GenAIRequestModel(model))
	}
	return agentTracer().Start(ctx, spanInvokeAgent, trace.WithAttributes(attrs...))
}

func startChatSpan(ctx context.Context, model string) (context.Context, trace.Span) {
	return agentTracer().Start(ctx, spanChat, trace.WithAttributes(
		semconv.GenAIOperationNameChat,
		semconv.GenAIRequestModel(model),
	))
}

func setChatUsageAttributes(span trace.Span, inputTokens, outputTokens, cacheReadTokens int) {
	span.SetAttributes(
		semconv.GenAIUsageInputTokens(inputTokens),
		semconv.GenAIUsageOutputTokens(outputTokens),
		genAIUsageCacheReadInputTokensKey.Int(cacheReadTokens),
	)
}

func startExecuteToolSpan(ctx context.Context, name string, args json.RawMessage) (context.Context, trace.Span) {
	ctx, span := agentTracer().Start(ctx, spanExecuteTool, trace.WithAttributes(
		semconv.GenAIOperationNameExecuteTool,
		semconv.GenAIToolName(name),
	))
	// Report field names only, avoiding potentially sensitive argument values.
	var fields map[string]json.RawMessage
	var keys []string
	if span.IsRecording() && json.Unmarshal(args, &fields) == nil {
		for key := range fields {
			keys = append(keys, key)
		}
		sort.Strings(keys)
	}
	span.SetAttributes(attribute.String("tool.arguments", strings.Join(keys, ",")))
	return ctx, span
}

func startReadbackSpan(ctx context.Context) (context.Context, trace.Span) {
	return agentTracer().Start(ctx, spanReadbackConfirm)
}
