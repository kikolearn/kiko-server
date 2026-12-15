package contract

// Every link a tool gives back must open a page. A teacher's assistant shows these links ("Open
// the set"), so a link to a page this server doesn't have is a dead end for the teacher (found
// 12 Dec 2026: question set links gave "no_such_route"). The tests run the server with APP_URL
// set to another app (TEST_APP_URL); with no APP_URL a link starts with this server's own
// address, so each link is opened here with that part swapped.

import (
	"slices"
	"sort"
	"strings"
	"testing"
)

// toolLinks: every "...link" text in a tool's answer and its card, anywhere in it.
func toolLinks(v any, found map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		for k, item := range x {
			if s, ok := item.(string); ok && (strings.HasSuffix(k, "link") || k == "url") && strings.HasPrefix(s, "http") {
				found[s] = true
			} else {
				toolLinks(item, found)
			}
		}
	case []any:
		for _, item := range x {
			toolLinks(item, found)
		}
	}
}

// onThisServer: the link's path on the server under test ("" for a link to another site).
func onThisServer(link string) string {
	for _, base := range []string{TEST_APP_URL, serverURL} {
		if strings.HasPrefix(link, base+"/") {
			return strings.TrimPrefix(link, base)
		}
	}
	return ""
}

func TestEveryToolLinkOpensAPage(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	world.SetAnthropicReply(feedback())

	results := map[string]ToolResult{}
	run := func(tool string, args Row) ToolResult {
		t.Helper()
		r := call(t, ana, tool, args)
		if r.IsError {
			t.Fatalf("%s: %s", tool, r.Text)
		}
		results[tool] = r
		return r
	}
	quiz := run("create_quiz_set", Row{"quiz_set": quizSet()})
	quizID := at(quiz.Data, "id").(string)
	run("get_quiz_set", Row{"set_id": quizID})
	run("list_quiz_sets", nil)
	trip := run("create_tour", Row{"tour": tour()})
	tourID := at(trip.Data, "id").(string)
	run("get_tour", Row{"tour_id": tourID})
	run("list_tours", nil)
	set := run("create_question_set", Row{"question_set": questionSet()})
	setID := at(set.Data, "id").(string)
	run("share_question_set", Row{"set_id": setID, "sharing": "link"})
	run("get_question_set", Row{"set_id": setID})
	run("list_question_sets", nil)
	run("create_reading_text", Row{"reading_text": readingText()})
	run("list_reading_texts", nil)
	marked := run("save_marked_essays", Row{"marked_set": markedSet(markedEssay("Mai Tran"))})
	run("get_class_set", Row{"set_id": at(marked.Data, "id")})
	run("list_class_sets", nil)
	run("start_game", Row{"kind": "quiz", "quiz_set_id": quizID, "quiz": 1})
	run("start_game", Row{"kind": "tour", "tour_id": tourID})

	links := map[string]bool{}
	for _, r := range results {
		toolLinks(r.Data, links)
		toolLinks(r.Raw["structuredContent"], links)
	}
	sorted := []string{}
	for link := range links {
		sorted = append(sorted, link)
	}
	sort.Strings(sorted)

	laptop := newTeacherBrowser(t)
	laptop.signIn(ana, "/teach")
	paths := []string{}
	for _, link := range sorted {
		path := onThisServer(link)
		if path == "" {
			continue // another site (e.g. a map); not ours to check
		}
		paths = append(paths, path)
		code, page := laptop.open("GET", path, nil)
		if code != 200 {
			t.Errorf("%s → HTTP %d: %.200s", link, code, page)
		}
	}
	// Every kind of thing must have a link (so a tool that stops giving one is noticed too).
	for _, want := range []string{"/quiz/", "/tour?tour=", "/question-sets/", "/question-sets/shared/", "/class-sets/", "/reading-texts/", "/play/", "/teach/games/"} {
		if !slices.ContainsFunc(paths, func(p string) bool { return strings.HasPrefix(p, want) }) {
			t.Errorf("no %s link in any tool's answer; links: %v", want, sorted)
		}
	}

	// A share link opens for anyone, signed in or not.
	share := at(results["share_question_set"].Data, "share_link")
	if s, _ := share.(string); onThisServer(s) == "" {
		t.Fatalf("share_question_set gave no share link: %v", share)
	} else {
		code, page := newTeacherBrowser(t).open("GET", onThisServer(s), nil)
		is(t, "share link signed out", code, 200)
		contains(t, "the set's questions", page, "Where did you grow up?")
		contains(t, "sign in to copy", page, "Sign in to copy")
		// Another teacher copies it from the page and lands on their own copy.
		other := newTeacherBrowser(t)
		other.signIn(bea, "/teach")
		code, page = other.open("POST", onThisServer(s)+"/copy", nil)
		is(t, "copy", code, 200)
		if !strings.HasPrefix(other.at(), "/question-sets/") || strings.Contains(other.at(), setID) {
			t.Errorf("after copying, at %s", other.at())
		}
		contains(t, "the copy", page, "Copied from")
	}
}
