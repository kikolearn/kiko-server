# Kiko server

<!-- mcp-name: io.github.kikolearn/kiko-server -->

[![check](https://github.com/kikolearn/kiko-server/actions/workflows/check.yml/badge.svg)](https://github.com/kikolearn/kiko-server/actions/workflows/check.yml)
[![release](https://img.shields.io/github/v/release/kikolearn/kiko-server?include_prereleases&sort=semver)](https://github.com/kikolearn/kiko-server/releases)
[![licence: AGPL-3.0](https://img.shields.io/badge/licence-AGPL--3.0-blue)](LICENSE)
[![Go](https://img.shields.io/github/go-mod/go-version/kikolearn/kiko-server)](go.mod)
[![kikolearn/kiko-server MCP server](https://glama.ai/mcp/servers/kikolearn/kiko-server/badges/score.svg)](https://glama.ai/mcp/servers/kikolearn/kiko-server)

An open-source server for language teachers. A teacher's AI assistant (ChatGPT, Gemini, Claude, Mistral or any
[MCP](https://modelcontextprotocol.io) client) uses it to make **grammar quizzes**, **GPS walking
tours**, **question sets** for speaking activities and **marked writing**, straight into the teacher's own account. Students then play the
quizzes and tours on their phones in the browser: no app, no account, just a code.

<p align="center"><a href="https://kiko-demo-app76335lq-ew.a.run.app/teach"><b>▶ Try the online demo: no install, no sign-up</b></a> · <a href="https://kiko-demo-app76335lq-ew.a.run.app/teach/assistants">Which AI assistants work?</a></p>

**Just want to try it in class?** You don't need to install anything. Try the
[online demo](https://kiko-demo-app76335lq-ew.a.run.app/teach), or see the finished classroom apps from
[Kiko Learning](https://kikolearning.com), such as [Talk Rounds](https://talkrounds.app) for speaking
lessons. Questions: hello@kikolearning.com.

![A teacher starts a quiz and students answer on their phones](docs/images/kiko-demo.gif)

**Status: early (v0.x).** It is built by an English teacher and used in real lessons at a top UK
English language school, but it has one main user so far. Expect rough edges, and please open an
issue when you find one.

- **MCP server** at `/mcp` (39 tools, OAuth 2.1 sign-in) and the same things as a **web API** at
  `/api/v1` (OpenAPI docs at `/docs`).
- **Web player**: `/play/quiz/{code}` (live quiz with points and a ranking) and
  `/play/tour/{code}` (map, GPS or code word at each stop, tasks to answer).
- **Teacher pages** at `/teach`: sign up, see what your assistant made, start a game, show the QR
  code on the board, watch results come in.
- **AI marking** of essays against CEFR levels (optional, with your own Anthropic API key), with a
  generic marking guide you can swap for your school's own.
- **One Go program** (plus Postgres, Supabase Auth and PostgREST). Every teacher only ever sees
  their own things: the server acts *as* the signed-in teacher and the database's row-level security
  decides.

### The MCP tools

| Area | Tools |
| --- | --- |
| You and your classes | `who_am_i`, `list_classes` |
| Grammar quizzes | `list_quiz_sets`, `get_quiz_set`, `create_quiz_set`, `add_quiz_questions`, `change_quiz_question`, `update_quiz_set`, `remove_quiz_question`, `delete_quiz_set` |
| GPS walking tours | `find_place`, `find_places_nearby` (both OpenStreetMap), `list_tours`, `get_tour`, `create_tour`, `change_tour`, `add_tour_stop`, `change_tour_stop`, `reorder_tour_stops`, `remove_tour_stop`, `delete_tour` |
| Speaking question sets | `list_question_sets`, `get_question_set`, `create_question_set`, `add_questions`, `update_question_set`, `change_question`, `remove_question`, `share_question_set`, `copy_question_set`, `delete_question_set` |
| Reading texts | `list_reading_texts`, `create_reading_text` |
| Live games | `start_game`, `get_game_results` |
| Marking writing | `get_marking_guide`, `mark_essay`, `list_class_sets`, `get_class_set`, `save_marked_essays`, `add_marked_essays` |

The full definitions are in [`shared/tools.json`](shared/tools.json); the server's instructions tell
the assistant how to write good quizzes (wrong options that are real learner mistakes) and tours
(real places, a code word on a sign at each stop).

## Try it on Glama

Kiko server is listed on [Glama](https://glama.ai/mcp/servers/kikolearn/kiko-server). There you can
browse its tools and check its quality score, and test it online with the
[MCP Inspector](https://glama.ai/mcp/inspector) before you install anything.

### Over stdio

`kiko-server stdio` serves the same MCP tools over standard input and output, for clients and
directories that start a server as a local program. Anyone can list the tools; using one needs a
teacher's sign-in token in `KIKO_ACCESS_TOKEN` (it lasts an hour). For everyday use, connect over
HTTP (`/mcp`) instead: the assistant then signs in by itself. Glama's build settings are in
[docs/glama.md](docs/glama.md).

## Quick start (about 5 minutes)

You need [Docker](https://docs.docker.com/get-docker/) with Docker Compose.

```
git clone https://github.com/kikolearn/kiko-server.git
cd kiko-server
cp .env.example .env
./deploy/new-secrets.sh
docker compose up -d
```

Then open http://localhost:8080/teach and fill in **Make your free teacher account**. The first account becomes
the admin. You get an example quiz and an example tour: open one, press **Start a game**, and open
the student link on your phone (same wifi: use your computer's address instead of `localhost`).

Stop it with `docker compose down` (your data stays in a Docker volume; `down -v` deletes it).

On Windows, run `./deploy/new-secrets.sh` in Git Bash or WSL, or fill the empty secrets in `.env`
yourself with long random strings.

## Add Kiko to your AI assistant

Works with ChatGPT, Gemini, Claude and Mistral (each tested on a real account, Dec 2026), and with any other
assistant that can add a remote MCP server with sign-in: see `/teach/assistants` on your server, or
[the demo's list](https://kiko-demo-app76335lq-ew.a.run.app/teach/assistants).

The MCP address is `PUBLIC_URL` + `/mcp`, e.g. `https://kiko.example.org/mcp`. Assistants sign the
teacher in with OAuth: they open the server's "Allow access?" page, the teacher approves, and from
then on the assistant works as that teacher.

Web assistants such as ChatGPT, Gemini, Claude and Mistral connect from the internet, so they need a public **https** address (see
"Running it for real" below). For a quick try from your own computer, a tunnel such as
`cloudflared tunnel --url http://localhost:8080` works: set `PUBLIC_URL` to the tunnel's address
and give the gateway (port 8000) a tunnel too, set as `SUPABASE_PUBLIC_URL`.

Then ask your assistant something like: *"Make a quiz set for my A2 class on the past simple, 2
quizzes of 8 questions, and start a game with the first one."*

Example of your own client: [a lesson-prep agent](examples/lesson-prep-agent/) (Claude Agent SDK, TypeScript).

## Use the web API

Everything an assistant can do over MCP is also a plain web API under `/api/v1` (interactive docs
at `/docs`). It works as a teacher, so it needs that teacher's sign-in token from Supabase Auth.
With the quick-start stack (gateway on port 8000, the key from `.env`'s `PUBLISHABLE_KEY`):

```sh
TOKEN=$(curl -s "http://localhost:8000/auth/v1/token?grant_type=password" \
  -H "apikey: $PUBLISHABLE_KEY" -H "Content-Type: application/json" \
  -d '{"email":"you@example.org","password":"your password"}' | jq -r .access_token)

curl -s http://localhost:8080/api/v1/me -H "Authorization: Bearer $TOKEN"
curl -s http://localhost:8080/api/v1/quiz-sets -H "Authorization: Bearer $TOKEN"
```

The token lasts an hour. Errors come back as `application/problem+json` with a `code` you can act on.

## Upgrade and back up

**Upgrade** (compose): `git pull`, then `docker compose up -d --build`. The `migrate` service runs
every file in `supabase/migrations/` again at each start. There is no table of applied migrations,
so every migration must be safe to run twice (`create ... if not exists`, `create or replace`,
`drop policy if exists`): CONTRIBUTING asks for that, and CI starts from an empty database each time.
See `CHANGELOG.md` for what changed.

**Back up** the database (everything is in it, sign-in accounts included):

```sh
docker compose exec -T db pg_dump -U postgres -Fc postgres > kiko-$(date +%F).dump
# restore into a fresh stack:
docker compose exec -T db pg_restore -U postgres -d postgres --clean --if-exists < kiko-2026-12-10.dump
```

Keep the `.env` file too: its `JWT_SECRET` and passwords must match the database.

## Running it for real

`docker-compose.yml` is a complete setup for one machine. For a real server:

1. Point two names at the machine, e.g. `kiko.example.org` (the server) and `auth.kiko.example.org`
   (the gateway), and put an https proxy in front (Caddy does this in two lines per name).
2. In `.env` set `PUBLIC_URL=https://kiko.example.org`,
   `SUPABASE_PUBLIC_URL=https://auth.kiko.example.org` and `ADDRESS_HEADER=X-Forwarded-For`.
3. Set up email (`SMTP_*`, and `MAILER_AUTOCONFIRM=false`) so new teachers confirm their address.
4. Sign up yourself straight away: the first account becomes the admin.
5. Decide who may become a teacher. By default anyone who signs up becomes a **guest teacher**
   (low daily limits, 10 US cents of AI a day). As the database's `postgres` user:
   `update public.server_settings set open_teacher_signup = false;` closes sign-up, and
   `update public.server_settings set new_teacher_role = 'teacher';` gives newcomers normal limits.
6. If you set `ANTHROPIC_API_KEY`, the AI marker spends your money: `AI_SPEND_USD_PER_DAY_TOTAL`
   (default 10 US dollars) is the most the whole server spends on it in a day, all teachers together.

**With a hosted Supabase project instead:** apply `supabase/migrations/` to it (`supabase db push`
or paste them into the SQL editor in order), turn on **Authentication → OAuth Server** with the
authorization path `/oauth/consent` and your server's address as the site URL, then run only the
server: `docker run -p 8080:8080 -e SUPABASE_URL=… -e SUPABASE_PUBLISHABLE_KEY=… -e PUBLIC_URL=…
ghcr.io/kikolearn/kiko-server`. It also runs as-is on hosts that take a container, such as Google
Cloud Run or Fly.io.

## Settings

All settings are environment variables; `.env.example` lists every one with a note.

| Setting | What it is |
| --- | --- |
| `SUPABASE_URL`, `SUPABASE_PUBLISHABLE_KEY` | Your Supabase (or the compose gateway) and its publishable key. **Required**: the server won't start without them. |
| `SUPABASE_PUBLIC_URL` | The same Supabase as browsers and assistants reach it, when that differs. |
| `PUBLIC_URL` | Where people reach this server. Links, QR codes and the MCP address use it. |
| `ANTHROPIC_API_KEY` | For the AI marker (`mark_essay`). Optional. |
| `MARKING_GUIDE_FILE`, `MARKER_RULES_FILE` | Your own marking rules (Markdown) instead of the generic CEFR ones in `shared/`. |
| `PLACE_SEARCH_URL` | Where `find_place` looks tour stops up: a Nominatim server (default the public OpenStreetMap one, at most 1 search a second; `off` leaves the tool out). |
| `OVERPASS_URL` | Where `find_places_nearby` gets cafés, parks, museums ... around a spot: an Overpass API server (default the public overpass-api.de one, one request at a time, 2 seconds apart; `off` leaves the tool out). |
| `LANGFUSE_PUBLIC_KEY`, `LANGFUSE_SECRET_KEY`, `LANGFUSE_BASE_URL` | Tracing of every tool call and AI call (model, tokens, cost) in [Langfuse](https://langfuse.com). Optional. |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Traces of every request to any OpenTelemetry backend (Jaeger, Tempo, Honeycomb, ...), e.g. `http://jaeger:4318`. The standard `OTEL_EXPORTER_OTLP_*` and `OTEL_SERVICE_NAME` settings work too. Optional. |
| `AI_SPEND_USD_PER_DAY_TOTAL` | The most the whole server spends on the AI marker a day, in US dollars (default 10; 0 switches it off). |
| `WEB_PLAYER` | `on` (default): the web player, teacher pages and game tools. `off`: only `/mcp` and the web API, for a server that sits behind your own app. |
| `PUBLIC_DEMO` | `off` (default). `on` for a public try-out copy: adds "Try it now, no sign-up" (a guest account with the examples, 3 a minute per address) and links to Kiko Learning's classroom apps. |
| `LOG_LEVEL` | `debug`, `info` (default), `warn` or `error`. Debug adds the database's own words when it refuses something. |
| `ADDRESS_HEADER` | Behind a proxy (Cloud Run, Caddy, nginx): the header with the caller's address, usually `X-Forwarded-For`. Leave it empty without a proxy: anyone can write that header themselves. |

### Logs and personal data

The server writes one JSON line per event to standard output (Cloud Run, Docker and most hosts
collect it). Every request gets one `request` line (method, route, status, time) and an id, sent
back as `X-Request-Id` and put on every line written for that request, so you can find them
together. A request id sent by a proxy in front is kept.

The logs are kept free of names: a tool call is logged with the account's id (`user_id`), never
the username or email, and game codes are hidden in routes. When the database refuses something,
its own words (which can include what a teacher typed) are only logged with `LOG_LEVEL=debug`.
Essays and quiz text are never logged. A crash (panic) is logged with its stack trace.

### Traces

With `OTEL_EXPORTER_OTLP_ENDPOINT` set, every request is a trace: a span for the request, one for
each tool call, and one for each call to Supabase or the AI. A `traceparent` header from a proxy
or caller is carried on, and every log line of a request has its `trace_id`. Langfuse, if set up,
gets only the requests that ran a tool. Spans hold methods, routes (game codes hidden), status
codes, tool names, account ids, models and token counts: never what people typed, names or
internet addresses.

The limits count calls through this server. A teacher can also
reach the database directly with their own sign-in, so the daily change limits are a courtesy
there; row-level security still keeps everyone to their own things, and the AI limits always hold
(only the server has the AI key). Game joins are limited in the database itself.

Limits (calls a minute, essays a day, game length, ...) are named constants at the top of the Go
file they belong to, e.g. `config.go`, `limits.go`, `web.go`.

## How the code is laid out

The tables and their row-level security rules: [docs/data-model.md](docs/data-model.md).


It is a plain Go program (`package main`) with the web pages in `web/`. If you know Java:

| Here | Java equivalent |
| --- | --- |
| `main.go`: reads settings, builds the router, starts the server | `public static void main` + a Spring `@Configuration` |
| `api.go` (web API routes), `mcp.go` (MCP tools) | `@RestController` classes |
| `quizzes.go`, `tours.go`, `writing.go`, `games.go` | `@Service` classes, one per area |
| `supabase.go`: calls PostgREST and Supabase Auth as the teacher | a `RestTemplate`/`WebClient` wrapper |
| `shared/tools.json`, `shared/openapi.json` | the published interface (like an OpenAPI-first contract) |
| `web/*.templ` compiled by [templ](https://templ.guide) into `*_templ.go` | JSP/Thymeleaf templates, but type-checked at build time |
| `web.go`, `teach.go`: the player and teacher pages | Spring MVC `@Controller`s |
| `supabase/migrations/*.sql` | Flyway migrations |
| `contract-tests/`: the whole server over HTTP against pretend services | an integration test module with WireMock |

The web pages use a little [htmx](https://htmx.org) for live updates and
[Leaflet](https://leafletjs.com) with OpenStreetMap for tour maps; both are vendored in
`web/static/vendor/`, so the server needs no CDN.

## Developing

You need Go 1.27 or newer.

```
go test ./...                    # unit tests and fuzz seeds
go run github.com/a-h/templ/cmd/templ@v0.3.1118 generate   # after changing a .templ file
cd contract-tests && go test ./...                         # the full server over HTTP
cd contract-tests && KIKO_DB=real go test ./...            # the same on a real Postgres (needs Docker)
```

CI runs all of these plus `golangci-lint`, `govulncheck`, nightly fuzzing and a load test. See
`contract-tests/README.md` for how the contract tests work.

## Not included (yet)

- Photo and sound answers in tours are done on the phone and shown to the teacher in class; the
  web player doesn't upload them.
- The server doesn't write quizzes with AI itself: the teacher's own assistant writes them (and
  the tool descriptions tell it how to write good ones).

## Licence

[AGPL-3.0](LICENSE). You may use, change and host it, including for a school or a business. If you
offer a changed version to people over a network, you must share your changes under the same
licence.

Contributions are welcome: please read [CONTRIBUTING.md](CONTRIBUTING.md). We ask contributors to
agree to a short [contributor licence agreement](CLA.md), so the project can also be offered under
other terms (for example to schools that can't use AGPL software).

Security problems: see [SECURITY.md](SECURITY.md).
