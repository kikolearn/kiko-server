package main

// Who is calling? Checking sign-in tokens and teacher roles.
//
//  1. The teacher signs in with Supabase (Supabase Auth). An AI assistant does this through
//     OAuth: it reads /.well-known/oauth-protected-resource/mcp, opens the "Allow access?"
//     page, the teacher taps Allow, and Supabase gives the assistant a token.
//  2. Every request carries that token: `Authorization: Bearer <token>`.
//  3. We ask Supabase "whose token is this?" (GET /auth/v1/user). Supabase checks the signature
//     and expiry, so this server never needs the project's JWT secret.
//  4. We read the teacher's own row (role) to refuse students early and to pick their limits.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Teacher is a signed-in teacher.
type Teacher struct {
	UserID         string
	Username       string
	DisplayName    string
	Role           string
	OrganizationID any    // a string, or nil (JSON null)
	ClientID       string // which OAuth client (AI assistant) the token was given to; "app" for a direct sign-in
	Token          string
}

// Caller is someone with a valid sign-in. Teacher is nil when they are signed in but not a
// teacher (a student, or a switched-off account): each tool explains.
type Caller struct {
	UserID   string
	ClientID string
	Teacher  *Teacher
}

// A small memory of recently checked tokens, shared by all requests on this server copy.
// Java comparison: a ConcurrentHashMap; here a plain map guarded by a mutex (a lock).
var tokenCache = struct {
	sync.Mutex
	entries map[string]cachedCaller
}{entries: map[string]cachedCaller{}}

type cachedCaller struct {
	until  time.Time
	caller *Caller
}

// fingerprint: a SHA-256 of the token, so the token itself is never kept as a key in memory.
func fingerprint(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// unverifiedClaims reads the token's extra fields (client_id) WITHOUT checking the signature:
// Supabase has already checked it in step 3.
func unverifiedClaims(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return map[string]any{}
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	claims := map[string]any{}
	if err == nil {
		_ = json.Unmarshal(raw, &claims)
	}
	if claims == nil { // the part was JSON null
		return map[string]any{}
	}
	return claims
}

// callerForToken says who this token belongs to, or returns a notSignedIn / supabaseDown error.
func callerForToken(ctx context.Context, cfg Config, token string) (*Caller, error) {
	if token == "" {
		return nil, notSignedIn("Please sign in first (no sign-in token was sent).")
	}
	key := fingerprint(token)
	tokenCache.Lock()
	hit, ok := tokenCache.entries[key]
	tokenCache.Unlock()
	if ok && time.Now().Before(hit.until) {
		return hit.caller, nil
	}

	// Step 3: ask Supabase whose token this is.
	reqCtx, cancel := context.WithTimeout(ctx, SUPABASE_TIMEOUT)
	defer cancel()
	req, _ := http.NewRequestWithContext(reqCtx, "GET", cfg.SupabaseURL+"/auth/v1/user", nil)
	setSupabaseHeaders(req, cfg, token)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, supabaseDown("Sign-in couldn't be checked. Please try again in a minute.")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		return nil, notSignedIn(SIGN_IN_RAN_OUT)
	}
	var user struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&user); err != nil {
		return nil, notSignedIn(SIGN_IN_RAN_OUT)
	}
	clientID := "app"
	if id, ok := unverifiedClaims(token)["client_id"]; ok && id != nil {
		clientID = fmt.Sprint(id)
	}

	// Step 4: the teacher's own row (RLS lets each teacher read only their own).
	rows, err := newUserDb(ctx, cfg, token).Select("teachers", "username,display_name,role,organization_id", Filters{"user_id": "eq." + user.ID}, "")
	if err != nil {
		return nil, err
	}
	caller := &Caller{UserID: user.ID, ClientID: clientID}
	if len(rows) > 0 {
		row := rows[0]
		role, _ := row["role"].(string)
		if slices.Contains(TEACHER_ROLES, role) {
			caller.Teacher = &Teacher{
				UserID:         user.ID,
				Username:       str(row["username"]),
				DisplayName:    str(row["display_name"]),
				Role:           role,
				OrganizationID: row["organization_id"],
				ClientID:       clientID,
				Token:          token,
			}
		}
	}

	tokenCache.Lock()
	if len(tokenCache.entries) > TOKEN_CACHE_MAX {
		tokenCache.entries = map[string]cachedCaller{}
	}
	tokenCache.entries[key] = cachedCaller{until: time.Now().Add(TOKEN_CACHE_TIME), caller: caller}
	tokenCache.Unlock()
	return caller, nil
}

// forgetToken drops a token from the memory (signing out), so it stops working at once here.
func forgetToken(token string) {
	tokenCache.Lock()
	delete(tokenCache.entries, fingerprint(token))
	tokenCache.Unlock()
}

// requireTeacher returns the caller as a teacher, or a clear "teachers only" error.
func requireTeacher(caller *Caller) (*Teacher, error) {
	if caller.Teacher == nil {
		return nil, teachersOnly("These tools are for teachers. Please sign in with a teacher account.")
	}
	return caller.Teacher, nil
}

// bearerToken reads `Authorization: Bearer <token>`; "" when there is none.
func bearerToken(r *http.Request) string {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
}

// str: a JSON value as a string ("" for null). Java: Objects.toString(x, "").
func str(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}
