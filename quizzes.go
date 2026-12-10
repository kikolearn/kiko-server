package main

// Grammar quizzes: read, make and change a teacher's quiz sets.
//
// A quiz SET is one week (e.g. "Week of 30 Nov") and holds several QUIZZES (1, 2, 3 ...), each a
// list of QUESTIONS. Tables: quiz_sets and quiz_questions.
//
// The field-by-field rules (lengths, levels, 2-4 options ...) are in the JSON Schemas in
// shared/; the rules about a whole question are the check() methods here.

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// ===========================================================================
// Settings
// ===========================================================================

const (
	MAX_QUIZZES_PER_SET    = 10 // the database allows 1-10
	MAX_QUESTIONS_PER_CALL = 60
	MAX_QUESTIONS_PER_QUIZ = 20
	MAX_OPTION_LENGTH      = 60
	MAX_GRAMMAR_LENGTH     = 4000 // per level
)

// ===========================================================================

// QuestionIn is one question. The json tags are the names in JSON and in the database
// (Java: Jackson's @JsonProperty).
type QuestionIn struct {
	Level   string   `json:"level"`
	Kind    string   `json:"kind"`
	Prompt  string   `json:"prompt"`
	Options []string `json:"options"`
	Answer  int      `json:"answer"`
	Why     string   `json:"why"`
}

// problem: the whole-question rules. "" when the question is fine.
func (q QuestionIn) problem() string {
	if q.Answer >= len(q.Options) {
		return fmt.Sprintf("answer is %d but there are only %d options", q.Answer, len(q.Options))
	}
	seen := map[string]bool{}
	for _, o := range q.Options {
		if strings.TrimSpace(o) == "" || utf8.RuneCountInString(o) > MAX_OPTION_LENGTH {
			return fmt.Sprintf("every option needs 1-%d characters", MAX_OPTION_LENGTH)
		}
		seen[strings.ToLower(strings.TrimSpace(o))] = true
	}
	if len(seen) != len(q.Options) {
		return "two options are the same"
	}
	switch q.Kind {
	case "right-wrong":
		if len(q.Options) != 2 || q.Options[0] != "Right" || q.Options[1] != "Wrong" {
			return `a "right-wrong" question has the options ["Right", "Wrong"]`
		}
	case "choose":
		if !strings.Contains(q.Prompt, "___") {
			return `a "choose" question needs a gap written as ___ in the prompt`
		}
	case "find-mistake":
		for _, o := range q.Options {
			if !strings.Contains(q.Prompt, o) {
				return `in a "find-mistake" question every option must be copied exactly from the prompt`
			}
		}
	}
	return ""
}

// QuestionChange holds only the parts to change. A pointer (*string) is nil when the field
// wasn't sent, like a Java field left null.
type QuestionChange struct {
	Level   *string   `json:"level"`
	Kind    *string   `json:"kind"`
	Prompt  *string   `json:"prompt"`
	Options *[]string `json:"options"`
	Answer  *int      `json:"answer"`
	Why     *string   `json:"why"`
}

// QuizSetChange: update_quiz_set's input, only the parts to change. Grammar, if sent, replaces
// the whole list (its levels become the set's levels); class_id null takes the set out of its class.
type QuizSetChange struct {
	Name    *string           `json:"name"`
	Grammar map[string]string `json:"grammar"`
	ClassID MaybeNull         `json:"class_id"`
}

// MaybeNull tells "not sent" (Sent false) from "sent as null" (Sent true, Value nil).
// Java comparison: like an Optional<Optional<String>>.
type MaybeNull struct {
	Sent  bool
	Value *string
}

func (m *MaybeNull) UnmarshalJSON(raw []byte) error {
	m.Sent = true
	return json.Unmarshal(raw, &m.Value)
}

func (c *QuizSetChange) check() []string {
	var problems []string
	if c.Name == nil && c.Grammar == nil && !c.ClassID.Sent {
		problems = append(problems, "(body): send at least one of name, grammar, class_id")
	}
	if c.Grammar != nil && len(c.Grammar) == 0 {
		problems = append(problems, "(body): give the grammar for at least one level")
	}
	for _, text := range c.Grammar {
		if utf8.RuneCountInString(text) > MAX_GRAMMAR_LENGTH {
			problems = append(problems, fmt.Sprintf("(body): keep each level's grammar under %d characters", MAX_GRAMMAR_LENGTH))
			break
		}
	}
	return problems
}

type NewQuizSet struct {
	Name    string            `json:"name"`
	Grammar map[string]string `json:"grammar"`
	Quizzes [][]QuestionIn    `json:"quizzes"`
	ClassID *string           `json:"class_id"`
}

func (s *NewQuizSet) check() []string {
	var problems []string
	for qi, quiz := range s.Quizzes {
		for pi, q := range quiz {
			if p := q.problem(); p != "" {
				problems = append(problems, fmt.Sprintf("quizzes.%d.%d: %s", qi, pi, p))
			}
		}
	}
	if len(s.Grammar) == 0 {
		problems = append(problems, "(body): give the grammar for at least one level")
	}
	for _, text := range s.Grammar {
		if utf8.RuneCountInString(text) > MAX_GRAMMAR_LENGTH {
			problems = append(problems, fmt.Sprintf("(body): keep each level's grammar under %d characters", MAX_GRAMMAR_LENGTH))
			break
		}
	}
	total := 0
	for _, quiz := range s.Quizzes {
		total += len(quiz)
		if len(quiz) == 0 || len(quiz) > MAX_QUESTIONS_PER_QUIZ {
			problems = append(problems, fmt.Sprintf("(body): each quiz needs 1-%d questions", MAX_QUESTIONS_PER_QUIZ))
			break
		}
	}
	if total > MAX_QUESTIONS_PER_CALL {
		problems = append(problems, fmt.Sprintf("(body): at most %d questions at once", MAX_QUESTIONS_PER_CALL))
	}
	return problems
}

func checkQuestions(questions []QuestionIn) []string {
	var problems []string
	for i, q := range questions {
		if p := q.problem(); p != "" {
			problems = append(problems, fmt.Sprintf("%d: %s", i, p))
		}
	}
	return problems
}

const (
	QUESTION_COLUMNS = "id,quiz,position,level,kind,prompt,options,answer,why"
	SET_COLUMNS      = "id,name,levels,grammar,quiz_count,class_id,created_at"
)

func quizSetLink(appURL, setID string) string { return appURL + "/quiz/" + setID }

func listQuizSets(db *UserDb, appURL, classID string) ([]Row, error) {
	filters := Filters{}
	if classID != "" {
		filters["class_id"] = "eq." + classID
	}
	// quiz_questions(count) asks PostgREST to add how many questions each set has.
	rows, err := db.Select("quiz_sets", SET_COLUMNS+",quiz_questions(count)", filters, "created_at.desc")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		count := 0
		if list, ok := row["quiz_questions"].([]any); ok && len(list) > 0 {
			if first, ok := list[0].(map[string]any); ok {
				count = toInt(first["count"])
			}
		}
		delete(row, "quiz_questions")
		delete(row, "grammar")
		row["question_count"] = count
		row["link"] = quizSetLink(appURL, str(row["id"]))
	}
	return rows, nil
}

func getQuizSet(db *UserDb, appURL, setID string) (Row, error) {
	quizSet, err := db.SelectOne("quiz_sets", SET_COLUMNS, Filters{"id": "eq." + setID}, "quiz set")
	if err != nil {
		return nil, err
	}
	questions, err := db.Select("quiz_questions", QUESTION_COLUMNS, Filters{"set_id": "eq." + setID}, "quiz.asc,position.asc")
	if err != nil {
		return nil, err
	}
	quizzes := []Row{}
	for n := 1; n <= toInt(quizSet["quiz_count"]); n++ {
		inQuiz := []Row{}
		for _, q := range questions {
			if toInt(q["quiz"]) == n {
				inQuiz = append(inQuiz, q)
			}
		}
		quizzes = append(quizzes, Row{"quiz": n, "questions": inQuiz})
	}
	quizSet["quizzes"] = quizzes
	quizSet["link"] = quizSetLink(appURL, setID)
	return quizSet, nil
}

// createQuizSet makes the set and all its questions in one database transaction, with the daily
// limit check and the usage row (kiko_create_quiz_set): never a half-made set.
func createQuizSet(db *UserDb, appURL string, input NewQuizSet, change ChangeCount) (Row, error) {
	levels := make([]string, 0, len(input.Grammar))
	for level := range input.Grammar {
		levels = append(levels, level)
	}
	sort.Strings(levels)
	if err := checkLevels(input.Quizzes, levels); err != nil {
		return nil, err
	}
	rows := []Row{}
	for qi, quiz := range input.Quizzes {
		for pi, q := range quiz {
			rows = append(rows, questionRow(qi+1, pi+1, q))
		}
	}
	var setID string
	err := db.RPC("kiko_create_quiz_set", Row{
		"p_set": Row{
			"name":       strings.TrimSpace(input.Name),
			"levels":     levels,
			"grammar":    input.Grammar,
			"quiz_count": len(input.Quizzes),
			"class_id":   input.ClassID,
		},
		"p_questions": rows, "p_tool": change.Tool, "p_daily_limit": change.DailyLimit,
	}, &setID)
	if err != nil {
		return nil, err
	}
	return getQuizSet(db, appURL, setID)
}

func addQuestions(db *UserDb, appURL, setID string, quiz int, questions []QuestionIn, change ChangeCount) (Row, error) {
	if len(questions) == 0 || len(questions) > MAX_QUESTIONS_PER_CALL {
		return nil, badInputCode("too_many_items", "Add 1-%d questions at a time.", MAX_QUESTIONS_PER_CALL)
	}
	quizSet, err := db.SelectOne("quiz_sets", "id,levels,quiz_count", Filters{"id": "eq." + setID}, "quiz set")
	if err != nil {
		return nil, err
	}
	count := toInt(quizSet["quiz_count"])
	highest := min(count+1, MAX_QUIZZES_PER_SET)
	if quiz < 1 || quiz > highest {
		return nil, badInput("This set has %d quizzes: use a quiz number from 1 to %d.", count, highest)
	}
	if err := checkLevels([][]QuestionIn{questions}, strings_(quizSet["levels"])); err != nil {
		return nil, err
	}
	existing, err := db.Select("quiz_questions", "position", Filters{"set_id": "eq." + setID, "quiz": fmt.Sprint("eq.", quiz)}, "")
	if err != nil {
		return nil, err
	}
	if len(existing)+len(questions) > MAX_QUESTIONS_PER_QUIZ {
		return nil, badInputCode("too_many_items", "A quiz can have at most %d questions.", MAX_QUESTIONS_PER_QUIZ)
	}
	// The questions, positions after the last one and a bigger quiz_count, in one transaction
	// (kiko_add_quiz_questions, which checks the quiz size again under a lock).
	var ignored any
	if err := db.RPC("kiko_add_quiz_questions", Row{
		"p_set_id": setID, "p_quiz": quiz, "p_questions": questions,
		"p_tool": change.Tool, "p_daily_limit": change.DailyLimit, "p_max_per_quiz": MAX_QUESTIONS_PER_QUIZ,
	}, &ignored); err != nil {
		return nil, err
	}
	return getQuizSet(db, appURL, setID)
}

// updateQuizSet changes a set's name, grammar (and so its levels) or class.
func updateQuizSet(db *UserDb, appURL, setID string, change QuizSetChange) (Row, error) {
	values := Row{}
	if change.Name != nil {
		values["name"] = strings.TrimSpace(*change.Name)
	}
	if change.ClassID.Sent {
		values["class_id"] = change.ClassID.Value
	}
	if change.Grammar != nil {
		levels := make([]string, 0, len(change.Grammar))
		for level := range change.Grammar {
			levels = append(levels, level)
		}
		sort.Strings(levels)
		// A level can only go when no question uses it.
		used, err := db.Select("quiz_questions", "level", Filters{"set_id": "eq." + setID}, "")
		if err != nil {
			return nil, err
		}
		orphaned := []string{}
		for _, q := range used {
			if l := str(q["level"]); !slices.Contains(levels, l) && !slices.Contains(orphaned, l) {
				orphaned = append(orphaned, l)
			}
		}
		sort.Strings(orphaned)
		if len(orphaned) > 0 {
			which := "that level"
			if len(orphaned) > 1 {
				which = "those levels"
			}
			return nil, badInput("Some questions are for %s: keep the grammar for %s, or remove those questions first.", strings.Join(orphaned, ", "), which)
		}
		values["levels"], values["grammar"] = levels, change.Grammar
	}
	if _, err := db.Update("quiz_sets", Filters{"id": "eq." + setID}, values, "quiz set"); err != nil {
		return nil, err
	}
	return getQuizSet(db, appURL, setID)
}

func changeQuestion(db *UserDb, appURL, questionID string, change QuestionChange) (Row, error) {
	current, err := db.SelectOne("quiz_questions", QUESTION_COLUMNS+",set_id", Filters{"id": "eq." + questionID}, "question")
	if err != nil {
		return nil, err
	}
	if change.Level != nil {
		// Only a level the set has, as when making or adding questions.
		quizSet, err := db.SelectOne("quiz_sets", "levels", Filters{"id": "eq." + str(current["set_id"])}, "quiz set")
		if err != nil {
			return nil, err
		}
		if err := checkLevels([][]QuestionIn{{{Level: *change.Level}}}, strings_(quizSet["levels"])); err != nil {
			return nil, err
		}
	}
	merged := QuestionIn{
		Level: str(current["level"]), Kind: str(current["kind"]), Prompt: str(current["prompt"]),
		Options: strings_(current["options"]), Answer: toInt(current["answer"]), Why: str(current["why"]),
	}
	// Only the fields that were sent.
	if change.Level != nil {
		merged.Level = *change.Level
	}
	if change.Kind != nil {
		merged.Kind = *change.Kind
	}
	if change.Prompt != nil {
		merged.Prompt = *change.Prompt
	}
	if change.Options != nil {
		merged.Options = *change.Options
	}
	if change.Answer != nil {
		merged.Answer = *change.Answer
	}
	if change.Why != nil {
		merged.Why = *change.Why
	}
	// The whole question must still make sense (the field rules too: a prompt can't become empty).
	if problems := checkSchema("QuestionIn", questionSchema(), toJSONValue(merged)); len(problems) > 0 {
		return nil, badInput("That change would break the question: %s", strings.Join(problems, "; "))
	}
	if p := merged.problem(); p != "" {
		return nil, badInput("That change would break the question: %s", p)
	}
	changed, err := db.Update("quiz_questions", Filters{"id": "eq." + questionID}, toJSONValue(merged).(map[string]any), "question")
	if err != nil {
		return nil, err
	}
	setID := str(current["set_id"])
	changed["set_id"] = setID
	changed["link"] = quizSetLink(appURL, setID)
	return changed, nil
}

// removeQuestion removes one question and answers with the whole set as it is now.
func removeQuestion(db *UserDb, appURL, questionID string) (Row, error) {
	current, err := db.SelectOne("quiz_questions", "set_id", Filters{"id": "eq." + questionID}, "question")
	if err != nil {
		return nil, err
	}
	if err := db.Delete("quiz_questions", Filters{"id": "eq." + questionID}, "question"); err != nil {
		return nil, err
	}
	return getQuizSet(db, appURL, str(current["set_id"]))
}

// deleteQuizSet: its questions go too (the database removes them "on delete cascade").
func deleteQuizSet(db *UserDb, setID string) error {
	return db.Delete("quiz_sets", Filters{"id": "eq." + setID}, "quiz set")
}

func questionRow(quiz, position int, q QuestionIn) Row {
	row := toJSONValue(q).(map[string]any)
	row["quiz"], row["position"] = quiz, position
	return row
}

func checkLevels(quizzes [][]QuestionIn, levels []string) error {
	wrong := []string{}
	for _, quiz := range quizzes {
		for _, q := range quiz {
			if !slices.Contains(levels, q.Level) && !slices.Contains(wrong, q.Level) {
				wrong = append(wrong, q.Level)
			}
		}
	}
	if len(wrong) > 0 {
		sort.Strings(wrong)
		return badInput("Some questions are for %s, but this set only has %s.", strings.Join(wrong, ", "), strings.Join(levels, ", "))
	}
	return nil
}

// questionSchema: one question's JSON Schema, taken from add_quiz_questions in tools.json.
func questionSchema() any {
	schema := toolInputSchema("add_quiz_questions")
	return schema["properties"].(map[string]any)["questions"].(map[string]any)["items"]
}

// ---- Small helpers for JSON values ---------------------------------------------------------

// toInt: a JSON number (float64) as an int.
func toInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	}
	return 0
}

// strings_: a JSON list of strings ([]any) as []string.
func strings_(v any) []string {
	out := []string{}
	if list, ok := v.([]any); ok {
		for _, x := range list {
			out = append(out, str(x))
		}
	}
	return out
}

// toJSONValue: a Go struct as plain JSON values (maps, lists, float64...), as if read from JSON.
func toJSONValue(v any) any {
	raw, _ := json.Marshal(v)
	var out any
	_ = json.Unmarshal(raw, &out)
	return out
}

// num: a JSON number (float64) as a float64; anything else is 0.
func num(v any) float64 {
	f, _ := v.(float64)
	return f
}
