package contract

// Keeping games safe: the teacher can lock a game and remove a player, joins are limited, codes
// can't be guessed, and nobody gets round the rules by calling the database directly (with the
// publishable key or their own sign-in token, as anyone could).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// straight sends a request to the database (PostgREST) as this person ("" = no sign-in: only
// the publishable key), not through the server.
func straight(t *testing.T, method, path, token string, body any) Answer {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, world.URL()+"/rest/v1/"+path, reader)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Prefer", "return=representation")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	var parsed any
	if json.Unmarshal(raw, &parsed) != nil {
		parsed = string(raw)
	}
	return Answer{res.StatusCode, res.Header, parsed}
}

// quizGame: Ana's quiz set and an open game of its first quiz. Returns the code.
func quizGame(t *testing.T) string {
	t.Helper()
	made := api(t, "POST", "/quiz-sets", ana, quizSet())
	status(t, made, 201)
	started := api(t, "POST", "/games", ana, Row{"kind": "quiz", "quiz_set_id": at(made.Body, "id"), "quiz": 1})
	status(t, started, 201)
	return at(started.Body, "code").(string)
}

func TestTeacherLocksAGame(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	code := quizGame(t)
	mai := newBrowser(t)
	mai.page("POST", "/play/quiz/"+code+"/join", url.Values{"name": {"Mai"}})

	laptop := newTeacherBrowser(t)
	laptop.signIn(ana, "/teach")
	_, page := laptop.open("POST", "/teach/games/"+code+"/lock", url.Values{"locked": {"on"}})
	contains(t, "locked", page, "New players can't join.")
	contains(t, "unlock button", page, "Let new players join")

	_, page = newBrowser(t).page("POST", "/play/quiz/"+code+"/join", url.Values{"name": {"Late"}})
	contains(t, "late player refused", page, "The teacher has stopped new players joining this game.")
	_, page = mai.page("GET", "/play/quiz/"+code, nil)
	contains(t, "Mai keeps playing", page, "Question 1 of 2")

	laptop.open("POST", "/teach/games/"+code+"/lock", url.Values{"locked": {"off"}})
	_, page = newBrowser(t).page("POST", "/play/quiz/"+code+"/join", url.Values{"name": {"Late"}})
	contains(t, "joins again", page, "Question 1 of 2")
}

func TestTeacherRemovesAPlayer(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	code := quizGame(t)
	newBrowser(t).page("POST", "/play/quiz/"+code+"/join", url.Values{"name": {"Mai"}})
	rude := newBrowser(t)
	rude.page("POST", "/play/quiz/"+code+"/join", url.Values{"name": {"Rude Name"}})

	laptop := newTeacherBrowser(t)
	laptop.signIn(ana, "/teach")
	_, page := laptop.open("GET", "/teach/games/"+code, nil)
	contains(t, "two players", page, "Players (2)")
	m := regexp.MustCompile(`/players/([0-9a-f-]{36})/remove"[^>]*>\s*<button[^>]*aria-label="Remove Rude Name"`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no Remove button for Rude Name on the page")
	}

	// Another teacher can't remove Ana's players.
	other := newTeacherBrowser(t)
	other.signIn(bea, "/teach")
	other.open("POST", "/teach/games/"+code+"/players/"+m[1]+"/remove", url.Values{})
	_, page = laptop.open("GET", "/teach/games/"+code, nil)
	contains(t, "still two", page, "Players (2)")

	_, page = laptop.open("POST", "/teach/games/"+code+"/players/"+m[1]+"/remove", url.Values{})
	contains(t, "one left", page, "Players (1)")
	if strings.Contains(page, "Rude Name") {
		t.Error("the removed player is still listed")
	}
	_, page = rude.page("GET", "/play/quiz/"+code, nil)
	contains(t, "removed player must join again", page, "Your name")
}

func TestJoinsPerMinuteAreLimited(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	code := quizGame(t)
	const perMinute = 60
	secret := strings.Repeat("s", 32)
	// Straight to the database with only the publishable key: the server's own limits don't
	// apply there, the database's do.
	for i := range perMinute {
		a := straight(t, "POST", "rpc/play_join", "", Row{"p_code": code, "p_name": fmt.Sprintf("Bot %d", i), "p_secret": secret})
		if a.Status != 200 {
			t.Fatalf("join %d: %d %v", i, a.Status, a.Body)
		}
	}
	a := straight(t, "POST", "rpc/play_join", "", Row{"p_code": code, "p_name": "One too many", "p_secret": secret})
	if a.Status == 200 {
		t.Fatal("join 61 in a minute was let in")
	}
	contains(t, "message", show(a.Body), "Lots of people are joining right now")
	_, page := newBrowser(t).page("POST", "/play/quiz/"+code+"/join", url.Values{"name": {"Real student"}})
	contains(t, "through the server too", page, "Lots of people are joining right now")
}

func TestGameCodesLookRandom(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	made := api(t, "POST", "/quiz-sets", ana, quizSet())
	status(t, made, 201)
	seen := map[string]bool{}
	letters := map[rune]int{}
	for range 25 {
		started := api(t, "POST", "/games", ana, Row{"kind": "quiz", "quiz_set_id": at(made.Body, "id"), "quiz": 1})
		status(t, started, 201)
		code := at(started.Body, "code").(string)
		if !regexp.MustCompile(`^[ABCDEFGHJKMNPQRSTUVWXYZ2-9]{6}$`).MatchString(code) {
			t.Errorf("code %q", code)
		}
		if seen[code] {
			t.Errorf("code %q came twice", code)
		}
		seen[code] = true
		for _, c := range code {
			letters[c]++
		}
	}
	if len(letters) < 20 { // 150 letters from 31: nearly all should appear
		t.Errorf("only %d different letters in 25 codes: %v", len(letters), letters)
	}
}

// A teacher's own token, straight to the database: only closing and locking their own game.
func TestTeachersCantBendGameRules(t *testing.T) {
	needsRealDB(t)
	fresh(t)
	code := quizGame(t)
	beas := api(t, "POST", "/quiz-sets", bea, quizSet())
	status(t, beas, 201)
	beaSet := at(beas.Body, "id").(string)

	// Point the game at another teacher's quiz (whose questions players would then see).
	if a := straight(t, "PATCH", "games?code=eq."+code, ana, Row{"quiz_set_id": beaSet}); a.Status < 400 {
		t.Errorf("Ana moved her game to Bea's quiz: %d %v", a.Status, a.Body)
	}
	// A new game of another teacher's quiz.
	if a := straight(t, "POST", "games", ana, Row{"kind": "quiz", "quiz_set_id": beaSet, "quiz": 1, "title": "Not mine"}); a.Status < 400 {
		t.Errorf("Ana started a game of Bea's quiz: %d %v", a.Status, a.Body)
	}
	// A code of her own choosing.
	if a := straight(t, "POST", "games", ana, Row{"code": "AAAAAA", "kind": "quiz", "quiz_set_id": at(api(t, "GET", "/quiz-sets", ana, nil).Body, 0, "id"), "quiz": 1, "title": "Mine"}); a.Status < 400 {
		t.Errorf("Ana chose her own game code: %d %v", a.Status, a.Body)
	}
	// Open for a month.
	month := time.Now().Add(30 * 24 * time.Hour).UTC().Format(time.RFC3339)
	if a := straight(t, "PATCH", "games?code=eq."+code, ana, Row{"closes_at": month}); a.Status < 400 {
		t.Errorf("Ana kept a game open for a month: %d %v", a.Status, a.Body)
	}
	// What she may do: close it, lock it.
	status(t, straight(t, "PATCH", "games?code=eq."+code, ana, Row{"locked": true}), 200)
	soon := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	status(t, straight(t, "PATCH", "games?code=eq."+code, ana, Row{"closes_at": soon}), 200)
	// Bea can't touch Ana's game at all.
	if a := straight(t, "PATCH", "games?code=eq."+code, bea, Row{"locked": false}); a.Status == 200 && length(a.Body) > 0 {
		t.Errorf("Bea changed Ana's game: %v", a.Body)
	}
	// Nor remove its players.
	newBrowser(t).page("POST", "/play/quiz/"+code, nil)
	if a := straight(t, "DELETE", "players?select=id", bea, nil); a.Status == 200 && length(a.Body) > 0 {
		t.Errorf("Bea removed Ana's players: %v", a.Body)
	}
}
