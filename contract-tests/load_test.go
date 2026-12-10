//go:build load

package contract

// Load test (vegeta): many teachers at once against a COPY of the server started here, with
// the pretend Supabase, Claude and Langfuse. Never point it at the live server.
//
//	go test -tags load -run TestLoad -v ./...
//
// Runs nightly (.github/workflows/nightly.yml). The limits stay on: like real use, the calls
// come from many teachers and many addresses, so no one goes over 60 a minute.
// Note: the pretend Supabase answers one request at a time, so very high rates measure it
// more than the server.
//
// Java comparison: like a Gatling or JMeter run, written as a Go test.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	vegeta "github.com/tsenart/vegeta/v12/lib"
)

// Settings
const (
	LOAD_RATE       = 40               // requests a second
	LOAD_DURATION   = 30 * time.Second // how long
	LOAD_TEACHERS   = 300              // different teachers (each well under 60 calls a minute)
	LOAD_ADDRESSES  = 300              // different addresses (each well under 120 a minute)
	LOAD_MAX_P99    = 1 * time.Second  // 99% of answers must be faster than this
	LOAD_MAX_ERRORS = 0.0              // share of failed requests allowed
)

// loadTargets: what a busy morning looks like, mostly reads plus some changes and MCP calls.
func loadTargets() vegeta.Targeter {
	quiz, _ := json.Marshal(quizSet())
	whoAmI, _ := json.Marshal(Row{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": Row{"name": "who_am_i", "arguments": Row{}}})
	listSets, _ := json.Marshal(Row{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": Row{"name": "list_quiz_sets", "arguments": Row{}}})
	mix := []vegeta.Target{
		{Method: "GET", URL: serverURL + "/api/v1/me"},
		{Method: "GET", URL: serverURL + "/api/v1/classes"},
		{Method: "GET", URL: serverURL + "/api/v1/quiz-sets"},
		{Method: "GET", URL: serverURL + "/api/v1/tours"},
		{Method: "POST", URL: serverURL + "/api/v1/quiz-sets", Body: quiz},
		{Method: "POST", URL: serverURL + "/mcp", Body: whoAmI},
		{Method: "POST", URL: serverURL + "/mcp", Body: listSets},
	}
	n := 0
	return func(t *vegeta.Target) error {
		*t = mix[n%len(mix)]
		t.Header = http.Header{
			"Authorization":   {fmt.Sprintf("Bearer tok-teacher-load%d-%d", n%LOAD_TEACHERS, os.Getpid())},
			"Content-Type":    {"application/json"},
			"Accept":          {"application/json, text/event-stream"},
			"X-Forwarded-For": {fmt.Sprintf("10.9.%d.%d", (n/250)%LOAD_ADDRESSES, n%250+1)},
		}
		n++
		return nil
	}
}

func TestLoad(t *testing.T) {
	world.Reset()
	attacker := vegeta.NewAttacker(vegeta.Timeout(10 * time.Second))
	var metrics vegeta.Metrics
	for res := range attacker.Attack(loadTargets(), vegeta.Rate{Freq: LOAD_RATE, Per: time.Second}, LOAD_DURATION, "load") {
		metrics.Add(res)
	}
	metrics.Close()

	t.Logf("requests %d, success %.1f%%, latency p50 %s p95 %s p99 %s max %s, status codes %v",
		metrics.Requests, metrics.Success*100, metrics.Latencies.P50, metrics.Latencies.P95,
		metrics.Latencies.P99, metrics.Latencies.Max, metrics.StatusCodes)
	if failed := 1 - metrics.Success; failed > LOAD_MAX_ERRORS {
		t.Errorf("%.1f%% of requests failed (allowed %.1f%%); first errors: %v", failed*100, LOAD_MAX_ERRORS*100, first(metrics.Errors, 5))
	}
	if metrics.Latencies.P99 > LOAD_MAX_P99 {
		t.Errorf("p99 latency %s is over %s", metrics.Latencies.P99, LOAD_MAX_P99)
	}
}

func first(list []string, n int) []string {
	if len(list) > n {
		return list[:n]
	}
	return list
}
