package main

// Talk to Supabase AS the signed-in teacher.
//
// The key idea of this whole service: we pass the teacher's own sign-in token on to Supabase
// with every request. Supabase's row-level security (RLS) then decides what they may see and
// change, exactly as it does for any app using the same database. This server never holds the service-role key, so it
// can never do more than the teacher using it.
//
// Supabase gives every table a ready-made web API (PostgREST):
//
//	GET    /rest/v1/quiz_sets?select=id,name&id=eq.<id>   read rows
//	POST   /rest/v1/quiz_sets                             add rows
//	PATCH  /rest/v1/quiz_sets?id=eq.<id>                  change rows
//	DELETE /rest/v1/quiz_sets?id=eq.<id>                  remove rows
//	POST   /rest/v1/rpc/<function>                        call a database function

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Row is a database row: Java's Map<String, Object>. JSON numbers arrive as float64.
type Row = map[string]any

// Filters are PostgREST filters, e.g. {"id": "eq.123"}.
type Filters = map[string]string

// One HTTP client for the whole server (it keeps connections open, like a pooled
// Apache HttpClient). Each call also gets its own deadline through the context.
// httpClient: every call the server makes (Supabase, the AI), each one a span in the traces.
var httpClient = &http.Client{Transport: tracedTransport{http.DefaultTransport}}

// UserDb is the database, seen through one teacher's eyes.
type UserDb struct {
	cfg   Config
	token string
	ctx   context.Context
}

func newUserDb(ctx context.Context, cfg Config, token string) *UserDb {
	return &UserDb{cfg: cfg, token: token, ctx: ctx}
}

func (db *UserDb) Select(table, columns string, filters Filters, order string) ([]Row, error) {
	params := Filters{"select": columns}
	for k, v := range filters {
		params[k] = v
	}
	if order != "" {
		params["order"] = order
	}
	return db.rows("GET", table, params, nil, "")
}

// SelectOne returns one row, or a friendly "not found". RLS hides other teachers' rows, so
// "not yours" looks exactly like "not found" (on purpose: it gives nothing away).
func (db *UserDb) SelectOne(table, columns string, filters Filters, what string) (Row, error) {
	rows, err := db.Select(table, columns, filters, "")
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, notFound(fmt.Sprintf("I couldn't find that %s in your account.", what))
	}
	return rows[0], nil
}

// Insert adds one row (a Row) or many ([]Row) and returns them as saved.
func (db *UserDb) Insert(table string, rows any) ([]Row, error) {
	return db.rows("POST", table, nil, rows, "return=representation")
}

func (db *UserDb) Update(table string, filters Filters, values Row, what string) (Row, error) {
	rows, err := db.rows("PATCH", table, filters, values, "return=representation")
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, notFound(fmt.Sprintf("I couldn't find that %s in your account.", what))
	}
	return rows[0], nil
}

func (db *UserDb) Delete(table string, filters Filters, what string) error {
	rows, err := db.rows("DELETE", table, filters, nil, "return=representation")
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return notFound(fmt.Sprintf("I couldn't find that %s in your account.", what))
	}
	return nil
}

// RPC calls a database function and decodes its answer into out.
func (db *UserDb) RPC(fn string, args Row, out any) error {
	if args == nil {
		args = Row{}
	}
	raw, err := db.send("POST", "rpc/"+fn, nil, args, "")
	if err != nil || len(raw) == 0 {
		return err
	}
	return json.Unmarshal(raw, out)
}

func (db *UserDb) rows(method, path string, params Filters, body any, prefer string) ([]Row, error) {
	raw, err := db.send(method, path, params, body, prefer)
	if err != nil {
		return nil, err
	}
	rows := []Row{}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &rows); err != nil {
			return nil, fmt.Errorf("supabase %s %s: %w", method, path, err)
		}
	}
	return rows, nil
}

func (db *UserDb) send(method, path string, params Filters, body any, prefer string) ([]byte, error) {
	query := url.Values{}
	for k, v := range params {
		query.Set(k, v)
	}
	address := db.cfg.SupabaseURL + "/rest/v1/" + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(db.ctx, SUPABASE_TIMEOUT)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, address, reader)
	if err != nil {
		return nil, err
	}
	setSupabaseHeaders(req, db.cfg, db.token)
	if prefer != "" {
		req.Header.Set("Prefer", prefer)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, supabaseDown("The database didn't answer. Please try again in a minute.")
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, supabaseDown("The database didn't answer. Please try again in a minute.")
	}
	if resp.StatusCode >= 400 {
		return nil, friendlyError(db.ctx, resp.StatusCode, raw)
	}
	return raw, nil
}

// setSupabaseHeaders: the publishable key, plus the teacher's own token (this is what makes
// RLS apply to them).
// With no token (players, who have no account) only the key is sent: Supabase then uses its
// "anon" role, which may call only the play_* functions.
func setSupabaseHeaders(req *http.Request, cfg Config, token string) {
	req.Header.Set("apikey", cfg.SupabasePublishableKey)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
}

var ownFunctionCode = regexp.MustCompile(`^PT4\d\d$`)

func ownFunctionError(sqlState, message, problemCode string) *ServiceError {
	switch sqlState {
	case "PT429":
		return tooManyRequestsCode("daily_limit", message, untilMidnightUTC())
	case "PT404":
		return notFound(message)
	}
	if _, known := PROBLEMS[problemCode]; known {
		return withCode(problemCode, message)
	}
	return withCode("rule_broken", message)
}

// friendlyError turns a PostgREST error into a message a teacher understands. The database's
// own text is never sent on (it can name tables, columns and rules). The warning line has only
// the status and the error code; the database's own words (which can include values that were
// sent, e.g. a name) go on a separate line at debug level (LOG_LEVEL=debug).
func friendlyError(ctx context.Context, status int, raw []byte) *ServiceError {
	var body struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Details any    `json:"details"`
		Hint    any    `json:"hint"`
	}
	_ = json.Unmarshal(raw, &body) // not JSON: keep it empty
	switch {
	case ownFunctionCode.MatchString(body.Code) && strings.TrimSpace(body.Message) != "":
		// Our own database functions raise SQLSTATE 'PT4xx' with a plain-English message and the
		// API's error code in DETAIL (e.g. kiko_count_change: "daily_limit"); safe to pass on.
		return ownFunctionError(body.Code, body.Message, str(body.Details))
	case status == 401 || strings.HasPrefix(body.Code, "PGRST30"):
		return notSignedIn(SIGN_IN_RAN_OUT)
	case body.Code == "42501" || status == 403: // 42501 = "row-level security said no"
		return notAllowed("Your account isn't allowed to do that (only teachers can, and only with their own things).")
	}
	message := body.Message
	if message == "" {
		message = string(raw[:min(len(raw), 300)])
	}
	level := "warn"
	if status >= 500 {
		level = "error"
	}
	logEventCtx(ctx, level, "database_refused", Row{"status": status, "code": body.Code})
	logEventCtx(ctx, "debug", "database_refused_details", Row{"status": status, "code": body.Code, "message": message, "details": body.Details, "hint": body.Hint})
	switch {
	case body.Code == "23503":
		return badInputCode("unknown_reference", "That refers to something that doesn't exist (for example a class id).")
	case status >= 500:
		return supabaseDown("The database had a problem. Please try again in a minute.")
	}
	return badInput("The database didn't accept that. Please check what you sent and try again.")
}
