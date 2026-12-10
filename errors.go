package main

// Plain-English errors. Each carries a stable Code (what kind of problem, for programs) and the
// plain-English message (for the teacher). The MCP tools pass the message to the assistant; the
// web API answers with RFC 9457 "Problem Details" (application/problem+json):
//
//	{"type": "urn:kiko:problem:not_found", "title": "Not found", "status": 404,
//	 "detail": "I couldn't find that quiz set in your account.", "code": "not_found"}
//
// The code decides the HTTP status (PROBLEMS below), one table for the web API
// and MCP.
//
// Java comparison: in Java you would write `class NotFound extends ServiceException`. Go has no
// inheritance, so there is ONE error type with a Code field, and small functions that make
// each kind (notFound(...) is like `new NotFound(...)`). Any Go type with an `Error() string`
// method counts as an error, the way any Java class implementing an interface counts as it.

import (
	"errors"
	"fmt"
)

// ===========================================================================
// Settings: every error code, its HTTP status and its short title. Never rename a code (programs
// rely on them); add new ones at the end, (clients rely on the old ones).
// ===========================================================================

type Problem struct {
	Status int
	Title  string
}

var PROBLEMS = map[string]Problem{
	"not_signed_in":      {401, "Not signed in"},
	"teachers_only":      {403, "Teachers only"},
	"not_allowed":        {403, "Not allowed"},
	"not_found":          {404, "Not found"},
	"no_such_route":      {404, "No such route"},
	"method_not_allowed": {405, "Method not allowed"},
	"invalid_body":       {422, "Invalid request"},
	"rule_broken":        {422, "Rule broken"},
	"too_many_items":     {422, "Too many items"},
	"unknown_reference":  {422, "Unknown reference"},
	"not_supported_yet":  {422, "Not supported yet"},
	"rate_limited":       {429, "Too many requests"},
	"daily_limit":        {429, "Daily limit reached"},
	"ai_limit":           {429, "AI allowance used up"},
	"upstream_down":      {503, "A service we use is unavailable"},
	"not_configured":     {503, "Not set up on this server"},
	"internal":           {500, "Something went wrong"},
}

// PROBLEM_TYPE_PREFIX: problem types are URNs (stable names, not web pages).
const PROBLEM_TYPE_PREFIX = "urn:kiko:problem:"

// SIGN_IN_RAN_OUT is the one wording for an expired or unknown sign-in token.
const SIGN_IN_RAN_OUT = "Your sign-in has run out. Please sign in again."
const SOMETHING_WENT_WRONG = "Something went wrong on our side. Please try again."

// ===========================================================================

// ServiceError is an expected problem with a message a teacher can read.
type ServiceError struct {
	Code        string // a key of PROBLEMS
	Status      int    // HTTP status, from PROBLEMS
	Message     string // shown to the teacher (or their assistant)
	RetryAfterS int    // 429 only: seconds until they may try again
	Problems    []string
}

func (e *ServiceError) Error() string { return e.Message }

// withCode makes a ServiceError of one kind (the status comes from PROBLEMS).
func withCode(code, message string) *ServiceError {
	p, ok := PROBLEMS[code]
	if !ok {
		code, p = "internal", PROBLEMS["internal"]
	}
	return &ServiceError{Code: code, Status: p.Status, Message: message}
}

func notSignedIn(message string) *ServiceError   { return withCode("not_signed_in", message) }
func notAllowed(message string) *ServiceError    { return withCode("not_allowed", message) }
func teachersOnly(message string) *ServiceError  { return withCode("teachers_only", message) }
func notFound(message string) *ServiceError      { return withCode("not_found", message) }
func supabaseDown(message string) *ServiceError  { return withCode("upstream_down", message) }
func unavailable(message string) *ServiceError   { return withCode("upstream_down", message) }
func notConfigured(message string) *ServiceError { return withCode("not_configured", message) }

// badInput: something sent breaks a rule (422 rule_broken).
func badInput(format string, args ...any) *ServiceError {
	return withCode("rule_broken", fmt.Sprintf(format, args...))
}

// badInputCode: like badInput, with another 422 code (too_many_items, unknown_reference, ...).
func badInputCode(code, format string, args ...any) *ServiceError {
	return withCode(code, fmt.Sprintf(format, args...))
}

func tooManyRequests(message string, retryAfterS int) *ServiceError {
	return tooManyRequestsCode("rate_limited", message, retryAfterS)
}

func tooManyRequestsCode(code, message string, retryAfterS int) *ServiceError {
	e := withCode(code, message)
	e.RetryAfterS = retryAfterS
	return e
}

// badRequestBody: what was sent doesn't fit the schema; Problems says where.
func badRequestBody(problems ...string) *ServiceError {
	e := withCode("invalid_body", "Some of what you sent isn't right.")
	e.Problems = problems
	return e
}

// asServiceError is Java's `if (e instanceof ServiceError se)`: it finds a ServiceError inside err.
func asServiceError(err error) (*ServiceError, bool) {
	var se *ServiceError
	ok := errors.As(err, &se)
	return se, ok
}

// problemBody is the RFC 9457 Problem Details body for a ServiceError.
func problemBody(se *ServiceError) Row {
	p := PROBLEMS[se.Code]
	body := Row{"type": PROBLEM_TYPE_PREFIX + se.Code, "title": p.Title, "status": p.Status, "detail": se.Message, "code": se.Code}
	if se.Problems != nil {
		body["problems"] = se.Problems
	}
	return body
}
