# Kiko server

<!-- mcp-name: io.github.kikolearn/kiko-server -->

[![check](https://github.com/kikolearn/kiko-server/actions/workflows/check.yml/badge.svg)](https://github.com/kikolearn/kiko-server/actions/workflows/check.yml)
[![release](https://img.shields.io/github/v/release/kikolearn/kiko-server?include_prereleases&sort=semver)](https://github.com/kikolearn/kiko-server/releases)
[![licence: AGPL-3.0](https://img.shields.io/badge/licence-AGPL--3.0-blue)](LICENSE)
[![Go](https://img.shields.io/github/go-mod/go-version/kikolearn/kiko-server)](go.mod)

An open-source server for language teachers. A teacher's AI assistant (Claude, ChatGPT or any
[MCP](https://modelcontextprotocol.io) client) uses it to make **grammar quizzes**, **GPS walking
tours**, **question sets** for speaking activities and **marked writing**, straight into the teacher's own account. Students then play the
quizzes and tours on their phones in the browser: no app, no account, just a code.

<!--
  Screenshot / GIF goes here. Suggested: a 10-15 second GIF of the quick start's example quiz:
  the teacher page showing the QR code on the left, a phone answering on the right.
  Save it as docs/images/kiko-demo.gif (under ~5 MB) and replace this comment with:
  ![A teacher starts a quiz and students answer on their phones](docs/images/kiko-demo.gif)
-->

**Status: early (v0.x).** It is built by an English teacher and used in real lessons at a top UK
English language school, but it has one main user so far. Expect rough edges, and please open an
issue when you find one.

- **MCP server** at `/mcp` (37 tools, OAuth 2.1 sign-in) and the same things as a **web API** at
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
| GPS walking tours | `list_tours`, `get_tour`, `create_tour`, `change_tour`, `add_tour_stop`, `change_tour_stop`, `reorder_tour_stops`, `remove_tour_stop`, `delete_tour` |
| Speaking question sets | `list_question_sets`, `get_question_set`, `create_question_set`, `add_questions`, `update_question_set`, `change_question`, `remove_question`, `share_question_set`, `copy_question_set`, `delete_question_set` |
| Live games | `start_game`, `get_game_results` |
| Marking writing | `get_marking_guide`, `mark_essay`, `list_class_sets`, `get_class_set`, `save_marked_essays`, `add_marked_essays` |

The full definitions are in [`shared/tools.json`](shared/tools.json); the server's instructions tell
the assistant how to write good quizzes (wrong options that are real learner mistakes) and tours
(real places, a code word on a sign at each stop).

## Quick start (about 5 minutes)

You need [Docker](https://docs.docker.com/get-docker/) with Docker Compose.

```
git clone https://github.com/kikolearn/kiko-server.git
cd kiko-server
cp .env.example .env
./deploy/new-secrets.sh
docker compose up -d
```

Then open http://localhost:8080/teach and choose **Make a teacher account**. The first account becomes
the admin. You get an example quiz and an example tour: open one, press **Start a game**, and open
the student link on your phone (same wifi: use your computer's address instead of `localhost`).

Stop it with `docker compose down` (your data stays in a Docker volume; `down -v` deletes it).

On Windows, run `./deploy/new-secrets.sh` in Git Bash or WSL, or fill the empty secrets in `.env`
yourself with long random strings.

## Connect an AI assistant

The MCP address is `PUBLIC_URL` + `/mcp`, e.g. `https://kiko.example.org/mcp`. Assistants sign the
teacher in with OAuth: they open the server's "Allow access?" page, the teacher approves, and from
then on the assistant works as that teacher.

Claude.ai and ChatGPT connect from the internet, so they need a public **https** address (see
"Running it for real" below). For a quick try from your own computer, a tunnel such as
`cloudflared tunnel --url http://localhost:8080` works: set `PUBLIC_URL` to the tunnel's address
and give the gateway (port 8000) a tunnel too, set as `SUPABASE_PUBLIC_URL`.

Then ask your assistant something like: *"Make a quiz set for my A2 class on the past simple, 2
quizzes of 8 questions, and start a game with the first one."*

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
| `LANGFUSE_PUBLIC_KEY`, `LANGFUSE_SECRET_KEY`, `LANGFUSE_BASE_URL` | Tracing of every tool call in [Langfuse](https://langfuse.com). Optional. |
| `AI_SPEND_USD_PER_DAY_TOTAL` | The most the whole server spends on the AI marker a day, in US dollars (default 10; 0 switches it off). |
| `WEB_PLAYER` | `on` (default): the web player, teacher pages and game tools. `off`: only `/mcp` and the web API, for a server that sits behind your own app. |
| `ADDRESS_HEADER` | Behind a proxy (Cloud Run, Caddy, nginx): the header with the caller's address, usually `X-Forwarded-For`. Leave it empty without a proxy: anyone can write that header themselves. |

Limits (calls a minute, essays a day, game length, ...) are named constants at the top of the Go
file they belong to, e.g. `config.go`, `limits.go`, `web.go`.

## How the code is laid out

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
