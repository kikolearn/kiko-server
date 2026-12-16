package contract

// The MCP server at /mcp: the same jobs as the web API, as tools an AI assistant calls.
// MCP messages are JSON-RPC: {"jsonrpc":"2.0","id":1,"method":"tools/call","params":{…}}.

import (
	"sort"
	"testing"
	"time"
)

// Every tool, by name. Adding, removing or renaming one must change this list (and TOOLS_VERSION).
var allTools = []string{
	"add_marked_essays", "add_questions", "add_quiz_questions", "add_tour_stop", "change_question", "change_quiz_question",
	"change_tour", "change_tour_stop", "copy_question_set", "create_question_set", "create_quiz_set", "create_reading_text",
	"create_tour", "delete_question_set", "delete_quiz_set", "delete_tour", "find_place", "find_places_nearby", "get_class_set", "get_game_results", "get_marking_guide",
	"get_question_set", "get_quiz_set", "get_tour", "list_class_sets", "list_classes", "list_question_sets", "list_quiz_sets",
	"list_reading_texts", "list_tours", "mark_essay", "remove_question", "remove_quiz_question", "remove_tour_stop", "reorder_tour_stops",
	"save_marked_essays", "share_question_set", "start_game", "update_question_set", "update_quiz_set", "who_am_i",
}

// Tools that show a result card in Claude and ChatGPT.
var cardTools = []string{
	"add_marked_essays", "add_questions", "add_quiz_questions", "add_tour_stop", "change_question", "change_quiz_question",
	"change_tour", "change_tour_stop", "copy_question_set", "create_question_set", "create_quiz_set", "create_tour",
	"get_class_set", "get_question_set", "get_quiz_set", "get_tour", "remove_question", "remove_quiz_question",
	"remove_tour_stop", "reorder_tour_stops", "save_marked_essays", "share_question_set", "update_question_set", "update_quiz_set",
}

func TestMCPNeedsSignIn(t *testing.T) {
	fresh(t)
	a := rpc(t, "", "tools/list", nil)
	problem(t, a, "not_signed_in")
	is(t, "WWW-Authenticate", a.Header.Get("WWW-Authenticate"), `Bearer resource_metadata="`+serverURL+`/.well-known/oauth-protected-resource/mcp"`)
	status(t, rpc(t, "tok-made-up", "tools/list", nil), 401)
}

func TestMCPInitialize(t *testing.T) {
	fresh(t)
	a := rpc(t, ana, "initialize", Row{
		"protocolVersion": "2025-06-18", "capabilities": Row{}, "clientInfo": Row{"name": "contract-tests", "version": "1"},
	})
	status(t, a, 200)
	is(t, "server name", at(a.Body, "result", "serverInfo", "name"), "Kiko")
	is(t, "server version", at(a.Body, "result", "serverInfo", "version"), "14")
	contains(t, "instructions", at(a.Body, "result", "instructions"), "Grammar quizzes")
	if at(a.Body, "result", "capabilities", "tools") == nil {
		t.Error("no tools capability")
	}
}

func TestMCPToolList(t *testing.T) {
	fresh(t)
	a := rpc(t, ana, "tools/list", nil)
	status(t, a, 200)
	list, _ := at(a.Body, "result", "tools").([]any)
	names := []string{}
	var withCard []string
	for _, tool := range list {
		name := at(tool, "name").(string)
		names = append(names, name)
		if at(tool, "inputSchema", "type") != "object" {
			t.Errorf("%s: inputSchema is not an object schema", name)
		}
		if at(tool, "description") == nil {
			t.Errorf("%s: no description", name)
		}
		if at(tool, "_meta", "ui", "resourceUri") != nil {
			withCard = append(withCard, name)
			is(t, name+" openai template", at(tool, "_meta", "openai/outputTemplate"), at(tool, "_meta", "ui", "resourceUri"))
		}
	}
	sort.Strings(names)
	sort.Strings(withCard)
	is(t, "tools", names, allTools)
	is(t, "tools with a card", withCard, cardTools)
}

func TestMCPCardPage(t *testing.T) {
	fresh(t)
	a := rpc(t, ana, "tools/list", nil)
	var uri any
	for _, tool := range at(a.Body, "result", "tools").([]any) {
		if at(tool, "name") == "create_quiz_set" {
			uri = at(tool, "_meta", "ui", "resourceUri")
		}
	}
	page := rpc(t, ana, "resources/read", Row{"uri": uri})
	status(t, page, 200)
	is(t, "mime type", at(page.Body, "result", "contents", 0, "mimeType"), "text/html;profile=mcp-app")
	contains(t, "page", at(page.Body, "result", "contents", 0, "text"), `PAGE_VERSION = "14"`)
}

func TestMCPWhoAmIAndStudents(t *testing.T) {
	fresh(t)
	r := call(t, ana, "who_am_i", nil)
	is(t, "error", r.IsError, false)
	is(t, "username", at(r.Data, "username"), "ana")
	is(t, "tools version", at(r.Data, "tools_version"), "14")

	r = call(t, student, "list_classes", nil)
	is(t, "error", r.IsError, true)
	contains(t, "message", r.Text, "for teachers")
}

func TestMCPListsAreWrapped(t *testing.T) {
	fresh(t)
	// MCP answers are objects, so lists come wrapped (the web API sends the bare list).
	r := call(t, ana, "list_classes", nil)
	keys(t, "list_classes", r.Data, "classes")
	r = call(t, ana, "list_quiz_sets", nil)
	is(t, "list_quiz_sets", r.Data, Row{"quiz_sets": []any{}})
	r = call(t, ana, "list_tours", nil)
	is(t, "list_tours", r.Data, Row{"tours": []any{}})
	r = call(t, ana, "list_class_sets", Row{"class_id": nil})
	is(t, "list_class_sets", r.Data, Row{"class_sets": []any{}})
}

func TestMCPQuizWithCard(t *testing.T) {
	fresh(t)
	r := call(t, ana, "create_quiz_set", Row{"quiz_set": quizSet()})
	is(t, "error", r.IsError, false)
	id := at(r.Data, "id")
	is(t, "same shape as the web API", at(r.Data, "link"), TEST_APP_URL+"/quiz/"+id.(string))
	if at(r.Data, "card") != nil {
		t.Error("the text should carry the data alone, not the card")
	}
	card := at(r.Raw, "structuredContent", "card")
	is(t, "card version", at(card, "version"), "14")
	is(t, "card link", at(card, "link", "url"), at(r.Data, "link"))
	is(t, "card preview", at(card, "preview", "type"), "question")
	is(t, "structured data", at(r.Raw, "structuredContent", "id"), id)

	qid := at(r.Data, "quizzes", 0, "questions", 1, "id")
	changed := call(t, ana, "change_quiz_question", Row{"question_id": qid, "change": Row{"why": "He + likes."}})
	is(t, "card label", at(changed.Raw, "structuredContent", "card", "preview", "label"), "Changed: Quiz 1, question 2 · A1")

	// Refusals come back as tool errors with the same plain-English message.
	bad := quizSet()
	bad["quizzes"].([]any)[0].([]any)[0].(Row)["prompt"] = "She to school."
	r = call(t, ana, "create_quiz_set", Row{"quiz_set": bad})
	is(t, "error", r.IsError, true)
	contains(t, "message", r.Text, "___")

	r = call(t, bea, "get_quiz_set", Row{"set_id": id})
	is(t, "error", r.IsError, true)
	contains(t, "not yours", r.Text, "couldn't find")

	r = call(t, ana, "delete_quiz_set", Row{"set_id": id})
	is(t, "error", r.IsError, false)
}

func TestMCPTourWithCard(t *testing.T) {
	fresh(t)
	r := call(t, ana, "create_tour", Row{"tour": tour()})
	is(t, "error", r.IsError, false)
	is(t, "stop", at(r.Data, "stops", 0, "id"), "market-square")
	card := at(r.Raw, "structuredContent", "card")
	is(t, "preview", at(card, "preview", "type"), "route")
	is(t, "points", length(at(card, "preview", "points")), 1)
	is(t, "start", at(card, "preview", "start", "label"), "Cutty Sark")
}

func TestMCPWriting(t *testing.T) {
	fresh(t)
	world.SetAnthropicReply(feedback())
	r := call(t, ana, "mark_essay", Row{"text": essay, "level": "A2"})
	is(t, "error", r.IsError, false)
	is(t, "feedback", at(r.Data, "feedback"), feedback())

	r = call(t, ana, "save_marked_essays", Row{"marked_set": markedSet(markedEssay("Mai Tran"))})
	is(t, "error", r.IsError, false)
	id := at(r.Data, "id")
	is(t, "students", length(at(r.Data, "students")), 1)
	if at(r.Raw, "structuredContent", "card") == nil {
		t.Error("save_marked_essays should show a card")
	}

	r = call(t, ana, "add_marked_essays", Row{"set_id": id, "essays": []any{markedEssay("Arjun Patel")}})
	is(t, "students", length(at(r.Data, "students")), 2)

	r = call(t, ana, "get_marking_guide", nil)
	contains(t, "guide", at(r.Data, "guide"), "# How to mark")

	r = call(t, ana, "mark_essay", Row{"text": "Too short.", "level": "A1"})
	is(t, "error", r.IsError, true)
	contains(t, "message", r.Text, "too short")
}

func TestMCPTracesEveryCall(t *testing.T) {
	fresh(t)
	call(t, ana, "who_am_i", nil)
	// The trace is sent just after the answer, so give it a moment.
	found, spans := false, []Row(nil)
	for try := 0; try < 20 && !found; try++ {
		time.Sleep(100 * time.Millisecond)
		_, spans = world.Counts()
		for _, s := range spans {
			if at(s, "attrs", "langfuse.trace.name") == "who_am_i" && at(s, "attrs", "langfuse.user.id") == anaID {
				found = true
			}
		}
	}
	if !found {
		t.Errorf("no Langfuse trace for who_am_i in %d spans", len(spans))
	}
}
