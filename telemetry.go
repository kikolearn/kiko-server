package main

// Logs and Langfuse traces.
//
// Logs: one JSON line per event on standard output. Most hosts (Cloud Run, Fly, Docker) collect these;
// which understands the "severity" field.
//
// Langfuse: every call is a TRACE (one span); an AI call inside it is a GENERATION (a child
// span with model, tokens and cost). They are sent as OpenTelemetry to Langfuse's
// /api/public/otel/v1/traces (OTLP/HTTP, protobuf), with the same attributes as the
// server, so the traces look the same.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"maps"
	"os"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// ---- Logs ------------------------------------------------------------------------------

var logger = slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{ReplaceAttr: cloudLoggingNames}))

// cloudLoggingNames: Cloud Logging reads the level from "severity"; we call the message "event".
func cloudLoggingNames(_ []string, a slog.Attr) slog.Attr {
	switch a.Key {
	case slog.LevelKey:
		return slog.String("severity", a.Value.String())
	case slog.MessageKey:
		return slog.String("event", a.Value.String())
	}
	return a
}

// logEvent writes one line, e.g. logEvent("info", "call", Row{"name": "who_am_i"}).
func logEvent(level, event string, fields Row) {
	attrs := make([]any, 0, len(fields)*2)
	for k, v := range fields {
		attrs = append(attrs, k, v)
	}
	switch level {
	case "error":
		logger.Error(event, attrs...)
	case "warn":
		logger.Warn(event, attrs...)
	default:
		logger.Info(event, attrs...)
	}
}

// ---- Langfuse ----------------------------------------------------------------------------
//
// Built on the OpenTelemetry Go SDK. Each request gets its own small TracerProvider that only
// collects its spans in memory (spanCollector); Flush then hands them to one shared OTLP/HTTP
// exporter in the background, so the answer never waits for Langfuse.
// Java comparison: the OpenTelemetry Java SDK with an OtlpHttpSpanExporter.

// LANGFUSE_TIMEOUT: how long one send to Langfuse may take.
const LANGFUSE_TIMEOUT = 10 * time.Second

// SERVICE_NAME: how the traces name this server .
const SERVICE_NAME = "kiko-mcp"

// spanCollector is a SpanExporter that only keeps the spans until Flush.
type spanCollector struct {
	mu    sync.Mutex
	spans []sdktrace.ReadOnlySpan
}

func (c *spanCollector) ExportSpans(_ context.Context, spans []sdktrace.ReadOnlySpan) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.spans = append(c.spans, spans...)
	return nil
}

func (c *spanCollector) Shutdown(context.Context) error { return nil }

func (c *spanCollector) take() []sdktrace.ReadOnlySpan {
	c.mu.Lock()
	defer c.mu.Unlock()
	spans := c.spans
	c.spans = nil
	return spans
}

type rootSpan struct {
	ctx   context.Context
	span  trace.Span
	attrs map[string]any // the trace's name, user and tags, copied onto its generations
	ended bool
}

// Telemetry collects the spans of one request and sends them at the end.
type Telemetry struct {
	cfg       Config
	tracer    trace.Tracer
	collected *spanCollector
	mu        sync.Mutex
	roots     map[string]*rootSpan // by trace id
}

func newTelemetry(cfg Config) *Telemetry {
	collected := &spanCollector{}
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(collected),
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", SERVICE_NAME))),
	)
	return &Telemetry{cfg: cfg, tracer: provider.Tracer(SERVICE_NAME), collected: collected, roots: map[string]*rootSpan{}}
}

// enabled: is Langfuse set up? (Both keys present.) Without it we still write logs.
func (t *Telemetry) enabled() bool {
	return t.cfg.LangfusePublicKey != "" && t.cfg.LangfuseSecretKey != ""
}

// Trace starts a trace (the root span) and returns its id.
func (t *Telemetry) Trace(name, userID string, metadata Row, tags []string) string {
	attrs := map[string]any{"langfuse.trace.name": name, "langfuse.observation.type": "span"}
	if userID != "" {
		attrs["langfuse.user.id"] = userID
	}
	if len(tags) > 0 {
		attrs["langfuse.trace.tags"] = jsonText(tags)
	}
	maps.Copy(attrs, prefixed("langfuse.trace.metadata.", metadata))
	ctx, span := t.tracer.Start(context.Background(), name,
		trace.WithSpanKind(trace.SpanKindServer), // we answer the assistant
		trace.WithAttributes(keyValues(attrs)...))
	traceID := span.SpanContext().TraceID().String()
	t.mu.Lock()
	t.roots[traceID] = &rootSpan{ctx: ctx, span: span, attrs: attrs}
	t.mu.Unlock()
	return traceID
}

// FinishTrace sets the trace's output (outcome, time taken) and level, and ends it.
func (t *Telemetry) FinishTrace(traceID string, output Row, level string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	root := t.roots[traceID]
	if root == nil || root.ended {
		return
	}
	root.span.SetAttributes(
		attribute.String("langfuse.observation.output", jsonText(output)),
		attribute.String("langfuse.observation.level", level))
	if level == "ERROR" {
		root.span.SetStatus(codes.Error, "")
	} else {
		root.span.SetStatus(codes.Ok, "")
	}
	root.span.End()
	root.ended = true
}

// Generation is an AI call inside a trace.
type Generation struct {
	Name          string
	Model         string
	Start, End    time.Time
	InputTokens   int
	OutputTokens  int
	Cost          Cost
	Level         string
	StatusMessage string
	Metadata      Row
}

func (t *Telemetry) Generation(traceID string, g Generation) {
	t.mu.Lock()
	root := t.roots[traceID]
	t.mu.Unlock()
	if root == nil {
		return
	}
	attrs := map[string]any{}
	for k, v := range root.attrs { // the trace's name, user and tags carry over
		if strings.HasPrefix(k, "langfuse.trace.") || k == "langfuse.user.id" {
			attrs[k] = v
		}
	}
	level := g.Level
	if level == "" {
		level = "DEFAULT"
	}
	attrs["langfuse.observation.type"] = "generation"
	attrs["langfuse.observation.model.name"] = g.Model
	attrs["langfuse.observation.usage_details"] = jsonText(Row{"input": g.InputTokens, "output": g.OutputTokens})
	attrs["langfuse.observation.cost_details"] = jsonText(g.Cost)
	attrs["langfuse.observation.level"] = level
	if g.StatusMessage != "" {
		attrs["langfuse.observation.status_message"] = g.StatusMessage
	}
	maps.Copy(attrs, prefixed("langfuse.observation.metadata.", g.Metadata))
	_, span := t.tracer.Start(root.ctx, g.Name,
		trace.WithSpanKind(trace.SpanKindClient), // we call the AI
		trace.WithTimestamp(g.Start),
		trace.WithAttributes(keyValues(attrs)...))
	if level == "ERROR" {
		span.SetStatus(codes.Error, g.StatusMessage)
	} else {
		span.SetStatus(codes.Ok, "")
	}
	span.End(trace.WithTimestamp(g.End))
}

// sending counts traces still on their way, so the server can wait for them when it stops.
var sending sync.WaitGroup

// One exporter for the whole server, so its HTTP connections are reused.
var (
	exporterOnce sync.Once
	exporter     sdktrace.SpanExporter
)

func langfuseExporter(cfg Config) sdktrace.SpanExporter {
	exporterOnce.Do(func() {
		auth := base64.StdEncoding.EncodeToString([]byte(cfg.LangfusePublicKey + ":" + cfg.LangfuseSecretKey))
		e, err := otlptracehttp.New(context.Background(),
			otlptracehttp.WithEndpointURL(cfg.LangfuseBaseURL+"/api/public/otel/v1/traces"),
			otlptracehttp.WithHeaders(map[string]string{
				"Authorization":                "Basic " + auth,
				"x-langfuse-ingestion-version": "4",
			}),
			otlptracehttp.WithTimeout(LANGFUSE_TIMEOUT),
		)
		if err != nil {
			logEvent("error", "langfuse_setup", Row{"error": err.Error()})
			return
		}
		exporter = e
	})
	return exporter
}

// Flush sends everything collected so far, in the background (a goroutine: Go's lightweight
// thread, like submitting to a Java ExecutorService). Never fails the request.
func (t *Telemetry) Flush() {
	t.mu.Lock()
	for _, root := range t.roots { // a trace not finished (a panic): send what there is
		if !root.ended {
			root.span.End()
			root.ended = true
		}
	}
	t.mu.Unlock()
	spans := t.collected.take()
	if !t.enabled() || len(spans) == 0 {
		return
	}
	e := langfuseExporter(t.cfg)
	if e == nil {
		return
	}
	sending.Add(1)
	go func() {
		defer sending.Done()
		ctx, cancel := context.WithTimeout(context.Background(), LANGFUSE_TIMEOUT)
		defer cancel()
		if err := e.ExportSpans(ctx, spans); err != nil {
			logEvent("error", "langfuse_failed", Row{"error": err.Error()})
		}
	}()
}

// keyValues: plain Go values → OpenTelemetry attributes (anything else as JSON text).
func keyValues(attrs map[string]any) []attribute.KeyValue {
	out := make([]attribute.KeyValue, 0, len(attrs))
	for k, v := range attrs {
		switch x := v.(type) {
		case string:
			out = append(out, attribute.String(k, x))
		case bool:
			out = append(out, attribute.Bool(k, x))
		case int:
			out = append(out, attribute.Int(k, x))
		case float64:
			out = append(out, attribute.Float64(k, x))
		default:
			out = append(out, attribute.String(k, jsonText(x)))
		}
	}
	return out
}

// prefixed: {"role": "teacher"} → {"<prefix>role": "teacher"}; non-plain values as JSON text.
func prefixed(prefix string, fields Row) map[string]any {
	out := map[string]any{}
	for k, v := range fields {
		switch v.(type) {
		case nil:
		case string, bool, int, float64:
			out[prefix+k] = v
		default:
			out[prefix+k] = jsonText(v)
		}
	}
	return out
}

func jsonText(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}
