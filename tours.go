package main

// GPS tours: read, make and change a teacher's tours.
//
// A tour is a set of STOPS (places) with TASKS at each one. `stops` is SAVED in the same shape as
// the players' `TourStop` shape, with camelCase names (radiusM, backupCode); the
// tools take AND answer with snake_case (radius_m, backup_code, word_target).
//
// Stop and task ids are what students' saved work is filed under, so they never change: a stop or
// task sent back with its id keeps it.

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ===========================================================================
// Settings
// ===========================================================================

const (
	DEFAULT_RADIUS_M = 40 // a stop opens within this many metres
	MAX_STOPS        = 30
	// A stop further than this from the meeting point is refused (it also catches swapped lat/lng).
	MAX_STOP_DISTANCE_KM = 5
)

// ===========================================================================

type Place struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

type MeetingPoint struct {
	Name string  `json:"name"`
	Lat  float64 `json:"lat"`
	Lng  float64 `json:"lng"`
}

type TaskIn struct {
	ID         *string `json:"id"` // only when changing a tour: keep this task's id
	Kind       string  `json:"kind"`
	Prompt     string  `json:"prompt"`
	WordTarget *int    `json:"word_target"`
	Sentences  *int    `json:"sentences"` // full sentences wanted (the player checks them: sentences.go)
}

// FinalTaskIn: the optional longer writing after the stops ("Describe your day").
type FinalTaskIn struct {
	Prompt     string `json:"prompt"`
	WordTarget int    `json:"word_target"`
}

// forApp: the saved shape (camelCase, like the stops).
func (f *FinalTaskIn) forApp() Row {
	if f == nil {
		return nil
	}
	return Row{"prompt": strings.TrimSpace(f.Prompt), "wordTarget": f.WordTarget}
}

// MaybeFinalTask: a final_task that was sent (null = remove it) or not.
type MaybeFinalTask struct {
	Sent  bool
	Value *FinalTaskIn
}

func (m *MaybeFinalTask) UnmarshalJSON(raw []byte) error {
	m.Sent = true
	return json.Unmarshal(raw, &m.Value)
}

type StopIn struct {
	ID         *string  `json:"id"` // only when resending a tour's stops: keep this stop's id
	Name       string   `json:"name"`
	Area       string   `json:"area"`
	At         Place    `json:"at"`
	RadiusM    *int     `json:"radius_m"` // nil = not sent: DEFAULT_RADIUS_M
	Clue       string   `json:"clue"`
	BackupCode *string  `json:"backup_code"`
	Tasks      []TaskIn `json:"tasks"`
}

type NewTour struct {
	Title        string       `json:"title"`
	Description  string       `json:"description"`
	Level        string       `json:"level"`
	MeetingPoint MeetingPoint `json:"meeting_point"`
	Aim          int          `json:"aim"`
	InOrder      *bool        `json:"in_order"` // nil = true (treasure hunt)
	FinalTask    *FinalTaskIn `json:"final_task"`
	Stops        []StopIn     `json:"stops"`
	ClassID      *string      `json:"class_id"`
}

// TourChange: only the parts to change. `stops`, if given, replaces the whole list.
type TourChange struct {
	Title        *string        `json:"title"`
	Description  *string        `json:"description"`
	Level        *string        `json:"level"`
	MeetingPoint *MeetingPoint  `json:"meeting_point"`
	Aim          *int           `json:"aim"`
	InOrder      *bool          `json:"in_order"`
	FinalTask    MaybeFinalTask `json:"final_task"` // null = no final task
	Stops        *[]StopIn      `json:"stops"`
	ClassID      MaybeNull      `json:"class_id"` // null = no class
}

const TOUR_COLUMNS = "id,title,description,level,meeting_point,aim,in_order,final_task,stops,class_id,created_at,updated_at"

// stopsForApp: stops as sent → the saved TourStop shape. A stop (or task) with an id keeps it, and
// it must be one the tour already has (current); without one it gets a new short id from its name.
// otherIDs are ids of stops kept elsewhere in the tour, so a new id never clashes with them
// (students' saved work is filed under these ids).
func stopsForApp(stops []StopIn, current []any, otherIDs []string) ([]Row, error) {
	known := map[string]map[string]any{}
	for _, s := range current {
		if m, ok := s.(map[string]any); ok {
			known[str(m["id"])] = m
		}
	}
	used := map[string]bool{}
	for _, id := range otherIDs {
		used[id] = true
	}
	for _, stop := range stops {
		if stop.ID == nil {
			continue
		}
		if _, ok := known[*stop.ID]; !ok {
			names := stopIDs(current)
			list := strings.Join(names, ", ")
			if list == "" {
				list = "(none)"
			}
			return nil, notFound(fmt.Sprintf(`This tour has no stop with the id "%s". Its stops are: %s.`, *stop.ID, list))
		}
		if used[*stop.ID] {
			return nil, badInput("Two stops have the same id: send each stop once.")
		}
		used[*stop.ID] = true
	}
	out := []Row{}
	for _, stop := range stops {
		var stopID string
		if stop.ID != nil {
			stopID = *stop.ID
		} else {
			stopID = uniqueID(slug(stop.Name), used)
			used[stopID] = true
		}
		knownTasks := map[string]bool{}
		if k, ok := known[stopID]; ok {
			tasks, _ := k["tasks"].([]any)
			for _, t := range tasks {
				if m, ok := t.(map[string]any); ok {
					knownTasks[str(m["id"])] = true
				}
			}
		}
		taskIDs := map[string]bool{}
		for _, task := range stop.Tasks {
			if task.ID != nil {
				if !knownTasks[*task.ID] {
					return nil, notFound(fmt.Sprintf(`The stop "%s" has no task with the id "%s".`, stop.Name, *task.ID))
				}
				taskIDs[*task.ID] = true
			}
		}
		tasks := []Row{}
		for _, task := range stop.Tasks {
			var taskID string
			if task.ID != nil {
				taskID = *task.ID
			} else {
				taskID = uniqueID(task.Kind, taskIDs)
				taskIDs[taskID] = true
			}
			appTask := Row{"id": taskID, "kind": task.Kind, "prompt": task.Prompt}
			if task.WordTarget != nil && *task.WordTarget != 0 && task.Kind == "write" {
				appTask["wordTarget"] = *task.WordTarget
			}
			if task.Sentences != nil && *task.Sentences != 0 && task.Kind != "photo" && task.Kind != "talk" {
				appTask["sentences"] = *task.Sentences
			}
			tasks = append(tasks, appTask)
		}
		radius := DEFAULT_RADIUS_M
		if stop.RadiusM != nil {
			radius = *stop.RadiusM
		}
		appStop := Row{
			"id": stopID, "name": stop.Name, "area": stop.Area,
			"at":      Row{"lat": stop.At.Lat, "lng": stop.At.Lng},
			"radiusM": radius, "clue": stop.Clue, "tasks": tasks,
		}
		if stop.BackupCode != nil && *stop.BackupCode != "" {
			appStop["backupCode"] = strings.ToLower(strings.TrimSpace(*stop.BackupCode))
		}
		out = append(out, appStop)
	}
	return out, nil
}

// stopsForAPI: saved (app-shaped) stops → the same snake_case shape the tools take.
func stopsForAPI(stops []any) []Row {
	out := []Row{}
	for _, s := range stops {
		m, ok := s.(map[string]any)
		if !ok {
			continue
		}
		tasks := []Row{}
		list, _ := m["tasks"].([]any)
		for _, t := range list {
			tm, _ := t.(map[string]any)
			tasks = append(tasks, Row{"id": tm["id"], "kind": tm["kind"], "prompt": tm["prompt"], "word_target": tm["wordTarget"], "sentences": tm["sentences"]})
		}
		radius := m["radiusM"]
		if radius == nil {
			radius = DEFAULT_RADIUS_M
		}
		area := m["area"]
		if area == nil {
			area = ""
		}
		clue := m["clue"]
		if clue == nil {
			clue = ""
		}
		out = append(out, Row{
			"id": m["id"], "name": m["name"], "area": area, "at": m["at"], "radius_m": radius,
			"clue": clue, "backup_code": m["backupCode"], "tasks": tasks,
		})
	}
	return out
}

// distanceKm: kilometres between two places (the haversine formula).
func distanceKm(aLat, aLng, bLat, bLng float64) float64 {
	rad := func(d float64) float64 { return d * math.Pi / 180 }
	h := math.Pow(math.Sin(rad(bLat-aLat)/2), 2) + math.Cos(rad(aLat))*math.Cos(rad(bLat))*math.Pow(math.Sin(rad(bLng-aLng)/2), 2)
	return 6371 * 2 * math.Asin(math.Min(1, math.Sqrt(h)))
}

// checkDistances: every stop must be within MAX_STOP_DISTANCE_KM of the meeting point.
func checkDistances(meeting any, stops []any) error {
	mp := toJSONValue(meeting).(map[string]any)
	for _, s := range stops {
		m := toJSONValue(s).(map[string]any)
		at, _ := m["at"].(map[string]any)
		km := distanceKm(num(mp["lat"]), num(mp["lng"]), num(at["lat"]), num(at["lng"]))
		if km > MAX_STOP_DISTANCE_KM {
			return badInput(`"%s" is %.1f km from the meeting point; stops must be within %d km. Check its latitude and longitude (are they swapped?).`,
				str(m["name"]), km, MAX_STOP_DISTANCE_KM)
		}
	}
	return nil
}

func rowsAsAny(rows []Row) []any {
	out := make([]any, len(rows))
	for i, r := range rows {
		out[i] = r
	}
	return out
}

func tourLink(appURL, tourID string) string { return appURL + "/tour?tour=" + tourID }

// linked: a saved tour row as the tools answer: stops in snake_case, plus its link.
func linked(appURL string, row Row) Row {
	if stops, ok := row["stops"].([]any); ok {
		row["stops"] = stopsForAPI(stops)
	}
	if final, ok := row["final_task"].(map[string]any); ok {
		row["final_task"] = Row{"prompt": final["prompt"], "word_target": final["wordTarget"]}
	}
	row["link"] = tourLink(appURL, str(row["id"]))
	return row
}

func listTours(db *UserDb, appURL, classID string) ([]Row, error) {
	var filters Filters
	if classID != "" {
		filters = Filters{"class_id": "eq." + classID}
	}
	rows, err := db.Select("tours", TOUR_COLUMNS, filters, "created_at.desc")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		stops, _ := row["stops"].([]any)
		delete(row, "stops")
		row["stop_count"] = len(stops)
		linked(appURL, row)
	}
	return rows, nil
}

// loadTour: the saved row, stops in the saved shape (for changing it).
func loadTour(db *UserDb, tourID string) (Row, []any, error) {
	row, err := db.SelectOne("tours", TOUR_COLUMNS, Filters{"id": "eq." + tourID}, "tour")
	if err != nil {
		return nil, nil, err
	}
	stops, _ := row["stops"].([]any)
	return row, stops, nil
}

// TOUR_CHANGE_TRIES: how often a change is tried when another change to the same tour was saved
// between reading and saving it (assistants call tools in parallel). Between tries it waits a
// random moment up to TOUR_CHANGE_WAIT × the try's number, so the calls stop colliding.
const (
	TOUR_CHANGE_TRIES = 10
	TOUR_CHANGE_WAIT  = 20 * time.Millisecond
)

// errTourChanged: the tour was changed by someone else after we read it.
var errTourChanged = errors.New("the tour changed while saving")

// saveTour saves a change to a tour read as `read`, only if nobody saved another change since
// (its updated_at is still the same): optimistic locking, like JPA's @Version. Otherwise
// errTourChanged, and tourChange reads it again and redoes the change.
func saveTour(db *UserDb, appURL, tourID string, values Row, read Row) (Row, error) {
	filters := Filters{"id": "eq." + tourID}
	if version := str(read["updated_at"]); version != "" {
		filters["updated_at"] = "eq." + version
	}
	rows, err := db.rows("PATCH", "tours", filters, values, "return=representation")
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		if _, ok := filters["updated_at"]; ok {
			return nil, errTourChanged
		}
		return nil, notFound("I couldn't find that tour in your account.")
	}
	return linked(appURL, rows[0]), nil
}

// tourChange runs one read-change-save of a tour, again from the start when another change got
// there first. Every change to a saved tour goes through here.
func tourChange(change func() (Row, error)) (Row, error) {
	for try := range TOUR_CHANGE_TRIES {
		row, err := change()
		if !errors.Is(err, errTourChanged) {
			return row, err
		}
		time.Sleep(time.Duration(rand.Int64N(int64(TOUR_CHANGE_WAIT) * int64(try+1))))
	}
	return nil, tooManyRequestsCode("rate_limited", "This tour is being changed by several calls at once. Please try again in a moment.", 1)
}

func getTour(db *UserDb, appURL, tourID string) (Row, error) {
	row, _, err := loadTour(db, tourID)
	if err != nil {
		return nil, err
	}
	return linked(appURL, row), nil
}

func createTour(db *UserDb, appURL string, input NewTour) (Row, error) {
	if err := checkAim(input.Aim, len(input.Stops)); err != nil {
		return nil, err
	}
	for _, s := range input.Stops {
		withID := s.ID != nil
		for _, t := range s.Tasks {
			withID = withID || t.ID != nil
		}
		if withID {
			return nil, badInput("A new tour's stops and tasks get their ids when it is saved: leave out `id`.")
		}
	}
	stops, err := stopsForApp(input.Stops, nil, nil)
	if err != nil {
		return nil, err
	}
	if err := checkDistances(input.MeetingPoint, rowsAsAny(stops)); err != nil {
		return nil, err
	}
	saved, err := db.Insert("tours", Row{
		"title":         strings.TrimSpace(input.Title),
		"description":   strings.TrimSpace(input.Description),
		"level":         input.Level,
		"meeting_point": input.MeetingPoint,
		"aim":           input.Aim,
		"in_order":      input.InOrder == nil || *input.InOrder,
		"final_task":    input.FinalTask.forApp(),
		"stops":         stops,
		"class_id":      input.ClassID,
	})
	if err != nil {
		return nil, err
	}
	return linked(appURL, saved[0]), nil
}

func changeTour(db *UserDb, appURL, tourID string, change TourChange) (Row, error) {
	return tourChange(func() (Row, error) {
		values := Row{}
		if change.Title != nil {
			values["title"] = *change.Title
		}
		if change.Description != nil {
			values["description"] = *change.Description
		}
		if change.Level != nil {
			values["level"] = *change.Level
		}
		if change.MeetingPoint != nil {
			values["meeting_point"] = *change.MeetingPoint
		}
		if change.Aim != nil {
			values["aim"] = *change.Aim
		}
		if change.InOrder != nil {
			values["in_order"] = *change.InOrder
		}
		if change.FinalTask.Sent {
			values["final_task"] = change.FinalTask.Value.forApp()
		}
		if change.ClassID.Sent {
			values["class_id"] = change.ClassID.Value
		}
		current, stops, err := loadTour(db, tourID)
		if err != nil {
			return nil, err
		}
		if change.Stops != nil {
			// Stops sent with their ids keep them; new ones get new ids.
			appStops, err := stopsForApp(*change.Stops, stops, nil)
			if err != nil {
				return nil, err
			}
			stops = rowsAsAny(appStops)
			values["stops"] = appStops
		}
		aim := toInt(current["aim"])
		if change.Aim != nil {
			aim = *change.Aim
		}
		if err := checkAim(aim, len(stops)); err != nil {
			return nil, err
		}
		if change.Stops != nil || change.MeetingPoint != nil {
			meeting := current["meeting_point"]
			if change.MeetingPoint != nil {
				meeting = *change.MeetingPoint
			}
			if err := checkDistances(meeting, stops); err != nil {
				return nil, err
			}
		}
		if len(values) == 0 {
			return linked(appURL, current), nil
		}
		return saveTour(db, appURL, tourID, values, current)
	})
}

func addStop(db *UserDb, appURL, tourID string, stop StopIn) (Row, error) {
	return tourChange(func() (Row, error) {
		current, stops, err := loadTour(db, tourID)
		if err != nil {
			return nil, err
		}
		if len(stops) >= MAX_STOPS {
			return nil, badInputCode("too_many_items", "A tour can have at most %d stops.", MAX_STOPS)
		}
		if stop.ID != nil {
			return nil, badInput("A new stop gets its id when it is saved: leave out `id`.")
		}
		made, err := stopsForApp([]StopIn{stop}, nil, stopIDs(stops))
		if err != nil {
			return nil, err
		}
		if err := checkDistances(current["meeting_point"], rowsAsAny(made)); err != nil {
			return nil, err
		}
		return saveTour(db, appURL, tourID, Row{"stops": append(stops, made[0])}, current)
	})
}

// changeStop changes one stop, found by its id; it keeps its id and place in the list.
func changeStop(db *UserDb, appURL, tourID, stopID string, change map[string]any) (Row, error) {
	return tourChange(func() (Row, error) {
		current, stops, err := loadTour(db, tourID)
		if err != nil {
			return nil, err
		}
		index := slices.Index(stopIDs(stops), stopID)
		if index < 0 {
			return nil, notFound(fmt.Sprintf(`This tour has no stop with the id "%s". Its stops are: %s.`, stopID, strings.Join(stopIDs(stops), ", ")))
		}
		merged := toJSONValue(stopsForAPI(stops[index : index+1])[0]).(map[string]any)
		for k, v := range change {
			merged[k] = v
		}
		// The whole stop must still be valid (the same rules as add_tour_stop).
		if problems := checkSchema("StopIn", stopSchema(), merged); len(problems) > 0 {
			return nil, badInput("That change would break the stop: %s", strings.Join(problems, "; "))
		}
		var stop StopIn
		if err := decode(merged, &stop); err != nil {
			return nil, badInput("That change would break the stop: %s", err.Error())
		}
		made, err := stopsForApp([]StopIn{stop}, stops, nil)
		if err != nil {
			return nil, err
		}
		if err := checkDistances(current["meeting_point"], rowsAsAny(made)); err != nil {
			return nil, err
		}
		changed := slices.Clone(stops)
		changed[index] = made[0]
		return saveTour(db, appURL, tourID, Row{"stops": changed}, current)
	})
}

// stopSchema: one stop's rules, from add_tour_stop's input in tools.json.
func stopSchema() any {
	return toolInputSchema("add_tour_stop")["properties"].(map[string]any)["stop"]
}

// reorderStops puts the stops in a new order: every stop id once.
func reorderStops(db *UserDb, appURL, tourID string, order []string) (Row, error) {
	return tourChange(func() (Row, error) {
		current, stops, err := loadTour(db, tourID)
		if err != nil {
			return nil, err
		}
		ids := stopIDs(stops)
		seen := map[string]bool{}
		same := len(order) == len(ids)
		for _, id := range order {
			same = same && slices.Contains(ids, id) && !seen[id]
			seen[id] = true
		}
		if !same {
			return nil, badInput("Send every stop id once, in the new order. This tour's stops are: %s.", strings.Join(ids, ", "))
		}
		reordered := []any{}
		for _, id := range order {
			reordered = append(reordered, stops[slices.Index(ids, id)])
		}
		return saveTour(db, appURL, tourID, Row{"stops": reordered}, current)
	})
}

func removeStop(db *UserDb, appURL, tourID, stopID string) (Row, error) {
	return tourChange(func() (Row, error) {
		current, all, err := loadTour(db, tourID)
		if err != nil {
			return nil, err
		}
		kept := []any{}
		for _, s := range all {
			if str(s.(map[string]any)["id"]) != stopID {
				kept = append(kept, s)
			}
		}
		if len(kept) == len(all) {
			return nil, notFound(fmt.Sprintf(`This tour has no stop with the id "%s". Its stops are: %s.`, stopID, strings.Join(stopIDs(all), ", ")))
		}
		if len(kept) == 0 {
			return nil, badInput("A tour needs at least one stop. Delete the whole tour instead.")
		}
		return saveTour(db, appURL, tourID, Row{"stops": kept, "aim": min(toInt(current["aim"]), len(kept))}, current)
	})
}

func deleteTour(db *UserDb, tourID string) error {
	return db.Delete("tours", Filters{"id": "eq." + tourID}, "tour")
}

func checkAim(aim, stopCount int) error {
	if aim > stopCount {
		return badInput("The aim (%d stops) is more than the tour has (%d).", aim, stopCount)
	}
	return nil
}

func stopIDs(stops []any) []string {
	ids := []string{}
	for _, s := range stops {
		if m, ok := s.(map[string]any); ok {
			ids = append(ids, str(m["id"]))
		}
	}
	return ids
}

var notSlugChars = regexp.MustCompile(`[^a-z0-9]+`)

func slug(text string) string {
	s := strings.Trim(notSlugChars.ReplaceAllString(strings.ToLower(text), "-"), "-")
	if len(s) > 40 {
		s = s[:40]
	}
	if s == "" {
		return "stop"
	}
	return s
}

func uniqueID(base string, used map[string]bool) string {
	candidate := base
	for n := 2; used[candidate]; n++ {
		candidate = fmt.Sprintf("%s-%d", base, n)
	}
	return candidate
}
