package contract

// What the server writes in its logs: one line per request with a request id, the same id on
// every line of that request, and no names or emails (only account ids).

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// logLinesFor: the server's JSON log lines with this request id (waits a moment for them).
func logLinesFor(t *testing.T, requestID string) []Row {
	t.Helper()
	if os.Getenv("KIKO_SERVER_URL") != "" {
		t.Skip("the server's logs can't be read (KIKO_SERVER_URL)")
	}
	var lines []Row
	deadline := time.Now().Add(2 * time.Second)
	for {
		lines = nil
		for _, text := range strings.Split(serverLogs.String(), "\n") {
			var line Row
			if json.Unmarshal([]byte(text), &line) == nil && line["request_id"] == requestID {
				lines = append(lines, line)
			}
		}
		for _, line := range lines {
			if line["event"] == "request" {
				return lines
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no request line for %s in the logs", requestID)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestEveryRequestHasAnIdAndALogLine(t *testing.T) {
	fresh(t)
	a := api(t, "GET", "/me", ana, nil)
	status(t, a, 200)
	id := a.Header.Get("X-Request-Id")
	if id == "" {
		t.Fatal("no X-Request-Id header in the answer")
	}
	events := map[string]Row{}
	for _, line := range logLinesFor(t, id) {
		events[line["event"].(string)] = line
	}
	request, call := events["request"], events["call"]
	if request == nil || call == nil {
		t.Fatalf("expected a request line and a call line with id %s, got %v", id, events)
	}
	is(t, "method", request["method"], "GET")
	is(t, "route", request["route"], "/api/v1/me")
	is(t, "status", request["status"], float64(200))
	is(t, "call user_id", call["user_id"], anaID)
}

func TestLogsNameNobody(t *testing.T) {
	fresh(t)
	a := api(t, "GET", "/me", ana, nil)
	status(t, a, 200)
	username, _ := at(a.Body, "username").(string)
	for _, line := range logLinesFor(t, a.Header.Get("X-Request-Id")) {
		if _, has := line["teacher"]; has {
			t.Errorf("a %q line names the teacher: %v", line["event"], line)
		}
		raw, _ := json.Marshal(line)
		if username != "" && strings.Contains(string(raw), `"`+username+`"`) {
			t.Errorf("a %q line has the username %q: %s", line["event"], username, raw)
		}
		if strings.Contains(string(raw), "@") {
			t.Errorf("a %q line has what looks like an email: %s", line["event"], raw)
		}
	}
}

func TestARequestIdFromAProxyIsKept(t *testing.T) {
	extraHeaders[t.Name()] = map[string]string{"X-Request-Id": "from-the-proxy-123"}
	a := send(t, "GET", "/health", "", nil)
	is(t, "request id", a.Header.Get("X-Request-Id"), "from-the-proxy-123")

	extraHeaders[t.Name()] = map[string]string{"X-Request-Id": "bad id <script>"}
	a = send(t, "GET", "/health", "", nil)
	if got := a.Header.Get("X-Request-Id"); got == "" || got == "bad id <script>" {
		t.Errorf("a strange request id should be replaced, got %q", got)
	}
}

func TestGameCodesAreNotLogged(t *testing.T) {
	a := send(t, "GET", "/play/quiz/SECRETCODE1", "", nil)
	for _, line := range logLinesFor(t, a.Header.Get("X-Request-Id")) {
		raw, _ := json.Marshal(line)
		if strings.Contains(string(raw), "SECRETCODE1") {
			t.Errorf("the game code is in the logs: %s", raw)
		}
	}
}
