package mcpserver

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestMCPSpanPropagatesTraceparent(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	prior := otel.GetTracerProvider()
	provider := sdk.NewTracerProvider(sdk.WithSpanProcessor(recorder))
	otel.SetTracerProvider(provider)
	defer otel.SetTracerProvider(prior)
	_, span := toolSpan(context.Background(), "set_param", map[string]any{
		"traceparent": "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		"value":       "private",
	})
	span.End()
	ended := recorder.Ended()
	if len(ended) != 1 {
		t.Fatalf("spans: %d", len(ended))
	}
	got := ended[0]
	if got.Name() != "tools/call set_param" || got.Parent().SpanID().String() != "00f067aa0ba902b7" || got.SpanContext().TraceID().String() != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("span %s parent %v", got.Name(), got.Parent())
	}
	if len(got.Attributes()) != 2 {
		t.Fatalf("unwanted attributes: %v", got.Attributes())
	}
}
