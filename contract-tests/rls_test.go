package contract

// Row-level security, tested straight against the database (PostgREST), not through the server:
// what anyone could try with the publishable key or their own sign-in token. Ana makes one of
// everything; then another teacher (Bea), a switched-off teacher (Kim), a signed-in person who is
// not a teacher (Pat) and someone with no sign-in at all try to read, change and delete it.

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
)

// anasThings: one of everything, made by Ana. The values are ids that must never show up for
// anyone else, by table and the column to find them with.
type anasThings struct {
	ids    []string                  // every id of Ana's that others must not see
	byRow  map[string][2]string      // table → column, value that finds Ana's row
	change map[string]map[string]any // table → a harmless change to try
}

func makeAnasThings(t *testing.T) anasThings {
	t.Helper()
	set := api(t, "POST", "/quiz-sets", ana, quizSet())
	status(t, set, 201)
	setID := at(set.Body, "id").(string)
	tr := api(t, "POST", "/tours", ana, tour())
	status(t, tr, 201)
	tourID := at(tr.Body, "id").(string)
	cs := api(t, "POST", "/class-sets", ana, markedSet(markedEssay("Mai Tran")))
	status(t, cs, 201)
	classSetID := at(cs.Body, "id").(string)
	qs := api(t, "POST", "/question-sets", ana, questionSet())
	status(t, qs, 201)
	qsID := at(qs.Body, "id").(string)
	game := api(t, "POST", "/games", ana, Row{"kind": "quiz", "quiz_set_id": setID, "quiz": 1})
	status(t, game, 201)
	code := at(game.Body, "code").(string)
	newBrowser(t).page("POST", "/play/quiz/"+code+"/join", url.Values{"name": {"Mai"}})
	rt := api(t, "POST", "/reading-texts", ana, readingText())
	status(t, rt, 201)
	readingID := at(rt.Body, "id").(string)
	// Lesson plans have no tools yet: Ana makes one straight in the database, as the app does.
	plan := straight(t, "POST", "lesson_plans", ana, Row{"name": "Ana's Tuesday"})
	if plan.Status != 201 || length(plan.Body) != 1 {
		t.Fatalf("Ana can't add her own lesson plan: %d %s", plan.Status, show(plan.Body))
	}
	planID := at(plan.Body, 0, "id").(string)
	step := straight(t, "POST", "lesson_plan_steps", ana, Row{"plan_id": planID, "kind": "quiz", "summary": "Ana's quiz step"})
	if step.Status != 201 {
		t.Fatalf("Ana can't add a step to her own plan: %d %s", step.Status, show(step.Body))
	}

	return anasThings{
		ids: []string{anaID, setID, tourID, classSetID, qsID, CLASS_2A, code, "Mai Tran", "She ___ to school.",
			readingID, "The lost suitcase", planID, "Ana's Tuesday", "Ana's quiz step"},
		byRow: map[string][2]string{
			"quiz_sets": {"id", setID}, "quiz_questions": {"set_id", setID}, "tours": {"id", tourID},
			"classes": {"id", CLASS_2A}, "class_sets": {"id", classSetID}, "class_set_pages": {"set_id", classSetID},
			"question_sets": {"id", qsID}, "set_questions": {"set_id", qsID}, "games": {"code", code},
			"teachers": {"user_id", anaID}, "mcp_usage": {"user_id", anaID},
			"reading_texts": {"id", readingID}, "lesson_plans": {"id", planID}, "lesson_plan_steps": {"plan_id", planID},
		},
		change: map[string]map[string]any{
			"quiz_sets": {"name": "Taken over"}, "quiz_questions": {"prompt": "Taken over ___."}, "tours": {"title": "Taken over"},
			"classes": {"name": "Taken over"}, "class_sets": {"title": "Taken over"}, "class_set_pages": {"student_name": "Taken over"},
			"question_sets": {"name": "Taken over"}, "set_questions": {"text": "Taken over?"}, "games": {"locked": true},
			"teachers": {"display_name": "Taken over"}, "mcp_usage": {"tool": "taken_over"},
			"reading_texts": {"title": "Taken over"}, "lesson_plans": {"name": "Taken over"}, "lesson_plan_steps": {"summary": "Taken over"},
		},
	}
}

// RLS_TABLES: every table, for "who can read it".
var RLS_TABLES = []string{
	"teachers", "organizations", "server_settings", "classes", "class_students", "class_sets", "class_set_pages",
	"quiz_sets", "quiz_questions", "tours", "mcp_usage", "response_cache", "question_sets", "set_questions",
	"games", "players", "quiz_answers", "tour_visits", "tour_answers", "reading_texts", "lesson_plans", "lesson_plan_steps",
}

func TestNobodyElseReadsATeachersThings(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	things := makeAnasThings(t)
	// The control: straight to the database, Ana reads her own things.
	for table, find := range things.byRow {
		a := straight(t, "GET", table+"?select=*&"+find[0]+"=eq."+url.QueryEscape(find[1]), ana, nil)
		if a.Status != 200 || length(a.Body) == 0 {
			t.Errorf("Ana can't read her own %s straight from the database: %d %s", table, a.Status, show(a.Body))
		}
	}
	for who, token := range map[string]string{"another teacher": bea, "a switched-off teacher": student, "not a teacher": nobody, "no sign-in": ""} {
		for _, table := range RLS_TABLES {
			a := straight(t, "GET", table+"?select=*", token, nil)
			if a.Status >= 400 {
				continue // not allowed to read the table at all: fine
			}
			text := show(a.Body)
			for _, id := range things.ids {
				if strings.Contains(text, id) {
					t.Errorf("%s reads Ana's %q in %s", who, id, table)
				}
			}
		}
	}
}

func TestNobodyElseChangesATeachersThings(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	things := makeAnasThings(t)
	// The control: Ana can change her own quiz set this way.
	if a := straight(t, "PATCH", "quiz_sets?id=eq."+things.byRow["quiz_sets"][1], ana, Row{"name": "Week of 30 Nov"}); a.Status != 200 || length(a.Body) != 1 {
		t.Fatalf("Ana can't change her own quiz set straight in the database: %d %s", a.Status, show(a.Body))
	}
	for who, token := range map[string]string{"another teacher": bea, "a switched-off teacher": student, "not a teacher": nobody, "no sign-in": ""} {
		for table, find := range things.byRow {
			filter := table + "?" + find[0] + "=eq." + url.QueryEscape(find[1])
			if a := straight(t, "PATCH", filter, token, things.change[table]); a.Status < 400 && length(a.Body) > 0 {
				t.Errorf("%s changed Ana's %s: %s", who, table, show(a.Body))
			}
			if a := straight(t, "DELETE", filter, token, nil); a.Status < 400 && length(a.Body) > 0 {
				t.Errorf("%s deleted Ana's %s: %s", who, table, show(a.Body))
			}
		}
	}
	// Ana's things are all still there and unchanged.
	for table, find := range things.byRow {
		got := world.db.Table(table)
		found := false
		for _, row := range got {
			if fmt.Sprint(row[find[0]]) == find[1] {
				found = true
				if strings.Contains(show(row), "Taken over") || strings.Contains(show(row), "taken_over") {
					t.Errorf("Ana's %s was changed: %s", table, show(row))
				}
			}
		}
		if !found {
			t.Errorf("Ana's %s row is gone", table)
		}
	}
}

func TestOnlyTeachersAddThings(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	for who, token := range map[string]string{"a switched-off teacher": student, "not a teacher": nobody, "no sign-in": ""} {
		for table, row := range map[string]Row{
			"quiz_sets":     {"name": "Mine", "levels": []string{"A1"}},
			"tours":         {"title": "Mine", "level": "A1", "meeting_point": Row{"name": "Here", "lat": 51.48, "lng": 0}, "stops": []any{}},
			"classes":       {"name": "Mine", "target_level": "A1"},
			"question_sets": {"name": "Mine"},
			"games":         {"kind": "quiz", "title": "Mine"},
			"reading_texts": {"title": "Mine", "level": "A1", "parts": []string{"One.", "Two."}},
			"lesson_plans":  {"name": "Mine"},
		} {
			if a := straight(t, "POST", table, token, row); a.Status < 400 {
				t.Errorf("%s added a row to %s: %s", who, table, show(a.Body))
			}
		}
	}
}

// Teachers can't give themselves a higher role or reset their own daily usage.
func TestTeachersCantRaiseThemselves(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	status(t, api(t, "GET", "/me", ali, nil), 200) // Ali is a guest teacher
	straight(t, "PATCH", "teachers?user_id=eq."+aliID, ali, Row{"role": "admin"})
	straight(t, "POST", "rpc/kiko_set_role", ali, Row{"p_user_id": aliID, "p_role": "admin"})
	me := api(t, "GET", "/me", ali, nil)
	is(t, "still a guest teacher", at(me.Body, "role"), "guest_teacher")

	// A switched-off teacher can't switch themselves back on.
	straight(t, "PATCH", "teachers?select=role", student, Row{"role": "teacher"})
	problem(t, api(t, "GET", "/quiz-sets", student, nil), "teachers_only")

	// The day's usage can be added to, never changed or removed (the daily limits count it).
	status(t, api(t, "POST", "/quiz-sets", ali, quizSet()), 201)
	before := len(world.db.Table("mcp_usage"))
	if before == 0 {
		t.Fatal("no usage rows to test with")
	}
	straight(t, "DELETE", "mcp_usage?user_id=eq."+aliID, ali, nil)
	straight(t, "PATCH", "mcp_usage?user_id=eq."+aliID, ali, Row{"created_at": "2000-01-01T00:00:00Z"})
	is(t, "usage kept", len(world.db.Table("mcp_usage")), before)
	for _, row := range world.db.Table("mcp_usage") {
		if strings.HasPrefix(fmt.Sprint(row["created_at"]), "2000") {
			t.Error("a usage row was moved back in time")
		}
	}
}
