package main

// The MCP server: the tools an AI assistant can use, built with the official Go MCP SDK
// (github.com/modelcontextprotocol/go-sdk).
//
// Transport: "streamable HTTP", stateless, with plain JSON answers: every POST to /mcp is one
// JSON-RPC message and gets one JSON answer; nothing is remembered between requests. A new
// mcp.Server is made for every request, with the caller already known (cheap: it is a few maps).
//
// What each tool IS (name, description, input schema, annotations, card) comes from
// shared/tools.json. This file only says what each tool DOES: the handlers table below. Every
// handler goes through runCall (calls.go): the same teacher check, limits, usage row and logs as
// the web API.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ===========================================================================
// Settings
// ===========================================================================

// TOOLS_VERSION: add 1 whenever a tool is added, renamed or gets new inputs (and remake
// shared/tools.json). ChatGPT keeps its own copy of the tool list until "Refresh tools".
const TOOLS_VERSION = "14"

const METADATA_PATH = "/.well-known/oauth-protected-resource/mcp"

// ===========================================================================

// toolHandler does one tool's job with its (already checked) arguments.
type toolHandler struct {
	kind Kind
	run  func(args map[string]any, call *Call) (any, error)
	// card, if set, builds the result card (it runs inside the call, so it may read more).
	card func(result any, call *Call) (Card, error)
}

// arg reads one argument as a struct, after the schema check. Java: objectMapper.convertValue.
func arg[T any](args map[string]any, name string) (T, error) {
	var out T
	if err := decode(args[name], &out); err != nil {
		return out, badRequestBody(name + ": " + err.Error())
	}
	return out, nil
}

func checked(problems []string) error {
	if len(problems) > 0 {
		return badRequestBody(problems...)
	}
	return nil
}

func rowCard(build func(Row) Card) func(any, *Call) (Card, error) {
	return func(result any, _ *Call) (Card, error) { return build(result.(Row)), nil }
}

// toolHandlers: what each tool in tools.json does. A test checks the two lists match.
func toolHandlers(app string) map[string]toolHandler {
	quizCard := rowCard(func(r Row) Card { return quizSetCard(r, nil) })
	tour := rowCard(tourCard)
	classSet := rowCard(classSetCard)
	questionSet := rowCard(questionSetCard)
	id := func(args map[string]any, name string) string { return str(args[name]) }

	return map[string]toolHandler{
		// ---- You and your classes ----
		"who_am_i": {kind: READ, run: func(_ map[string]any, c *Call) (any, error) { return aboutMe(c.Teacher), nil }},
		"list_classes": {kind: READ, run: func(_ map[string]any, c *Call) (any, error) {
			classes, err := listClasses(c.DB)
			return Row{"classes": classes}, err
		}},

		// ---- Grammar quizzes ----
		"list_quiz_sets": {kind: READ, run: func(a map[string]any, c *Call) (any, error) {
			sets, err := listQuizSets(c.DB, app, id(a, "class_id"))
			return Row{"quiz_sets": sets}, err
		}},
		"get_quiz_set": {kind: READ, card: quizCard, run: func(a map[string]any, c *Call) (any, error) {
			return getQuizSet(c.DB, app, id(a, "set_id"))
		}},
		"create_quiz_set": {kind: CHANGE, card: quizCard, run: func(a map[string]any, c *Call) (any, error) {
			set, err := arg[NewQuizSet](a, "quiz_set")
			if err == nil {
				err = checked(set.check())
			}
			if err != nil {
				return nil, err
			}
			return createQuizSet(c.DB, app, set, c.Change)
		}},
		"add_quiz_questions": {kind: CHANGE, card: quizCard, run: func(a map[string]any, c *Call) (any, error) {
			questions, err := arg[[]QuestionIn](a, "questions")
			if err == nil {
				err = checked(checkQuestions(questions))
			}
			if err != nil {
				return nil, err
			}
			return addQuestions(c.DB, app, id(a, "set_id"), toInt(a["quiz"]), questions, c.Change)
		}},
		"change_quiz_question": {kind: CHANGE,
			card: func(result any, c *Call) (Card, error) {
				changed := result.(Row)
				set, err := getQuizSet(c.DB, app, str(changed["set_id"]))
				if err != nil {
					return Card{}, err
				}
				return quizSetCard(set, changed), nil
			},
			run: func(a map[string]any, c *Call) (any, error) {
				change, err := arg[QuestionChange](a, "change")
				if err != nil {
					return nil, err
				}
				return changeQuestion(c.DB, app, id(a, "question_id"), change)
			}},
		"update_quiz_set": {kind: CHANGE, card: quizCard, run: func(a map[string]any, c *Call) (any, error) {
			change, err := arg[QuizSetChange](a, "change")
			if err != nil {
				return nil, err
			}
			if err := checked(change.check()); err != nil {
				return nil, err
			}
			return updateQuizSet(c.DB, app, id(a, "set_id"), change)
		}},
		"remove_quiz_question": {kind: CHANGE, card: quizCard, run: func(a map[string]any, c *Call) (any, error) {
			return removeQuestion(c.DB, app, id(a, "question_id"))
		}},
		"delete_quiz_set": {kind: CHANGE, run: func(a map[string]any, c *Call) (any, error) {
			return "Deleted.", deleteQuizSet(c.DB, id(a, "set_id"))
		}},

		// ---- GPS tours ----
		"find_place": {kind: READ, run: func(a map[string]any, c *Call) (any, error) {
			return findPlace(c.Ctx, c.Cfg.PlaceSearchURL, findPlaceInput{Query: str(a["query"]), Near: str(a["near"]), Limit: int(num(a["limit"]))})
		}},
		"find_places_nearby": {kind: READ, run: func(a map[string]any, c *Call) (any, error) {
			return findPlacesNearby(c.Ctx, c.Cfg.PlaceSearchURL, c.Cfg.OverpassURL, findNearbyInput{
				Kind: str(a["kind"]), Near: str(a["near"]), Lat: num(a["lat"]), Lng: num(a["lng"]),
				RadiusM: int(num(a["radius_m"])), Limit: int(num(a["limit"]))})
		}},
		"list_tours": {kind: READ, run: func(a map[string]any, c *Call) (any, error) {
			tours, err := listTours(c.DB, app, str(a["class_id"]))
			return Row{"tours": tours}, err
		}},
		"get_tour": {kind: READ, card: tour, run: func(a map[string]any, c *Call) (any, error) {
			return getTour(c.DB, app, id(a, "tour_id"))
		}},
		"create_tour": {kind: CHANGE, card: tour, run: func(a map[string]any, c *Call) (any, error) {
			t, err := arg[NewTour](a, "tour")
			if err != nil {
				return nil, err
			}
			return createTour(c.DB, app, t)
		}},
		"change_tour": {kind: CHANGE, card: tour, run: func(a map[string]any, c *Call) (any, error) {
			change, err := arg[TourChange](a, "change")
			if err != nil {
				return nil, err
			}
			return changeTour(c.DB, app, id(a, "tour_id"), change)
		}},
		"add_tour_stop": {kind: CHANGE, card: tour, run: func(a map[string]any, c *Call) (any, error) {
			stop, err := arg[StopIn](a, "stop")
			if err != nil {
				return nil, err
			}
			return addStop(c.DB, app, id(a, "tour_id"), stop)
		}},
		"change_tour_stop": {kind: CHANGE, card: tour, run: func(a map[string]any, c *Call) (any, error) {
			change, _ := a["change"].(map[string]any)
			return changeStop(c.DB, app, id(a, "tour_id"), str(a["stop_id"]), change)
		}},
		"reorder_tour_stops": {kind: CHANGE, card: tour, run: func(a map[string]any, c *Call) (any, error) {
			return reorderStops(c.DB, app, id(a, "tour_id"), strings_(a["stop_ids"]))
		}},
		"remove_tour_stop": {kind: CHANGE, card: tour, run: func(a map[string]any, c *Call) (any, error) {
			return removeStop(c.DB, app, id(a, "tour_id"), id(a, "stop_id"))
		}},
		"delete_tour": {kind: CHANGE, run: func(a map[string]any, c *Call) (any, error) {
			return "Deleted.", deleteTour(c.DB, id(a, "tour_id"))
		}},

		// ---- Reading texts ----
		"list_reading_texts": {kind: READ, run: func(_ map[string]any, c *Call) (any, error) {
			texts, err := listReadingTexts(c.DB, app, c.Teacher.UserID)
			return Row{"reading_texts": texts}, err
		}},
		"create_reading_text": {kind: CHANGE, run: func(a map[string]any, c *Call) (any, error) {
			text, err := arg[NewReadingText](a, "reading_text")
			if err != nil {
				return nil, err
			}
			return createReadingText(c.DB, app, c.Teacher.UserID, text)
		}},

		// ---- Question sets ----
		"list_question_sets": {kind: READ, run: func(a map[string]any, c *Call) (any, error) {
			sets, err := listQuestionSets(c.DB, app, c.Teacher.UserID, str(a["kind"]))
			return Row{"question_sets": sets}, err
		}},
		"get_question_set": {kind: READ, card: questionSet, run: func(a map[string]any, c *Call) (any, error) {
			return getQuestionSet(c.DB, app, c.Teacher.UserID, id(a, "set_id"))
		}},
		"create_question_set": {kind: CHANGE, card: questionSet, run: func(a map[string]any, c *Call) (any, error) {
			set, err := arg[NewQuestionSet](a, "question_set")
			if err != nil {
				return nil, err
			}
			return createQuestionSet(c.DB, app, c.Teacher.UserID, set, c.Change)
		}},
		"add_questions": {kind: CHANGE, card: questionSet, run: func(a map[string]any, c *Call) (any, error) {
			questions, err := arg[[]SetQuestionIn](a, "questions")
			if err != nil {
				return nil, err
			}
			return addSetQuestions(c.DB, app, c.Teacher.UserID, id(a, "set_id"), questions, str(a["csv"]), c.Change)
		}},
		"update_question_set": {kind: CHANGE, card: questionSet, run: func(a map[string]any, c *Call) (any, error) {
			change, err := arg[QuestionSetChange](a, "changes")
			if err != nil {
				return nil, err
			}
			return updateQuestionSet(c.DB, app, c.Teacher.UserID, id(a, "set_id"), change)
		}},
		"change_question": {kind: CHANGE, card: questionSet, run: func(a map[string]any, c *Call) (any, error) {
			change, err := arg[SetQuestionChange](a, "changes")
			if err != nil {
				return nil, err
			}
			return changeSetQuestion(c.DB, app, c.Teacher.UserID, id(a, "question_id"), change)
		}},
		"remove_question": {kind: CHANGE, card: questionSet, run: func(a map[string]any, c *Call) (any, error) {
			return removeSetQuestion(c.DB, app, c.Teacher.UserID, id(a, "question_id"))
		}},
		"share_question_set": {kind: CHANGE, card: questionSet, run: func(a map[string]any, c *Call) (any, error) {
			return shareQuestionSet(c.DB, app, c.Teacher.UserID, id(a, "set_id"), str(a["sharing"]))
		}},
		"copy_question_set": {kind: CHANGE, card: questionSet, run: func(a map[string]any, c *Call) (any, error) {
			return copyQuestionSet(c.DB, app, c.Teacher.UserID, str(a["share_code"]))
		}},
		"delete_question_set": {kind: CHANGE, run: func(a map[string]any, c *Call) (any, error) {
			return deleteQuestionSet(c.DB, c.Teacher.UserID, id(a, "set_id"))
		}},

		// ---- Games: playing quizzes and tours on phones ----
		"start_game": {kind: CHANGE, run: func(a map[string]any, c *Call) (any, error) {
			return startGameArgs(c, a)
		}},
		"get_game_results": {kind: READ, run: func(a map[string]any, c *Call) (any, error) {
			return gameResultsAnswer(c.DB, c.Cfg, str(a["code"]))
		}},

		// ---- Marking writing ----
		"get_marking_guide": {kind: READ, run: func(_ map[string]any, _ *Call) (any, error) { return Row{"guide": MARKING_GUIDE}, nil }},
		"mark_essay": {kind: AI, run: func(a map[string]any, c *Call) (any, error) {
			var args MarkEssayArgs
			if err := decode(a, &args); err != nil {
				return nil, badRequestBody(err.Error())
			}
			return markEssayFor(c, args)
		}},
		"list_class_sets": {kind: READ, run: func(a map[string]any, c *Call) (any, error) {
			sets, err := listClassSets(c.DB, app, id(a, "class_id"))
			return Row{"class_sets": sets}, err
		}},
		"get_class_set": {kind: READ, card: classSet, run: func(a map[string]any, c *Call) (any, error) {
			return getClassSet(c.DB, app, id(a, "set_id"))
		}},
		"save_marked_essays": {kind: CHANGE, card: classSet, run: func(a map[string]any, c *Call) (any, error) {
			set, err := arg[NewMarkedSet](a, "marked_set")
			if err == nil {
				err = checked(set.check())
			}
			if err != nil {
				return nil, err
			}
			return createMarkedSet(c.DB, app, set, c.Change)
		}},
		"add_marked_essays": {kind: CHANGE, card: classSet, run: func(a map[string]any, c *Call) (any, error) {
			essays, err := arg[[]MarkedEssay](a, "essays")
			if err == nil {
				err = checked(checkEssays(essays, "essays."))
			}
			if err != nil {
				return nil, err
			}
			return addMarkedEssays(c.DB, app, id(a, "set_id"), essays, c.Change)
		}},
	}
}

// parsedTools: tools.json read into the SDK's mcp.Tool (name, schema, _meta ...), once.
var parsedTools = sync.OnceValue(func() []mcp.Tool {
	tools := make([]mcp.Tool, 0, len(TOOL_DEFINITIONS))
	for _, raw := range TOOL_DEFINITIONS {
		var tool mcp.Tool
		if err := json.Unmarshal(raw, &tool); err != nil {
			panic(fmt.Errorf("tools.json: %w", err))
		}
		tools = append(tools, tool)
	}
	return tools
})

// toolSchemas: each tool's input schema as plain JSON values, by name, made once.
var toolSchemas = sync.OnceValue(func() map[string]map[string]any {
	schemas := map[string]map[string]any{}
	for _, tool := range parsedTools() {
		var schema map[string]any
		_ = decode(tool.InputSchema, &schema)
		schemas[tool.Name] = schema
	}
	return schemas
})

// toolDefinitions: the tools for one MCP server, each its own copy (the SDK keeps a pointer).
func toolDefinitions() []*mcp.Tool {
	parsed := parsedTools()
	tools := make([]*mcp.Tool, len(parsed))
	for i := range parsed {
		tool := parsed[i]
		tools[i] = &tool
	}
	return tools
}

// toolInputSchema: one tool's input schema from tools.json, as plain JSON values. Callers only
// read it.
func toolInputSchema(name string) map[string]any {
	if schema, ok := toolSchemas()[name]; ok {
		return schema
	}
	panic("no tool " + name + " in tools.json")
}

// buildMCPServer makes the server for one request, for one caller.
func buildMCPServer(ctx context.Context, cfg Config, caller *Caller, telemetry *Telemetry) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: MCP_SERVER_NAME, Version: TOOLS_VERSION}, &mcp.ServerOptions{Instructions: mcpInstructions(cfg)})
	addCardPage(server)
	handlers := toolHandlers(cfg.AppURL)
	for _, tool := range toolDefinitions() {
		if !cfg.ToolOn(tool.Name) {
			continue
		}
		handler, ok := handlers[tool.Name]
		if !ok {
			panic("tools.json has " + tool.Name + " but mcp.go has no handler for it")
		}
		server.AddTool(tool, toolFunc(ctx, cfg, caller, telemetry, tool, handler))
	}
	return server
}

// MCP_SERVER_NAME: the name assistants show for this server (Gemini lists it as is). Teachers
// start a request with "Use Kiko to ..." so the assistant doesn't search the web or use a maps
// tool instead, so the setup steps name the connector Kiko too.
const MCP_SERVER_NAME = "Kiko"

// mcpInstructions: what assistants are told; without the web player, not the part about games.
func mcpInstructions(cfg Config) string {
	if cfg.WebPlayer {
		return MCP_INSTRUCTIONS
	}
	var kept []string
	for _, part := range strings.Split(MCP_INSTRUCTIONS, "\n\n") {
		if !strings.HasPrefix(part, "Playing with a class") {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "\n\n")
}

// toolFunc wraps a handler: check the arguments, run it through runCall, build the answer.
func toolFunc(ctx context.Context, cfg Config, caller *Caller, telemetry *Telemetry, tool *mcp.Tool, h toolHandler) mcp.ToolHandler {
	return func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := map[string]any{}
		if len(req.Params.Arguments) > 0 {
			if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
				return toolError("The arguments must be a JSON object."), nil
			}
		}
		if problems := checkSchema("tool "+tool.Name, tool.InputSchema, args); len(problems) > 0 {
			return toolError("Some of what you sent isn't right: " + strings.Join(problems, "; ")), nil
		}
		who := caller
		if who == nil { // stdio mode (stdio.go): the caller comes from KIKO_ACCESS_TOKEN, checked each call
			found, err := stdioCaller(ctx, cfg)
			if err != nil {
				if se, ok := asServiceError(err); ok {
					return toolError(se.Message), nil
				}
				return toolError(STDIO_NOT_SIGNED_IN), nil
			}
			who = found
		}
		var card *Card
		result, err := runCall(ctx, cfg, who, telemetry, tool.Name, h.kind, []string{"mcp"}, func(c *Call) (any, error) {
			result, err := h.run(args, c)
			if err != nil || h.card == nil {
				return result, err
			}
			built, err := h.card(result, c)
			card = &built
			return result, err
		})
		if err != nil {
			// An expected problem (not signed in, not found, limit reached ...): tell the assistant.
			if se, ok := asServiceError(err); ok {
				message := se.Message
				if len(se.Problems) > 0 {
					message += " " + strings.Join(se.Problems, "; ")
				}
				return toolError(message), nil
			}
			return toolError("Something went wrong on our side. Please try again."), nil
		}
		text, ok := result.(string)
		if !ok {
			raw, _ := json.Marshal(result)
			text = string(raw)
		}
		answer := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
		if card != nil {
			// The assistant reads `content`; its app draws `structuredContent.card` with the card page.
			structured := Row{}
			_ = decode(result, &structured)
			structured["card"] = card
			answer.StructuredContent = structured
		}
		return answer, nil
	}
}

func toolError(message string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: message}}}
}

// addCardPage registers the card page (once per server). The tools' version is baked in.
func addCardPage(server *mcp.Server) {
	html := strings.ReplaceAll(RESULT_CARD_PAGE, "__TOOLS_VERSION__", TOOLS_VERSION)
	meta := mcp.Meta{"ui": Row{"prefersBorder": true}}
	server.AddResource(&mcp.Resource{
		Name: "result-card", Title: "Result card", URI: CARD_URI, MIMEType: APP_MIME_TYPE, Meta: meta,
		Description: "A preview of what was just made, with a button to open it.",
	}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: CARD_URI, MIMEType: APP_MIME_TYPE, Text: html, Meta: meta}}}, nil
	})
}

// ---- The /mcp endpoint -------------------------------------------------------------------

type callerKey struct{}

// MCPEndpoint: per-address limit, sign-in, then the SDK's streamable HTTP handler.
type MCPEndpoint struct {
	cfg     Config
	handler *mcp.StreamableHTTPHandler
}

func newMCPEndpoint(cfg Config) *MCPEndpoint {
	e := &MCPEndpoint{cfg: cfg}
	e.handler = mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		caller := r.Context().Value(callerKey{}).(*Caller)
		telemetry := r.Context().Value(telemetryKey{}).(*Telemetry)
		return buildMCPServer(r.Context(), cfg, caller, telemetry)
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return e
}

type telemetryKey struct{}

func (e *MCPEndpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := checkAddress(callerAddress(e.cfg, r)); err != nil {
		writeError(w, r, err)
		return
	}
	caller, err := callerForToken(r.Context(), e.cfg, bearerToken(r))
	if err != nil {
		if se, ok := asServiceError(err); ok && se.Status == 401 {
			// Tells an MCP client where to start signing in.
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s%s"`, e.cfg.PublicURL, METADATA_PATH))
		}
		writeError(w, r, err)
		return
	}
	telemetry := newTelemetry(e.cfg)
	defer telemetry.Flush() // sends to Langfuse in the background
	ctx := context.WithValue(context.WithValue(r.Context(), callerKey{}, caller), telemetryKey{}, telemetry)
	e.handler.ServeHTTP(w, r.WithContext(ctx))
}
