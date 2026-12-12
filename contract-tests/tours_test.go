package contract

// GPS tours.

import "testing"

func TestTourLifeCycle(t *testing.T) {
	fresh(t)
	made := api(t, "POST", "/tours", ana, tour())
	status(t, made, 201)
	id := at(made.Body, "id").(string)
	is(t, "link", at(made.Body, "link"), TEST_APP_URL+"/tour?tour="+id)
	s := at(made.Body, "stops", 0)
	is(t, "stop id from its name", at(s, "id"), "market-square")
	is(t, "default radius", at(s, "radius_m"), 40)
	is(t, "code word, lower case", at(s, "backup_code"), "market")
	is(t, "task word target in snake case", at(s, "tasks", 0, "word_target"), nil)

	list := api(t, "GET", "/tours", ana, nil)
	status(t, list, 200)
	is(t, "tours", length(list.Body), 1)
	is(t, "stop count", at(list.Body, 0, "stop_count"), 1)
	if at(list.Body, 0, "stops") != nil {
		t.Error("the list should not carry the stops")
	}

	added := api(t, "POST", "/tours/"+id+"/stops", ana, stop("Park Gardens"))
	status(t, added, 200)
	is(t, "stops", length(at(added.Body, "stops")), 2)
	is(t, "new stop id", at(added.Body, "stops", 1, "id"), "park-gardens")
	is(t, "word target", at(added.Body, "stops", 1, "tasks", 0, "word_target"), 30)

	changed := api(t, "PATCH", "/tours/"+id, ana, Row{"title": "Greenwich and the park", "aim": 2})
	status(t, changed, 200)
	is(t, "title", at(changed.Body, "title"), "Greenwich and the park")
	is(t, "aim", at(changed.Body, "aim"), 2)

	// Removing a stop lowers the aim when it would be more than the stops left.
	a := api(t, "DELETE", "/tours/"+id+"/stops/market-square", ana, nil)
	status(t, a, 200)
	is(t, "stops left", length(at(a.Body, "stops")), 1)
	is(t, "aim lowered", at(a.Body, "aim"), 1)
	// A stop id the tour doesn't have is "not found".
	contains(t, "no such stop", problem(t, api(t, "DELETE", "/tours/"+id+"/stops/no-such-stop", ana, nil), "not_found"), "no-such-stop")
	a = api(t, "DELETE", "/tours/"+id+"/stops/park-gardens", ana, nil)
	contains(t, "last stop", problem(t, a, "rule_broken"), "at least one stop")

	status(t, api(t, "GET", "/tours/"+id, bea, nil), 404)
	status(t, api(t, "DELETE", "/tours/"+id, ana, nil), 204)
	status(t, api(t, "GET", "/tours/"+id, ana, nil), 404)
}

func TestTourRules(t *testing.T) {
	fresh(t)
	bad := tour()
	bad["aim"] = 3
	a := api(t, "POST", "/tours", ana, bad)
	contains(t, "aim", problem(t, a, "rule_broken"), "The aim (3 stops)")

	bad = tour()
	bad["stops"] = []any{}
	status(t, api(t, "POST", "/tours", ana, bad), 422)
	is(t, "nothing saved", len(world.Table("tours")), 0)
}

// Changing one stop, reordering, and keeping stop ids (, G3-4).
func TestTourStopChanges(t *testing.T) {
	fresh(t)
	made := api(t, "POST", "/tours", ana, tour())
	id := at(made.Body, "id").(string)
	status(t, api(t, "POST", "/tours/"+id+"/stops", ana, stop("Park Gardens")), 200)

	a := api(t, "PATCH", "/tours/"+id+"/stops/market-square", ana, Row{"clue": "The big fountain.", "radius_m": 60})
	status(t, a, 200)
	is(t, "clue", at(a.Body, "stops", 0, "clue"), "The big fountain.")
	is(t, "radius", at(a.Body, "stops", 0, "radius_m"), 60)
	is(t, "id kept", at(a.Body, "stops", 0, "id"), "market-square")
	is(t, "place in the list kept", at(a.Body, "stops", 1, "id"), "park-gardens")
	is(t, "code kept", at(a.Body, "stops", 0, "backup_code"), "market")
	// A new name keeps the old id, so students' saved work still matches.
	a = api(t, "PATCH", "/tours/"+id+"/stops/market-square", ana, Row{"name": "The Square"})
	is(t, "renamed", at(a.Body, "stops", 0, "name"), "The Square")
	is(t, "id kept after rename", at(a.Body, "stops", 0, "id"), "market-square")
	problem(t, api(t, "PATCH", "/tours/"+id+"/stops/nowhere", ana, Row{"clue": "x"}), "not_found")
	status(t, api(t, "PATCH", "/tours/"+id+"/stops/market-square", ana, Row{"tasks": []any{}}), 422)

	a = api(t, "PUT", "/tours/"+id+"/stop-order", ana, Row{"stop_ids": []any{"park-gardens", "market-square"}})
	status(t, a, 200)
	is(t, "first now", at(a.Body, "stops", 0, "id"), "park-gardens")
	is(t, "second now", at(a.Body, "stops", 1, "id"), "market-square")
	status(t, api(t, "PUT", "/tours/"+id+"/stop-order", ana, Row{"stop_ids": []any{"market-square"}}), 422)
	status(t, api(t, "PUT", "/tours/"+id+"/stop-order", ana, Row{"stop_ids": []any{"market-square", "market-square"}}), 422)

	// Sending all the stops again with their ids keeps them; a stop without an id is new.
	stops := at(a.Body, "stops").([]any)
	again := []any{stops[1], stops[0], stop("Royal Observatory")}
	a = api(t, "PATCH", "/tours/"+id, ana, Row{"stops": again})
	status(t, a, 200)
	is(t, "kept id 1", at(a.Body, "stops", 0, "id"), "market-square")
	is(t, "kept id 2", at(a.Body, "stops", 1, "id"), "park-gardens")
	is(t, "new id", at(a.Body, "stops", 2, "id"), "royal-observatory")
	unknown := stop("Somewhere")
	unknown["id"] = "made-up"
	problem(t, api(t, "PATCH", "/tours/"+id, ana, Row{"stops": []any{unknown}}), "not_found")

	// The same through MCP.
	r := call(t, ana, "reorder_tour_stops", Row{"tour_id": id, "stop_ids": []any{"royal-observatory", "market-square", "park-gardens"}})
	is(t, "mcp reorder", at(r.Data, "stops", 0, "id"), "royal-observatory")
	r = call(t, ana, "change_tour_stop", Row{"tour_id": id, "stop_id": "royal-observatory", "change": Row{"clue": "The domes."}})
	is(t, "mcp change", at(r.Data, "stops", 0, "clue"), "The domes.")
}

// A stop far from the meeting point is refused; list_tours can show one class (G3-6).
func TestTourDistanceAndClass(t *testing.T) {
	fresh(t)
	far := tour()
	far["stops"] = []any{Row{
		"name": "London Eye", "at": Row{"lat": 51.5033, "lng": -0.1196}, "clue": "Big wheel.",
		"backup_code": "EYE", "tasks": []any{Row{"kind": "photo", "prompt": "Take a photo."}},
	}}
	contains(t, "too far", problem(t, api(t, "POST", "/tours", ana, far), "rule_broken"), "km")
	is(t, "nothing saved", len(world.Table("tours")), 0)

	inClass := tour()
	inClass["class_id"] = CLASS_2A
	status(t, api(t, "POST", "/tours", ana, inClass), 201)
	made := api(t, "POST", "/tours", ana, tour())
	id := at(made.Body, "id").(string)
	farStop := far["stops"].([]any)[0]
	contains(t, "too far added", problem(t, api(t, "POST", "/tours/"+id+"/stops", ana, farStop), "rule_broken"), "km")

	is(t, "all tours", length(api(t, "GET", "/tours", ana, nil).Body), 2)
	one := api(t, "GET", "/tours?class_id="+CLASS_2A, ana, nil)
	status(t, one, 200)
	is(t, "one class", length(one.Body), 1)
	r := call(t, ana, "list_tours", Row{"class_id": CLASS_2A})
	is(t, "mcp one class", length(at(r.Data, "tours")), 1)
}

// Treasure hunt (12 Dec 2026): one stop at a time by default, answers of N full sentences and an
// optional final piece of writing.
func TestTourTreasureHunt(t *testing.T) {
	fresh(t)
	input := tour()
	input["final_task"] = Row{"prompt": "Describe your day.", "word_target": 70}
	input["stops"] = []any{Row{
		"name": "Market Square", "at": Row{"lat": 51.4810, "lng": -0.0050}, "clue": "The fountain.",
		"tasks": []any{Row{"kind": "photo", "prompt": "Take a photo."}, Row{"kind": "write", "prompt": "What do people do here? Write 2 sentences.", "sentences": 2}},
	}}
	made := api(t, "POST", "/tours", ana, input)
	status(t, made, 201)
	id := at(made.Body, "id").(string)
	is(t, "in order unless the teacher says not", at(made.Body, "in_order"), true)
	is(t, "final task prompt", at(made.Body, "final_task", "prompt"), "Describe your day.")
	is(t, "final task words", at(made.Body, "final_task", "word_target"), 70)
	is(t, "sentences wanted", at(made.Body, "stops", 0, "tasks", 1, "sentences"), 2)
	is(t, "no sentences for a photo", at(made.Body, "stops", 0, "tasks", 0, "sentences"), nil)

	changed := api(t, "PATCH", "/tours/"+id, ana, Row{"in_order": false, "final_task": nil})
	status(t, changed, 200)
	is(t, "groups choose", at(changed.Body, "in_order"), false)
	is(t, "final task removed", at(changed.Body, "final_task"), nil)

	tooMany := tour()
	tooMany["stops"] = []any{Row{
		"name": "Market Square", "at": Row{"lat": 51.4810, "lng": -0.0050}, "clue": "The fountain.",
		"tasks": []any{Row{"kind": "write", "prompt": "Write.", "sentences": 9}},
	}}
	status(t, api(t, "POST", "/tours", ana, tooMany), 422)
}
