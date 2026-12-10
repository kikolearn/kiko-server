package main

// mark_essay: the AI marks one student's essay, with this server's marker.
//
// This is the only tool that calls an AI model itself (the others save what the teacher's own
// assistant wrote). Its settings are shared/marker.json and its rules
// shared/marker-instructions.md (or your own, MARKER_RULES_FILE); the feedback shape is the one
// save_marked_essays takes, so the result can go straight into it.
//
// It talks to Anthropic's Messages API with plain HTTP (no SDK), so you can see the request.
// The feedback shape goes in output_config.format: the model must answer with JSON that fits it.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

// MARKING_KEEP_VERSION: add 1 when the marker's prompt changes in a way that
// should not reuse earlier results. A kept result is found by markingHash.
const MARKING_KEEP_VERSION = 1

type MarkEssayArgs struct {
	Text         string `json:"text"`
	Level        string `json:"level"`
	Task         string `json:"task,omitempty"`
	FocusGrammar string `json:"focus_grammar,omitempty"`
	EveryMistake *bool  `json:"every_mistake,omitempty"` // nil = true (teacher marking)
}

func (a MarkEssayArgs) everyMistake() bool { return a.EveryMistake == nil || *a.EveryMistake }

type Cost struct {
	Input  float64 `json:"input"`
	Output float64 `json:"output"`
	Total  float64 `json:"total"`
}

func costOf(model string, inputTokens, outputTokens int) Cost {
	price := MARKER.PricePerMillionTokens[model] // missing model: zero prices
	in := float64(inputTokens) * price["input"] / 1_000_000
	out := float64(outputTokens) * price["output"] / 1_000_000
	return Cost{in, out, in + out}
}

// countWords: words are runs of letters/digits separated by spaces.
func countWords(text string) int { return len(strings.Fields(text)) }

// userMessage builds the message next to the essay, exactly as the examples in marker.json
// (a test compares it with the examples in marker.json).
func userMessage(a MarkEssayArgs) string {
	orNone := func(s, none string) string {
		if t := strings.TrimSpace(s); t != "" {
			return t
		}
		return none
	}
	lines := []string{
		fmt.Sprintf("Write every comment for this reader. %s If you estimate a lower level than %s, write for that lower level instead.", MARKER.ReaderLevel[a.Level], a.Level),
		"Student's course level: " + a.Level,
		"Writing task: " + orNone(a.Task, "(none given)"),
		"Focus grammar point this week: " + orNone(a.FocusGrammar, "(none)"),
		fmt.Sprint("Word count: ", countWords(a.Text)),
	}
	if a.everyMistake() {
		lines = append(lines, MARKER.EveryMistakeNote)
	}
	lines = append(lines, "", "<student_writing>", strings.TrimSpace(a.Text), "</student_writing>")
	return strings.Join(lines, "\n")
}

// checkEssayLength: too short or too long is refused before anything else.
func checkEssayLength(text string) (int, error) {
	words := countWords(text)
	if words < MARKER.MinWords {
		return words, badInput("The essay is too short to mark (%d words; at least %d).", words, MARKER.MinWords)
	}
	if words > MARKER.MaxWords {
		return words, badInput("The essay is too long to mark (%d words; at most %d).", words, MARKER.MaxWords)
	}
	return words, nil
}

// markingHash: the key a marking is kept under
// (SHA-256 of the same JSON list; a test checks one example never changes).
func markingHash(a MarkEssayArgs) string {
	var material bytes.Buffer
	enc := json.NewEncoder(&material)
	enc.SetEscapeHTML(false) // like JSON.stringify: "<", ">" and "&" as they are
	_ = enc.Encode([]any{MARKING_KEEP_VERSION, MARKER.Model, a.Text, a.Level, a.Task, a.FocusGrammar, a.everyMistake()})
	sum := sha256.Sum256(bytes.TrimRight(material.Bytes(), "\n"))
	return hex.EncodeToString(sum[:])
}

// AICallReport says what happened, for the logs, whether it worked or not.
type AICallReport struct {
	Model                     string
	InputTokens, OutputTokens int
	Cost                      Cost
	Start, End                time.Time
	Error                     string
}

// markEssay marks the essay. It always calls report exactly once when the AI was asked (also
// when that failed), so every AI call is logged; then returns the answer or a friendly error.
func markEssay(ctx context.Context, cfg Config, args MarkEssayArgs, report func(AICallReport) error) (Row, error) {
	if cfg.AnthropicAPIKey == "" {
		return nil, notConfigured("The AI marker isn't set up on this server yet (no ANTHROPIC_API_KEY).")
	}
	model := MARKER.Model
	// Without a price the spend cap can't count the call, so don't make it.
	if _, ok := MARKER.PricePerMillionTokens[model]; !ok {
		logEvent("error", "ai_price_missing", Row{"model": model, "fix": "add it to price_per_million_tokens in shared/marker.json"})
		return nil, notConfigured("The AI marker can't be used right now: its price isn't set on this server, so the spending limit can't work.")
	}
	words, err := checkEssayLength(args.Text)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	failed := func(message, why string) (Row, error) {
		if err := report(AICallReport{Model: model, Start: start, End: time.Now(), Error: why}); err != nil {
			return nil, err
		}
		if why == "refused" {
			return nil, badInput("%s", message)
		}
		return nil, unavailable(message)
	}

	answer, status, err := askClaude(ctx, cfg, args)
	if err != nil {
		if status == 429 || status == 529 {
			return failed("The AI marker is busy. Please try again in a minute.", err.Error())
		}
		return failed("The AI marker isn't available right now. Please try again later.", err.Error())
	}
	switch answer.StopReason {
	case "refusal":
		return failed("The AI marker declined to mark this text.", "refused")
	case "max_tokens":
		return failed("The AI marker couldn't finish this essay. Please try again, or mark it yourself.", "too_long")
	}
	var feedback any
	if err := json.Unmarshal([]byte(answer.text()), &feedback); err != nil {
		return failed("The AI marker couldn't finish this essay. Please try again, or mark it yourself.", "unreadable")
	}
	in, out := answer.Usage.InputTokens, answer.Usage.OutputTokens
	if err := report(AICallReport{Model: model, InputTokens: in, OutputTokens: out, Cost: costOf(model, in, out), Start: start, End: time.Now()}); err != nil {
		return nil, err
	}
	return Row{"feedback": feedback, "word_count": words, "model": model}, nil
}

// aiCallEstimate: the most one marking could cost, in US dollars: the whole prompt (about 3
// characters a token, on the safe side) plus every output token allowed. Used to reserve room
// under the spend caps while the call runs; the real cost is what gets recorded.
func aiCallEstimate(a MarkEssayArgs) float64 {
	maxTokens := MARKER.MaxTokens
	if a.everyMistake() {
		maxTokens = MARKER.MaxTokensEveryMistake
	}
	inputTokens := (len(MARKER_INSTRUCTIONS) + len(userMessage(a)) + len(FEEDBACK_SCHEMA)) / 3
	return costOf(MARKER.Model, inputTokens, maxTokens).Total
}

// claudeAnswer is the part of the Messages API answer we use.
type claudeAnswer struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StopReason string `json:"stop_reason"`
	Usage      struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

func (a claudeAnswer) text() string {
	for _, c := range a.Content {
		if c.Type == "text" {
			return c.Text
		}
	}
	return ""
}

// askClaude sends one request (tries again when the AI is busy). On failure it also returns
// the last HTTP status (0 when Anthropic couldn't be reached).
func askClaude(ctx context.Context, cfg Config, args MarkEssayArgs) (claudeAnswer, int, error) {
	maxTokens := MARKER.MaxTokens
	if args.everyMistake() {
		maxTokens = MARKER.MaxTokensEveryMistake
	}
	body, _ := json.Marshal(Row{
		"model":      MARKER.Model,
		"max_tokens": maxTokens,
		"system":     MARKER_INSTRUCTIONS,
		"messages":   []Row{{"role": "user", "content": userMessage(args)}},
		"output_config": Row{
			"effort": MARKER.Effort,
			"format": Row{"type": "json_schema", "schema": FEEDBACK_SCHEMA},
		},
	})
	ctx, cancel := context.WithTimeout(ctx, ANTHROPIC_TIMEOUT)
	defer cancel()
	var lastErr error
	status := 0
	for try := 0; try <= ANTHROPIC_RETRIES; try++ {
		if try > 0 {
			wait := time.NewTimer(time.Duration(math.Pow(2, float64(try-1))) * 500 * time.Millisecond) // 0.5 s, 1 s
			select {
			case <-wait.C:
			case <-ctx.Done(): // the teacher gave up, or the time ran out: don't try again
				wait.Stop()
				return claudeAnswer{}, status, ctx.Err()
			}
		}
		req, _ := http.NewRequestWithContext(ctx, "POST", cfg.AnthropicBaseURL+"/v1/messages", bytes.NewReader(body))
		req.Header.Set("x-api-key", cfg.AnthropicAPIKey)
		req.Header.Set("anthropic-version", "2023-06-01")
		req.Header.Set("content-type", "application/json")
		resp, err := httpClient.Do(req)
		if err != nil {
			lastErr, status = err, 0
			continue
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		status = resp.StatusCode
		if status == 200 {
			var answer claudeAnswer
			if err := json.Unmarshal(raw, &answer); err != nil {
				return answer, status, err
			}
			return answer, status, nil
		}
		lastErr = fmt.Errorf("anthropic %d: %s", status, string(raw[:min(len(raw), 250)]))
		if status != 429 && status < 500 { // a mistake in the request: trying again won't help
			break
		}
	}
	return claudeAnswer{}, status, lastErr
}

// markEssayFor is mark_essay for either door. The same essay with the same settings gives back
// the kept result (never paid for twice); otherwise the spend cap, the AI call, its
// Langfuse generation, log line and usage row, and the result is kept.
func markEssayFor(call *Call, args MarkEssayArgs) (any, error) {
	if _, err := checkEssayLength(args.Text); err != nil {
		return nil, err
	}
	hash := markingHash(args)
	var kept map[string]any
	if err := call.DB.RPC("kiko_kept_marking", Row{"p_hash": hash}, &kept); err != nil {
		return nil, err
	}
	if kept != nil {
		logEventCtx(call.Ctx, "info", "ai_call_reused", Row{"tool": "mark_essay", "user_id": call.Teacher.UserID, "model": kept["model"]})
		kept["reused"] = true
		return kept, nil
	}
	// The limits, counting calls still running; this call counts as running until its usage row
	// is written (inside paidMarking), so two calls at once can't both slip under a limit.
	release, err := reserveAICall(call.DB, call.Cfg, call.Teacher, aiCallEstimate(args))
	if err != nil {
		return nil, err
	}
	defer release()
	result, err := paidMarking(call, args)
	if err != nil {
		return nil, err
	}
	var ignored any
	if err := call.DB.RPC("kiko_keep_marking", Row{"p_hash": hash, "p_result": result}, &ignored); err != nil {
		// The teacher has their marking; only the next reuse is lost.
		logEventCtx(call.Ctx, "warn", "keep_marking_failed", Row{"user_id": call.Teacher.UserID, "error": err.Error()})
	}
	result["reused"] = false
	return result, nil
}

func paidMarking(call *Call, args MarkEssayArgs) (Row, error) {
	return markEssay(call.Ctx, call.Cfg, args, func(r AICallReport) error {
		level := "DEFAULT"
		if r.Error != "" {
			level = "ERROR"
		}
		// Langfuse: the AI call itself, with tokens and cost (no essay text).
		call.Telemetry.Generation(call.SpanKey, Generation{
			Name: "assess-writing", Model: r.Model, Start: r.Start, End: r.End,
			InputTokens: r.InputTokens, OutputTokens: r.OutputTokens, Cost: r.Cost, Level: level, StatusMessage: r.Error,
			Metadata: Row{"level": args.Level, "every_mistake": args.everyMistake(), "words": countWords(args.Text)},
		})
		logLevel := "info"
		if r.Error != "" {
			logLevel = "warn"
		}
		logEventCtx(call.Ctx, logLevel, "ai_call", Row{
			"tool": "mark_essay", "user_id": call.Teacher.UserID, "model": r.Model, "input_tokens": r.InputTokens,
			"output_tokens": r.OutputTokens, "cost_usd": r.Cost.Total, "ms": r.End.Sub(r.Start).Milliseconds(), "error": r.Error,
		})
		// The database: counts toward the spend cap (failed calls too, so retries can't run up a bill).
		model := r.Model
		return recordUsage(call.DB, UsageRow{
			Tool: "mark_essay", IsChange: false, Model: &model,
			InputTokens: r.InputTokens, OutputTokens: r.OutputTokens, CostUSD: math.Round(r.Cost.Total*1e6) / 1e6,
		})
	})
}
