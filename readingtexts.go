package main

// Reading texts: a teacher's own texts for reading activities (jigsaw reading, scan race, put it
// in order, predict and reveal, tap a word). One format for all of them: a title, a CEFR level, an
// optional weekly theme (1-16), the text in 2-8 parts (paragraphs, in order), questions with 2-4
// options, hints for the harder words, and scanning questions ("finds") whose answer is a few
// words copied exactly from the text. Table reading_texts
// (supabase/migrations/20261214060000_reading_texts.sql); only the owner reads or changes one.
//
// The teacher's own AI assistant writes the text; this server only checks and saves it (no AI
// calls here). The app shows saved texts with a ⭐ in every reading activity.

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// ===========================================================================
// Settings (the database and the app have the same limits)
// ===========================================================================

const (
	MIN_READING_PARTS        = 2
	MAX_READING_PARTS        = 8
	MAX_READING_PART_LENGTH  = 1500
	MAX_READING_TITLE_LENGTH = 100
	MAX_READING_QUESTIONS    = 10
	MAX_READING_QUESTION_LEN = 200
	MAX_READING_OPTION_LEN   = 100
	MIN_READING_OPTIONS      = 2
	MAX_READING_OPTIONS      = 4
	MAX_READING_WORD_HINTS   = 30
	MAX_READING_FINDS        = 12
	MAX_READING_HINT_LENGTH  = 150
	MAX_READING_WEEK         = 16
	MAX_READING_TEXTS_LISTED = 100
)

// ===========================================================================

// ReadingQuestion: one question. Answer is the right option's 0-based index; needs = the parts
// (0-based) a reader needs to answer it ([] when not said).
type ReadingQuestion struct {
	Prompt  string   `json:"prompt"`
	Options []string `json:"options"`
	Answer  int      `json:"answer"`
	Needs   []int    `json:"needs"`
}

// WordHint: an easy-English meaning for a harder word in the text.
type WordHint struct {
	Word string `json:"word"`
	Hint string `json:"hint"`
}

// FindItem: a scanning question; its answer is copied exactly from one sentence of the text.
type FindItem struct {
	Prompt string `json:"prompt"`
	Answer string `json:"answer"`
}

// NewReadingText: create_reading_text's input.
type NewReadingText struct {
	Title     string            `json:"title"`
	Level     string            `json:"level"`
	Week      *int              `json:"week"`
	Parts     []string          `json:"parts"`
	Questions []ReadingQuestion `json:"questions"`
	Words     []WordHint        `json:"words"`
	Finds     []FindItem        `json:"finds"`
}

const READING_TEXT_COLUMNS = "id,title,level,week,parts,questions,words,finds,created_at,updated_at"

func tooLong(s string, max int) bool {
	n := utf8.RuneCountInString(s)
	return n == 0 || n > max
}

// tidy trims every text and drops empty parts, options, words and finds.
func (t *NewReadingText) tidy() {
	t.Title = strings.TrimSpace(t.Title)
	t.Level = strings.ToUpper(strings.TrimSpace(t.Level))
	parts := []string{}
	for _, p := range t.Parts {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	t.Parts = parts
	for i := range t.Questions {
		q := &t.Questions[i]
		q.Prompt = strings.TrimSpace(q.Prompt)
		for j := range q.Options {
			q.Options[j] = strings.TrimSpace(q.Options[j])
		}
		if q.Needs == nil {
			q.Needs = []int{}
		}
	}
	if t.Questions == nil {
		t.Questions = []ReadingQuestion{}
	}
	words := []WordHint{}
	for _, w := range t.Words {
		w.Word, w.Hint = strings.TrimSpace(w.Word), strings.TrimSpace(w.Hint)
		if w.Word != "" {
			words = append(words, w)
		}
	}
	t.Words = words
	finds := []FindItem{}
	for _, f := range t.Finds {
		f.Prompt, f.Answer = strings.TrimSpace(f.Prompt), strings.TrimSpace(f.Answer)
		if f.Prompt != "" || f.Answer != "" {
			finds = append(finds, f)
		}
	}
	t.Finds = finds
}

// problems: every rule the text breaks (empty when it is fine). Call tidy first.
func (t NewReadingText) problems() []string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	if tooLong(t.Title, MAX_READING_TITLE_LENGTH) {
		add("title: 1-%d characters", MAX_READING_TITLE_LENGTH)
	}
	if !slices.Contains(CEFR_LEVELS, t.Level) {
		add("level: one of %s", strings.Join(CEFR_LEVELS, ", "))
	}
	if t.Week != nil && (*t.Week < 1 || *t.Week > MAX_READING_WEEK) {
		add("week: 1-%d, or leave it out", MAX_READING_WEEK)
	}
	if len(t.Parts) < MIN_READING_PARTS || len(t.Parts) > MAX_READING_PARTS {
		add("parts: %d-%d parts (paragraphs, in order)", MIN_READING_PARTS, MAX_READING_PARTS)
	}
	for i, p := range t.Parts {
		if utf8.RuneCountInString(p) > MAX_READING_PART_LENGTH {
			add("parts.%d: at most %d characters", i, MAX_READING_PART_LENGTH)
		}
	}
	if len(t.Questions) > MAX_READING_QUESTIONS {
		add("questions: at most %d", MAX_READING_QUESTIONS)
	}
	for i, q := range t.Questions {
		if tooLong(q.Prompt, MAX_READING_QUESTION_LEN) {
			add("questions.%d.prompt: 1-%d characters", i, MAX_READING_QUESTION_LEN)
		}
		if len(q.Options) < MIN_READING_OPTIONS || len(q.Options) > MAX_READING_OPTIONS {
			add("questions.%d.options: %d-%d options", i, MIN_READING_OPTIONS, MAX_READING_OPTIONS)
		}
		for j, o := range q.Options {
			if tooLong(o, MAX_READING_OPTION_LEN) {
				add("questions.%d.options.%d: 1-%d characters", i, j, MAX_READING_OPTION_LEN)
			}
		}
		if q.Answer < 0 || q.Answer >= len(q.Options) {
			add("questions.%d.answer: the right option's index (0-%d)", i, max(len(q.Options)-1, 0))
		}
		for _, n := range q.Needs {
			if n < 0 || n >= len(t.Parts) {
				add("questions.%d.needs: part numbers 0-%d", i, max(len(t.Parts)-1, 0))
				break
			}
		}
	}
	if len(t.Words) > MAX_READING_WORD_HINTS {
		add("words: at most %d", MAX_READING_WORD_HINTS)
	}
	for i, w := range t.Words {
		if tooLong(w.Word, MAX_READING_OPTION_LEN) || tooLong(w.Hint, MAX_READING_HINT_LENGTH) {
			add("words.%d: a word and a hint of 1-%d characters", i, MAX_READING_HINT_LENGTH)
		}
	}
	if len(t.Finds) > MAX_READING_FINDS {
		add("finds: at most %d", MAX_READING_FINDS)
	}
	whole := strings.Join(t.Parts, "\n\n")
	for i, f := range t.Finds {
		switch {
		case tooLong(f.Prompt, MAX_READING_QUESTION_LEN) || tooLong(f.Answer, MAX_READING_OPTION_LEN):
			add("finds.%d: a question and an answer of 1-%d characters", i, MAX_READING_OPTION_LEN)
		case !strings.Contains(whole, f.Answer):
			add("finds.%d.answer: copy the words exactly from the text (%q is not in it)", i, f.Answer)
		}
	}
	return out
}

func createReadingText(db *UserDb, appURL, me string, input NewReadingText) (Row, error) {
	input.tidy()
	if err := checked(input.problems()); err != nil {
		return nil, err
	}
	saved, err := db.Insert("reading_texts", Row{
		"owner_id":  me,
		"title":     input.Title,
		"level":     input.Level,
		"week":      input.Week,
		"parts":     input.Parts,
		"questions": input.Questions,
		"words":     input.Words,
		"finds":     input.Finds,
	})
	if err != nil {
		return nil, err
	}
	if len(saved) == 0 {
		return nil, fmt.Errorf("reading text not saved")
	}
	return describeReadingText(appURL, saved[0]), nil
}

// readingTextLink: the text's page (this server's /reading-texts/{id}, or the app's).
func readingTextLink(appURL, id string) string { return appURL + "/reading-texts/" + id }

// describeReadingText: the answer's shape. Only the columns we show, plus where to find it.
func describeReadingText(appURL string, row Row) Row {
	out := Row{
		"where": "In the app, every reading activity lists it with a ⭐ under Ready-made.",
		"link":  readingTextLink(appURL, str(row["id"])),
	}
	for _, c := range strings.Split(READING_TEXT_COLUMNS, ",") {
		out[c] = row[c]
	}
	return out
}

// getReadingText: one of the teacher's own texts, in full.
func getReadingText(db *UserDb, appURL, id string) (Row, error) {
	row, err := db.SelectOne("reading_texts", READING_TEXT_COLUMNS, Filters{"id": "eq." + id}, "reading text")
	if err != nil {
		return nil, err
	}
	return describeReadingText(appURL, row), nil
}

// listReadingTexts: the teacher's own texts, newest first, without the full text.
func listReadingTexts(db *UserDb, appURL, me string) ([]Row, error) {
	rows, err := db.Select("reading_texts", "id,title,level,week,parts,questions,created_at", Filters{"owner_id": "eq." + me}, "created_at.desc")
	if err != nil {
		return nil, err
	}
	out := []Row{}
	for i, row := range rows {
		if i >= MAX_READING_TEXTS_LISTED {
			break
		}
		parts, _ := row["parts"].([]any)
		questions, _ := row["questions"].([]any)
		out = append(out, Row{
			"id": row["id"], "title": row["title"], "level": row["level"], "week": row["week"],
			"part_count": len(parts), "question_count": len(questions), "created_at": row["created_at"],
			"link": readingTextLink(appURL, str(row["id"])),
		})
	}
	return out, nil
}
