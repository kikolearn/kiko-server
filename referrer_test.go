package main

import (
	"net/http/httptest"
	"testing"
)

// Pages must let the browser send our address (not the path) to other sites: OpenStreetMap's
// tiles refuse requests with no Referer ("403 Access blocked"), and a path can hold a game code.
func TestReferrerPolicySendsOurAddress(t *testing.T) {
	allowed := map[string]bool{"strict-origin-when-cross-origin": true, "strict-origin": true}
	if !allowed[REFERRER_POLICY] {
		t.Fatalf("REFERRER_POLICY %q: tiles need a Referer, and only the address may leave", REFERRER_POLICY)
	}
	p := newPages(Config{PublicURL: "https://kiko.example", WebPlayer: true})
	for _, path := range []string{"/play", "/static/tour.js"} {
		w := httptest.NewRecorder()
		p.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if got := w.Header().Get("Referrer-Policy"); got != REFERRER_POLICY {
			t.Errorf("%s: Referrer-Policy %q", path, got)
		}
	}
}
