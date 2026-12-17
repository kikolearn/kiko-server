# Changelog

What changed in each release. Releases are tags `vX.Y.Z`; each has binaries and a Docker image
(`ghcr.io/kikolearn/kiko-server`). Database changes come as new files in `supabase/migrations/`.

## Unreleased

- **Keys with a stray line break work.** `ANTHROPIC_API_KEY` and the Langfuse keys are trimmed of spaces and line breaks
  when read, so a key pasted into a secret store with a hidden carriage return no longer makes every AI call fail.
- Penetration test: results of the AI marker prompt-injection check added to `docs/penetration-test.md`
  (8 attacks with the real model, none raised the level or leaked the marker's instructions).

- **`find_places_nearby`** (tools version 14): real places of one kind (cafe, restaurant, pub, park, museum,
  gallery, viewpoint, street_art, monument, station ... 20 kinds) around a spot given as a name or lat/lng, nearest
  first, from OpenStreetMap (Overpass). So "make a café trail near the station" uses places that exist, not ones an
  assistant remembers. Private places and ones without a name are left out. One request at a time, 2 seconds apart,
  answers kept for a day, a User-Agent naming the server, and "© OpenStreetMap contributors" on every answer.
  `OVERPASS_URL` points it at your own Overpass, or `off`. Tour safety rules are untouched (they live in the apps).

- **`find_place`** (tools version 13): looks a place up on OpenStreetMap (Nominatim) and gives its exact
  coordinates, so an assistant building a tour stops guessing them (a pretend-teacher test put guessed Brighton
  seafront stops in the sea 9 times out of 10). One search a second across the server, answers kept for a week,
  a User-Agent naming the server, as the public server's rules ask. `PLACE_SEARCH_URL` points it at your own
  Nominatim, or `off`. The instructions now tell assistants to look every stop up with it and to give every stop
  a photo task and an answer task.

- Reading texts get a page, `/reading-texts/{id}` (parts, questions with the right answer and the parts they need,
  finds, word hints), and `create_reading_text` / `list_reading_texts` answer with its `link`.
- Server instructions, after a pretend-teacher test with a small model (5 runs before and after): tour stops must be
  walkable (not in the sea), looked up when the assistant has a map tool, else best-known and flagged approximate, show tour stops before saving, speaking questions must be open (never
  start with Do/Is/Can...), every reading question says the parts it needs, never make up a link, and name what
  will be deleted and wait for a yes before deleting.
- **Security (penetration test, 15 Dec 2026, `docs/penetration-test.md`):** one teacher could switch the AI marker
  off for every teacher until midnight by adding a made-up usage row ($500) to the database with their own sign-in.
  The server-wide AI total now counts each teacher for at most their role's own daily allowance
  (`kiko_ai_spend_today_total(p_caps)`). A teacher could also put a quiz set, tour, class set or student into another
  teacher's class; the class must now be their own. Migration `20261215100000_penetration_test_fixes.sql`.
  The teacher sign-in form allows `SIGN_INS_PER_MINUTE` (10) tries a minute per address and per email, sign-up
  `SIGN_UPS_PER_MINUTE` (3) per address; every answer carries `X-Content-Type-Options: nosniff`; the `/docs` page has
  a strict Content-Security-Policy and no longer keeps a typed-in token in the browser.

- Releases: "Run workflow" on the release workflow now waits for a maintainer's Approve (the `production`
  environment), then tags, releases and can deploy to Cloud Run; untick "release" to only deploy (rollback).
  See docs/releasing.md. Pushing a tag by hand still works.
- Tests: the row-level security tests (real database) now also prove that nobody else reads, changes, deletes or adds
  reading texts, lesson plans and plan steps.
- **Reading texts** (tools version 12): `create_reading_text` and `list_reading_texts` (web API `POST`/`GET
  /api/v1/reading-texts`). A teacher's AI assistant writes a text for the reading activities (jigsaw reading,
  scan race, put it in order, predict and reveal, tap a word) and saves it: title, level, optional weekly theme,
  2-8 parts, questions with the parts they need, word hints, and finds whose answer must be copied exactly from the
  text. The server only checks and saves it (no AI calls). Migration `20261214060000_reading_texts.sql`.
- Database: lesson plans get a whole-lesson theme (`week`, 1-16) and `focus` (a few words, e.g. "Italy"); shared plans show them and copies keep them.
- Pages ask for `/static/…?v=<fingerprint>`, so after an update browsers fetch the new stylesheet and scripts at once instead of using their day-old copy.
- Live quiz board: the QR code no longer overlaps the join link, Copy button and code in the waiting room (below it on narrow screens).
- Live quiz: the answer buttons on phones are coloured like the teacher's screen (A red, B blue, C gold, D green).
- Game pages: a "📋 Copy the link" button next to the QR code (handy for testing as a student yourself).
- Live quiz: the answer buttons no longer flash every 2 seconds while the page checks for news (only a form that is
  sending dims its buttons).
- **Live quizzes** (tools version 11): a quiz game can be played live, like a classroom quiz show. The teacher picks
  "Live: everyone together" (now the default on the start form) or "Each at their own pace", and seconds a question
  (10-60). Everyone gets the same question at the same time; it closes when every player has answered or the time is
  up, then each phone shows the right answer, the player's place ("2nd of 6") and the top 5 with names and scores
  (their own row added under it when they aren't in it). The next question opens by itself after 8 s, or when the
  teacher taps Next. The teacher's game page becomes a projector screen: QR code and Start, who has answered (ticks
  only), Show the answer now, Pause, answer bars, top 5, podium at the end. Points: 500-1,000 for a right answer
  (faster = more) plus 100 for each right answer in a row before it (up to +500); own-pace games keep 100. Scores
  don't change while a question is open, so they can't give away who was right. Nothing runs in the background:
  whoever looks next moves the game on, and pages that ask again with nothing new get "204 No Content". start_game
  takes `live` and `seconds`. Migration `20261213000000_live_quiz.sql`.
- **"Add Kiko to your AI assistant: works with ChatGPT, Gemini, Claude and Mistral"** on the sign-up page, the
  teacher home and the README (the four assistants tested on real accounts). The teacher home now has setup steps for
  all four, in that order, including new Le Chat (Mistral) steps.
- **Lesson plans (database):** tables `lesson_plans` and `lesson_plan_steps`: a teacher's activities for one lesson,
  in order, each step keeping its activity's kind and settings. Shared like question sets (private, share link and
  copy, admin-only public). Assistant tools come later. Migration `20261212210000_lesson_plans.sql`.
- **Showcase:** an admin taps "⭐ Add to showcase" on a quiz set, tour or question set. The server copies it into the
  showcase owner's account (`server_settings.showcase_owner`, else the admin), so changing or deleting the original
  never breaks a posted link. `/showcase` lists them for anyone; `/s/{name}` (e.g. `/s/bruno-latour-c1`) opens one: a
  quiz or tour game that never closes (`games.showcase`), or a question set's shared page (it becomes a public set).
  Everyone plays on their own and shares one scoreboard; a taken name gets a number ("Mai 2"); players are deleted
  after 30 days. Play pages have link-preview tags. Migration `20261212200000_showcase.sql`.
- **Treasure hunt tours** (tools version 10): new tours show one stop at a time (`in_order`, default true; tours
  saved before keep letting groups choose). In the web player a group sees only the stops it reached and the next
  one, and can't reach a later stop first. Stop tasks can ask for N full sentences (`sentences`, 1-3): the player
  checks each sentence for free (capital letter, `. ! ?`, 3+ words, a verb; `sentences.go`) and shows only a squiggly
  line and "Write a full sentence", never what is wrong. An optional `final_task` ({prompt, word_target}, e.g. "Describe
  your day", ~70 words) opens once the stops are done. Migration `20261212120000_tour_treasure_hunt.sql`.
- **"For developers"** on `/teach/assistants`: one line on adding the address to any MCP client, plus the Claude Code
  command and VS Code / Cursor config to copy.
- **Tool titles and hints:** every tool has a plain title ("Make a walking tour", "Delete a quiz set" ...) for
  assistants that list tools (Le Chat / Vibe asks per tool); `change_question` and `update_question_set` are now
  marked as changing existing data. Le Chat steps say how to allow all tools at once.
- **"Allow access?" page** names the assistant ("Allow Le Chat / Vibe (Mistral) to use your Kiko account?") when the
  sign-in goes back to a known assistant's site, explains the technical app name, and says to tap Allow.
  `/teach/assistants` says up front that every assistant shows this page.
- **Connector steps on `/teach`:** Claude, then Gemini (new, free), then ChatGPT with the value for each form field and
  which fields to leave alone.
- **Tour maps load again:** pages sent no Referer to OpenStreetMap (`<meta name="referrer" content="same-origin">`),
  so every tile came back "403 Access blocked". Pages now use `strict-origin-when-cross-origin` (other sites see
  only the server's address, never a game code), and the attribution links to OSM's copyright page. Tests:
  `web/maptiles_test.go`, `TestReferrerPolicySendsOurAddress`, and `browser-checks/map-tiles.mjs` (a real browser
  plays the example tour: in the compose check with pretend tiles, and every night against the public demo with
  real ones).
- **`/teach/assistants` grouped:** "Works on a free account" (Claude, Gemini, Grok, Le Chat / Vibe), "Needs a paid plan"
  (ChatGPT, Perplexity, Microsoft 365 Copilot), "For developers" (Claude Code command, VS Code and Cursor `mcp.json` to copy, with the address filled in), with the connector address and a Copy button at the top and in each one; each with a link to the official page about plans
  and "✓ Verified (free plan / paid plan)" or "Supported (not yet verified by us)". Grok: + in the chat box → Add connector → (bottom of the list) Create custom connector.
- **Assistants pick Kiko for tours:** the server instructions and `create_tour` say to save any class walking tour
  with these tools, not a maps tool (Gemini used Google Maps until told). The server now calls itself **Kiko** (was
  "Classroom tools"), and every example request starts "Use Kiko to …" (Gemini and Grok searched the web or used
  maps otherwise). Gemini: tap "Always allow". The instructions also say to make a new thing when asked, not
  hand back a similar one that exists (Grok returned an older quiz).

- **Gemini** on `/teach/assistants`: works on free personal accounts; steps are Menu ☰ → Connectors → + Custom.
- **Question set pages:** `/question-sets/{id}` (the teacher's set: questions, follow-ups, share link, "Show on the
  board") and `/question-sets/shared/{code}` (anyone with a share link; teachers copy it with one tap). The links the
  question set tools give back went to pages this server didn't have ("no_such_route").
- **Test:** `TestEveryToolLinkOpensAPage` (contract tests, real database) opens every link any tool gives back and
  fails on anything but a page.
- **Game codes:** a code with broken bytes next to a space is cleaned the same way every time (found by the nightly
  fuzz test).
- **Claude steps** on `/teach` and `/teach/assistants` follow Claude's new Plugins page (Plugins → Add ⌄ → Add custom connector), tested on the demo.

- **Teacher home in three steps:** 1. start the example quiz (and open the student view in a new tab), 2. connect
  your AI assistant, with a status box that turns green by itself when the assistant signs in (and the page
  reloads when it has made something), 3. example requests to copy. The ChatGPT steps follow its new Plugins menu.
- **Sign-up page:** a one-line pitch and three feature tiles above the form.
- **`/teach/assistants`:** which AI assistants work, on which plans, with a link to each one's connector page
  (public, no sign-in). Data in `web/assistants.go`.
- **Milestones:** how far new teachers get (signed up, connected an assistant, made something, started a game,
  someone joined), counted in `kiko_milestones` (kept when an account is deleted, no names) and shown to admins on
  `/teach/stats`. Migration `20261211100000_milestones.sql`.
- **`PUBLIC_DEMO=on`** (off by default), for a public try-out copy: "▶ Try it now, no sign-up" makes a guest
  account with the examples (3 a minute per address; it can't connect an assistant), and links to Kiko
  Learning's Talk Rounds after a game and on the board.
- **Small:** the game page's student link is a link; "Teacher?" link on `/play`; "1 quiz", not "1 quizzes";
  sign-out can go on to another page (`?next=`).

- **Teacher pages:** the sign-in page leads with "Make your free teacher account" (signing in is the second
  card), and the teacher home opens with "Connect your AI assistant": the connector address with a Copy button,
  step-by-step for Claude, ChatGPT and others, and example requests to copy (`static/copy.js`).

- **README:** a demo GIF (teacher's screen and a student's phone), made by `scripts/demo-gif/record.mjs`
  so it can be made again after page changes.

- **MCP Registry:** each release is listed in the official MCP Registry by a workflow
  (`.github/workflows/mcp-registry.yml`, GitHub OIDC sign-in, no token).

- **`kiko-server stdio`:** the MCP tools over stdin/stdout. Listing tools needs no sign-in (so directories
  such as Glama can check the server); tools need `KIKO_ACCESS_TOKEN`. Glama's build settings: `docs/glama.md`.
- **MCP Registry workflow:** installs a fixed `mcp-publisher` version with retries (the v0.6.0 listing failed
  on 11 Dec 2026 because "latest" briefly had no files).

## v0.4.1 (10 Dec 2026)

- **CLA:** names who "Kiko Learning" is (Gregory Ball, trading as Kiko Learning) and lets the
  rights pass to a successor, such as a company that takes over the project.
- **MCP Registry:** `server.json` points at this release's image.

## v0.4.0 (10 Dec 2026)

- **Question sets on the board:** the teacher pages list your question sets (and public picks) with
  "Show on the board": `/teach/board/{id}` shows one question big on the classroom screen with its
  follow-ups, in a shuffled order, with Next / Back (Space and arrow keys) and full screen. No phones,
  pairs or timers.

## v0.3.0 (10 Dec 2026)

- **Games:** the teacher can stop new players joining and remove a player; at most 60 new players a
  minute per game (checked in the database); game codes from a strong random source; teachers may
  only close or lock their games, a game must play their own quiz or tour and is open at most 14
  days. New migration `20261210160000_safer_games.sql`.
- **Tours:** changes that arrive at the same moment no longer overwrite each other or pass the
  30-stop limit.
- **Fixes:** two edge cases found by fuzzing (a sign-in token with `null` claims; a database error
  with no message).
- **Tests:** row-level security tested straight against the database, security regression tests,
  calls at once, the race detector in CI, more fuzz targets, page render tests.
- **Limits:** the per-minute limits are a token bucket (`golang.org/x/time/rate`), so twice the
  limit can no longer get through across the turn of a minute. `tools.json` is read once, not on
  every MCP request.
- **Docs:** using the web API, upgrades and backups, the data model, this changelog.

## v0.2.0 (10 Dec 2026)

- **Security:** HTML in tour stop names can't run on the map; a Content Security Policy on every
  page; sign-in can't send you to another site; `ADDRESS_HEADER` empty means "no proxy"; AI calls
  sent at the same moment can't pass a teacher's AI limit; a server-wide AI spend cap
  (`AI_SPEND_USD_PER_DAY_TOTAL`, default 10 US dollars); new teachers start as guest teachers.
- **Logs (GDPR):** no usernames in logs, only account ids; the database's own words only at debug
  level; a request id and one line per request; stack traces for crashes; `LOG_LEVEL`.
- **Tracing:** any OpenTelemetry backend (`OTEL_EXPORTER_OTLP_ENDPOINT`), spans per request and per
  Supabase call, an incoming `traceparent` is carried on; Langfuse gets only tool calls.
- **Server:** waits for running requests when it stops; time limits and a 2 MB body limit.
- **New:** `WEB_PLAYER=off` (only the MCP server and web API); speaking question sets, shared by link.
- **Tests:** the teacher pages and the "Allow access?" page.

## v0.1.0 (10 Dec 2026)

First public release: the MCP server and web API (grammar quizzes, GPS tours, marked writing,
AI marking), the web player (quizzes and tours on students' phones, no account), the teacher
pages, docker-compose with Supabase Auth and PostgREST.
