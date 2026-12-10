package contract

// Question sets: a teacher's own speaking questions with follow-ups, shared with a link and
// copied. These run only against the real database (KIKO_DB=real, CI job real-database): what
// they check is mostly the row-level security and the database functions, which the pretend
// database can't stand in for.

import (
	"strings"
	"testing"
)

func questionSet() Row {
	return Row{
		"name": "First lesson", "purpose": "Getting to know a new group", "levels": []string{"A2", "B1"},
		"questions": []Row{
			{"text": "What do you do at the weekend?", "follow_ups": []string{"Who with?", "Why do you like it?", ""}},
			{"text": "Where did you grow up?"},
		},
	}
}

func TestQuestionSetLifeCycle(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	made := api(t, "POST", "/question-sets", ana, questionSet())
	status(t, made, 201)
	id := at(made.Body, "id").(string)
	is(t, "kind", at(made.Body, "kind"), "mine")
	is(t, "link", at(made.Body, "link"), TEST_APP_URL+"/question-sets/"+id)
	is(t, "private", at(made.Body, "sharing"), "private")
	is(t, "no share link yet", at(made.Body, "share_link"), nil)
	is(t, "questions", length(at(made.Body, "questions")), 2)
	is(t, "empty follow-ups dropped", at(made.Body, "questions", 0, "follow_ups"), []any{"Who with?", "Why do you like it?"})
	is(t, "no follow-ups", at(made.Body, "questions", 1, "follow_ups"), []any{})

	// CSV import: Excel's byte-order mark and a header row, a quoted comma, a level.
	csv := "\uFEFFquestion,follow_up_1,follow_up_2,follow_up_3,level\n" +
		"\"If you could live anywhere, where?\",Why there?,,,b1\n\nWhat's your favourite food?\n"
	added := api(t, "POST", "/question-sets/"+id+"/questions", ana, Row{"csv": csv})
	status(t, added, 200)
	is(t, "questions", length(at(added.Body, "questions")), 4)
	is(t, "quoted comma kept", at(added.Body, "questions", 2, "text"), "If you could live anywhere, where?")
	is(t, "level upper-cased", at(added.Body, "questions", 2, "level"), "B1")
	is(t, "positions continue", at(added.Body, "questions", 3, "position"), 4)

	list := api(t, "GET", "/question-sets", ana, nil)
	status(t, list, 200)
	is(t, "sets", length(at(list.Body, "question_sets")), 1)
	is(t, "question count", at(list.Body, "question_sets", 0, "question_count"), 4)

	qid := at(added.Body, "questions", 1, "id").(string)
	changed := api(t, "PATCH", "/set-questions/"+qid, ana, Row{"follow_ups": []string{"What was it like?"}, "level": "A2"})
	status(t, changed, 200)
	is(t, "follow-ups replaced", at(changed.Body, "questions", 1, "follow_ups"), []any{"What was it like?"})
	is(t, "level", at(changed.Body, "questions", 1, "level"), "A2")

	renamed := api(t, "PATCH", "/question-sets/"+id, ana, Row{"name": "  Week 1  ", "levels": []string{}})
	status(t, renamed, 200)
	is(t, "name trimmed", at(renamed.Body, "name"), "Week 1")
	is(t, "any level", at(renamed.Body, "levels"), []any{})

	export := api(t, "GET", "/question-sets/"+id+"/export", ana, nil)
	status(t, export, 200)
	contains(t, "content type", export.Header.Get("Content-Type"), "text/csv")
	contains(t, "file name", export.Header.Get("Content-Disposition"), `filename="week-1.csv"`)
	text, _ := export.Body.(string)
	lines := strings.Split(strings.TrimSpace(text), "\n")
	is(t, "header + 4 rows", len(lines), 5)
	is(t, "header", strings.TrimSpace(lines[0]), "question,follow_up_1,follow_up_2,follow_up_3,level")
	is(t, "a row", strings.TrimSpace(lines[2]), "Where did you grow up?,What was it like?,,,A2")

	// The JSON export (get_question_set's answer) goes back in as a new set, unchanged.
	again := api(t, "POST", "/question-sets", ana, api(t, "GET", "/question-sets/"+id, ana, nil).Body)
	status(t, again, 201)
	is(t, "same questions", length(at(again.Body, "questions")), 4)
	is(t, "same follow-ups", at(again.Body, "questions", 0, "follow_ups"), []any{"Who with?", "Why do you like it?"})

	removed := api(t, "DELETE", "/set-questions/"+qid, ana, nil)
	status(t, removed, 200)
	is(t, "questions left", length(at(removed.Body, "questions")), 3)

	status(t, api(t, "DELETE", "/question-sets/"+id, ana, nil), 204)
	status(t, api(t, "GET", "/question-sets/"+id, ana, nil), 404)
}

func TestQuestionSetsArePrivate(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	made := api(t, "POST", "/question-sets", ana, questionSet())
	id := at(made.Body, "id").(string)
	qid := at(made.Body, "questions", 0, "id").(string)

	is(t, "Bea sees none", length(at(api(t, "GET", "/question-sets", bea, nil).Body, "question_sets")), 0)
	problem(t, api(t, "GET", "/question-sets/"+id, bea, nil), "not_found")
	problem(t, api(t, "POST", "/question-sets/"+id+"/questions", bea, Row{"questions": []Row{{"text": "Mine now?"}}}), "not_found")
	problem(t, api(t, "PATCH", "/set-questions/"+qid, bea, Row{"text": "Changed"}), "not_found")
	problem(t, api(t, "PATCH", "/question-sets/"+id, bea, Row{"name": "Mine"}), "not_found")
	problem(t, api(t, "PUT", "/question-sets/"+id+"/sharing", bea, Row{"sharing": "link"}), "not_found")
	problem(t, api(t, "DELETE", "/question-sets/"+id, bea, nil), "not_found")
	problem(t, api(t, "GET", "/question-sets", student, nil), "teachers_only")

	// Ana's set is as she left it.
	is(t, "unchanged", at(api(t, "GET", "/question-sets/"+id, ana, nil).Body, "questions", 0, "text"), "What do you do at the weekend?")
}

func TestQuestionSetSharing(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	made := api(t, "POST", "/question-sets", ana, questionSet())
	id := at(made.Body, "id").(string)

	shared := api(t, "PUT", "/question-sets/"+id+"/sharing", ana, Row{"sharing": "link"})
	status(t, shared, 200)
	code, _ := at(shared.Body, "share_code").(string)
	is(t, "an 8-letter code", len(code), 8)
	is(t, "share link", at(shared.Body, "share_link"), TEST_APP_URL+"/question-sets/shared/"+code)
	is(t, "a link share isn't listed for others", length(at(api(t, "GET", "/question-sets", bea, nil).Body, "question_sets")), 0)

	copied := api(t, "POST", "/question-sets/copies", bea, Row{"share_code": strings.ToLower(code)})
	status(t, copied, 201)
	copyID := at(copied.Body, "id").(string)
	is(t, "kind", at(copied.Body, "kind"), "copied")
	is(t, "names the original", at(copied.Body, "copied_from_name"), "First lesson")
	is(t, "and who made it", at(copied.Body, "copied_from_owner"), "Ana")
	is(t, "the copy is private", at(copied.Body, "sharing"), "private")
	is(t, "same questions", length(at(copied.Body, "questions")), 2)

	// Changing the copy never changes the original.
	cq := at(copied.Body, "questions", 0, "id").(string)
	status(t, api(t, "PATCH", "/set-questions/"+cq, bea, Row{"text": "What did you do last weekend?"}), 200)
	is(t, "original unchanged", at(api(t, "GET", "/question-sets/"+id, ana, nil).Body, "questions", 0, "text"), "What do you do at the weekend?")
	is(t, "Bea's list", at(api(t, "GET", "/question-sets?kind=copied", bea, nil).Body, "question_sets", 0, "id"), copyID)

	// Private again: the link stops working, the copy stays.
	status(t, api(t, "PUT", "/question-sets/"+id+"/sharing", ana, Row{"sharing": "private"}), 200)
	problem(t, api(t, "POST", "/question-sets/copies", eve, Row{"share_code": code}), "not_found")
	status(t, api(t, "GET", "/question-sets/"+copyID, bea, nil), 200)
	// Shared again: the same link.
	again := api(t, "PUT", "/question-sets/"+id+"/sharing", ana, Row{"sharing": "link"})
	is(t, "same code", at(again.Body, "share_code"), code)

	// Only an admin makes a set public; then every teacher sees it as a pick.
	contains(t, "public", problem(t, api(t, "PUT", "/question-sets/"+id+"/sharing", ana, Row{"sharing": "public"}), "not_allowed"), "Only an admin")
	admin := "tok-admin-kiko-" + anaID[:8]
	picked := api(t, "POST", "/question-sets", admin, Row{"name": "Ice-breakers", "questions": []Row{{"text": "What's your name?"}}})
	pickID := at(picked.Body, "id").(string)
	status(t, api(t, "PUT", "/question-sets/"+pickID+"/sharing", admin, Row{"sharing": "public"}), 200)
	picks := api(t, "GET", "/question-sets?kind=pick", bea, nil)
	is(t, "Bea sees the pick", length(at(picks.Body, "question_sets")), 1)
	is(t, "kind", at(picks.Body, "question_sets", 0, "kind"), "pick")
	is(t, "not its owner's id", at(picks.Body, "question_sets", 0, "owner_id"), nil)
	is(t, "and can open it", at(api(t, "GET", "/question-sets/"+pickID, bea, nil).Body, "questions", 0, "text"), "What's your name?")
	problem(t, api(t, "PATCH", "/question-sets/"+pickID, bea, Row{"name": "Mine"}), "not_found")
}

func TestQuestionSetRules(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	tooMany := questionSet()
	tooMany["questions"] = []Row{{"text": "Why?", "follow_ups": []string{"a", "b", "c", "d"}}}
	problem(t, api(t, "POST", "/question-sets", ana, tooMany), "invalid_body")

	both := questionSet()
	both["csv"] = "What's new?"
	contains(t, "list or csv", strings.Join(stringsOf(at(problemBody(t, api(t, "POST", "/question-sets", ana, both)), "problems")), " "), "not both")

	badLevel := questionSet()
	badLevel["csv"], badLevel["questions"] = "What's new?,,,,Z9", nil
	problem(t, api(t, "POST", "/question-sets", ana, badLevel), "invalid_body")

	made := api(t, "POST", "/question-sets", ana, questionSet())
	id := at(made.Body, "id").(string)
	rows := []string{}
	for range 199 {
		rows = append(rows, "One more question?")
	}
	full := api(t, "POST", "/question-sets/"+id+"/questions", ana, Row{"csv": strings.Join(rows, "\n")})
	contains(t, "200 at most", problem(t, full, "too_many_items"), "200")
	is(t, "nothing added", length(at(api(t, "GET", "/question-sets/"+id, ana, nil).Body, "questions")), 2)
}

func TestQuestionSetTools(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	r := call(t, ana, "create_question_set", Row{"question_set": questionSet()})
	if r.IsError {
		t.Fatalf("create_question_set: %s", r.Text)
	}
	id := at(r.Data, "id").(string)
	card := at(r.Raw, "structuredContent", "card")
	is(t, "card badge", at(card, "badge"), "Question set")
	is(t, "card items", length(at(card, "items")), 2)
	is(t, "card detail", at(card, "items", 1, "detail"), "general follow-ups")

	r = call(t, ana, "share_question_set", Row{"set_id": id, "sharing": "link"})
	code := at(r.Data, "share_code").(string)
	r = call(t, bea, "copy_question_set", Row{"share_code": code})
	is(t, "copied", at(r.Data, "kind"), "copied")
	r = call(t, bea, "list_question_sets", Row{})
	is(t, "Bea's sets", length(at(r.Data, "question_sets")), 1)
	r = call(t, bea, "delete_question_set", Row{"set_id": id})
	is(t, "not Bea's to delete", r.IsError, true)
}

// problemBody: an error answer's body (any code).
func problemBody(t *testing.T, a Answer) any {
	t.Helper()
	if a.Status < 400 {
		t.Fatalf("expected an error, got %d %s", a.Status, show(a.Body))
	}
	return a.Body
}

func stringsOf(v any) []string {
	list, _ := v.([]any)
	out := []string{}
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}
