package contract

// Small helpers so each test reads like a list of checks (Go has no built-in assertEquals;
// these play the role of JUnit's Assertions).

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// is fails the test when got != want (compared as JSON, so 2 and 2.0 are equal).
func is(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(norm(got), norm(want)) {
		t.Errorf("%s: got %s, want %s", what, show(got), show(want))
	}
}

// contains fails the test when text doesn't contain part.
func contains(t *testing.T, what string, text any, part string) {
	t.Helper()
	if !strings.Contains(fmt.Sprint(text), part) {
		t.Errorf("%s: %q does not contain %q", what, fmt.Sprint(text), part)
	}
}

// status fails the test (and stops it) when the HTTP status is not the one expected.
func status(t *testing.T, a Answer, want int) {
	t.Helper()
	if a.Status != want {
		t.Fatalf("status: got %d, want %d; body %s", a.Status, want, show(a.Body))
	}
}

// keys fails the test when the object's keys are not exactly these (order doesn't matter).
func keys(t *testing.T, what string, obj any, want ...string) {
	t.Helper()
	m, ok := obj.(map[string]any)
	if !ok {
		t.Fatalf("%s: not an object: %s", what, show(obj))
	}
	got := make([]string, 0, len(m))
	for k := range m {
		got = append(got, k)
	}
	sort.Strings(got)
	sort.Strings(want)
	is(t, what+" keys", got, want)
}

// at reads a value by path: at(body, "quizzes", 0, "questions").
func at(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[k]
		case int:
			l, _ := v.([]any)
			if k < 0 || k >= len(l) {
				return nil
			}
			v = l[k]
		}
	}
	return v
}

func length(v any) int {
	l, _ := v.([]any)
	return len(l)
}

func norm(v any) any {
	raw, _ := json.Marshal(v)
	var out any
	_ = json.Unmarshal(raw, &out)
	return out
}

func show(v any) string {
	raw, _ := json.Marshal(v)
	s := string(raw)
	if len(s) > 600 {
		s = s[:600] + "…"
	}
	return s
}

// ---- Test data ----------------------------------------------------------------------------

func quizSet() Row {
	return Row{
		"name":    "Week of 30 Nov",
		"grammar": Row{"A1": "present simple"},
		"quizzes": []any{[]any{
			Row{"level": "A1", "kind": "choose", "prompt": "She ___ to school.", "options": []string{"go", "goes", "going"}, "answer": 1, "why": "She + goes."},
			Row{"level": "A1", "kind": "right-wrong", "prompt": `"He like pizza."`, "options": []string{"Right", "Wrong"}, "answer": 1},
		}},
	}
}

func tour() Row {
	return Row{
		"title":         "Greenwich walk",
		"level":         "A2",
		"meeting_point": Row{"name": "Cutty Sark", "lat": 51.4826, "lng": -0.0096},
		"aim":           1,
		"stops": []any{Row{
			"name": "Market Square", "at": Row{"lat": 51.4810, "lng": -0.0050}, "clue": "The fountain.",
			"backup_code": "MARKET", "tasks": []any{Row{"kind": "photo", "prompt": "Take a photo."}},
		}},
	}
}

func stop(name string) Row {
	return Row{
		"name": name, "at": Row{"lat": 51.4790, "lng": -0.0040}, "clue": "By the gate.",
		"backup_code": "GATE", "tasks": []any{Row{"kind": "write", "prompt": "Describe it.", "word_target": 30}},
	}
}

const essay = "Hi Sara, last weekend I go to the beach with my family. We swim in the sea and eat ice cream. " +
	"The weather was very hot and sunny. In the evening we watched a film at home. Write soon, Mai"

func feedback() Row {
	criteria := []any{}
	for _, c := range []string{"Content", "Organisation", "Grammar", "Vocabulary"} {
		criteria = append(criteria, Row{"criterion": c, "level": "A2", "comment": "Good."})
	}
	return Row{
		"cefr_level": "A2", "confidence": "medium", "level_explanation": "Simple sentences, clear meaning.",
		"summary": "A nice email.", "strengths": []string{"Clear greeting"}, "criteria": criteria,
		"corrections":   []any{Row{"original": "I go", "corrected": "I went", "explanation": "It is the past.", "type": "grammar"}},
		"focus_grammar": nil,
		"paragraphing":  Row{"comment": "Fine.", "new_paragraph_before": []string{}},
		"next_steps":    []string{"Practise the past simple."},
	}
}

func markedSet(essays ...Row) Row {
	list := []any{}
	for _, e := range essays {
		list = append(list, e)
	}
	return Row{"class_id": CLASS_2A, "title": "Email to a friend", "level": "A2", "task": "Email a friend about your weekend", "essays": list}
}

func markedEssay(name string) Row {
	return Row{"student_name": name, "text": essay, "feedback": feedback()}
}

// Ids in the pretend database are UUIDs, like the real one (both servers refuse anything else).
const (
	CLASS_2A    = "00000000-0000-4000-8000-0000000002a0"
	CLASS_IELTS = "00000000-0000-4000-8000-00000000e175"
	OTHER_CLASS = "00000000-0000-4000-8000-00000000a7e1"
	NO_SUCH_ID  = "00000000-0000-4000-8000-00000000dead"
)

// PROBLEM_STATUS: every error code the server may answer with, and its HTTP status
// (RFC 9457 Problem Details, errors.go).
var PROBLEM_STATUS = map[string]int{
	"not_signed_in": 401, "teachers_only": 403, "not_allowed": 403, "not_found": 404, "no_such_route": 404,
	"method_not_allowed": 405, "invalid_body": 422, "rule_broken": 422, "too_many_items": 422,
	"unknown_reference": 422, "not_supported_yet": 422, "rate_limited": 429, "daily_limit": 429, "ai_limit": 429,
	"upstream_down": 503, "not_configured": 503, "internal": 500,
}

// problem checks an error answer is Problem Details with this code (and its status), and gives
// back the plain-English detail.
func problem(t *testing.T, a Answer, code string) string {
	t.Helper()
	want, known := PROBLEM_STATUS[code]
	if !known {
		t.Fatalf("unknown problem code %q", code)
	}
	status(t, a, want)
	is(t, "content type", a.Header.Get("Content-Type"), "application/problem+json")
	is(t, "code", at(a.Body, "code"), code)
	is(t, "type", at(a.Body, "type"), "urn:kiko:problem:"+code)
	is(t, "status in body", at(a.Body, "status"), want)
	if title, _ := at(a.Body, "title").(string); title == "" {
		t.Errorf("no title: %s", show(a.Body))
	}
	detail, _ := at(a.Body, "detail").(string)
	if detail == "" {
		t.Errorf("no detail: %s", show(a.Body))
	}
	return detail
}
