# Glama build settings

[Glama](https://glama.ai/mcp/servers/kikolearn/kiko-server) builds each MCP server itself and starts it
in a sandbox to list its tools. That build gives the listing its "Dockerfile" and "release" marks and its
quality score. Glama makes the Dockerfile from a form (Admin → Dockerfile, maintainers only), not from
this repository's `Dockerfile`, and it runs the server over stdio, so it uses `kiko-server stdio`.

Fill in the form with these values:

| Field | Value |
| --- | --- |
| Build steps | `curl -fsSL https://github.com/kikolearn/kiko-server/releases/download/v0.12.0/kiko-server_0.12.0_linux_amd64.tar.gz -o /tmp/k.tgz` then `tar xzf /tmp/k.tgz -C /usr/local/bin kiko-server` |
| CMD arguments | `kiko-server`, `stdio` |
| Environment variables | `SUPABASE_URL` (required), `SUPABASE_PUBLISHABLE_KEY` (required), `KIKO_ACCESS_TOKEN` (optional, secret) |
| Placeholder values | `SUPABASE_URL` = `https://example.supabase.co`, `SUPABASE_PUBLISHABLE_KEY` = `placeholder` |

The placeholders are enough: listing tools never calls Supabase, and without `KIKO_ACCESS_TOKEN` every
tool answers "Please sign in" without reading or changing anything.

Then: wait for the build test to pass, press **Make Release**, and publish it on the releases page
(Admin → Dockerfile → Releases).

After a new release, change the version in the build step and make a new Glama release.
