package main

// Result cards: a small picture of what a tool just made, shown inside the assistant's chat.
//
// How it works ("MCP Apps", the standard both Claude and ChatGPT follow):
//  1. We register ONE small web page (shared/result_card.html) under the address CARD_URI.
//  2. A tool that shows a card names that page in its `_meta` (in tools.json), and returns the
//     card in `structuredContent` next to its usual data. The assistant still reads the text.
//  3. The assistant's app loads the page in a little frame and hands it the result; the page
//     draws the card. Assistants that can't show cards just ignore it.

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// ===========================================================================
// Settings
// ===========================================================================

const (
	CARD_URI         = "ui://result-card/v1.html" // change the version when the page changes a lot
	MAX_CARD_ITEMS   = 8                          // the rest becomes "+ N more"
	MAX_ROUTE_POINTS = 40
	APP_MIME_TYPE    = "text/html;profile=mcp-app"
)

// ===========================================================================

type CardItem struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Tag    string `json:"tag"`
}

type CardLink struct {
	URL   string `json:"url"`
	Label string `json:"label"`
}

type Card struct {
	Badge      string     `json:"badge"`
	Emoji      string     `json:"emoji"`
	Colour     string     `json:"colour"` // blue, green, orange, purple or red
	Title      string     `json:"title"`
	Subtitle   string     `json:"subtitle"`
	Facts      []string   `json:"facts"`
	Link       CardLink   `json:"link"`
	Preview    any        `json:"preview"`
	ItemsTitle string     `json:"items_title"`
	Items      []CardItem `json:"items"`
	More       int        `json:"more"`
	Note       string     `json:"note"`
	Version    string     `json:"version"`
}

// finish cuts the list to MAX_CARD_ITEMS and drops empty facts.
func (c Card) finish() Card {
	c.Facts = slices.DeleteFunc(c.Facts, func(f string) bool { return f == "" })
	if c.Items == nil {
		c.Items = []CardItem{}
	}
	if len(c.Items) > MAX_CARD_ITEMS {
		c.More = len(c.Items) - MAX_CARD_ITEMS
		c.Items = c.Items[:MAX_CARD_ITEMS]
	}
	c.Version = TOOLS_VERSION
	return c
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func short(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	cut := string(runes[:limit-1])
	if space := strings.LastIndex(cut, " "); space > 0 {
		cut = cut[:space]
	}
	return cut + "…"
}

var TASK_ICONS = map[string]string{"photo": "📷", "write": "✏️", "audio": "🎙️", "talk": "💬"}
var KIND_NAMES = map[string]string{"choose": "choose the word", "right-wrong": "right or wrong", "find-mistake": "find the mistake"}

// quizSetCard: its first question (or the one just changed) as the class will see it.
func quizSetCard(quizSet Row, changed Row) Card {
	quizzes, _ := quizSet["quizzes"].([]Row)
	var questions []Row
	for _, quiz := range quizzes {
		questions = append(questions, quiz["questions"].([]Row)...)
	}
	shown := changed
	if shown == nil && len(questions) > 0 {
		shown = questions[0]
	}
	var preview any
	if shown != nil {
		label := str(shown["level"])
		for _, quiz := range quizzes {
			for i, q := range quiz["questions"].([]Row) {
				if q["id"] == shown["id"] {
					label = fmt.Sprintf("Quiz %d, question %d · %s", quiz["quiz"], i+1, shown["level"])
				}
			}
		}
		if changed != nil {
			label = "Changed: " + label
		}
		preview = Row{"type": "question", "label": label, "prompt": shown["prompt"], "options": shown["options"], "answer": shown["answer"], "why": str(shown["why"])}
	}
	grammar, _ := quizSet["grammar"].(map[string]any)
	levels := make([]string, 0, len(grammar))
	for level := range grammar {
		levels = append(levels, level)
	}
	sort.Strings(levels)
	subtitle := []string{}
	for _, level := range levels {
		subtitle = append(subtitle, level+": "+str(grammar[level]))
	}
	items := []CardItem{}
	for _, quiz := range quizzes {
		kinds := []string{}
		qs := quiz["questions"].([]Row)
		for _, q := range qs {
			name := KIND_NAMES[str(q["kind"])]
			if name == "" {
				name = str(q["kind"])
			}
			if !slices.Contains(kinds, name) {
				kinds = append(kinds, name)
			}
		}
		items = append(items, CardItem{fmt.Sprintf("Quiz %d", quiz["quiz"]), strings.Join(kinds, ", "), plural(len(qs), "question")})
	}
	quizWord := "quizzes"
	if len(quizzes) == 1 {
		quizWord = "quiz"
	}
	return Card{
		Badge: "Grammar quiz", Emoji: "❓", Colour: "purple", Title: str(quizSet["name"]),
		Subtitle: strings.Join(subtitle, " · "),
		Facts:    []string{fmt.Sprintf("%d %s", len(quizzes), quizWord), plural(len(questions), "question"), strings.Join(strings_(quizSet["levels"]), " + ")},
		Preview:  preview, ItemsTitle: "Quizzes", Items: items,
		Link: CardLink{str(quizSet["link"]), "Open and play"},
	}.finish()
}

// tourCard: its stops drawn as dots around the meeting point, and the list of stops.
func tourCard(tour Row) Card {
	stops, _ := toJSONValue(tour["stops"]).([]any) // answered stops are []Row

	points := []Row{}
	items := []CardItem{}
	tasks := 0
	for _, s := range stops {
		stop := s.(map[string]any)
		stopTasks, _ := stop["tasks"].([]any)
		tasks += len(stopTasks)
		if at, ok := stop["at"].(map[string]any); ok {
			points = append(points, Row{"lat": at["lat"], "lng": at["lng"], "label": stop["name"]})
		}
		icons := []string{}
		for _, t := range stopTasks {
			icon := TASK_ICONS[str(t.(map[string]any)["kind"])]
			if icon == "" {
				icon = "•"
			}
			icons = append(icons, icon)
		}
		items = append(items, CardItem{str(stop["name"]), strings.Join(icons, " "), str(stop["area"])})
	}
	var start any
	if meeting, ok := tour["meeting_point"].(map[string]any); ok {
		start = Row{"lat": meeting["lat"], "lng": meeting["lng"], "label": str(meeting["name"])}
	}
	if len(points) > MAX_ROUTE_POINTS {
		points = points[:MAX_ROUTE_POINTS]
	}
	return Card{
		Badge: "GPS tour", Emoji: "🗺️", Colour: "green", Title: str(tour["title"]), Subtitle: str(tour["description"]),
		Facts:      []string{str(tour["level"]), plural(len(stops), "stop"), fmt.Sprint("aim: ", tour["aim"]), plural(tasks, "task")},
		Preview:    Row{"type": "route", "points": points, "start": start},
		ItemsTitle: "Stops", Items: items,
		Note: "Places are approximate: walk the route once before the class goes.",
		Link: CardLink{str(tour["link"]), "Open the tour"},
	}.finish()
}

// classSetCard: each student with their level.
func classSetCard(markedSet Row) Card {
	students, _ := markedSet["students"].([]Row)
	corrections := 0
	items := []CardItem{}
	for _, s := range students {
		corrections += toInt(s["corrections"])
		items = append(items, CardItem{str(s["student_name"]), short(str(s["summary"]), 90), str(s["level"])})
	}
	subtitle := []string{}
	for _, part := range []string{str(markedSet["class_name"]), str(markedSet["task"])} {
		if part != "" {
			subtitle = append(subtitle, part)
		}
	}
	return Card{
		Badge: "Class writing", Emoji: "✍️", Colour: "blue", Title: str(markedSet["title"]),
		Subtitle:   strings.Join(subtitle, " · "),
		Facts:      []string{plural(len(students), "student"), plural(corrections, "correction"), str(markedSet["level"])},
		ItemsTitle: "Students", Items: items,
		Link: CardLink{str(markedSet["link"]), "Open the class set"},
	}.finish()
}

var SHARING_NAMES = map[string]string{"private": "Private", "link": "Shared with a link", "public": "Public pick"}

// questionSetCard: the set's questions, each with how many follow-ups it has.
func questionSetCard(set Row) Card {
	questions, _ := set["questions"].([]Row)
	items := []CardItem{}
	for _, q := range questions {
		if q["active"] == false {
			continue
		}
		detail := "general follow-ups"
		if n := len(strings_(q["follow_ups"])); n > 0 {
			detail = plural(n, "follow-up")
		}
		items = append(items, CardItem{short(str(q["text"]), 120), detail, str(q["level"])})
	}
	levels := strings.Join(strings_(set["levels"]), " + ")
	if levels == "" {
		levels = "any level"
	}
	subtitle := str(set["purpose"])
	if from := str(set["copied_from_name"]); from != "" {
		subtitle = strings.TrimSpace(subtitle + " · Copied from “" + from + "”")
		if by := str(set["copied_from_owner"]); by != "" {
			subtitle += " by " + by
		}
	}
	note := ""
	if link := str(set["share_link"]); link != "" {
		note = "Share link: " + link
	}
	return Card{
		Badge: "Question set", Emoji: "💬", Colour: "blue", Title: str(set["name"]), Subtitle: subtitle,
		Facts:      []string{plural(len(items), "question"), levels, SHARING_NAMES[str(set["sharing"])]},
		ItemsTitle: "Questions", Items: items, Note: note,
		Link: CardLink{str(set["link"]), "Open the set"},
	}.finish()
}
