package contract

// Grammar quiz sets and their questions.

import (
	"testing"
	"time"
)

func TestQuizSetLifeCycle(t *testing.T) {
	fresh(t)
	made := api(t, "POST", "/quiz-sets", ana, quizSet())
	status(t, made, 201)
	keys(t, "quiz set", made.Body, "id", "name", "levels", "grammar", "quiz_count", "class_id", "created_at", "quizzes", "link")
	id := at(made.Body, "id").(string)
	is(t, "levels", at(made.Body, "levels"), []string{"A1"})
	is(t, "quiz count", at(made.Body, "quiz_count"), 1)
	is(t, "link", at(made.Body, "link"), TEST_APP_URL+"/quiz/"+id)
	is(t, "quiz 1", at(made.Body, "quizzes", 0, "quiz"), 1)
	q := at(made.Body, "quizzes", 0, "questions", 0)
	keys(t, "question", q, "id", "quiz", "position", "level", "kind", "prompt", "options", "answer", "why")
	is(t, "position", at(made.Body, "quizzes", 0, "questions", 1, "position"), 2)
	is(t, "default why", at(made.Body, "quizzes", 0, "questions", 1, "why"), "")

	list := api(t, "GET", "/quiz-sets", ana, nil)
	status(t, list, 200)
	keys(t, "list item", at(list.Body, 0), "id", "name", "levels", "quiz_count", "class_id", "created_at", "question_count", "link")
	is(t, "question count", at(list.Body, 0, "question_count"), 2)

	// Add a second quiz (quiz number = count + 1).
	added := api(t, "POST", "/quiz-sets/"+id+"/quizzes/2/questions", ana, []any{
		Row{"level": "A1", "kind": "find-mistake", "prompt": "They goes home.", "options": []string{"They", "goes", "home"}, "answer": 1},
	})
	status(t, added, 200)
	is(t, "quiz count", at(added.Body, "quiz_count"), 2)
	is(t, "quiz 2 questions", length(at(added.Body, "quizzes", 1, "questions")), 1)

	// Change a question: the whole question must still make sense.
	qid := at(made.Body, "quizzes", 0, "questions", 1, "id").(string)
	changed := api(t, "PATCH", "/questions/"+qid, ana, Row{"why": "He + likes."})
	status(t, changed, 200)
	is(t, "why", at(changed.Body, "why"), "He + likes.")
	is(t, "set id", at(changed.Body, "set_id"), id)
	is(t, "link", at(changed.Body, "link"), TEST_APP_URL+"/quiz/"+id)
	broken := api(t, "PATCH", "/questions/"+qid, ana, Row{"answer": 3})
	contains(t, "broken", problem(t, broken, "rule_broken"), "That change would break the question")

	// A level the set doesn't have is refused.
	contains(t, "level", problem(t, api(t, "PATCH", "/questions/"+qid, ana, Row{"level": "B1"}), "rule_broken"), "this set only has A1")

	// Removing a question answers with the whole set.
	removed := api(t, "DELETE", "/questions/"+qid, ana, nil)
	status(t, removed, 200)
	is(t, "set id", at(removed.Body, "id"), id)
	is(t, "one question left in quiz 1", length(at(removed.Body, "quizzes", 0, "questions")), 1)
	is(t, "link", at(removed.Body, "link"), TEST_APP_URL+"/quiz/"+id)

	// Another teacher can't see or delete it.
	status(t, api(t, "GET", "/quiz-sets/"+id, bea, nil), 404)
	status(t, api(t, "DELETE", "/quiz-sets/"+id, bea, nil), 404)

	status(t, api(t, "DELETE", "/quiz-sets/"+id, ana, nil), 204)
	status(t, api(t, "GET", "/quiz-sets/"+id, ana, nil), 404)

	var tools []any
	for _, u := range world.Table("mcp_usage") {
		tools = append(tools, u["tool"])
	}
	// A change is counted BEFORE it is saved, so refused changes count too: the broken
	// change and Bea's delete of a set that isn't hers.
	is(t, "changes counted", tools, []string{"create_quiz_set", "add_quiz_questions", "change_quiz_question", "change_quiz_question",
		"change_quiz_question", "remove_quiz_question", "delete_quiz_set", "delete_quiz_set"})
}

// update_quiz_set: name, grammar (and so levels) and class; only what is sent changes.
func TestUpdateQuizSet(t *testing.T) {
	fresh(t)
	id := at(api(t, "POST", "/quiz-sets", ana, quizSet()).Body, "id").(string)

	a := api(t, "PATCH", "/quiz-sets/"+id, ana, Row{"name": "  Week 2  ", "class_id": CLASS_2A})
	status(t, a, 200)
	is(t, "name", at(a.Body, "name"), "Week 2")
	is(t, "class", at(a.Body, "class_id"), CLASS_2A)
	is(t, "levels kept", at(a.Body, "levels"), []string{"A1"})
	is(t, "questions kept", length(at(a.Body, "quizzes", 0, "questions")), 2)

	// New grammar: its levels become the set's levels.
	a = api(t, "PATCH", "/quiz-sets/"+id, ana, Row{"grammar": Row{"A1": "present simple", "A2": "past simple"}})
	status(t, a, 200)
	is(t, "levels", at(a.Body, "levels"), []string{"A1", "A2"})
	is(t, "class kept", at(a.Body, "class_id"), CLASS_2A)

	// A level questions still use can't go.
	contains(t, "level in use", problem(t, api(t, "PATCH", "/quiz-sets/"+id, ana, Row{"grammar": Row{"A2": "past simple"}}), "rule_broken"), "Some questions are for A1")

	// null takes it out of its class.
	a = api(t, "PATCH", "/quiz-sets/"+id, ana, Row{"class_id": nil})
	status(t, a, 200)
	is(t, "no class", at(a.Body, "class_id"), nil)

	problem(t, api(t, "PATCH", "/quiz-sets/"+id, ana, Row{}), "invalid_body")
	problem(t, api(t, "PATCH", "/quiz-sets/"+id, bea, Row{"name": "Mine now"}), "not_found")

	// The same through MCP, with a card.
	r := call(t, ana, "update_quiz_set", Row{"set_id": id, "change": Row{"name": "Week 3"}})
	is(t, "error", r.IsError, false)
	is(t, "name", at(r.Data, "name"), "Week 3")
}

func TestQuizQuestionRules(t *testing.T) {
	fresh(t)
	cases := map[string]func(q Row){
		"choose needs ___":         func(q Row) { q["prompt"] = "She to school." },
		"answer past the options":  func(q Row) { q["answer"] = 3 },
		"two options the same":     func(q Row) { q["options"] = []string{"go", "Go", "going"} },
		"right-wrong option names": func(q Row) { q["kind"] = "right-wrong"; q["options"] = []string{"Yes", "No"}; q["answer"] = 0 },
		"find-mistake not copied":  func(q Row) { q["kind"] = "find-mistake"; q["options"] = []string{"She", "walks"} },
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			set := quizSet()
			spoil(set["quizzes"].([]any)[0].([]any)[0].(Row))
			a := api(t, "POST", "/quiz-sets", ana, set)
			status(t, a, 422)
		})
	}
	// A question for a level the set has no grammar for.
	set := quizSet()
	set["quizzes"].([]any)[0].([]any)[0].(Row)["level"] = "B1"
	a := api(t, "POST", "/quiz-sets", ana, set)
	is(t, "level", problem(t, a, "rule_broken"), "Some questions are for B1, but this set only has A1.")
	is(t, "nothing saved", len(world.Table("quiz_sets")), 0)
}

func TestDailyChangeLimit(t *testing.T) {
	fresh(t)
	today := time.Now().UTC().Format(time.RFC3339)
	for i := 0; i < 100; i++ { // guest teacher: 100 changes a day
		world.Insert("mcp_usage", Row{"user_id": eveID, "tool": "create_quiz_set", "is_change": true, "created_at": today})
	}
	a := api(t, "POST", "/quiz-sets", eve, quizSet())
	contains(t, "limit", problem(t, a, "daily_limit"), "limit of 100 changes")
	if a.Header.Get("Retry-After") == "" {
		t.Error("no Retry-After header")
	}
	// Nothing half-saved, and no extra usage row (the check, the save and the row are one transaction).
	is(t, "no set", len(world.Table("quiz_sets")), 0)
	is(t, "usage rows", len(world.Table("mcp_usage")), 100)
	// A single-write change is refused the same way.
	problem(t, api(t, "POST", "/tours", eve, tour()), "daily_limit")
	is(t, "no tour", len(world.Table("tours")), 0)
	// Reading still works.
	status(t, api(t, "GET", "/quiz-sets", eve, nil), 200)
}
