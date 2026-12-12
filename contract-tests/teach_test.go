package contract

// The teacher's pages (/teach ...) and the "Allow access?" page an AI assistant sends a teacher
// to (/oauth/consent), driven like a browser: forms, a cookie jar, redirects. Sign-in is the
// pretend Supabase Auth in fake_world.go; the pages read the real database (KIKO_DB=real).

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// teacherBrowser is a laptop: its own cookies; it follows redirects on this server only and
// remembers where it ended up (an AI assistant's address is not followed).
type teacherBrowser struct {
	t       *testing.T
	client  *http.Client
	jar     http.CookieJar
	last    *http.Response // the last answer (after redirects on this server)
	headers map[string]string
}

func newTeacherBrowser(t *testing.T) *teacherBrowser {
	jar, _ := cookiejar.New(nil)
	b := &teacherBrowser{t: t, jar: jar, headers: map[string]string{}}
	server, _ := url.Parse(serverURL)
	b.client = &http.Client{Jar: jar, CheckRedirect: func(req *http.Request, _ []*http.Request) error {
		if req.URL.Host != server.Host {
			return http.ErrUseLastResponse // another site: stop and look at where it was sending us
		}
		return nil
	}}
	return b
}

// open: GET a page (form == nil) or send a form (POST). Returns the status and the page.
func (b *teacherBrowser) open(method, path string, form url.Values) (int, string) {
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
	for k, v := range b.headers {
		req.Header.Set(k, v)
	}
	res, err := b.client.Do(req)
	if err != nil {
		b.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	b.last = res
	return res.StatusCode, string(raw)
}

// at: the path of the page the browser is on now.
func (b *teacherBrowser) at() string { return b.last.Request.URL.Path }

// cookie: this browser's cookie with that name ("" if none).
func (b *teacherBrowser) cookie(name string) string {
	u, _ := url.Parse(serverURL + "/")
	for _, c := range b.jar.Cookies(u) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

func (b *teacherBrowser) setCookie(name, value string) {
	u, _ := url.Parse(serverURL + "/")
	b.jar.SetCookies(u, []*http.Cookie{{Name: name, Value: value, Path: "/"}})
}

// signIn: the sign-in form, as this test person (by their token).
func (b *teacherBrowser) signIn(token, next string) (int, string) {
	b.t.Helper()
	return b.open("POST", "/teach/sign-in", url.Values{"email": {EmailFor(token)}, "password": {TEST_PASSWORD}, "next": {next}})
}

func TestTeacherSignInAndOut(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	laptop := newTeacherBrowser(t)

	// Not signed in: the sign-in page, which comes back here afterwards.
	status, page := laptop.open("GET", "/teach", nil)
	is(t, "status", status, 200)
	is(t, "on the sign-in page", laptop.at(), "/teach/sign-in")
	contains(t, "sign-in page", page, "Already have an account? Sign in")
	contains(t, "comes back", page, `name="next" value="/teach"`)

	// A wrong password: a kind message, no cookie.
	_, page = laptop.open("POST", "/teach/sign-in", url.Values{"email": {EmailFor(ana)}, "password": {"wrong-password"}, "next": {"/teach"}})
	contains(t, "wrong password", page, "That email and password don&#39;t match.")
	is(t, "no cookie", laptop.cookie("kiko_teacher"), "")

	// The right one: the home page.
	_, page = laptop.signIn(ana, "/teach")
	is(t, "home", laptop.at(), "/teach")
	contains(t, "home", page, "Hello, Ana")
	contains(t, "connector address", page, serverURL+"/mcp")

	// Sign out: the cookies go, the refresh token is signed out at Supabase, /teach asks again.
	laptop.open("POST", "/teach/sign-out", url.Values{})
	is(t, "after sign-out", laptop.at(), "/teach/sign-in")
	is(t, "access cookie gone", laptop.cookie("kiko_teacher"), "")
	is(t, "refresh cookie gone", laptop.cookie("kiko_teacher_refresh"), "")
	laptop.open("GET", "/teach", nil)
	is(t, "signed out", laptop.at(), "/teach/sign-in")
}

func TestTeacherCookies(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	laptop := newTeacherBrowser(t)
	laptop.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	status, _ := laptop.signIn(ana, "/teach")
	is(t, "redirect after sign-in", status, 303)
	cookies := laptop.last.Header.Values("Set-Cookie")
	if len(cookies) < 2 {
		t.Fatalf("want 2 cookies, got %v", cookies)
	}
	for _, c := range cookies {
		contains(t, "HttpOnly (scripts can't read it)", c, "HttpOnly")
		contains(t, "SameSite", c, "SameSite=Lax")
		contains(t, "whole site", c, "Path=/")
		// This test server runs on http://, so Secure is off; on https:// PUBLIC_URL it is on.
	}
}

func TestSignInRunsOutAndIsRenewed(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	laptop := newTeacherBrowser(t)
	laptop.signIn(ana, "/teach")
	// The access token has run out (here: a token Supabase doesn't know): the refresh token
	// gets a new one without asking the teacher again.
	laptop.setCookie("kiko_teacher", "tok-ran-out")
	_, page := laptop.open("GET", "/teach", nil)
	is(t, "still signed in", laptop.at(), "/teach")
	contains(t, "home", page, "Hello, Ana")
	is(t, "new access token", laptop.cookie("kiko_teacher"), ana)

	// A refresh token that no longer works (signed out elsewhere): back to signing in.
	laptop.setCookie("kiko_teacher", "tok-ran-out")
	laptop.setCookie("kiko_teacher_refresh", "refresh-tok-made-up")
	laptop.open("GET", "/teach", nil)
	is(t, "asked to sign in", laptop.at(), "/teach/sign-in")
}

func TestSignUp(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	status(t, api(t, "GET", "/me", ana, nil), 200) // somebody is already a teacher (the first is admin)
	laptop := newTeacherBrowser(t)
	email := EmailFor(nobody)
	_, page := laptop.open("POST", "/teach/sign-up", url.Values{"name": {"Pat Lee"}, "email": {email}, "password": {TEST_PASSWORD}, "next": {"/teach"}})
	is(t, "home", laptop.at(), "/teach")
	contains(t, "home", page, "Hello, Pat Lee")
	// Every new teacher gets an example quiz and an example tour.
	contains(t, "example quiz", page, "Example: past simple (A2)")
	contains(t, "example tour", page, "stops")
	me := api(t, "GET", "/me", nobody, nil)
	status(t, me, 200)
	is(t, "new teachers start as guest teachers", at(me.Body, "role"), "guest_teacher")

	// The same email again: Supabase's message, on the sign-up page.
	_, page = newTeacherBrowser(t).open("POST", "/teach/sign-up", url.Values{"name": {"Pat"}, "email": {email}, "password": {TEST_PASSWORD}, "next": {"/teach"}})
	contains(t, "taken", page, "User already registered")
}

func TestStudentsCantUseTeacherPages(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	laptop := newTeacherBrowser(t)
	status, page := laptop.signIn(student, "/teach")
	is(t, "status", status, 403)
	contains(t, "teachers only", page, "Teachers only")
}

func TestTeacherPagesShowOwnThingsOnly(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	made := api(t, "POST", "/quiz-sets", ana, quizSet())
	status(t, made, 201)
	setID := at(made.Body, "id").(string)
	madeTour := api(t, "POST", "/tours", ana, tour())
	status(t, madeTour, 201)
	tourID := at(madeTour.Body, "id").(string)
	saved := api(t, "POST", "/class-sets", ana, markedSet(markedEssay("Mai")))
	status(t, saved, 201)
	classSetID := at(saved.Body, "id").(string)

	laptop := newTeacherBrowser(t)
	_, page := laptop.signIn(ana, "/teach")
	contains(t, "home: quiz", page, "Week of 30 Nov")
	contains(t, "home: tour", page, "/tour?tour="+tourID)
	contains(t, "home: class set", page, "/class-sets/"+classSetID)

	_, page = laptop.open("GET", "/quiz/"+setID, nil)
	contains(t, "quiz page", page, "She ___ to school.")
	_, page = laptop.open("GET", "/tour?tour="+tourID, nil)
	contains(t, "tour page", page, "Market Square")
	_, page = laptop.open("GET", "/class-sets/"+classSetID, nil)
	contains(t, "class set page", page, "Mai")

	// Another teacher sees none of it.
	other := newTeacherBrowser(t)
	_, page = other.signIn(bea, "/teach")
	if strings.Contains(page, "Week of 30 Nov") {
		t.Error("Bea's home page shows Ana's quiz")
	}
	for _, path := range []string{"/quiz/" + setID, "/tour?tour=" + tourID, "/class-sets/" + classSetID} {
		status, page := other.open("GET", path, nil)
		if status == 200 || strings.Contains(page, "She ___ to school.") || strings.Contains(page, "Market Square") {
			t.Errorf("Bea opened Ana's %s (status %d)", path, status)
		}
	}
}

var gameCodeInPath = regexp.MustCompile(`^/teach/games/([A-Z2-9]{6})$`)

func TestTeacherStartsAndClosesAGame(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	made := api(t, "POST", "/quiz-sets", ana, quizSet())
	status(t, made, 201)
	setID := at(made.Body, "id").(string)
	laptop := newTeacherBrowser(t)
	laptop.signIn(ana, "/teach")

	_, page := laptop.open("POST", "/teach/games", url.Values{"kind": {"quiz"}, "id": {setID}, "quiz": {"1"}, "hours": {"2"}})
	m := gameCodeInPath.FindStringSubmatch(laptop.at())
	if m == nil {
		t.Fatalf("expected the game's page, at %s", laptop.at())
	}
	code := m[1]
	contains(t, "game page", page, code)
	contains(t, "close button", page, "Close the game now")

	// A player joins; the teacher's page lists them.
	newBrowser(t).page("POST", "/play/quiz/"+code+"/join", url.Values{"name": {"Mai"}})
	_, page = laptop.open("GET", "/teach/games/"+code, nil)
	contains(t, "players", page, "Players (1)")

	_, page = laptop.open("POST", "/teach/games/"+code+"/close", url.Values{})
	if strings.Contains(page, "Close the game now") {
		t.Error("the game is still open after closing it")
	}
	_, page = newBrowser(t).page("POST", "/play/quiz/"+code+"/join", url.Values{"name": {"Late"}})
	if strings.Contains(page, "Question 1 of") {
		t.Error("a player joined a closed game")
	}

	// Another teacher can't close it or see its players.
	other := newTeacherBrowser(t)
	other.signIn(bea, "/teach")
	if status, page := other.open("GET", "/teach/games/"+code, nil); status == 200 && strings.Contains(page, "Mai") {
		t.Error("Bea sees the players of Ana's game")
	}
}

func TestAllowAnAssistant(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	world.AddOAuthRequest("req-1", "Claude", "https://assistant.example/callback", false)
	laptop := newTeacherBrowser(t)

	// The assistant sends the teacher here; they sign in first and come back.
	_, page := laptop.open("GET", "/oauth/consent?authorization_id=req-1", nil)
	is(t, "sign in first", laptop.at(), "/teach/sign-in")
	contains(t, "comes back", page, "/oauth/consent?authorization_id=req-1")
	_, page = laptop.signIn(ana, "/oauth/consent?authorization_id=req-1")
	is(t, "back on the consent page", laptop.at(), "/oauth/consent")
	contains(t, "who asks", page, "Allow Claude to use your Kiko account?")
	contains(t, "where it goes", page, "assistant.example")

	status, _ := laptop.open("POST", "/oauth/consent", url.Values{"authorization_id": {"req-1"}, "action": {"approve"}})
	is(t, "sent back to the assistant", status, 303)
	is(t, "with a code", laptop.last.Header.Get("Location"), "https://assistant.example/callback?code=new-code")
	is(t, "decision", world.OAuthDecision("req-1"), "approve by "+anaID)

	// The same request again: it has been answered.
	_, page = laptop.open("POST", "/oauth/consent", url.Values{"authorization_id": {"req-1"}, "action": {"approve"}})
	contains(t, "answered once", page, "This request may have expired")
}

func TestDontAllowAnAssistant(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	world.AddOAuthRequest("req-2", "Claude", "https://assistant.example/callback", false)
	laptop := newTeacherBrowser(t)
	laptop.signIn(ana, "/teach")
	// Anything but "approve" is a no.
	status, _ := laptop.open("POST", "/oauth/consent", url.Values{"authorization_id": {"req-2"}, "action": {"something-else"}})
	is(t, "sent back", status, 303)
	is(t, "refused", laptop.last.Header.Get("Location"), "https://assistant.example/callback?error=access_denied")
	is(t, "decision", world.OAuthDecision("req-2"), "deny by "+anaID)
}

func TestConsentPageCases(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	laptop := newTeacherBrowser(t)
	laptop.signIn(ana, "/teach")

	// An old or made-up request.
	status, page := laptop.open("GET", "/oauth/consent?authorization_id=no-such-request", nil)
	is(t, "status", status, 400)
	contains(t, "expired", page, "This request has expired")

	// Allowed before: Supabase says where to go, the page sends the teacher straight there.
	world.AddOAuthRequest("req-3", "Claude", "https://assistant.example/callback", true)
	status, _ = laptop.open("GET", "/oauth/consent?authorization_id=req-3", nil)
	is(t, "straight back", status, 303)
	is(t, "where", laptop.last.Header.Get("Location"), "https://assistant.example/callback?code=allowed-before")

	// A student account can't allow an assistant.
	world.AddOAuthRequest("req-4", "Claude", "https://assistant.example/callback", false)
	kim := newTeacherBrowser(t)
	kim.signIn(student, "/teach")
	status, page = kim.open("GET", "/oauth/consent?authorization_id=req-4", nil)
	is(t, "status", status, 403)
	contains(t, "teachers only", page, "Teachers only")
}

// A form sent from another website (cross-site request forgery) is refused: a page elsewhere
// can't approve an assistant, start a game or sign a teacher out.
func TestFormsFromOtherSitesAreRefused(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	world.AddOAuthRequest("req-5", "Evil", "https://evil.example/callback", false)
	laptop := newTeacherBrowser(t)
	laptop.signIn(ana, "/teach")
	laptop.headers["Sec-Fetch-Site"] = "cross-site"
	laptop.headers["Origin"] = "https://evil.example"
	for _, form := range []struct {
		path   string
		values url.Values
	}{
		{"/oauth/consent", url.Values{"authorization_id": {"req-5"}, "action": {"approve"}}},
		{"/teach/sign-out", url.Values{}},
		{"/teach/games", url.Values{"kind": {"quiz"}, "id": {"x"}, "quiz": {"1"}}},
	} {
		status, _ := laptop.open("POST", form.path, form.values)
		is(t, form.path+" from another site", status, 403)
	}
	is(t, "nothing decided", world.OAuthDecision("req-5"), "")
	delete(laptop.headers, "Sec-Fetch-Site")
	delete(laptop.headers, "Origin")
	_, page := laptop.open("GET", "/teach", nil)
	contains(t, "still signed in", page, "Hello, Ana")
}

// A question set on the board: listed on /teach, one question at a time in a fixed shuffled
// order, "That's all" after the last; another teacher can't open a private set.
func TestQuestionSetBoard(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	made := api(t, "POST", "/question-sets", ana, questionSet())
	status(t, made, 201)
	id := at(made.Body, "id").(string)

	laptop := newTeacherBrowser(t)
	_, home := laptop.signIn(ana, "/teach")
	contains(t, "listed with a board button", home, "/teach/board/"+id)

	_, first := laptop.open("GET", "/teach/board/"+id, nil)
	order := laptop.last.Request.URL.Query().Get("order")
	if order == "" || laptop.last.Request.URL.Query().Get("n") != "1" {
		t.Fatalf("not sent to a shuffled order: %s", laptop.last.Request.URL)
	}
	contains(t, "first", first, "Question 1 of 2")
	_, again := laptop.open("GET", "/teach/board/"+id+"?order="+order+"&n=1", nil)
	question := regexp.MustCompile(`<h1>([^<]*)</h1>`)
	is(t, "same order, same question", question.FindStringSubmatch(again)[1], question.FindStringSubmatch(first)[1])
	_, second := laptop.open("GET", "/teach/board/"+id+"?order="+order+"&n=2", nil)
	contains(t, "second", second, "Question 2 of 2")
	if question.FindStringSubmatch(second)[1] == question.FindStringSubmatch(first)[1] {
		t.Errorf("the same question twice")
	}
	if !strings.Contains(first+second, "Then ask:") {
		t.Errorf("no follow-ups shown")
	}
	_, done := laptop.open("GET", "/teach/board/"+id+"?order="+order+"&n=3", nil)
	contains(t, "the end", done, "all 2 questions")
	contains(t, "start again", done, "Start again (new order)")

	other := newTeacherBrowser(t)
	other.signIn(bea, "/teach")
	code, _ := other.open("GET", "/teach/board/"+id+"?order=1&n=1", nil)
	is(t, "someone else's private set", code, 404)
}
