package main

// The board (/teach/board/{id}): one question of a question set big on the classroom screen, with
// its follow-ups, and Next / Back, in a shuffled order. No phones, pairs or timers: mixing a class
// into rounds is not part of this server.

import (
	"math/rand/v2"
	"net/http"
	"strconv"

	"github.com/kikolearn/kiko-server/web"
)

// ===========================================================================
// Settings
// ===========================================================================

const (
	// The largest shuffle number in a board link (?order=). Any number gives one fixed order, so
	// Back and a reload show the same question.
	MAX_BOARD_ORDER = 1_000_000
)

// ===========================================================================

// boardOrder: the set's questions in the shuffled order for this number (the same every time).
func boardOrder[T any](items []T, order int) []T {
	out := append([]T(nil), items...)
	r := rand.New(rand.NewPCG(uint64(order), uint64(len(items))))
	r.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}

func (p *Pages) board(w http.ResponseWriter, r *http.Request, t *Teacher) {
	id := r.PathValue("id")
	if !isUUID(id) {
		p.message(w, r, 404, "Not found", "There's no such question set.", "Back", "/teach")
		return
	}
	q := r.URL.Query()
	order, err := strconv.Atoi(q.Get("order"))
	if err != nil || order < 1 || order > MAX_BOARD_ORDER {
		// A new shuffle each time the board is opened (or "Start again").
		seeOther(w, r, boardLink(id, 1+rand.IntN(MAX_BOARD_ORDER), 1))
		return
	}
	set, err := getQuestionSet(newUserDb(r.Context(), p.cfg, t.Token), p.cfg.AppURL, t.UserID, id)
	if err != nil {
		p.failed(w, r, err)
		return
	}
	questions := []Row{}
	rows, _ := set["questions"].([]Row)
	for _, row := range rows {
		if row["active"] != false {
			questions = append(questions, row)
		}
	}
	if len(questions) == 0 {
		p.message(w, r, 200, str(set["name"]), "This set has no questions yet.", "Back", "/teach")
		return
	}
	questions = boardOrder(questions, order)
	total := len(questions)
	number, err := strconv.Atoi(q.Get("n"))
	if err != nil || number < 1 {
		number = 1
	}
	number = min(number, total+1) // total+1 = "That's all"
	view := web.BoardView{
		Name: str(set["name"]), Number: number, Total: total,
		Back: "/teach", Again: "/teach/board/" + id,
	}
	if number > 1 {
		view.Back = boardLink(id, order, number-1)
	}
	if number <= total {
		question := questions[number-1]
		view.Text = str(question["text"])
		for _, f := range asList(question["follow_ups"]) {
			if s := str(f); s != "" {
				view.FollowUps = append(view.FollowUps, s)
			}
		}
		view.Next = boardLink(id, order, number+1)
	}
	render(w, r, 200, web.BoardPage(t.DisplayName, view))
}

func boardLink(id string, order, number int) string {
	return "/teach/board/" + id + "?order=" + strconv.Itoa(order) + "&n=" + strconv.Itoa(number)
}
