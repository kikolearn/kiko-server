package main

// The plain web API (REST) at /api/v1, plus /docs and /openapi.json. Every route calls the same
// functions as the MCP tools, through the same door (runCall in calls.go): same sign-in, limits,
// usage rows, logs and Langfuse traces.
//
// How it works (no web framework, so you can see every step):
//  1. routes() is a table: method, path, the matching MCP tool's name, and what to run.
//     Java comparison: like a list of Spring @RequestMapping methods, written as data.
//  2. handleAPI finds the route, checks the sign-in token and the body, and runs it.
//  3. What a body may contain is in shared/openapi.json (the same document /docs shows), so the
//     docs and the checking can never disagree.

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const API_PREFIX = "/api/v1"

// Swagger UI (the /docs page) from cdnjs, pinned.
const SWAGGER_UI_VERSION = "5.17.14"

// RouteInput is what a route's run function gets: the {names} in the path, the query string
// and the checked body.
type RouteInput struct {
	Params map[string]string
	Query  url.Values
	Body   any
}

type Route struct {
	Method string
	Path   string // e.g. "/quiz-sets/{set_id}"
	Name   string // the matching MCP tool: the name in logs, Langfuse and the usage table
	Kind   Kind
	Status int // 200 (default), 201 for "made", 204 for "deleted, nothing to send back"
	Run    func(in RouteInput, call *Call) (any, error)
	match  *regexp.Regexp
}

func routes(app string) []*Route {
	list := []*Route{
		// ---- You and your classes ----
		{Method: "GET", Path: "/me", Name: "who_am_i", Kind: READ, Run: func(_ RouteInput, c *Call) (any, error) { return aboutMe(c.Teacher), nil }},
		{Method: "GET", Path: "/classes", Name: "list_classes", Kind: READ, Run: func(_ RouteInput, c *Call) (any, error) { return listClasses(c.DB) }},

		// ---- Grammar quizzes ----
		{Method: "GET", Path: "/quiz-sets", Name: "list_quiz_sets", Kind: READ, Run: func(in RouteInput, c *Call) (any, error) {
			return listQuizSets(c.DB, app, in.Query.Get("class_id"))
		}},
		{Method: "GET", Path: "/quiz-sets/{set_id}", Name: "get_quiz_set", Kind: READ, Run: func(in RouteInput, c *Call) (any, error) {
			return getQuizSet(c.DB, app, in.Params["set_id"])
		}},
		{Method: "POST", Path: "/quiz-sets", Name: "create_quiz_set", Kind: CHANGE, Status: 201, Run: func(in RouteInput, c *Call) (any, error) {
			var set NewQuizSet
			if err := parse(in.Body, &set, set.check); err != nil {
				return nil, err
			}
			return createQuizSet(c.DB, app, set, c.Change)
		}},
		{Method: "POST", Path: "/quiz-sets/{set_id}/quizzes/{quiz}/questions", Name: "add_quiz_questions", Kind: CHANGE, Run: func(in RouteInput, c *Call) (any, error) {
			var questions []QuestionIn
			if err := parse(in.Body, &questions, func() []string { return checkQuestions(questions) }); err != nil {
				return nil, err
			}
			quiz, _ := strconv.Atoi(in.Params["quiz"])
			return addQuestions(c.DB, app, in.Params["set_id"], quiz, questions, c.Change)
		}},
		{Method: "PATCH", Path: "/questions/{question_id}", Name: "change_quiz_question", Kind: CHANGE, Run: func(in RouteInput, c *Call) (any, error) {
			var change QuestionChange
			if err := parse(in.Body, &change, nil); err != nil {
				return nil, err
			}
			return changeQuestion(c.DB, app, in.Params["question_id"], change)
		}},
		{Method: "PATCH", Path: "/quiz-sets/{set_id}", Name: "update_quiz_set", Kind: CHANGE, Run: func(in RouteInput, c *Call) (any, error) {
			var change QuizSetChange
			if err := parse(in.Body, &change, change.check); err != nil {
				return nil, err
			}
			return updateQuizSet(c.DB, app, in.Params["set_id"], change)
		}},
		{Method: "DELETE", Path: "/questions/{question_id}", Name: "remove_quiz_question", Kind: CHANGE, Run: func(in RouteInput, c *Call) (any, error) {
			return removeQuestion(c.DB, app, in.Params["question_id"])
		}},
		{Method: "DELETE", Path: "/quiz-sets/{set_id}", Name: "delete_quiz_set", Kind: CHANGE, Status: 204, Run: func(in RouteInput, c *Call) (any, error) {
			return nil, deleteQuizSet(c.DB, in.Params["set_id"])
		}},

		// ---- GPS tours ----
		{Method: "GET", Path: "/tours", Name: "list_tours", Kind: READ, Run: func(in RouteInput, c *Call) (any, error) {
			return listTours(c.DB, app, in.Query.Get("class_id"))
		}},
		{Method: "GET", Path: "/tours/{tour_id}", Name: "get_tour", Kind: READ, Run: func(in RouteInput, c *Call) (any, error) {
			return getTour(c.DB, app, in.Params["tour_id"])
		}},
		{Method: "POST", Path: "/tours", Name: "create_tour", Kind: CHANGE, Status: 201, Run: func(in RouteInput, c *Call) (any, error) {
			var tour NewTour
			if err := parse(in.Body, &tour, nil); err != nil {
				return nil, err
			}
			return createTour(c.DB, app, tour)
		}},
		{Method: "PATCH", Path: "/tours/{tour_id}", Name: "change_tour", Kind: CHANGE, Run: func(in RouteInput, c *Call) (any, error) {
			var change TourChange
			if err := parse(in.Body, &change, nil); err != nil {
				return nil, err
			}
			return changeTour(c.DB, app, in.Params["tour_id"], change)
		}},
		{Method: "POST", Path: "/tours/{tour_id}/stops", Name: "add_tour_stop", Kind: CHANGE, Run: func(in RouteInput, c *Call) (any, error) {
			var stop StopIn
			if err := parse(in.Body, &stop, nil); err != nil {
				return nil, err
			}
			return addStop(c.DB, app, in.Params["tour_id"], stop)
		}},
		{Method: "PATCH", Path: "/tours/{tour_id}/stops/{stop_id}", Name: "change_tour_stop", Kind: CHANGE, Run: func(in RouteInput, c *Call) (any, error) {
			var change map[string]any
			if err := parse(in.Body, &change, nil); err != nil {
				return nil, err
			}
			return changeStop(c.DB, app, in.Params["tour_id"], in.Params["stop_id"], change)
		}},
		{Method: "PUT", Path: "/tours/{tour_id}/stop-order", Name: "reorder_tour_stops", Kind: CHANGE, Run: func(in RouteInput, c *Call) (any, error) {
			var body struct {
				StopIDs []string `json:"stop_ids"`
			}
			if err := parse(in.Body, &body, nil); err != nil {
				return nil, err
			}
			return reorderStops(c.DB, app, in.Params["tour_id"], body.StopIDs)
		}},
		{Method: "DELETE", Path: "/tours/{tour_id}/stops/{stop_id}", Name: "remove_tour_stop", Kind: CHANGE, Run: func(in RouteInput, c *Call) (any, error) {
			return removeStop(c.DB, app, in.Params["tour_id"], in.Params["stop_id"])
		}},
		{Method: "DELETE", Path: "/tours/{tour_id}", Name: "delete_tour", Kind: CHANGE, Status: 204, Run: func(in RouteInput, c *Call) (any, error) {
			return nil, deleteTour(c.DB, in.Params["tour_id"])
		}},

		// ---- Reading texts ----
		{Method: "GET", Path: "/reading-texts", Name: "list_reading_texts", Kind: READ, Run: func(in RouteInput, c *Call) (any, error) {
			texts, err := listReadingTexts(c.DB, app, c.Teacher.UserID)
			return Row{"reading_texts": texts}, err
		}},
		{Method: "POST", Path: "/reading-texts", Name: "create_reading_text", Kind: CHANGE, Status: 201, Run: func(in RouteInput, c *Call) (any, error) {
			var text NewReadingText
			if err := parse(in.Body, &text, nil); err != nil {
				return nil, err
			}
			return createReadingText(c.DB, app, c.Teacher.UserID, text)
		}},

		// ---- Question sets ----
		{Method: "GET", Path: "/question-sets", Name: "list_question_sets", Kind: READ, Run: func(in RouteInput, c *Call) (any, error) {
			sets, err := listQuestionSets(c.DB, app, c.Teacher.UserID, in.Query.Get("kind"))
			return Row{"question_sets": sets}, err
		}},
		{Method: "POST", Path: "/question-sets", Name: "create_question_set", Kind: CHANGE, Status: 201, Run: func(in RouteInput, c *Call) (any, error) {
			var set NewQuestionSet
			if err := parse(in.Body, &set, nil); err != nil {
				return nil, err
			}
			return createQuestionSet(c.DB, app, c.Teacher.UserID, set, c.Change)
		}},
		{Method: "GET", Path: "/question-sets/{set_id}", Name: "get_question_set", Kind: READ, Run: func(in RouteInput, c *Call) (any, error) {
			return getQuestionSet(c.DB, app, c.Teacher.UserID, in.Params["set_id"])
		}},
		{Method: "GET", Path: "/question-sets/{set_id}/export", Name: "get_question_set", Kind: READ, Run: func(in RouteInput, c *Call) (any, error) {
			set, err := getQuestionSet(c.DB, app, c.Teacher.UserID, in.Params["set_id"])
			if err != nil {
				return nil, err
			}
			return questionSetCSV(set)
		}},
		{Method: "PATCH", Path: "/question-sets/{set_id}", Name: "update_question_set", Kind: CHANGE, Run: func(in RouteInput, c *Call) (any, error) {
			var change QuestionSetChange
			if err := parse(in.Body, &change, nil); err != nil {
				return nil, err
			}
			return updateQuestionSet(c.DB, app, c.Teacher.UserID, in.Params["set_id"], change)
		}},
		{Method: "DELETE", Path: "/question-sets/{set_id}", Name: "delete_question_set", Kind: CHANGE, Status: 204, Run: func(in RouteInput, c *Call) (any, error) {
			return deleteQuestionSet(c.DB, c.Teacher.UserID, in.Params["set_id"])
		}},
		{Method: "POST", Path: "/question-sets/{set_id}/questions", Name: "add_questions", Kind: CHANGE, Run: func(in RouteInput, c *Call) (any, error) {
			var body struct {
				Questions []SetQuestionIn `json:"questions"`
				CSV       string          `json:"csv"`
			}
			if err := parse(in.Body, &body, nil); err != nil {
				return nil, err
			}
			return addSetQuestions(c.DB, app, c.Teacher.UserID, in.Params["set_id"], body.Questions, body.CSV, c.Change)
		}},
		{Method: "PUT", Path: "/question-sets/{set_id}/sharing", Name: "share_question_set", Kind: CHANGE, Run: func(in RouteInput, c *Call) (any, error) {
			body, _ := in.Body.(map[string]any)
			return shareQuestionSet(c.DB, app, c.Teacher.UserID, in.Params["set_id"], str(body["sharing"]))
		}},
		{Method: "POST", Path: "/question-sets/copies", Name: "copy_question_set", Kind: CHANGE, Status: 201, Run: func(in RouteInput, c *Call) (any, error) {
			body, _ := in.Body.(map[string]any)
			return copyQuestionSet(c.DB, app, c.Teacher.UserID, str(body["share_code"]))
		}},
		{Method: "PATCH", Path: "/set-questions/{question_id}", Name: "change_question", Kind: CHANGE, Run: func(in RouteInput, c *Call) (any, error) {
			var change SetQuestionChange
			if err := parse(in.Body, &change, nil); err != nil {
				return nil, err
			}
			return changeSetQuestion(c.DB, app, c.Teacher.UserID, in.Params["question_id"], change)
		}},
		{Method: "DELETE", Path: "/set-questions/{question_id}", Name: "remove_question", Kind: CHANGE, Run: func(in RouteInput, c *Call) (any, error) {
			return removeSetQuestion(c.DB, app, c.Teacher.UserID, in.Params["question_id"])
		}},

		// ---- Games ----
		{Method: "POST", Path: "/games", Name: "start_game", Kind: CHANGE, Status: 201, Run: func(in RouteInput, c *Call) (any, error) {
			body, _ := in.Body.(map[string]any)
			return startGameArgs(c, body)
		}},
		{Method: "GET", Path: "/games/{code}", Name: "get_game_results", Kind: READ, Run: func(in RouteInput, c *Call) (any, error) {
			return gameResultsAnswer(c.DB, c.Cfg, in.Params["code"])
		}},

		// ---- Marking writing ----
		{Method: "GET", Path: "/marking-guide", Name: "get_marking_guide", Kind: READ, Run: func(_ RouteInput, _ *Call) (any, error) {
			return Row{"guide": MARKING_GUIDE}, nil
		}},
		{Method: "POST", Path: "/mark-essay", Name: "mark_essay", Kind: AI, Run: func(in RouteInput, c *Call) (any, error) {
			var args MarkEssayArgs
			if err := parse(in.Body, &args, nil); err != nil {
				return nil, err
			}
			return markEssayFor(c, args)
		}},
		{Method: "GET", Path: "/class-sets", Name: "list_class_sets", Kind: READ, Run: func(in RouteInput, c *Call) (any, error) {
			return listClassSets(c.DB, app, in.Query.Get("class_id"))
		}},
		{Method: "GET", Path: "/class-sets/{set_id}", Name: "get_class_set", Kind: READ, Run: func(in RouteInput, c *Call) (any, error) {
			return getClassSet(c.DB, app, in.Params["set_id"])
		}},
		{Method: "POST", Path: "/class-sets", Name: "save_marked_essays", Kind: CHANGE, Status: 201, Run: func(in RouteInput, c *Call) (any, error) {
			var set NewMarkedSet
			if err := parse(in.Body, &set, set.check); err != nil {
				return nil, err
			}
			return createMarkedSet(c.DB, app, set, c.Change)
		}},
		{Method: "POST", Path: "/class-sets/{set_id}/essays", Name: "add_marked_essays", Kind: CHANGE, Run: func(in RouteInput, c *Call) (any, error) {
			var essays []MarkedEssay
			if err := parse(in.Body, &essays, func() []string { return checkEssays(essays, "") }); err != nil {
				return nil, err
			}
			return addMarkedEssays(c.DB, app, in.Params["set_id"], essays, c.Change)
		}},
	}
	for _, r := range list {
		r.match = pathPattern(r.Path)
	}
	return list
}

// parse decodes a checked body into out, then runs the whole-object rules (check may be nil).
// `check` runs after decoding, so it sees the decoded value. (It must not be a method on a
// copy: `set.check` on a pointer receiver is bound to &set, which is why check() methods take
// pointers.) Java comparison: a Supplier<List<String>>.
func parse(body any, out any, check func() []string) error {
	if err := decode(body, out); err != nil {
		return badRequestBody("(body): " + err.Error())
	}
	if check != nil {
		if problems := check(); len(problems) > 0 {
			return badRequestBody(problems...)
		}
	}
	return nil
}

// pathPattern: "/quiz-sets/{set_id}" → a pattern that matches "/quiz-sets/abc" and captures set_id.
func pathPattern(path string) *regexp.Regexp {
	pattern := regexp.MustCompile(`\\\{(\w+)\\\}`).ReplaceAllString(regexp.QuoteMeta(path), `(?P<$1>[^/]+)`)
	return regexp.MustCompile("^" + pattern + "$")
}

// requestBodySchema: the route's body schema in openapi.json (nil when it takes no body).
func requestBodySchema(r *Route) any {
	paths, _ := OPENAPI["paths"].(map[string]any)
	op, _ := paths[API_PREFIX+r.Path].(map[string]any)[strings.ToLower(r.Method)].(map[string]any)
	body, ok := op["requestBody"].(map[string]any)
	if !ok {
		return nil
	}
	return body["content"].(map[string]any)["application/json"].(map[string]any)["schema"]
}

func setCORS(h http.Header) {
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	h.Set("Access-Control-Max-Age", "86400")
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// writeError sends an error as RFC 9457 Problem Details (application/problem+json); anything
// that isn't a *ServiceError is logged and becomes a general "went wrong" (code internal).
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	se, ok := asServiceError(err)
	if !ok {
		logEventCtx(r.Context(), "error", "unhandled", Row{"route": routeFor(r.URL.Path), "error": err.Error()})
		se = withCode("internal", SOMETHING_WENT_WRONG)
	}
	if se.Status == 429 {
		w.Header().Set("Retry-After", strconv.Itoa(se.RetryAfterS))
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(se.Status)
	_ = json.NewEncoder(w).Encode(problemBody(se))
}

// API answers /api/v1/... requests.
type API struct {
	cfg    Config
	routes []*Route
}

func newAPI(cfg Config) *API {
	var on []*Route
	for _, route := range routes(cfg.AppURL) {
		if cfg.ToolOn(route.Name) {
			on = append(on, route)
		}
	}
	return &API{cfg: cfg, routes: on}
}

func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setCORS(w.Header())
	if r.Method == "OPTIONS" {
		w.WriteHeader(204)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, API_PREFIX)
	if path == "" {
		path = "/"
	}
	var route *Route
	params := map[string]string{}
	pathKnown := false
	for _, candidate := range a.routes {
		m := candidate.match.FindStringSubmatch(path)
		if m == nil {
			continue
		}
		pathKnown = true
		if candidate.Method == r.Method {
			route = candidate
			for i, name := range candidate.match.SubexpNames() {
				if name != "" {
					params[name], _ = url.PathUnescape(m[i])
				}
			}
			break
		}
	}
	if route == nil {
		if pathKnown {
			writeError(w, r, withCode("method_not_allowed", "That method isn't allowed here."))
		} else {
			writeError(w, r, withCode("no_such_route", "There's no such page in this API."))
		}
		return
	}
	if err := a.serve(w, r, route, params); err != nil {
		writeError(w, r, err)
	}
}

func (a *API) serve(w http.ResponseWriter, r *http.Request, route *Route, params map[string]string) error {
	if err := checkAddress(callerAddress(a.cfg, r)); err != nil {
		return err
	}
	// Who is it? (Same token as the MCP server: the teacher's Supabase sign-in.)
	caller, err := callerForToken(r.Context(), a.cfg, bearerToken(r))
	if err != nil {
		return err
	}
	// What did they send? Checked before anything else runs.
	ids := map[string]string{}
	for name, value := range params {
		ids[name] = value
	}
	for name, values := range r.URL.Query() {
		if len(values) > 1 { // checked and used must be the same value
			return badRequestBody(name + ": send it once")
		}
		ids[name] = values[0]
	}
	if problems := idProblems(ids); len(problems) > 0 {
		return badRequestBody(problems...)
	}
	if q, ok := params["quiz"]; ok {
		if _, err := strconv.ParseUint(q, 10, 32); err != nil {
			return badRequestBody("quiz: must be a whole number")
		}
	}
	var body any
	if schema := requestBodySchema(route); schema != nil {
		raw, err := io.ReadAll(r.Body) // at most MAX_BODY_BYTES (newRouter)
		if err != nil {
			return badRequestBody("(body): too big (at most 2 MB)")
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return badRequestBody("(body): must be JSON")
		}
		if problems := checkSchema(route.Method+" "+route.Path, schema, body); len(problems) > 0 {
			return badRequestBody(problems...)
		}
	}

	telemetry := newTelemetry(a.cfg)
	defer telemetry.Flush()
	in := RouteInput{Params: params, Query: r.URL.Query(), Body: body}
	result, err := runCall(r.Context(), a.cfg, caller, telemetry, route.Name, route.Kind, []string{"api"}, func(c *Call) (any, error) {
		return route.Run(in, c)
	})
	if err != nil {
		return err
	}
	if file, ok := result.(CSVFile); ok { // an export: a file to download, not JSON
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+file.Name+`"`)
		w.WriteHeader(200)
		_, _ = io.WriteString(w, file.Text)
		return nil
	}
	switch route.Status {
	case 204:
		w.WriteHeader(204)
	case 0:
		writeJSON(w, 200, result)
	default:
		writeJSON(w, route.Status, result)
	}
	return nil
}

// openAPISpec: shared/openapi.json with this server's own address.
func openAPISpec(cfg Config) map[string]any {
	spec := map[string]any{}
	for k, v := range OPENAPI {
		spec[k] = v
	}
	spec["servers"] = []Row{{"url": cfg.PublicURL}}
	if !cfg.WebPlayer { // leave out the game routes
		paths := map[string]any{}
		all, _ := OPENAPI["paths"].(map[string]any)
		for path, ops := range all {
			if !strings.HasPrefix(path, API_PREFIX+"/games") {
				paths[path] = ops
			}
		}
		spec["paths"] = paths
	}
	return spec
}

// DOCS_INLINE_SCRIPT starts Swagger UI; the docs page's Content-Security-Policy allows exactly this
// script (by its hash) and Swagger UI's own files from cdnjs, nothing else. The sign-in token
// a reader types in is not kept in the browser (no persistAuthorization).
const DOCS_INLINE_SCRIPT = `SwaggerUIBundle({ url: "/openapi.json", dom_id: "#docs" });`

// docsPage: Swagger UI reading /openapi.json.
func docsPage(w http.ResponseWriter) {
	cdn := "https://cdnjs.cloudflare.com/ajax/libs/swagger-ui/" + SWAGGER_UI_VERSION
	sum := sha256.Sum256([]byte(DOCS_INLINE_SCRIPT))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src "+cdn+"/ 'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'; "+
		"style-src "+cdn+"/ 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Classroom tools API</title><link rel="stylesheet" href="`+cdn+`/swagger-ui.min.css"></head>
<body><div id="docs"></div>
<script src="`+cdn+`/swagger-ui-bundle.min.js"></script>
<script>`+DOCS_INLINE_SCRIPT+`</script>
</body></html>`)
}

// ---- You and your classes ----------------------------------------------------------------

func aboutMe(t *Teacher) Row {
	return Row{
		"username": t.Username, "name": t.DisplayName, "role": t.Role,
		"organization_id": t.OrganizationID, "signed_in_through": t.ClientID, "tools_version": TOOLS_VERSION,
	}
}

func listClasses(db *UserDb) ([]Row, error) {
	return db.Select("classes", "id,name,course,target_level,target_band", nil, "name.asc")
}
