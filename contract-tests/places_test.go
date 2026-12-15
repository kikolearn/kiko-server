package contract

// find_place: an assistant looks tour stops up on OpenStreetMap instead of guessing coordinates.
// The server asks a Nominatim server (here a pretend one), keeps the answers, and says who is
// asking, as the public server's rules want.

import (
	"strings"
	"testing"
)

func TestFindPlace(t *testing.T) {
	fresh(t)
	r := call(t, ana, "find_place", Row{"query": "  Palace   Pier ", "near": "Brighton"})
	if r.IsError {
		t.Fatalf("find_place failed: %s", r.Text)
	}
	is(t, "query with the town", at(r.Data, "query"), "Palace Pier, Brighton")
	is(t, "unreadable matches are left out", length(at(r.Data, "places")), 2)
	is(t, "name", at(r.Data, "places", 0, "name"), "Brighton Palace Pier")
	is(t, "lat", at(r.Data, "places", 0, "lat"), 50.815684)
	is(t, "lng", at(r.Data, "places", 0, "lng"), -0.136639)
	is(t, "kind", at(r.Data, "places", 0, "kind"), "man_made pier")
	is(t, "a match without a name takes the first part of its address", at(r.Data, "places", 1, "name"), "Palace Pier Bus Stop")
	contains(t, "credits OpenStreetMap", at(r.Data, "source"), "OpenStreetMap")

	asked := world.Searches()
	is(t, "one search", len(asked), 1)
	is(t, "format", asked[0]["format"], "jsonv2")
	is(t, "default limit", asked[0]["limit"], "3")
	if agent, _ := asked[0]["agent"].(string); !strings.Contains(agent, "kiko-server") {
		t.Errorf("User-Agent %q doesn't say who is asking", agent)
	}

	// The same search again comes from the server's memory: the public server is asked once.
	again := call(t, ana, "find_place", Row{"query": "Palace Pier", "near": "Brighton"})
	is(t, "same answer", at(again.Data, "places", 0, "name"), "Brighton Palace Pier")
	is(t, "still one search", len(world.Searches()), 1)
}

func TestFindPlaceNothingFoundOrBusy(t *testing.T) {
	fresh(t)
	r := call(t, ana, "find_place", Row{"query": "Nowhere Street 99", "limit": 5})
	if r.IsError {
		t.Fatalf("find_place failed: %s", r.Text)
	}
	is(t, "no places", length(at(r.Data, "places")), 0)
	contains(t, "a tip", at(r.Data, "note"), "shorter name")
	is(t, "limit passed on", world.Searches()[0]["limit"], "5")

	busy := call(t, ana, "find_place", Row{"query": "busy place"})
	is(t, "a busy map server is an error", busy.IsError, true)
	contains(t, "says to try again", busy.Text, "Try again")

	blank := call(t, ana, "find_place", Row{"query": "   "})
	is(t, "an empty search is refused", blank.IsError, true)
}

func TestFindPlaceNeedsSignIn(t *testing.T) {
	fresh(t)
	problem(t, rpc(t, "", "tools/call", Row{"name": "find_place", "arguments": Row{"query": "Palace Pier"}}), "not_signed_in")
}
