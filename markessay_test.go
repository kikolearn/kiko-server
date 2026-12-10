package main

import "testing"

// without a price the spend cap can't count the call, so marking is refused.
func TestMarkerModelHasAPrice(t *testing.T) {
	price, ok := MARKER.PricePerMillionTokens[MARKER.Model]
	if !ok || price["input"] <= 0 || price["output"] <= 0 {
		t.Fatalf("no price for the marker's model %q: add it to price_per_million_tokens in shared/marker.json", MARKER.Model)
	}
}

// The key for a saved marking must never change: results already saved under the old key would be lost.
func TestMarkingHashIsStable(t *testing.T) {
	got := markingHash(MarkEssayArgs{Text: "Hi Sara, I go to the <beach> & café.", Level: "A2", Task: "Email"})
	if want := "3d71966c3f5992abf86d76ebac1fa9d3d0c301a880a55a9d8b7ffafacd922901"; got != want {
		t.Fatalf("markingHash = %s, want %s", got, want)
	}
}
