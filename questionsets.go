package main

// Question sets: a teacher's own conversation questions, each with up to 3 follow-up questions,
// for speaking activities (pairs, groups, a question on the board). Tables question_sets and
// set_questions (supabase/migrations/20261210140000_question_sets.sql).
//
// A set is private to its owner unless shared: "link" (anyone with its share code can see it and
// copy it into their own sets; the copy names the original) or "public" (listed for everyone;
// only an admin can choose that). Copies are the copier's own: changing one never changes the
// original.
//
// Import and export: create_question_set and add_questions take the questions as a list or as
// CSV text (question, follow_up_1, follow_up_2, follow_up_3, level); the web API also gives a
// set as a CSV file (GET /question-sets/{set_id}/export). The JSON export is get_question_set's
// answer, which create_question_set takes back as it is.

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

// ===========================================================================
// Settings
// ===========================================================================

const (
	MAX_SET_QUESTIONS          = 200 // the database allows 200 (kiko_check_question_count)
	MAX_SET_QUESTIONS_PER_CALL = 200
	MAX_FOLLOW_UPS             = 3
	MAX_SET_QUESTION_LENGTH    = 300
	MAX_FOLLOW_UP_LENGTH       = 200
	MAX_CSV_LENGTH             = 200_000 // characters of CSV in one call
)

var CEFR_LEVELS = []string{"A1", "A2", "B1", "B2", "C1", "C2"}

// The CSV columns, in order (the first row may be these names; it is then skipped).
var CSV_COLUMNS = []string{"question", "follow_up_1", "follow_up_2", "follow_up_3", "level"}

// ===========================================================================

// SetQuestionIn is one question as sent.
type SetQuestionIn struct {
	Text      string   `json:"text"`
	FollowUps []string `json:"follow_ups"`
	Level     *string  `json:"level"`
}

func (q *SetQuestionIn) tidy() {
	q.Text = strings.TrimSpace(q.Text)
	kept := []string{}
	for _, f := range q.FollowUps {
		if f = strings.TrimSpace(f); f != "" {
			kept = append(kept, f)
		}
	}
	q.FollowUps = kept
	if q.Level != nil {
		level := strings.ToUpper(strings.TrimSpace(*q.Level))
		q.Level = &level
		if level == "" {
			q.Level = nil
		}
	}
}

// problem: the rules for one question. "" when it is fine.
func (q SetQuestionIn) problem() string {
	switch {
	case q.Text == "" || utf8.RuneCountInString(q.Text) > MAX_SET_QUESTION_LENGTH:
		return fmt.Sprintf("a question needs 1-%d characters", MAX_SET_QUESTION_LENGTH)
	case len(q.FollowUps) > MAX_FOLLOW_UPS:
		return fmt.Sprintf("at most %d follow-up questions", MAX_FOLLOW_UPS)
	case q.Level != nil && !slices.Contains(CEFR_LEVELS, *q.Level):
		return "level must be one of " + strings.Join(CEFR_LEVELS, ", ")
	}
	for _, f := range q.FollowUps {
		if utf8.RuneCountInString(f) > MAX_FOLLOW_UP_LENGTH {
			return fmt.Sprintf("each follow-up needs 1-%d characters", MAX_FOLLOW_UP_LENGTH)
		}
	}
	return ""
}

// checkSetQuestions tidies the questions (spaces, empty follow-ups, level case) and lists problems.
func checkSetQuestions(questions []SetQuestionIn, where string) []string {
	var problems []string
	if len(questions) == 0 || len(questions) > MAX_SET_QUESTIONS_PER_CALL {
		problems = append(problems, fmt.Sprintf("%s: send 1-%d questions", where, MAX_SET_QUESTIONS_PER_CALL))
	}
	for i := range questions {
		questions[i].tidy()
		if p := questions[i].problem(); p != "" {
			problems = append(problems, fmt.Sprintf("%s.%d: %s", where, i, p))
		}
	}
	return problems
}

// questionsFromCSV reads CSV text: one question a row, then up to 3 follow-ups, then a level
// (all but the question may be empty or left out). A first row of column names is skipped.
func questionsFromCSV(text string) ([]SetQuestionIn, error) {
	if utf8.RuneCountInString(text) > MAX_CSV_LENGTH {
		return nil, badInputCode("too_many_items", "The CSV is too long: at most %d characters.", MAX_CSV_LENGTH)
	}
	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(text, "\uFEFF"))) // Excel's byte-order mark
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true
	var out []SetQuestionIn
	for n := 0; ; n++ {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, badRequestBody("csv: " + err.Error())
		}
		if n == 0 && len(record) > 0 && slices.Contains([]string{"question", "questions", "text"}, strings.ToLower(strings.TrimSpace(record[0]))) {
			continue
		}
		if len(record) == 0 || strings.TrimSpace(record[0]) == "" {
			continue
		}
		q := SetQuestionIn{Text: record[0]}
		for i := 1; i < len(record) && i <= MAX_FOLLOW_UPS; i++ {
			q.FollowUps = append(q.FollowUps, record[i])
		}
		if len(record) > MAX_FOLLOW_UPS+1 {
			level := record[MAX_FOLLOW_UPS+1]
			q.Level = &level
		}
		out = append(out, q)
	}
	return out, nil
}

// questionsIn: the questions sent as a list, or as CSV text (one of the two).
func questionsIn(list []SetQuestionIn, csvText, where string) ([]SetQuestionIn, error) {
	if strings.TrimSpace(csvText) != "" {
		if len(list) > 0 {
			return nil, badRequestBody(where + ": send the questions as a list or as csv, not both")
		}
		var err error
		if list, err = questionsFromCSV(csvText); err != nil {
			return nil, err
		}
		where = "csv"
	}
	return list, checked(checkSetQuestions(list, where))
}

// NewQuestionSet: create_question_set's input. get_question_set's answer fits it as it is (the
// extra fields are ignored), so a set exported as JSON comes back in unchanged.
type NewQuestionSet struct {
	Name      string          `json:"name"`
	Purpose   string          `json:"purpose"`
	Levels    []string        `json:"levels"`
	Language  string          `json:"language"`
	Questions []SetQuestionIn `json:"questions"`
	CSV       string          `json:"csv"`
}

// QuestionSetChange: update_question_set's input, only the parts to change.
type QuestionSetChange struct {
	Name     *string   `json:"name"`
	Purpose  *string   `json:"purpose"`
	Levels   *[]string `json:"levels"`
	Language *string   `json:"language"`
	Active   *bool     `json:"active"`
}

// SetQuestionChange: change_question's input, only the parts to change (level null = none).
type SetQuestionChange struct {
	Text      *string   `json:"text"`
	FollowUps *[]string `json:"follow_ups"`
	Level     MaybeNull `json:"level"`
	Active    *bool     `json:"active"`
}

const (
	QUESTION_SET_COLUMNS = "id,owner_id,name,purpose,levels,language,sharing,share_code,copied_from,copied_from_name,copied_from_owner,active,created_at,updated_at"
	SET_QUESTION_COLUMNS = "id,text,follow_ups,level,position,active"
)

func questionSetLink(appURL, setID string) string { return appURL + "/question-sets/" + setID }
func shareLink(appURL, code string) string        { return appURL + "/question-sets/shared/" + code }

// describeSet: the answer's shape for one set (without its questions). "kind" says whose it is:
// mine, copied (mine, copied from a shared set) or pick (someone else's public set).
func describeSet(row Row, appURL, me string) Row {
	kind := "pick"
	if str(row["owner_id"]) == me {
		kind = "mine"
		if row["copied_from_name"] != nil {
			kind = "copied"
		}
	}
	row["kind"] = kind
	row["link"] = questionSetLink(appURL, str(row["id"]))
	if code := str(row["share_code"]); code != "" && (row["sharing"] != "private") {
		row["share_link"] = shareLink(appURL, code)
	}
	if kind == "pick" { // someone else's: no need to show their id or code
		delete(row, "owner_id")
	}
	return row
}

func listQuestionSets(db *UserDb, appURL, me, kind string) ([]Row, error) {
	rows, err := db.Select("question_sets", QUESTION_SET_COLUMNS+",set_questions(count)", Filters{}, "created_at.desc")
	if err != nil {
		return nil, err
	}
	out := []Row{}
	for _, row := range rows {
		count := 0
		if list, ok := row["set_questions"].([]any); ok && len(list) > 0 {
			if first, ok := list[0].(map[string]any); ok {
				count = toInt(first["count"])
			}
		}
		delete(row, "set_questions")
		row["question_count"] = count
		row = describeSet(row, appURL, me)
		if kind == "" || kind == row["kind"] {
			out = append(out, row)
		}
	}
	return out, nil
}

func getQuestionSet(db *UserDb, appURL, me, setID string) (Row, error) {
	set, err := db.SelectOne("question_sets", QUESTION_SET_COLUMNS, Filters{"id": "eq." + setID}, "question set")
	if err != nil {
		return nil, err
	}
	filters := Filters{"set_id": "eq." + setID}
	if str(set["owner_id"]) != me {
		filters["active"] = "eq.true"
	}
	questions, err := db.Select("set_questions", SET_QUESTION_COLUMNS, filters, "position.asc,created_at.asc")
	if err != nil {
		return nil, err
	}
	set["questions"] = questions
	return describeSet(set, appURL, me), nil
}

func checkSetLevels(levels []string) error {
	for _, l := range levels {
		if !slices.Contains(CEFR_LEVELS, l) {
			return badRequestBody("levels: each must be one of " + strings.Join(CEFR_LEVELS, ", "))
		}
	}
	return nil
}

// createQuestionSet makes the set and its questions in one transaction, with the daily limit
// check (kiko_create_question_set).
func createQuestionSet(db *UserDb, appURL, me string, input NewQuestionSet, change ChangeCount) (Row, error) {
	questions, err := questionsIn(input.Questions, input.CSV, "questions")
	if err != nil {
		return nil, err
	}
	if err := checkSetLevels(input.Levels); err != nil {
		return nil, err
	}
	if input.Levels == nil {
		input.Levels = []string{}
	}
	if input.Language == "" {
		input.Language = "en"
	}
	var setID string
	if err := db.RPC("kiko_create_question_set", Row{
		"p_set": Row{"name": strings.TrimSpace(input.Name), "purpose": strings.TrimSpace(input.Purpose),
			"levels": input.Levels, "language": input.Language},
		"p_questions": questions, "p_tool": change.Tool, "p_daily_limit": change.DailyLimit,
	}, &setID); err != nil {
		return nil, err
	}
	return getQuestionSet(db, appURL, me, setID)
}

// addSetQuestions adds questions at the end of a set (kiko_add_set_questions: one transaction).
func addSetQuestions(db *UserDb, appURL, me, setID string, list []SetQuestionIn, csvText string, change ChangeCount) (Row, error) {
	questions, err := questionsIn(list, csvText, "questions")
	if err != nil {
		return nil, err
	}
	var ignored any
	if err := db.RPC("kiko_add_set_questions", Row{
		"p_set_id": setID, "p_questions": questions, "p_tool": change.Tool, "p_daily_limit": change.DailyLimit,
	}, &ignored); err != nil {
		return nil, err
	}
	return getQuestionSet(db, appURL, me, setID)
}

func updateQuestionSet(db *UserDb, appURL, me, setID string, change QuestionSetChange) (Row, error) {
	values := Row{}
	if change.Name != nil {
		values["name"] = strings.TrimSpace(*change.Name)
	}
	if change.Purpose != nil {
		values["purpose"] = strings.TrimSpace(*change.Purpose)
	}
	if change.Levels != nil {
		if err := checkSetLevels(*change.Levels); err != nil {
			return nil, err
		}
		values["levels"] = *change.Levels
	}
	if change.Language != nil {
		values["language"] = *change.Language
	}
	if change.Active != nil {
		values["active"] = *change.Active
	}
	if len(values) == 0 {
		return nil, badRequestBody("(body): send at least one of name, purpose, levels, language, active")
	}
	if _, err := db.Update("question_sets", Filters{"id": "eq." + setID, "owner_id": "eq." + me}, values, "question set"); err != nil {
		return nil, err
	}
	return getQuestionSet(db, appURL, me, setID)
}

// shareQuestionSet: private, link (a share code anyone can copy from) or public (admins only).
func shareQuestionSet(db *UserDb, appURL, me, setID, sharing string) (Row, error) {
	if _, err := db.Update("question_sets", Filters{"id": "eq." + setID, "owner_id": "eq." + me}, Row{"sharing": sharing}, "question set"); err != nil {
		return nil, err
	}
	return getQuestionSet(db, appURL, me, setID)
}

func copyQuestionSet(db *UserDb, appURL, me, code string) (Row, error) {
	var setID string
	if err := db.RPC("kiko_copy_question_set", Row{"p_code": strings.ToUpper(strings.TrimSpace(code))}, &setID); err != nil {
		return nil, err
	}
	return getQuestionSet(db, appURL, me, setID)
}

func deleteQuestionSet(db *UserDb, me, setID string) (Row, error) {
	if err := db.Delete("question_sets", Filters{"id": "eq." + setID, "owner_id": "eq." + me}, "question set"); err != nil {
		return nil, err
	}
	return Row{"deleted": true, "set_id": setID}, nil
}

// changeSetQuestion changes one question in one of the teacher's own sets and answers with the set.
func changeSetQuestion(db *UserDb, appURL, me, questionID string, change SetQuestionChange) (Row, error) {
	// Check the parts sent with the same rules as a new question (a stand-in text when the text
	// isn't changing).
	q := SetQuestionIn{Text: "unchanged", Level: change.Level.Value}
	if change.Text != nil {
		q.Text = *change.Text
	}
	if change.FollowUps != nil {
		q.FollowUps = *change.FollowUps
	}
	q.tidy()
	if p := q.problem(); p != "" {
		return nil, badRequestBody("(body): " + p)
	}
	values := Row{}
	if change.Text != nil {
		values["text"] = q.Text
	}
	if change.FollowUps != nil {
		values["follow_ups"] = q.FollowUps
	}
	if change.Level.Sent {
		values["level"] = q.Level
	}
	if change.Active != nil {
		values["active"] = *change.Active
	}
	if len(values) == 0 {
		return nil, badRequestBody("(body): send at least one of text, follow_ups, level, active")
	}
	row, err := db.Update("set_questions", Filters{"id": "eq." + questionID}, values, "question")
	if err != nil {
		return nil, err
	}
	return getQuestionSet(db, appURL, me, str(row["set_id"]))
}

func removeSetQuestion(db *UserDb, appURL, me, questionID string) (Row, error) {
	row, err := db.SelectOne("set_questions", "id,set_id", Filters{"id": "eq." + questionID}, "question")
	if err != nil {
		return nil, err
	}
	if err := db.Delete("set_questions", Filters{"id": "eq." + questionID}, "question"); err != nil {
		return nil, err
	}
	return getQuestionSet(db, appURL, me, str(row["set_id"]))
}

// CSVFile: an answer the web API sends as a CSV download instead of JSON.
type CSVFile struct {
	Name string
	Text string
}

// questionSetCSV: the set's questions as CSV (the same columns create_question_set reads).
func questionSetCSV(set Row) (CSVFile, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write(CSV_COLUMNS)
	questions, _ := set["questions"].([]Row)
	for _, q := range questions {
		if q["active"] == false {
			continue
		}
		record := []string{str(q["text"])}
		followUps := strings_(q["follow_ups"])
		for i := 0; i < MAX_FOLLOW_UPS; i++ {
			if i < len(followUps) {
				record = append(record, followUps[i])
			} else {
				record = append(record, "")
			}
		}
		record = append(record, str(q["level"]))
		_ = w.Write(record)
	}
	w.Flush()
	return CSVFile{Name: fileName(str(set["name"])) + ".csv", Text: buf.String()}, w.Error()
}

// fileName: a safe file name from a set's name ("Ice breakers!" → "ice-breakers").
func fileName(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "questions"
	}
	return out
}
