package contract

// The showcase: an admin adds a quiz, tour or question set; the server keeps a copy that anyone
// can play from a link that never closes (/s/{name}), listed on /showcase. Real database only.

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
)

var showcaseLinkIn = regexp.MustCompile(`/s/([a-z0-9-]+)`)

func TestShowcase(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	admin := "tok-admin-kiko-" + anaID[:8]
	made := api(t, "POST", "/quiz-sets", admin, quizSet())
	status(t, made, 201)
	setID := at(made.Body, "id").(string)

	// Only admins see the button and may use it.
	anas := api(t, "POST", "/quiz-sets", ana, quizSet())
	status(t, anas, 201)
	teacher := newTeacherBrowser(t)
	teacher.signIn(ana, "/teach")
	_, page := teacher.open("GET", "/quiz/"+at(anas.Body, "id").(string), nil)
	if strings.Contains(page, "Add to showcase") {
		t.Error("a teacher who isn't an admin sees Add to showcase")
	}
	_, page = teacher.open("POST", "/teach/showcase", url.Values{"kind": {"quiz"}, "id": {at(anas.Body, "id").(string)}})
	contains(t, "teacher refused", page, "Only an admin")
	// Nor can a teacher make her own game never close.
	if a := straight(t, "POST", "games", ana, Row{"kind": "quiz", "quiz_set_id": at(anas.Body, "id"), "quiz": 1, "title": "Mine", "showcase": true, "closes_at": "infinity"}); a.Status < 400 {
		t.Errorf("a teacher made a showcase game: %d %v", a.Status, a.Body)
	}

	laptop := newTeacherBrowser(t)
	laptop.signIn(admin, "/teach")
	_, page = laptop.open("GET", "/quiz/"+setID, nil)
	contains(t, "admin sees the button", page, "Add to showcase")
	_, page = laptop.open("POST", "/teach/showcase", url.Values{"kind": {"quiz"}, "id": {setID}})
	is(t, "lands on the showcase", laptop.at(), "/showcase")
	contains(t, "added note", page, "Its link never closes")
	slug := showcaseLinkIn.FindStringSubmatch(page)[1]
	is(t, "link name", slug, "week-of-30-nov")
	contains(t, "listed", page, "Week of 30 Nov")
	// Twice is refused kindly.
	_, page = laptop.open("POST", "/teach/showcase", url.Values{"kind": {"quiz"}, "id": {setID}})
	contains(t, "already there", page, "already in the showcase")

	// The original can go: the showcase has its own copy.
	status(t, api(t, "DELETE", "/quiz-sets/"+setID, admin, nil), 204)

	// Anyone opens the link, sees a preview, the share box, and plays.
	mai := newBrowser(t)
	s, body := mai.page("GET", "/s/"+slug, nil)
	is(t, "join page", s, 200)
	contains(t, "name box", body, "Your name")
	contains(t, "link preview", body, `property="og:title" content="Week of 30 Nov"`)
	contains(t, "share box", body, serverURL+"/s/"+slug)
	s, body = mai.page("POST", "/play/quiz/"+code(t, body)+"/join", url.Values{"name": {"Mai"}})
	is(t, "joined", s, 200)
	contains(t, "first question", body, "She ___ to school.")
	// A second Mai is welcome: she gets a number, not an error.
	other := newBrowser(t)
	_, body = other.page("GET", "/s/"+slug, nil)
	_, body = other.page("POST", "/play/quiz/"+code(t, body)+"/join", url.Values{"name": {"mai"}})
	contains(t, "second mai plays", body, "She ___ to school.")

	// The game never closes.
	games := straight(t, "GET", "games?select=closes_at&showcase=eq.true", admin, nil)
	status(t, games, 200)
	is(t, "never closes", at(games.Body, 0, "closes_at"), "infinity")

	// A tour and a question set too; the set opens as a shared set.
	tourMade := api(t, "POST", "/tours", admin, tour())
	status(t, tourMade, 201)
	laptop.open("POST", "/teach/showcase", url.Values{"kind": {"tour"}, "id": {at(tourMade.Body, "id").(string)}})
	setMade := api(t, "POST", "/question-sets", admin, questionSet())
	status(t, setMade, 201)
	_, page = laptop.open("POST", "/teach/showcase", url.Values{"kind": {"question_set"}, "id": {at(setMade.Body, "id").(string)}})
	setSlug := showcaseLinkIn.FindStringSubmatch(page)[1]
	_, body = newBrowser(t).page("GET", "/s/"+setSlug, nil)
	contains(t, "shared set page", body, at(setMade.Body, "name").(string))

	// The public list, with no admin buttons.
	_, body = newBrowser(t).page("GET", "/showcase?kind=tour", nil)
	contains(t, "tour listed", body, "Greenwich walk")
	if strings.Contains(body, "Week of 30 Nov") || strings.Contains(body, "Remove from the showcase") {
		t.Error("the tour filter shows a quiz, or a stranger sees the remove button")
	}

	// Removing it: the link stops working.
	laptop.open("POST", "/teach/showcase/"+slug+"/remove", url.Values{})
	s, _ = newBrowser(t).page("GET", "/s/"+slug, nil)
	is(t, "gone", s, 404)
}

var playCode = regexp.MustCompile(`/play/quiz/([A-Z2-9]{6})/join`)

func code(t *testing.T, page string) string {
	t.Helper()
	m := playCode.FindStringSubmatch(page)
	if m == nil {
		t.Fatal("no join form on the page")
	}
	return m[1]
}
