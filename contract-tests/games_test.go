package contract

// Games and the web player: a teacher starts a game (start_game), players with no account join
// with the code, play, and the teacher reads the results (get_game_results). The player's pages
// are driven like a browser: plain forms and a cookie jar (no JavaScript needed).
//
// These need the real database (KIKO_DB=real): the player's rules (one answer per question,
// answers hidden until answered, code words) are database functions, not pretend.

import (
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func needsRealDB(t *testing.T) {
	t.Helper()
	if world.db == nil {
		t.Skip("needs the real database: KIKO_DB=real go test ./...")
	}
}

// browser is one phone: its own cookies, like a real browser.
type browser struct {
	t      *testing.T
	client *http.Client
}

func newBrowser(t *testing.T) *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t: t, client: &http.Client{Jar: jar}}
}

// page opens a page (GET) or sends a form (POST, when form != nil), following redirects.
func (b *browser) page(method, path string, form url.Values) (int, string) {
	b.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, _ := http.NewRequest(method, serverURL+path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Accept", "text/html")
	req.Header.Set("X-Forwarded-For", addressFor(b.t))
	res, err := b.client.Do(req)
	if err != nil {
		b.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

var questionField = regexp.MustCompile(`name="question" value="([0-9a-f-]{36})"`)

func TestQuizGame(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	made := api(t, "POST", "/quiz-sets", ana, quizSet())
	status(t, made, 201)
	setID := at(made.Body, "id").(string)

	// Only teachers start games, only with their own quizzes, and only quizzes with questions.
	problem(t, api(t, "POST", "/games", student, Row{"kind": "quiz", "quiz_set_id": setID, "quiz": 1}), "teachers_only")
	problem(t, api(t, "POST", "/games", bea, Row{"kind": "quiz", "quiz_set_id": setID, "quiz": 1}), "not_found")
	problem(t, api(t, "POST", "/games", ana, Row{"kind": "quiz", "quiz_set_id": setID, "quiz": 2}), "not_found")

	started := api(t, "POST", "/games", ana, Row{"kind": "quiz", "quiz_set_id": setID, "quiz": 1, "hours": 2})
	status(t, started, 201)
	code := at(started.Body, "code").(string)
	if !regexp.MustCompile(`^[A-Z2-9]{6}$`).MatchString(code) {
		t.Fatalf("code %q", code)
	}
	is(t, "play link", at(started.Body, "play_link"), serverURL+"/play/"+code)
	is(t, "title", at(started.Body, "title"), "Week of 30 Nov: Quiz 1")

	// A player: the code page, the join page, then the questions one by one.
	mai := newBrowser(t)
	s, body := mai.page("POST", "/play", url.Values{"code": {strings.ToLower(code)}})
	is(t, "join page", s, 200)
	contains(t, "join page", body, "Your name")
	s, body = mai.page("POST", "/play/quiz/"+code+"/join", url.Values{"name": {"Mai"}})
	is(t, "joined", s, 200)
	contains(t, "first question", body, "She ___ to school.")
	contains(t, "first question", body, "Question 1 of 2")
	if strings.Contains(body, "She + goes.") {
		t.Fatal("the answer's explanation must not be on the page before answering")
	}

	// The same name again in this game is refused, kindly.
	_, other := newBrowser(t).page("POST", "/play/quiz/"+code+"/join", url.Values{"name": {"mai"}})
	contains(t, "name taken", other, "already has that name")

	q1 := questionField.FindStringSubmatch(body)[1]
	_, body = mai.page("POST", "/play/quiz/"+code+"/answer", url.Values{"question": {q1}, "choice": {"1"}})
	contains(t, "right", body, "Right!")
	contains(t, "why", body, "She + goes.")
	// A second answer to the same question doesn't count.
	_, body = mai.page("POST", "/play/quiz/"+code+"/answer", url.Values{"question": {q1}, "choice": {"0"}})
	contains(t, "first answer counts", body, "Right!")

	_, body = mai.page("GET", "/play/quiz/"+code, nil)
	contains(t, "second question", body, "Question 2 of 2")
	q2 := questionField.FindStringSubmatch(body)[1]
	_, body = mai.page("POST", "/play/quiz/"+code+"/answer", url.Values{"question": {q2}, "choice": {"0"}})
	contains(t, "wrong", body, "Not quite")
	_, body = mai.page("GET", "/play/quiz/"+code, nil)
	contains(t, "results", body, "1 of 2 right")
	contains(t, "ranking", body, "Mai (you)")

	// Without the cookie, nobody can answer as Mai.
	stranger := newBrowser(t)
	_, body = stranger.page("POST", "/play/quiz/"+code+"/answer", url.Values{"question": {q2}, "choice": {"1"}})
	contains(t, "back to joining", body, "Your name")

	// The teacher's results, through the API and MCP.
	results := api(t, "GET", "/games/"+code, ana, nil)
	status(t, results, 200)
	is(t, "questions", at(results.Body, "questions"), 2)
	is(t, "player", at(results.Body, "players", 0), Row{"name": "Mai", "answered": 2, "points": 100})
	problem(t, api(t, "GET", "/games/"+code, bea, nil), "not_found")
	r := call(t, ana, "get_game_results", Row{"code": code})
	is(t, "mcp results", at(r.Data, "players", 0, "name"), "Mai")
}

// Players have no account: with only the publishable key they can't read any table, so never a
// quiz's answers or a tour's code words.
func TestPlayersCantReadTables(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	status(t, api(t, "POST", "/quiz-sets", ana, quizSet()), 201)
	for _, table := range []string{"quiz_questions", "quiz_sets", "tours", "games", "players", "teachers"} {
		res, err := http.Get(world.URL() + "/rest/v1/" + table + "?select=*")
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode == 200 && strings.TrimSpace(string(raw)) != "[]" {
			t.Errorf("anon can read %s: %s", table, raw)
		}
	}
}

func TestTourGame(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	free := tour()
	free["in_order"] = false // groups choose their own stops
	made := api(t, "POST", "/tours", ana, free)
	status(t, made, 201)
	tourID := at(made.Body, "id").(string)
	status(t, api(t, "POST", "/tours/"+tourID+"/stops", ana, stop("Park Gate")), 200)
	started := api(t, "POST", "/games", ana, Row{"kind": "tour", "tour_id": tourID})
	status(t, started, 201)
	code := at(started.Body, "code").(string)

	group := newBrowser(t)
	_, body := group.page("GET", "/play/"+code, nil)
	contains(t, "join page", body, "Your group's name")
	_, body = group.page("POST", "/play/tour/"+code+"/join", url.Values{"name": {"Team Blue"}})
	contains(t, "tour page", body, "Market Square")
	contains(t, "tour page", body, "Park Gate")
	if strings.Contains(strings.ToLower(body), "market\"") || strings.Contains(body, "GATE") || strings.Contains(body, "Describe it.") {
		t.Fatal("code words and tasks must stay hidden until a stop is reached")
	}

	// Too far away: refused with the distance. Right next to it: open, with its tasks.
	_, body = group.page("POST", "/play/tour/"+code+"/reach", url.Values{"stop": {"market-square"}, "how": {"place"}, "lat": {"51.4826"}, "lng": {"-0.0096"}})
	contains(t, "too far", body, "aren&#39;t there yet")
	_, body = group.page("POST", "/play/tour/"+code+"/reach", url.Values{"stop": {"market-square"}, "how": {"place"}, "lat": {"51.48101"}, "lng": {"-0.00501"}})
	contains(t, "reached", body, "Take a photo.")

	// The code word opens a stop too (any case), a wrong one doesn't.
	_, body = group.page("POST", "/play/tour/"+code+"/reach", url.Values{"stop": {"park-gate"}, "how": {"code"}, "code_word": {"nope"}})
	contains(t, "wrong code", body, "isn&#39;t the code word")
	_, body = group.page("POST", "/play/tour/"+code+"/reach", url.Values{"stop": {"park-gate"}, "how": {"code"}, "code_word": {" Gate "}})
	contains(t, "code opens it", body, "Describe it.")

	// An answer to a task at a reached stop is saved and shows in the teacher's results.
	_, body = group.page("GET", "/play/tour/"+code, nil)
	taskID := regexp.MustCompile(`name="stop" value="park-gate">\s*<input type="hidden" name="task" value="([^"]+)"`).FindStringSubmatch(body)
	if taskID == nil {
		t.Fatalf("no task form for park-gate in:\n%s", body)
	}
	group.page("POST", "/play/tour/"+code+"/answer", url.Values{"stop": {"park-gate"}, "task": {taskID[1]}, "answer": {"A big old gate with lions."}})
	results := api(t, "GET", "/games/"+code, ana, nil)
	status(t, results, 200)
	is(t, "places reached", at(results.Body, "players", 0, "places_reached"), 2)
	is(t, "answer", at(results.Body, "players", 0, "answers", 0), Row{"stop": "Park Gate", "task": "Describe it.", "answer": "A big old gate with lions."})
}

// Treasure hunt: one stop at a time, answers of full sentences, then the final writing.
func TestTourHuntGame(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	hunt := tour()
	hunt["aim"] = 2
	hunt["final_task"] = Row{"prompt": "Describe your day.", "word_target": 70}
	hunt["stops"] = []any{
		Row{"name": "Market Square", "at": Row{"lat": 51.4810, "lng": -0.0050}, "clue": "The fountain.", "backup_code": "MARKET",
			"tasks": []any{Row{"kind": "photo", "prompt": "Take a photo."}}},
		Row{"name": "Park Gate", "at": Row{"lat": 51.4790, "lng": -0.0040}, "clue": "By the gate.", "backup_code": "GATE",
			"tasks": []any{Row{"kind": "write", "prompt": "Describe it.", "sentences": 2}}},
	}
	made := api(t, "POST", "/tours", ana, hunt)
	status(t, made, 201)
	started := api(t, "POST", "/games", ana, Row{"kind": "tour", "tour_id": at(made.Body, "id")})
	status(t, started, 201)
	code := at(started.Body, "code").(string)

	group := newBrowser(t)
	_, body := group.page("POST", "/play/tour/"+code+"/join", url.Values{"name": {"Team Blue"}})
	contains(t, "first stop", body, "Market Square")
	contains(t, "the rest is a surprise", body, "1 more place to discover")
	if strings.Contains(body, "Park Gate") {
		t.Fatal("the second stop must stay hidden until the first is reached")
	}
	// The second stop can't be reached first, even with its code word.
	_, body = group.page("POST", "/play/tour/"+code+"/reach", url.Values{"stop": {"park-gate"}, "how": {"code"}, "code_word": {"gate"}})
	if strings.Contains(body, "Describe it.") {
		t.Fatal("reached the second stop before the first")
	}
	group.page("POST", "/play/tour/"+code+"/reach", url.Values{"stop": {"market-square"}, "how": {"code"}, "code_word": {"market"}})
	_, body = group.page("GET", "/play/tour/"+code, nil)
	contains(t, "next stop shown", body, "Park Gate")
	if strings.Contains(body, "Describe your day.") {
		t.Fatal("the final task opens only when the stops are done")
	}
	_, body = group.page("POST", "/play/tour/"+code+"/reach", url.Values{"stop": {"park-gate"}, "how": {"code"}, "code_word": {"gate"}})
	contains(t, "second stop open", body, "2 full sentences")

	// Not full sentences: not saved, a squiggly line and only "Write a full sentence".
	answer := url.Values{"stop": {"park-gate"}, "task": {"write"}}
	answer.Set("answer", "big gate, two lion")
	_, body = group.page("POST", "/play/tour/"+code+"/answer", answer)
	contains(t, "squiggle", body, `<span class="squiggle">big gate, two lion</span>`)
	contains(t, "the one message", body, "Write a full sentence.")
	answer.Set("answer", "It is a big old gate. Two lions sit on it.")
	group.page("POST", "/play/tour/"+code+"/answer", answer)

	_, body = group.page("GET", "/play/tour/"+code, nil)
	contains(t, "final task open", body, "Describe your day.")
	group.page("POST", "/play/tour/"+code+"/answer", url.Values{"stop": {"_final"}, "task": {"_final"}, "answer": {"We walked to the market and the park."}})
	_, body = group.page("GET", "/play/tour/"+code, nil)
	contains(t, "final answer kept", body, "We walked to the market and the park.")
	results := api(t, "GET", "/games/"+code, ana, nil)
	status(t, results, 200)
	is(t, "places reached", at(results.Body, "players", 0, "places_reached"), 2)
	contains(t, "sentence answer saved", fmt.Sprint(at(results.Body, "players", 0, "answers")), "Two lions sit on it.")
}

// The teacher's own pages need a sign-in (they go to the sign-in page, then come back).
func TestTeacherPagesNeedSignIn(t *testing.T) {
	fresh(t)
	b := newBrowser(t)
	for _, path := range []string{"/teach", "/quiz/" + NO_SUCH_ID, "/tour?tour=" + NO_SUCH_ID, "/class-sets/" + NO_SUCH_ID, "/oauth/consent?authorization_id=x"} {
		_, body := b.page("GET", path, nil)
		contains(t, path, body, "Already have an account? Sign in")
	}
	// Forms posted from another site are refused (CSRF protection).
	req, _ := http.NewRequest("POST", serverURL+"/teach/games", strings.NewReader("kind=quiz"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	is(t, "cross-site form", res.StatusCode, 403)
}
