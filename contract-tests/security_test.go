package contract

// Security behaviour of the web pages (10 Dec 2026 review). Elsewhere: cookie flags and forms
// from other sites (teach_test.go), database rules tested directly (rls_test.go), game rules
// (game_safety_test.go), what the logs and traces hold (logs_test.go, tracing_test.go).

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func page(t *testing.T, path string) (int, http.Header, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", serverURL+path, nil)
	req.Header.Set("X-Forwarded-For", addressFor(t))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(raw)
}

// Pages may only run scripts from this server (a second line of defence against HTML in names).
func TestPagesHaveAContentSecurityPolicy(t *testing.T) {
	fresh(t)
	_, header, _ := page(t, "/play")
	csp := header.Get("Content-Security-Policy")
	contains(t, "scripts", csp, "script-src 'self'")
	contains(t, "framing", csp, "frame-ancestors 'none'")
}

// After signing in, a teacher is only ever sent to a page on this server. Browsers drop tabs and
// line breaks from an address, so "/<tab>/evil.example" would otherwise mean "//evil.example".
func TestSignInNeverSendsYouToAnotherSite(t *testing.T) {
	fresh(t)
	for _, next := range []string{"//evil.example", "/\t/evil.example", "/\n/evil.example", "/\\evil.example", "https://evil.example"} {
		_, _, body := page(t, "/teach/sign-in?next="+url.QueryEscape(next))
		if strings.Contains(body, "evil.example") {
			t.Errorf("next=%q is kept on the sign-in page", next)
		}
	}
	_, _, body := page(t, "/teach/sign-in?next="+url.QueryEscape("/quiz/abc"))
	contains(t, "a path on this server is kept", body, `value="/quiz/abc"`)
}

// Nobody may send a body bigger than 2 MB, to the web API or the MCP server.
func TestBigBodiesAreRefused(t *testing.T) {
	fresh(t)
	big := strings.Repeat("x", 3<<20)
	a := api(t, "POST", "/mark-essay", ana, Row{"text": big, "level": "A2"})
	status(t, a, 422)
	contains(t, "says why", fmt.Sprint(at(a.Body, "problems")), "too big")

	req, _ := http.NewRequest("POST", serverURL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"who_am_i","arguments":{"x":"`+big+`"}}}`))
	req.Header.Set("Authorization", "Bearer "+ana)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("X-Forwarded-For", addressFor(t))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 400 {
		t.Errorf("a 3 MB MCP call got %d, want it refused", resp.StatusCode)
	}
}

// Every page tells the browser: not inside another site's frame, don't guess file types, and
// don't send our page paths (which can hold game codes) to other sites, only the site's address
// (OpenStreetMap's tiles refuse a request with no Referer: "same-origin" broke every tour map).
func TestPagesHaveSecurityHeaders(t *testing.T) {
	fresh(t)
	for _, path := range []string{"/play", "/teach/sign-in", "/static/tour.js"} {
		_, header, _ := page(t, path)
		is(t, path+" frames", header.Get("X-Frame-Options"), "DENY")
		is(t, path+" file types", header.Get("X-Content-Type-Options"), "nosniff")
		is(t, path+" referrer", header.Get("Referrer-Policy"), "strict-origin-when-cross-origin")
	}
}

// HTML that a teacher (or their assistant) or a player types into a name is shown as text on
// every page, never run (a quiz name, a tour, a stop, a player's name).
func TestHTMLInNamesIsShownAsText(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	const evil = `<img src=x onerror=alert(1)>`
	set := quizSet()
	set["name"] = "Quiz " + evil
	made := api(t, "POST", "/quiz-sets", ana, set)
	status(t, made, 201)
	setID := at(made.Body, "id").(string)
	tr := tour()
	tr["title"] = "Tour " + evil
	madeTour := api(t, "POST", "/tours", ana, tr)
	status(t, madeTour, 201)
	tourID := at(madeTour.Body, "id").(string)
	status(t, api(t, "POST", "/tours/"+tourID+"/stops", ana, stop("Stop "+evil)), 200)
	quizGame := api(t, "POST", "/games", ana, Row{"kind": "quiz", "quiz_set_id": setID, "quiz": 1})
	status(t, quizGame, 201)
	quizCode := at(quizGame.Body, "code").(string)
	tourGame := api(t, "POST", "/games", ana, Row{"kind": "tour", "tour_id": tourID})
	status(t, tourGame, 201)
	tourCode := at(tourGame.Body, "code").(string)

	player := newBrowser(t)
	_, joinPage := player.page("GET", "/play/"+quizCode, nil)
	player.page("POST", "/play/quiz/"+quizCode+"/join", url.Values{"name": {"Mai " + evil}})
	group := newBrowser(t)
	_, tourPlay := group.page("POST", "/play/tour/"+tourCode+"/join", url.Values{"name": {"Team"}})

	laptop := newTeacherBrowser(t)
	_, home := laptop.signIn(ana, "/teach")
	_, quizPage := laptop.open("GET", "/quiz/"+setID, nil)
	_, tourPage := laptop.open("GET", "/tour?tour="+tourID, nil)
	_, gamePage := laptop.open("GET", "/teach/games/"+quizCode, nil)

	for name, html := range map[string]string{
		"teacher home": home, "quiz page": quizPage, "tour page": tourPage, "game page (player name)": gamePage,
		"join page": joinPage, "tour being played": tourPlay,
	} {
		if strings.Contains(html, evil) {
			t.Errorf("%s has the HTML as HTML", name)
		}
		if !strings.Contains(html, "&lt;img src=x onerror=alert(1)&gt;") {
			t.Errorf("%s doesn't show the name as text", name)
		}
	}
}
