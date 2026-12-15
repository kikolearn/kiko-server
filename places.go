package main

// find_place: looks a place up on OpenStreetMap, so an assistant building a walking tour uses
// real coordinates instead of guessing them. A pretend-teacher test (language-gym
// connector-evals) showed a small model putting Brighton seafront stops 500 m out to sea 5 times
// out of 5 when it had to guess.
//
// It asks a Nominatim server (https://nominatim.org): by default the public one run by the
// OpenStreetMap Foundation, whose rules are at most 1 request a second, a name that says who is
// asking (User-Agent) and keeping answers instead of asking twice
// (https://operations.osmfoundation.org/policies/nominatim/). This file keeps to them: one
// request at a time across the whole server, a second apart, and a cache. A busy server can
// point PLACE_SEARCH_URL at its own Nominatim, or set it to "off" to leave the tool out.
// No AI call and no cost.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ===========================================================================
// Settings
// ===========================================================================

const (
	// The public OpenStreetMap Nominatim server (PLACE_SEARCH_URL changes it).
	DEFAULT_PLACE_SEARCH_URL = "https://nominatim.openstreetmap.org"
	// Who is asking, as the public server's rules want.
	PLACE_SEARCH_USER_AGENT = "kiko-server (+https://github.com/kikolearn/kiko-server)"
	// The least time between two requests to the place server (its rule: 1 a second).
	PLACE_SEARCH_GAP = 1100 * time.Millisecond
	// How long to wait for an answer.
	PLACE_SEARCH_TIMEOUT = 10 * time.Second
	// Places in one answer: default and most.
	PLACES_DEFAULT = 3
	PLACES_MAX     = 5
	// Answers kept, and for how long (places don't move).
	PLACE_CACHE_MAX  = 5_000
	PLACE_CACHE_TIME = 7 * 24 * time.Hour
	// Longest search text.
	PLACE_QUERY_MAX = 200
)

// ===========================================================================

// FoundPlace is one answer: a name, where it is, and what kind of place.
type FoundPlace struct {
	Name    string  `json:"name"`
	Address string  `json:"address"`
	Lat     float64 `json:"lat"`
	Lng     float64 `json:"lng"`
	Kind    string  `json:"kind"`
}

type placeCacheEntry struct {
	places []FoundPlace
	at     time.Time
}

// placeSearch: the one queue and cache for the whole server. Java: a singleton service with a
// synchronized method.
var placeSearch = struct {
	mu    sync.Mutex // held for the whole request, so requests go one at a time
	last  time.Time
	cache map[string]placeCacheEntry
}{cache: map[string]placeCacheEntry{}}

type findPlaceInput struct {
	Query string `json:"query"`
	Near  string `json:"near"`
	Limit int    `json:"limit"`
}

// findPlace looks query (optionally "near" a town) up and returns the best matches.
func findPlace(ctx context.Context, base string, in findPlaceInput) (Row, error) {
	query := strings.Join(strings.Fields(in.Query), " ")
	near := strings.Join(strings.Fields(in.Near), " ")
	if query == "" {
		return nil, badRequestBody("query: say which place to look up, e.g. \"Brighton Palace Pier\"")
	}
	if near != "" && !strings.Contains(strings.ToLower(query), strings.ToLower(near)) {
		query += ", " + near
	}
	if len(query) > PLACE_QUERY_MAX {
		return nil, badRequestBody(fmt.Sprintf("query: at most %d characters", PLACE_QUERY_MAX))
	}
	limit := in.Limit
	if limit <= 0 {
		limit = PLACES_DEFAULT
	}
	limit = min(limit, PLACES_MAX)

	places, err := searchPlaces(ctx, base, query, limit)
	if err != nil {
		return nil, err
	}
	answer := Row{"query": query, "places": places, "source": "© OpenStreetMap contributors (openstreetmap.org/copyright)"}
	if len(places) == 0 {
		answer["note"] = "Nothing found. Try a shorter name, the street, or add the town."
	}
	return answer, nil
}

func searchPlaces(ctx context.Context, base, query string, limit int) ([]FoundPlace, error) {
	key := strings.ToLower(query) + "|" + strconv.Itoa(limit)
	placeSearch.mu.Lock()
	defer placeSearch.mu.Unlock()
	if hit, ok := placeSearch.cache[key]; ok && time.Since(hit.at) < PLACE_CACHE_TIME {
		return hit.places, nil
	}
	if wait := PLACE_SEARCH_GAP - time.Since(placeSearch.last); wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	placeSearch.last = time.Now()

	params := url.Values{"q": {query}, "format": {"jsonv2"}, "limit": {strconv.Itoa(limit)}}
	ctx, cancel := context.WithTimeout(ctx, PLACE_SEARCH_TIMEOUT)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/search?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", PLACE_SEARCH_USER_AGENT)
	req.Header.Set("Accept-Language", "en")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, unavailable("The map search didn't answer. Try again in a minute.")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, unavailable(fmt.Sprintf("The map search said no (%d). Try again in a minute.", resp.StatusCode))
	}
	var raw []struct {
		Name        string `json:"name"`
		DisplayName string `json:"display_name"`
		Lat         string `json:"lat"`
		Lon         string `json:"lon"`
		Category    string `json:"category"`
		Type        string `json:"type"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, unavailable("The map search sent an answer we couldn't read.")
	}
	places := []FoundPlace{}
	for _, r := range raw {
		lat, err1 := strconv.ParseFloat(r.Lat, 64)
		lng, err2 := strconv.ParseFloat(r.Lon, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		name := r.Name
		if name == "" {
			name, _, _ = strings.Cut(r.DisplayName, ",")
		}
		places = append(places, FoundPlace{
			Name: name, Address: r.DisplayName,
			Lat: round6(lat), Lng: round6(lng),
			Kind: strings.Trim(r.Category+" "+r.Type, " "),
		})
	}
	if len(placeSearch.cache) >= PLACE_CACHE_MAX {
		placeSearch.cache = map[string]placeCacheEntry{}
	}
	placeSearch.cache[key] = placeCacheEntry{places: places, at: time.Now()}
	return places, nil
}

func round6(v float64) float64 {
	f, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', 6, 64), 64)
	return f
}
