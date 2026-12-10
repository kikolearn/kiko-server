package main

// Quick checks of this server's own parts. The full behaviour is checked over HTTP by
// contract-tests/ (KIKO_SERVER=go go test ./... there).

import (
	"slices"
	"sort"
	"strings"
	"testing"
)

// Every tool in tools.json has a handler, and every handler a tool.
func TestEveryToolHasAHandler(t *testing.T) {
	var inFile, handled []string
	for _, tool := range toolDefinitions() {
		inFile = append(inFile, tool.Name)
	}
	for name := range toolHandlers("https://app.test") {
		handled = append(handled, name)
	}
	sort.Strings(inFile)
	sort.Strings(handled)
	if !slices.Equal(inFile, handled) {
		t.Errorf("tools.json: %v\nhandlers:   %v", inFile, handled)
	}
}

// The message next to the essay is exactly what the marker's examples say (shared/marker.json).
func TestUserMessageMatchesTheMarkerExamples(t *testing.T) {
	if len(MARKER.Examples) == 0 {
		t.Fatal("marker.json has no examples")
	}
	for i, example := range MARKER.Examples {
		if got := userMessage(example.Input); got != example.Message {
			t.Errorf("example %d:\ngot:\n%s\nwant:\n%s", i, got, example.Message)
		}
	}
}

// Every web API route has its operation in openapi.json, and the other way round.
func TestEveryRouteIsInTheDocs(t *testing.T) {
	paths := OPENAPI["paths"].(map[string]any)
	count := 0
	for _, methods := range paths {
		count += len(methods.(map[string]any))
	}
	list := routes("https://app.test")
	for _, r := range list {
		if op, ok := paths[API_PREFIX+r.Path].(map[string]any); !ok || op[strings.ToLower(r.Method)] == nil {
			t.Errorf("%s %s is not in openapi.json", r.Method, r.Path)
		}
	}
	if count != len(list) {
		t.Errorf("openapi.json has %d operations, the server %d routes", count, len(list))
	}
}

func TestCost(t *testing.T) {
	if got := costOf("claude-haiku-5-5", 2000, 1500).Total; got < 0.00094999 || got > 0.00095001 {
		t.Errorf("cost %v, want 0.00095", got)
	}
}
