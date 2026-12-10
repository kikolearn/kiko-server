package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"
)

// Every call writes one JSON log line with the fields Cloud Logging filters on.
func TestCallLogLine(t *testing.T) {
	var out bytes.Buffer
	saved := logger
	logger = slog.New(slog.NewJSONHandler(&out, &slog.HandlerOptions{ReplaceAttr: cloudLoggingNames}))
	defer func() { logger = saved }()

	caller := &Caller{UserID: "u-1", ClientID: "chatgpt"} // not a teacher: refused before any network
	_, err := runCall(context.Background(), Config{}, caller, newTelemetry(Config{}), "create_quiz_set", CHANGE, nil, func(*Call) (any, error) { return nil, nil })
	if err == nil {
		t.Fatal("a student was let through")
	}
	var line map[string]any
	if err := json.Unmarshal(out.Bytes(), &line); err != nil {
		t.Fatalf("not one JSON line: %q", out.String())
	}
	for key, want := range map[string]any{"severity": "INFO", "event": "call", "tool": "create_quiz_set", "kind": "change", "outcome": "refused", "user_id": "u-1", "role": "not a teacher", "client": "chatgpt", "status": float64(403)} {
		if line[key] != want {
			t.Errorf("%s = %v, want %v", key, line[key], want)
		}
	}
	for _, key := range []string{"duration_ms", "trace_id", "teacher"} {
		if _, ok := line[key]; !ok {
			t.Errorf("no %s in %v", key, line)
		}
	}
}
