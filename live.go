package main

// Live quizzes: everyone on the same question at the same time, like a classroom quiz show.
// The database runs the game (supabase/migrations/..._live_quiz.sql): play_live is what a phone
// shows, kiko_live_board what the teacher's screen shows, kiko_live_control the teacher's
// buttons. Phones and the teacher's screen ask again every couple of seconds (htmx); when
// nothing has changed the answer is "204 No Content" and the page stays as it is.

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/kikolearn/kiko-server/web"
)

// ===========================================================================
// Settings
// ===========================================================================

const (
	// Seconds per question a teacher can choose for a live quiz, and the default.
	DEFAULT_QUESTION_SECONDS = 20
)

var QUESTION_SECONDS = []int{10, 20, 30, 45, 60}

// ===========================================================================

func init() {
	web.QuestionSeconds, web.DefaultQuestionSeconds = QUESTION_SECONDS, DEFAULT_QUESTION_SECONDS
}

// liveState: what play_live and kiko_live_board answer.
type liveState struct {
	Stage    string `json:"stage"` // lobby, question, answer, end
	Number   int    `json:"number"`
	Total    int    `json:"total"`
	Seconds  int    `json:"seconds"`
	MsLeft   int    `json:"ms_left"`
	Paused   bool   `json:"paused"`
	Auto     bool   `json:"auto"`
	Answered int    `json:"answered"`
	Players  int    `json:"players"`
	Question *struct {
		ID      string   `json:"id"`
		Kind    string   `json:"kind"`
		Prompt  string   `json:"prompt"`
		Options []string `json:"options"`
		Level   string   `json:"level"`
		Answer  *int     `json:"answer"`
		Why     *string  `json:"why"`
		Counts  []int    `json:"counts"`
	} `json:"question"`
	Top []struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Score int    `json:"score"`
		Place int    `json:"place"`
	} `json:"top"`
	// A player's own view
	Title   string   `json:"title"`
	Name    string   `json:"name"`
	Me      string   `json:"me"`
	Score   int      `json:"score"`
	Place   int      `json:"place"`
	Choice  *int     `json:"choice"`
	Correct *bool    `json:"correct"`
	Gained  *int     `json:"gained"`
	Streak  *int     `json:"streak"`
	Right   *int     `json:"right"`
	Lobby   []string `json:"lobby"`
	// The teacher's view
	Open bool `json:"open"`
	Who  []struct {
		Name     string `json:"name"`
		Answered bool   `json:"answered"`
	} `json:"who"`
}

// view turns the database's answer into what the templates show.
func (s liveState) view(code string) web.LiveView {
	v := web.LiveView{
		Code: code, Title: s.Title, Name: s.Name, Stage: s.Stage, Number: s.Number, Total: s.Total,
		Seconds: s.Seconds, MsLeft: s.MsLeft, Paused: s.Paused, Auto: s.Auto, Answered: s.Answered, Players: s.Players,
		Score: s.Score, Place: s.Place, Choice: -1, Answer: -1, Lobby: s.Lobby, Open: s.Open,
	}
	if q := s.Question; q != nil {
		v.Question = web.Question{ID: q.ID, Kind: q.Kind, Prompt: q.Prompt, Options: q.Options, Level: q.Level}
		if q.Answer != nil {
			v.Answer = *q.Answer
		}
		if q.Why != nil {
			v.Why = *q.Why
		}
		v.Counts = q.Counts
	}
	if s.Choice != nil {
		v.Choice = *s.Choice
	}
	v.Correct = s.Correct != nil && *s.Correct
	if s.Gained != nil {
		v.Gained = *s.Gained
	}
	if s.Streak != nil {
		v.Streak = *s.Streak
	}
	if s.Right != nil {
		v.Right = *s.Right
	}
	for _, r := range s.Top {
		v.Top = append(v.Top, web.LiveRank{Name: r.Name, Score: r.Score, Place: r.Place, Me: s.Me != "" && r.ID == s.Me})
	}
	if s.Me != "" && !slices.ContainsFunc(v.Top, func(r web.LiveRank) bool { return r.Me }) {
		v.Mine = &web.LiveRank{Name: s.Name, Score: s.Score, Place: s.Place, Me: true}
	}
	for _, w := range s.Who {
		v.Who = append(v.Who, web.LiveWho{Name: w.Name, Answered: w.Answered})
	}
	// Changes that need a new page. The clocks count down in the browser (live.js), so they are
	// left out; the "who has answered" counts are in, so the waiting screens update.
	v.Key = fmt.Sprintf("%s.%d.%t.%t.%d.%d.%d", s.Stage, s.Number, s.Paused, s.Auto, v.Choice, s.Answered, s.Players)
	return v
}

// liveQuiz: a player's page in a live quiz (already joined).
func (p *Pages) liveQuiz(w http.ResponseWriter, r *http.Request, code, id, secret string) {
	var s liveState
	if err := p.anon(r.Context()).RPC("play_live", Row{"p_player_id": id, "p_secret": secret}, &s); err != nil {
		if isCode(err, "not_signed_in") {
			p.forgetPlayer(w, code)
			seeOther(w, r, "/play/quiz/"+code)
			return
		}
		p.failed(w, r, err)
		return
	}
	v := s.view(code)
	if !isPart(r) {
		render(w, r, 200, web.LivePage(v))
		return
	}
	if r.URL.Query().Get("seen") == v.Key {
		w.WriteHeader(http.StatusNoContent) // nothing new: htmx leaves the page as it is
		return
	}
	render(w, r, 200, web.LivePart(v))
}

// liveAfterAnswer: after a player taps an answer in a live quiz, the page as it is now.
func (p *Pages) liveAfterAnswer(w http.ResponseWriter, r *http.Request, code, id, secret string) {
	if r.Header.Get("HX-Request") != "true" {
		seeOther(w, r, "/play/quiz/"+code) // no JavaScript: a normal page load
		return
	}
	p.liveQuiz(w, r, code, id, secret)
}

// liveBoard: the teacher's screen for a live quiz (the whole page, or ?part=board).
func (p *Pages) liveBoard(w http.ResponseWriter, r *http.Request, t *Teacher, game web.GameView) {
	var s liveState
	if err := newUserDb(r.Context(), p.cfg, t.Token).RPC("kiko_live_board", Row{"p_code": game.Code}, &s); err != nil {
		p.failed(w, r, err)
		return
	}
	v := s.view(game.Code)
	v.Title, v.PlayURL, v.QRSVG = game.Title, game.PlayURL, game.QRSVG
	if r.URL.Query().Get("part") != "board" {
		render(w, r, 200, web.LiveGamePage(t.DisplayName, v, game))
		return
	}
	if r.URL.Query().Get("seen") == v.Key {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	render(w, r, 200, web.LiveBoard(v))
}

// liveControl: the teacher's buttons (start, skip, next, pause, resume, auto_on, auto_off).
func (p *Pages) liveControl(w http.ResponseWriter, r *http.Request, t *Teacher) {
	code := normaliseCode(r.PathValue("code"))
	if !gameCode.MatchString(code) {
		seeOther(w, r, "/teach")
		return
	}
	var s liveState
	if err := newUserDb(r.Context(), p.cfg, t.Token).RPC("kiko_live_control", Row{"p_code": code, "p_action": r.FormValue("action")}, &s); err != nil {
		p.failed(w, r, err)
		return
	}
	if r.Header.Get("HX-Request") != "true" {
		seeOther(w, r, "/teach/games/"+code)
		return
	}
	// The board part needs the game's title and QR code too: show the page as it is now.
	game, err := gameResults(newUserDb(r.Context(), p.cfg, t.Token), p.cfg, code)
	if err != nil {
		p.failed(w, r, err)
		return
	}
	v := s.view(code)
	v.Title, v.PlayURL, v.QRSVG = game.Title, game.PlayURL, game.QRSVG
	render(w, r, 200, web.LiveBoard(v))
}

// questionSeconds: the seconds a form or tool asked for, or the default.
func questionSeconds(text string) int {
	if n, err := strconv.Atoi(text); err == nil {
		return n
	}
	return DEFAULT_QUESTION_SECONDS
}
