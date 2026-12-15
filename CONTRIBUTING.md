# Contributing

Thanks for helping! Bug reports, ideas and pull requests are all welcome.

## Before you start

- For anything bigger than a small fix, open an issue first so we can agree on the idea.
- Pull requests need the [contributor licence agreement](CLA.md): tick the box in the pull
  request description.
- Be kind. Many people here are teachers first and programmers second.

## Making a change

1. Fork the repository and make a branch.
2. Make your change. Keep to the style of the code around it:
   - limits and settings are named `UPPER_CASE` constants at the top of their file;
   - comments say *why*, in plain English;
   - the server never uses a database service key: it acts as the signed-in teacher, and
     row-level security decides what they may see.
3. If you change a `.templ` file, run `go run github.com/a-h/templ/cmd/templ@v0.3.1118 generate`.
4. If you change what the server answers, change the contract tests in `contract-tests/` too.
5. If you change the database, add a new file in `supabase/migrations/` (never change an old one)
   and make it safe to run twice.
6. Run the checks:

   ```
   gofmt -l .
   go vet ./...
   go test -race ./...
   cd contract-tests && go test ./...
   KIKO_DB=real go test ./...   # needs Docker: the web player, teacher pages and database rules
   ```

   Without `KIKO_DB=real` about a third of the contract tests are skipped (the run says so). CI
   runs both, with the race detector.

7. Open the pull request and describe what changed and why. CI then also runs `golangci-lint`,
   `govulncheck`, the `templ generate` check, the contract tests against a real database, the
   compose quick start and a lint of `shared/openapi.json`; every night it fuzzes and load-tests.

## Style notes

- **`UPPER_CASE` constants are on purpose.** Every limit or setting (calls a minute, word limits,
  how long things are kept) is a named constant at the top of its file, in upper case so it stands
  out, not a number buried in the code. Go style would say `maxStops`; here findability wins.
- Write comments and messages in plain English for a teacher or a new contributor.
- Add a line to `CHANGELOG.md` under "Unreleased" for anything a server owner would notice.

## Releasing (maintainers)

Actions → release → "Run workflow" with a version (e.g. `1.2.3`). A maintainer approves it in the
`production` environment (one tap in the GitHub app), then the workflow tags `main`, builds the programs
for Linux, macOS and Windows and the Docker image `ghcr.io/kikolearn/kiko-server`, lists it in the MCP
Registry and (where set up) deploys it. Pushing a tag like `v1.2.3` by hand still works, with no approval
and no deploy. Details, the optional Cloud Run deploy and rollbacks: [docs/releasing.md](docs/releasing.md).
