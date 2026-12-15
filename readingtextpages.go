package main

// Reading text page: /reading-texts/{id}, the teacher's own view of a text (its parts, questions
// with the right answers, finds and word hints). It is the link create_reading_text and
// list_reading_texts give back when APP_URL is this server (the default).

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/kikolearn/kiko-server/web"
)

// partsNeeded: 0-based part numbers as the teacher reads them ("Parts 1 and 3").
func partsNeeded(needs []any) string {
	if len(needs) == 0 {
		return ""
	}
	names := []string{}
	for _, n := range needs {
		names = append(names, fmt.Sprint(toInt(n)+1))
	}
	if len(names) == 1 {
		return "Part " + names[0]
	}
	return "Parts " + strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func readingTextView(row Row) web.ReadingTextView {
	v := web.ReadingTextView{Title: str(row["title"]), Level: str(row["level"])}
	for _, p := range asList(row["parts"]) {
		v.Parts = append(v.Parts, str(p))
	}
	for _, item := range asList(row["questions"]) {
		q, _ := item.(map[string]any)
		view := web.ReadingQuestionView{Prompt: str(q["prompt"]), Answer: toInt(q["answer"]), Needs: partsNeeded(asList(q["needs"]))}
		for _, o := range asList(q["options"]) {
			view.Options = append(view.Options, str(o))
		}
		v.Questions = append(v.Questions, view)
	}
	for _, item := range asList(row["words"]) {
		w, _ := item.(map[string]any)
		v.Words = append(v.Words, str(w["word"])+": "+str(w["hint"]))
	}
	for _, item := range asList(row["finds"]) {
		f, _ := item.(map[string]any)
		v.Finds = append(v.Finds, str(f["prompt"])+" → "+str(f["answer"]))
	}
	return v
}

func (p *Pages) readingText(w http.ResponseWriter, r *http.Request, t *Teacher) {
	id := r.PathValue("id")
	if !isUUID(id) {
		p.message(w, r, 404, "Not found", "There's no such reading text.", "Back", "/teach")
		return
	}
	row, err := getReadingText(newUserDb(r.Context(), p.cfg, t.Token), p.cfg.AppURL, id)
	if err != nil {
		p.failed(w, r, err)
		return
	}
	render(w, r, 200, web.ReadingTextPage(t.DisplayName, readingTextView(row)))
}
