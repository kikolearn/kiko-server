package main

// The web pages: the player (/play/...), the teacher's pages (/teach, /quiz/{id}, /tour,
// /class-sets/{id}) and the "Allow access?" page for AI assistants (/oauth/consent).
//
// The pages are drawn by templ components in web/ (type-checked HTML templates); htmx swaps parts
// of a page (the next quiz question, a tour stop) without a page reload. Every page also works
// without JavaScript: the forms are ordinary forms.
//
// Like the API, the pages never use a service key:
//   - players have no account: their actions are the play_* database functions, called with only
//     the publishable key ("anon"), and a secret kept in an HttpOnly cookie (one per game);
//   - teachers sign in with Supabase Auth (email + password) and their token is kept in an
//     HttpOnly cookie, so RLS decides what they see, exactly as for the API.
//
// Java comparison: these are the controllers of an MVC app; web/*.templ are the views.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/a-h/templ"

	"github.com/kikolearn/kiko-server/web"
)

// ===========================================================================
// Settings
// ===========================================================================

const (
	// Requests a minute from one internet address to the web pages. Higher than the API's: a
	// whole class plays from one school network.
	// A live quiz's phones ask every LIVE_CHECK_SECONDS (2): 60 phones = 1,800 a minute.
	PAGES_PER_MINUTE = 3000
	// How long a game stays open when the teacher doesn't say.
	DEFAULT_GAME_HOURS = 24
	// The newest games shown on the teacher's home page.
	HOME_GAMES = 10
	// What a page may load (Content-Security-Policy): scripts only from this server (htmx, Leaflet
	// and tour.js are vendored), map tiles from OpenStreetMap, nobody may frame the pages. A second
	// line of defence if text ever gets into a page as HTML. Inline styles stay allowed (the pages
	// and htmx use a few). No form-action: the "Allow access?" page must redirect to the assistant.
	CONTENT_SECURITY_POLICY = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data: https://tile.openstreetmap.org; connect-src 'self'; object-src 'none'; " +
		"base-uri 'none'; frame-ancestors 'none'"
	// Teacher sign-in cookies: the access token lives as long as Supabase says; the refresh token
	// this long.
	REFRESH_COOKIE_DAYS = 30
)

// ===========================================================================

// REFERRER_POLICY: what a page tells the browser to send as Referer to other sites.
const REFERRER_POLICY = "strict-origin-when-cross-origin"

var pageLimiter = newMinuteLimiter(PAGES_PER_MINUTE)

var gameCode = regexp.MustCompile(`^[A-Z2-9]{6}$`)

// Pages answers every web page. It is mounted in newRouter (main.go).
type Pages struct {
	cfg    Config
	mux    *http.ServeMux
	secure bool // cookies only over https (when PUBLIC_URL is https)
}

func newPages(cfg Config) *Pages {
	p := &Pages{cfg: cfg, mux: http.NewServeMux(), secure: strings.HasPrefix(cfg.PublicURL, "https://")}
	web.PublicDemo = cfg.PublicDemo
	static, _ := fs.Sub(web.Static, "static")
	p.mux.Handle("GET /static/", http.StripPrefix("/static/", cacheFor(http.FileServerFS(static), 24*time.Hour)))

	// Players
	p.mux.HandleFunc("GET /play", p.codePage)
	p.mux.HandleFunc("POST /play", p.findGame)
	p.mux.HandleFunc("GET /play/{code}", p.goToGame)
	p.mux.HandleFunc("GET /showcase", p.showcase)
	p.mux.HandleFunc("GET /s/{slug}", p.showcaseLink)
	p.mux.HandleFunc("POST /teach/showcase", p.teacher(p.addToShowcase))
	p.mux.HandleFunc("POST /teach/showcase/{slug}/remove", p.teacher(p.removeFromShowcase))
	p.mux.HandleFunc("POST /play/{kind}/{code}/join", p.join)
	p.mux.HandleFunc("GET /play/quiz/{code}", p.quiz)
	p.mux.HandleFunc("POST /play/quiz/{code}/answer", p.answerQuiz)
	p.mux.HandleFunc("GET /play/tour/{code}", p.tour)
	p.mux.HandleFunc("POST /play/tour/{code}/reach", p.reachStop)
	p.mux.HandleFunc("POST /play/tour/{code}/answer", p.answerTask)

	// Teachers
	p.mux.HandleFunc("GET /teach/sign-in", p.signInPage)
	p.mux.HandleFunc("POST /teach/sign-in", p.signIn)
	p.mux.HandleFunc("GET /teach/sign-up", p.signUpPage)
	p.mux.HandleFunc("POST /teach/sign-up", p.signUp)
	p.mux.HandleFunc("POST /teach/sign-out", p.signOut)
	p.mux.HandleFunc("GET /teach", p.teacher(p.home))
	p.mux.HandleFunc("POST /teach/games", p.teacher(p.startGame))
	p.mux.HandleFunc("GET /teach/games/{code}", p.teacher(p.game))
	p.mux.HandleFunc("POST /teach/games/{code}/close", p.teacher(p.closeGame))
	p.mux.HandleFunc("POST /teach/games/{code}/lock", p.teacher(p.lockGame))
	p.mux.HandleFunc("POST /teach/games/{code}/live", p.teacher(p.liveControl))
	p.mux.HandleFunc("POST /teach/games/{code}/players/{id}/remove", p.teacher(p.removePlayer))
	// The same addresses as the links the tools answer with (APP_URL, by default this server).
	p.mux.HandleFunc("GET /teach/board/{id}", p.teacher(p.board))
	p.mux.HandleFunc("GET /teach/stats", p.teacher(p.stats))
	p.mux.HandleFunc("GET /teach/assistants", p.assistantsPage)
	p.mux.HandleFunc("GET /teach/status", p.teacher(p.homeStatus))
	if cfg.PublicDemo {
		p.mux.HandleFunc("POST /teach/try", p.tryIt)
	}
	p.mux.HandleFunc("GET /quiz/{id}", p.teacher(p.quizSet))
	p.mux.HandleFunc("GET /tour", p.teacher(p.tourPage))
	p.mux.HandleFunc("GET /class-sets/{id}", p.teacher(p.classSet))
	p.mux.HandleFunc("GET /question-sets/{id}", p.teacher(p.questionSet))
	p.mux.HandleFunc("GET /reading-texts/{id}", p.teacher(p.readingText))
	p.mux.HandleFunc("GET /question-sets/shared/{code}", p.sharedSet)
	p.mux.HandleFunc("POST /question-sets/shared/{code}/copy", p.teacher(p.copySharedSet))

	// AI assistants: "Allow access?" (Supabase Auth's OAuth 2.1 server sends the teacher here)
	p.mux.HandleFunc("GET /oauth/consent", p.teacher(p.consentPage))
	p.mux.HandleFunc("POST /oauth/consent", p.teacher(p.consent))

	return p
}

// Handler: the pages, with forms from other sites refused (Go's built-in CSRF protection checks
// the browser's Sec-Fetch-Site / Origin headers). Java comparison: Spring Security's CSRF filter.
func (p *Pages) Handler() http.Handler { return http.NewCrossOriginProtection().Handler(p) }

// Handles reports whether a path is one of the web pages (main.go asks before the 404).
func (p *Pages) Handles(r *http.Request) bool {
	_, pattern := p.mux.Handler(r)
	return pattern != ""
}

func (p *Pages) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !pageLimiter.Allow("page:" + callerAddress(p.cfg, r)) {
		w.Header().Set("Retry-After", strconv.Itoa(MINUTE_S))
		p.message(w, r, 429, "Please wait a minute", "There have been a lot of requests from your network. Try again in a minute.", "", "")
		return
	}
	w.Header().Set("Content-Security-Policy", CONTENT_SECURITY_POLICY)
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Other sites get our address only (never the path, which can hold a game code). Not
	// "same-origin": OpenStreetMap's map tiles refuse requests with no Referer at all
	// ("403 Access blocked", found on the demo 12 Dec 2026).
	w.Header().Set("Referrer-Policy", REFERRER_POLICY)
	p.mux.ServeHTTP(w, r)
}

func cacheFor(h http.Handler, d time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(int(d.Seconds())))
		h.ServeHTTP(w, r)
	})
}

// ---- Small helpers -----------------------------------------------------------------------

func render(w http.ResponseWriter, r *http.Request, status int, c templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := c.Render(r.Context(), w); err != nil {
		logEventCtx(r.Context(), "error", "page_render", Row{"route": routeFor(r.URL.Path), "error": err.Error()})
	}
}

// isPart: htmx asked for a part of the page (or ?part=1), not the whole page.
func isPart(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true" || r.URL.Query().Get("part") == "1"
}

func (p *Pages) message(w http.ResponseWriter, r *http.Request, status int, heading, text, linkText, link string) {
	render(w, r, status, web.Message(web.Page{Title: heading}, heading, text, linkText, link))
}

// errorText: the plain-English message of an error (never the database's own text).
func errorText(ctx context.Context, err error) string {
	if se, ok := asServiceError(err); ok {
		return se.Message
	}
	logEventCtx(ctx, "error", "page_error", Row{"error": err.Error()})
	return SOMETHING_WENT_WRONG
}

func isCode(err error, code string) bool {
	se, ok := asServiceError(err)
	return ok && se.Code == code
}

func (p *Pages) failed(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	if se, ok := asServiceError(err); ok {
		status = se.Status
	}
	p.message(w, r, status, "That didn't work", errorText(r.Context(), err), "Back", "/")
}

func seeOther(w http.ResponseWriter, r *http.Request, to string) {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", to)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func randomSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// randomHex: n random bytes as 2n lowercase hex letters (names that must be unguessable).
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func parseTime(v any) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, str(v))
	return t
}

func toFloat(v any) float64 {
	f, _ := v.(float64)
	return f
}

// anon is the database as a player sees it: no account, only the play_* functions.
func (p *Pages) anon(ctx context.Context) *UserDb { return newUserDb(ctx, p.cfg, "") }

// ===========================================================================
// Players
// ===========================================================================

// Broken bytes become U+FFFD first, so dropping a space can't join two halves into a new
// character (the nightly fuzz test found "\xc2 \x85" → U+0085, itself a space).
func normaliseCode(code string) string {
	code = strings.ToValidUTF8(code, "\uFFFD")
	return strings.ToUpper(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, code))
}

// openGame: what play_game says about this code; nil when there is no open game.
func (p *Pages) openGame(ctx context.Context, code string) (Row, error) {
	code = normaliseCode(code)
	if !gameCode.MatchString(code) {
		return nil, nil
	}
	var game Row
	if err := p.anon(ctx).RPC("play_game", Row{"p_code": code}, &game); err != nil {
		return nil, err
	}
	return game, nil
}

func gameInfo(g Row) web.GameInfo {
	return web.GameInfo{Code: str(g["code"]), Kind: str(g["kind"]), Title: str(g["title"]), QuestionCount: toInt(g["question_count"]), Live: g["live"] == true}
}

func (p *Pages) codePage(w http.ResponseWriter, r *http.Request) {
	render(w, r, 200, web.CodePage(""))
}

func (p *Pages) findGame(w http.ResponseWriter, r *http.Request) {
	game, err := p.openGame(r.Context(), r.FormValue("code"))
	if err != nil {
		render(w, r, 200, web.CodePage(errorText(r.Context(), err)))
		return
	}
	if game == nil {
		render(w, r, 200, web.CodePage("There's no open game with that code. Check it with your teacher."))
		return
	}
	seeOther(w, r, "/play/"+str(game["kind"])+"/"+str(game["code"]))
}

// goToGame: /play/ABC234 (the address on the teacher's screen) → the quiz or tour page.
func (p *Pages) goToGame(w http.ResponseWriter, r *http.Request) {
	game, err := p.openGame(r.Context(), r.PathValue("code"))
	if err != nil || game == nil {
		render(w, r, 404, web.CodePage("There's no open game with that code. Check it with your teacher."))
		return
	}
	seeOther(w, r, "/play/"+str(game["kind"])+"/"+str(game["code"]))
}

// A player's cookie: "<player id>.<secret>", one per game, readable only by this server.
func playerCookieName(code string) string { return "kiko_play_" + code }

func (p *Pages) playerOf(r *http.Request, code string) (id, secret string, ok bool) {
	c, err := r.Cookie(playerCookieName(code))
	if err != nil {
		return "", "", false
	}
	id, secret, ok = strings.Cut(c.Value, ".")
	if !ok || !isUUID(id) || len(secret) < 32 {
		return "", "", false
	}
	return id, secret, true
}

func (p *Pages) forgetPlayer(w http.ResponseWriter, code string) {
	http.SetCookie(w, &http.Cookie{Name: playerCookieName(code), Value: "", Path: "/play/", MaxAge: -1, HttpOnly: true, Secure: p.secure, SameSite: http.SameSiteLaxMode})
}

func (p *Pages) join(w http.ResponseWriter, r *http.Request) {
	kind, code := r.PathValue("kind"), normaliseCode(r.PathValue("code"))
	game, err := p.openGame(r.Context(), code)
	if err != nil || game == nil || str(game["kind"]) != kind {
		render(w, r, 404, web.CodePage("This game has closed, or the code is wrong."))
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	secret := randomSecret()
	var playerID string
	if err := p.anon(r.Context()).RPC("play_join", Row{"p_code": code, "p_name": name, "p_secret": secret}, &playerID); err != nil {
		render(w, r, 200, web.JoinPage(p.joinInfo(r.Context(), game), name, errorText(r.Context(), err)))
		return
	}
	closes := parseTime(game["closes_at"])
	http.SetCookie(w, &http.Cookie{
		Name: playerCookieName(code), Value: playerID + "." + secret, Path: "/play/", Expires: closes,
		HttpOnly: true, Secure: p.secure, SameSite: http.SameSiteLaxMode,
	})
	seeOther(w, r, "/play/"+kind+"/"+code)
}

// ---- Quiz ----------------------------------------------------------------------------------

type playedQuestion struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Prompt   string   `json:"prompt"`
	Options  []string `json:"options"`
	Level    string   `json:"level"`
	Answered bool     `json:"answered"`
	Choice   *int     `json:"choice"`
	Correct  *bool    `json:"correct"`
	Answer   *int     `json:"answer"`
	Why      *string  `json:"why"`
}

type playedQuiz struct {
	Title     string           `json:"title"`
	Name      string           `json:"name"`
	Questions []playedQuestion `json:"questions"`
	Score     int              `json:"score"`
}

func (p *Pages) quiz(w http.ResponseWriter, r *http.Request) {
	code := normaliseCode(r.PathValue("code"))
	game, err := p.openGame(r.Context(), code)
	if err != nil {
		p.failed(w, r, err)
		return
	}
	if game == nil || str(game["kind"]) != "quiz" {
		render(w, r, 404, web.CodePage("This game has closed, or the code is wrong."))
		return
	}
	id, secret, ok := p.playerOf(r, code)
	if !ok {
		if isPart(r) {
			seeOther(w, r, "/play/quiz/"+code)
			return
		}
		render(w, r, 200, web.JoinPage(p.joinInfo(r.Context(), game), "", ""))
		return
	}
	if game["live"] == true {
		p.liveQuiz(w, r, code, id, secret)
		return
	}
	var played playedQuiz
	if err := p.anon(r.Context()).RPC("play_quiz", Row{"p_player_id": id, "p_secret": secret}, &played); err != nil {
		if isCode(err, "not_signed_in") {
			p.forgetPlayer(w, code)
			render(w, r, 200, web.JoinPage(p.joinInfo(r.Context(), game), "", ""))
			return
		}
		p.failed(w, r, err)
		return
	}
	for i, q := range played.Questions {
		if !q.Answered {
			step := web.QuizStep{
				Code: code, Title: played.Title, Name: played.Name, Number: i + 1, Total: len(played.Questions), Score: played.Score,
				Question: web.Question{ID: q.ID, Kind: q.Kind, Prompt: q.Prompt, Options: q.Options, Level: q.Level},
			}
			if isPart(r) {
				render(w, r, 200, web.QuizQuestion(step))
			} else {
				render(w, r, 200, web.QuizPage(step))
			}
			return
		}
	}
	done, err := p.quizDone(r.Context(), code, id, secret, played)
	if err != nil {
		p.failed(w, r, err)
		return
	}
	if isPart(r) {
		render(w, r, 200, web.QuizResults(done))
	} else {
		render(w, r, 200, web.QuizDonePage(done))
	}
}

func (p *Pages) quizDone(ctx context.Context, code, id, secret string, played playedQuiz) (web.QuizDone, error) {
	var ranking []web.RankRow
	var rows []struct {
		Name  string `json:"name"`
		Score int    `json:"score"`
		Me    bool   `json:"me"`
	}
	if err := p.anon(ctx).RPC("play_ranking", Row{"p_player_id": id, "p_secret": secret}, &rows); err != nil {
		return web.QuizDone{}, err
	}
	for _, row := range rows {
		ranking = append(ranking, web.RankRow{Name: row.Name, Score: row.Score, Me: row.Me})
	}
	right := 0
	for _, q := range played.Questions {
		if q.Correct != nil && *q.Correct {
			right++
		}
	}
	return web.QuizDone{Code: code, Title: played.Title, Name: played.Name, Score: played.Score, Right: right, Total: len(played.Questions), Ranking: ranking}, nil
}

func (p *Pages) answerQuiz(w http.ResponseWriter, r *http.Request) {
	code := normaliseCode(r.PathValue("code"))
	id, secret, ok := p.playerOf(r, code)
	if !ok {
		seeOther(w, r, "/play/quiz/"+code)
		return
	}
	questionID := r.FormValue("question")
	choice, err := strconv.Atoi(r.FormValue("choice"))
	if !isUUID(questionID) || err != nil {
		seeOther(w, r, "/play/quiz/"+code)
		return
	}
	db := p.anon(r.Context())
	var result struct {
		Choice  int    `json:"choice"`
		Correct bool   `json:"correct"`
		Answer  int    `json:"answer"`
		Why     string `json:"why"`
		Score   int    `json:"score"`
		Live    bool   `json:"live"`
	}
	if err := db.RPC("play_answer_quiz", Row{"p_player_id": id, "p_secret": secret, "p_question_id": questionID, "p_choice": choice}, &result); err != nil {
		if isCode(err, "not_signed_in") {
			p.forgetPlayer(w, code)
			seeOther(w, r, "/play/quiz/"+code)
			return
		}
		if isCode(err, "rule_broken") { // a live quiz: too late, or paused. Show where it is now.
			p.liveAfterAnswer(w, r, code, id, secret)
			return
		}
		p.failed(w, r, err)
		return
	}
	if result.Live {
		p.liveAfterAnswer(w, r, code, id, secret)
		return
	}
	var played playedQuiz
	if err := db.RPC("play_quiz", Row{"p_player_id": id, "p_secret": secret}, &played); err != nil {
		p.failed(w, r, err)
		return
	}
	feedback := web.QuizFeedback{Code: code, Correct: result.Correct, Why: result.Why, Score: result.Score, Last: true}
	for _, q := range played.Questions {
		if q.ID == questionID {
			if result.Choice < len(q.Options) {
				feedback.Chosen = q.Options[result.Choice]
			}
			if result.Answer < len(q.Options) {
				feedback.Right = q.Options[result.Answer]
			}
		}
		if !q.Answered {
			feedback.Last = false
		}
	}
	if isPart(r) {
		render(w, r, 200, web.QuizAnswered(feedback))
		return
	}
	render(w, r, 200, web.QuizAnsweredPage(played.Title, feedback))
}

// ---- Tour ----------------------------------------------------------------------------------

type playedTour struct {
	Name    string `json:"name"`
	Reached map[string]struct {
		Tasks   []Row             `json:"tasks"`
		Answers map[string]string `json:"answers"`
	} `json:"reached"`
	FinalAnswer *string `json:"final_answer"`
}

// FINAL_ID: the final task's answer is saved under this stop and task id.
const FINAL_ID = "_final"

// squiggles: an answer cut into its sentences, the ones that aren't full sentences marked Bad.
func squiggles(text string) []web.Piece {
	pieces := []web.Piece{}
	at := 0
	for _, part := range checkSentences(text) {
		if part.Start > at {
			pieces = append(pieces, web.Piece{Text: text[at:part.Start]})
		}
		pieces = append(pieces, web.Piece{Text: text[part.Start:part.End], Bad: !part.OK})
		at = part.End
	}
	if at < len(text) {
		pieces = append(pieces, web.Piece{Text: text[at:]})
	}
	return pieces
}

// tourView: the whole tour page for this player. problemStop/problem: a message on one stop.
func (p *Pages) tourView(ctx context.Context, game Row, id, secret, problemStop, problem string) (web.TourPlay, error) {
	var played playedTour
	if err := p.anon(ctx).RPC("play_tour", Row{"p_player_id": id, "p_secret": secret}, &played); err != nil {
		return web.TourPlay{}, err
	}
	meeting, _ := game["meeting_point"].(map[string]any)
	view := web.TourPlay{
		Code: str(game["code"]), Title: str(game["title"]), Description: str(game["description"]), Level: str(game["level"]),
		Name: played.Name, Aim: toInt(game["aim"]), Reached: len(played.Reached),
		MeetingName: str(meeting["name"]), MeetingLat: toFloat(meeting["lat"]), MeetingLng: toFloat(meeting["lng"]),
	}
	stops, _ := game["stops"].([]any)
	view.InOrder, _ = game["in_order"].(bool)
	view.Goal = min(view.Aim, len(stops))
	shownNext := false
	for i, s := range stops {
		stop, _ := s.(map[string]any)
		at, _ := stop["at"].(map[string]any)
		card := web.TourStop{
			ID: str(stop["id"]), Name: str(stop["name"]), Area: str(stop["area"]), Clue: str(stop["clue"]),
			Lat: toFloat(at["lat"]), Lng: toFloat(at["lng"]), RadiusM: toInt(stop["radiusM"]),
		}
		if reached, ok := played.Reached[card.ID]; ok {
			card.Reached = true
			card.Tasks = tourTasks(reached.Tasks, reached.Answers, "")
		}
		if card.ID == problemStop {
			card.Problem = problem
		}
		// Treasure hunt: the stops reached, then the next one; the rest stay a surprise.
		if view.InOrder && !card.Reached {
			if shownNext || i >= view.Goal {
				view.Hidden++
				continue
			}
			shownNext = true
		}
		view.Stops = append(view.Stops, card)
	}
	if final, ok := game["final_task"].(map[string]any); ok {
		view.Final = &web.FinalTask{Prompt: str(final["prompt"]), WordTarget: toInt(final["wordTarget"]), Open: len(played.Reached) >= view.Goal}
		if played.FinalAnswer != nil {
			view.Final.Answer = *played.FinalAnswer
		}
	}
	return view, nil
}

// taskAt: one task of a stop the player has reached (with the game, for drawing the page).
type foundTask struct {
	web.TourTask
	game Row
}

func (p *Pages) taskAt(r *http.Request, code, id, secret, stopID, taskID string) (foundTask, bool) {
	game, err := p.openGame(r.Context(), code)
	if err != nil || game == nil {
		return foundTask{}, false
	}
	view, err := p.tourView(r.Context(), game, id, secret, "", "")
	if err != nil {
		return foundTask{}, false
	}
	for _, s := range view.Stops {
		for _, t := range s.Tasks {
			if s.ID == stopID && t.ID == taskID {
				return foundTask{TourTask: t, game: game}, true
			}
		}
	}
	return foundTask{}, false
}

func tourTasks(tasks []Row, answers map[string]string, savedTask string) []web.TourTask {
	out := []web.TourTask{}
	for _, t := range tasks {
		id := str(t["id"])
		out = append(out, web.TourTask{
			ID: id, Kind: str(t["kind"]), Prompt: str(t["prompt"]), WordTarget: toInt(t["wordTarget"]), Sentences: toInt(t["sentences"]),
			Answer: answers[id], Saved: id == savedTask,
		})
	}
	return out
}

func (p *Pages) tour(w http.ResponseWriter, r *http.Request) {
	code := normaliseCode(r.PathValue("code"))
	game, err := p.openGame(r.Context(), code)
	if err != nil {
		p.failed(w, r, err)
		return
	}
	if game == nil || str(game["kind"]) != "tour" {
		render(w, r, 404, web.CodePage("This game has closed, or the code is wrong."))
		return
	}
	id, secret, ok := p.playerOf(r, code)
	if !ok {
		render(w, r, 200, web.JoinPage(p.joinInfo(r.Context(), game), "", ""))
		return
	}
	view, err := p.tourView(r.Context(), game, id, secret, "", "")
	if err != nil {
		if isCode(err, "not_signed_in") {
			p.forgetPlayer(w, code)
			render(w, r, 200, web.JoinPage(p.joinInfo(r.Context(), game), "", ""))
			return
		}
		p.failed(w, r, err)
		return
	}
	render(w, r, 200, web.TourPage(view))
}

// stopCard answers a stop's card (htmx) or the whole tour page (a plain form post).
func (p *Pages) stopCard(w http.ResponseWriter, r *http.Request, code, stopID, problem string) {
	id, secret, _ := p.playerOf(r, code)
	game, err := p.openGame(r.Context(), code)
	if err != nil || game == nil {
		seeOther(w, r, "/play/tour/"+code)
		return
	}
	view, err := p.tourView(r.Context(), game, id, secret, stopID, problem)
	if err != nil {
		p.failed(w, r, err)
		return
	}
	if !isPart(r) {
		render(w, r, 200, web.TourPage(view))
		return
	}
	for _, s := range view.Stops {
		if s.ID == stopID {
			// The "reached" count at the top changes too (htmx's out-of-band swap).
			w.Header().Set("HX-Trigger", `{"stop-reached":`+strconv.Itoa(view.Reached)+`}`)
			render(w, r, 200, web.StopCard(code, s))
			return
		}
	}
	seeOther(w, r, "/play/tour/"+code)
}

func (p *Pages) reachStop(w http.ResponseWriter, r *http.Request) {
	code := normaliseCode(r.PathValue("code"))
	id, secret, ok := p.playerOf(r, code)
	if !ok {
		seeOther(w, r, "/play/tour/"+code)
		return
	}
	stopID := r.FormValue("stop")
	args := Row{"p_player_id": id, "p_secret": secret, "p_stop_id": stopID, "p_lat": nil, "p_lng": nil, "p_code_word": nil}
	// "Check", or Enter in the code-word box (which presses the form's first button, "I'm here").
	typedCode := strings.TrimSpace(r.FormValue("code_word")) != ""
	if r.FormValue("how") == "code" || (typedCode && r.FormValue("lat") == "") {
		args["p_code_word"] = r.FormValue("code_word")
	} else {
		lat, errLat := strconv.ParseFloat(r.FormValue("lat"), 64)
		lng, errLng := strconv.ParseFloat(r.FormValue("lng"), 64)
		if errLat != nil || errLng != nil {
			p.stopCard(w, r, code, stopID, "Your phone hasn't said where you are yet. Allow location for this page, or type the code word.")
			return
		}
		args["p_lat"], args["p_lng"] = lat, lng
	}
	var tasks []Row
	problem := ""
	if err := p.anon(r.Context()).RPC("play_reach_stop", args, &tasks); err != nil {
		if isCode(err, "not_signed_in") {
			p.forgetPlayer(w, code)
			seeOther(w, r, "/play/tour/"+code)
			return
		}
		problem = errorText(r.Context(), err)
	}
	p.stopCard(w, r, code, stopID, problem)
}

func (p *Pages) answerTask(w http.ResponseWriter, r *http.Request) {
	code := normaliseCode(r.PathValue("code"))
	id, secret, ok := p.playerOf(r, code)
	if !ok {
		seeOther(w, r, "/play/tour/"+code)
		return
	}
	stopID, taskID, answer := r.FormValue("stop"), r.FormValue("task"), r.FormValue("answer")
	if stopID != FINAL_ID {
		if task, ok := p.taskAt(r, code, id, secret, stopID, taskID); ok && task.Sentences > 0 && !sentencesDone(answer, task.Sentences) {
			// Not saved: the sentences that aren't full ones get a squiggly line, and nothing else is said.
			task.Answer, task.Squiggles = answer, squiggles(answer)
			if !isPart(r) {
				view, verr := p.tourView(r.Context(), task.game, id, secret, "", "")
				if verr != nil {
					p.failed(w, r, verr)
					return
				}
				for si := range view.Stops {
					for ti := range view.Stops[si].Tasks {
						if view.Stops[si].ID == stopID && view.Stops[si].Tasks[ti].ID == taskID {
							view.Stops[si].Tasks[ti] = task.TourTask
						}
					}
				}
				render(w, r, 200, web.TourPage(view))
				return
			}
			render(w, r, 200, web.TaskForm(code, stopID, task.TourTask))
			return
		}
	}
	err := p.anon(r.Context()).RPC("play_answer_task", Row{"p_player_id": id, "p_secret": secret, "p_stop_id": stopID, "p_task_id": taskID, "p_answer": answer}, &json.RawMessage{})
	if err != nil && isCode(err, "not_signed_in") {
		p.forgetPlayer(w, code)
		seeOther(w, r, "/play/tour/"+code)
		return
	}
	if !isPart(r) {
		seeOther(w, r, "/play/tour/"+code+"#stop-"+url.PathEscape(stopID))
		return
	}
	game, gerr := p.openGame(r.Context(), code)
	if gerr != nil || game == nil {
		seeOther(w, r, "/play/tour/"+code)
		return
	}
	view, verr := p.tourView(r.Context(), game, id, secret, "", "")
	if verr != nil {
		p.failed(w, r, verr)
		return
	}
	if stopID == FINAL_ID && view.Final != nil {
		final := *view.Final
		final.Saved = err == nil
		if err != nil {
			final.Answer = answer
		}
		render(w, r, 200, web.FinalForm(code, final))
		return
	}
	for _, s := range view.Stops {
		for _, t := range s.Tasks {
			if s.ID == stopID && t.ID == taskID {
				t.Saved = err == nil
				if err != nil {
					t.Answer = answer
				}
				render(w, r, 200, web.TaskForm(code, stopID, t))
				return
			}
		}
	}
	if err != nil {
		p.failed(w, r, err)
		return
	}
	seeOther(w, r, "/play/tour/"+code) // the tour changed meanwhile: show it as it is now
}
