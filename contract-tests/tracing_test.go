package contract

// Traces: with OTEL_EXPORTER_OTLP_ENDPOINT set, every request's spans go to that backend
// (a SERVER span per request, a span per tool call, a CLIENT span per Supabase call), carrying
// on a trace the caller started (traceparent). Langfuse gets only the requests that ran a tool.

import (
	"encoding/base64"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"
)

// hexID: protobuf turned into JSON gives ids in base64; traceparent and logs use hex.
func hexID(v any) string {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(v.(string)))
	if err != nil {
		return ""
	}
	return hex.EncodeToString(raw)
}

func otelSpansIn(t *testing.T, traceID string, want func([]Row) bool) []Row {
	t.Helper()
	if os.Getenv("KIKO_SERVER_URL") != "" {
		t.Skip("the server's trace settings are not ours (KIKO_SERVER_URL)")
	}
	var mine []Row
	for try := 0; try < 40; try++ {
		mine = nil
		for _, s := range world.OtelSpanList() {
			if hexID(s["traceId"]) == traceID {
				mine = append(mine, s)
			}
		}
		if want(mine) {
			return mine
		}
		time.Sleep(100 * time.Millisecond)
	}
	return mine
}

func named(spans []Row, name string) Row {
	for _, s := range spans {
		if s["name"] == name {
			return s
		}
	}
	return nil
}

// supabaseSpan: a CLIENT span for a call to the pretend Supabase.
func supabaseSpan(spans []Row) Row {
	for _, s := range spans {
		if p, _ := at(s, "attrs", "url.path").(string); strings.HasPrefix(p, "/rest/v1/") || strings.HasPrefix(p, "/auth/v1/") {
			return s
		}
	}
	return nil
}

func TestTracesGoToAnOpenTelemetryBackend(t *testing.T) {
	fresh(t)
	traceID := "4bf92f3577b34da6a3ce929d0e0e4736"
	extraHeaders[t.Name()] = map[string]string{"traceparent": "00-" + traceID + "-00f067aa0ba902b7-01"}
	a := api(t, "GET", "/me", ana, nil)
	status(t, a, 200)
	spans := otelSpansIn(t, traceID, func(s []Row) bool {
		return named(s, "GET /api/v1/me") != nil && named(s, "who_am_i") != nil && supabaseSpan(s) != nil
	})

	request, call := named(spans, "GET /api/v1/me"), named(spans, "who_am_i")
	if request == nil || call == nil {
		t.Fatalf("want the request's span and the tool call's span in trace %s, got %d spans", traceID, len(spans))
	}
	is(t, "carries on the caller's trace", hexID(request["parentSpanId"]), "00f067aa0ba902b7")
	is(t, "tool call inside the request", call["parentSpanId"], request["spanId"])
	is(t, "status", at(request, "attrs", "http.response.status_code"), "200")
	if s := supabaseSpan(spans); s == nil {
		t.Error("no span for the calls to Supabase (signing in, reading the teacher)")
	} else if strings.Contains(show(s), "?") {
		t.Errorf("a Supabase span holds a query string: %s", show(s))
	}
	// The log lines of that request carry the same trace id.
	found := false
	for _, line := range logLinesFor(t, a.Header.Get("X-Request-Id")) {
		if line["trace_id"] == traceID {
			found = true
		}
	}
	if !found {
		t.Errorf("the request's log lines don't have trace_id %s", traceID)
	}
}

func TestTracesHoldNoGameCodes(t *testing.T) {
	fresh(t)
	traceID := "5bf92f3577b34da6a3ce929d0e0e4737"
	extraHeaders[t.Name()] = map[string]string{"traceparent": "00-" + traceID + "-00f067aa0ba902b7-01"}
	send(t, "GET", "/play/quiz/SECRETCODE2", "", nil)
	spans := otelSpansIn(t, traceID, func(s []Row) bool { return len(s) > 0 })
	if len(spans) == 0 {
		t.Fatal("no span for the page")
	}
	for _, s := range spans {
		if strings.Contains(show(s), "SECRETCODE2") {
			t.Errorf("the game code is in a span: %s", show(s))
		}
	}
}

func TestLangfuseOnlyGetsToolCalls(t *testing.T) {
	fresh(t)
	traceID := "6bf92f3577b34da6a3ce929d0e0e4738"
	extraHeaders[t.Name()] = map[string]string{"traceparent": "00-" + traceID + "-00f067aa0ba902b7-01"}
	send(t, "GET", "/docs", "", nil)
	otelSpansIn(t, traceID, func(s []Row) bool { return len(s) > 0 }) // the request is over
	time.Sleep(300 * time.Millisecond)
	_, spans := world.Counts()
	for _, s := range spans {
		if hexID(s["traceId"]) == traceID {
			t.Errorf("a page view went to Langfuse: %s", show(s))
		}
	}
}
