package main

import (
	"testing"
	"time"
)

// The per-minute limiter: the whole minute's worth at once, then one more every 60/limit
// seconds; never twice the limit across the turn of a minute; keys don't share.
func TestMinuteLimiter(t *testing.T) {
	l := newMinuteLimiter(6)                                 // one more every 10 s
	start := time.Date(2026, 12, 10, 12, 0, 59, 0, time.UTC) // one second before a new minute
	allowed := 0
	for range 10 {
		if l.allowAt("ana", start) {
			allowed++
		}
	}
	if allowed != 6 {
		t.Errorf("at once: %d allowed, want 6", allowed)
	}
	// Two seconds later, in a "new minute": still nothing (a fixed window would allow 6 more).
	if l.allowAt("ana", start.Add(2*time.Second)) {
		t.Error("a new calendar minute must not reset the count")
	}
	if !l.allowAt("ana", start.Add(10*time.Second)) || l.allowAt("ana", start.Add(10*time.Second)) {
		t.Error("after 10 s exactly one more is allowed")
	}
	if !l.allowAt("bea", start) {
		t.Error("another key has its own minute")
	}
	// Keys not seen for a while are forgotten (their bucket would be full anyway).
	l.allowAt("eve", start.Add(LIMITER_FORGET_AFTER+2*time.Minute))
	if _, ok := l.keys["ana"]; ok {
		t.Error("an old key should have been forgotten")
	}
}
