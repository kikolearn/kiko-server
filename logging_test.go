package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// captureLogs points the logger at a buffer for one test.
func captureLogs(t *testing.T, level slog.Level) *bytes.Buffer {
	var buf bytes.Buffer
	old, oldLevel := logger, logLevel.Level()
	logLevel.Set(level)
	logger = slog.New(requestIDHandler{slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: logLevel, ReplaceAttr: cloudLoggingNames})})
	t.Cleanup(func() { logger = old; logLevel.Set(oldLevel) })
	return &buf
}

func lines(buf *bytes.Buffer) []map[string]any {
	var out []map[string]any
	for _, text := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var line map[string]any
		if json.Unmarshal([]byte(text), &line) == nil {
			out = append(out, line)
		}
	}
	return out
}

func TestParseLogLevel(t *testing.T) {
	for in, want := range map[string]slog.Level{"": slog.LevelInfo, "INFO": slog.LevelInfo, "debug": slog.LevelDebug, " warn ": slog.LevelWarn, "warning": slog.LevelWarn, "error": slog.LevelError} {
		got, err := parseLogLevel(in)
		if err != nil || got != want {
			t.Errorf("parseLogLevel(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	if _, err := parseLogLevel("loud"); err == nil {
		t.Error("parseLogLevel(\"loud\") should fail")
	}
}

func TestRequestIDFor(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set(REQUEST_ID_HEADER, "abc-123_x.y")
	if got := requestIDFor(r); got != "abc-123_x.y" {
		t.Errorf("a plain id should be kept, got %q", got)
	}
	for _, bad := range []string{"has space", "<script>", strings.Repeat("a", MAX_REQUEST_ID_LENGTH+1), "naïve"} {
		r.Header.Set(REQUEST_ID_HEADER, bad)
		if got := requestIDFor(r); got == bad || len(got) != 24 {
			t.Errorf("id %q should be replaced by a new one, got %q", bad, got)
		}
	}
	r.Header.Del(REQUEST_ID_HEADER)
	if a, b := requestIDFor(r), requestIDFor(r); a == b {
		t.Error("new ids should differ")
	}
}

func TestRouteForHidesGameCodes(t *testing.T) {
	for in, want := range map[string]string{
		"/play/quiz/ABC123":        "/play/quiz/{code}",
		"/play/tour/ABC123/stop/2": "/play/tour/{code}/stop/2",
		"/play/quiz/":              "/play/quiz/",
		"/api/v1/me":               "/api/v1/me",
		"/play":                    "/play",
	} {
		if got := routeFor(in); got != want {
			t.Errorf("routeFor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLogRequests(t *testing.T) {
	buf := captureLogs(t, slog.LevelInfo)
	handler := logRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logEventCtx(r.Context(), "info", "inside", nil)
		w.WriteHeader(http.StatusTeapot)
	}))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/play/quiz/SECRET", nil))
	id := w.Header().Get(REQUEST_ID_HEADER)
	got := lines(buf)
	if len(got) != 2 {
		t.Fatalf("want 2 lines, got %v", got)
	}
	for _, line := range got {
		if line["request_id"] != id {
			t.Errorf("line %v should have request_id %q", line, id)
		}
	}
	request := got[1]
	if request["event"] != "request" || request["method"] != "POST" || request["route"] != "/play/quiz/{code}" || request["status"] != float64(418) {
		t.Errorf("unexpected request line %v", request)
	}
	if strings.Contains(buf.String(), "SECRET") {
		t.Error("the game code should not be logged")
	}
}

func TestHealthChecksAreLoggedOnlyAtDebug(t *testing.T) {
	buf := captureLogs(t, slog.LevelInfo)
	handler := logRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/health", nil))
	if buf.Len() != 0 {
		t.Errorf("a health check should not be logged at info: %s", buf)
	}
}

func TestDebugLinesOnlyWithLogLevelDebug(t *testing.T) {
	buf := captureLogs(t, slog.LevelInfo)
	logEventCtx(context.Background(), "debug", "details", nil)
	if buf.Len() != 0 {
		t.Errorf("debug lines should be hidden at info: %s", buf)
	}
	logLevel.Set(slog.LevelDebug)
	logEventCtx(context.Background(), "debug", "details", nil)
	if got := lines(buf); len(got) != 1 || got[0]["severity"] != "DEBUG" {
		t.Errorf("want one DEBUG line, got %v", got)
	}
}

func TestDatabaseWordsOnlyAtDebug(t *testing.T) {
	buf := captureLogs(t, slog.LevelInfo)
	raw := []byte(`{"code":"23505","message":"duplicate key","details":"Key (name)=(Maria Rossi) already exists."}`)
	_ = friendlyError(context.Background(), 409, raw)
	if strings.Contains(buf.String(), "Maria") {
		t.Errorf("the database's own words should only be logged at debug: %s", buf)
	}
	if !strings.Contains(buf.String(), `"database_refused"`) || !strings.Contains(buf.String(), "23505") {
		t.Errorf("the warning line should still say what happened: %s", buf)
	}
	logLevel.Set(slog.LevelDebug)
	_ = friendlyError(context.Background(), 409, raw)
	if !strings.Contains(buf.String(), "Maria") {
		t.Errorf("at debug the details should be there: %s", buf)
	}
}

func TestLangfuseFailuresAreNotLoggedEveryTime(t *testing.T) {
	buf := captureLogs(t, slog.LevelInfo)
	f := &failureLog{every: time.Hour}
	for range 5 {
		f.report(errors.New("connection refused"))
	}
	if got := lines(buf); len(got) != 1 {
		t.Fatalf("want 1 line for 5 failures, got %d", len(got))
	}
	f.last = time.Now().Add(-2 * time.Hour)
	f.report(errors.New("connection refused"))
	got := lines(buf)
	if len(got) != 2 || got[1]["failures_not_logged"] != float64(4) {
		t.Errorf("the next line should count the 4 not logged, got %v", got)
	}
}
