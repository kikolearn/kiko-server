package main

// Checks on the ids in a web API address (/quiz-sets/{set_id}, ?class_id=...), done with
// go-playground/validator before anything reaches the database. The bodies and MCP tool
// inputs are checked against the JSON Schemas in shared/, which
// already say the same thing for every id ("pattern": a UUID), so the rules live in one place.
//
// Java comparison: validator is Go's Bean Validation (Hibernate Validator); "uuid" is like
// a @Pattern annotation, applied here to single values with Var instead of to a class.

import (
	"github.com/go-playground/validator/v10"
)

// ID_INPUTS: path and query values that must be database ids ({stop_id} is a word like
// "town-hall"). One list and one wording for every route and tool.
var ID_INPUTS = []string{"set_id", "question_id", "tour_id", "class_id"}

const ID_PROBLEM = "must be an id (a UUID)"

var validate = validator.New(validator.WithRequiredStructEnabled())

// idProblems lists "name: must be an id (a UUID)" for each id value that isn't one.
// values: the path's {names} plus the query string's first values.
func idProblems(values map[string]string) []string {
	var problems []string
	for _, name := range ID_INPUTS {
		value, ok := values[name]
		if !ok || value == "" {
			continue
		}
		// Upper-case A-F is fine too, as in Postgres (validator before
		// v10.30.6 refused it; FuzzIDs found that).
		if err := validate.Var(value, "uuid"); err != nil {
			problems = append(problems, name+": "+ID_PROBLEM)
		}
	}
	return problems
}

// isUUID: is this a database id? (For the web pages' own checks.)
func isUUID(value string) bool { return validate.Var(value, "uuid") == nil }
