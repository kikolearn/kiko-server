package main

import (
	"net/http/httptest"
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
