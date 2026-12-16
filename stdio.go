package main

// `kiko-server stdio`: the same MCP tools over standard input and output instead of HTTP, for
// MCP clients and directories (such as Glama) that start a server as a local program.
//
// Listing the tools needs no sign-in. Using one does: set KIKO_ACCESS_TOKEN to a teacher's
// Supabase access token (it is checked on every call, like the Bearer token over HTTP; tokens last
// an hour). Without it, every tool answers "Please sign in" and nothing is read or changed.
//
// Java comparison: a second `main` entry point that reuses the same service objects.

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The environment variable that holds the teacher's sign-in token in stdio mode.
const STDIO_TOKEN_ENV = "KIKO_ACCESS_TOKEN"

// What a tool answers in stdio mode when no token was given.
const STDIO_NOT_SIGNED_IN = "Please sign in first: this server runs over stdio, so set " + STDIO_TOKEN_ENV +
	" to a teacher's sign-in token, or connect to the server's /mcp address over HTTP instead."

// runStdio serves MCP on stdin/stdout until the client closes it (or SIGTERM). Logs go to stderr,
// because stdout carries the MCP messages.
func runStdio(cfg Config) error {
	logger = slog.New(requestIDHandler{slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel, ReplaceAttr: cloudLoggingNames})})
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	logEvent("info", "started", Row{"transport": "stdio", "tools_version": TOOLS_VERSION, "signed_in": os.Getenv(STDIO_TOKEN_ENV) != ""})
	telemetry := newTelemetry(cfg)
	defer telemetry.Flush()
	server := buildMCPServer(ctx, cfg, nil, telemetry) // nil caller: found per call (stdioCaller)
	return server.Run(ctx, &mcp.StdioTransport{})
}

// stdioCaller: who is calling in stdio mode, from STDIO_TOKEN_ENV (nil + a friendly error if unset).
func stdioCaller(ctx context.Context, cfg Config) (*Caller, error) {
	token := os.Getenv(STDIO_TOKEN_ENV)
	if token == "" {
		return nil, notSignedIn(STDIO_NOT_SIGNED_IN)
	}
	return callerForToken(ctx, cfg, token)
}
