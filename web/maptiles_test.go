package web

// The tour map follows OpenStreetMap's tile usage policy
// (https://operations.osmfoundation.org/policies/tiles/): the official tile address, a visible
// attribution linking to the copyright page, and (checked in contract-tests/security_test.go
// and main's TestReferrerPolicySendsOurAddress) a Referer on every tile request. Breaking any of
// these gets "403 Access blocked" tiles, as the demo did on 12 Dec 2026.

import (
	"strings"
	"testing"
)

func TestTourMapFollowsTilePolicy(t *testing.T) {
	raw, err := Static.ReadFile("static/tour.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(raw)
	for _, want := range []string{
		"https://tile.openstreetmap.org/{z}/{x}/{y}.png", // the official address, https
		`href="https://www.openstreetmap.org/copyright"`, // attribution links to the licence
		"OpenStreetMap</a> contributors",                 // and says who made the map
	} {
		if !strings.Contains(js, want) {
			t.Errorf("tour.js lacks %s", want)
		}
	}
	for _, bad := range []string{"referrerPolicy", "no-referrer", "{s}.tile.openstreetmap.org"} {
		if strings.Contains(js, bad) {
			t.Errorf("tour.js has %q (OSM needs a Referer and the one tile address)", bad)
		}
	}
}

// A <meta name="referrer"> overrides the server's Referrer-Policy header: "same-origin" there
// stopped every tile request from carrying a Referer.
func TestPagesLetTilesSeeOurAddress(t *testing.T) {
	const want = `<meta name="referrer" content="strict-origin-when-cross-origin">`
	for name, page := range map[string]string{
		"layout": render(t, CodePage("")),
		"board":  render(t, BoardPage("Ana", BoardView{Name: "Set", Number: 1, Total: 1, Text: "Q"})),
	} {
		if !strings.Contains(page, want) {
			t.Errorf("%s page lacks %s", name, want)
		}
		if strings.Count(page, `name="referrer"`) != 1 {
			t.Errorf("%s page has another referrer rule", name)
		}
	}
}

func TestAssistantForSite(t *testing.T) {
	for host, want := range map[string]string{"callback.mistral.ai": "Le Chat / Vibe (Mistral)", "claude.ai": "Claude", "chatgpt.com": "ChatGPT", "evilclaude.ai": "", "claude.ai.evil.com": "", "": ""} {
		if got := AssistantForSite(host); got != want {
			t.Errorf("%q → %q, want %q", host, got, want)
		}
	}
}
