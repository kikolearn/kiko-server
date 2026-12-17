package main

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// In stdio mode (no caller), anyone may list the tools, but every tool asks for a sign-in token.
func TestStdioListsToolsButAsksToSignIn(t *testing.T) {
	t.Setenv(STDIO_TOKEN_ENV, "")
	cfg := Config{AppURL: "https://app.example", WebPlayer: true, PlaceSearchURL: DEFAULT_PLACE_SEARCH_URL, OverpassURL: DEFAULT_OVERPASS_URL}
	ctx := context.Background()
	server := buildMCPServer(ctx, cfg, nil, newTelemetry(cfg))
	serverEnd, clientEnd := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, serverEnd, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientEnd, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()

	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := 0
	for _, tool := range toolDefinitions() {
		if cfg.ToolOn(tool.Name) { // some tools are off unless a setting turns them on
			want++
		}
	}
	if len(tools.Tools) != want {
		t.Fatalf("listed %d tools, want %d", len(tools.Tools), want)
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_quiz_sets", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	text := result.Content[0].(*mcp.TextContent).Text
	if !result.IsError || !strings.Contains(text, STDIO_TOKEN_ENV) {
		t.Fatalf("want a sign-in error naming %s, got %v %q", STDIO_TOKEN_ENV, result.IsError, text)
	}
}
