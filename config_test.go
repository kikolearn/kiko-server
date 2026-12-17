package main

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// An empty ADDRESS_HEADER must mean "no proxy", never a header anyone can write themselves.
func TestAddressHeaderSetting(t *testing.T) {
	t.Setenv("SUPABASE_URL", "http://db.example")
	t.Setenv("SUPABASE_PUBLISHABLE_KEY", "key")
	for _, c := range []struct{ value, want string }{
		{"", ""}, {"  ", ""}, {"none", ""}, {"NONE", ""},
		{"X-Forwarded-For", "X-Forwarded-For"}, {" CF-Connecting-IP ", "CF-Connecting-IP"},
	} {
		t.Setenv("ADDRESS_HEADER", c.value)
		cfg, err := loadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.AddressHeader != c.want {
			t.Errorf("ADDRESS_HEADER=%q: got %q, want %q", c.value, cfg.AddressHeader, c.want)
		}
	}
}

// WEB_PLAYER=off: no player or teacher pages, no game tools or routes, nothing about games in
// what assistants are told; the other tools stay.
func TestWebPlayerOff(t *testing.T) {
	t.Setenv("SUPABASE_URL", "http://db.example")
	t.Setenv("SUPABASE_PUBLISHABLE_KEY", "key")
	t.Setenv("WEB_PLAYER", "maybe")
	if _, err := loadConfig(); err == nil {
		t.Error("WEB_PLAYER=maybe should refuse to start")
	}
	t.Setenv("WEB_PLAYER", "off")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WebPlayer || cfg.ToolOn("start_game") || cfg.ToolOn("get_game_results") || !cfg.ToolOn("create_quiz_set") {
		t.Errorf("game tools should be off and the rest on: %+v", cfg.WebPlayer)
	}
	for _, route := range newAPI(cfg).routes {
		if route.Name == "start_game" || route.Name == "get_game_results" {
			t.Errorf("route %s should be left out", route.Path)
		}
	}
	paths, _ := openAPISpec(cfg)["paths"].(map[string]any)
	if _, ok := paths[API_PREFIX+"/games"]; ok || len(paths) == 0 {
		t.Errorf("the API docs should list every route but the game ones: %d paths", len(paths))
	}
	if strings.Contains(mcpInstructions(cfg), "start_game") || !strings.Contains(mcpInstructions(cfg), "Links:") {
		t.Error("the instructions should drop only the part about games")
	}
	router := newRouter(cfg)
	for _, path := range []string{"/play", "/teach"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 {
			t.Errorf("GET %s: got %d, want 404", path, w.Code)
		}
	}
}

// The two Supabase settings are required: empty is the same as missing, and the message names
// whatever is missing.
func TestSupabaseSettingsAreRequired(t *testing.T) {
	for _, c := range []struct{ url, key, want string }{
		{"", "", "SUPABASE_URL and SUPABASE_PUBLISHABLE_KEY"},
		{"   ", "key", "SUPABASE_URL"},
		{"http://db.example", "", "SUPABASE_PUBLISHABLE_KEY"},
	} {
		t.Setenv("SUPABASE_URL", c.url)
		t.Setenv("SUPABASE_PUBLISHABLE_KEY", c.key)
		_, err := loadConfig()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("url %q key %q: got %v, want it to name %s", c.url, c.key, err, c.want)
		}
	}
	t.Setenv("SUPABASE_URL", "http://db.example/")
	t.Setenv("SUPABASE_PUBLISHABLE_KEY", "key")
	t.Setenv("SUPABASE_PUBLIC_URL", "")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SupabaseURL != "http://db.example" || cfg.SupabasePublicURL != "http://db.example" {
		t.Errorf("trailing / dropped and the public address defaults to SUPABASE_URL: %q %q", cfg.SupabaseURL, cfg.SupabasePublicURL)
	}
}

func TestNumberAndLevelSettings(t *testing.T) {
	t.Setenv("SUPABASE_URL", "http://db.example")
	t.Setenv("SUPABASE_PUBLISHABLE_KEY", "key")
	for _, bad := range []string{"ten", "-1", "NaN", "Inf"} {
		t.Setenv("AI_SPEND_USD_PER_DAY_TOTAL", bad)
		if _, err := loadConfig(); err == nil {
			t.Errorf("AI_SPEND_USD_PER_DAY_TOTAL=%s should refuse to start", bad)
		}
	}
	t.Setenv("AI_SPEND_USD_PER_DAY_TOTAL", "0")
	if cfg, err := loadConfig(); err != nil || cfg.AISpendUSDPerDayTotal != 0 {
		t.Errorf("0 switches the AI marker off: %v %v", cfg.AISpendUSDPerDayTotal, err)
	}
	t.Setenv("AI_SPEND_USD_PER_DAY_TOTAL", "")
	if cfg, _ := loadConfig(); cfg.AISpendUSDPerDayTotal != DEFAULT_AI_SPEND_USD_PER_DAY_TOTAL {
		t.Errorf("empty = the default, got %v", cfg.AISpendUSDPerDayTotal)
	}
	t.Setenv("LOG_LEVEL", "shout")
	if _, err := loadConfig(); err == nil {
		t.Error("LOG_LEVEL=shout should refuse to start")
	}
}

// Your own marking rules: read from the files; a missing or empty file stops the server (better
// than marking with the wrong rules).
func TestOwnMarkingRuleFiles(t *testing.T) {
	t.Setenv("SUPABASE_URL", "http://db.example")
	t.Setenv("SUPABASE_PUBLISHABLE_KEY", "key")
	guide, rules := MARKING_GUIDE, MARKER_INSTRUCTIONS
	t.Cleanup(func() { MARKING_GUIDE, MARKER_INSTRUCTIONS = guide, rules })

	dir := t.TempDir()
	t.Setenv("MARKING_GUIDE_FILE", dir+"/missing.md")
	if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), "MARKING_GUIDE_FILE") {
		t.Errorf("a missing file should stop the server, got %v", err)
	}
	empty := dir + "/empty.md"
	_ = os.WriteFile(empty, []byte(" \n"), 0o600)
	t.Setenv("MARKING_GUIDE_FILE", empty)
	if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("an empty file should stop the server, got %v", err)
	}
	own := dir + "/guide.md"
	_ = os.WriteFile(own, []byte("# Our school's guide\n\n"), 0o600)
	t.Setenv("MARKING_GUIDE_FILE", own)
	ownRules := dir + "/rules.md"
	_ = os.WriteFile(ownRules, []byte("Mark kindly."), 0o600)
	t.Setenv("MARKER_RULES_FILE", ownRules)
	if _, err := loadConfig(); err != nil {
		t.Fatal(err)
	}
	if MARKING_GUIDE != "# Our school's guide" || MARKER_INSTRUCTIONS != "Mark kindly." {
		t.Errorf("own rules not used: %q / %q", MARKING_GUIDE, MARKER_INSTRUCTIONS)
	}
}

// Secret stores often add a line break to a pasted key; it must not break every AI call
// (found in the 15 Dec penetration test run: a leading carriage return in the stored key).
func TestKeysAreTrimmed(t *testing.T) {
	t.Setenv("SUPABASE_URL", "http://db.example")
	t.Setenv("SUPABASE_PUBLISHABLE_KEY", "key")
	t.Setenv("ANTHROPIC_API_KEY", "\rsk-ant-x\n")
	t.Setenv("LANGFUSE_PUBLIC_KEY", " pk \r\n")
	t.Setenv("LANGFUSE_SECRET_KEY", "\tsk\n")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AnthropicAPIKey != "sk-ant-x" || cfg.LangfusePublicKey != "pk" || cfg.LangfuseSecretKey != "sk" {
		t.Errorf("keys not trimmed: %q %q %q", cfg.AnthropicAPIKey, cfg.LangfusePublicKey, cfg.LangfuseSecretKey)
	}
}
