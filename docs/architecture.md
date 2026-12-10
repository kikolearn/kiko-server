# How the Kiko server fits together

Four pictures of the server: what talks to what, what happens when an AI assistant makes a quiz,
how students play without an account, and how a change gets from a pull request to a release.
GitHub draws the diagrams from the text below, so they change in the same pull request as the code.

## 1. The big picture

One Go program with two front doors (MCP for AI assistants, a web API for everything else) and
a web player for students. It never holds a master database key: it passes on the teacher's own
sign-in token, and Postgres row-level security decides what each request may see.

```mermaid
flowchart LR
    subgraph People["Who uses it"]
        AI["AI assistant<br/>Claude · ChatGPT · any MCP client"]
        Teacher["Teacher<br/>browser"]
        Student["Student<br/>phone browser, no account"]
        Prog["Other programs<br/>any HTTP client"]
    end

    subgraph Kiko["Kiko server · one Go binary"]
        MCP["/mcp<br/>37 MCP tools"]
        API["/api/v1<br/>web API + OpenAPI docs"]
        Pages["/teach · /oauth/consent<br/>teacher pages (templ + htmx)"]
        Play["/play<br/>quiz and tour player"]
        Core["Quizzes · Tours · Writing · Games<br/>limits · AI budget"]
    end

    subgraph Data["Supabase stack (hosted, or in docker compose)"]
        Auth["Supabase Auth<br/>sign-in + OAuth 2.1 server"]
        Rest["PostgREST"]
        PG[("Postgres 17<br/>row-level security<br/>play_* functions")]
    end

    Claude["Anthropic API<br/>AI essay marker (optional)"]
    LF["Langfuse<br/>traces via OpenTelemetry (optional)"]

    AI -- "OAuth 2.1 + MCP" --> MCP
    Prog -- "Bearer token" --> API
    Teacher --> Pages
    Student -- "game code" --> Play
    MCP --> Core
    API --> Core
    Pages --> Core
    Play --> Core
    Core -- "whose token is this?" --> Auth
    Core -- "as the teacher, or as anon" --> Rest
    Rest --> PG
    Auth --> PG
    Core -. "mark_essay" .-> Claude
    Core -. "every tool call" .-> LF
```

Runs as `docker compose up` on one machine (Postgres, Supabase Auth, PostgREST, a Caddy gateway
and the server), or as the single container `ghcr.io/kikolearn/kiko-server` next to a hosted
Supabase project, on any host that takes a container (Cloud Run, Fly.io, a VPS).

## 2. An AI assistant makes a quiz

The teacher types *"Make an A2 quiz on the past simple"*. The first time, the assistant signs
the teacher in through OAuth; after that every tool call carries the teacher's token.

```mermaid
sequenceDiagram
    autonumber
    actor T as Teacher
    participant A as AI assistant
    participant K as Kiko server
    participant S as Supabase Auth
    participant DB as PostgREST + Postgres

    Note over A,S: First time only: sign-in with OAuth 2.1
    A->>K: GET /.well-known/oauth-protected-resource/mcp
    K-->>A: "sign in at Supabase Auth"
    A->>S: authorise (PKCE, dynamic client registration)
    S->>K: show /oauth/consent
    T->>K: taps "Allow"
    S-->>A: access token for this teacher

    Note over T,DB: Every request
    T->>A: "Make an A2 quiz on the past simple"
    A->>K: tools/call create_quiz_set (Bearer token)
    K->>S: GET /auth/v1/user: whose token?
    S-->>K: teacher id (signature + expiry checked)
    K->>K: role, rate limits, validate input
    K->>DB: rpc kiko_create_quiz_set (as the teacher)
    DB->>DB: row-level security: own rows only
    DB-->>K: new quiz set
    K-->>A: result + link to the quiz page
    A-->>T: "Done: 2 quizzes, 8 questions each" + link
```

The server never sees the database's service key or JWT secret. If the token is not a teacher's,
or the teacher is over a daily limit, the tool answers with a plain-English reason the assistant
can pass on.

## 3. A class plays a live quiz

Students need no account and no app: a code (or the QR code on the board) and a name.

```mermaid
sequenceDiagram
    autonumber
    actor T as Teacher
    participant K as Kiko server
    participant DB as Postgres (play_* functions)
    actor St as Student phone

    T->>K: Start a game (assistant tool or /teach)
    K->>DB: rpc kiko_start_game (as the teacher)
    DB-->>K: game code
    K-->>T: QR code + code for the board
    St->>K: /play/quiz/{code}, types a name
    K->>DB: rpc play_join (publishable key only)
    K-->>St: secret in an HttpOnly cookie
    loop each question
        St->>K: answer (htmx, no page reload)
        K->>DB: rpc play_answer_quiz (player id + secret)
        DB-->>K: right/wrong, points
    end
    T->>K: results page refreshes every 5 s
    K-->>T: live ranking
```

Tours work the same way: at each stop the phone's GPS (or a code word on a sign there) unlocks
the tasks, through `play_reach_stop` and `play_answer_task`.

## 4. From pull request to release

```mermaid
flowchart LR
    PR["Pull request"] --> Check

    subgraph Check["check.yml · every PR and push to main"]
        direction TB
        Lint["golangci-lint · gofmt<br/>govulncheck"]
        Templ["templ generate<br/>is up to date"]
        Unit["go test<br/>unit + fuzz seeds"]
        Contract["contract tests<br/>whole server over HTTP,<br/>pretend Supabase / Claude / Langfuse"]
        RealDB["contract tests on real Postgres<br/>(testcontainers)"]
        Compose["docker compose up<br/>sign up a teacher, find the example quiz"]
    end

    Check --> Merge["merge to main"]
    Merge --> Tag["tag v*"]
    Tag --> Release

    subgraph Release["release.yml · GoReleaser"]
        direction TB
        Bins["binaries<br/>Linux · macOS · Windows, amd64 + arm64"]
        Image["Docker image<br/>ghcr.io/kikolearn/kiko-server"]
        Notes["GitHub release + checksums"]
    end

    Release --> Registry["mcp-registry.yml<br/>listed in the official MCP Registry<br/>(GitHub OIDC, no token)"]

    Nightly["nightly.yml · 02:17 UTC<br/>fuzzing (4 targets) · load test · govulncheck"] -.-> Merge
```
