package agent

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

// Spans follow the OpenTelemetry GenAI semantic conventions (Development
// status) as of spec v1.43.0:
// https://github.com/open-telemetry/semantic-conventions/tree/v1.43.0/docs/gen-ai
// The Go semconv package dropped its generated gen_ai constants in v1.42.0,
// so the attribute keys are spelled out here and the schema URL comes from
// semconv v1.43.0.
const (
	agentTracerName = "tonelab/agent"

	spanInvokeAgent     = "invoke_agent"
	spanChat            = "chat"
	spanExecuteTool     = "execute_tool"
	spanReadbackConfirm = "readback.confirm"

	genAIOperationNameKey             = attribute.Key("gen_ai.operation.name")
	genAIAgentNameKey                 = attribute.Key("gen_ai.agent.name")
	genAIRequestModelKey              = attribute.Key("gen_ai.request.model")
	genAIToolNameKey                  = attribute.Key("gen_ai.tool.name")
	genAIUsageInputTokensKey          = attribute.Key("gen_ai.usage.input_tokens")
	genAIUsageOutputTokensKey         = attribute.Key("gen_ai.usage.output_tokens")
	genAIUsageCacheReadInputTokensKey = attribute.Key("gen_ai.usage.cache_read.input_tokens")
)

func agentTracer() trace.Tracer {
	return otel.Tracer(agentTracerName, trace.WithSchemaURL(semconv.SchemaURL))
}

func startInvokeAgentSpan(ctx context.Context, model string) (context.Context, trace.Span) {
	attrs := []attribute.KeyValue{
		genAIOperationNameKey.String(spanInvokeAgent),
		genAIAgentNameKey.String("tonelab"),
	}
	if model != "" {
		attrs = append(attrs, genAIRequestModelKey.String(model))
	}
	return agentTracer().Start(ctx, spanInvokeAgent+" tonelab", trace.WithAttributes(attrs...))
}

func startChatSpan(ctx context.Context, model string) (context.Context, trace.Span) {
	return agentTracer().Start(ctx, strings.TrimSpace(spanChat+" "+model), trace.WithAttributes(
		genAIOperationNameKey.String(spanChat),
		genAIRequestModelKey.String(model),
	))
}

func setChatUsageAttributes(span trace.Span, inputTokens, outputTokens, cacheReadTokens int) {
	span.SetAttributes(
		genAIUsageInputTokensKey.Int(inputTokens),
		genAIUsageOutputTokensKey.Int(outputTokens),
		genAIUsageCacheReadInputTokensKey.Int(cacheReadTokens),
	)
}

func startExecuteToolSpan(ctx context.Context, name string, args json.RawMessage) (context.Context, trace.Span) {
	ctx, span := agentTracer().Start(ctx, spanExecuteTool+" "+name, trace.WithAttributes(
		genAIOperationNameKey.String(spanExecuteTool),
		genAIToolNameKey.String(name),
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
