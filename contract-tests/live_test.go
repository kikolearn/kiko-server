package contract

// Live quizzes: everyone on the same question at the same time. The teacher's screen starts it;
// a question closes when every player has answered (or time is up, or the teacher skips); then
// each phone shows the answer, the player's place and the top 5. Needs the real database.

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
)

var seenKey = regexp.MustCompile(`seen=([^"&]+)`)

func TestLiveQuiz(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	made := api(t, "POST", "/quiz-sets", ana, quizSet())
	status(t, made, 201)
	setID := at(made.Body, "id").(string)

	// Only a quiz can be live, and seconds are 5 to 120.
	tourMade := api(t, "POST", "/tours", ana, tour())
	status(t, tourMade, 201)
	problem(t, api(t, "POST", "/games", ana, Row{"kind": "tour", "tour_id": at(tourMade.Body, "id"), "live": true}), "invalid_body")
	problem(t, api(t, "POST", "/games", ana, Row{"kind": "quiz", "quiz_set_id": setID, "quiz": 1, "live": true, "seconds": 2}), "invalid_body")

	started := api(t, "POST", "/games", ana, Row{"kind": "quiz", "quiz_set_id": setID, "quiz": 1, "live": true, "seconds": 60})
	status(t, started, 201)
	is(t, "live", at(started.Body, "live"), true)
	is(t, "seconds", at(started.Body, "question_seconds"), 60)
	code := at(started.Body, "code").(string)

	laptop := newTeacherBrowser(t)
	laptop.signIn(ana, "/teach")
	_, board := laptop.open("GET", "/teach/games/"+code, nil)
	contains(t, "board: waiting room", board, "Start the quiz")
	contains(t, "board: code", board, code)

	// Two players join and wait: no question yet.
	mai, omar := newBrowser(t), newBrowser(t)
	_, page := mai.page("GET", "/play/"+code, nil)
	contains(t, "join page says live", page, "live quiz")
	_, page = mai.page("POST", "/play/quiz/"+code+"/join", url.Values{"name": {"Mai"}})
	contains(t, "waiting room", page, "Waiting for your teacher")
	if strings.Contains(page, "She ___ to school.") {
		t.Fatal("the first question showed before the teacher started")
	}
	omar.page("POST", "/play/quiz/"+code+"/join", url.Values{"name": {"Omar"}})
	_, board = laptop.open("GET", "/teach/games/"+code+"?part=board", nil)
	contains(t, "board lists players", board, "Omar")

	// Start: the same first question on every phone and on the board.
	_, board = laptop.open("POST", "/teach/games/"+code+"/live", url.Values{"action": {"start"}})
	contains(t, "board: question 1", board, "She ___ to school.")
	contains(t, "board: nobody yet", board, "0 of 2 answered")
	_, page = mai.page("GET", "/play/quiz/"+code, nil)
	contains(t, "Mai: question 1", page, "Question 1 of 2")
	q1 := questionField.FindStringSubmatch(page)[1]
	_, page = omar.page("GET", "/play/quiz/"+code, nil)
	contains(t, "Omar: question 1", page, "She ___ to school.")

	// Mai answers (right): she waits, and nothing says yet whether she was right.
	_, page = mai.page("POST", "/play/quiz/"+code+"/answer", url.Values{"question": {q1}, "choice": {"1"}})
	contains(t, "Mai waits", page, "Waiting for the others")
	contains(t, "count", page, "1 of 2 answered")
	for _, secret := range []string{"Right!", "She + goes.", "1st of"} {
		if strings.Contains(page, secret) {
			t.Fatalf("%q showed before the question closed", secret)
		}
	}
	// Asking again with nothing new: 204, the page stays as it is.
	_, part := mai.page("GET", "/play/quiz/"+code+"?part=1", nil)
	key := seenKey.FindStringSubmatch(part)
	if key == nil {
		t.Fatalf("no seen key in:\n%s", part)
	}
	s, _ := mai.page("GET", "/play/quiz/"+code+"?part=1&seen="+key[1], nil)
	is(t, "nothing new", s, 204)
	_, board = laptop.open("GET", "/teach/games/"+code+"?part=board", nil)
	contains(t, "board: one answered", board, "1 of 2 answered")

	// Omar answers (wrong): everyone has answered, so the question closes at once.
	_, page = omar.page("POST", "/play/quiz/"+code+"/answer", url.Values{"question": {q1}, "choice": {"0"}})
	contains(t, "Omar wrong", page, "Not quite")
	contains(t, "Omar's place", page, "2nd of 2")
	s, page = mai.page("GET", "/play/quiz/"+code+"?part=1&seen="+key[1], nil)
	is(t, "something new", s, 200)
	contains(t, "Mai right", page, "Right!")
	contains(t, "why", page, "She + goes.")
	contains(t, "Mai's place", page, "1st of 2")
	contains(t, "top 5", page, "Mai (you)")
	contains(t, "top 5 has Omar", page, "Omar")
	// A late second answer changes nothing.
	_, page = omar.page("POST", "/play/quiz/"+code+"/answer", url.Values{"question": {q1}, "choice": {"1"}})
	contains(t, "still wrong", page, "Not quite")

	// Points for speed: a right answer straight away is close to 1,000; a wrong one 0.
	results := api(t, "GET", "/games/"+code, ana, nil)
	points := at(results.Body, "players", 0, "points").(float64)
	if points < 900 || points > 1000 {
		t.Errorf("Mai's points = %v, want 900 to 1000", points)
	}
	is(t, "Omar's points", at(results.Body, "players", 1, "points"), 0)

	// Question 2; the teacher shows the answer before anyone answers.
	_, board = laptop.open("POST", "/teach/games/"+code+"/live", url.Values{"action": {"next"}})
	contains(t, "board: question 2", board, "He like pizza.")
	_, board = laptop.open("POST", "/teach/games/"+code+"/live", url.Values{"action": {"pause"}})
	contains(t, "paused", board, "Carry on")
	_, page = mai.page("GET", "/play/quiz/"+code, nil)
	contains(t, "Mai sees the pause", page, "Paused by your teacher")
	laptop.open("POST", "/teach/games/"+code+"/live", url.Values{"action": {"resume"}})
	_, board = laptop.open("POST", "/teach/games/"+code+"/live", url.Values{"action": {"skip"}})
	contains(t, "board: answer", board, "Top 2")
	_, page = mai.page("GET", "/play/quiz/"+code, nil)
	contains(t, "time's up", page, "Time's up!")

	// The end: podium and places.
	_, board = laptop.open("POST", "/teach/games/"+code+"/live", url.Values{"action": {"next"}})
	contains(t, "board: end", board, "Final results")
	_, page = mai.page("GET", "/play/quiz/"+code, nil)
	contains(t, "Mai first", page, "1st of 2")
	contains(t, "Mai's score", page, "1 of 2 right")

	// Another teacher can't press Ana's buttons.
	other := newTeacherBrowser(t)
	other.signIn(bea, "/teach")
	if s, page := other.open("POST", "/teach/games/"+code+"/live", url.Values{"action": {"start"}}); s == 200 && strings.Contains(page, "Final results") {
		t.Error("Bea can control Ana's live quiz")
	}
}

// The teacher's start form: live by default for a quiz, with seconds a question.
func TestTeacherStartsALiveQuiz(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	made := api(t, "POST", "/quiz-sets", ana, quizSet())
	status(t, made, 201)
	setID := at(made.Body, "id").(string)
	laptop := newTeacherBrowser(t)
	laptop.signIn(ana, "/teach")
	_, page := laptop.open("GET", "/quiz/"+setID, nil)
	contains(t, "start form", page, "Live: everyone together")
	_, page = laptop.open("POST", "/teach/games", url.Values{"kind": {"quiz"}, "id": {setID}, "quiz": {"1"}, "hours": {"2"}, "pace": {"live"}, "seconds": {"30"}})
	contains(t, "live board", page, "Start the quiz")
}
