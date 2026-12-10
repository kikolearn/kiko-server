package contract

// The real database, for KIKO_DB=real: a real Postgres loaded with supabase/migrations (all their
// tables, functions and row-level security rules) and a real PostgREST in front of it, the same
// program Supabase runs for /rest/v1. Both are started in Docker by testcontainers-go, so the
// tests prove that the servers' database calls work against the real schema and that the
// real RLS rules (not the pretend copy in fake_world.go) keep teachers apart.
//
// Only Supabase's database part is real. Sign-in (/auth/v1/user), Claude and Langfuse stay
// pretend: the pretend world still reads who a test token belongs to, then makes sure that
// person exists in auth.users and public.teachers, signs a JWT for them and passes the request
// on to PostgREST (like Supabase's own gateway does).
//
// To use a Postgres + PostgREST you already run (no Docker): set KIKO_PG_URL (a superuser
// connection string, schema already loaded with LoadSchema's steps), KIKO_POSTGREST_URL and
// KIKO_JWT_SECRET (PostgREST's PGRST_JWT_SECRET).

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

// Settings
const (
	POSTGRES_IMAGE  = "postgres:17-alpine"
	POSTGREST_IMAGE = "postgrest/postgrest:v12.2.12"
	// PostgREST checks JWTs with this (test-only, so it can be written here).
	REAL_DB_JWT_SECRET = "contract-tests-secret-at-least-32-characters-long"
	// The password of the "authenticator" role PostgREST logs in as (supabase-stubs.sql).
	AUTHENTICATOR_PASSWORD = "authenticator"
	REAL_DB_START_TIMEOUT  = 3 * time.Minute
)

// The tables the tests write to; emptied before every test.
var realDBTables = []string{
	"set_questions", "question_sets", "tour_answers", "tour_visits", "quiz_answers", "players", "games", "quiz_questions", "quiz_sets", "tours", "class_set_pages", "class_sets", "class_students", "classes", "mcp_usage",
}

// How Table sorts a table's rows (oldest first); created_at unless named here.
var tableOrder = map[string]string{"class_set_pages": "t.set_id, t.page_number"}

// Which columns hold a user id (they reference auth.users, so the user must exist first).
var userColumns = []string{"created_by", "host_id", "user_id", "owner_id"}

// RealDB is a running Postgres + PostgREST.
type RealDB struct {
	pool    *pgxpool.Pool
	restURL string
	secret  []byte
	ready   map[string]bool // people already set up, by user id
	stop    func()
}

// StartRealDB starts Postgres, loads the schema, then starts PostgREST.
func StartRealDB() (*RealDB, error) {
	ctx, cancel := context.WithTimeout(context.Background(), REAL_DB_START_TIMEOUT)
	defer cancel()
	if url := os.Getenv("KIKO_PG_URL"); url != "" {
		pool, err := pgxpool.New(ctx, url)
		if err != nil {
			return nil, err
		}
		secret := os.Getenv("KIKO_JWT_SECRET")
		if secret == "" {
			secret = REAL_DB_JWT_SECRET
		}
		return &RealDB{pool: pool, restURL: strings.TrimSuffix(os.Getenv("KIKO_POSTGREST_URL"), "/"),
			secret: []byte(secret), ready: map[string]bool{}, stop: pool.Close}, nil
	}

	net, err := network.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("docker network: %w", err)
	}
	pg, err := postgres.Run(ctx, POSTGRES_IMAGE,
		postgres.WithDatabase("postgres"), postgres.WithUsername("postgres"), postgres.WithPassword("postgres"),
		network.WithNetwork([]string{"db"}, net),
		postgres.BasicWaitStrategies())
	if err != nil {
		_ = net.Remove(context.Background())
		return nil, fmt.Errorf("postgres: %w", err)
	}
	stopAll := func() {
		_ = pg.Terminate(context.Background())
		_ = net.Remove(context.Background())
	}
	url, err := pg.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		stopAll()
		return nil, err
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		stopAll()
		return nil, err
	}
	if err := LoadSchema(ctx, pool); err != nil {
		pool.Close()
		stopAll()
		return nil, err
	}
	rest, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        POSTGREST_IMAGE,
			ExposedPorts: []string{"3000/tcp"},
			Networks:     []string{net.Name},
			Env: map[string]string{
				"PGRST_DB_URI":       "postgres://authenticator:" + AUTHENTICATOR_PASSWORD + "@db:5432/postgres",
				"PGRST_DB_SCHEMAS":   "public",
				"PGRST_DB_ANON_ROLE": "anon",
				"PGRST_JWT_SECRET":   REAL_DB_JWT_SECRET,
			},
			WaitingFor: wait.ForHTTP("/").WithPort("3000/tcp").WithStartupTimeout(time.Minute),
		},
		Started: true,
	})
	if err != nil {
		pool.Close()
		stopAll()
		return nil, fmt.Errorf("postgrest: %w", err)
	}
	endpoint, err := rest.PortEndpoint(ctx, "3000/tcp", "http")
	if err != nil {
		_ = rest.Terminate(context.Background())
		pool.Close()
		stopAll()
		return nil, err
	}
	return &RealDB{pool: pool, restURL: endpoint, secret: []byte(REAL_DB_JWT_SECRET), ready: map[string]bool{},
		stop: func() {
			_ = rest.Terminate(context.Background())
			pool.Close()
			stopAll()
		}}, nil
}

// Close stops everything StartRealDB started.
func (d *RealDB) Close() { d.stop() }

// LoadSchema loads the Supabase stand-ins, then every migration in ../supabase/migrations, in
// name order (the same files `supabase db push` and the docker-compose stack apply).
func LoadSchema(ctx context.Context, pool *pgxpool.Pool) error {
	files := []string{"realdb/supabase-stubs.sql"}
	migrations, err := filepath.Glob(filepath.Join("..", "supabase", "migrations", "*.sql"))
	if err != nil {
		return err
	}
	sort.Strings(migrations)
	files = append(files, migrations...)
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	for _, name := range files {
		sql, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if _, err := conn.Conn().PgConn().Exec(ctx, string(sql)).ReadAll(); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(name), err)
		}
	}
	return nil
}

// Reset empties the tables the tests use.
func (d *RealDB) Reset() {
	list := make([]string, len(realDBTables))
	for i, t := range realDBTables {
		list[i] = "public." + t
	}
	d.must("truncate "+strings.Join(list, ", ")+" restart identity cascade", nil)
}

// Insert adds rows straight into a table (as the database owner, so RLS doesn't apply).
func (d *RealDB) Insert(table string, rows ...Row) {
	for _, row := range rows {
		for _, col := range userColumns {
			if id, ok := row[col].(string); ok {
				d.ensureAuthUser(id)
			}
		}
		cols := make([]string, 0, len(row))
		for k := range row {
			cols = append(cols, pgx.Identifier{k}.Sanitize())
		}
		sort.Strings(cols)
		list := strings.Join(cols, ", ")
		raw, _ := json.Marshal(row)
		d.must(fmt.Sprintf("insert into public.%s (%s) select %s from jsonb_populate_record(null::public.%s, $1::jsonb)",
			pgx.Identifier{table}.Sanitize(), list, list, pgx.Identifier{table}.Sanitize()), []any{string(raw)})
	}
}

// Table returns a table's rows (oldest first), as JSON objects.
func (d *RealDB) Table(name string) []Row {
	order := tableOrder[name]
	if order == "" {
		order = "t.created_at"
	}
	var raw []byte
	err := d.pool.QueryRow(context.Background(), fmt.Sprintf(
		"select coalesce(jsonb_agg(to_jsonb(t) order by %s), '[]') from public.%s t",
		order, pgx.Identifier{name}.Sanitize())).Scan(&raw)
	if err != nil {
		panic(fmt.Sprintf("reading %s: %v", name, err))
	}
	var rows []Row
	_ = json.Unmarshal(raw, &rows)
	return rows
}

// SetUp makes sure a test person exists: an auth.users row and, unless they have none, their
// teacher row (the newest test person with a username takes it over).
func (d *RealDB) SetUp(u fakeUser) {
	if d.ready[u.ID] {
		return
	}
	d.ensureAuthUser(u.ID)
	if u.Teacher != nil {
		d.must("delete from public.teachers where username = $1 and user_id <> $2", []any{u.Teacher["username"], u.ID})
		d.must(`insert into public.teachers (user_id, username, display_name, role, organization_id)
			values ($1, $2, $3, $4, null)
			on conflict (user_id) do update set username = excluded.username, display_name = excluded.display_name,
				role = excluded.role, organization_id = null`,
			[]any{u.ID, u.Teacher["username"], u.Teacher["display_name"], u.Teacher["role"]})
	}
	d.ready[u.ID] = true
}

func (d *RealDB) ensureAuthUser(id string) {
	d.must("insert into auth.users (id) values ($1) on conflict do nothing", []any{id})
}

// AddAuthUser: an account made by signing up (with its email, which kiko_become_teacher reads).
func (d *RealDB) AddAuthUser(id, email string) {
	d.must("insert into auth.users (id, email) values ($1, $2) on conflict (id) do update set email = excluded.email", []any{id, email})
	d.ready[id] = true
}

func (d *RealDB) must(sql string, args []any) {
	if _, err := d.pool.Exec(context.Background(), sql, args...); err != nil {
		panic(fmt.Sprintf("real database: %v\n%s", err, sql))
	}
}

// Forward passes a /rest/v1 request on to PostgREST as this person (or as nobody: userID ""),
// and copies the answer back.
func (d *RealDB) Forward(rw http.ResponseWriter, r *http.Request, raw []byte, userID string) {
	address := d.restURL + "/" + strings.TrimPrefix(r.URL.Path, "/rest/v1/")
	if r.URL.RawQuery != "" {
		address += "?" + r.URL.RawQuery
	}
	req, _ := http.NewRequestWithContext(r.Context(), r.Method, address, strings.NewReader(string(raw)))
	for _, h := range []string{"Content-Type", "Prefer", "Accept", "Range", "Accept-Profile", "Content-Profile"} {
		if v := r.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	if userID != "" { // "" = no sign-in: PostgREST uses the anon role
		req.Header.Set("Authorization", "Bearer "+d.jwt(userID))
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		writeJSON(rw, 502, Row{"message": err.Error()})
		return
	}
	defer func() { _ = res.Body.Close() }()
	for _, h := range []string{"Content-Type", "Content-Range"} {
		if v := res.Header.Get(h); v != "" {
			rw.Header().Set(h, v)
		}
	}
	rw.WriteHeader(res.StatusCode)
	_, _ = io.Copy(rw, res.Body)
}

// jwt signs a token like Supabase Auth's for this user (HS256, role "authenticated").
func (d *RealDB) jwt(userID string) string {
	enc := base64.RawURLEncoding
	header, _ := json.Marshal(Row{"alg": "HS256", "typ": "JWT"})
	claims, _ := json.Marshal(Row{
		"sub": userID, "role": "authenticated", "aud": "authenticated", "is_anonymous": false,
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
	})
	body := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	mac := hmac.New(sha256.New, d.secret)
	mac.Write([]byte(body))
	return body + "." + enc.EncodeToString(mac.Sum(nil))
}
