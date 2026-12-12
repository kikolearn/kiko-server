package main

import "testing"

func TestFullSentences(t *testing.T) {
	for _, s := range []string{
		"People read and study here.", "He go to the beach every day.", "Is it open on Sundays?",
		"It's a beautiful old building.", "They were swimming in the sea.", "2 boys play football here.",
	} {
		if !isFullSentence(s) {
			t.Errorf("%q should pass", s)
		}
	}
	for _, s := range []string{"big building, many book.", "the church is big.", "The church is big", "Nice church.", "A very big old church."} {
		if isFullSentence(s) {
			t.Errorf("%q should fail", s)
		}
	}
}

func TestCheckSentences(t *testing.T) {
	parts := checkSentences("big building, many book. People read and study here.")
	if len(parts) != 2 || parts[0].OK || !parts[1].OK || parts[0].Start != 0 || parts[0].End != 24 {
		t.Errorf("got %+v", parts)
	}
	if got := checkSentences("It costs £3.50 to go in. We liked it."); len(got) != 2 || !got[0].OK || !got[1].OK {
		t.Errorf("got %+v", got)
	}
	if !sentencesDone("People read here. They study too.", 2) || sentencesDone("People read here.", 2) || sentencesDone("People read here. nice", 1) {
		t.Error("sentencesDone")
	}
}
