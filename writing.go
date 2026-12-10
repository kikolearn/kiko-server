package main

// Marking writing: the teacher's assistant marks typed essays and saves them as a
// CLASS SET, the same table a front-end app can use for writing marked from scans. The feedback has the
// shape in shared/feedback.schema.json, the same as mark_essay's.

import (
	"cmp"
	"fmt"
	"strings"
	"time"
)

// ===========================================================================
// Settings
// ===========================================================================

const MAX_ESSAYS_PER_CALL = 30

// ===========================================================================

var AREAS = []string{"Content", "Organisation", "Grammar", "Vocabulary"}

type Correction struct {
	Original    string `json:"original"`
	Corrected   string `json:"corrected"`
	Explanation string `json:"explanation"`
	Type        string `json:"type"`
}

type Criterion struct {
	Criterion string `json:"criterion"`
	Level     string `json:"level"`
	Comment   string `json:"comment"`
}

type FocusGrammar struct {
	UsedWell  []string `json:"used_well"`
	ToImprove []string `json:"to_improve"`
	Comment   string   `json:"comment"`
}

type Paragraphing struct {
	Comment            string   `json:"comment"`
	NewParagraphBefore []string `json:"new_paragraph_before"`
}

// Feedback is the marker's feedback (shared/feedback.schema.json).
type Feedback struct {
	CEFRLevel        string        `json:"cefr_level"`
	Confidence       string        `json:"confidence"`
	LevelExplanation string        `json:"level_explanation"`
	Summary          string        `json:"summary"`
	Strengths        []string      `json:"strengths"`
	Criteria         []Criterion   `json:"criteria"`
	Corrections      []Correction  `json:"corrections"`
	FocusGrammar     *FocusGrammar `json:"focus_grammar"` // null when there was no grammar point
	Paragraphing     Paragraphing  `json:"paragraphing"`
	NextSteps        []string      `json:"next_steps"`
}

type MarkedEssay struct {
	StudentName string   `json:"student_name"`
	Text        string   `json:"text"`
	Feedback    Feedback `json:"feedback"`
	MarkedBy    string   `json:"marked_by,omitempty"` // "school_marker" or "assistant" (the default)
}

// problem: the four areas must come in the school's order.
func (e MarkedEssay) problem() string {
	for i, c := range e.Feedback.Criteria {
		if i >= len(AREAS) || c.Criterion != AREAS[i] {
			return "criteria must be Content, Organisation, Grammar, Vocabulary, in that order"
		}
	}
	return ""
}

func checkEssays(essays []MarkedEssay, path string) []string {
	var problems []string
	for i, e := range essays {
		if p := e.problem(); p != "" {
			problems = append(problems, fmt.Sprintf("%s%d.feedback: %s", path, i, p))
		}
	}
	return problems
}

type NewMarkedSet struct {
	ClassID      string        `json:"class_id"`
	Title        string        `json:"title"`
	Level        string        `json:"level"`
	Task         string        `json:"task"`
	GrammarFocus string        `json:"grammar_focus"`
	Essays       []MarkedEssay `json:"essays"`
}

func (s *NewMarkedSet) check() []string { return checkEssays(s.Essays, "essays.") }

// plain: curly quotes count as straight ones .
var plain = strings.NewReplacer("’", "'", "‘", "'", "“", `"`, "”", `"`).Replace

// checkEssay: every correction must point at real words in the text, or a front end can't
// underline it. A paragraph start that isn't found is just left out.
func checkEssay(essay MarkedEssay) (MarkedEssay, error) {
	text := plain(essay.Text)
	missing := []string{}
	for _, c := range essay.Feedback.Corrections {
		if !strings.Contains(text, plain(c.Original)) {
			missing = append(missing, `"`+c.Original+`"`)
		}
	}
	if len(missing) > 0 {
		return essay, badInput("%s: these corrections aren't copied exactly from the text: %s. Copy the 'original' character for character.",
			essay.StudentName, strings.Join(missing[:min(5, len(missing))], "; "))
	}
	kept := []string{}
	for _, p := range essay.Feedback.Paragraphing.NewParagraphBefore {
		if strings.Contains(text, plain(p)) {
			kept = append(kept, p)
		}
	}
	essay.Feedback.Paragraphing.NewParagraphBefore = kept
	return essay, nil
}

// studentKey: the key for a student's progress.
func studentKey(name string) string { return strings.ToLower(strings.Join(strings.Fields(name), " ")) }

func classSetLink(appURL, setID string) string { return appURL + "/class-sets/" + setID }

func listClassSets(db *UserDb, appURL, classID string) ([]Row, error) {
	filters := Filters{}
	if classID != "" {
		filters["class_id"] = "eq." + classID
	}
	rows, err := db.Select("class_sets", "id,title,class_id,class_name,course,level,task,page_count,created_at", filters, "created_at.desc")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		row["link"] = classSetLink(appURL, str(row["id"]))
	}
	return rows, nil
}

func getClassSet(db *UserDb, appURL, setID string) (Row, error) {
	markedSet, err := db.SelectOne("class_sets", "id,title,class_id,class_name,course,level,task,grammar_focus,created_at", Filters{"id": "eq." + setID}, "class set")
	if err != nil {
		return nil, err
	}
	pages, err := db.Select("class_set_pages", "page_number,student_name,status,cefr_level,band,area_levels,feedback,continues_page,marked_by", Filters{"set_id": "eq." + setID}, "page_number.asc")
	if err != nil {
		return nil, err
	}
	students := []Row{}
	for _, p := range pages {
		if p["continues_page"] != nil {
			continue // a later page of the student before it
		}
		level := p["cefr_level"]
		if str(level) == "" {
			level = p["band"]
		}
		feedback, _ := p["feedback"].(map[string]any)
		corrections, _ := feedback["corrections"].([]any)
		students = append(students, Row{
			"student_name": p["student_name"], "status": p["status"], "level": level,
			"area_levels": p["area_levels"], "summary": feedback["summary"], "corrections": len(corrections),
			"marked_by": p["marked_by"],
		})
	}
	markedSet["students"] = students
	markedSet["link"] = classSetLink(appURL, setID)
	return markedSet, nil
}

// createMarkedSet saves the set and its pages in one database transaction, with the daily limit
// check and the usage row (kiko_save_marked_essays): never a half-made set.
func createMarkedSet(db *UserDb, appURL string, input NewMarkedSet, change ChangeCount) (Row, error) {
	essays, err := checkAll(input.Essays)
	if err != nil {
		return nil, err
	}
	theClass, err := generalEnglishClass(db, input.ClassID)
	if err != nil {
		return nil, err
	}
	markedSet := Row{
		"class_id": input.ClassID, "course": "general", "title": strings.TrimSpace(input.Title),
		"class_name": theClass["name"], "level": input.Level, "task": strings.TrimSpace(input.Task),
		"grammar_focus": strings.TrimSpace(input.GrammarFocus), "file_name": "",
	}
	pages, err := pageRows(db, markedSet, theClass, essays)
	if err != nil {
		return nil, err
	}
	var setID string
	if err := db.RPC("kiko_save_marked_essays", Row{
		"p_set": markedSet, "p_pages": pages, "p_tool": change.Tool, "p_daily_limit": change.DailyLimit,
	}, &setID); err != nil {
		return nil, err
	}
	return getClassSet(db, appURL, setID)
}

func addMarkedEssays(db *UserDb, appURL, setID string, input []MarkedEssay, change ChangeCount) (Row, error) {
	if len(input) == 0 || len(input) > MAX_ESSAYS_PER_CALL {
		return nil, badInputCode("too_many_items", "Add 1-%d essays at a time.", MAX_ESSAYS_PER_CALL)
	}
	essays, err := checkAll(input)
	if err != nil {
		return nil, err
	}
	markedSet, err := db.SelectOne("class_sets", "id,class_id,class_name,course,task,grammar_focus,page_count", Filters{"id": "eq." + setID}, "class set")
	if err != nil {
		return nil, err
	}
	if str(markedSet["course"]) != "general" || str(markedSet["class_id"]) == "" {
		return nil, badInput("Essays can only be added to a General English class set that belongs to a class.")
	}
	theClass, err := generalEnglishClass(db, str(markedSet["class_id"]))
	if err != nil {
		return nil, err
	}
	pages, err := pageRows(db, markedSet, theClass, essays)
	if err != nil {
		return nil, err
	}
	// Pages after the last one and the new page_count, in one transaction (kiko_add_marked_essays).
	var ignored any
	if err := db.RPC("kiko_add_marked_essays", Row{
		"p_set_id": setID, "p_pages": pages, "p_tool": change.Tool, "p_daily_limit": change.DailyLimit,
	}, &ignored); err != nil {
		return nil, err
	}
	return getClassSet(db, appURL, setID)
}

func checkAll(input []MarkedEssay) ([]MarkedEssay, error) {
	essays := make([]MarkedEssay, len(input))
	for i, e := range input {
		checked, err := checkEssay(e)
		if err != nil {
			return nil, err
		}
		essays[i] = checked
	}
	return essays, nil
}

func generalEnglishClass(db *UserDb, classID string) (Row, error) {
	theClass, err := db.SelectOne("classes", "id,name,course", Filters{"id": "eq." + classID}, "class")
	if err != nil {
		return nil, err
	}
	if str(theClass["course"]) == "ielts" {
		return nil, badInputCode("not_supported_yet", "This is an IELTS class. Saving IELTS marking from an assistant isn't ready yet.")
	}
	return theClass, nil
}

// pageRows: the class_set_pages rows for these essays, in order (the database numbers the pages).
func pageRows(db *UserDb, markedSet, theClass Row, essays []MarkedEssay) ([]Row, error) {
	// Link each essay to the student in the class list when the name matches exactly.
	students, err := db.Select("class_students", "id,student_key", Filters{"class_id": "eq." + str(theClass["id"])}, "")
	if err != nil {
		return nil, err
	}
	byKey := map[string]any{}
	for _, s := range students {
		byKey[str(s["student_key"])] = s["id"]
	}
	today := time.Now().UTC().Format("2006-01-02") // Go writes date formats as an example date
	rows := []Row{}
	for _, essay := range essays {
		name := strings.Join(strings.Fields(essay.StudentName), " ")
		areas := Row{}
		for _, c := range essay.Feedback.Criteria {
			areas[c.Criterion] = c.Level
		}
		rows = append(rows, Row{
			"student_name": name,
			"student_key":  studentKey(name), "student_id": byKey[studentKey(name)],
			"photo_path": "", "status": "done", "transcript": strings.TrimSpace(essay.Text),
			// Looks like a sheet with a name on it, so it counts as a first page.
			"sheet": Row{
				"student_name": name, "class_name": theClass["name"], "sheet_date": today,
				"task": str(markedSet["task"]), "grammar_focus": str(markedSet["grammar_focus"]),
				"guessed_words": []string{}, "legibility": "typed", "note": "Typed in and marked by your AI assistant.",
			},
			"feedback": essay.Feedback, "cefr_level": essay.Feedback.CEFRLevel,
			"area_levels": areas, "reading_checked": true, "marked_by": cmp.Or(essay.MarkedBy, "assistant"),
		})
	}
	return rows, nil
}
