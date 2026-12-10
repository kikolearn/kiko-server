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
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func main() {
	cfg, err := loadConfig()
	if err != nil {
		logEvent("error", "not_set_up", Row{"error": err.Error()})
		os.Exit(2)
	}
	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           newRouter(cfg),
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Hosts (Docker, Cloud Run) send SIGTERM before they stop the server: finish what's running.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, os.Interrupt)
	go func() {
		<-stop
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	}()

	logEvent("info", "started", Row{"port": cfg.Port, "public_url": cfg.PublicURL, "tools_version": TOOLS_VERSION})
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logEvent("error", "stopped", Row{"error": err.Error()})
		os.Exit(1)
	}
	sending.Wait() // the last Langfuse traces
}

// newRouter sends each request to the right place. Java comparison: a servlet mapping.
func newRouter(cfg Config) http.Handler {
	api := newAPI(cfg)
	mcpEndpoint := newMCPEndpoint(cfg)
	pages := newPages(cfg)
	pagesHandler := pages.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() { // a bug in one request must not stop the server (like a catch-all in a servlet filter)
			if p := recover(); p != nil {
				logEvent("error", "panic", Row{"path": r.URL.Path, "error": p})
				writeError(w, r, withCode("internal", SOMETHING_WENT_WRONG))
			}
		}()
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
	})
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
