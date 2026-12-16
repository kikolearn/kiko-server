// Kiko server: an MCP server (/mcp) and web API (/api/v1) that let teachers' AI assistants make
// grammar quizzes and GPS tours and mark writing, plus web pages to play them. Checked over HTTP
// by the contract tests (contract-tests/).
//
//	/                                          a short "it works" answer
//	/health                                    "are you awake?"
//	/.well-known/oauth-protected-resource/mcp  tells assistants where to sign in (Supabase)
//	/mcp                                       the MCP server (mcp.go)
//	/api/v1/...                                the web API (api.go), same tools
//	/docs, /openapi.json                       the web API's interactive docs
//	/play/...                                  the web player: students play quizzes and tours (web.go)
//	/teach/..., /quiz/{id}, /tour, /class-sets/{id}  the teacher's pages (teach.go)
//	/oauth/consent                             "Allow access?" when an AI assistant signs in
//
// Run it: `go run .` (settings come from environment variables, see config.go).
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"
)

// ===========================================================================
// Settings
// ===========================================================================

const (
	// How long a request may take to send its headers, and its body.
	READ_HEADER_TIMEOUT = 10 * time.Second
	READ_TIMEOUT        = 60 * time.Second
	// How long writing an answer may take: longer than the slowest call (an AI marking, up to
	// ANTHROPIC_TIMEOUT plus its retries).
	WRITE_TIMEOUT = ANTHROPIC_TIMEOUT + time.Minute
	// How long an idle keep-alive connection stays open.
	IDLE_TIMEOUT = 2 * time.Minute
	// After SIGTERM, how long running requests may take to finish. Cloud Run and Docker stop the
	// program about 10 seconds after SIGTERM, so a little less than that.
	SHUTDOWN_TIMEOUT = 8 * time.Second
	// The biggest request body anyone may send (MCP calls, forms; the web API has the same limit).
	MAX_BODY_BYTES = 2 << 20
)

// ===========================================================================

func main() {
	cfg, err := loadConfig()
	if err != nil {
		logEvent("error", "not_set_up", Row{"error": err.Error()})
		os.Exit(2)
	}
	logLevel.Set(cfg.LogLevel)
	if len(os.Args) > 1 && os.Args[1] == "stdio" { // `kiko-server stdio`: MCP over stdin/stdout (stdio.go)
		if err := runStdio(cfg); err != nil {
			logEvent("error", "stopped", Row{"error": err.Error()})
			os.Exit(1)
		}
		return
	}
	stopTracing, err := setupTracing(cfg)
	if err != nil {
		logEvent("error", "not_set_up", Row{"error": err.Error()})
		os.Exit(2)
	}
	logEvent("info", "started", startedFields(cfg))

	// Hosts (Docker, Cloud Run) send SIGTERM before they stop the server: finish what's running.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, os.Interrupt)
	listener, err := net.Listen("tcp", ":"+cfg.Port)
	if err == nil {
		err = serve(newServer(newRouter(cfg)), listener, stop)
	}
	if err != nil {
		logEvent("error", "stopped", Row{"error": err.Error()})
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), SHUTDOWN_TIMEOUT)
	defer cancel()
	stopTracing(ctx) // send the last traces
}

// newServer: the HTTP server with its time limits (a slow client can't hold a connection open).
func newServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: READ_HEADER_TIMEOUT,
		ReadTimeout:       READ_TIMEOUT,
		WriteTimeout:      WRITE_TIMEOUT,
		IdleTimeout:       IDLE_TIMEOUT,
	}
}

// serve answers requests until a signal arrives on stop, then lets running requests finish (up to
// SHUTDOWN_TIMEOUT) and only then returns. (Serve itself returns as soon as shutting down starts,
// so main must wait for Shutdown, not for Serve: Go's documentation warns about exactly this.)
func serve(server *http.Server, listener net.Listener, stop <-chan os.Signal) error {
	finished := make(chan error, 1)
	go func() {
		<-stop
		logEvent("info", "stopping", nil)
		ctx, cancel := context.WithTimeout(context.Background(), SHUTDOWN_TIMEOUT)
		defer cancel()
		finished <- server.Shutdown(ctx)
	}()
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-finished
}

// startedFields: what the start-up log line says, so whoever runs the server sees which optional
// parts are on (never the keys themselves).
func startedFields(cfg Config) Row {
	return Row{
		"port": cfg.Port, "public_url": cfg.PublicURL, "tools_version": TOOLS_VERSION,
		"ai_marker":         cfg.AnthropicAPIKey != "",
		"ai_server_day_usd": cfg.AISpendUSDPerDayTotal,
		"langfuse":          cfg.LangfusePublicKey != "" && cfg.LangfuseSecretKey != "",
		"otlp_traces":       otlpWanted(),
		"own_marking_guide": cfg.MarkingGuideFile != "",
		"own_marker_rules":  cfg.MarkerRulesFile != "",
		"address_header":    cfg.AddressHeader,
		"log_level":         cfg.LogLevel.String(),
		"web_player":        cfg.WebPlayer,
	}
}

// newRouter sends each request to the right place. Java comparison: a servlet mapping.
func newRouter(cfg Config) http.Handler {
	api := newAPI(cfg)
	mcpEndpoint := newMCPEndpoint(cfg)
	pages := newPages(cfg)
	pagesHandler := pages.Handler()
	return traceRequests(logRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() { // a bug in one request must not stop the server (like a catch-all in a servlet filter)
			if p := recover(); p != nil {
				logEventCtx(r.Context(), "error", "panic", Row{"route": routeFor(r.URL.Path), "error": fmt.Sprint(p), "stack": string(debug.Stack())})
				writeError(w, r, withCode("internal", SOMETHING_WENT_WRONG))
			}
		}()
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, MAX_BODY_BYTES)
		}
		path := r.URL.Path
		switch {
		case path == "/" && cfg.WebPlayer && strings.Contains(r.Header.Get("Accept"), "text/html"):
			http.Redirect(w, r, "/play", http.StatusSeeOther) // a browser: the player
		case path == "/" && cfg.WebPlayer:
			writeJSON(w, 200, Row{"ok": true, "mcp": "/mcp", "web_api_docs": "/docs", "play": "/play", "teachers": "/teach"})
		case path == "/":
			writeJSON(w, 200, Row{"ok": true, "mcp": "/mcp", "web_api_docs": "/docs"})
		case path == "/health":
			writeJSON(w, 200, Row{"ok": true})
		case path == METADATA_PATH || path == "/.well-known/oauth-protected-resource":
			resourceMetadata(w, cfg)
		case path == "/mcp":
			mcpEndpoint.ServeHTTP(w, r)
		case path == API_PREFIX || strings.HasPrefix(path, API_PREFIX+"/"):
			api.ServeHTTP(w, r)
		case path == "/docs":
			docsPage(w)
		case path == "/openapi.json":
			w.Header().Set("Access-Control-Allow-Origin", "*")
			writeJSON(w, 200, openAPISpec(cfg))
		case cfg.WebPlayer && pages.Handles(r):
			pagesHandler.ServeHTTP(w, r)
		default:
			writeError(w, r, withCode("no_such_route", "There's no such page here."))
		}
	})))
}

// resourceMetadata: RFC 9728 "protected resource metadata": which sign-in server issues
// tokens for /mcp.
func resourceMetadata(w http.ResponseWriter, cfg Config) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	writeJSON(w, 200, Row{
		"resource":                 cfg.PublicURL + "/mcp",
		"authorization_servers":    []string{cfg.AuthIssuerURL()},
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "Kiko Learning classroom tools",
	})
}
