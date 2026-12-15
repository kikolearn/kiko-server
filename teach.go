package main

// The teacher's pages: signing in (Supabase Auth, email + password), their quiz sets, tours,
// marked writing and games, starting a game, and "Allow access?" for an AI assistant.
//
// The teacher's Supabase tokens are kept in two HttpOnly cookies (the short-lived access token
// and the refresh token); every page passes the access token on to Supabase, so row-level
// security decides what they see, exactly as for the web API.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"rsc.io/qr"

	"github.com/kikolearn/kiko-server/web"
)

const (
	ACCESS_COOKIE  = "kiko_teacher"
	REFRESH_COOKIE = "kiko_teacher_refresh"
)

// ---- Supabase Auth (GoTrue) ------------------------------------------------------------------

type authSession struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
}

// authCall sends one request to Supabase Auth and decodes the answer. A refusal comes back as
// a plain-English message (Supabase's own wording for sign-in problems is fine to show).
func (p *Pages) authCall(ctx context.Context, method, path, token string, body, out any) error {
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(ctx, SUPABASE_TIMEOUT)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, p.cfg.SupabaseURL+"/auth/v1"+path, reader)
	if err != nil {
		return err
	}
	setSupabaseHeaders(req, p.cfg, token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return supabaseDown("Sign-in isn't answering. Please try again in a minute.")
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		var problem struct {
			Message string `json:"msg"`
			Error   string `json:"error_description"`
			Text    string `json:"message"`
			Code    any    `json:"error_code"`
		}
		_ = json.Unmarshal(raw, &problem)
		logEventCtx(ctx, "warn", "auth_refused", Row{"path": path, "status": resp.StatusCode, "code": problem.Code})
		message := firstNonEmpty(problem.Message, problem.Error, problem.Text, "That didn't work. Please try again.")
		if resp.StatusCode == 401 || resp.StatusCode == 403 {
			return notSignedIn(message)
		}
		return badInput("%s", message)
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func (p *Pages) keepSession(w http.ResponseWriter, s authSession) {
	maxAge := s.ExpiresIn
	if maxAge <= 0 {
		maxAge = 3600
	}
	http.SetCookie(w, &http.Cookie{Name: ACCESS_COOKIE, Value: s.AccessToken, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: p.secure, SameSite: http.SameSiteLaxMode})
	http.SetCookie(w, &http.Cookie{Name: REFRESH_COOKIE, Value: s.RefreshToken, Path: "/", MaxAge: REFRESH_COOKIE_DAYS * 24 * 3600, HttpOnly: true, Secure: p.secure, SameSite: http.SameSiteLaxMode})
}

func (p *Pages) forgetSession(w http.ResponseWriter) {
	for _, name := range []string{ACCESS_COOKIE, REFRESH_COOKIE} {
		http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: p.secure, SameSite: http.SameSiteLaxMode})
	}
}

// signedIn: who is signed in on this browser (refreshing the token when it has run out), or nil.
func (p *Pages) signedIn(w http.ResponseWriter, r *http.Request) (*Caller, error) {
	if c, err := r.Cookie(ACCESS_COOKIE); err == nil && c.Value != "" {
		caller, err := callerForToken(r.Context(), p.cfg, c.Value)
		if err == nil {
			return caller, nil
		}
		if !isCode(err, "not_signed_in") {
			return nil, err
		}
	}
	c, err := r.Cookie(REFRESH_COOKIE)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	var s authSession
	if err := p.authCall(r.Context(), "POST", "/token?grant_type=refresh_token", "", Row{"refresh_token": c.Value}, &s); err != nil || s.AccessToken == "" {
		p.forgetSession(w)
		return nil, nil
	}
	p.keepSession(w, s)
	return callerForToken(r.Context(), p.cfg, s.AccessToken)
}

// teacher wraps a page that needs a signed-in teacher. Not signed in → the sign-in page, then back.
func (p *Pages) teacher(page func(http.ResponseWriter, *http.Request, *Teacher)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caller, err := p.signedIn(w, r)
		if err != nil {
			p.failed(w, r, err)
			return
		}
		if caller == nil {
			seeOther(w, r, "/teach/sign-in?next="+url.QueryEscape(r.URL.RequestURI()))
			return
		}
		if caller.Teacher == nil {
			p.message(w, r, 403, "Teachers only", "Your account isn't a teacher account on this server. Ask the person who runs it.", "Sign in with another account", "/teach/sign-in")
			return
		}
		page(w, r, caller.Teacher)
	}
}

// safeNext: only a path on this server (never another site) to go back to after signing in.
// Browsers drop tabs and line breaks from an address and read "\\" as "/", so "/<tab>/evil.com"
// would become "//evil.com", another site: any control character or backslash is refused, and what
// is left must parse as a plain path. Java comparison: Spring's "redirect:" needs the same care.
func safeNext(next string) string {
	const fallback = "/teach"
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.Contains(next, "\\") {
		return fallback
	}
	for _, c := range next {
		if c < 0x20 || c == 0x7f {
			return fallback
		}
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") {
		return fallback
	}
	return next
}

func (p *Pages) signInPage(w http.ResponseWriter, r *http.Request) {
	render(w, r, 200, web.SignInPage(web.SignIn{Next: safeNext(r.URL.Query().Get("next"))}))
}

// assistantsPage: which AI assistants can use Kiko, on which plans, with links (no sign-in needed).
func (p *Pages) assistantsPage(w http.ResponseWriter, r *http.Request) {
	render(w, r, 200, web.AssistantsPage(web.ASSISTANTS, p.cfg.PublicURL+"/mcp"))
}

func (p *Pages) signUpPage(w http.ResponseWriter, r *http.Request) {
	render(w, r, 200, web.SignInPage(web.SignIn{Next: safeNext(r.URL.Query().Get("next")), SignUp: true}))
}

func (p *Pages) signIn(w http.ResponseWriter, r *http.Request) {
	next, email := safeNext(r.FormValue("next")), strings.TrimSpace(r.FormValue("email"))
	if !signInAddressLimiter.Allow(callerAddress(p.cfg, r)) || !signInEmailLimiter.Allow(strings.ToLower(email)) {
		p.message(w, r, 429, "One moment", "Lots of sign-in tries just now. Please wait a minute and try again.", "Back", "/teach/sign-in")
		return
	}
	var s authSession
	err := p.authCall(r.Context(), "POST", "/token?grant_type=password", "", Row{"email": email, "password": r.FormValue("password")}, &s)
	if err != nil || s.AccessToken == "" {
		problem := "That email and password don't match."
		if err != nil && !isCode(err, "not_signed_in") && !isCode(err, "rule_broken") {
			problem = errorText(r.Context(), err)
		}
		render(w, r, 200, web.SignInPage(web.SignIn{Next: next, Email: email, Problem: problem}))
		return
	}
	p.keepSession(w, s)
	seeOther(w, r, next)
}

func (p *Pages) signUp(w http.ResponseWriter, r *http.Request) {
	next, email, name := safeNext(r.FormValue("next")), strings.TrimSpace(r.FormValue("email")), strings.TrimSpace(r.FormValue("name"))
	if !signUpLimiter.Allow(callerAddress(p.cfg, r)) {
		p.message(w, r, 429, "One moment", "Lots of new accounts from here just now. Please wait a minute and try again.", "Back", "/teach/sign-in")
		return
	}
	var answer struct {
		authSession
		User *struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	err := p.authCall(r.Context(), "POST", "/signup", "", Row{"email": email, "password": r.FormValue("password"), "data": Row{"display_name": name}}, &answer)
	if err != nil {
		render(w, r, 200, web.SignInPage(web.SignIn{Next: next, Email: email, SignUp: true, Problem: errorText(r.Context(), err)}))
		return
	}
	if answer.AccessToken == "" { // the project wants email confirmation first
		render(w, r, 200, web.SignInPage(web.SignIn{Next: next, Email: email, Notice: "Check your email and open the link we sent, then sign in here."}))
		return
	}
	var role string
	if err := newUserDb(r.Context(), p.cfg, answer.AccessToken).RPC("kiko_become_teacher", Row{"p_display_name": name}, &role); err != nil {
		p.failed(w, r, err)
		return
	}
	p.keepSession(w, answer.authSession)
	if role == "student" {
		p.message(w, r, 403, "Account made", "Your account is ready, but new teacher accounts are switched off on this server. Ask the person who runs it to make you a teacher.", "", "")
		return
	}
	seeOther(w, r, next)
}

func (p *Pages) signOut(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(ACCESS_COOKIE); err == nil && c.Value != "" {
		_ = p.authCall(r.Context(), "POST", "/logout", c.Value, nil, nil)
		forgetToken(c.Value)
	}
	p.forgetSession(w)
	seeOther(w, r, safeNext(firstNonEmpty(r.URL.Query().Get("next"), "/teach/sign-in")))
}

// ---- Home ----------------------------------------------------------------------------------

func (p *Pages) home(w http.ResponseWriter, r *http.Request, t *Teacher) {
	db := newUserDb(r.Context(), p.cfg, t.Token)
	h := web.TeachHome{Name: t.DisplayName, Role: t.Role, MCPURL: p.cfg.PublicURL + "/mcp", APIDocs: p.cfg.PublicURL + "/docs", Guest: isGuest(p.cfg, t)}
	h.Status = p.statusFor(db)
	sets, err := db.Select("quiz_sets", "id,name,levels,quiz_count,created_at", nil, "created_at.desc")
	if err != nil {
		p.failed(w, r, err)
		return
	}
	for _, s := range sets {
		levels := []string{}
		for _, l := range asList(s["levels"]) {
			levels = append(levels, str(l))
		}
		h.QuizSets = append(h.QuizSets, web.QuizSetItem{ID: str(s["id"]), Name: str(s["name"]), Levels: strings.Join(levels, ", "), Quizzes: toInt(s["quiz_count"]), Created: parseTime(s["created_at"])})
	}
	tours, err := db.Select("tours", "id,title,level,stops,created_at", nil, "created_at.desc")
	if err != nil {
		p.failed(w, r, err)
		return
	}
	for _, t := range tours {
		h.Tours = append(h.Tours, web.TourItem{ID: str(t["id"]), Title: str(t["title"]), Level: str(t["level"]), Stops: len(asList(t["stops"])), Created: parseTime(t["created_at"])})
	}
	games, err := db.Select("games", "code,kind,title,closes_at,players(count)", Filters{"limit": strconv.Itoa(HOME_GAMES)}, "created_at.desc")
	if err != nil {
		p.failed(w, r, err)
		return
	}
	for _, g := range games {
		closes := parseTime(g["closes_at"])
		h.Games = append(h.Games, web.GameItem{Code: str(g["code"]), Kind: str(g["kind"]), Title: str(g["title"]), Players: embeddedCount(g["players"]), Open: closes.After(time.Now()), Closes: closes})
	}
	classSets, err := db.Select("class_sets", "id,title,level,page_count,created_at", nil, "created_at.desc")
	if err != nil {
		p.failed(w, r, err)
		return
	}
	for _, c := range classSets {
		h.ClassSets = append(h.ClassSets, web.ClassSetItem{ID: str(c["id"]), Title: firstNonEmpty(str(c["title"]), "Marked writing"), Level: str(c["level"]), Students: toInt(c["page_count"]), Created: parseTime(c["created_at"])})
	}
	questionSets, err := listQuestionSets(db, p.cfg.AppURL, t.UserID, "")
	if err != nil {
		p.failed(w, r, err)
		return
	}
	for _, s := range questionSets {
		levels := []string{}
		for _, l := range asList(s["levels"]) {
			levels = append(levels, str(l))
		}
		if s["active"] == false {
			continue
		}
		h.QuestionSets = append(h.QuestionSets, web.QuestionSetItem{
			ID: str(s["id"]), Name: str(s["name"]), Levels: strings.Join(levels, ", "),
			Questions: toInt(s["question_count"]), Pick: s["kind"] == "pick",
		})
	}
	for _, q := range h.QuizSets {
		if strings.HasPrefix(q.Name, "Example") {
			h.ExampleQuizID = q.ID
			break
		}
	}
	if h.ExampleQuizID == "" && len(h.QuizSets) > 0 {
		h.ExampleQuizID = h.QuizSets[len(h.QuizSets)-1].ID // the oldest
	}
	render(w, r, 200, web.TeachHomePage(h))
}

// statusFor: has this teacher's AI assistant connected yet, and made anything? (kiko_my_milestones)
// A database without the milestones (an older copy) just shows "not connected yet".
func (p *Pages) statusFor(db *UserDb) web.HomeStatus {
	reached := []string{}
	_ = db.RPC("kiko_my_milestones", nil, &reached)
	return web.HomeStatus{
		Connected: slices.Contains(reached, "assistant_used"),
		Made:      slices.Contains(reached, "made_something"),
	}
}

// homeStatus is the "Add Kiko to your AI assistant" status box, asked for again every few seconds
// until the assistant has made something. When that first thing arrives, the whole page reloads
// to show it (HX-Refresh).
func (p *Pages) homeStatus(w http.ResponseWriter, r *http.Request, t *Teacher) {
	status := p.statusFor(newUserDb(r.Context(), p.cfg, t.Token))
	if status.Made && r.URL.Query().Get("made") != "1" {
		w.Header().Set("HX-Refresh", "true")
	}
	render(w, r, 200, web.AssistantStatus(status))
}

// ---- Try it now (PUBLIC_DEMO only) -----------------------------------------------------------

// GUEST_EMAIL_DOMAIN marks the throwaway accounts made by "Try it now". They have no password
// anyone knows, so they can't connect an assistant; the demo deletes them after a day.
const (
	GUEST_EMAIL_PREFIX = "kiko-guest-"
	GUEST_EMAIL_DOMAIN = "guest.invalid"
	GUEST_NAME         = "Guest teacher"
	// How many guest accounts one internet address may make a minute.
	GUESTS_PER_MINUTE = 3
	// Password tries a minute, per internet address and per email (penetration test, 15 Dec 2026:
	// there was no limit, so a password could be guessed hundreds of times a minute).
	SIGN_INS_PER_MINUTE = 10
	// New accounts one internet address may make a minute.
	SIGN_UPS_PER_MINUTE = 3
)

var (
	signInAddressLimiter = newMinuteLimiter(SIGN_INS_PER_MINUTE)
	signInEmailLimiter   = newMinuteLimiter(SIGN_INS_PER_MINUTE)
	signUpLimiter        = newMinuteLimiter(SIGN_UPS_PER_MINUTE)
)

var guestLimiter = newMinuteLimiter(GUESTS_PER_MINUTE)

func isGuest(cfg Config, t *Teacher) bool {
	return cfg.PublicDemo && strings.HasPrefix(t.Username, GUEST_EMAIL_PREFIX)
}

// tryIt makes a guest teacher account (with the example quiz and tour) and signs this browser in.
func (p *Pages) tryIt(w http.ResponseWriter, r *http.Request) {
	if !guestLimiter.Allow(callerAddress(p.cfg, r)) {
		p.message(w, r, 429, "One moment", "Lots of tries from here just now. Please wait a minute and try again.", "Back", "/teach/sign-in")
		return
	}
	email := GUEST_EMAIL_PREFIX + randomHex(6) + "@" + GUEST_EMAIL_DOMAIN
	var answer authSession
	if err := p.authCall(r.Context(), "POST", "/signup", "", Row{"email": email, "password": randomHex(24), "data": Row{"display_name": GUEST_NAME}}, &answer); err != nil || answer.AccessToken == "" {
		p.message(w, r, 503, "That didn't work", "We couldn't start a try-out just now. Please make a free account instead.", "Make a free account", "/teach/sign-in")
		return
	}
	var role string
	if err := newUserDb(r.Context(), p.cfg, answer.AccessToken).RPC("kiko_become_teacher", Row{"p_display_name": GUEST_NAME}, &role); err != nil {
		p.failed(w, r, err)
		return
	}
	p.keepSession(w, answer)
	seeOther(w, r, "/teach")
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

// embeddedCount reads PostgREST's "players(count)": [{"count": 3}].
func embeddedCount(v any) int {
	for _, item := range asList(v) {
		if m, ok := item.(map[string]any); ok {
			return toInt(m["count"])
		}
	}
	return 0
}

// ---- A quiz set, a tour, marked writing ------------------------------------------------------

func (p *Pages) quizSet(w http.ResponseWriter, r *http.Request, t *Teacher) {
	id := r.PathValue("id")
	if !isUUID(id) {
		p.message(w, r, 404, "Not found", "There's no such quiz set.", "Back", "/teach")
		return
	}
	set, err := getQuizSet(newUserDb(r.Context(), p.cfg, t.Token), p.cfg.AppURL, id)
	if err != nil {
		p.failed(w, r, err)
		return
	}
	view := web.QuizSetView{CanShowcase: t.Role == "admin", ID: id, Name: str(set["name"]), Grammar: map[string]string{}}
	if grammar, ok := set["grammar"].(map[string]any); ok {
		for level, text := range grammar {
			view.Grammar[level] = str(text)
		}
	}
	quizzes, _ := set["quizzes"].([]Row)
	for _, q := range quizzes {
		quiz := web.TeacherQuiz{Number: toInt(q["quiz"])}
		questions, _ := q["questions"].([]Row)
		for _, question := range questions {
			options := []string{}
			for _, o := range asList(question["options"]) {
				options = append(options, str(o))
			}
			quiz.Questions = append(quiz.Questions, web.TeacherQuestion{
				Kind: str(question["kind"]), Level: str(question["level"]), Prompt: str(question["prompt"]),
				Options: options, Answer: toInt(question["answer"]), Why: str(question["why"]),
			})
		}
		if len(quiz.Questions) > 0 {
			view.Quizzes = append(view.Quizzes, quiz)
		}
	}
	render(w, r, 200, web.QuizSetPage(t.DisplayName, view))
}

func (p *Pages) tourPage(w http.ResponseWriter, r *http.Request, t *Teacher) {
	id := r.URL.Query().Get("tour")
	if !isUUID(id) {
		seeOther(w, r, "/teach")
		return
	}
	row, err := newUserDb(r.Context(), p.cfg, t.Token).SelectOne("tours", TOUR_COLUMNS, Filters{"id": "eq." + id}, "tour")
	if err != nil {
		p.failed(w, r, err)
		return
	}
	meeting, _ := row["meeting_point"].(map[string]any)
	view := web.TourView{CanShowcase: t.Role == "admin", ID: id, Title: str(row["title"]), Description: str(row["description"]), Level: str(row["level"]), Aim: toInt(row["aim"]), MeetingName: str(meeting["name"])}
	for _, s := range asList(row["stops"]) {
		stop, _ := s.(map[string]any)
		at, _ := stop["at"].(map[string]any)
		ts := web.TeacherStop{Name: str(stop["name"]), Area: str(stop["area"]), Clue: str(stop["clue"]), Lat: toFloat(at["lat"]), Lng: toFloat(at["lng"]), RadiusM: toInt(stop["radiusM"]), BackupCode: str(stop["backupCode"])}
		for _, task := range asList(stop["tasks"]) {
			m, _ := task.(map[string]any)
			ts.Tasks = append(ts.Tasks, web.TourTask{ID: str(m["id"]), Kind: str(m["kind"]), Prompt: str(m["prompt"])})
		}
		view.Stops = append(view.Stops, ts)
	}
	render(w, r, 200, web.TourTeachPage(t.DisplayName, view))
}

func (p *Pages) classSet(w http.ResponseWriter, r *http.Request, t *Teacher) {
	id := r.PathValue("id")
	if !isUUID(id) {
		seeOther(w, r, "/teach")
		return
	}
	db := newUserDb(r.Context(), p.cfg, t.Token)
	set, err := db.SelectOne("class_sets", "id,title,level,task", Filters{"id": "eq." + id}, "class set")
	if err != nil {
		p.failed(w, r, err)
		return
	}
	pages, err := db.Select("class_set_pages", "student_name,cefr_level,feedback,transcript,edited_text,continues_page", Filters{"set_id": "eq." + id}, "page_number.asc")
	if err != nil {
		p.failed(w, r, err)
		return
	}
	view := web.ClassSetView{ID: id, Title: firstNonEmpty(str(set["title"]), "Marked writing"), Level: str(set["level"]), Task: str(set["task"])}
	for _, page := range pages {
		if page["continues_page"] != nil {
			continue
		}
		feedback, _ := page["feedback"].(map[string]any)
		student := web.ClassSetStudent{
			Name: str(page["student_name"]), Level: str(page["cefr_level"]), Summary: str(feedback["summary"]),
			Text: firstNonEmpty(str(page["edited_text"]), str(page["transcript"])),
		}
		for _, c := range asList(feedback["criteria"]) {
			m, _ := c.(map[string]any)
			student.Areas = append(student.Areas, web.AreaLevel{Area: str(m["name"]), Level: str(m["level"]), Comment: str(m["comment"])})
		}
		for _, c := range asList(feedback["corrections"]) {
			m, _ := c.(map[string]any)
			student.Problems = append(student.Problems, web.CorrectionView{Original: str(m["original"]), Corrected: str(m["corrected"]), Explanation: str(m["explanation"])})
		}
		view.Students = append(view.Students, student)
	}
	render(w, r, 200, web.ClassSetPage(t.DisplayName, view))
}

// ---- Games ---------------------------------------------------------------------------------

func (p *Pages) startGame(w http.ResponseWriter, r *http.Request, t *Teacher) {
	quiz, _ := strconv.Atoi(r.FormValue("quiz"))
	hours, err := strconv.Atoi(r.FormValue("hours"))
	if err != nil {
		hours = DEFAULT_GAME_HOURS
	}
	live := r.FormValue("pace") == "live"
	game, err := startGame(newUserDb(r.Context(), p.cfg, t.Token), p.cfg, r.FormValue("kind"), r.FormValue("id"), quiz, hours, live, questionSeconds(r.FormValue("seconds")))
	if err != nil {
		p.failed(w, r, err)
		return
	}
	seeOther(w, r, "/teach/games/"+str(game["code"]))
}

func (p *Pages) closeGame(w http.ResponseWriter, r *http.Request, t *Teacher) {
	code := normaliseCode(r.PathValue("code"))
	if gameCode.MatchString(code) {
		if _, err := newUserDb(r.Context(), p.cfg, t.Token).Update("games", Filters{"code": "eq." + code}, Row{"closes_at": time.Now().UTC().Format(time.RFC3339)}, "game"); err != nil {
			p.failed(w, r, err)
			return
		}
	}
	seeOther(w, r, "/teach/games/"+code)
}

// lockGame: stop new players joining (locked=on), or let them join again (locked=off).
func (p *Pages) lockGame(w http.ResponseWriter, r *http.Request, t *Teacher) {
	code := normaliseCode(r.PathValue("code"))
	if gameCode.MatchString(code) {
		locked := r.FormValue("locked") == "on"
		if _, err := newUserDb(r.Context(), p.cfg, t.Token).Update("games", Filters{"code": "eq." + code}, Row{"locked": locked}, "game"); err != nil {
			p.failed(w, r, err)
			return
		}
	}
	seeOther(w, r, "/teach/games/"+code)
}

// removePlayer takes a player (and their answers) out of one of the teacher's games.
func (p *Pages) removePlayer(w http.ResponseWriter, r *http.Request, t *Teacher) {
	code, id := normaliseCode(r.PathValue("code")), r.PathValue("id")
	if gameCode.MatchString(code) && isUUID(id) {
		db := newUserDb(r.Context(), p.cfg, t.Token)
		game, err := db.SelectOne("games", "id", Filters{"code": "eq." + code}, "game")
		if err == nil {
			err = db.Delete("players", Filters{"id": "eq." + id, "game_id": "eq." + str(game["id"])}, "player")
		}
		if err != nil && !isCode(err, "not_found") { // already removed: fine
			p.failed(w, r, err)
			return
		}
	}
	seeOther(w, r, "/teach/games/"+code)
}

func (p *Pages) game(w http.ResponseWriter, r *http.Request, t *Teacher) {
	code := normaliseCode(r.PathValue("code"))
	if !gameCode.MatchString(code) {
		seeOther(w, r, "/teach")
		return
	}
	view, err := gameResults(newUserDb(r.Context(), p.cfg, t.Token), p.cfg, code)
	if err != nil {
		p.failed(w, r, err)
		return
	}
	if view.Live && r.URL.Query().Get("part") != "1" {
		p.liveBoard(w, r, t, view)
		return
	}
	if isPart(r) {
		render(w, r, 200, web.GameResults(view))
		return
	}
	render(w, r, 200, web.GamePage(t.DisplayName, view))
}

// gameResults: a game and how every player is doing, as the teacher sees it (RLS: their own only).
func gameResults(db *UserDb, cfg Config, code string) (web.GameView, error) {
	game, err := db.SelectOne("games", "id,code,kind,title,closes_at,locked,live,quiz_set_id,quiz,tour_id", Filters{"code": "eq." + code}, "game")
	if err != nil {
		return web.GameView{}, err
	}
	closes := parseTime(game["closes_at"])
	view := web.GameView{
		Code: code, Kind: str(game["kind"]), Title: str(game["title"]), PlayURL: playURL(cfg, code),
		QRSVG: qrSVG(playURL(cfg, code)), Open: closes.After(time.Now()), Closes: closes, Locked: game["locked"] == true, Live: game["live"] == true,
	}
	if view.Kind == "quiz" {
		questions, err := db.Select("quiz_questions", "id", Filters{"set_id": "eq." + str(game["quiz_set_id"]), "quiz": "eq." + str(game["quiz"])}, "")
		if err != nil {
			return view, err
		}
		view.Total = len(questions)
		players, err := db.Select("players", "id,name,joined_at,quiz_answers(points)", Filters{"game_id": "eq." + str(game["id"])}, "joined_at.asc")
		if err != nil {
			return view, err
		}
		for _, pl := range players {
			result := web.PlayerResult{ID: str(pl["id"]), Name: str(pl["name"])}
			for _, a := range asList(pl["quiz_answers"]) {
				m, _ := a.(map[string]any)
				result.Done++
				result.Score += toInt(m["points"])
			}
			view.Players = append(view.Players, result)
		}
		sort.SliceStable(view.Players, func(i, j int) bool { return view.Players[i].Score > view.Players[j].Score })
		return view, nil
	}
	tour, err := db.SelectOne("tours", "aim,stops", Filters{"id": "eq." + str(game["tour_id"])}, "tour")
	if err != nil {
		return view, err
	}
	view.Total = toInt(tour["aim"])
	stopNames, taskNames := map[string]string{}, map[string]string{}
	for _, s := range asList(tour["stops"]) {
		stop, _ := s.(map[string]any)
		stopNames[str(stop["id"])] = str(stop["name"])
		for _, task := range asList(stop["tasks"]) {
			m, _ := task.(map[string]any)
			taskNames[str(stop["id"])+"/"+str(m["id"])] = str(m["prompt"])
		}
	}
	players, err := db.Select("players", "id,name,joined_at,tour_visits(stop_id),tour_answers(stop_id,task_id,answer)", Filters{"game_id": "eq." + str(game["id"])}, "joined_at.asc")
	if err != nil {
		return view, err
	}
	for _, pl := range players {
		result := web.PlayerResult{ID: str(pl["id"]), Name: str(pl["name"]), Done: len(asList(pl["tour_visits"]))}
		for _, a := range asList(pl["tour_answers"]) {
			m, _ := a.(map[string]any)
			stop := str(m["stop_id"])
			result.Answers = append(result.Answers, web.TourAnswerView{Stop: firstNonEmpty(stopNames[stop], stop), Task: taskNames[stop+"/"+str(m["task_id"])], Answer: str(m["answer"])})
		}
		view.Players = append(view.Players, result)
	}
	return view, nil
}

func playURL(cfg Config, code string) string { return cfg.PublicURL + "/play/" + code }

// qrSVG draws a QR code of text as an <svg> (one path, so it stays small).
func qrSVG(text string) string {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return ""
	}
	var path strings.Builder
	for y := 0; y < code.Size; y++ {
		for x := 0; x < code.Size; x++ {
			if code.Black(x, y) {
				fmt.Fprintf(&path, "M%d %dh1v1h-1z", x, y)
			}
		}
	}
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="-2 -2 %d %d" shape-rendering="crispEdges" role="img" aria-label="QR code"><path fill="#000" d="%s"/></svg>`,
		code.Size+4, code.Size+4, path.String())
}

// ---- "Allow access?" (OAuth consent) ---------------------------------------------------------

type authorization struct {
	AuthorizationID string `json:"authorization_id"`
	RedirectURI     string `json:"redirect_uri"`
	RedirectURL     string `json:"redirect_url"` // already allowed: go straight back
	Client          struct {
		Name string `json:"name"`
		URI  string `json:"uri"`
	} `json:"client"`
}

func (p *Pages) consentPage(w http.ResponseWriter, r *http.Request, t *Teacher) {
	id := r.URL.Query().Get("authorization_id")
	var a authorization
	if err := p.authCall(r.Context(), "GET", "/oauth/authorizations/"+url.PathEscape(id), t.Token, nil, &a); err != nil {
		p.message(w, r, 400, "This request has expired", "Please start again in your AI assistant.", "", "")
		return
	}
	if a.AuthorizationID == "" && a.RedirectURL != "" {
		http.Redirect(w, r, a.RedirectURL, http.StatusSeeOther)
		return
	}
	site := a.RedirectURI
	if u, err := url.Parse(a.RedirectURI); err == nil {
		site = u.Host
	}
	render(w, r, 200, web.ConsentPage(web.Consent{
		AuthorizationID: a.AuthorizationID, Client: firstNonEmpty(a.Client.Name, "An app"), ClientSite: a.Client.URI,
		RedirectTo: site, Teacher: t.DisplayName, Assistant: web.AssistantForSite(site),
	}))
}

func (p *Pages) consent(w http.ResponseWriter, r *http.Request, t *Teacher) {
	id, action := r.FormValue("authorization_id"), r.FormValue("action")
	if action != "approve" {
		action = "deny"
	}
	var answer struct {
		RedirectURL string `json:"redirect_url"`
	}
	if err := p.authCall(r.Context(), "POST", "/oauth/authorizations/"+url.PathEscape(id)+"/consent", t.Token, Row{"action": action}, &answer); err != nil || answer.RedirectURL == "" {
		p.message(w, r, 400, "That didn't work", "This request may have expired. Please start again in your AI assistant.", "", "")
		return
	}
	if action == "approve" {
		noteAssistantUsed(newUserDb(r.Context(), p.cfg, t.Token), t.UserID)
	}
	http.Redirect(w, r, answer.RedirectURL, http.StatusSeeOther)
}

// ---- Stats (admins) -------------------------------------------------------------------------

// MILESTONE_NAMES are the plain-English names of the steps new teachers take (kiko_milestones).
var MILESTONE_NAMES = map[string]string{
	"signed_up":      "Made an account",
	"assistant_used": "Connected an AI assistant",
	"made_something": "Made their own quiz, tour or question set",
	"game_started":   "Started a game",
	"player_joined":  "Someone joined their game",
}

// stats shows admins how far new teachers get (database function kiko_milestone_counts).
func (p *Pages) stats(w http.ResponseWriter, r *http.Request, t *Teacher) {
	if t.Role != "admin" {
		p.failed(w, r, notAllowed("Only admins can see these numbers."))
		return
	}
	db := newUserDb(r.Context(), p.cfg, t.Token)
	rows := []Row{}
	if err := db.RPC("kiko_milestone_counts", nil, &rows); err != nil {
		p.failed(w, r, err)
		return
	}
	v := web.StatsView{}
	for _, row := range rows {
		key := str(row["milestone"])
		v.Rows = append(v.Rows, web.StatsRow{
			Name: firstNonEmpty(MILESTONE_NAMES[key], key), Week: toInt(row["last_7_days"]),
			Month: toInt(row["last_30_days"]), Ever: toInt(row["ever"]),
		})
	}
	render(w, r, 200, web.StatsPage(t.DisplayName, v))
}
