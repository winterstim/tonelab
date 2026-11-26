// Package tracing configures optional OpenTelemetry export.
package tracing

import (
	"context"
	"io"
	"os"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// Start enables OTLP when its endpoint is configured, or stdout JSON when
// TONELAB_TRACE=stdout. The default global provider is a no-op.
func Start(ctx context.Context, output io.Writer) (func(context.Context) error, error) {
	var exporter sdktrace.SpanExporter
	var err error
	switch {
	case os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "":
		exporter, err = otlptracehttp.New(ctx)
	case os.Getenv("TONELAB_TRACE") == "stdout":
		exporter, err = stdouttrace.New(stdouttrace.WithWriter(output))
	default:
		return func(context.Context) error { return nil }, nil
	}
	if err != nil {
		return nil, err
	}
	provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter))
	otel.SetTracerProvider(provider)
	return provider.Shutdown, nil
}
