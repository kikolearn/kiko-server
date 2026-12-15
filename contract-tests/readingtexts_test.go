package contract

// Reading texts: a teacher's assistant saves a text for the reading activities (jigsaw reading,
// scan race, …); only that teacher sees it. Runs on the pretend database and the real one.

import "testing"

func readingText() Row {
	return Row{
		"title": "  The lost suitcase  ", "level": "A2", "week": 3,
		"parts": []string{
			"Maria arrived at Brighton station at 7.15 in the evening.",
			"Her suitcase was not on the train. A man in a blue coat had it.",
			"  The next day the police found the man and the suitcase.  ",
		},
		"questions": []Row{{"prompt": "Who had the suitcase?", "options": []string{"Maria", "A man in a blue coat", "The police"}, "answer": 1, "needs": []int{1}}},
		"words":     []Row{{"word": "suitcase", "hint": "a big bag for clothes when you travel"}},
		"finds":     []Row{{"prompt": "What time did Maria arrive?", "answer": "at 7.15"}},
	}
}

func TestReadingTextSaveAndList(t *testing.T) {
	fresh(t)
	made := api(t, "POST", "/reading-texts", ana, readingText())
	status(t, made, 201)
	is(t, "title trimmed", at(made.Body, "title"), "The lost suitcase")
	is(t, "parts", length(at(made.Body, "parts")), 3)
	is(t, "part trimmed", at(made.Body, "parts", 2), "The next day the police found the man and the suitcase.")
	is(t, "questions", length(at(made.Body, "questions")), 1)
	contains(t, "where to find it", at(made.Body, "where"), "⭐")
	contains(t, "its page", at(made.Body, "link"), "/reading-texts/"+at(made.Body, "id").(string))

	list := api(t, "GET", "/reading-texts", ana, nil)
	status(t, list, 200)
	is(t, "one text", length(at(list.Body, "reading_texts")), 1)
	is(t, "part count", at(list.Body, "reading_texts", 0, "part_count"), float64(3))
	contains(t, "listed with its page", at(list.Body, "reading_texts", 0, "link"), "/reading-texts/")

	// The same through MCP.
	r := call(t, ana, "create_reading_text", Row{"reading_text": readingText()})
	if r.IsError {
		t.Fatalf("create_reading_text: %s", r.Text)
	}
	listed := call(t, ana, "list_reading_texts", nil)
	is(t, "two texts", length(at(listed.Data, "reading_texts")), 2)

	is(t, "Bea sees none", length(at(api(t, "GET", "/reading-texts", bea, nil).Body, "reading_texts")), 0)
	problem(t, api(t, "GET", "/reading-texts", student, nil), "teachers_only")
}

func TestReadingTextRules(t *testing.T) {
	fresh(t)
	short := readingText()
	short["parts"] = []string{"Only one part."}
	a := api(t, "POST", "/reading-texts", ana, short)
	problem(t, a, "invalid_body")
	contains(t, "problem", at(a.Body, "problems"), "parts")

	bad := readingText()
	bad["questions"] = []Row{{"prompt": "Who?", "options": []string{"A", "B"}, "answer": 2}}
	bad["finds"] = []Row{{"prompt": "When?", "answer": "at midnight"}}
	b := api(t, "POST", "/reading-texts", ana, bad)
	problem(t, b, "invalid_body")
	for _, want := range []string{"questions.0.answer", "finds.0.answer"} {
		contains(t, "problem", at(b.Body, "problems"), want)
	}
	is(t, "nothing saved", length(at(api(t, "GET", "/reading-texts", ana, nil).Body, "reading_texts")), 0)
}
