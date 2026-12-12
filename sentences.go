package main

// Sentence check: is each sentence of an answer a full sentence? Free, no AI. The same rules as
// the private app's Core sentence check (src/core/marking/sentence-check.ts): a sentence starts
// with a capital letter (or a number), ends with . ! or ?, has at least MIN_SENTENCE_WORDS words
// and a verb. A player only ever sees FULL_SENTENCE_NOTE and which sentence (a squiggly line),
// never which rule failed.

import (
	"regexp"
	"strings"
	"unicode"
)

// ===========================================================================
// Settings
// ===========================================================================

const (
	MIN_SENTENCE_WORDS = 3
	FULL_SENTENCE_NOTE = "Write a full sentence."
)

// Common verbs (base forms) up to about B1. A word counts as a verb when it is one of these, a
// form of one (-s, -es, -ies, -ing, doubled consonant), one of irregularForms, or ends in -ed.
// Learners' wrong forms ("he go") still count: the check is about sentences, not grammar.
const baseVerbs = `
accept add agree allow answer appear arrive ask bake become begin believe belong borrow break bring build burn
buy call can carry catch change check choose clean climb close collect come complete cook copy cost count
cover cross cry cut dance decide describe design die dig discover discuss do draw dream dress drink drive drop
eat end enjoy enter explain fall feed feel fight fill find finish fit fix fly follow forget fry get give go
grow guess hang happen hate have hear help hide hit hold hope hurry hurt imagine improve include invite join
jump keep kick kill kiss know laugh lead learn leave lend let lie like listen live look lose love make marry
matter mean meet mind miss move need notice offer open order own paint pass pay pick plan plant play point
prefer prepare promise pull push put rain reach read relax remember rent repair repeat reply rest return ride
ring rise run save say see seem sell send serve set shake share shine shop shout show shut sing sit sleep
slide smell smile snow sound speak spell spend stand start stay steal stop study swim take talk taste teach
tell thank think throw touch travel try turn understand use visit wait wake walk want wash watch wear win wish
wonder work worry write
`

// Forms that don't follow the usual endings, plus be/have/do and the modal verbs.
const irregularForms = `
am is are was were be been being 's 're 'm isn't aren't wasn't weren't has had having hasn't haven't hadn't
've 'd does did doing don't doesn't didn't done will would shall should may might must could can can't cannot
won't wouldn't shouldn't couldn't mustn't 'll ate eaten became began begun bit bitten blew blown broke broken
brought built bought caught chose chosen came drew drawn drank drunk drove driven fell fallen fed felt fought
found flew flown forgot forgotten froze frozen got gotten gave given went gone grew grown hung heard hid
hidden held hurt kept knew known laid led left lent lay lain lit lost made meant met paid put quit read rode
ridden rang rung rose risen ran said saw seen sold sent set shook shaken shone shot shut sang sung sank sat
slept slid spoke spoken spent stood stole stolen stuck swam swum took taken taught tore torn told thought
threw thrown understood woke woken wore worn won wrote written there's here's it's that's what's who's let's
`

// ===========================================================================

var (
	verbBases   = wordSet(baseVerbs)
	verbForms   = wordSet(irregularForms)
	wordPattern = regexp.MustCompile(`[\p{L}\p{N}][\p{L}\p{N}'’-]*`)
	endsWell    = regexp.MustCompile(`[.!?]["'”’)]*$`)
)

func wordSet(list string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(list) {
		out[w] = true
	}
	return out
}

// isVerbLike: true when a word looks like a verb.
func isVerbLike(word string) bool {
	w := strings.ToLower(strings.NewReplacer("’", "'", "‘", "'").Replace(word))
	w = strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && r != '\'' })
	if w == "" {
		return false
	}
	if verbBases[w] || verbForms[w] {
		return true
	}
	if i := strings.Index(w, "'"); i > 0 && verbForms[w[i:]] {
		return true
	}
	if len([]rune(w)) > 4 && strings.HasSuffix(w, "ed") {
		return true
	}
	stems := []string{}
	if s, ok := strings.CutSuffix(w, "ies"); ok {
		stems = append(stems, s+"y")
	}
	if s, ok := strings.CutSuffix(w, "es"); ok {
		stems = append(stems, s)
	}
	if s, ok := strings.CutSuffix(w, "s"); ok {
		stems = append(stems, s)
	}
	if stem, ok := strings.CutSuffix(w, "ing"); ok {
		stems = append(stems, stem, stem+"e")
		if n := len(stem); n > 2 && stem[n-1] == stem[n-2] {
			stems = append(stems, stem[:n-1]) // swimming → swim
		}
		if s, ok := strings.CutSuffix(stem, "y"); ok {
			stems = append(stems, s+"ie") // lying → lie
		}
	}
	for _, s := range stems {
		if verbBases[s] {
			return true
		}
	}
	return false
}

// isFullSentence: one sentence (with its end mark) is a full sentence.
func isFullSentence(sentence string) bool {
	s := strings.TrimSpace(sentence)
	var first rune
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			first = r
			break
		}
	}
	startsWell := unicode.IsNumber(first) || (first != 0 && unicode.IsUpper(first))
	words := wordPattern.FindAllString(s, -1)
	hasVerb := false
	for _, w := range words {
		hasVerb = hasVerb || isVerbLike(w)
	}
	return startsWell && endsWell.MatchString(s) && len(words) >= MIN_SENTENCE_WORDS && hasVerb
}

// SentencePart: one sentence of a text (byte offsets) and whether it passes.
type SentencePart struct {
	Start, End int
	OK         bool
}

// checkSentences splits a text into sentences: one ends at . ! or ? followed by a space or the
// end (so "3.50" stays inside); a last piece without an end mark is a sentence too (it fails).
func checkSentences(text string) []SentencePart {
	parts := []SentencePart{}
	start := 0
	for start < len(text) {
		end := sentenceEnd(text, start)
		piece := text[start:end]
		if strings.TrimSpace(piece) != "" {
			lead := len(piece) - len(strings.TrimLeftFunc(piece, unicode.IsSpace))
			parts = append(parts, SentencePart{Start: start + lead, End: start + len(strings.TrimRightFunc(piece, unicode.IsSpace)), OK: isFullSentence(piece)})
		}
		start = end
	}
	return parts
}

func sentenceEnd(text string, from int) int {
	closing := ".!?\"'”’)"
	for i := from; i < len(text); i++ {
		if !strings.ContainsRune(".!?", rune(text[i])) {
			continue
		}
		j := i + 1
		for j < len(text) {
			r, size := decodeRune(text[j:])
			if !strings.ContainsRune(closing, r) {
				break
			}
			j += size
		}
		if j >= len(text) {
			return j
		}
		if r, _ := decodeRune(text[j:]); unicode.IsSpace(r) {
			return j
		}
		i = j - 1
	}
	return len(text)
}

func decodeRune(s string) (rune, int) {
	for _, r := range s {
		return r, len(string(r))
	}
	return 0, 0
}

// sentencesDone: the text has at least `wanted` sentences and every one is a full sentence.
func sentencesDone(text string, wanted int) bool {
	parts := checkSentences(text)
	for _, p := range parts {
		if !p.OK {
			return false
		}
	}
	return len(parts) >= wanted
}
