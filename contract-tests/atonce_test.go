package contract

// Calls that arrive at the same moment: assistants call tools in parallel, and a class of phones
// joins a game together. Nothing may be lost and no limit may be passed. Run with KIKO_RACE=1 to
// build the server with Go's race detector too. (The AI limit: limits_test.go.)

import (
	"fmt"
	"net/url"
	"sync"
	"testing"
)

// atOnce runs n calls at the same moment and returns their answers.
func atOnce(n int, call func(i int) Answer) []Answer {
	answers := make([]Answer, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			answers[i] = call(i)
		}()
	}
	close(start)
	wg.Wait()
	return answers
}

func TestTourStopsAddedAtOnce(t *testing.T) {
	needsRealDB(t) // pretend tables have no updated_at trigger
	fresh(t)
	made := api(t, "POST", "/tours", ana, tour())
	status(t, made, 201)
	id := at(made.Body, "id").(string)
	before := length(at(made.Body, "stops"))

	const adds = 8
	answers := atOnce(adds, func(i int) Answer {
		return api(t, "POST", "/tours/"+id+"/stops", ana, stop(fmt.Sprintf("Stop %d", i)))
	})
	for i, a := range answers {
		is(t, fmt.Sprintf("add %d", i), a.Status, 200)
	}
	got := api(t, "GET", "/tours/"+id, ana, nil)
	is(t, "every stop kept", length(at(got.Body, "stops")), before+adds)
}

func TestTourStopLimitHoldsAtOnce(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	made := api(t, "POST", "/tours", ana, tour())
	status(t, made, 201)
	id := at(made.Body, "id").(string)
	const maxStops = 30
	for n := length(at(made.Body, "stops")); n < maxStops-2; n++ {
		status(t, api(t, "POST", "/tours/"+id+"/stops", ana, stop(fmt.Sprintf("Early %d", n))), 200)
	}
	answers := atOnce(6, func(i int) Answer {
		return api(t, "POST", "/tours/"+id+"/stops", ana, stop(fmt.Sprintf("Late %d", i)))
	})
	ok := 0
	for _, a := range answers {
		if a.Status == 200 {
			ok++
		} else {
			problem(t, a, "too_many_items")
		}
	}
	is(t, "only the last 2 places", ok, 2)
	got := api(t, "GET", "/tours/"+id, ana, nil)
	is(t, "at most 30 stops", length(at(got.Body, "stops")), maxStops)
}

func TestTourChangesAtOnceKeepEachOther(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	made := api(t, "POST", "/tours", ana, tour())
	status(t, made, 201)
	id := at(made.Body, "id").(string)
	stopID := at(made.Body, "stops", 0, "id").(string)
	// One call changes the title, another changes a stop, a third adds one: all three stay.
	answers := atOnce(3, func(i int) Answer {
		switch i {
		case 0:
			return api(t, "PATCH", "/tours/"+id, ana, Row{"title": "New title"})
		case 1:
			return api(t, "PATCH", "/tours/"+id+"/stops/"+stopID, ana, Row{"clue": "New clue."})
		default:
			return api(t, "POST", "/tours/"+id+"/stops", ana, stop("Added"))
		}
	})
	for i, a := range answers {
		is(t, fmt.Sprintf("change %d", i), a.Status, 200)
	}
	got := api(t, "GET", "/tours/"+id, ana, nil)
	is(t, "title", at(got.Body, "title"), "New title")
	is(t, "clue", at(got.Body, "stops", 0, "clue"), "New clue.")
	is(t, "stop added", at(got.Body, "stops", length(at(got.Body, "stops"))-1, "name"), "Added")
}

func TestQuizQuestionsAddedAtOnce(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	made := api(t, "POST", "/quiz-sets", ana, quizSet())
	status(t, made, 201)
	id := at(made.Body, "id").(string)
	const adds = 6
	answers := atOnce(adds, func(i int) Answer {
		return api(t, "POST", "/quiz-sets/"+id+"/quizzes/1/questions", ana, []any{
			Row{"level": "A1", "kind": "find-mistake", "prompt": fmt.Sprintf("They goes home %d.", i), "options": []string{"They", "goes", "home"}, "answer": 1},
		})
	})
	for i, a := range answers {
		is(t, fmt.Sprintf("add %d", i), a.Status, 200)
	}
	got := api(t, "GET", "/quiz-sets/"+id, ana, nil)
	is(t, "every question kept", length(at(got.Body, "quizzes", 0, "questions")), 2+adds)
}

func TestPlayersJoinAtOnce(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	made := api(t, "POST", "/quiz-sets", ana, quizSet())
	status(t, made, 201)
	started := api(t, "POST", "/games", ana, Row{"kind": "quiz", "quiz_set_id": at(made.Body, "id"), "quiz": 1})
	status(t, started, 201)
	code := at(started.Body, "code").(string)
	const players = 20
	atOnce(players, func(i int) Answer {
		newBrowser(t).page("POST", "/play/quiz/"+code+"/join", url.Values{"name": {fmt.Sprintf("Player %d", i)}})
		return Answer{}
	})
	results := api(t, "GET", "/games/"+code, ana, nil)
	status(t, results, 200)
	is(t, "every player joined once", length(at(results.Body, "players")), players)
}
