package main

// The files in shared/ say what the tools ARE: their names, descriptions and input schemas
// (tools.json), the web API's routes (openapi.json), what assistants are told (mcp-instructions.md),
// the AI marker's settings (marker.json) and the shared texts and card page.
//
// They are the originals: edit them here (and add 1 to TOOLS_VERSION in mcp.go when a tool changes).
// The contract tests check that the server serves exactly these files.
//
// `//go:embed` copies the files INTO the compiled program, so the server is one file with
// nothing to install next to it. Java comparison: like reading resources from the jar's classpath.

import (
	"embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
)

//go:embed shared/*
var sharedFiles embed.FS

func sharedText(name string) string {
	raw, err := sharedFiles.ReadFile("shared/" + name)
	if err != nil {
		panic(err) // a missing file is a build mistake, not something to handle at run time
	}
	return string(raw)
}

func sharedJSON(name string, out any) {
	if err := json.Unmarshal([]byte(sharedText(name)), out); err != nil {
		panic(fmt.Errorf("shared/%s: %w", name, err))
	}
}

// MarkerSettings: shared/marker.json.
type MarkerSettings struct {
	Model                 string                        `json:"model"`
	Effort                string                        `json:"effort"`
	MaxTokens             int                           `json:"max_tokens"`
	MaxTokensEveryMistake int                           `json:"max_tokens_every_mistake"`
	MinWords              int                           `json:"min_words"`
	MaxWords              int                           `json:"max_words"`
	StudentLevels         []string                      `json:"student_levels"`
	ReaderLevel           map[string]string             `json:"reader_level"`
	EveryMistakeNote      string                        `json:"every_mistake_note"`
	PricePerMillionTokens map[string]map[string]float64 `json:"price_per_million_tokens"`
	Examples              []struct {
		Input   MarkEssayArgs `json:"input"`
		Message string        `json:"message"`
	} `json:"examples"`
}

// Everything is read once, when the program starts (Java: static final fields).
var (
	MCP_INSTRUCTIONS    = sharedText("mcp-instructions.md")
	MARKING_GUIDE       = sharedText("marking-guide.md")
	MARKER_INSTRUCTIONS = strings.TrimRight(sharedText("marker-instructions.md"), " \t\r\n")
	RESULT_CARD_PAGE    = sharedText("result_card.html")
	FEEDBACK_SCHEMA     = json.RawMessage(sharedText("feedback.schema.json"))
	MARKER              MarkerSettings
	TOOL_DEFINITIONS    []json.RawMessage // each tool exactly as tools/list shows it
	OPENAPI             map[string]any
)

func init() { // runs once before main(), like a Java static { } block
	sharedJSON("marker.json", &MARKER)
	sharedJSON("tools.json", &TOOL_DEFINITIONS)
	sharedJSON("openapi.json", &OPENAPI)
}

// ---- Checking input against a JSON Schema -------------------------------------------------

var (
	schemaMu    sync.Mutex
	schemaCache = map[string]*jsonschema.Resolved{}
)

// checkSchema checks a decoded JSON value against a schema (as a JSON object). It returns the
// problems as plain lines, "where: what" (none = fine). `key` names the schema for the cache.
func checkSchema(key string, schema any, value any) []string {
	resolved, err := resolvedSchema(key, schema)
	if err != nil {
		return []string{fmt.Sprintf("(server): the schema %s can't be used: %v", key, err)}
	}
	if err := resolved.Validate(value); err != nil {
		return []string{problemText(err.Error())}
	}
	return nil
}

func resolvedSchema(key string, schema any) (*jsonschema.Resolved, error) {
	schemaMu.Lock()
	defer schemaMu.Unlock()
	if r, ok := schemaCache[key]; ok {
		return r, nil
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil, err
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	r, err := s.Resolve(nil)
	if err != nil {
		return nil, err
	}
	schemaCache[key] = r
	return r, nil
}

// problemText makes the validator's message shorter: "validating /properties/essays: minItems:
// array has 0 items, less than 1" → "essays: minItems: array has 0 items, less than 1".
func problemText(message string) string {
	parts := strings.Split(message, "validating ")
	last := strings.TrimSpace(parts[len(parts)-1])
	where, what, found := strings.Cut(last, ": ")
	if !found {
		return message
	}
	path := []string{}
	for _, p := range strings.Split(strings.Trim(where, "/"), "/") {
		if p != "" && p != "properties" && p != "items" && p != "root" {
			path = append(path, p)
		}
	}
	if len(path) == 0 {
		return "(body): " + what
	}
	return strings.Join(path, ".") + ": " + what
}

// decode turns checked JSON (maps and lists) into a Go struct. Java: Jackson's convertValue.
func decode(value any, out any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
