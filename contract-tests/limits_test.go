package contract

// Per-minute limits. (Daily limits are in quizzes_test.go and writing_test.go.)

import (
	"fmt"
	"os"
	"sync"
	"testing"
	"time"
)

func TestTeacherMinuteLimit(t *testing.T) {
	fresh(t)
	// TEACHER_LIMITER: 60 calls a minute per teacher. Dan is used by no other test.
	last := 0
	for i := 0; i < 61; i++ {
		last = api(t, "GET", "/marking-guide", ana, nil).Status
	}
	is(t, "61st call", last, 429)
}

func TestAddressMinuteLimit(t *testing.T) {
	fresh(t)
	// ADDRESS_LIMITER: 120 requests a minute from one address, signed in or not.
	last := 0
	for i := 0; i < 121; i++ {
		last = send(t, "GET", "/api/v1/me", "", nil).Status
	}
	is(t, "121st request", last, 429)
}

// Behind a proxy (Cloud Run, Caddy) the caller's address is the LAST one in X-Forwarded-For;
// the earlier ones are whatever the caller wrote, so changing them must not dodge the limit.
func TestAddressIsTheLastForwardedOne(t *testing.T) {
	fresh(t)
	real := addressFor(t)
	defer delete(extraHeaders, t.Name())
	last := 0
	for i := 0; i < 121; i++ {
		extraHeaders[t.Name()] = map[string]string{"X-Forwarded-For": fmt.Sprintf("203.0.113.%d, %s", i%250+1, real)}
		last = send(t, "GET", "/api/v1/me", "", nil).Status
	}
	is(t, "121st request, whatever came first", last, 429)
}

// The AI spend cap in dollars, apart from the count of markings. A teacher may
// spend AI_SPEND_USD_PER_DAY["teacher"] = $1 a day (50 markings).
func TestAIDollarCap(t *testing.T) {
	fresh(t)
	world.SetAnthropicReply(feedback())
	spent := func(usd float64) {
		world.Insert("mcp_usage", Row{"user_id": anaID, "tool": "mark_essay", "model": "claude-haiku-5-5", "cost_usd": usd, "created_at": time.Now().UTC().Format(time.RFC3339)})
	}
	spent(0.99) // one costly call: far under the count, just under the dollars
	a := api(t, "POST", "/mark-essay", ana, Row{"text": essay, "level": "A2"})
	status(t, a, 200)
	is(t, "this call's cost is counted", len(world.Table("mcp_usage")), 2)

	spent(0.01) // now $1.00095 today
	a = api(t, "POST", "/mark-essay", ana, Row{"text": essay, "level": "B1"})
	contains(t, "dollars", problem(t, a, "ai_limit"), "budget")
	calls, _ := world.Counts()
	is(t, "AI calls", calls, 1)
	// Another teacher's spending doesn't count.
	status(t, api(t, "POST", "/mark-essay", bea, Row{"text": essay, "level": "B1"}), 200)
}

// Calls sent at the same moment can't all slip under the AI limit: a guest teacher may mark
// AI_MARKINGS_PER_DAY["guest_teacher"] = 5 essays a day, and sends 12 at once while the AI is slow.
func TestAICallsAtOnceKeepTheLimit(t *testing.T) {
	fresh(t)
	world.SetAnthropicReply(feedback())
	world.SetAnthropicDelay(300 * time.Millisecond)
	var wg sync.WaitGroup
	var mu sync.Mutex
	statuses := map[int]int{}
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// A different task each time, so no call can reuse a kept result.
			a := api(t, "POST", "/mark-essay", ali, Row{"text": essay, "level": "A2", "task": fmt.Sprintf("Task %d", i)})
			mu.Lock()
			statuses[a.Status]++
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	calls, _ := world.Counts()
	is(t, "markings that went through", statuses[200], 5)
	is(t, "refused with 429", statuses[429], 7)
	is(t, "AI calls made", calls, 5)
}

// The whole server stops at AI_SPEND_USD_PER_DAY_TOTAL ($10 by default), whichever teacher spent it.
func TestAIServerLimit(t *testing.T) {
	fresh(t)
	world.SetAnthropicReply(feedback())
	// Ten ordinary teachers have each spent their whole $1 today (each counts for at most their
	// own role's allowance, so it takes ten of them to reach $10).
	for i := 0; i < 10; i++ {
		name := fmt.Sprintf("spender%d-%d-%d", i, os.Getpid(), people)
		status(t, api(t, "GET", "/me", "tok-teacher-"+name, nil), 200)
		world.Insert("mcp_usage", Row{"user_id": userID(name), "tool": "mark_essay", "model": "claude-haiku-5-5", "cost_usd": 1.0, "created_at": time.Now().UTC().Format(time.RFC3339)})
	}
	a := api(t, "POST", "/mark-essay", ana, Row{"text": essay, "level": "A2"})
	contains(t, "server limit", problem(t, a, "ai_limit"), "this server's limit")
	calls, _ := world.Counts()
	is(t, "AI calls", calls, 0)
}
