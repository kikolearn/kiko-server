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

func TestFindPlacesNearby(t *testing.T) {
	fresh(t)
	r := call(t, ana, "find_places_nearby", Row{"kind": "cafe", "near": "Brighton station", "radius_m": 500})
	if r.IsError {
		t.Fatalf("find_places_nearby failed: %s", r.Text)
	}
	is(t, "centre found by name", at(r.Data, "centre", "name"), "Brighton Station")
	is(t, "radius", at(r.Data, "radius_m"), 500)
	contains(t, "credits OpenStreetMap", at(r.Data, "source"), "OpenStreetMap")
	// Five things came back: a private one, one without a name and a repeat are left out.
	is(t, "places", length(at(r.Data, "places")), 2)
	is(t, "nearest first", at(r.Data, "places", 0, "name"), "Station Café")
	is(t, "address from the tags", at(r.Data, "places", 0, "address"), "12 Queens Road")
	is(t, "osm id", at(r.Data, "places", 0, "osm"), "node/11")
	is(t, "a way uses its centre", at(r.Data, "places", 1, "lat"), 50.83)
	is(t, "opening hours", at(r.Data, "places", 1, "opening_hours"), "Mo-Su 08:00-17:00")
	if d, _ := at(r.Data, "places", 1, "distance_m").(float64); d < 50 || d > 150 {
		t.Errorf("distance_m %v is not about 100 m", d)
	}

	asked := world.NearbyAsked()
	is(t, "one search", len(asked), 1)
	contains(t, "asks for the kind in the radius", asked[0]["query"], `"amenity"~"^(cafe)$"`)
	contains(t, "radius in the query", asked[0]["query"], "around:500,")
	is(t, "POST", asked[0]["method"], "POST")
	if agent, _ := asked[0]["agent"].(string); !strings.Contains(agent, "kiko-server") {
		t.Errorf("User-Agent %q doesn't say who is asking", agent)
	}

	// The same search again comes from the server's memory: the Overpass server is asked once.
	again := call(t, ana, "find_places_nearby", Row{"kind": "cafe", "near": "Brighton station", "radius_m": 500})
	is(t, "same answer", at(again.Data, "places", 0, "name"), "Station Café")
	is(t, "still one search", len(world.NearbyAsked()), 1)

	// A point instead of a name, and a smaller list.
	few := call(t, ana, "find_places_nearby", Row{"kind": "cafe", "lat": 50.8292, "lng": -0.1411, "limit": 1})
	is(t, "limit", length(at(few.Data, "places")), 1)
}

func TestFindPlacesNearbyProblems(t *testing.T) {
	fresh(t)
	for name, args := range map[string]Row{
		"unknown kind":      {"kind": "casino", "near": "Brighton station"},
		"no spot":           {"kind": "cafe"},
		"radius too big":    {"kind": "cafe", "near": "Brighton station", "radius_m": 50000},
		"point off the map": {"kind": "cafe", "lat": 123.0, "lng": 1.0},
	} {
		if r := call(t, ana, "find_places_nearby", args); !r.IsError {
			t.Errorf("%s: should be refused", name)
		}
	}
	unknown := call(t, ana, "find_places_nearby", Row{"kind": "cafe", "near": "Nowhere Street 99"})
	is(t, "an unknown spot is a note, not an error", unknown.IsError, false)
	contains(t, "says so", at(unknown.Data, "note"), "Couldn't find")
	is(t, "no map search for an unknown spot", len(world.NearbyAsked()), 0)

	empty := call(t, ana, "find_places_nearby", Row{"kind": "cafe", "lat": 5.0, "lng": 5.0})
	is(t, "nothing found", length(at(empty.Data, "places")), 0)
	contains(t, "a tip", at(empty.Data, "note"), "bigger radius_m")

	busy := call(t, ana, "find_places_nearby", Row{"kind": "park", "lat": 50.0, "lng": 1.0})
	is(t, "a busy map server is an error", busy.IsError, true)
	contains(t, "says to try again", busy.Text, "Try again")
}

func TestFindPlacesNearbyNeedsSignIn(t *testing.T) {
	fresh(t)
	problem(t, rpc(t, "", "tools/call", Row{"name": "find_places_nearby", "arguments": Row{"kind": "cafe", "near": "Brighton"}}), "not_signed_in")
}
