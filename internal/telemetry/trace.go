package telemetry

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/TheAsianFish/switchboard/internal/core"
)

// TracerName is the instrumentation scope of the gateway's own spans.
const TracerName = "github.com/TheAsianFish/switchboard"

// Tracer returns the gateway's tracer from the global provider, looked up
// on each call so that SetupTracing (or a test) may install the provider
// after a package's variables are initialised.
func Tracer() trace.Tracer { return otel.Tracer(TracerName) }

// StartSpan starts an internal span named name as a child of ctx's span.
func StartSpan(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	return Tracer().Start(ctx, name, trace.WithAttributes(attrs...))
}

// EndSpan ends span, recording err, when there is one, as the span's
// error status.
func EndSpan(span trace.Span, err error) {
	SpanError(span, err)
	span.End()
}

// SpanError marks span as failed with err. A classified error is recorded
// by its kind and client-safe message only: its cause can be an upstream's
// own error text, which may quote part of the gateway's credentials, and
// spans leave the process. Other errors (store failures) are recorded as
// they are.
func SpanError(span trace.Span, err error) {
	if err == nil || !span.IsRecording() {
		return
	}
	kind, msg := "", err.Error()
	var e *core.Error
	if errors.As(err, &e) {
		kind = e.Kind.String()
		msg = kind + ": " + e.Message
		span.SetAttributes(attribute.String("error.type", kind))
	}
	span.AddEvent("exception", trace.WithAttributes(
		attribute.String("exception.type", kind),
		attribute.String("exception.message", msg),
	))
	span.SetStatus(codes.Error, msg)
}

// TraceID returns the trace id of ctx's span, or "" when there is none:
// always so with tracing off. A trace that sampling dropped still has an
// id, so a client can quote it even when no backend kept the spans.
func TraceID(ctx context.Context) string {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.HasTraceID() {
		return ""
	}
	return sc.TraceID().String()
}
