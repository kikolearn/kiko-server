package contract

// A tiny pretend Supabase, Claude and Langfuse in ONE local web server. The server under test is pointed at it, so the tests
// need no internet, no real accounts and cost nothing. It copies the row-level security
// rules that matter: each teacher sees only their own rows; people without a teacher row
// see nothing.

import (
	"crypto/md5"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// Row is one database row (or any JSON object).
type Row = map[string]any

// A fake user: their id and their teacher row (nil = no row, i.e. a student account).
type fakeUser struct {
	ID      string
	Teacher Row
}

// userFor reads who a token belongs to. Tokens look like "tok-<role>-<name>": role is
// admin, teacher, guest (a guest teacher), student (a switched-off account) or nobody (no teacher
// row). The user id is a UUID made from the name (userID). Anything else is an unknown (made-up) token.
func userFor(token string) (fakeUser, bool) {
	rest, ok := strings.CutPrefix(token, "tok-")
	if !ok {
		return fakeUser{}, false
	}
	role, name, ok := strings.Cut(rest, "-")
	if !ok || name == "" {
		return fakeUser{}, false
	}
	row := func(r string) Row {
		username, _, _ := strings.Cut(name, "-")
		return Row{"username": username, "display_name": strings.ToUpper(username[:1]) + username[1:], "role": r, "organization_id": nil}
	}
	switch role {
	case "admin":
		return fakeUser{userID(name), row("admin")}, true
	case "teacher":
		return fakeUser{userID(name), row("teacher")}, true
	case "guest":
		return fakeUser{userID(name), row("guest_teacher")}, true
	case "student":
		return fakeUser{userID(name), row("student")}, true
	case "nobody":
		return fakeUser{userID(name), nil}, true
	}
	return fakeUser{}, false
}

// userID is the user id of a test person: a UUID made from their name, like Supabase's ids.
func userID(name string) string {
	h := md5.Sum([]byte(name))
	h[6] = h[6]&0x0f | 0x40
	h[8] = h[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

// Which column says who owns a row, per table.
var owner = map[string]string{
	"quiz_sets":       "host_id",
	"tours":           "host_id",
	"classes":         "created_by",
	"class_sets":      "created_by",
	"class_students":  "created_by",
	"class_set_pages": "created_by",
	"mcp_usage":       "user_id",
	"reading_texts":   "owner_id",
}

// FakeWorld holds the pretend database and what was sent to Claude and Langfuse.
type FakeWorld struct {
	mu     sync.Mutex
	tables map[string][]Row
	// Every span sent to Langfuse: its name, trace and parent ids, and attributes.
	Spans []Row
	// Every span sent to the general OpenTelemetry backend (OTEL_EXPORTER_OTLP_ENDPOINT).
	OtelSpans []Row
	// Pretend sign-in (Supabase Auth): accounts made with /signup (email → token), refresh
	// tokens that were signed out, and the AI assistants' "Allow access?" requests (by id) with
	// what the teacher decided.
	signedUp map[string]string
	// Each signed-in teacher's role by user id, as the pretend database has seen them (the AI
	// spending total caps each teacher at their role's allowance).
	roles          map[string]string
	signedOut      map[string]bool
	oauthRequests  map[string]Row
	OAuthDecisions map[string]string
	// What the pretend AI marker answers next (nil = "overloaded" error).
	AnthropicReply Row
	// AnthropicDelay: how long the pretend AI takes to answer (0 = at once). Real marking takes
	// up to a minute or two; a delay lets tests send several calls that overlap.
	AnthropicDelay time.Duration
	AnthropicCalls int
	PlaceSearches  []Row // what find_place asked the pretend OpenStreetMap server
	NearbySearches []Row // what find_places_nearby asked the pretend Overpass server
	server         *httptest.Server
	nextID         int
	// The real Postgres + PostgREST (KIKO_DB=real), or nil for the pretend tables.
	db *RealDB
	// A database refusal to answer once, for a write to this table (FailNextWrite).
	failTable  string
	failStatus int
	failBody   Row
}

// FailNextWrite makes the next POST/PATCH/DELETE to this table answer with a database error,
// e.g. a broken check constraint, to test that its raw text never reaches the caller.
func (w *FakeWorld) FailNextWrite(table string, status int, body Row) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.failTable, w.failStatus, w.failBody = table, status, body
}

// NewFakeWorld starts the pretend services on a free local port.
func NewFakeWorld() *FakeWorld {
	w := &FakeWorld{}
	w.Reset()
	w.server = httptest.NewServer(http.HandlerFunc(w.serve))
	return w
}

// URL is the address to give the server under test (Supabase, Claude and Langfuse all live here).
func (w *FakeWorld) URL() string { return w.server.URL }

// Close stops the pretend services (and the real database, if one was started).
func (w *FakeWorld) Close() {
	w.server.Close()
	if w.db != nil {
		w.db.Close()
	}
}

// Reset empties everything.
func (w *FakeWorld) Reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tables = map[string][]Row{}
	if w.db != nil {
		w.db.Reset()
	}
	w.Spans = nil
	w.OtelSpans = nil
	w.signedUp, w.signedOut = map[string]string{}, map[string]bool{}
	w.roles = map[string]string{}
	w.oauthRequests, w.OAuthDecisions = map[string]Row{}, map[string]string{}
	w.AnthropicReply = nil
	w.AnthropicDelay = 0
	w.AnthropicCalls = 0
	w.PlaceSearches = nil
	w.NearbySearches = nil
	w.failTable = ""
}

// Table returns a copy of a table's rows.
func (w *FakeWorld) Table(name string) []Row {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.db != nil {
		return w.db.Table(name)
	}
	out := make([]Row, 0, len(w.tables[name]))
	for _, r := range w.tables[name] {
		out = append(out, copyRow(r))
	}
	return out
}

// Insert adds rows straight into a table (test set-up).
func (w *FakeWorld) Insert(table string, rows ...Row) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.db != nil {
		w.db.Insert(table, rows...)
		return
	}
	w.tables[table] = append(w.tables[table], rows...)
}

// SetAnthropicReply sets what the pretend AI marker answers next.
func (w *FakeWorld) SetAnthropicReply(reply Row) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.AnthropicReply = reply
}

// SetAnthropicDelay sets how long the pretend AI marker takes to answer.
func (w *FakeWorld) SetAnthropicDelay(d time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.AnthropicDelay = d
}

// Counts returns how often Claude was called and the Langfuse spans so far.
func (w *FakeWorld) Counts() (anthropicCalls int, spans []Row) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.AnthropicCalls, append([]Row(nil), w.Spans...)
}

// OtelSpanList: the spans the general OpenTelemetry backend received so far.
func (w *FakeWorld) OtelSpanList() []Row {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]Row(nil), w.OtelSpans...)
}

func copyRow(r Row) Row {
	c := Row{}
	for k, v := range r {
		c[k] = v
	}
	return c
}

func writeJSON(rw http.ResponseWriter, status int, body any) {
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(status)
	_ = json.NewEncoder(rw).Encode(body)
}

func (w *FakeWorld) serve(rw http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/messages" {
		w.mu.Lock()
		delay := w.AnthropicDelay
		w.mu.Unlock()
		time.Sleep(delay) // outside the lock, so overlapping calls really overlap
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	switch r.URL.Path {
	case "/v1/messages":
		w.anthropic(rw, raw)
	case "/api/public/otel/v1/traces":
		w.otlp(rw, r.Header.Get("Content-Type"), raw, &w.Spans)
	case "/otel/v1/traces": // a general OpenTelemetry backend (Jaeger, Tempo, ...)
		w.otlp(rw, r.Header.Get("Content-Type"), raw, &w.OtelSpans)
	case "/overpass": // the OpenStreetMap place data (find_places_nearby)
		w.overpass(rw, r, raw)
	case "/nominatim/search": // the OpenStreetMap place search (find_place)
		w.nominatim(rw, r)
	default:
		w.supabase(rw, r, raw)
	}
}

func (w *FakeWorld) anthropic(rw http.ResponseWriter, raw []byte) {
	w.AnthropicCalls++
	if w.AnthropicReply == nil {
		writeJSON(rw, 529, Row{"type": "error", "error": Row{"type": "overloaded_error", "message": "busy"}})
		return
	}
	var req Row
	_ = json.Unmarshal(raw, &req)
	text, _ := json.Marshal(w.AnthropicReply)
	writeJSON(rw, 200, Row{
		"id": "msg_1", "type": "message", "role": "assistant", "model": req["model"],
		"content":     []Row{{"type": "text", "text": string(text)}},
		"stop_reason": "end_turn", "stop_details": nil, "stop_sequence": nil,
		"usage": Row{"input_tokens": 2000, "output_tokens": 1500, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0},
	})
}

// OTLP/JSON: resourceSpans → scopeSpans → spans, each with attributes [{key, value: {stringValue: …}}].
// otlp takes OTLP traces as JSON or protobuf (what the OpenTelemetry SDK sends); protobuf is
// turned into the same JSON first. The spans are added to *into.
func (w *FakeWorld) otlp(rw http.ResponseWriter, contentType string, raw []byte, into *[]Row) {
	if strings.HasPrefix(contentType, "application/x-protobuf") {
		var request collector.ExportTraceServiceRequest
		if err := proto.Unmarshal(raw, &request); err != nil {
			writeJSON(rw, 400, Row{"message": "bad protobuf: " + err.Error()})
			return
		}
		raw, _ = protojson.Marshal(&request)
	}
	var body struct {
		ResourceSpans []struct {
			ScopeSpans []struct {
				Spans []Row `json:"spans"`
			} `json:"scopeSpans"`
		} `json:"resourceSpans"`
	}
	_ = json.Unmarshal(raw, &body)
	for _, rs := range body.ResourceSpans {
		for _, ss := range rs.ScopeSpans {
			for _, span := range ss.Spans {
				attrs := Row{}
				list, _ := span["attributes"].([]any)
				for _, a := range list {
					am, _ := a.(map[string]any)
					if v, ok := am["value"].(map[string]any); ok {
						for _, val := range v {
							attrs[fmt.Sprint(am["key"])] = val
						}
					}
				}
				span["attrs"] = attrs
				*into = append(*into, span)
			}
		}
	}
	writeJSON(rw, 200, Row{"partialSuccess": Row{}})
}

// ---- Pretend sign-in (Supabase Auth) ----------------------------------------------------------
//
// A test person signs in with the email "<their token>@example.test" and TEST_PASSWORD; the
// session's access token is their token, the refresh token "refresh-<token>". /signup makes a
// new account for a "tok-nobody-..." token (no teacher row yet: kiko_become_teacher makes it).

const TEST_PASSWORD = "right-password"

// EmailFor: the email a test person signs in with.
func EmailFor(token string) string { return token + "@example.test" }

// AddOAuthRequest: an AI assistant asks to use a teacher's account ("Allow access?"). With
// alreadyAllowed, Supabase answers with where to go straight away (the teacher allowed it before).
func (w *FakeWorld) AddOAuthRequest(id, client, redirectURI string, alreadyAllowed bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if alreadyAllowed {
		w.oauthRequests[id] = Row{"redirect_url": redirectURI + "?code=allowed-before"}
		return
	}
	w.oauthRequests[id] = Row{
		"authorization_id": id, "redirect_uri": redirectURI,
		"client": Row{"name": client, "uri": "https://assistant.example"},
	}
}

// OAuthDecision: what the teacher answered to an "Allow access?" request ("" = nothing yet).
func (w *FakeWorld) OAuthDecision(id string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.OAuthDecisions[id]
}

func (w *FakeWorld) session(token string) Row {
	return Row{"access_token": token, "refresh_token": "refresh-" + token, "expires_in": 3600, "token_type": "bearer"}
}

func (w *FakeWorld) auth(rw http.ResponseWriter, r *http.Request, raw []byte, token string, user fakeUser, known bool) {
	var body Row
	_ = json.Unmarshal(raw, &body)
	path := strings.TrimPrefix(r.URL.Path, "/auth/v1")
	switch {
	case path == "/token" && r.URL.Query().Get("grant_type") == "password":
		email, _ := body["email"].(string)
		t, ok := strings.CutSuffix(email, "@example.test")
		if signed, made := w.signedUp[email]; made {
			t, ok = signed, true
		}
		if _, real := userFor(t); !ok || !real || body["password"] != TEST_PASSWORD {
			writeJSON(rw, 400, Row{"error_code": "invalid_credentials", "msg": "Invalid login credentials"})
			return
		}
		writeJSON(rw, 200, w.session(t))
	case path == "/token" && r.URL.Query().Get("grant_type") == "refresh_token":
		refresh, _ := body["refresh_token"].(string)
		t, ok := strings.CutPrefix(refresh, "refresh-")
		if _, real := userFor(t); !ok || !real || w.signedOut[t] {
			writeJSON(rw, 400, Row{"error_code": "refresh_token_not_found", "msg": "Invalid Refresh Token"})
			return
		}
		writeJSON(rw, 200, w.session(t))
	case path == "/signup":
		email, _ := body["email"].(string)
		if _, taken := w.signedUp[email]; taken {
			writeJSON(rw, 422, Row{"error_code": "user_already_exists", "msg": "User already registered"})
			return
		}
		t, ok := strings.CutSuffix(email, "@example.test")
		u, real := userFor(t)
		if !ok || !real || u.Teacher != nil {
			writeJSON(rw, 422, Row{"error_code": "validation_failed", "msg": "Use a tok-nobody-... email in tests"})
			return
		}
		w.signedUp[email] = t
		if w.db != nil {
			w.db.AddAuthUser(u.ID, email)
		}
		answer := w.session(t)
		answer["user"] = Row{"id": u.ID, "email": email}
		writeJSON(rw, 200, answer)
	case path == "/logout":
		if !known {
			writeJSON(rw, 401, Row{"msg": "bad jwt"})
			return
		}
		w.signedOut[token] = true
		rw.WriteHeader(204)
	case strings.HasPrefix(path, "/oauth/authorizations/"):
		if !known {
			writeJSON(rw, 401, Row{"msg": "bad jwt"})
			return
		}
		id, consent := strings.CutSuffix(strings.TrimPrefix(path, "/oauth/authorizations/"), "/consent")
		request, ok := w.oauthRequests[id]
		if !ok {
			writeJSON(rw, 404, Row{"error_code": "oauth_authorization_not_found", "msg": "Authorization not found"})
			return
		}
		if !consent {
			writeJSON(rw, 200, request)
			return
		}
		action, _ := body["action"].(string)
		w.OAuthDecisions[id] = action + " by " + user.ID
		delete(w.oauthRequests, id) // a request is answered once
		redirect, _ := request["redirect_uri"].(string)
		if action == "approve" {
			writeJSON(rw, 200, Row{"redirect_url": redirect + "?code=new-code"})
		} else {
			writeJSON(rw, 200, Row{"redirect_url": redirect + "?error=access_denied"})
		}
	default:
		writeJSON(rw, 404, Row{"msg": "no such pretend sign-in route: " + r.Method + " " + path})
	}
}

func (w *FakeWorld) newID() string {
	w.nextID++
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", w.nextID)
}

func (w *FakeWorld) supabase(rw http.ResponseWriter, r *http.Request, raw []byte) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	user, known := userFor(token)
	if known && user.Teacher != nil {
		w.roles[user.ID] = fmt.Sprint(user.Teacher["role"])
	}
	if strings.HasPrefix(r.URL.Path, "/auth/v1/") && r.URL.Path != "/auth/v1/user" {
		w.auth(rw, r, raw, token, user, known)
		return
	}
	if r.URL.Path == "/auth/v1/user" {
		if !known {
			writeJSON(rw, 401, Row{"msg": "bad jwt"})
			return
		}
		writeJSON(rw, 200, Row{"id": user.ID})
		return
	}
	if !known && token == "" && w.db != nil && strings.HasPrefix(r.URL.Path, "/rest/v1/") {
		// No sign-in at all (the web player): PostgREST's "anon" role, as Supabase does.
		w.db.Forward(rw, r, raw, "")
		return
	}
	if !known {
		writeJSON(rw, 401, Row{"code": "PGRST301", "message": "JWT expired"})
		return
	}
	if path := strings.TrimPrefix(r.URL.Path, "/rest/v1/"); w.failTable != "" && path == w.failTable && r.Method != http.MethodGet {
		status, body := w.failStatus, w.failBody
		w.failTable = ""
		writeJSON(rw, status, body)
		return
	}
	if w.db != nil {
		w.db.SetUp(user)
		w.db.Forward(rw, r, raw, user.ID)
		return
	}
	isTeacher := false
	if user.Teacher != nil {
		switch user.Teacher["role"] {
		case "admin", "teacher", "guest_teacher":
			isTeacher = true
		}
	}
	path := strings.TrimPrefix(r.URL.Path, "/rest/v1/")

	if strings.HasPrefix(path, "rpc/kiko_") {
		if !isTeacher {
			writeJSON(rw, 403, Row{"code": "42501", "message": "permission denied"})
			return
		}
		var args Row
		_ = json.Unmarshal(raw, &args)
		// One transaction: on any refusal, every table goes back to how it was.
		before := map[string][]Row{}
		for name, rows := range w.tables {
			for _, row := range rows {
				before[name] = append(before[name], copyRow(row))
			}
		}
		status, body := w.kiko(strings.TrimPrefix(path, "rpc/"), args, user.ID)
		if status >= 400 {
			w.tables = before
		}
		writeJSON(rw, status, body)
		return
	}

	if path == "rpc/my_mcp_usage_today" {
		today := time.Now().UTC().Format("2006-01-02")
		changes, aiCalls, cost := 0, 0, 0.0
		for _, u := range w.tables["mcp_usage"] {
			if u["user_id"] != user.ID || !strings.HasPrefix(fmt.Sprint(u["created_at"]), today) {
				continue
			}
			if u["is_change"] == true {
				changes++
			}
			if m, ok := u["model"].(string); ok && m != "" {
				aiCalls++
			}
			if c, ok := u["cost_usd"].(float64); ok {
				cost += c
			}
		}
		writeJSON(rw, 200, []Row{{"changes": changes, "ai_calls": aiCalls, "cost_usd": cost}})
		return
	}

	// Filters: ?col=eq.value (the only kind the servers use).
	filters := map[string]string{}
	for k, vs := range r.URL.Query() {
		if k != "select" && k != "order" && len(vs) > 0 {
			filters[k] = strings.TrimPrefix(vs[0], "eq.")
		}
	}
	matches := func(row Row) bool {
		for k, v := range filters {
			if fmt.Sprint(row[k]) != v {
				return false
			}
		}
		return true
	}
	mySets := func() map[any]bool {
		mine := map[any]bool{}
		for _, s := range w.tables["quiz_sets"] {
			if s["host_id"] == user.ID {
				mine[s["id"]] = true
			}
		}
		return mine
	}
	visible := func() []Row {
		if path == "teachers" {
			if user.Teacher == nil {
				return nil
			}
			t := copyRow(user.Teacher)
			t["user_id"] = user.ID
			return []Row{t}
		}
		if !isTeacher {
			return nil
		}
		var out []Row
		if path == "quiz_questions" {
			mine := mySets()
			for _, q := range w.tables[path] {
				if mine[q["set_id"]] {
					out = append(out, q)
				}
			}
			return out
		}
		for _, row := range w.tables[path] {
			if row[owner[path]] == user.ID {
				out = append(out, row)
			}
		}
		return out
	}

	switch r.Method {
	case http.MethodGet:
		rows := []Row{}
		for _, row := range visible() {
			if matches(row) {
				rows = append(rows, row)
			}
		}
		orderBy(rows, r.URL.Query().Get("order"))
		if path == "quiz_questions" {
			sort.SliceStable(rows, func(i, j int) bool {
				qi, qj := num(rows[i]["quiz"]), num(rows[j]["quiz"])
				if qi != qj {
					return qi < qj
				}
				return num(rows[i]["position"]) < num(rows[j]["position"])
			})
		}
		out := make([]Row, 0, len(rows))
		for _, row := range rows {
			out = append(out, w.project(row, r.URL.Query().Get("select")))
		}
		writeJSON(rw, 200, out)
	case http.MethodPost:
		if !isTeacher {
			writeJSON(rw, 403, Row{"code": "42501", "message": "new row violates row-level security policy"})
			return
		}
		var body any
		_ = json.Unmarshal(raw, &body)
		var incoming []any
		if list, ok := body.([]any); ok {
			incoming = list
		} else {
			incoming = []any{body}
		}
		saved := []Row{}
		for _, item := range incoming {
			m, _ := item.(map[string]any)
			row := Row{"id": w.newID(), "created_at": time.Now().UTC().Format(time.RFC3339Nano)}
			for k, v := range m {
				row[k] = v
			}
			if col, ok := owner[path]; ok {
				if path == "mcp_usage" && row["user_id"] != nil && row["user_id"] != user.ID {
					writeJSON(rw, 403, Row{"code": "42501"})
					return
				}
				row[col] = user.ID
			}
			if path == "quiz_questions" && !mySets()[row["set_id"]] {
				writeJSON(rw, 403, Row{"code": "42501", "message": "row-level security"})
				return
			}
			w.tables[path] = append(w.tables[path], row)
			saved = append(saved, copyRow(row))
		}
		writeJSON(rw, 201, saved)
	case http.MethodPatch:
		var body Row
		_ = json.Unmarshal(raw, &body)
		hits := []Row{}
		for _, row := range visible() {
			if matches(row) {
				for k, v := range body {
					row[k] = v
				}
				hits = append(hits, copyRow(row))
			}
		}
		writeJSON(rw, 200, hits)
	case http.MethodDelete:
		gone := map[any]bool{}
		hits := []Row{}
		for _, row := range visible() {
			if matches(row) {
				gone[row["id"]] = true
				hits = append(hits, copyRow(row))
			}
		}
		keep := []Row{}
		for _, row := range w.tables[path] {
			if !gone[row["id"]] {
				keep = append(keep, row)
			}
		}
		w.tables[path] = keep
		if path == "quiz_sets" {
			qs := []Row{}
			for _, q := range w.tables["quiz_questions"] {
				if !gone[q["set_id"]] {
					qs = append(qs, q)
				}
			}
			w.tables["quiz_questions"] = qs
		}
		writeJSON(rw, 200, hits)
	default:
		writeJSON(rw, 405, Row{})
	}
}

// project keeps only the selected columns, like real Supabase. "quiz_questions(count)" adds the number of questions in a set.
func (w *FakeWorld) project(row Row, sel string) Row {
	if sel == "" || sel == "*" {
		return copyRow(row)
	}
	out := Row{}
	for _, col := range strings.Split(sel, ",") {
		col = strings.TrimSpace(col)
		if col == "*" {
			for k, v := range row {
				out[k] = v
			}
			continue
		}
		if col == "quiz_questions(count)" {
			n := 0
			for _, q := range w.tables["quiz_questions"] {
				if q["set_id"] == row["id"] {
					n++
				}
			}
			out["quiz_questions"] = []Row{{"count": n}}
			continue
		}
		out[col] = row[col]
	}
	return out
}

// orderBy sorts by "col.asc" or "col.desc" (strings and numbers).
func orderBy(rows []Row, order string) {
	if order == "" {
		return
	}
	col, dir, _ := strings.Cut(order, ".")
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i][col], rows[j][col]
		var less bool
		if fa, ok := a.(float64); ok {
			less = fa < num(b)
		} else {
			less = fmt.Sprint(a) < fmt.Sprint(b)
		}
		if dir == "desc" {
			return !less && fmt.Sprint(a) != fmt.Sprint(b)
		}
		return less
	})
}

func num(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	}
	return 0
}

// nominatim answers like nominatim.openstreetmap.org/search?format=jsonv2 for the few places the
// tests ask about, and remembers what was asked (PlaceSearches) and with which User-Agent.
func (w *FakeWorld) nominatim(rw http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	w.PlaceSearches = append(w.PlaceSearches, Row{"q": q.Get("q"), "limit": q.Get("limit"), "format": q.Get("format"), "agent": r.Header.Get("User-Agent")})
	if strings.Contains(strings.ToLower(q.Get("q")), "palace pier") {
		writeJSON(rw, 200, []Row{
			{"name": "Brighton Palace Pier", "display_name": "Brighton Palace Pier, Madeira Drive, Brighton, England, United Kingdom", "lat": "50.8156841", "lon": "-0.1366395", "category": "man_made", "type": "pier"},
			{"name": "", "display_name": "Palace Pier Bus Stop, Old Steine, Brighton", "lat": "50.8197", "lon": "-0.1371", "category": "highway", "type": "bus_stop"},
			{"name": "broken", "display_name": "x", "lat": "not a number", "lon": "0"},
		})
		return
	}
	if strings.Contains(strings.ToLower(q.Get("q")), "brighton station") {
		writeJSON(rw, 200, []Row{{"name": "Brighton Station", "display_name": "Brighton Station, Queens Road, Brighton", "lat": "50.8292", "lon": "-0.1411", "category": "railway", "type": "station"}})
		return
	}
	if strings.Contains(q.Get("q"), "busy") {
		writeJSON(rw, 429, Row{"error": "too many requests"})
		return
	}
	writeJSON(rw, 200, []Row{})
}

// Searches returns a copy of what find_place asked the pretend OpenStreetMap server.
func (w *FakeWorld) Searches() []Row {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]Row(nil), w.PlaceSearches...)
}

// overpass answers like overpass-api.de/api/interpreter for a café search near Brighton station:
// a node, a way (with a centre), a private one, one without a name, a repeat of the first (a café
// mapped twice), and remembers the query and the User-Agent.
func (w *FakeWorld) overpass(rw http.ResponseWriter, r *http.Request, raw []byte) {
	form, _ := url.ParseQuery(string(raw))
	query := form.Get("data")
	// (serve already holds w.mu, like for nominatim)
	w.NearbySearches = append(w.NearbySearches, Row{"query": query, "agent": r.Header.Get("User-Agent"), "method": r.Method})
	if strings.Contains(query, "50.000000,1.000000") {
		writeJSON(rw, 504, Row{"remark": "runtime error: timeout"})
		return
	}
	if strings.Contains(query, "5.000000,5.000000") {
		writeJSON(rw, 200, Row{"elements": []Row{}})
		return
	}
	writeJSON(rw, 200, Row{"elements": []Row{
		{"type": "way", "id": 22, "center": Row{"lat": 50.8300, "lon": -0.1400}, "tags": Row{"name": "Far Café", "amenity": "cafe", "opening_hours": "Mo-Su 08:00-17:00"}},
		{"type": "node", "id": 11, "lat": 50.8295, "lon": -0.1410, "tags": Row{"name": "Station Café", "amenity": "cafe", "addr:housenumber": "12", "addr:street": "Queens Road"}},
		{"type": "way", "id": 12, "center": Row{"lat": 50.8295, "lon": -0.1410}, "tags": Row{"name": "Station Café", "amenity": "cafe"}},
		{"type": "node", "id": 33, "lat": 50.8296, "lon": -0.1412, "tags": Row{"name": "Staff Café", "amenity": "cafe", "access": "private"}},
		{"type": "node", "id": 44, "lat": 50.8297, "lon": -0.1413, "tags": Row{"amenity": "cafe"}},
	}})
}

// NearbyAsked returns a copy of what find_places_nearby asked the pretend Overpass server.
func (w *FakeWorld) NearbyAsked() []Row {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]Row(nil), w.NearbySearches...)
}
