# Example: a lesson-prep agent

An AI agent that prepares an English lesson from one sentence, using a kiko-server as its tools. A
teacher types a goal:

```
npm run plan -- "Prepare Thursday's B1 Mornings class on the past perfect, with a short tour of the old town."
```

and a few minutes later gets a one-page lesson plan with links to **a new grammar quiz** (played live on
students' phones) and **a new GPS walking tour**, both already saved in the teacher's own account on
the server.

It is a small command-line program built with the
[Claude Agent SDK](https://docs.claude.com/en/docs/agent-sdk/overview) (TypeScript). It talks to
kiko-server over MCP exactly like Claude or ChatGPT do: signed in as the teacher, with no special access.
Use it as a starting point for your own agents on top of kiko-server.

## What it does

1. **Finds out what it needs.** Who the teacher is, their classes (it picks the one the goal names, and
   its level), and their existing quiz sets and tours, so it reuses rather than repeats.
2. **Plans the lesson.** Warm-up, grammar, quiz, tour (or a speaking activity), homework.
3. **Makes the pieces** with the classroom tools: `create_quiz_set` (following the server's quiz-writing
   rules: wrong options are real learner mistakes, each answer has a short "why") and `create_tour`
   (real places, each with a backup code word on a sign).
4. **Checks its own work.** It reads back what it made (`get_quiz_set`, `get_tour`) and fixes problems
   (`change_quiz_question`, `change_tour`, …).
5. **Returns the plan** in Markdown, with the link of everything it made. The code double-checks the
   links: if the model forgets one, the agent adds it from the tool results (it never trusts a made-up link).

## How it fits together

```mermaid
flowchart LR
  T([Teacher]) -- "goal" --> CLI["lesson-prep agent<br/>(Claude Agent SDK loop)"]
  CLI -- "model turns" --> M[(Claude)]
  CLI -- "MCP over HTTP<br/>Bearer = teacher's token" --> K["kiko-server<br/>/mcp"]
  K -- "same token:<br/>acts AS the teacher" --> S[(Postgres<br/>row-level security)]
  T -. "sign in once<br/>OAuth 2.1 + PKCE" .-> A["Supabase Auth<br/>+ the server's Allow page"]
  A -. "token" .-> CLI
  CLI -- "1 trace per goal<br/>(OTLP, optional)" --> L[(Langfuse)]
  K -- "1 span per tool call" --> L
  CLI -- "lesson plan + links" --> T
```

| File | What |
|---|---|
| `src/cli.ts` | the command: reads `.env`, signs in, runs the agent, prints the plan |
| `src/agent.ts` | the agent: SDK options (tools, limits, MCP server), hooks, following the run, links |
| `src/prompt.ts` | what the agent is told (the server adds its own quiz and tour rules) |
| `src/guard.ts` | the agent may only change what it made in this run |
| `src/login.ts` | signing in: browser (OAuth 2.1 + PKCE) or email + password |
| `src/tracing.ts` | the Langfuse trace, as OpenTelemetry spans |
| `src/settings.ts` | **every limit and setting**: model, effort, max turns, max dollars, max minutes, tool lists |
| `test/` | the whole agent against a pretend model and a pretend kiko-server |

## Safety: what the agent can and can't do

- **Only the classroom tools.** The SDK's built-in tools (files, shell, web) are switched off
  (`tools: []`), and the computer's own Claude settings and MCP servers are ignored.
- **No deleting, no students' writing, no live games.** `delete_*`, `remove_*`, the essay-marking and
  class-set tools, and `start_game` are never even shown to the model (`disallowedTools`); anything not
  on the allow-list is refused (`permissionMode: "dontAsk"`). Those stay the teacher's job.
- **It can only change what it made in this run.** A hook checks every change call: the teacher's older
  quiz sets and tours are read-only to the agent (`guard.ts`).
- **Limits** (`settings.ts`): at most 30 model turns, $3 and 15 minutes per goal. The server's own
  limits still apply on top (changes per day by role).

## How sign-in works

The agent never holds a service key. It signs in **as the teacher**, and kiko-server passes the
teacher's token on to the database, so row-level security decides what it can see and change.

- **Browser (default):** the same standard flow Claude and ChatGPT use for MCP servers.
  1. It asks the server where to sign in (`/.well-known/oauth-protected-resource/mcp`, RFC 9728) and
     reads that sign-in server's details (RFC 8414).
  2. It registers itself once as an OAuth client (dynamic client registration, RFC 7591).
  3. It opens the browser; the teacher signs in and taps **Allow** on the server's "Allow access?" page.
  4. The browser returns to `http://localhost:8765/callback` with a one-time code, which the agent swaps
     for a token using its PKCE secret.

  The refresh token is kept in `~/.kiko-lesson-agent/login.json` (only you can read it), so later runs
  don't open the browser. `npm run plan -- --logout` forgets it.
- **Password:** set `KIKO_LOGIN` (the teacher's email), `KIKO_PASSWORD` and `KIKO_PUBLISHABLE_KEY`
  (the server's `PUBLISHABLE_KEY`).

Secrets come from the environment or `.env` (git ignores it), never from the code.

## Tracing (optional)

With Langfuse keys set, each goal is **one Langfuse trace**: the goal in, the plan out, total cost;
under it, each model turn as a *generation* (model, tokens in/out, cached tokens, cost in dollars) and
each tool call as a *tool* span (time taken; errors and refusals in red). It is sent as OpenTelemetry
(OTLP/HTTP JSON) to Langfuse's `/api/public/otel/v1/traces`, like kiko-server's own traces.

No student names or essays can reach Langfuse: those tools are blocked, and results that name the
teacher (`who_am_i`, `list_classes`) are recorded as sizes only.

A typical run (one quiz set of 2 × 10 questions and a 5-stop tour, one question fixed after the check)
takes about 4 model turns, under 2 minutes and about $0.35.

## Run it

Needs Node.js 22 or newer, an [Anthropic API key](https://console.anthropic.com), and a running
kiko-server (the [quick start](../../README.md#quick-start-about-5-minutes) is enough) with a
teacher account.

```bash
cd examples/lesson-prep-agent
npm install
cp .env.example .env        # fill in ANTHROPIC_API_KEY; KIKO_MCP_URL if your server isn't on localhost:8080
npm run login               # once: sign in in the browser and tap Allow
npm run plan -- "Prepare Thursday's B1 Mornings class on the past perfect, with a short tour of the old town."
npm run plan -- --out thursday.plan.md "…"    # also save the plan to a file
```

Name a real area in the goal if you want a tour: the agent makes no tour when the goal names no place.

## Tests (free: no model, no internet)

```bash
npm test        # 12 tests
npm run check   # type check
```

The end-to-end test runs the **real** Agent SDK loop against a pretend model (a small server speaking
the Messages API, following a fixed script) and a pretend kiko-server that offers the server's real tool
list (`shared/tools.json`). It checks that a quiz set and a tour get saved, that the plan links them,
that the agent can fix its own question but not the teacher's old tour, that deleting tools are never
offered, and that one trace arrives with the right tokens and cost.

## Licence

AGPL-3.0, like the rest of kiko-server.
