package contract

// Sign-in, the plain pages, and the rules every /api/v1 route shares.

import (
	"strings"
	"testing"
)

func TestFrontPages(t *testing.T) {
	fresh(t)
	a := send(t, "GET", "/", "", nil)
	status(t, a, 200)
	is(t, "/", a.Body, Row{"ok": true, "mcp": "/mcp", "web_api_docs": "/docs", "play": "/play", "teachers": "/teach"})

	a = send(t, "GET", "/health", "", nil)
	status(t, a, 200)
	is(t, "/health", a.Body, Row{"ok": true})

	a = send(t, "GET", "/nothing-here", "", nil)
	problem(t, a, "no_such_route")
}

func TestSignInMetadata(t *testing.T) {
	fresh(t)
	for _, path := range []string{"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource"} {
		a := send(t, "GET", path, "", nil)
		status(t, a, 200)
		is(t, "resource", at(a.Body, "resource"), serverURL+"/mcp")
		is(t, "sign-in server", at(a.Body, "authorization_servers"), []string{world.URL() + "/auth/v1"})
		is(t, "bearer", at(a.Body, "bearer_methods_supported"), []string{"header"})
		contains(t, "CORS", a.Header.Get("Access-Control-Allow-Origin"), "*")
	}
}

func TestMe(t *testing.T) {
	fresh(t)
	a := api(t, "GET", "/me", ana, nil)
	status(t, a, 200)
	keys(t, "/me", a.Body, "username", "name", "role", "organization_id", "signed_in_through", "tools_version")
	is(t, "username", at(a.Body, "username"), "ana")
	is(t, "role", at(a.Body, "role"), "teacher")
	is(t, "signed in through", at(a.Body, "signed_in_through"), "app")
	is(t, "CORS", a.Header.Get("Access-Control-Allow-Origin"), "*")
}

func TestSignInErrors(t *testing.T) {
	fresh(t)
	a := api(t, "GET", "/me", "", nil)
	contains(t, "no token", problem(t, a, "not_signed_in"), "sign in")

	// One wording for a sign-in that has run out, from either check.
	a = api(t, "GET", "/me", "tok-made-up", nil)
	is(t, "bad token", problem(t, a, "not_signed_in"), "Your sign-in has run out. Please sign in again.")

	a = api(t, "GET", "/me", student, nil)
	contains(t, "student", problem(t, a, "teachers_only"), "for teachers")

	a = api(t, "GET", "/me", nobody, nil)
	problem(t, a, "teachers_only")
}

func TestRoutingErrors(t *testing.T) {
	fresh(t)
	a := api(t, "GET", "/no-such-thing", ana, nil)
	problem(t, a, "no_such_route")

	a = api(t, "PUT", "/quiz-sets", ana, Row{})
	is(t, "wrong method", problem(t, a, "method_not_allowed"), "That method isn't allowed here.")

	a = api(t, "OPTIONS", "/quiz-sets", "", nil)
	status(t, a, 204)
	contains(t, "CORS methods", a.Header.Get("Access-Control-Allow-Methods"), "PATCH")
	contains(t, "CORS headers", a.Header.Get("Access-Control-Allow-Headers"), "Authorization")
}

func TestBadInputListsProblems(t *testing.T) {
	fresh(t)
	bad := quizSet()
	bad["quizzes"].([]any)[0].([]any)[0].(Row)["answer"] = 7
	a := api(t, "POST", "/quiz-sets", ana, bad)
	is(t, "message", problem(t, a, "invalid_body"), "Some of what you sent isn't right.")
	if length(at(a.Body, "problems")) == 0 {
		t.Errorf("no problems listed: %s", show(a.Body))
	}

	a = api(t, "POST", "/quiz-sets/"+NO_SUCH_ID+"/quizzes/two/questions", ana, []any{})
	status(t, a, 422)
	is(t, "quiz number", at(a.Body, "problems"), []string{"quiz: must be a whole number"})
}

func TestClasses(t *testing.T) {
	fresh(t)
	a := api(t, "GET", "/classes", ana, nil)
	status(t, a, 200)
	is(t, "classes", length(a.Body), 1)
	is(t, "first class", at(a.Body, 0, "id"), CLASS_2A)
	is(t, "name", at(a.Body, 0, "name"), "2A")

	a = api(t, "GET", "/classes", bea, nil)
	status(t, a, 200)
	is(t, "another teacher's classes", a.Body, []any{})
}

func TestDocs(t *testing.T) {
	fresh(t)
	a := send(t, "GET", "/openapi.json", "", nil)
	status(t, a, 200)
	is(t, "openapi", at(a.Body, "openapi"), "3.1.0")
	paths, _ := at(a.Body, "paths").(map[string]any)
	for _, p := range []string{"/api/v1/me", "/api/v1/mark-essay", "/api/v1/class-sets/{set_id}/essays", "/api/v1/tours/{tour_id}/stops/{stop_id}"} {
		if _, ok := paths[p]; !ok {
			t.Errorf("openapi has no %s", p)
		}
	}
	a = send(t, "GET", "/docs", "", nil)
	status(t, a, 200)
	contains(t, "docs page", a.Body, "swagger-ui")
}

// Ids in an address must be UUIDs: refused with a clear problem before the database is asked.
func TestIdsAreChecked(t *testing.T) {
	fresh(t)
	a := api(t, "GET", "/quiz-sets/not-an-id", ana, nil)
	is(t, "message", problem(t, a, "invalid_body"), "Some of what you sent isn't right.")
	is(t, "path id", at(a.Body, "problems"), []string{"set_id: must be an id (a UUID)"})

	a = api(t, "DELETE", "/tours/1;drop", ana, nil)
	status(t, a, 422)
	is(t, "tour id", at(a.Body, "problems"), []string{"tour_id: must be an id (a UUID)"})

	a = api(t, "GET", "/class-sets?class_id=2A", ana, nil)
	status(t, a, 422)
	is(t, "query id", at(a.Body, "problems"), []string{"class_id: must be an id (a UUID)"})

	// A value sent twice is refused: what is checked must be what is used.
	a = api(t, "GET", "/class-sets?class_id=2A&class_id="+OTHER_CLASS, ana, nil)
	status(t, a, 422)
	is(t, "repeated value", at(a.Body, "problems"), []string{"class_id: send it once"})

	// A well-formed id that isn't there is still "not found", and stop ids are words.
	problem(t, api(t, "GET", "/quiz-sets/"+NO_SUCH_ID, ana, nil), "not_found")
	status(t, api(t, "GET", "/class-sets?class_id="+OTHER_CLASS, ana, nil), 200)

	// MCP tools: the input schema refuses it, and the problem names the field.
	r := call(t, ana, "get_quiz_set", Row{"set_id": "not-an-id"})
	is(t, "error", r.IsError, true)
	contains(t, "names the field", r.Text, "set_id")
}

// The database's own error text (tables, columns, rules) is logged, never sent on.
func TestDatabaseTextIsNeverSent(t *testing.T) {
	fresh(t)
	world.FailNextWrite("tours", 400, Row{"code": "23514", "message": `new row for relation "tours" violates check constraint "tours_title_check"`})
	a := api(t, "POST", "/tours", ana, tour())
	detail := problem(t, a, "rule_broken")
	is(t, "plain sentence", detail, "The database didn't accept that. Please check what you sent and try again.")
	if strings.Contains(show(a.Body), "tours_title_check") {
		t.Errorf("the database's text was sent on: %s", show(a.Body))
	}

	world.FailNextWrite("tours", 409, Row{"code": "23503", "message": `insert or update on table "tours" violates foreign key constraint "tours_class_id_fkey"`})
	a = api(t, "POST", "/tours", ana, tour())
	contains(t, "unknown reference", problem(t, a, "unknown_reference"), "doesn't exist")

	world.FailNextWrite("tours", 500, Row{"code": "XX000", "message": "internal error in relation tours"})
	a = api(t, "POST", "/tours", ana, tour())
	problem(t, a, "upstream_down")
	if strings.Contains(show(a.Body), "relation") {
		t.Errorf("the database's text was sent on: %s", show(a.Body))
	}
}
