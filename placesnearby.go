package main

// find_places_nearby: real places of one kind (cafés, parks, museums ...) around a spot, from
// OpenStreetMap. A teacher who asks "make a café trail near the station" gets stops that exist,
// instead of an assistant remembering places loosely. Together with find_place (one named place
// to exact coordinates) it is how tour stops are chosen. No AI call and no cost.
//
// It asks an Overpass API server (https://wiki.openstreetmap.org/wiki/Overpass_API): by default
// the public one at overpass-api.de, whose rules are a polite number of requests, one at a time,
// a User-Agent that says who is asking, and not asking twice. This file keeps to them: one request
// at a time across the whole server, a gap between requests, and a cache. A busy server can point
// OVERPASS_URL at its own Overpass, or set it to "off" to leave the tool out. Where the spot is
// given as a name, it is looked up with the same Nominatim code as find_place.
// Answers carry "© OpenStreetMap contributors", as the data's licence (ODbL) asks.

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ===========================================================================
// Settings
// ===========================================================================

const (
	// The public Overpass API server (OVERPASS_URL changes it).
	DEFAULT_OVERPASS_URL = "https://overpass-api.de/api/interpreter"
	// The least time between two requests to the Overpass server.
	NEARBY_GAP = 2 * time.Second
	// How long to wait for an answer. (The query also tells Overpass to give up after this long.)
	NEARBY_TIMEOUT = 20 * time.Second
	// Search radius in metres: default, least, most.
	NEARBY_RADIUS_DEFAULT = 800
	NEARBY_RADIUS_MIN     = 100
	NEARBY_RADIUS_MAX     = 3000
	// Places in one answer: default and most.
	NEARBY_DEFAULT = 10
	NEARBY_MAX     = 20
	// Candidates asked from Overpass before they are sorted by distance and cut down.
	NEARBY_CANDIDATES = 100
	// Answers kept, and for how long.
	NEARBY_CACHE_MAX  = 2_000
	NEARBY_CACHE_TIME = 24 * time.Hour
)

// nearbyKinds: the kinds an assistant may ask for, each as OpenStreetMap tags (key and its values).
// The names are plain words so an assistant can pick one without knowing OpenStreetMap.
var nearbyKinds = map[string]struct {
	key    string
	values string // a | separated list
}{
	"cafe":       {"amenity", "cafe"},
	"restaurant": {"amenity", "restaurant|fast_food"},
	"pub":        {"amenity", "pub|bar"},
	"ice_cream":  {"amenity", "ice_cream"},
	"bakery":     {"shop", "bakery"},
	"market":     {"amenity", "marketplace"},
	"park":       {"leisure", "park|garden"},
	"playground": {"leisure", "playground"},
	"beach":      {"natural", "beach"},
	"museum":     {"tourism", "museum"},
	"gallery":    {"tourism", "gallery"},
	"viewpoint":  {"tourism", "viewpoint"},
	"attraction": {"tourism", "attraction"},
	"street_art": {"tourism", "artwork"},
	"monument":   {"historic", "monument|memorial|statue"},
	"church":     {"amenity", "place_of_worship"},
	"library":    {"amenity", "library"},
	"fountain":   {"amenity", "fountain"},
	"station":    {"railway", "station"},
	"theatre":    {"amenity", "theatre|cinema"},
}

// NearbyKindNames: the kinds, sorted (for the tool's help and error messages).
func NearbyKindNames() []string {
	names := make([]string, 0, len(nearbyKinds))
	for name := range nearbyKinds {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ===========================================================================

// NearbyPlace is one answer: a named place of the asked kind, with its distance from the spot.
type NearbyPlace struct {
	Name         string  `json:"name"`
	Kind         string  `json:"kind"`
	Lat          float64 `json:"lat"`
	Lng          float64 `json:"lng"`
	DistanceM    int     `json:"distance_m"`
	Address      string  `json:"address,omitempty"`
	OpeningHours string  `json:"opening_hours,omitempty"`
	OSM          string  `json:"osm"` // e.g. "node/123": openstreetmap.org/node/123
}

type nearbyCacheEntry struct {
	places []NearbyPlace
	at     time.Time
}

// nearbySearch: the one queue and cache for the whole server (like placeSearch).
var nearbySearch = struct {
	mu    sync.Mutex // held for the whole request, so requests go one at a time
	last  time.Time
	cache map[string]nearbyCacheEntry
}{cache: map[string]nearbyCacheEntry{}}

type findNearbyInput struct {
	Kind    string  `json:"kind"`
	Near    string  `json:"near"` // a place name to search around, or ...
	Lat     float64 `json:"lat"`  // ... a point
	Lng     float64 `json:"lng"`
	RadiusM int     `json:"radius_m"`
	Limit   int     `json:"limit"`
}

// findPlacesNearby: places of in.Kind within in.RadiusM of a spot, nearest first. nominatim is
// where a named spot is looked up (may be off: then only lat/lng works), overpass the place data.
func findPlacesNearby(ctx context.Context, nominatim, overpass string, in findNearbyInput) (Row, error) {
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	filter, ok := nearbyKinds[kind]
	if !ok {
		return nil, badRequestBody(fmt.Sprintf("kind: one of %s", strings.Join(NearbyKindNames(), ", ")))
	}
	radius := in.RadiusM
	if radius == 0 {
		radius = NEARBY_RADIUS_DEFAULT
	}
	if radius < NEARBY_RADIUS_MIN || radius > NEARBY_RADIUS_MAX {
		return nil, badRequestBody(fmt.Sprintf("radius_m: between %d and %d metres", NEARBY_RADIUS_MIN, NEARBY_RADIUS_MAX))
	}
	limit := in.Limit
	if limit <= 0 {
		limit = NEARBY_DEFAULT
	}
	limit = min(limit, NEARBY_MAX)

	answer := Row{"kind": kind, "radius_m": radius, "source": "© OpenStreetMap contributors (openstreetmap.org/copyright)"}
	lat, lng := in.Lat, in.Lng
	near := strings.Join(strings.Fields(in.Near), " ")
	switch {
	case near != "":
		if len(near) > PLACE_QUERY_MAX {
			return nil, badRequestBody(fmt.Sprintf("near: at most %d characters", PLACE_QUERY_MAX))
		}
		if nominatim == "" || strings.EqualFold(nominatim, "off") {
			return nil, badRequestBody("near: this server can't look up place names; give lat and lng instead")
		}
		spots, err := searchPlaces(ctx, nominatim, near, 1)
		if err != nil {
			return nil, err
		}
		if len(spots) == 0 {
			answer["places"] = []NearbyPlace{}
			answer["note"] = "Couldn't find \"" + near + "\" on the map. Try the street or the town, or give lat and lng."
			return answer, nil
		}
		lat, lng = spots[0].Lat, spots[0].Lng
		answer["centre"] = Row{"name": spots[0].Name, "lat": lat, "lng": lng}
	case lat != 0 || lng != 0:
		if lat < -90 || lat > 90 || lng < -180 || lng > 180 {
			return nil, badRequestBody("lat and lng: a real point (lat -90 to 90, lng -180 to 180)")
		}
		answer["centre"] = Row{"lat": lat, "lng": lng}
	default:
		return nil, badRequestBody("near: say where to look, e.g. \"Brighton station\", or give lat and lng")
	}

	places, err := searchNearby(ctx, overpass, kind, filter.key, filter.values, lat, lng, radius, limit)
	if err != nil {
		return nil, err
	}
	answer["places"] = places
	if len(places) == 0 {
		answer["note"] = "Nothing of that kind found. Try a bigger radius_m or another kind."
	}
	return answer, nil
}

func searchNearby(ctx context.Context, base, kind, key, values string, lat, lng float64, radius, limit int) ([]NearbyPlace, error) {
	cacheKey := fmt.Sprintf("%s|%.4f|%.4f|%d|%d", kind, lat, lng, radius, limit)
	nearbySearch.mu.Lock()
	defer nearbySearch.mu.Unlock()
	if hit, ok := nearbySearch.cache[cacheKey]; ok && time.Since(hit.at) < NEARBY_CACHE_TIME {
		return hit.places, nil
	}
	if wait := NEARBY_GAP - time.Since(nearbySearch.last); wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	nearbySearch.last = time.Now()

	// Only things with a name (a stop needs one), and never ones marked private.
	// Values come from our own list above, never from the caller, so nothing here is injected.
	query := fmt.Sprintf(`[out:json][timeout:%d];nwr(around:%d,%.6f,%.6f)[%q~"^(%s)$"][name];out center tags %d;`,
		int(NEARBY_TIMEOUT.Seconds())-5, radius, lat, lng, key, values, NEARBY_CANDIDATES)
	ctx, cancel := context.WithTimeout(ctx, NEARBY_TIMEOUT)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", base, strings.NewReader(url.Values{"data": {query}}.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", PLACE_SEARCH_USER_AGENT)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, unavailable("The map data server didn't answer. Try again in a minute.")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, unavailable(fmt.Sprintf("The map data server said no (%d). Try again in a minute.", resp.StatusCode))
	}
	var raw struct {
		Elements []struct {
			Type   string  `json:"type"`
			ID     int64   `json:"id"`
			Lat    float64 `json:"lat"`
			Lon    float64 `json:"lon"`
			Center *struct {
				Lat float64 `json:"lat"`
				Lon float64 `json:"lon"`
			} `json:"center"`
			Tags map[string]string `json:"tags"`
		} `json:"elements"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, unavailable("The map data server sent an answer we couldn't read.")
	}
	places := []NearbyPlace{}
	seen := map[string]bool{}
	for _, e := range raw.Elements {
		name := strings.TrimSpace(e.Tags["name"])
		if name == "" || e.Tags["access"] == "private" || e.Tags["access"] == "no" {
			continue
		}
		pLat, pLng := e.Lat, e.Lon
		if e.Center != nil { // a way or relation (a park, a building): its middle
			pLat, pLng = e.Center.Lat, e.Center.Lon
		}
		if pLat == 0 && pLng == 0 {
			continue
		}
		same := fmt.Sprintf("%s|%.3f|%.3f", strings.ToLower(name), pLat, pLng) // a café mapped as a point and as its building
		if seen[same] {
			continue
		}
		seen[same] = true
		places = append(places, NearbyPlace{
			Name: name, Kind: kind, Lat: round6(pLat), Lng: round6(pLng),
			DistanceM:    int(math.Round(distanceM(lat, lng, pLat, pLng))),
			Address:      addressOf(e.Tags),
			OpeningHours: e.Tags["opening_hours"],
			OSM:          e.Type + "/" + strconv.FormatInt(e.ID, 10),
		})
	}
	sort.SliceStable(places, func(i, j int) bool { return places[i].DistanceM < places[j].DistanceM })
	if len(places) > limit {
		places = places[:limit]
	}
	if len(nearbySearch.cache) >= NEARBY_CACHE_MAX {
		nearbySearch.cache = map[string]nearbyCacheEntry{}
	}
	nearbySearch.cache[cacheKey] = nearbyCacheEntry{places: places, at: time.Now()}
	return places, nil
}

// addressOf: "12 North Street" from OpenStreetMap's addr:* tags, if the place has them.
func addressOf(tags map[string]string) string {
	return strings.TrimSpace(tags["addr:housenumber"] + " " + tags["addr:street"])
}

// distanceM: metres between two points (haversine).
func distanceM(lat1, lng1, lat2, lng2 float64) float64 {
	const earthRadiusM = 6_371_000
	rad := math.Pi / 180
	dLat, dLng := (lat2-lat1)*rad, (lng2-lng1)*rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * earthRadiusM * math.Asin(math.Sqrt(a))
}
