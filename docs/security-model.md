# Security model (short)

What is private, what an outsider can reach, what the server trusts, and what contributors
(and AI coding assistants) may change. To report a problem, see [SECURITY.md](../SECURITY.md).
Results of our own attack test: [penetration-test.md](penetration-test.md).

## What is private

- A teacher's quizzes, tours, question sets, classes and marked essays: only that teacher reads them.
- **Quiz answers and tour code words** before a student has answered or reached the stop.
- Teacher sign-in details and OAuth tokens; the AI key (`ANTHROPIC_API_KEY`) and any other secret.
- Students have no account: their game code and secret cookie are all they hold. Keep student names and
  writing out of logs, traces and test data.

## What an outsider can reach

- `/play/...` with a game code (no account), the sign-in pages, `/docs`, `/openapi.json`, `/healthz`.
- Anyone with a token (a free sign-up on a self-hosted stack) can call the web API, MCP and, through the
  gateway, PostgREST directly, so **row-level security is part of the attack surface**, not just the Go code.
- Cost: every AI call costs the owner money; per-role daily limits and a server-wide cap bound it.

## What the server trusts

- The database rules (RLS, `SECURITY DEFINER` functions): the server never holds a master database key; it
  passes on the teacher's own token.
- Supabase Auth to say who a token belongs to.
- The address header only when `ADDRESS_HEADER` is set (behind a proxy, set it to `X-Forwarded-For`).
- Not trusted: anything a student or teacher types, text from AI assistants and models (show as text, never
  as HTML), URL parameters, uploaded files.

## What contributors and AI assistants may change

Fine without asking: code, tests, docs, new migrations (safe to run twice; never edit an old one).
Needs a maintainer's go: anything that loosens a row-level rule, a limit or the sign-in checks; real AI
calls beyond the capped evals; new dependencies; deleting data.
Releases: the release workflow waits for a maintainer's approval in the `production` environment. For
now, while there are no real students and no real student data, the maintainer lets their own AI
assistant merge its own pull requests once every check is green, and approve routine releases of
checked code. That standing OK ends when real students or real data arrive, and never covers deleting
data, spending money or real student data.
Never: commit a secret, point a scanner at someone else's server, disable a test to get green, or put real
student data in tests, issues or screenshots.

A change that adds a table needs RLS on, an own-rows policy and a test that does what the attacker would.
Unfixed weaknesses go to a private report, not a public issue.
