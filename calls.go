package main

// The one door every call goes through, for the MCP tools (mcp.go) and the web API (api.go),
// so the rules are written once:
//
//	trace → teacher check → per-minute limit → daily limits → the work → usage row → logs

import (
	"context"
	"slices"
	"sync"
	"time"
)

// Kind: "read" = no limits beyond per minute; "change" = counts toward daily changes;
// "ai" = the spend cap.
type Kind string

const (
	READ   Kind = "read"
	CHANGE Kind = "change"
	AI     Kind = "ai"
)

// SAVES_COUNTED_IN_DATABASE: saves that write more than one thing. Their database function checks
// the daily limit, saves and writes the usage row in one transaction, so runCall
// doesn't count them itself.
var SAVES_COUNTED_IN_DATABASE = []string{"create_quiz_set", "add_quiz_questions", "save_marked_essays", "add_marked_essays",
	"create_question_set", "add_questions"}

// Call is what the work function gets (a request-scoped context object).
type Call struct {
	Ctx       context.Context
	Cfg       Config
	Teacher   *Teacher
	DB        *UserDb
	Telemetry *Telemetry
	SpanKey   string // the tool call's span, for Telemetry.Generation
	// For the saves in SAVES_COUNTED_IN_DATABASE: what to pass to their database function.
	Change ChangeCount
}

// Work is a function that does one job and returns its answer (a Row, a list, a string...).
// Java comparison: a functional interface, like Function<Call, Object> that may throw.
type Work func(call *Call) (any, error)

// runCall runs one call. A *ServiceError has a plain-English message and an HTTP status: MCP
// turns it into a tool error, the web API into a JSON error.
// `name` is what Langfuse, the logs and the usage table show, e.g. "create_quiz_set".
func runCall(ctx context.Context, cfg Config, caller *Caller, telemetry *Telemetry, name string, kind Kind, tags []string, work Work) (any, error) {
	started := time.Now()
	role := "not a teacher"
	if caller.Teacher != nil {
		role = caller.Teacher.Role
	}
	ctx, spanKey := telemetry.Trace(ctx, name, caller.UserID, Row{"role": role, "client": caller.ClientID, "kind": string(kind)}, append(tags, string(kind)))

	// finish writes the log line and closes the trace, whatever happened.
	finish := func(outcome string, fields Row) {
		ms := int(time.Since(started).Milliseconds())
		// One line per call, with fields Cloud Logging can filter on, e.g.
		//   jsonPayload.tool="create_quiz_set" AND jsonPayload.duration_ms>2000
		//   jsonPayload.user_id="..." AND jsonPayload.outcome!="ok"
		// trace_id (added to every line of the request) is the trace, to jump from a log line to it.
		// Personal data: only the account's id (no username or email), so the logs say who did
		// what without naming anyone; the id leads to the person only through the database.
		line := Row{
			"tool": name, "kind": string(kind), "outcome": outcome, "duration_ms": ms,
			"user_id": caller.UserID, "role": role, "client": caller.ClientID,
		}
		output := Row{"outcome": outcome, "ms": ms}
		for k, v := range fields {
			line[k] = v
		}
		if s, ok := fields["status"]; ok {
			output["status"] = s
		}
		level, lineLevel := "DEFAULT", "info"
		switch outcome {
		case "refused":
			level, lineLevel = "WARNING", "warn"
		case "failed":
			level, lineLevel = "ERROR", "error"
		}
		logEventCtx(ctx, lineLevel, "call", line)
		telemetry.FinishTrace(spanKey, output, level)
	}

	result, err := func() (any, error) {
		teacher, err := requireTeacher(caller)
		if err != nil {
			return nil, err
		}
		if err := checkTeacherMinute(teacher.UserID); err != nil {
			return nil, err
		}
		db := newUserDb(ctx, cfg, teacher.Token)
		if slices.Contains(tags, "mcp") {
			noteAssistantUsed(db, teacher.UserID)
		}
		change := changeCountFor(name, teacher.Role)
		// A change is counted (with the daily limit check) BEFORE it is saved, so a save never goes
		// uncounted; multi-write saves count inside their own transaction instead.
		if kind == CHANGE && !slices.Contains(SAVES_COUNTED_IN_DATABASE, name) {
			if err := countChange(db, change); err != nil {
				return nil, err
			}
		}
		// AI: the spend cap is checked in markEssayFor, after a kept result is looked for (a kept
		// result costs nothing, so it is given even when today's AI budget is spent).
		return work(&Call{Ctx: ctx, Cfg: cfg, Teacher: teacher, DB: db, Telemetry: telemetry, SpanKey: spanKey, Change: change})
	}()

	if err == nil {
		finish("ok", nil)
	} else if se, ok := asServiceError(err); ok {
		finish("refused", Row{"status": se.Status, "error": se.Message})
	} else {
		finish("failed", Row{"error": err.Error()})
	}
	return result, err
}

// assistantsSeen holds the teachers whose assistant has been noted since this server started, so
// the milestone (kiko_note_assistant_used, first time only) costs one database call per teacher.
var assistantsSeen sync.Map

// noteAssistantUsed records the "assistant used" milestone the first time a teacher's assistant
// calls a tool. A failure only means a missing count, so it never stops the call.
func noteAssistantUsed(db *UserDb, userID string) {
	if _, seen := assistantsSeen.LoadOrStore(userID, true); seen {
		return
	}
	var ignored any
	if err := db.RPC("kiko_note_assistant_used", nil, &ignored); err != nil {
		assistantsSeen.Delete(userID)
		logEvent("debug", "milestone_not_noted", Row{"user_id": userID})
	}
}
