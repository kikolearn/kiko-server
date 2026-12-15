package contract

// The pretend database's kiko_* functions (supabase/migrations/20261209230000_transactional_saves.sql):
// the assistant servers' multi-write saves and the daily changes count, each one transaction.
// The caller (fake_world.go) puts every table back when one answers with an error.

import (
	"fmt"
	"strings"
	"time"
)

func (w *FakeWorld) kiko(fn string, a Row, userID string) (int, any) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	refuse := func(sqlState string, status int, message, details string) (int, any) {
		return status, Row{"code": sqlState, "message": message, "details": details, "hint": nil}
	}
	// mark_essay's kept results (kiko_kept_marking / kiko_keep_marking in the starter schema): not a change.
	key := "mark_essay:" + userID + ":" + fmt.Sprint(a["p_hash"])
	switch fn {
	case "kiko_kept_marking":
		for _, row := range w.tables["response_cache"] {
			if row["key"] == key {
				return 200, row["response"]
			}
		}
		return 200, nil
	case "kiko_ai_spend_today_total": // every teacher's AI spend today, each capped at their role's allowance
		caps, _ := a["p_caps"].(map[string]any)
		spent := map[string]float64{}
		for _, u := range w.tables["mcp_usage"] {
			if m, ok := u["model"].(string); ok && m != "" && strings.HasPrefix(fmt.Sprint(u["created_at"]), now[:10]) {
				spent[fmt.Sprint(u["user_id"])] += num(u["cost_usd"])
			}
		}
		total := 0.0
		for user, usd := range spent {
			total += min(usd, num(caps[w.roles[user]]))
		}
		return 200, total
	case "kiko_keep_marking":
		w.tables["response_cache"] = append(w.tables["response_cache"], Row{"key": key, "kind": "mark_essay", "response": a["p_result"], "created_at": now})
		return 200, nil
	}

	limit := int(num(a["p_daily_limit"]))
	used := 0
	today := now[:10]
	for _, u := range w.tables["mcp_usage"] {
		if u["user_id"] == userID && u["is_change"] == true && strings.HasPrefix(fmt.Sprint(u["created_at"]), today) {
			used++
		}
	}
	if used >= limit {
		return refuse("PT429", 429, fmt.Sprintf("You've reached today's limit of %d changes. It resets at midnight (UTC).", limit), "daily_limit")
	}
	w.tables["mcp_usage"] = append(w.tables["mcp_usage"], Row{"id": w.newID(), "user_id": userID, "tool": a["p_tool"], "is_change": true, "created_at": now})

	list := func(v any) []Row {
		out := []Row{}
		items, _ := v.([]any)
		for _, item := range items {
			m, _ := item.(map[string]any)
			out = append(out, copyRow(m))
		}
		return out
	}
	addPages := func(setID any, first int, pages []Row) {
		for i, p := range pages {
			row := Row{"id": w.newID(), "created_by": userID, "photo_path": "", "status": "done", "reading_checked": true}
			for k, v := range p {
				row[k] = v
			}
			row["set_id"], row["page_number"] = setID, first+i
			w.tables["class_set_pages"] = append(w.tables["class_set_pages"], row)
		}
	}
	find := func(table, owner string, id any) Row {
		for _, row := range w.tables[table] {
			if row["id"] == id && row[owner] == userID {
				return row
			}
		}
		return nil
	}

	switch fn {
	case "kiko_count_change":
		return 200, nil
	case "kiko_create_quiz_set":
		id := w.newID()
		set := Row{"id": id, "host_id": userID, "created_at": now, "remakes": 0, "class_id": nil}
		for k, v := range a["p_set"].(map[string]any) {
			set[k] = v
		}
		w.tables["quiz_sets"] = append(w.tables["quiz_sets"], set)
		for _, q := range list(a["p_questions"]) {
			q["id"], q["set_id"] = w.newID(), id
			w.tables["quiz_questions"] = append(w.tables["quiz_questions"], q)
		}
		return 200, id
	case "kiko_add_quiz_questions":
		set := find("quiz_sets", "host_id", a["p_set_id"])
		if set == nil {
			return refuse("PT404", 404, "I couldn't find that quiz set in your account.", "not_found")
		}
		quiz := num(a["p_quiz"])
		existing, last := 0, 0.0
		for _, q := range w.tables["quiz_questions"] {
			if q["set_id"] == set["id"] && num(q["quiz"]) == quiz {
				existing++
				last = max(last, num(q["position"]))
			}
		}
		questions := list(a["p_questions"])
		if most := int(num(a["p_max_per_quiz"])); existing+len(questions) > most {
			return refuse("PT422", 422, fmt.Sprintf("A quiz can have at most %d questions.", most), "too_many_items")
		}
		for i, q := range questions {
			q["id"], q["set_id"], q["quiz"], q["position"] = w.newID(), set["id"], quiz, last+float64(i+1)
			w.tables["quiz_questions"] = append(w.tables["quiz_questions"], q)
		}
		set["quiz_count"] = max(num(set["quiz_count"]), quiz)
		return 200, nil
	case "kiko_save_marked_essays":
		id := w.newID()
		pages := list(a["p_pages"])
		set := Row{"id": id, "created_by": userID, "created_at": now}
		for k, v := range a["p_set"].(map[string]any) {
			set[k] = v
		}
		set["page_count"] = len(pages)
		w.tables["class_sets"] = append(w.tables["class_sets"], set)
		addPages(id, 1, pages)
		return 200, id
	case "kiko_add_marked_essays":
		set := find("class_sets", "created_by", a["p_set_id"])
		if set == nil {
			return refuse("PT404", 404, "I couldn't find that class set in your account.", "not_found")
		}
		last := 0
		for _, p := range w.tables["class_set_pages"] {
			if p["set_id"] == set["id"] {
				last = max(last, int(num(p["page_number"])))
			}
		}
		pages := list(a["p_pages"])
		addPages(set["id"], last+1, pages)
		set["page_count"] = last + len(pages)
		return 200, nil
	}
	return refuse("PGRST202", 404, "no function "+fn, "")
}
