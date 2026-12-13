package main

// Games: a quiz or a tour started for a class, with a short code players type at /play.
// Teachers start them from their pages (/quiz/{id}, /tour) or through the start_game tool;
// players use the web pages in web.go. Tables: games, players, quiz_answers, tour_visits,
// tour_answers (supabase/migrations/..._web_player.sql).

import "strings"

// startGame starts a game for one of the teacher's quizzes (kind "quiz", a set id and the quiz
// number) or tours (kind "tour", a tour id), open for `hours`. Returns the game row plus its
// play link. live: everyone answers each question together (quizzes only), seconds a question.
func startGame(db *UserDb, cfg Config, kind, id string, quiz, hours int, live bool, seconds int) (Row, error) {
	if kind != "quiz" && kind != "tour" {
		return nil, badInput(`kind must be "quiz" or "tour"`)
	}
	if !isUUID(id) {
		return nil, badInput("id must be an id (a UUID)")
	}
	if kind == "quiz" && quiz < 1 {
		return nil, badInput("quiz must be the quiz's number in the set (1, 2, 3 ...)")
	}
	var game Row
	if err := db.RPC("kiko_start_game", Row{"p_kind": kind, "p_id": id, "p_quiz": quiz, "p_hours": hours, "p_live": live, "p_seconds": seconds}, &game); err != nil {
		return nil, err
	}
	return gameAnswer(cfg, game), nil
}

// gameAnswer: a game row as the tools answer with it.
func gameAnswer(cfg Config, game Row) Row {
	code := str(game["code"])
	out := Row{
		"code": code, "kind": game["kind"], "title": game["title"], "closes_at": game["closes_at"],
		"play_link":    playURL(cfg, code),
		"results_link": cfg.PublicURL + "/teach/games/" + code,
	}
	if game["kind"] == "quiz" {
		out["quiz_set_id"], out["quiz"] = game["quiz_set_id"], game["quiz"]
		out["live"] = game["live"] == true
		if out["live"] == true {
			out["question_seconds"] = game["question_seconds"]
		}
	} else {
		out["tour_id"] = game["tour_id"]
	}
	return out
}

// gameResultsAnswer: get_game_results, the same results the teacher's game page shows.
func gameResultsAnswer(db *UserDb, cfg Config, code string) (Row, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	if !gameCode.MatchString(code) {
		return nil, badInput("code must be a game code: 6 letters and numbers")
	}
	view, err := gameResults(db, cfg, code)
	if err != nil {
		return nil, err
	}
	players := []Row{}
	for _, p := range view.Players {
		row := Row{"name": p.Name}
		if view.Kind == "quiz" {
			row["answered"], row["points"] = p.Done, p.Score
		} else {
			answers := []Row{}
			for _, a := range p.Answers {
				answers = append(answers, Row{"stop": a.Stop, "task": a.Task, "answer": a.Answer})
			}
			row["places_reached"], row["answers"] = p.Done, answers
		}
		players = append(players, row)
	}
	out := Row{"code": view.Code, "kind": view.Kind, "title": view.Title, "open": view.Open, "closes_at": view.Closes, "play_link": view.PlayURL, "players": players}
	if view.Kind == "quiz" {
		out["questions"] = view.Total
	} else {
		out["aim"] = view.Total
	}
	return out, nil
}

// startGameArgs: start_game's input (already checked against its schema), from MCP or the web API.
func startGameArgs(c *Call, a map[string]any) (Row, error) {
	hours := DEFAULT_GAME_HOURS
	if h, ok := a["hours"]; ok && h != nil {
		hours = toInt(h)
	}
	seconds := DEFAULT_QUESTION_SECONDS
	if s, ok := a["seconds"]; ok && s != nil {
		seconds = toInt(s)
	}
	live := a["live"] == true
	if str(a["kind"]) == "quiz" {
		return startGame(c.DB, c.Cfg, "quiz", str(a["quiz_set_id"]), toInt(a["quiz"]), hours, live, seconds)
	}
	return startGame(c.DB, c.Cfg, str(a["kind"]), str(a["tour_id"]), 0, hours, live, seconds)
}
