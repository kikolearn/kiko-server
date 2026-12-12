package main

// Question set pages: /question-sets/{id} (the teacher's own view of a set: its questions,
// follow-ups and share link, "Show on the board") and /question-sets/shared/{code} (anyone with a
// share link sees the set; a signed-in teacher copies it). These are the links the question set
// tools give back when APP_URL is this server (the default).

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/kikolearn/kiko-server/web"
)

var shareCode = regexp.MustCompile(`^[A-Z2-9]{8}$`)

func setLevels(row Row) string {
	levels := []string{}
	for _, l := range asList(row["levels"]) {
		levels = append(levels, str(l))
	}
	return strings.Join(levels, ", ")
}

func setQuestionViews(rows []Row) []web.SetQuestionView {
	out := []web.SetQuestionView{}
	for _, q := range rows {
		view := web.SetQuestionView{Text: str(q["text"]), Level: str(q["level"]), Off: q["active"] == false}
		for _, f := range asList(q["follow_ups"]) {
			view.FollowUps = append(view.FollowUps, str(f))
		}
		out = append(out, view)
	}
	return out
}

func (p *Pages) questionSet(w http.ResponseWriter, r *http.Request, t *Teacher) {
	id := r.PathValue("id")
	if !isUUID(id) {
		p.message(w, r, 404, "Not found", "There's no such question set.", "Back", "/teach")
		return
	}
	set, err := getQuestionSet(newUserDb(r.Context(), p.cfg, t.Token), p.cfg.AppURL, t.UserID, id)
	if err != nil {
		p.failed(w, r, err)
		return
	}
	rows, _ := set["questions"].([]Row)
	view := web.QuestionSetView{
		CanShowcase: t.Role == "admin" && set["kind"] != "pick",
		ID:          id, Name: str(set["name"]), Purpose: str(set["purpose"]), Levels: setLevels(set),
		Sharing: str(set["sharing"]), ShareLink: str(set["share_link"]), CopiedFrom: str(set["copied_from_name"]),
		Pick: set["kind"] == "pick", Questions: setQuestionViews(rows),
	}
	render(w, r, 200, web.QuestionSetPage(t.DisplayName, view))
}

// sharedSet: anyone may open a share link (even before signing in).
func (p *Pages) sharedSet(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(strings.TrimSpace(r.PathValue("code")))
	if !shareCode.MatchString(code) {
		p.message(w, r, 404, "Not found", "There's no shared question set with that code.", "Home", "/teach")
		return
	}
	var set Row
	if err := p.anon(r.Context()).RPC("question_set_by_code", Row{"p_code": code}, &set); err != nil {
		p.failed(w, r, err)
		return
	}
	if set == nil {
		p.message(w, r, 404, "Not found", "There's no shared question set with that code. It may have been made private.", "Home", "/teach")
		return
	}
	questions := []Row{}
	for _, q := range asList(set["questions"]) {
		if m, ok := q.(map[string]any); ok {
			questions = append(questions, Row(m))
		}
	}
	view := web.SharedSetView{
		Code: code, Name: str(set["name"]), Purpose: str(set["purpose"]), Levels: setLevels(set),
		Owner: str(set["owner_name"]), Questions: setQuestionViews(questions),
	}
	teacher := ""
	if caller, err := p.signedIn(w, r); err == nil && caller != nil && caller.Teacher != nil {
		teacher = caller.Teacher.DisplayName
		view.CanCopy = true
	}
	render(w, r, 200, web.SharedSetPage(teacher, view))
}

func (p *Pages) copySharedSet(w http.ResponseWriter, r *http.Request, t *Teacher) {
	code := strings.ToUpper(strings.TrimSpace(r.PathValue("code")))
	if !shareCode.MatchString(code) {
		p.message(w, r, 404, "Not found", "There's no shared question set with that code.", "Back", "/teach")
		return
	}
	set, err := copyQuestionSet(newUserDb(r.Context(), p.cfg, t.Token), p.cfg.AppURL, t.UserID, code)
	if err != nil {
		p.failed(w, r, err)
		return
	}
	seeOther(w, r, "/question-sets/"+str(set["id"]))
}
