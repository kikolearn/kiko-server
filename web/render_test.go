package web

// Every page component, drawn with example data: the parts a person needs are there, and
// anything people typed (names, titles, answers) comes out as text, never as HTML.
// Java comparison: rendering a Thymeleaf template in a unit test, without a server.

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/a-h/templ"
)

// EVIL: typed by a teacher, an assistant or a player. Must never come out as a tag.
const EVIL = `<img src=x onerror=alert(1)>`

func render(t *testing.T, c templ.Component) string {
	t.Helper()
	var buf bytes.Buffer
	if err := c.Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

var soon = time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)

func TestEveryPageRenders(t *testing.T) {
	step := QuizStep{Code: "ABCDEF", Title: "Quiz " + EVIL, Name: "Mai " + EVIL, Number: 1, Total: 2,
		Question: Question{ID: "q1", Kind: "choose", Prompt: "She ___ " + EVIL, Options: []string{"go", "goes " + EVIL}, Level: "A1"}}
	stop := TourStop{ID: "market", Name: "Market " + EVIL, Area: "Greenwich", Clue: "The fountain " + EVIL, Lat: 51.48, Lng: -0.01, RadiusM: 40,
		Problem: "You aren't there yet " + EVIL}
	reached := TourStop{ID: "gate", Name: "Gate", Reached: true, Tasks: []TourTask{{ID: "t1", Kind: "write", Prompt: "Describe it " + EVIL, WordTarget: 30, Answer: "It is big " + EVIL, Saved: true}}}
	game := GameView{Code: "ABCDEF", Kind: "quiz", Title: "Quiz " + EVIL, PlayURL: "https://kiko.example/play/ABCDEF", Open: true, Closes: soon, Total: 2,
		Players: []PlayerResult{{ID: "p1", Name: "Mai " + EVIL, Score: 100, Done: 1}}}

	for _, c := range []struct {
		name string
		page templ.Component
		want []string
	}{
		{"code page", CodePage("No game " + EVIL), []string{`name="code"`, "No game"}},
		{"join page", JoinPage(GameInfo{Code: "ABCDEF", Kind: "quiz", Title: "Quiz " + EVIL, QuestionCount: 2}, "Mai "+EVIL, "Name taken "+EVIL), []string{"Your name", `action="/play/quiz/ABCDEF/join"`}},
		{"quiz question", QuizPage(step), []string{"Question 1 of 2", `name="question" value="q1"`}},
		{"quiz answered", QuizAnsweredPage("Quiz "+EVIL, QuizFeedback{Code: "ABCDEF", Correct: true, Chosen: "goes " + EVIL, Right: "goes " + EVIL, Why: "She + goes " + EVIL, Score: 100}), []string{"Right!"}},
		{"quiz wrong", QuizAnsweredPage("Quiz", QuizFeedback{Code: "ABCDEF", Chosen: "go", Right: "goes", Why: "She + goes."}), []string{"Not quite"}},
		{"quiz done", QuizDonePage(QuizDone{Code: "ABCDEF", Title: "Quiz " + EVIL, Name: "Mai", Score: 100, Right: 1, Total: 2,
			Ranking: []RankRow{{Name: "Mai " + EVIL, Score: 100, Me: true}, {Name: "Ali", Score: 50}}}), []string{"1 of 2 right", "(you)"}},
		{"tour", TourPage(TourPlay{Code: "ABCDEF", Title: "Tour " + EVIL, Description: "A walk " + EVIL, Level: "A2", Name: "Team " + EVIL, Aim: 2,
			MeetingName: "Cutty Sark " + EVIL, MeetingLat: 51.48, MeetingLng: -0.01, Stops: []TourStop{stop, reached}}), []string{"I'm here", "code word", "Saved ✓", `id="tour-places"`}},
		{"sign-in", SignInPage(SignIn{Next: "/teach", Email: "ana@example.com", Problem: "Wrong " + EVIL}), []string{"Make your free teacher account", "Already have an account? Sign in", `action="/teach/sign-in"`, `action="/teach/sign-up"`, `name="next" value="/teach"`}},
		{"sign-up", SignInPage(SignIn{Next: "/teach", SignUp: true}), []string{"Make my free account", `name="name"`}},
		{"teacher home", TeachHomePage(TeachHome{Name: "Ana " + EVIL, MCPURL: "https://kiko.example/mcp", APIDocs: "https://kiko.example/docs",
			QuizSets:     []QuizSetItem{{ID: "s1", Name: "Set " + EVIL, Levels: "A1", Quizzes: 2, Created: soon}},
			Tours:        []TourItem{{ID: "t1", Title: "Tour " + EVIL, Level: "A2", Stops: 3, Created: soon}},
			Games:        []GameItem{{Code: "ABCDEF", Title: "Game " + EVIL, Players: 3, Open: true, Closes: soon}},
			ClassSets:    []ClassSetItem{{ID: "c1", Title: "Essays " + EVIL, Level: "B1", Students: 12, Created: soon}},
			QuestionSets: []QuestionSetItem{{ID: "q1", Name: "First day " + EVIL, Levels: "A2", Questions: 20, Pick: true}}}),
			[]string{"Hello, Ana", "/teach/board/q1", "Kiko pick", "/quiz/s1", "/tour?tour=t1", "/teach/games/ABCDEF", "/class-sets/c1", "https://kiko.example/mcp", "Add Kiko to your AI assistant", "Works with ChatGPT, Gemini, Claude and Mistral", "chat.mistral.ai", `data-copy="https://kiko.example/mcp"`, "Add custom connector"}},
		{"teacher home, empty", TeachHomePage(TeachHome{Name: "Ana"}), []string{"No games yet", "None yet"}},
		{"quiz set", QuizSetPage("Ana", QuizSetView{ID: "s1", Name: "Set " + EVIL, Grammar: map[string]string{"A1": "present " + EVIL},
			Quizzes: []TeacherQuiz{{Number: 1, Questions: []TeacherQuestion{{Kind: "choose", Level: "A1", Prompt: "She ___ " + EVIL, Options: []string{"go", "goes"}, Answer: 1, Why: "She + goes " + EVIL}}}}}),
			[]string{"Quiz 1", `action="/teach/games"`}},
		{"tour (teacher)", TourTeachPage("Ana", TourView{ID: "t1", Title: "Tour " + EVIL, Level: "A2", Aim: 1, MeetingName: "Cutty Sark",
			Stops: []TeacherStop{{Name: "Market " + EVIL, Clue: "Fountain", BackupCode: "FISH " + EVIL, Tasks: []TourTask{{ID: "t", Kind: "photo", Prompt: "Photo " + EVIL}}}}}),
			[]string{"Market", "FISH"}},
		{"game", GamePage("Ana", game), []string{"ABCDEF", "Close the game now", "Stop new players joining", "Players (1)", `/players/p1/remove`}},
		{"game, locked", GamePage("Ana", GameView{Code: "ABCDEF", Kind: "quiz", Open: true, Locked: true, Closes: soon}), []string{"Let new players join", "New players can't join."}},
		{"game, closed", GamePage("Ana", GameView{Code: "ABCDEF", Kind: "tour", Closes: soon}), []string{"Closed", "Nobody has joined yet"}},
		{"tour game results", GameResults(GameView{Code: "ABCDEF", Kind: "tour", Total: 2, Players: []PlayerResult{{ID: "p1", Name: "Team " + EVIL, Done: 1,
			Answers: []TourAnswerView{{Stop: "Market", Task: "Describe", Answer: "Big " + EVIL}}}}}), []string{"1 of 2 places"}},
		{"class set", ClassSetPage("Ana", ClassSetView{ID: "c1", Title: "Essays " + EVIL, Level: "B1", Task: "Write " + EVIL,
			Students: []ClassSetStudent{{Name: "Mai " + EVIL, Level: "B1", Summary: "Good " + EVIL, Text: "I go " + EVIL,
				Areas:    []AreaLevel{{Area: "Grammar", Level: "B1", Comment: "Fine " + EVIL}},
				Problems: []CorrectionView{{Original: "go " + EVIL, Corrected: "went", Explanation: "Past " + EVIL}}}}}),
			[]string{"Corrections", "The text"}},
		{"consent", ConsentPage(Consent{AuthorizationID: "req-1", Client: "Claude " + EVIL, ClientSite: "https://assistant.example", RedirectTo: "assistant.example", Teacher: "Ana"}),
			[]string{`name="authorization_id" value="req-1"`, `value="approve"`, `value="deny"`}},
		{"board", BoardPage("Ana", BoardView{Name: "First day " + EVIL, Number: 3, Total: 20, Text: "Where are you from? " + EVIL,
			FollowUps: []string{"Do you like it? " + EVIL}, Next: "/teach/board/q1?order=7&n=4", Back: "/teach/board/q1?order=7&n=2", Again: "/teach/board/q1"}),
			[]string{"Question 3 of 20", "Then ask:", `id="next" href="/teach/board/q1?order=7&amp;n=4"`, `hx-boost="true"`}},
		{"board, done", BoardPage("Ana", BoardView{Name: "First day", Number: 21, Total: 20, Back: "/teach/board/q1?order=7&n=20", Again: "/teach/board/q1"}),
			[]string{"all 20 questions", "Start again (new order)"}},
		{"message", Message(Page{Title: "Oops"}, "Oops "+EVIL, "Try again "+EVIL, "Back", "/"), []string{"Oops", `href="/"`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			html := render(t, c.page)
			for _, want := range c.want {
				if !strings.Contains(html, want) {
					t.Errorf("no %q", want)
				}
			}
			if strings.Contains(html, EVIL) {
				t.Errorf("typed HTML came out as HTML")
			}
			if !strings.Contains(html, "<!doctype html>") && !strings.HasPrefix(c.name, "tour game results") {
				t.Errorf("not a whole page")
			}
		})
	}
}

// The tour map's places go to the page as JSON in a <script type="application/json">, never as
// code: a name can't close the script tag.
func TestTourPlacesAreSafeJSON(t *testing.T) {
	html := render(t, TourPage(TourPlay{Code: "ABCDEF", MeetingName: "</script>" + EVIL, Stops: []TourStop{{ID: "s", Name: "</script><script>alert(1)</script>"}}}))
	start := strings.Index(html, `id="tour-places"`)
	if start < 0 {
		t.Fatal("no tour-places")
	}
	json := html[start:]
	json = json[:strings.Index(json, "</script>")]
	if strings.Contains(json, "<script>") || strings.Contains(json, "<img") {
		t.Errorf("a name escaped the JSON: %s", json)
	}
	places := tourPlaces(TourPlay{MeetingName: "Cutty Sark", Stops: []TourStop{{ID: "a", Name: "A", Reached: true}}})
	if len(places) != 2 || !places[0].Meeting || places[0].Name != "Meet here: Cutty Sark" || !places[1].Reached {
		t.Errorf("places: %+v", places)
	}
}

// PUBLIC_DEMO=on adds "Try it now" and the Talk Rounds card; off (the default) shows neither.
func TestPublicDemoExtras(t *testing.T) {
	game := GameView{Code: "ABCDEF", Kind: "quiz", Title: "Quiz", PlayURL: "https://kiko.example/play/ABCDEF", Open: true, Closes: soon}
	defer func() { PublicDemo = false }()
	for _, on := range []bool{false, true} {
		PublicDemo = on
		signIn, gamePage := render(t, SignInPage(SignIn{Next: "/teach"})), render(t, GamePage("Ann", game))
		if strings.Contains(signIn, "/teach/try") != on || strings.Contains(gamePage, "talkrounds.app") != on {
			t.Errorf("PublicDemo=%v: try button %v, Talk Rounds card %v", on, strings.Contains(signIn, "/teach/try"), strings.Contains(gamePage, "talkrounds.app"))
		}
	}
}

// The home page: a guest is sent to make an account (they can't connect an assistant); a
// teacher sees the connector address and a status box that asks again until something is made.
func TestTeachHomeSteps(t *testing.T) {
	guest := render(t, TeachHomePage(TeachHome{Name: "Guest teacher", Guest: true, ExampleQuizID: "q1", MCPURL: "https://kiko.example/mcp"}))
	if strings.Contains(guest, "https://kiko.example/mcp") || !strings.Contains(guest, "Make my free account") || !strings.Contains(guest, "Start the example quiz") {
		t.Error("guest home should offer the example quiz and an account, not the connector address")
	}
	waiting := render(t, TeachHomePage(TeachHome{Name: "Ann", MCPURL: "https://kiko.example/mcp"}))
	if !strings.Contains(waiting, "https://kiko.example/mcp") || !strings.Contains(waiting, `hx-get="/teach/status"`) || !strings.Contains(waiting, "Not connected yet") {
		t.Error("a new teacher should see the address and a status box that asks again")
	}
	done := render(t, AssistantStatus(HomeStatus{Connected: true, Made: true}))
	if strings.Contains(done, "hx-get") || !strings.Contains(done, "connected") {
		t.Error("once something is made the status box should stop asking")
	}
	if plural(1, "quiz", "quizzes") != "1 quiz" || plural(3, "quiz", "quizzes") != "3 quizzes" {
		t.Error("plural")
	}
	for _, a := range ASSISTANTS {
		if AssistantsIn(ASSISTANTS, a.Group) == nil || !slices.Contains(ASSISTANT_GROUPS, a.Group) {
			t.Errorf("%s has no heading (%q)", a.Name, a.Group)
		}
	}
	if page := render(t, AssistantsPage(ASSISTANTS, "https://kiko.example/mcp")); !strings.Contains(page, "claude.ai/plugins") || !strings.Contains(page, "Gemini") || !strings.Contains(page, "Works on a free account") || strings.Count(page, "https://kiko.example/mcp") < len(ASSISTANTS) || !strings.Contains(page, "claude mcp add --transport http kiko https://kiko.example/mcp") {
		t.Error("assistants page should list Claude's link and Gemini")
	}
}
