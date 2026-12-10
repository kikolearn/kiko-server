package main

// Settings, read from environment variables when the server starts (see .env.example for the
// full list). Java comparison: like reading application.properties into a
// @ConfigurationProperties class, once, at start-up.

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// ===========================================================================
// Settings
// ===========================================================================

const (
	// How long to wait for Supabase before giving up.
	SUPABASE_TIMEOUT = 15 * time.Second
	// How long a checked sign-in token is remembered, so a busy assistant doesn't make us ask
	// Supabase on every call. Short, so a switched-off teacher is noticed soon.
	TOKEN_CACHE_TIME = 60 * time.Second
	// Most remembered tokens before the memory is emptied (never grows without limit).
	TOKEN_CACHE_MAX = 10_000
	// Requests a minute from one internet address, and calls a minute per teacher.
	ADDRESS_PER_MINUTE = 120
	TEACHER_PER_MINUTE = 60
	// How long the AI marker may take (a long essay with every mistake can take a minute or two).
	ANTHROPIC_TIMEOUT = 3 * time.Minute
	// Tries again when the AI is busy (like the Anthropic SDKs' default of 2 retries).
	ANTHROPIC_RETRIES = 2
	// The default port; Cloud Run and most hosts set PORT themselves.
	DEFAULT_PORT = "8080"
	// Used for Langfuse traces only when LANGFUSE_PUBLIC_KEY and LANGFUSE_SECRET_KEY are set.
	DEFAULT_LANGFUSE_URL = "https://cloud.langfuse.com"
)

// Roles that may use the teacher tools (teachers.role in the database).
var TEACHER_ROLES = []string{"admin", "teacher", "guest_teacher"}

// ===========================================================================

// Config is everything the server needs to know about where it runs.
type Config struct {
	SupabaseURL            string // your Supabase project (or the docker-compose gateway): required
	SupabasePublishableKey string // its publishable ("anon") key, safe to share: required
	// The Supabase address as assistants (and browsers) see it, when the server reaches Supabase by
	// another address (docker-compose: the server uses http://gateway:8000, everyone else
	// http://localhost:8000). Default: SupabaseURL.
	SupabasePublicURL string
	AppURL            string // a front-end app for links back to what was made; default: this server's own pages
	PublicURL         string // where this server is reached, no slash at the end
	LangfuseBaseURL   string
	LangfusePublicKey string // secret
	LangfuseSecretKey string // secret
	AnthropicAPIKey   string // secret; without it mark_essay says it isn't set up
	AnthropicBaseURL  string
	// Your own marking rules, instead of the generic CEFR ones in shared/ (optional):
	// MARKING_GUIDE_FILE is what assistants read (get_marking_guide); MARKER_RULES_FILE is the
	// AI marker's system prompt (mark_essay). Plain Markdown files.
	MarkingGuideFile string
	MarkerRulesFile  string
	// Which request header holds the caller's internet address. Cloud Run: X-Forwarded-For
	// (the last address in it is the one Google saw). Tests send CF-Connecting-IP.
	AddressHeader string
	Port          string
}

// loadConfig reads the settings. It refuses to start without the two Supabase settings, so a
// copy of this server can never quietly talk to somebody else's database.
func loadConfig() (Config, error) {
	port := env("PORT", DEFAULT_PORT)
	publicURL := trimSlash(env("PUBLIC_URL", "http://localhost:"+port))
	cfg := Config{
		SupabaseURL:            trimSlash(env("SUPABASE_URL", "")),
		SupabasePublishableKey: env("SUPABASE_PUBLISHABLE_KEY", ""),
		SupabasePublicURL:      trimSlash(env("SUPABASE_PUBLIC_URL", env("SUPABASE_URL", ""))),
		AppURL:                 trimSlash(env("APP_URL", publicURL)),
		PublicURL:              publicURL,
		LangfuseBaseURL:        trimSlash(env("LANGFUSE_BASE_URL", DEFAULT_LANGFUSE_URL)),
		LangfusePublicKey:      os.Getenv("LANGFUSE_PUBLIC_KEY"),
		LangfuseSecretKey:      os.Getenv("LANGFUSE_SECRET_KEY"),
		AnthropicAPIKey:        os.Getenv("ANTHROPIC_API_KEY"),
		AnthropicBaseURL:       trimSlash(env("ANTHROPIC_BASE_URL", "https://api.anthropic.com")),
		MarkingGuideFile:       env("MARKING_GUIDE_FILE", ""),
		MarkerRulesFile:        env("MARKER_RULES_FILE", ""),
		AddressHeader:          env("ADDRESS_HEADER", "X-Forwarded-For"),
		Port:                   port,
	}
	var missing []string
	if cfg.SupabaseURL == "" {
		missing = append(missing, "SUPABASE_URL")
	}
	if cfg.SupabasePublishableKey == "" {
		missing = append(missing, "SUPABASE_PUBLISHABLE_KEY")
	}
	if len(missing) > 0 {
		return cfg, fmt.Errorf("please set %s (see .env.example and the README's quick start)", strings.Join(missing, " and "))
	}
	if err := useOwnMarkingRules(cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// useOwnMarkingRules swaps in the owner's marking guide and marker rules, when they gave files.
func useOwnMarkingRules(cfg Config) error {
	for _, f := range []struct {
		setting, path string
		target        *string
	}{
		{"MARKING_GUIDE_FILE", cfg.MarkingGuideFile, &MARKING_GUIDE},
		{"MARKER_RULES_FILE", cfg.MarkerRulesFile, &MARKER_INSTRUCTIONS},
	} {
		if f.path == "" {
			continue
		}
		raw, err := os.ReadFile(f.path)
		if err != nil {
			return fmt.Errorf("%s: %w", f.setting, err)
		}
		if strings.TrimSpace(string(raw)) == "" {
			return fmt.Errorf("%s: the file %s is empty", f.setting, f.path)
		}
		*f.target = strings.TrimRight(string(raw), " \t\r\n")
	}
	return nil
}

// AuthIssuerURL is where assistants sign in: Supabase Auth's OAuth 2.1 server.
// It is the public address: the assistant's browser goes there.
func (c Config) AuthIssuerURL() string { return c.SupabasePublicURL + "/auth/v1" }

func env(name, fallback string) string {
	// Trimmed: a secret pasted into a terminal often ends with a newline.
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func trimSlash(s string) string { return strings.TrimRight(s, "/") }
