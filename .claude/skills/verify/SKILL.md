---
name: verify
description: Run the real server and try to break a change before calling it done. Use before opening or merging any pull request in kiko-server.
---

# Verify a change before saying "done"

Compiling is not proof. Run the server, call it the way an assistant or a phone would, and try to
break it. Report what you ran and what you saw. If a step could not run (no Docker, no network), say
so; never say "verified" for a step you skipped.

## 1. Quick checks (always)

```
gofmt -l .                  # must print nothing
go vet ./...
go test -race ./...
```

If you changed a `.templ` file: `go run github.com/a-h/templ/cmd/templ@v0.3.1118 generate`.

## 2. Contract tests (they talk to the server only over HTTP)

```
cd contract-tests && go test ./...                 # pretend Supabase, Claude, Langfuse: no cost
cd contract-tests && go test -run TestName -v ./...   # one test
KIKO_DB=real go test ./...                         # needs Docker: real Postgres + PostgREST + RLS
```

Without `KIKO_DB=real` about a third are skipped (web player, teacher pages, calls at once). Changes to
migrations, RLS, game or teacher pages need the real run. Changed what the server answers? Change the
contract tests too. A fixed bug gets a test that fails before the fix and passes after.

## 3. Run the real server and look at it

```
docker compose up        # Postgres, Supabase Auth, PostgREST, gateway, server (see docker-compose.yml)
```

Then open the web player `/play/quiz` and `/play/tour`, the teacher pages and `/docs` in a browser
(Playwright chromium is installed; never run `playwright install`), screenshot, and look. Call the MCP
endpoint `/mcp` and a web API route with `curl`. For maps, `browser-checks/map-tiles.mjs` plays a tour
in a real browser (`MOCK_TILES=1` if OpenStreetMap is unreachable).

## 4. Try to break it

- Another teacher's id in every path and body (quizzes, tours, question sets, classes): must be refused.
- No token, expired token, student with no teacher account.
- Oversized, empty, and wrong-type input; unicode; an id that doesn't exist.
- Past the per-minute and daily limits: a clear 429, not a crash.
- AI-marker text containing instructions (prompt injection): must not change behaviour.
- The server never uses a database service key: it acts as the signed-in teacher; RLS decides.
- Look at `docs/penetration-test.md` for the attacks already covered; add to `pentest_test.go`
  when you find a new kind.

## 5. House rules to check in the diff

Limits and settings are `UPPER_CASE` constants at the top of their file; comments say why, in plain
English; database changes are a NEW file in `supabase/migrations/` (safe to run twice, never edit an
old one, mirrored in language-gym's migrations); a line under "Unreleased" in `CHANGELOG.md` for
anything a server owner would notice; the PR ticks the CLA box.

## 6. Releases

Never tag, release or deploy without Gregory's own tap (see `docs/releasing.md`).

## What to tell Gregory

Three lines: what you ran, what you saw, and what you could not check.
