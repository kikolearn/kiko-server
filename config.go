package main

// Settings, read from environment variables when the server starts (see .env.example for the
// full list). Java comparison: like reading application.properties into a
// @ConfigurationProperties class, once, at start-up.

import (
	"fmt"
	"log/slog"
	"math"
	"os"
	"slices"
	"strconv"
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
	// The most the whole server may spend on AI (mark_essay) a day, in US dollars, all teachers
	// together: the AI key is the server owner's. Change it with AI_SPEND_USD_PER_DAY_TOTAL.
	DEFAULT_AI_SPEND_USD_PER_DAY_TOTAL = 10.0
	// Used for Langfuse traces only when LANGFUSE_PUBLIC_KEY and LANGFUSE_SECRET_KEY are set.
	DEFAULT_LANGFUSE_URL = "https://cloud.langfuse.com"
)

// The tools that need the web player (students play on /play). WEB_PLAYER=off leaves them out.
var GAME_TOOLS = []string{"start_game", "get_game_results"}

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
	// The most the whole server may spend on AI a day, in US dollars (AI_SPEND_USD_PER_DAY_TOTAL).
	AISpendUSDPerDayTotal float64
	// Your own marking rules, instead of the generic CEFR ones in shared/ (optional):
	// MARKING_GUIDE_FILE is what assistants read (get_marking_guide); MARKER_RULES_FILE is the
	// AI marker's system prompt (mark_essay). Plain Markdown files.
	MarkingGuideFile string
	MarkerRulesFile  string
	// Where find_place looks places up: a Nominatim server (PLACE_SEARCH_URL; default the public
	// OpenStreetMap one, see places.go). "off" leaves the tool out.
	PlaceSearchURL string
	// Where find_places_nearby gets places of one kind around a spot: an Overpass API server
	// (OVERPASS_URL; default the public one, see placesnearby.go). "off" leaves the tool out.
	OverpassURL string
	// Which request header holds the caller's internet address, when a proxy is in front. Cloud
	// Run, Caddy, nginx: X-Forwarded-For (the last address in it is the one the proxy saw). Empty
	// (the default): the address that connected. Never set it without a proxy: anyone can write
	// that header themselves and so dodge the per-minute limits.
	AddressHeader string
	// WEB_PLAYER: on (the default) serves the web player (/play) and the teacher pages (/teach ...)
	// and offers the game tools. off: only the MCP server and the web API, for a server that sits
	// behind another app which has its own player and pages.
	WebPlayer bool
	// PUBLIC_DEMO: on for a public try-out copy (off by default). Adds "Try it now, no sign-up"
	// (a guest account, see tryIt), and links to Kiko Learning's classroom apps.
	PublicDemo bool
	// The lowest level of log line written (LOG_LEVEL: debug, info, warn or error; info by default).
	// Debug adds the database's own words when it refuses something, which can include what was sent.
	LogLevel slog.Level
	Port     string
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
		LangfusePublicKey:      strings.TrimSpace(os.Getenv("LANGFUSE_PUBLIC_KEY")),
		LangfuseSecretKey:      strings.TrimSpace(os.Getenv("LANGFUSE_SECRET_KEY")),
		AnthropicAPIKey:        strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")), // a stray line break from a secret store must not break every AI call
		AnthropicBaseURL:       trimSlash(env("ANTHROPIC_BASE_URL", "https://api.anthropic.com")),
		MarkingGuideFile:       env("MARKING_GUIDE_FILE", ""),
		MarkerRulesFile:        env("MARKER_RULES_FILE", ""),
		PlaceSearchURL:         trimSlash(env("PLACE_SEARCH_URL", DEFAULT_PLACE_SEARCH_URL)),
		OverpassURL:            trimSlash(env("OVERPASS_URL", DEFAULT_OVERPASS_URL)),
		AddressHeader:          addressHeader(),
		Port:                   port,
	}
	switch strings.ToLower(strings.TrimSpace(env("WEB_PLAYER", "on"))) {
	case "on", "true", "1", "yes":
		cfg.WebPlayer = true
	case "off", "false", "0", "no":
		cfg.WebPlayer = false
	default:
		return cfg, fmt.Errorf("WEB_PLAYER must be on or off")
	}
	switch strings.ToLower(strings.TrimSpace(env("PUBLIC_DEMO", "off"))) {
	case "on", "true", "1", "yes":
		cfg.PublicDemo = true
	case "off", "false", "0", "no":
	default:
		return cfg, fmt.Errorf("PUBLIC_DEMO must be on or off")
	}
	total, err := strconv.ParseFloat(env("AI_SPEND_USD_PER_DAY_TOTAL", fmt.Sprint(DEFAULT_AI_SPEND_USD_PER_DAY_TOTAL)), 64)
	if err != nil || total < 0 || math.IsNaN(total) || math.IsInf(total, 0) {
		return cfg, fmt.Errorf("AI_SPEND_USD_PER_DAY_TOTAL must be a number of US dollars, e.g. 10 (0 switches the AI marker off)")
	}
	cfg.AISpendUSDPerDayTotal = total
	if cfg.LogLevel, err = parseLogLevel(os.Getenv("LOG_LEVEL")); err != nil {
		return cfg, err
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

// ToolOn: false for the game tools when the web player is off (WEB_PLAYER=off), and for
// find_place when PLACE_SEARCH_URL is off, and for find_places_nearby when OVERPASS_URL is off.
func (c Config) ToolOn(name string) bool {
	if name == "find_places_nearby" {
		return c.OverpassURL != "" && !strings.EqualFold(c.OverpassURL, "off")
	}
	if name == "find_place" {
		return c.PlaceSearchURL != "" && !strings.EqualFold(c.PlaceSearchURL, "off")
	}
	return c.WebPlayer || !slices.Contains(GAME_TOOLS, name)
}

// addressHeader: ADDRESS_HEADER, where empty, unset or "none" all mean "no proxy: use the address
// that connected". (env() can't be used: it treats empty as "not set".)
func addressHeader() string {
	v := strings.TrimSpace(os.Getenv("ADDRESS_HEADER"))
	if strings.EqualFold(v, "none") {
		return ""
	}
	return v
}

func env(name, fallback string) string {
	// Trimmed: a secret pasted into a terminal often ends with a newline.
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func trimSlash(s string) string { return strings.TrimRight(s, "/") }
