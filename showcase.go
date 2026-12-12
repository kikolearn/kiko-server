package main

// The showcase: a few hand-picked quizzes, tours and question sets that anyone can try from a link
// that never closes. /showcase lists them; /s/{name} opens one (a quiz or tour game, or a question
// set's share page). An admin adds one with "Add to showcase" on its page: the database copies it
// into the showcase owner's account (supabase/migrations/20261212200000_showcase.sql), so the
// original can change or go without breaking a posted link.

import (
	"context"
	"net/http"
	"net/url"
	"regexp"

	"github.com/kikolearn/kiko-server/web"
)

var showcaseSlug = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

var showcaseKinds = map[string]bool{"quiz": true, "tour": true, "question_set": true}

type showcaseRow struct {
	Slug      string  `json:"slug"`
	Kind      string  `json:"kind"`
	Title     string  `json:"title"`
	Summary   string  `json:"summary"`
	Level     string  `json:"level"`
	Size      int     `json:"size"`
	Code      *string `json:"code"`
	ShareCode *string `json:"share_code"`
}

// showcase: GET /showcase (anyone). ?kind=quiz|tour|question_set filters.
func (p *Pages) showcase(w http.ResponseWriter, r *http.Request) {
	var rows []showcaseRow
	if err := p.anon(r.Context()).RPC("showcase_list", nil, &rows); err != nil {
		p.failed(w, r, err)
		return
	}
	kind := r.URL.Query().Get("kind")
	if !showcaseKinds[kind] {
		kind = ""
	}
	v := web.ShowcaseView{Kind: kind, BaseURL: p.cfg.PublicURL}
	if added := r.URL.Query().Get("added"); showcaseSlug.MatchString(added) {
		v.Added = added
	}
	for _, row := range rows {
		if kind != "" && row.Kind != kind {
			continue
		}
		v.Items = append(v.Items, web.ShowcaseItem{Slug: row.Slug, Kind: row.Kind, Title: row.Title, Summary: row.Summary, Level: row.Level, Size: row.Size})
	}
	teacher := ""
	if caller, err := p.signedIn(w, r); err == nil && caller != nil && caller.Teacher != nil {
		teacher = caller.Teacher.DisplayName
		v.Admin = caller.Teacher.Role == "admin"
	}
	render(w, r, 200, web.ShowcasePage(teacher, v))
}

// showcaseLink: GET /s/{slug} (the link that is posted) → the game or the shared set.
func (p *Pages) showcaseLink(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	notFound := func() {
		p.message(w, r, 404, "Not found", "That isn't in the showcase (any more).", "See the showcase", "/showcase")
	}
	if !showcaseSlug.MatchString(slug) || len(slug) > 60 {
		notFound()
		return
	}
	var row *showcaseRow
	if err := p.anon(r.Context()).RPC("showcase_item", Row{"p_slug": slug}, &row); err != nil {
		p.failed(w, r, err)
		return
	}
	switch {
	case row == nil:
		notFound()
	case row.Kind == "question_set" && row.ShareCode != nil:
		seeOther(w, r, "/question-sets/shared/"+*row.ShareCode)
	case row.Code != nil:
		seeOther(w, r, "/play/"+row.Kind+"/"+*row.Code)
	default:
		notFound()
	}
}

// addToShowcase: POST /teach/showcase (admins): kind + id of one of their things.
func (p *Pages) addToShowcase(w http.ResponseWriter, r *http.Request, t *Teacher) {
	if t.Role != "admin" {
		p.failed(w, r, notAllowed("Only an admin can add things to the showcase."))
		return
	}
	kind, id := r.FormValue("kind"), r.FormValue("id")
	if !showcaseKinds[kind] || !isUUID(id) {
		p.message(w, r, 404, "Not found", "There's no such thing to add.", "Back", "/teach")
		return
	}
	var added []struct {
		Slug string `json:"slug"`
	}
	if err := newUserDb(r.Context(), p.cfg, t.Token).RPC("kiko_showcase_add", Row{"p_kind": kind, "p_id": id}, &added); err != nil {
		p.failed(w, r, err)
		return
	}
	to := "/showcase"
	if len(added) > 0 {
		to += "?added=" + url.QueryEscape(added[0].Slug)
	}
	seeOther(w, r, to)
}

// removeFromShowcase: POST /teach/showcase/{slug}/remove (admins).
func (p *Pages) removeFromShowcase(w http.ResponseWriter, r *http.Request, t *Teacher) {
	if t.Role != "admin" {
		p.failed(w, r, notAllowed("Only an admin can change the showcase."))
		return
	}
	slug := r.PathValue("slug")
	if !showcaseSlug.MatchString(slug) {
		seeOther(w, r, "/showcase")
		return
	}
	var removed int
	if err := newUserDb(r.Context(), p.cfg, t.Token).RPC("kiko_showcase_remove", Row{"p_slug": slug}, &removed); err != nil {
		p.failed(w, r, err)
		return
	}
	seeOther(w, r, "/showcase")
}

// joinInfo: what the join page shows, with the never-closing link when it is a showcase game.
func (p *Pages) joinInfo(ctx context.Context, game Row) web.GameInfo {
	info := gameInfo(game)
	var slug *string
	if err := p.anon(ctx).RPC("showcase_for_game", Row{"p_code": info.Code}, &slug); err == nil && slug != nil && *slug != "" {
		info.ShareLink = p.cfg.PublicURL + "/s/" + *slug
	}
	return info
}
