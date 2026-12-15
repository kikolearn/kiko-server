package main

// Limits: how much one person (or one internet address) may do.
//
//   - Per internet address, per minute, and per teacher, per minute: counted in this server's
//     memory. Run one copy of the server (on Cloud Run: max instances 1), so one count is the
//     real count. With more copies each would count on its own (then use Redis or the database).
//   - Per teacher, per day: changes, AI markings and AI spend in US dollars, by role. These are
//     counted in the database table `mcp_usage` (one row per change or AI call, written AS the
//     teacher, so RLS lets them add rows but never change or delete them).
//   - The whole server, per day: AI spend in US dollars, all teachers together
//     (AI_SPEND_USD_PER_DAY_TOTAL in config.go), because the AI key is the server owner's.
//   - AI calls still running are counted too (reserveAICall), so calls sent at the same moment
//     can't all slip under a limit. Like the per-minute counts, this needs one server copy.
//
// What these limits do NOT cover: a teacher can call the database (PostgREST) directly with
// their own sign-in token, so the daily CHANGE limits only hold for calls through this server.
// That is fine: changes cost nothing, and row-level security still keeps every teacher to their
// own things. The AI limits do hold, because only this server has the AI key. Players' joins are
// limited in the database itself (play_join: GAME_JOINS_PER_MINUTE), because players reach it
// with the publishable key alone.

import (
	"fmt"
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// ===========================================================================
// Settings (the per-minute numbers are in config.go)
// ===========================================================================

// Changes (add / edit / remove) per teacher per day, by role.
var CHANGES_PER_DAY = map[string]int{"admin": 2000, "teacher": 500, "guest_teacher": 100}

// AI essay markings (mark_essay) per teacher per day, by role.
var AI_MARKINGS_PER_DAY = map[string]int{"admin": 200, "teacher": 50, "guest_teacher": 5}

// Most AI spend per teacher per day, in US dollars, by role: the "spend cap".
var AI_SPEND_USD_PER_DAY = map[string]float64{"admin": 5, "teacher": 1, "guest_teacher": 0.1}

// ===========================================================================

const MINUTE_S = 60

// LIMITER_FORGET_AFTER: a key not seen for this long is forgotten (its bucket is full again
// anyway), so the map of keys doesn't grow for ever.
const LIMITER_FORGET_AFTER = 5 * time.Minute

// MinuteLimiter allows `limit` uses a minute per key, as a token bucket (golang.org/x/time/rate):
// a key may use the whole minute's worth at once, then gets one more every 60/limit seconds.
// Unlike counting per calendar minute ("fixed window"), this never lets twice the limit through
// across the turn of a minute. Java comparison: Guava's RateLimiter, one per key.
type MinuteLimiter struct {
	limit    int
	mu       sync.Mutex
	keys     map[string]*keyBucket
	lastTidy time.Time
}

type keyBucket struct {
	bucket   *rate.Limiter
	lastSeen time.Time
}

func newMinuteLimiter(limit int) *MinuteLimiter {
	return &MinuteLimiter{limit: limit, keys: map[string]*keyBucket{}}
}

// Allow counts one use; false when the key has used up its minute.
func (l *MinuteLimiter) Allow(key string) bool { return l.allowAt(key, time.Now()) }

func (l *MinuteLimiter) allowAt(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.lastTidy) > LIMITER_FORGET_AFTER {
		for k, b := range l.keys {
			if now.Sub(b.lastSeen) > LIMITER_FORGET_AFTER {
				delete(l.keys, k)
			}
		}
		l.lastTidy = now
	}
	b, ok := l.keys[key]
	if !ok {
		b = &keyBucket{bucket: rate.NewLimiter(rate.Every(time.Minute/time.Duration(l.limit)), l.limit)}
		l.keys[key] = b
	}
	b.lastSeen = now
	return b.bucket.AllowN(now, 1)
}

var (
	addressLimiter = newMinuteLimiter(ADDRESS_PER_MINUTE)
	teacherLimiter = newMinuteLimiter(TEACHER_PER_MINUTE)
)

func checkAddress(address string) error {
	if !addressLimiter.Allow("address:" + address) {
		return tooManyRequests("Too many requests from your network. Please wait a minute.", MINUTE_S)
	}
	return nil
}

func checkTeacherMinute(userID string) error {
	if !teacherLimiter.Allow("teacher:" + userID) {
		return tooManyRequests("That's a lot of requests in one minute. Please wait a minute.", MINUTE_S)
	}
	return nil
}

// callerAddress: the caller's internet address, from the header the host sets.
// For X-Forwarded-For the LAST address is the one Google's front end saw (earlier ones are
// whatever the caller wrote, so they can't be trusted).
func callerAddress(cfg Config, r *http.Request) string {
	value := ""
	if cfg.AddressHeader != "" {
		value = r.Header.Get(cfg.AddressHeader)
	}
	if value == "" { // no proxy in front: the address that connected
		if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
			return host
		}
		return "unknown"
	}
	parts := strings.Split(value, ",")
	return strings.TrimSpace(parts[len(parts)-1])
}

// UsageToday is today's totals for the signed-in teacher (database function my_mcp_usage_today).
type UsageToday struct {
	Changes int     `json:"changes"`
	AICalls int     `json:"ai_calls"`
	CostUSD float64 `json:"cost_usd"`
}

func usageToday(db *UserDb) (UsageToday, error) {
	var rows []struct {
		Changes *float64 `json:"changes"`
		AICalls *float64 `json:"ai_calls"`
		CostUSD any      `json:"cost_usd"` // Postgres numeric can arrive as a number or a string
	}
	if err := db.RPC("my_mcp_usage_today", nil, &rows); err != nil {
		return UsageToday{}, err
	}
	var today UsageToday
	if len(rows) > 0 {
		if rows[0].Changes != nil {
			today.Changes = int(*rows[0].Changes)
		}
		if rows[0].AICalls != nil {
			today.AICalls = int(*rows[0].AICalls)
		}
		_, _ = fmt.Sscan(str(rows[0].CostUSD), &today.CostUSD) // blank or unreadable = 0
	}
	return today, nil
}

func untilMidnightUTC() int {
	now := time.Now().UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
	return max(1, int(math.Ceil(midnight.Sub(now).Seconds())))
}

// ChangeCount is what a save needs to count itself in the database (the tool's name and today's limit).
type ChangeCount struct {
	Tool       string
	DailyLimit int
}

func changeCountFor(tool, role string) ChangeCount {
	return ChangeCount{Tool: tool, DailyLimit: CHANGES_PER_DAY[role]}
}

// countChange checks today's changes and writes the usage row in ONE database transaction
// (kiko_count_change, with a per-teacher lock, so two calls at once can't both slip under the
// limit). Called BEFORE a single-write save; multi-write saves do the same in their own function.
func countChange(db *UserDb, change ChangeCount) error {
	var ignored any
	return db.RPC("kiko_count_change", Row{"p_tool": change.Tool, "p_daily_limit": change.DailyLimit}, &ignored)
}

// checkAIBudget is the spend cap: refuse an AI call when today's count or dollars are used up.
func checkAIBudget(role string, today UsageToday) error {
	markings := AI_MARKINGS_PER_DAY[role]
	if today.AICalls >= markings {
		return tooManyRequestsCode("ai_limit", fmt.Sprintf("You've marked %d essays with the AI today, today's limit. It resets at midnight (UTC).", markings), untilMidnightUTC())
	}
	if today.CostUSD >= AI_SPEND_USD_PER_DAY[role] {
		return tooManyRequestsCode("ai_limit", "Today's AI budget for your account is used up. It resets at midnight (UTC).", untilMidnightUTC())
	}
	return nil
}

// ---- AI calls still running ----------------------------------------------------------------

// aiRunning: AI calls that passed the limits but whose usage row isn't written yet, by teacher.
// Java comparison: a ConcurrentHashMap updated inside one synchronized block (aiGate).
type aiRunning struct {
	calls int
	usd   float64 // the most each running call could cost (aiCallEstimate)
}

var (
	aiGate      sync.Mutex // one check-and-reserve at a time, for the whole server
	aiRunningBy = map[string]*aiRunning{}
)

// reserveAICall checks the AI limits with today's usage AND the calls still running, and if there is
// room, counts this call as running until release is called (after its usage row is written).
func reserveAICall(db *UserDb, cfg Config, teacher *Teacher, estimateUSD float64) (release func(), err error) {
	aiGate.Lock()
	defer aiGate.Unlock()
	today, err := usageToday(db)
	if err != nil {
		return nil, err
	}
	var serverToday any
	// Each teacher counts for at most their role's own allowance, so made-up usage rows can't use up
	// the whole server's total (penetration test, 15 Dec 2026).
	caps := Row{}
	for role, usd := range AI_SPEND_USD_PER_DAY {
		caps[role] = usd
	}
	if err := db.RPC("kiko_ai_spend_today_total", Row{"p_caps": caps}, &serverToday); err != nil {
		return nil, err
	}
	var serverUSD float64
	_, _ = fmt.Sscan(str(serverToday), &serverUSD) // Postgres numeric: a number or a string
	mine := aiRunningBy[teacher.UserID]
	if mine == nil {
		mine = &aiRunning{}
	}
	allRunningUSD := 0.0
	for _, r := range aiRunningBy {
		allRunningUSD += r.usd
	}
	if err := checkAIBudget(teacher.Role, UsageToday{AICalls: today.AICalls + mine.calls, CostUSD: today.CostUSD + mine.usd}); err != nil {
		return nil, err
	}
	if serverUSD+allRunningUSD+estimateUSD > cfg.AISpendUSDPerDayTotal {
		logEventCtx(db.ctx, "warn", "ai_server_limit", Row{"spent_usd": serverUSD, "running_usd": allRunningUSD, "limit_usd": cfg.AISpendUSDPerDayTotal})
		return nil, tooManyRequestsCode("ai_limit", "The AI marker has reached this server's limit for today. It resets at midnight (UTC).", untilMidnightUTC())
	}
	mine.calls++
	mine.usd += estimateUSD
	aiRunningBy[teacher.UserID] = mine
	var once sync.Once
	return func() {
		once.Do(func() {
			aiGate.Lock()
			defer aiGate.Unlock()
			mine.calls--
			mine.usd -= estimateUSD
			if mine.calls <= 0 {
				delete(aiRunningBy, teacher.UserID)
			}
		})
	}, nil
}

// UsageRow is one row in mcp_usage.
type UsageRow struct {
	Tool         string  `json:"tool"`
	IsChange     bool    `json:"is_change"`
	Model        *string `json:"model,omitempty"`
	InputTokens  int     `json:"input_tokens,omitempty"`
	OutputTokens int     `json:"output_tokens,omitempty"`
	CostUSD      float64 `json:"cost_usd,omitempty"`
}

func recordUsage(db *UserDb, row UsageRow) error {
	_, err := db.Insert("mcp_usage", row)
	return err
}
