package main

// Fuzz tests: Go makes up millions of strange inputs and checks that the input stage never
// crashes and never lets a broken input through. They need no database or network.
//
// `go test` runs each one once over its seed inputs (fast). The nightly workflow
// (.github/workflows/nightly.yml) runs each for a few minutes with -fuzz. A failing input is
// saved under testdata/fuzz/<FuzzName>/; commit it, and it becomes a normal test.
//
// Java comparison: like jqwik / JUnit QuickCheck property tests, but built into the toolchain
// and guided by code coverage.

import (
	"encoding/json"
	"regexp"
	"testing"
)

// bodyChecks: every request body and MCP input, from the raw JSON to the decoded value and its
// whole-object rules, exactly as api.go and mcp.go do it.
func bodyChecks() map[string]func(any) {
	return map[string]func(any){
		"create_quiz_set": func(v any) {
			var s NewQuizSet
			_ = parse(v, &s, s.check)
		},
		"add_quiz_questions": func(v any) {
			var q []QuestionIn
			_ = parse(v, &q, func() []string { return checkQuestions(q) })
		},
		"change_quiz_question": func(v any) { var c QuestionChange; _ = parse(v, &c, nil) },
		"create_tour":          func(v any) { var t NewTour; _ = parse(v, &t, nil) },
		"change_tour":          func(v any) { var t TourChange; _ = parse(v, &t, nil) },
		"add_tour_stop":        func(v any) { var s StopIn; _ = parse(v, &s, nil) },
		"save_marked_essays": func(v any) {
			var s NewMarkedSet
			if parse(v, &s, s.check) == nil {
				_, _ = checkAll(s.Essays)
			}
		},
		"add_marked_essays": func(v any) {
			var e []MarkedEssay
			if parse(v, &e, func() []string { return checkEssays(e, "") }) == nil {
				_, _ = checkAll(e)
			}
		},
		"mark_essay": func(v any) {
			var a MarkEssayArgs
			if parse(v, &a, nil) == nil {
				_ = userMessage(a)
			}
		},
	}
}

var seeds = []string{
	`{}`, `[]`, `null`, `"text"`, `12`, `{"quizzes":[[]]}`,
	`{"name":"Week 3","levels":["A1"],"grammar":{"A1":"present simple"},"quizzes":[[{"kind":"choose","level":"A1","prompt":"She ___ to school.","options":["go","goes"],"answer":1,"why":"She + goes."}]]}`,
	`[{"kind":"right-wrong","level":"A2","prompt":"He like tea.","options":["Right","Wrong"],"answer":1,"why":"He likes."}]`,
	`{"title":"Greenwich","level":"A2","meeting_point":{"name":"Cutty Sark","lat":51.48,"lng":-0.01},"aim":1,"stops":[{"name":"Market","lat":51.48,"lng":-0.0050,"tasks":[{"kind":"photo","prompt":"Take a photo"}]}]}`,
	`{"class_id":"00000000-0000-4000-8000-000000000001","title":"Email","level":"A2","essays":[{"student_name":"Ana","text":"Hi","levels":{}}]}`,
	`{"text":"I go to school.","level":"B1","every_mistake":false}`,
	`{"class_id":"not-an-id"}`, `{"answer":-1}`, `{"stops":[{}]}`,
}

// FuzzBodies: any JSON, any route or tool. The check may say no; it must never crash.
func FuzzBodies(f *testing.F) {
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	checks := bodyChecks()
	f.Fuzz(func(t *testing.T, raw []byte) {
		var body any
		if json.Unmarshal(raw, &body) != nil {
			return
		}
		for _, r := range routes("https://app.example") {
			schema := requestBodySchema(r)
			if schema == nil {
				continue
			}
			if len(checkSchema(r.Method+" "+r.Path, schema, body)) == 0 {
				if check, ok := checks[r.Name]; ok {
					check(body)
				}
			}
		}
		for _, tool := range toolDefinitions() {
			args, ok := body.(map[string]any)
			if !ok {
				continue
			}
			_ = checkSchema("tool "+tool.Name, toolInputSchema(tool.Name), args)
		}
	})
}

var uuidShape = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// FuzzIDs: an id passes if and only if it is a UUID.
func FuzzIDs(f *testing.F) {
	for _, s := range []string{"00000000-0000-4000-8000-000000000001", "not-an-id", "1;drop", "", "00000000-0000-4000-8000-00000000000G", "%00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, id string) {
		if id == "" {
			return // a missing value isn't checked
		}
		refused := len(idProblems(map[string]string{"set_id": id})) > 0
		if refused == uuidShape.MatchString(id) {
			t.Errorf("id %q: refused=%v, but is a UUID=%v", id, refused, !refused)
		}
	})
}

// FuzzProblemText: whatever a schema library says, we turn it into "field: problem" safely.
func FuzzProblemText(f *testing.F) {
	for _, s := range []string{"validating /properties/quizzes/items/0: minItems: 0 < 1", "", "validating ", ": :", "validating /: x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, message string) {
		if problemText(message) == "" && message != "" {
			t.Errorf("empty problem for %q", message)
		}
	})
}
