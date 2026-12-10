package contract

// Marking writing: /marking-guide, /mark-essay and the class-set routes.

import (
	"fmt"
	"testing"
	"time"
)

func TestMarkingGuide(t *testing.T) {
	fresh(t)
	a := api(t, "GET", "/marking-guide", ana, nil)
	status(t, a, 200)
	keys(t, "guide", a.Body, "guide")
	contains(t, "guide text", at(a.Body, "guide"), "# How to mark")
}

func TestMarkEssay(t *testing.T) {
	fresh(t)
	world.SetAnthropicReply(feedback())
	a := api(t, "POST", "/mark-essay", ana, Row{"text": essay, "level": "A2", "task": "Email a friend"})
	status(t, a, 200)
	keys(t, "answer", a.Body, "feedback", "word_count", "model", "reused")
	is(t, "paid for", at(a.Body, "reused"), false)
	is(t, "feedback", at(a.Body, "feedback"), feedback())
	is(t, "word count", at(a.Body, "word_count"), 40)
	is(t, "model", at(a.Body, "model"), "claude-haiku-5-5")

	// One usage row with the tokens and the cost ($0.10/M in, $0.50/M out).
	usage := world.Table("mcp_usage")
	is(t, "usage rows", len(usage), 1)
	is(t, "tool", usage[0]["tool"], "mark_essay")
	is(t, "is change", usage[0]["is_change"], false)
	is(t, "tokens", []any{usage[0]["input_tokens"], usage[0]["output_tokens"]}, []int{2000, 1500})
	is(t, "cost", usage[0]["cost_usd"], 0.00095)
	calls, _ := world.Counts()
	is(t, "AI calls", calls, 1)
}

// The same essay with the same settings is never paid for twice; the result is kept
// per teacher, and given back even when today's AI budget is spent.
func TestMarkEssayKeepsItsResult(t *testing.T) {
	fresh(t)
	world.SetAnthropicReply(feedback())
	args := Row{"text": essay, "level": "A2", "task": "Email a friend"}
	status(t, api(t, "POST", "/mark-essay", ali, args), 200)

	world.Insert("mcp_usage", Row{"user_id": aliID, "tool": "mark_essay", "model": "claude-haiku-5-5", "cost_usd": 0.1, "created_at": time.Now().UTC().Format(time.RFC3339)})
	a := api(t, "POST", "/mark-essay", ali, args)
	status(t, a, 200)
	is(t, "reused", at(a.Body, "reused"), true)
	is(t, "same feedback", at(a.Body, "feedback"), feedback())
	is(t, "word count", at(a.Body, "word_count"), 40)
	calls, _ := world.Counts()
	is(t, "AI calls", calls, 1)
	is(t, "usage rows (1 paid + 1 inserted)", len(world.Table("mcp_usage")), 2)

	// Other settings, or another teacher: marked again.
	args["level"] = "B1"
	contains(t, "budget still counts", problem(t, api(t, "POST", "/mark-essay", ali, args), "ai_limit"), "budget")
	args["level"] = "A2"
	a = api(t, "POST", "/mark-essay", ana, args)
	is(t, "another teacher pays", at(a.Body, "reused"), false)
	calls, _ = world.Counts()
	is(t, "AI calls", calls, 2)

	r := call(t, ana, "mark_essay", args)
	is(t, "mcp reused", at(r.Data, "reused"), true)
}

func TestMarkEssayRefusals(t *testing.T) {
	fresh(t)
	world.SetAnthropicReply(feedback())

	// Too short: refused before any AI is spent.
	a := api(t, "POST", "/mark-essay", ana, Row{"text": "Hello my name is Mai.", "level": "A1"})
	is(t, "too short", problem(t, a, "rule_broken"), "The essay is too short to mark (5 words; at least 20).")

	// A level that doesn't exist.
	a = api(t, "POST", "/mark-essay", ana, Row{"text": essay, "level": "Z9"})
	status(t, a, 422)

	// Today's AI budget already spent (guest teacher: $0.10).
	world.Insert("mcp_usage", Row{"user_id": aliID, "tool": "mark_essay", "model": "claude-haiku-5-5", "cost_usd": 0.1, "created_at": time.Now().UTC().Format(time.RFC3339)})
	a = api(t, "POST", "/mark-essay", ali, Row{"text": essay, "level": "A2"})
	contains(t, "budget", problem(t, a, "ai_limit"), "budget")
	if a.Header.Get("Retry-After") == "" {
		t.Error("no Retry-After header")
	}
	calls, _ := world.Counts()
	is(t, "AI calls", calls, 0)
}

func TestMarkEssayAIDown(t *testing.T) {
	fresh(t) // no reply set: the pretend AI answers "overloaded"
	a := api(t, "POST", "/mark-essay", ana, Row{"text": essay, "level": "A2"})
	// The AI being down is the server's problem, not the teacher's: 503.
	contains(t, "message", problem(t, a, "upstream_down"), "AI marker")
	// The failed call is still counted, so retries can't run up a bill.
	is(t, "usage rows", len(world.Table("mcp_usage")), 1)
}

func TestSaveMarkedEssays(t *testing.T) {
	fresh(t)
	a := api(t, "POST", "/class-sets", ana, markedSet(markedEssay("Mai  Tran")))
	status(t, a, 201)
	keys(t, "class set", a.Body, "id", "title", "class_id", "class_name", "course", "level", "task", "grammar_focus", "created_at", "students", "link")
	id := at(a.Body, "id").(string)
	is(t, "title", at(a.Body, "title"), "Email to a friend")
	is(t, "class name", at(a.Body, "class_name"), "2A")
	is(t, "course", at(a.Body, "course"), "general")
	is(t, "link", at(a.Body, "link"), TEST_APP_URL+"/class-sets/"+id)
	is(t, "students", at(a.Body, "students"), []any{Row{
		"student_name": "Mai Tran", "status": "done", "level": "A2",
		"area_levels": Row{"Content": "A2", "Organisation": "A2", "Grammar": "A2", "Vocabulary": "A2"},
		"summary":     "A nice email.", "corrections": 1, "marked_by": "assistant",
	}})

	// The page is saved the way a scan-and-mark front end saves one.
	pages := world.Table("class_set_pages")
	is(t, "pages", len(pages), 1)
	p := pages[0]
	is(t, "page number", p["page_number"], 1)
	is(t, "student key", p["student_key"], "mai tran")
	is(t, "photo path", p["photo_path"], "")
	is(t, "reading checked", p["reading_checked"], true)
	is(t, "transcript", p["transcript"], essay)
	is(t, "sheet legibility", at(p, "sheet", "legibility"), "typed")
	is(t, "sheet class", at(p, "sheet", "class_name"), "2A")
	is(t, "set page count", world.Table("class_sets")[0]["page_count"], 1)
	is(t, "one change counted", len(world.Table("mcp_usage")), 1)
}

func TestSaveMarkedEssaysRefusals(t *testing.T) {
	fresh(t)
	// A correction whose "original" isn't in the text.
	bad := markedEssay("Tom")
	bad["feedback"].(Row)["corrections"] = []any{Row{"original": "I goes", "corrected": "I went", "explanation": "x", "type": "grammar"}}
	a := api(t, "POST", "/class-sets", ana, markedSet(bad))
	status(t, a, 422)
	is(t, "message", at(a.Body, "detail"), `Tom: these corrections aren't copied exactly from the text: "I goes". Copy the 'original' character for character.`)
	is(t, "nothing saved", len(world.Table("class_sets")), 0)

	// The four areas out of order.
	wrongOrder := markedEssay("Tom")
	c := wrongOrder["feedback"].(Row)["criteria"].([]any)
	c[0], c[1] = c[1], c[0]
	a = api(t, "POST", "/class-sets", ana, markedSet(wrongOrder))
	status(t, a, 422)

	// No essays.
	a = api(t, "POST", "/class-sets", ana, markedSet())
	status(t, a, 422)
	// The wording of a schema problem depends on the checker (Zod, a Go JSON Schema library ...);
	// the contract is: one problem, and it names the field.
	is(t, "problems", length(at(a.Body, "problems")), 1)
	contains(t, "problem names the field", at(a.Body, "problems", 0), "essays")

	// An IELTS class.
	world.Insert("classes", Row{"id": CLASS_IELTS, "created_by": anaID, "name": "IELTS", "course": "ielts", "target_level": "B2", "target_band": 6.5})
	set := markedSet(markedEssay("Mai"))
	set["class_id"] = CLASS_IELTS
	a = api(t, "POST", "/class-sets", ana, set)
	contains(t, "ielts", problem(t, a, "not_supported_yet"), "IELTS")

	// Someone else's class.
	a = api(t, "POST", "/class-sets", bea, markedSet(markedEssay("Mai")))
	status(t, a, 404)
}

func TestClassSetsReadAndAdd(t *testing.T) {
	fresh(t)
	made := api(t, "POST", "/class-sets", ana, markedSet(markedEssay("Mai Tran")))
	status(t, made, 201)
	id := at(made.Body, "id").(string)

	// Who marked it: mark_essay's result is saved as the school marker's.
	byMarker := markedEssay("Arjun Patel")
	byMarker["marked_by"] = "school_marker"
	a := api(t, "POST", "/class-sets/"+id+"/essays", ana, []any{byMarker})
	status(t, a, 200)
	is(t, "students", length(at(a.Body, "students")), 2)
	is(t, "marked by", []any{at(a.Body, "students", 0, "marked_by"), at(a.Body, "students", 1, "marked_by")}, []string{"assistant", "school_marker"})
	byMarker["marked_by"] = "someone"
	status(t, api(t, "POST", "/class-sets/"+id+"/essays", ana, []any{byMarker}), 422)
	is(t, "second student", at(a.Body, "students", 1, "student_name"), "Arjun Patel")
	is(t, "page numbers", []any{world.Table("class_set_pages")[0]["page_number"], world.Table("class_set_pages")[1]["page_number"]}, []int{1, 2})
	is(t, "page count", world.Table("class_sets")[0]["page_count"], 2)

	list := api(t, "GET", "/class-sets", ana, nil)
	status(t, list, 200)
	is(t, "sets", length(list.Body), 1)
	keys(t, "list item", at(list.Body, 0), "id", "title", "class_id", "class_name", "course", "level", "task", "page_count", "created_at", "link")
	is(t, "page count", at(list.Body, 0, "page_count"), 2)

	filtered := api(t, "GET", "/class-sets?class_id="+OTHER_CLASS, ana, nil)
	status(t, filtered, 200)
	is(t, "other class", filtered.Body, []any{})

	got := api(t, "GET", "/class-sets/"+id, ana, nil)
	status(t, got, 200)
	is(t, "same set", at(got.Body, "students"), at(a.Body, "students"))

	// Row-level security: another teacher sees "not found".
	other := api(t, "GET", "/class-sets/"+id, bea, nil)
	status(t, other, 404)
	is(t, "not found", at(other.Body, "detail"), "I couldn't find that class set in your account.")

	a = api(t, "POST", "/class-sets/"+id+"/essays", ana, []any{})
	status(t, a, 422)
}

// An AI call is a GENERATION in Langfuse: a child of the call's trace, with model and tokens.
func TestMarkEssayTrace(t *testing.T) {
	fresh(t)
	world.SetAnthropicReply(feedback())
	status(t, api(t, "POST", "/mark-essay", ana, Row{"text": essay, "level": "A2"}), 200)
	var root, generation Row
	for try := 0; try < 20 && (root == nil || generation == nil); try++ {
		time.Sleep(100 * time.Millisecond)
		_, spans := world.Counts()
		for _, s := range spans {
			if at(s, "attrs", "langfuse.trace.name") != "mark_essay" || at(s, "attrs", "langfuse.user.id") != anaID {
				continue
			}
			switch at(s, "attrs", "langfuse.observation.type") {
			case "span":
				root = s
			case "generation":
				generation = s
			}
		}
	}
	if root == nil || generation == nil {
		t.Fatalf("no trace + generation for mark_essay (trace %v, generation %v)", root != nil, generation != nil)
	}
	is(t, "same trace", at(generation, "traceId"), at(root, "traceId"))
	is(t, "child of the call", at(generation, "parentSpanId"), at(root, "spanId"))
	is(t, "model", at(generation, "attrs", "langfuse.observation.model.name"), "claude-haiku-5-5")
	contains(t, "tokens", fmt.Sprint(at(generation, "attrs", "langfuse.observation.usage_details")), "input")
}
