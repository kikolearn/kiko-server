package main

// Logs and Langfuse traces.
//
// Logs: one JSON line per event on standard output. Most hosts (Cloud Run, Fly, Docker) collect
// these; the level is in a "severity" field, which Google Cloud Logging understands.
//
// Traces (OpenTelemetry): see "Tracing" below. In Langfuse every tool call is a TRACE; an AI call
// inside it is a GENERATION (a child span with model, tokens and cost), sent to Langfuse's
// /api/public/otel/v1/traces (OTLP/HTTP, protobuf).

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// ---- Logs ------------------------------------------------------------------------------

// logLevel: the lowest level written (LOG_LEVEL setting; info by default). Java comparison: the
// root logger's level in logback.xml.
var logLevel = new(slog.LevelVar)

var logger = slog.New(requestIDHandler{slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel, ReplaceAttr: cloudLoggingNames})})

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

// requestIDHandler adds the request's id (and trace id) to every line written while that request
// runs, so all the lines of one request can be found together (jsonPayload.request_id="..."). Java comparison:
// an MDC value in logback.
type requestIDHandler struct{ slog.Handler }

func (h requestIDHandler) Handle(ctx context.Context, r slog.Record) error {
	if id := requestIDFrom(ctx); id != "" {
		r.AddAttrs(slog.String("request_id", id))
	}
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		r.AddAttrs(slog.String("trace_id", sc.TraceID().String())) // the trace, in Langfuse or any OpenTelemetry backend
	}
	return h.Handler.Handle(ctx, r)
}

func (h requestIDHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return requestIDHandler{h.Handler.WithAttrs(attrs)}
}

func (h requestIDHandler) WithGroup(name string) slog.Handler {
	return requestIDHandler{h.Handler.WithGroup(name)}
}

// logEvent writes one line, e.g. logEvent("info", "call", Row{"name": "who_am_i"}).
func logEvent(level, event string, fields Row) {
	logEventCtx(context.Background(), level, event, fields)
}

// logEventCtx is logEvent inside a request: the line also gets the request's id.
// Levels: "debug", "info", "warn", "error".
func logEventCtx(ctx context.Context, level, event string, fields Row) {
	attrs := make([]any, 0, len(fields)*2)
	for k, v := range fields {
		attrs = append(attrs, k, v)
	}
	switch level {
	case "error":
		logger.ErrorContext(ctx, event, attrs...)
	case "warn":
		logger.WarnContext(ctx, event, attrs...)
	case "debug":
		logger.DebugContext(ctx, event, attrs...)
	default:
		logger.InfoContext(ctx, event, attrs...)
	}
}

// parseLogLevel reads the LOG_LEVEL setting: debug, info (the default), warn or error.
func parseLogLevel(v string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return slog.LevelInfo, fmt.Errorf("LOG_LEVEL must be debug, info, warn or error")
}

// ---- Request ids and the request log ------------------------------------------------------

// REQUEST_ID_HEADER: the header that carries a request's id, in and out. An id sent by a proxy
// in front is kept (if it looks like an id); otherwise the server makes one.
const REQUEST_ID_HEADER = "X-Request-Id"

// MAX_REQUEST_ID_LENGTH: a longer id sent by a caller is replaced by our own.
const MAX_REQUEST_ID_LENGTH = 64

type requestIDKey struct{}

func requestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

func withRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// requestIDFor: the caller's id when it is a plain one (letters, digits, - _ .), else a new one.
func requestIDFor(r *http.Request) string {
	id := r.Header.Get(REQUEST_ID_HEADER)
	ok := id != "" && len(id) <= MAX_REQUEST_ID_LENGTH
	for _, c := range id {
		if !plainIDChar(c) {
			ok = false
			break
		}
	}
	if ok {
		return id
	}
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func plainIDChar(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.'
}

// statusRecorder remembers the status code a handler wrote, for the request log line.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the real writer (flushing, deadlines).
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// routeFor: the path for the request log, with game codes hidden (a code lets anyone join).
func routeFor(path string) string {
	for _, prefix := range []string{"/play/quiz/", "/play/tour/"} {
		if rest, ok := strings.CutPrefix(path, prefix); ok && rest != "" {
			code, more, _ := strings.Cut(rest, "/")
			if code != "" {
				if more != "" {
					return prefix + "{code}/" + more
				}
				return prefix + "{code}"
			}
		}
	}
	return path
}

// logRequests: one "request" line per request (method, route, status, ms) and a request id on
// every line written inside it. Java comparison: a servlet filter with an access log.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		id := requestIDFor(r)
		w.Header().Set(REQUEST_ID_HEADER, id)
		// Browsers must take every answer (JSON included) as the type it says it is.
		w.Header().Set("X-Content-Type-Options", "nosniff")
		ctx := withRequestID(r.Context(), id)
		rec := &statusRecorder{ResponseWriter: w}
		defer func() {
			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}
			level := "info"
			if status >= 500 {
				level = "warn" // the error itself has its own line
			}
			if r.URL.Path == "/health" {
				level = "debug" // health checks every few seconds would drown everything else
			}
			logEventCtx(ctx, level, "request", Row{
				"method": r.Method, "route": routeFor(r.URL.Path), "status": status,
				"ms": time.Since(started).Milliseconds(),
			})
		}()
		next.ServeHTTP(rec, r.WithContext(ctx))
	})
}

// ---- Tracing (OpenTelemetry) ---------------------------------------------------------------
//
// One TracerProvider for the whole server, built at start-up (setupTracing). Spans:
//   - one SERVER span per request ("GET /api/v1/me"), carrying on a trace the caller started
//     (an incoming `traceparent` header, W3C Trace Context);
//   - one span per tool call (the Langfuse "trace": name, user, tags), a child of the request's;
//   - one CLIENT span per call to Supabase (and the AI), children of the tool call's;
//   - one GENERATION span per AI call, with model, tokens and cost.
// Where they go:
//   - OTEL_EXPORTER_OTLP_ENDPOINT (or OTEL_EXPORTER_OTLP_TRACES_ENDPOINT) set: every span, to any
//     OpenTelemetry backend (Jaeger, Tempo, Honeycomb, Grafana...), in batches. The standard
//     OTEL_EXPORTER_OTLP_* settings (headers, protocol) apply.
//   - Langfuse keys set: only the requests that ran a tool, sent as soon as the request ends.
// Spans never hold what people typed, names or internet addresses: just methods, routes (game
// codes hidden), status codes, tool names, account ids, models and token counts.
// Java comparison: the OpenTelemetry Java SDK with two span processors.

// LANGFUSE_TIMEOUT: how long one send to Langfuse may take.
const LANGFUSE_TIMEOUT = 10 * time.Second

// SERVICE_NAME: how traces name this server (OTEL_SERVICE_NAME changes it).
const SERVICE_NAME = "kiko-server"

// TRACER_NAME: the instrumentation scope of our own spans.
const TRACER_NAME = "github.com/kikolearn/kiko-server"

// tracerProvider: until setupTracing runs (e.g. in unit tests) a provider that sends nowhere,
// so trace ids are still real.
var tracerProvider = sdktrace.NewTracerProvider()

func tracer() trace.Tracer { return tracerProvider.Tracer(TRACER_NAME) }

// setupTracing builds the server's TracerProvider. stop sends what is left (call it at the end).
func setupTracing(cfg Config) (stop func(context.Context), err error) {
	name := env("OTEL_SERVICE_NAME", SERVICE_NAME)
	options := []sdktrace.TracerProviderOption{
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", name))),
	}
	if otlpWanted() {
		e, err := otlptracehttp.New(context.Background()) // reads the OTEL_EXPORTER_OTLP_* settings
		if err != nil {
			return nil, fmt.Errorf("setting up OTEL_EXPORTER_OTLP_ENDPOINT: %w", err)
		}
		options = append(options, sdktrace.WithBatcher(e))
	}
	if cfg.LangfusePublicKey != "" && cfg.LangfuseSecretKey != "" {
		e, err := newLangfuseExporter(cfg)
		if err != nil {
			return nil, fmt.Errorf("setting up Langfuse: %w", err)
		}
		options = append(options, sdktrace.WithSpanProcessor(newLangfuseProcessor(e)))
	}
	provider := sdktrace.NewTracerProvider(options...)
	tracerProvider = provider
	return func(ctx context.Context) { _ = provider.Shutdown(ctx) }, nil
}

// otlpWanted: is a general OpenTelemetry backend set up?
func otlpWanted() bool {
	return os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "" || os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT") != ""
}

func newLangfuseExporter(cfg Config) (sdktrace.SpanExporter, error) {
	auth := base64.StdEncoding.EncodeToString([]byte(cfg.LangfusePublicKey + ":" + cfg.LangfuseSecretKey))
	return otlptracehttp.New(context.Background(),
		otlptracehttp.WithEndpointURL(cfg.LangfuseBaseURL+"/api/public/otel/v1/traces"),
		otlptracehttp.WithHeaders(map[string]string{
			"Authorization":                "Basic " + auth,
			"x-langfuse-ingestion-version": "4",
		}),
		otlptracehttp.WithTimeout(LANGFUSE_TIMEOUT),
	)
}

// langfuseProcessor keeps each request's spans until the request's own first span ends, then
// sends them to Langfuse in the background if a tool ran (so page views and health checks never
// become Langfuse traces). Langfuse needs the trace's first span, so the whole request goes.
type langfuseProcessor struct {
	exporter sdktrace.SpanExporter
	mu       sync.Mutex
	pending  map[trace.TraceID][]sdktrace.ReadOnlySpan
	sending  sync.WaitGroup
}

func newLangfuseProcessor(e sdktrace.SpanExporter) *langfuseProcessor {
	return &langfuseProcessor{exporter: e, pending: map[trace.TraceID][]sdktrace.ReadOnlySpan{}}
}

func (p *langfuseProcessor) OnStart(context.Context, sdktrace.ReadWriteSpan) {}

func (p *langfuseProcessor) OnEnd(s sdktrace.ReadOnlySpan) {
	id := s.SpanContext().TraceID()
	p.mu.Lock()
	spans := append(p.pending[id], s)
	localRoot := !s.Parent().IsValid() || s.Parent().IsRemote()
	if !localRoot {
		p.pending[id] = spans
		p.mu.Unlock()
		return
	}
	delete(p.pending, id)
	p.mu.Unlock()
	if !slices.ContainsFunc(spans, isLangfuseSpan) {
		return
	}
	p.sending.Add(1)
	go func() { // a goroutine (like a Java ExecutorService task): the answer never waits for Langfuse
		defer p.sending.Done()
		ctx, cancel := context.WithTimeout(context.Background(), LANGFUSE_TIMEOUT)
		defer cancel()
		if err := p.exporter.ExportSpans(ctx, spans); err != nil {
			langfuseFailures.report(err)
		}
	}()
}

func isLangfuseSpan(s sdktrace.ReadOnlySpan) bool {
	for _, a := range s.Attributes() {
		if a.Key == "langfuse.observation.type" {
			return true
		}
	}
	return false
}

func (p *langfuseProcessor) Shutdown(ctx context.Context) error {
	p.sending.Wait()
	return p.exporter.Shutdown(ctx)
}

func (p *langfuseProcessor) ForceFlush(context.Context) error {
	p.sending.Wait()
	return nil
}

// traceRequests starts the SERVER span of each request (not for /health), carrying on the
// caller's trace when it sent a `traceparent` header.
func traceRequests(next http.Handler) http.Handler {
	propagator := propagation.TraceContext{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			next.ServeHTTP(w, r)
			return
		}
		ctx := propagator.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		route := routeFor(r.URL.Path)
		ctx, span := tracer().Start(ctx, r.Method+" "+route,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(
				attribute.String("http.request.method", r.Method),
				attribute.String("url.path", route),
			))
		defer span.End()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r.WithContext(ctx))
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		span.SetAttributes(attribute.Int("http.response.status_code", status))
		if status >= 500 {
			span.SetStatus(codes.Error, "")
		}
	})
}

// tracedTransport makes a CLIENT span for each call the server makes (Supabase, the AI), with
// the method, host and path only (no query: it can hold what was searched for).
type tracedTransport struct{ base http.RoundTripper }

func (t tracedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	ctx, span := tracer().Start(r.Context(), r.Method+" "+r.URL.Host,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("http.request.method", r.Method),
			attribute.String("server.address", r.URL.Hostname()),
			attribute.String("url.path", r.URL.Path),
		))
	defer span.End()
	resp, err := t.base.RoundTrip(r.WithContext(ctx))
	if err != nil {
		span.SetStatus(codes.Error, "no answer")
		return resp, err
	}
	span.SetAttributes(attribute.Int("http.response.status_code", resp.StatusCode))
	if resp.StatusCode >= 500 {
		span.SetStatus(codes.Error, "")
	}
	return resp, nil
}

// ---- Langfuse traces and generations ---------------------------------------------------------

type rootSpan struct {
	ctx   context.Context
	span  trace.Span
	attrs map[string]any // the trace's name, user and tags, copied onto its generations
	ended bool
}

// Telemetry keeps the tool-call spans of one request, so a span left open (a panic) is still
// ended (Flush).
type Telemetry struct {
	mu    sync.Mutex
	roots map[string]*rootSpan // by span id
}

func newTelemetry(Config) *Telemetry {
	return &Telemetry{roots: map[string]*rootSpan{}}
}

// Trace starts a tool call's span (Langfuse: the trace, with its name, user and tags). It
// returns the context to run the call in and the span's key for FinishTrace and Generation.
func (t *Telemetry) Trace(ctx context.Context, name, userID string, metadata Row, tags []string) (context.Context, string) {
	attrs := map[string]any{"langfuse.trace.name": name, "langfuse.observation.type": "span"}
	if userID != "" {
		attrs["langfuse.user.id"] = userID
	}
	if len(tags) > 0 {
		attrs["langfuse.trace.tags"] = jsonText(tags)
	}
	maps.Copy(attrs, prefixed("langfuse.trace.metadata.", metadata))
	ctx, span := tracer().Start(ctx, name, trace.WithAttributes(keyValues(attrs)...))
	key := span.SpanContext().SpanID().String()
	t.mu.Lock()
	t.roots[key] = &rootSpan{ctx: ctx, span: span, attrs: attrs}
	t.mu.Unlock()
	return ctx, key
}

// FinishTrace sets the trace's output (outcome, time taken) and level, and ends it.
func (t *Telemetry) FinishTrace(key string, output Row, level string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	root := t.roots[key]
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

func (t *Telemetry) Generation(key string, g Generation) {
	t.mu.Lock()
	root := t.roots[key]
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
	_, span := tracer().Start(root.ctx, g.Name,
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

// Flush ends any tool-call span left open (after a panic), so its trace is still sent.
func (t *Telemetry) Flush() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, root := range t.roots {
		if !root.ended {
			root.span.End()
			root.ended = true
		}
	}
}

// LANGFUSE_FAILURE_LOG_EVERY: when Langfuse is down, its first failure is logged, then at most
// one line this often (saying how many failures there were since), not one line per request.
const LANGFUSE_FAILURE_LOG_EVERY = 5 * time.Minute

var langfuseFailures = &failureLog{every: LANGFUSE_FAILURE_LOG_EVERY}

// failureLog writes "langfuse_failed" now and then instead of for every failure.
type failureLog struct {
	mu      sync.Mutex
	every   time.Duration
	last    time.Time
	skipped int
}

func (f *failureLog) report(err error) {
	f.mu.Lock()
	now := time.Now()
	if !f.last.IsZero() && now.Sub(f.last) < f.every {
		f.skipped++
		f.mu.Unlock()
		return
	}
	skipped := f.skipped
	f.last, f.skipped = now, 0
	f.mu.Unlock()
	logEvent("error", "langfuse_failed", Row{"error": err.Error(), "failures_not_logged": skipped})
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
