package contract

// Starting the server under test. Like a JUnit @BeforeAll that boots the app once for the
// whole class, TestMain runs once: it starts the pretend services, then the server, runs every
// test, and stops both.
//
// It builds and runs the server in the folder above (the repository root).
// KIKO_DB=real swaps the pretend database for a real Postgres + PostgREST in Docker (real_db.go).
// KIKO_SERVER_URL=http://… tests a server that is already running; point that server at the
// pretend services printed below.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// Settings
const (
	// How long the server may take to start (it is built first).
	SERVER_START_TIMEOUT = 90 * time.Second
	// The app address the server puts in links (APP_URL).
	TEST_APP_URL = "https://app.test"
)

var (
	world     *FakeWorld
	serverURL string
)

func TestMain(m *testing.M) {
	world = NewFakeWorld()
	if os.Getenv("KIKO_DB") == "real" {
		db, err := StartRealDB()
		if err != nil {
			fmt.Fprintln(os.Stderr, "could not start the real database:", err)
			world.Close()
			os.Exit(1)
		}
		world.db = db
		fmt.Println("using the real database (Postgres + PostgREST)")
	} else {
		fmt.Println("NOTE: the tests that need the real database (the web player, the teacher pages, row-level")
		fmt.Println("security, calls at once) are SKIPPED. Run them with Docker: KIKO_DB=real go test ./...")
	}
	stop, err := startServer()
	if err != nil {
		fmt.Fprintln(os.Stderr, "could not start the server under test:", err)
		world.Close()
		os.Exit(1)
	}
	code := m.Run()
	stop()
	world.Close()
	// KIKO_RACE=1: the server ran with Go's race detector; any race it saw fails the run.
	if logs := serverLogs.String(); strings.Contains(logs, "WARNING: DATA RACE") {
		fmt.Fprintln(os.Stderr, "the race detector found a data race in the server:")
		fmt.Fprintln(os.Stderr, logs[strings.Index(logs, "WARNING: DATA RACE"):])
		code = 1
	}
	os.Exit(code)
}

// startServer starts the server under test and waits until /health answers.
func startServer() (stop func(), err error) {
	if url := os.Getenv("KIKO_SERVER_URL"); url != "" {
		serverURL = strings.TrimSuffix(url, "/")
		fmt.Println("testing the server at", serverURL, "; pretend services at", world.URL())
		return func() {}, waitForHealth()
	}
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	serverURL = fmt.Sprintf("http://127.0.0.1:%d", port)
	fake := world.URL()
	vars := map[string]string{
		"SUPABASE_URL":             fake,
		"SUPABASE_PUBLISHABLE_KEY": "sb_publishable_contract_tests",
		"LANGFUSE_BASE_URL":        fake,
		"ANTHROPIC_BASE_URL":       fake,
		"PLACE_SEARCH_URL":         fake + "/nominatim",
		"OVERPASS_URL":             fake + "/overpass",
		"APP_URL":                  TEST_APP_URL,
		"PUBLIC_URL":               serverURL,
		"ANTHROPIC_API_KEY":        "sk-ant-test",
		"LANGFUSE_PUBLIC_KEY":      "pk-lf-test",
		"LANGFUSE_SECRET_KEY":      "sk-lf-test",
		// A general OpenTelemetry backend too, sending batches every 100 ms instead of 5 s.
		"OTEL_EXPORTER_OTLP_ENDPOINT": fake + "/otel",
		"OTEL_BSP_SCHEDULE_DELAY":     "100",
	}
	cmd, err := goServer(port, vars)
	if err != nil {
		return nil, err
	}
	ownGroup(cmd) // so stop() ends the server and everything it started
	logs := &serverLogs
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	stop = func() { stopGroup(cmd); _ = cmd.Wait() }
	if err := waitForHealth(); err != nil {
		stop()
		return nil, fmt.Errorf("%w\nthe server said:\n%s", err, logs.String())
	}
	return stop, nil
}

// serverLogs: everything the server under test wrote (empty when testing a server at
// KIKO_SERVER_URL). Safe to read while the server writes.
var serverLogs lockedBuffer

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// goServer builds the server and runs it with these settings, as environment variables.
func goServer(port int, vars map[string]string) (*exec.Cmd, error) {
	dir, _ := filepath.Abs("..")
	binary := filepath.Join(os.TempDir(), fmt.Sprintf("kiko-server-test-%d%s", os.Getpid(), exeSuffix()))
	args := []string{"build", "-o", binary}
	if os.Getenv("KIKO_RACE") == "1" { // the race detector: slower, but finds two goroutines touching the same data
		args = append(args, "-race")
	}
	build := exec.Command("go", append(args, ".")...)
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("go build: %w\n%s", err, out)
	}
	cmd := exec.Command(binary)
	// ADDRESS_HEADER=X-Forwarded-For, as behind Cloud Run or Caddy (send sets both headers), so each
	// test can have its own address.
	cmd.Env = append(os.Environ(), "PORT="+fmt.Sprint(port), "ADDRESS_HEADER=X-Forwarded-For")
	for k, v := range vars {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	return cmd, nil
}

func waitForHealth() error {
	deadline := time.Now().Add(SERVER_START_TIMEOUT)
	for time.Now().Before(deadline) {
		resp, err := http.Get(serverURL + "/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == 200 {
				return nil
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("no answer from %s/health after %s", serverURL, SERVER_START_TIMEOUT)
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// ---- Calling the server ----------------------------------------------------------------

// Answer is one HTTP answer: status, headers and the JSON body (nil when empty).
type Answer struct {
	Status int
	Header http.Header
	Body   any
}

// Obj is the body as a JSON object (fails the test if it isn't one).
func (a Answer) Obj(t *testing.T) Row {
	t.Helper()
	m, ok := a.Body.(map[string]any)
	if !ok {
		t.Fatalf("expected a JSON object, got %#v", a.Body)
	}
	return m
}

// List is the body as a JSON array.
func (a Answer) List(t *testing.T) []any {
	t.Helper()
	l, ok := a.Body.([]any)
	if !ok {
		t.Fatalf("expected a JSON array, got %#v", a.Body)
	}
	return l
}

// send makes one request. token "" = not signed in. body nil = no body.
func send(t *testing.T, method, path, token string, body any) Answer {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, serverURL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	// Each test comes from its own pretend address, so the per-address limit (120 a minute)
	// counts one test, not the whole suite. A host's front end (Cloud Run, a proxy) adds the
	// address it saw at the END of X-Forwarded-For.
	req.Header.Set("X-Forwarded-For", addressFor(t))
	for k, v := range extraHeaders[t.Name()] {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var parsed any
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &parsed); err != nil {
			parsed = string(raw)
		}
	}
	return Answer{resp.StatusCode, resp.Header, parsed}
}

var (
	addressesMu sync.Mutex
	addresses   = map[string]string{}
)

// addressFor gives each test (by its top-level name) its own made-up IP address.
// extraHeaders: headers a test adds to (or changes in) every request it sends, by test name.
var extraHeaders = map[string]map[string]string{}

func addressFor(t *testing.T) string {
	name, _, _ := strings.Cut(t.Name(), "/")
	addressesMu.Lock()
	defer addressesMu.Unlock()
	if a, ok := addresses[name]; ok {
		return a
	}
	n := len(addresses) + 1
	a := fmt.Sprintf("10.0.%d.%d", n/250, n%250+1)
	addresses[name] = a
	return a
}

// api calls the web API: api(t, "GET", "/me", "tok-ana", nil) → /api/v1/me.
func api(t *testing.T, method, path, token string, body any) Answer {
	t.Helper()
	return send(t, method, "/api/v1"+path, token, body)
}

// ToolResult is what an MCP tools/call gave back.
type ToolResult struct {
	IsError bool
	Text    string
	Data    any // Text parsed as JSON, when it is JSON
	Raw     Row // the whole "result" object (structuredContent, …)
}

// rpc sends one JSON-RPC message to /mcp and returns the whole answer.
func rpc(t *testing.T, token, method string, params Row) Answer {
	t.Helper()
	if params == nil {
		params = Row{}
	}
	return send(t, "POST", "/mcp", token, Row{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
}

// call runs one MCP tool.
func call(t *testing.T, token, tool string, args Row) ToolResult {
	t.Helper()
	if args == nil {
		args = Row{}
	}
	a := rpc(t, token, "tools/call", Row{"name": tool, "arguments": args})
	if a.Status != 200 {
		t.Fatalf("%s: HTTP %d %v", tool, a.Status, a.Body)
	}
	result, _ := a.Obj(t)["result"].(map[string]any)
	if result == nil {
		t.Fatalf("%s: no result in %v", tool, a.Body)
	}
	content, _ := result["content"].([]any)
	text := ""
	if len(content) > 0 {
		text, _ = content[0].(map[string]any)["text"].(string)
	}
	var data any = text
	if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
		_ = json.Unmarshal([]byte(text), &data)
	}
	isError, _ := result["isError"].(bool)
	return ToolResult{isError, text, data, result}
}

// The people in a test. fresh() gives every test its own (new user ids), because the
// per-minute limits count per teacher: shared users would trip them across tests.
var (
	ana, ali, bea, eve, student, nobody string // sign-in tokens
	anaID, aliID, eveID                 string // their user ids
	people                              int
)

// fresh empties the pretend database and makes this test's people (like JUnit's
// @BeforeEach). Ana (teacher) owns class 2A; Ali and Eve are guest teachers; Bea is another
// teacher; Student has a switched-off account; Nobody has no teacher row at all.
func fresh(t *testing.T) {
	t.Helper()
	world.Reset()
	people++
	n := fmt.Sprintf("%d-%d", os.Getpid(), people)
	ana, anaID = "tok-teacher-ana-"+n, userID("ana-"+n)
	ali, aliID = "tok-guest-ali-"+n, userID("ali-"+n)
	eve, eveID = "tok-guest-eve-"+n, userID("eve-"+n)
	bea = "tok-teacher-bea-" + n
	student = "tok-student-kim-" + n
	nobody = "tok-nobody-pat-" + n
	world.Insert("classes", Row{"id": CLASS_2A, "created_by": anaID, "name": "2A", "target_level": "A1", "course": "general"})
}

// The server serves shared/openapi.json as it is, apart from its own address. CI's oasdiff job
// compares that file with main.
func TestOpenAPIIsShared(t *testing.T) {
	a := send(t, "GET", "/openapi.json", "", nil)
	status(t, a, 200)
	raw, err := os.ReadFile("../shared/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var shared map[string]any
	if err := json.Unmarshal(raw, &shared); err != nil {
		t.Fatal(err)
	}
	served := a.Obj(t)
	delete(served, "servers")
	delete(shared, "servers")
	if !reflect.DeepEqual(norm(served), norm(shared)) {
		for k := range shared {
			if !reflect.DeepEqual(norm(served[k]), norm(shared[k])) {
				t.Errorf("the served OpenAPI file differs from shared/openapi.json in %q", k)
			}
		}
	}
}
