# Contract tests (Go)

One test suite that says what the Kiko server must do, written in Go and talking to the server
**only over HTTP**, like an assistant, a browser or a phone would. It builds the server from `..`,
starts it against pretend Supabase, Claude and Langfuse services, and checks every web API route,
MCP tool and web page.

## Run it

```
cd contract-tests
go test ./...            # quiet: "ok" or the failures
go test -v ./...         # every test by name
go test -run TestMark -v ./...   # only tests whose name starts with TestMark
```

It needs Go 1.27+. No internet, no accounts, no cost: Supabase, Claude and Langfuse are pretend.

To test a server that is already running: `KIKO_SERVER_URL=http://127.0.0.1:8787 go test ./...`
(PowerShell: `$env:KIKO_SERVER_URL="…"`). That server must use the pretend services as its
Supabase, Claude and Langfuse address, and `ADDRESS_HEADER=X-Forwarded-For`; the suite prints their address when it starts.

**Against a real database:** `KIKO_DB=real go test ./...` (needs Docker) swaps the pretend tables
for a real Postgres loaded with every file in `../supabase/migrations` (tables, functions and
row-level security) and a real PostgREST (what Supabase runs for `/rest/v1`), both started by
testcontainers-go. Sign-in, Claude and Langfuse stay pretend. It shows that the server's database
calls and the real RLS rules work, not just the pretend copy. The game tests (`games_test.go`:
the web player, students who aren't signed in), the teacher pages (`teach_test.go`) and the
calls-at-once tests (`atonce_test.go`) only run in this mode.

**With the race detector:** `KIKO_RACE=1 go test -race ./...` builds the server with `-race`; any
data race it reports fails the run. CI always does this.

## How it works (for a Java developer)

| Here | Java equivalent |
| --- | --- |
| `go test` finds every `func TestXxx(t *testing.T)` in `*_test.go` files | JUnit finds `@Test` methods |
| `TestMain` in `server_test.go` starts the pretend services and the server once | `@BeforeAll` |
| `fresh(t)` at the start of each test empties the pretend database and makes new users | `@BeforeEach` |
| `is`, `contains`, `status`, `keys` in `helpers_test.go` | `assertEquals`, `assertTrue(… contains …)` |
| `t.Run(name, …)` inside a test | a parameterized test case |
| `Row` = `map[string]any` | `Map<String, Object>` |
| `fake_world.go`: one `httptest` web server playing Supabase, Claude and Langfuse | WireMock |
| `process_unix_test.go` / `process_windows_test.go` (picked by the `//go:build` line) | a Maven profile per OS |

## Files

- `fake_world.go`: the pretend Supabase (sign-in, tables with "each teacher sees only their own rows",
  `my_mcp_usage_today`), pretend Claude (`/v1/messages`) and pretend Langfuse (OTLP traces).
  A token `tok-teacher-ana-…` signs in as a teacher, `tok-guest-…` a guest teacher, `tok-student-…` a
  switched-off account, `tok-nobody-…` someone with no teacher row.
- `real_db.go` + `realdb/supabase-stubs.sql`: the real database for `KIKO_DB=real` (the stub file
  adds the few Supabase parts the schema expects: roles, `auth.uid()`, storage and pg_cron stand-ins).
- `server_test.go`: starts the server, and `api`, `rpc`, `call` (one MCP tool) to talk to it.
- `account_test.go`: front pages, sign-in, routing errors, bad input, classes, docs.
- `writing_test.go`: writing (marking guide, mark essay, class sets).
- `games_test.go`: games and the web player (quiz, tour, what players can't read, teacher pages).
- `quizzes_test.go`, `tours_test.go`: grammar quizzes and GPS tours.
- `mcp_test.go`: the MCP server (sign-in, tool list, result cards, every area through tools).
- `limits_test.go`: the per-minute limits (daily limits are with their areas).
- `load_test.go` (only with `-tags load`): a vegeta load test against a copy of the server started
  here, never the live one: `KIKO_SERVER=go go test -tags load -run TestLoad -v ./...`. Rate, length and
  the allowed p99 are constants at its top. Runs nightly.

The GitHub check `contract-tests` runs it on every push; `real-database` runs it against the real
database for both servers.
