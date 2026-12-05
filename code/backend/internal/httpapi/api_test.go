package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"todoapp/internal/auth"
	"todoapp/internal/httpapi"
	"todoapp/internal/id"
	"todoapp/internal/password"
	"todoapp/internal/revocation"
	"todoapp/internal/store/memory"
	"todoapp/internal/todo"
	"todoapp/internal/user"
)

// specPath is API-Specs/api.json, relative to this package.
const specPath = "../../../../API-Specs/api.json"

// flakyBlacklist wraps the in-memory blacklist so tests can simulate an
// Aerospike outage on the read path.
type flakyBlacklist struct {
	*memory.Revocations
	down atomic.Bool
}

func (f *flakyBlacklist) Lookup(ctx context.Context, tokenID, userID string) (revocation.Status, error) {
	if f.down.Load() {
		return revocation.Status{}, errors.New("aerospike: timeout")
	}
	return f.Revocations.Lookup(ctx, tokenID, userID)
}

func (f *flakyBlacklist) Snapshot(ctx context.Context) (revocation.Snapshot, error) {
	if f.down.Load() {
		return revocation.Snapshot{}, errors.New("aerospike: timeout")
	}
	return f.Revocations.Snapshot(ctx)
}

type env struct {
	t                  *testing.T
	srv                *httptest.Server
	signer             *auth.Signer
	todos              *memory.Todos
	audit              *memory.Audit
	blacklist          *flakyBlacklist
	checker            *revocation.Checker
	admin, alice, bob  user.User
	adminPW            string
	adminTok, aliceTok string
	bobTok             string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := t.Context()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	users := memory.NewUsers()
	userSvc := user.NewService(users)
	e := &env{t: t, todos: memory.NewTodos(), audit: &memory.Audit{}, adminPW: "admin-password-for-tests"}
	e.blacklist = &flakyBlacklist{Revocations: memory.NewRevocations()}

	hash, err := password.HashWithIterations(e.adminPW, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := userSvc.SeedAdmin(ctx, "admin@todo.local", "admin", hash); err != nil {
		t.Fatal(err)
	}
	e.admin, _ = users.Get(ctx, user.SeedAdminID)
	now := time.Now().UTC()
	e.alice = user.User{ID: id.New(), Email: "alice@example.com", UserName: "alice", Role: user.RoleUser, CreatedAt: now}
	e.bob = user.User{ID: id.New(), Email: "bob@example.com", UserName: "bob", Role: user.RoleUser, CreatedAt: now}
	for _, u := range []user.User{e.alice, e.bob} {
		if err := users.Create(ctx, u); err != nil {
			t.Fatal(err)
		}
	}

	key := []byte("test-signing-key-0123456789abcdef")
	if e.signer, err = auth.NewSigner(key, "test", 15*time.Minute, time.Minute); err != nil {
		t.Fatal(err)
	}
	states, err := auth.NewStateSealer(key)
	if err != nil {
		t.Fatal(err)
	}
	e.checker = revocation.NewChecker(e.blacklist, revocation.CheckerConfig{
		SyncInterval: time.Hour, MaxStaleness: 15 * time.Minute, LookupTimeout: time.Second,
	}, logger)
	e.checker.Sync(ctx)

	e.srv = httptest.NewServer(httpapi.NewHandler(httpapi.Config{
		Users:            userSvc,
		Todos:            todo.NewService(e.todos, userSvc, e.audit),
		Revocations:      revocation.NewService(e.blacklist, userSvc, e.audit, 16*time.Minute),
		Checker:          e.checker,
		Tokens:           e.signer,
		States:           states,
		Providers:        map[string]auth.Provider{"google": fakeProvider{}},
		AllowedRedirects: []string{appCallback},
		PublicBaseURL:    "http://api.test",
		Logger:           logger,
	}))
	t.Cleanup(e.srv.Close)

	e.adminTok = e.token(e.admin)
	e.aliceTok = e.token(e.alice)
	e.bobTok = e.token(e.bob)
	return e
}

func (e *env) token(u user.User) string {
	tok, _, err := e.signer.Issue(u.ID, string(u.Role))
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

type response struct {
	status int
	header http.Header
	body   []byte
}

func (r response) decode(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.body, v); err != nil {
		t.Fatalf("decode %s: %v", r.body, err)
	}
}

func (r response) code() string {
	var b struct{ Code string }
	_ = json.Unmarshal(r.body, &b)
	return b.Code
}

func (e *env) do(method, path, token string, body any, headers ...string) response {
	e.t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(e.t.Context(), method, e.srv.URL+httpapi.Prefix+path, rdr)
	if err != nil {
		e.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := e.srv.Client().Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return response{status: resp.StatusCode, header: resp.Header, body: b}
}

func (e *env) createTodo(token string, body map[string]any) map[string]any {
	e.t.Helper()
	r := e.do("POST", "/todos", token, body)
	if r.status != http.StatusCreated {
		e.t.Fatalf("create todo: %d %s", r.status, r.body)
	}
	var out map[string]any
	r.decode(e.t, &out)
	return out
}

func wantStatus(t *testing.T, r response, want int) {
	t.Helper()
	if r.status != want {
		t.Fatalf("status = %d, want %d; body %s", r.status, want, r.body)
	}
}

// TestSpecAdminRoutesRejectUsers reads API-Specs/api.json and checks every
// operation marked x-required-role: ADMIN, so the spec and the code cannot
// drift apart.
func TestSpecAdminRoutesRejectUsers(t *testing.T) {
	raw, err := os.ReadFile(specPath)
	if err != nil {
		t.Skipf("spec not found: %v", err)
	}
	var spec struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t)
	var checked int
	for path, ops := range spec.Paths {
		for method, rawOp := range ops {
			if method == "parameters" {
				continue
			}
			var op struct {
				Role string `json:"x-required-role"`
			}
			if err := json.Unmarshal(rawOp, &op); err != nil {
				t.Fatal(err)
			}
			if op.Role == "" {
				t.Errorf("%s %s: missing x-required-role", method, path)
				continue
			}
			if op.Role != "ADMIN" {
				continue
			}
			checked++
			concrete := path
			for _, p := range []string{"{todoId}", "{tokenId}", "{userId}"} {
				concrete = strings.ReplaceAll(concrete, p, id.New())
			}
			m := strings.ToUpper(method)
			t.Run(m+" "+path, func(t *testing.T) {
				if r := e.do(m, concrete, e.aliceTok, map[string]any{}); r.status != http.StatusForbidden {
					t.Errorf("USER token: status %d, want 403", r.status)
				}
				if r := e.do(m, concrete, "", nil); r.status != http.StatusUnauthorized {
					t.Errorf("no token: status %d, want 401", r.status)
				}
			})
		}
	}
	if checked == 0 {
		t.Fatal("no ADMIN operations found in the spec")
	}
}

func TestUsersCannotSeeEachOthersTodos(t *testing.T) {
	e := newEnv(t)
	bobs := e.createTodo(e.bobTok, map[string]any{"title": "bob's secret"})
	path := "/todos/" + bobs["id"].(string)

	// Every way of reaching Bob's todo gives Alice 404, as if it did not exist.
	wantStatus(t, e.do("GET", path, e.aliceTok, nil), http.StatusNotFound)
	wantStatus(t, e.do("PATCH", path, e.aliceTok, map[string]any{"title": "pwned"}), http.StatusNotFound)
	wantStatus(t, e.do("PUT", path+"/status", e.aliceTok, map[string]any{"status": "DONE"}), http.StatusNotFound)
	wantStatus(t, e.do("DELETE", path, e.aliceTok, nil), http.StatusNotFound)

	// Alice's list never includes it, and asking for Bob's list is refused.
	var page struct{ Items []map[string]any }
	r := e.do("GET", "/todos", e.aliceTok, nil)
	wantStatus(t, r, http.StatusOK)
	r.decode(t, &page)
	if len(page.Items) != 0 {
		t.Fatalf("alice sees %d todos, want 0", len(page.Items))
	}
	wantStatus(t, e.do("GET", "/todos?assigneeId="+e.bob.ID, e.aliceTok, nil), http.StatusForbidden)

	// Bob and the admin can see it, and it was not changed.
	wantStatus(t, e.do("GET", path, e.bobTok, nil), http.StatusOK)
	r = e.do("GET", path, e.adminTok, nil)
	wantStatus(t, r, http.StatusOK)
	var got map[string]any
	r.decode(t, &got)
	if got["title"] != "bob's secret" || got["status"] != "CREATED" {
		t.Fatalf("todo changed: %v", got)
	}
}

func TestUserCreatesOnlyForThemselves(t *testing.T) {
	e := newEnv(t)
	r := e.do("POST", "/todos", e.aliceTok, map[string]any{"title": "x", "assigneeId": e.bob.ID})
	wantStatus(t, r, http.StatusForbidden)

	got := e.createTodo(e.aliceTok, map[string]any{"title": "mine"})
	if got["assignee"].(map[string]any)["id"] != e.alice.ID {
		t.Fatalf("assignee = %v, want alice", got["assignee"])
	}
	// The admin can assign to anyone.
	got = e.createTodo(e.adminTok, map[string]any{"title": "for bob", "assigneeId": e.bob.ID})
	if got["assignee"].(map[string]any)["id"] != e.bob.ID {
		t.Fatalf("assignee = %v, want bob", got["assignee"])
	}
}

func TestStatusLifecycleAndETags(t *testing.T) {
	e := newEnv(t)
	created := e.createTodo(e.aliceTok, map[string]any{"title": "t"})
	path := "/todos/" + created["id"].(string)

	r := e.do("PUT", path+"/status", e.aliceTok, map[string]any{"status": "IN_PROGRESS"}, "If-Match", `"1"`)
	wantStatus(t, r, http.StatusOK)
	if r.header.Get("ETag") != `"2"` {
		t.Fatalf("ETag = %q, want \"2\"", r.header.Get("ETag"))
	}
	// A stale If-Match is refused.
	wantStatus(t, e.do("PUT", path+"/status", e.aliceTok, map[string]any{"status": "DONE"}, "If-Match", `"1"`),
		http.StatusPreconditionFailed)
	// No transition leads back to CREATED.
	r = e.do("PUT", path+"/status", e.aliceTok, map[string]any{"status": "CREATED"})
	wantStatus(t, r, http.StatusConflict)
	if r.code() != "INVALID_STATUS_TRANSITION" {
		t.Fatalf("code = %s", r.code())
	}
	// Setting the same status is a no-op that succeeds without a new version.
	r = e.do("PUT", path+"/status", e.aliceTok, map[string]any{"status": "IN_PROGRESS"})
	wantStatus(t, r, http.StatusOK)
	if r.header.Get("ETag") != `"2"` {
		t.Fatalf("no-op changed the version: ETag %q", r.header.Get("ETag"))
	}
}

func TestPatchClearsWithNull(t *testing.T) {
	e := newEnv(t)
	created := e.createTodo(e.aliceTok, map[string]any{"title": "t", "summary": "s", "dueBy": "2026-12-10T10:00:00Z"})
	r := e.do("PATCH", "/todos/"+created["id"].(string), e.aliceTok, map[string]any{"summary": nil, "dueBy": nil})
	wantStatus(t, r, http.StatusOK)
	var got map[string]any
	r.decode(t, &got)
	if got["summary"] != nil || got["dueBy"] != nil || got["title"] != "t" {
		t.Fatalf("got %v", got)
	}
	wantStatus(t, e.do("PATCH", "/todos/"+created["id"].(string), e.aliceTok, map[string]any{"status": "DONE"}),
		http.StatusBadRequest)
}

func TestListFilters(t *testing.T) {
	e := newEnv(t)
	e.createTodo(e.aliceTok, map[string]any{"title": "due 9th", "dueBy": "2026-12-09T23:00:00Z"})
	e.createTodo(e.aliceTok, map[string]any{"title": "due 10th late", "dueBy": "2026-12-10T23:59:00Z"})
	e.createTodo(e.aliceTok, map[string]any{"title": "due 11th", "dueBy": "2026-12-11T00:00:00Z"})
	e.createTodo(e.aliceTok, map[string]any{"title": "no due date"})
	blocked := e.createTodo(e.aliceTok, map[string]any{"title": "blocked one"})
	wantStatus(t, e.do("PUT", "/todos/"+blocked["id"].(string)+"/status", e.aliceTok, map[string]any{"status": "BLOCKED"}),
		http.StatusOK)

	titles := func(query string) []string {
		t.Helper()
		r := e.do("GET", "/todos"+query, e.aliceTok, nil)
		wantStatus(t, r, http.StatusOK)
		var page struct{ Items []struct{ Title string } }
		r.decode(t, &page)
		var out []string
		for _, it := range page.Items {
			out = append(out, it.Title)
		}
		return out
	}

	if got := titles("?dueBy=2026-12-10&sort=dueBy"); strings.Join(got, ",") != "due 9th,due 10th late" {
		t.Errorf("dueBy UTC = %v", got)
	}
	// In Kolkata (UTC+5:30) the 10th ends at 18:30Z, so "10th late" is due on the 11th there.
	if got := titles("?dueBy=2026-12-10&tz=Asia/Kolkata"); strings.Join(got, ",") != "due 9th" {
		t.Errorf("dueBy Kolkata = %v", got)
	}
	if got := titles("?status=BLOCKED"); strings.Join(got, ",") != "blocked one" {
		t.Errorf("status = %v", got)
	}
	if got := titles("?status=CREATED&status=BLOCKED"); len(got) != 5 {
		t.Errorf("two statuses = %v", got)
	}
	wantStatus(t, e.do("GET", "/todos?status=NOPE", e.aliceTok, nil), http.StatusBadRequest)
	wantStatus(t, e.do("GET", "/todos?dueBy=10-12-2026", e.aliceTok, nil), http.StatusBadRequest)

	// Pagination walks every item exactly once.
	seen := map[string]bool{}
	cursor := ""
	for {
		r := e.do("GET", "/todos?limit=2&cursor="+cursor, e.aliceTok, nil)
		wantStatus(t, r, http.StatusOK)
		var page struct {
			Items      []struct{ ID string }
			NextCursor *string
		}
		r.decode(t, &page)
		for _, it := range page.Items {
			if seen[it.ID] {
				t.Fatalf("item %s seen twice", it.ID)
			}
			seen[it.ID] = true
		}
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if len(seen) != 5 {
		t.Fatalf("paged through %d items, want 5", len(seen))
	}
}

func TestReassignAndAudit(t *testing.T) {
	e := newEnv(t)
	created := e.createTodo(e.aliceTok, map[string]any{"title": "hand over"})
	todoID := created["id"].(string)

	r := e.do("PUT", "/admin/todos/"+todoID+"/assignee", e.adminTok, map[string]any{"assigneeId": e.bob.ID})
	wantStatus(t, r, http.StatusOK)

	wantStatus(t, e.do("GET", "/todos/"+todoID, e.aliceTok, nil), http.StatusNotFound)
	wantStatus(t, e.do("GET", "/todos/"+todoID, e.bobTok, nil), http.StatusOK)

	entries := e.audit.Entries()
	if len(entries) != 1 || entries[0].Action != "TODO_REASSIGNED" || entries[0].ActorID != e.admin.ID {
		t.Fatalf("audit = %+v", entries)
	}
	wantStatus(t, e.do("PUT", "/admin/todos/"+todoID+"/assignee", e.adminTok, map[string]any{"assigneeId": id.New()}),
		http.StatusBadRequest)
}

func TestAgingReport(t *testing.T) {
	e := newEnv(t)
	now := time.Now().UTC()
	put := func(age time.Duration, st todo.Status, assignee string) {
		err := e.todos.Create(t.Context(), todo.Todo{
			ID: id.New(), Title: "t", Status: st, AssigneeID: assignee, CreatedBy: assignee,
			CreatedAt: now.Add(-age), UpdatedAt: now, Version: 1,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	day := 24 * time.Hour
	put(time.Hour, todo.StatusCreated, e.alice.ID)
	put(2*day, todo.StatusInProgress, e.alice.ID)
	put(2*day, todo.StatusBlocked, e.alice.ID)
	put(45*day, todo.StatusCreated, e.alice.ID)
	put(45*day, todo.StatusDone, e.alice.ID) // DONE is not counted
	put(2*day, todo.StatusCreated, e.bob.ID) // someone else's

	r := e.do("GET", "/admin/reports/todo-aging?userId="+e.alice.ID, e.adminTok, nil)
	wantStatus(t, r, http.StatusOK)
	var rep struct {
		TotalOpen int
		Buckets   []struct {
			Label   string
			Count   int
			MaxDays *int
		}
	}
	r.decode(t, &rep)
	got := map[string]int{}
	for _, b := range rep.Buckets {
		got[b.Label] = b.Count
	}
	want := map[string]int{"0-1d": 1, "1-3d": 2, "3-7d": 0, "7-14d": 0, "14-30d": 0, "30d+": 1}
	if rep.TotalOpen != 4 || len(rep.Buckets) != 6 {
		t.Fatalf("report = %+v", rep)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("bucket %s = %d, want %d", k, got[k], v)
		}
	}
	if rep.Buckets[5].MaxDays != nil {
		t.Error("last bucket must have maxDays null")
	}
	wantStatus(t, e.do("GET", "/admin/reports/todo-aging?userId="+id.New(), e.adminTok, nil), http.StatusNotFound)
	wantStatus(t, e.do("GET", "/admin/reports/todo-aging", e.adminTok, nil), http.StatusBadRequest)
}

func TestRevokeSingleToken(t *testing.T) {
	e := newEnv(t)
	claims, err := e.signer.Verify(e.bobTok)
	if err != nil {
		t.Fatal(err)
	}
	wantStatus(t, e.do("GET", "/users/me", e.bobTok, nil), http.StatusOK)

	r := e.do("POST", "/admin/revocations/tokens", e.adminTok, map[string]any{"tokenId": claims.ID, "reason": "laptop stolen"})
	wantStatus(t, r, http.StatusCreated)
	// Revoking again returns the existing entry.
	wantStatus(t, e.do("POST", "/admin/revocations/tokens", e.adminTok, map[string]any{"tokenId": claims.ID}), http.StatusOK)

	r = e.do("GET", "/users/me", e.bobTok, nil)
	wantStatus(t, r, http.StatusUnauthorized)
	if r.code() != "TOKEN_REVOKED" {
		t.Fatalf("code = %s, want TOKEN_REVOKED", r.code())
	}
	// Bob's other sessions are unaffected.
	wantStatus(t, e.do("GET", "/users/me", e.token(e.bob), nil), http.StatusOK)

	wantStatus(t, e.do("DELETE", "/admin/revocations/tokens/"+claims.ID, e.adminTok, nil), http.StatusNoContent)
	wantStatus(t, e.do("GET", "/users/me", e.bobTok, nil), http.StatusOK)

	actions := []string{}
	for _, en := range e.audit.Entries() {
		actions = append(actions, string(en.Action))
	}
	if strings.Join(actions, ",") != "TOKEN_REVOKED,TOKEN_RESTORED" {
		t.Fatalf("audit actions = %v", actions)
	}
}

func TestRevokeAllUserTokens(t *testing.T) {
	e := newEnv(t)
	r := e.do("PUT", "/admin/revocations/users/"+e.alice.ID, e.adminTok, nil)
	wantStatus(t, r, http.StatusOK)
	wantStatus(t, e.do("GET", "/todos", e.aliceTok, nil), http.StatusUnauthorized)
	wantStatus(t, e.do("GET", "/todos", e.bobTok, nil), http.StatusOK)

	var list struct {
		Items []struct{ User struct{ ID string } }
	}
	r = e.do("GET", "/admin/revocations/users", e.adminTok, nil)
	wantStatus(t, r, http.StatusOK)
	r.decode(t, &list)
	if len(list.Items) != 1 || list.Items[0].User.ID != e.alice.ID {
		t.Fatalf("list = %+v", list)
	}

	wantStatus(t, e.do("DELETE", "/admin/revocations/users/"+e.alice.ID, e.adminTok, nil), http.StatusNoContent)
	wantStatus(t, e.do("GET", "/todos", e.aliceTok, nil), http.StatusOK)
	wantStatus(t, e.do("PUT", "/admin/revocations/users/"+id.New(), e.adminTok, nil), http.StatusNotFound)
}

func TestBlacklistOutage(t *testing.T) {
	e := newEnv(t)
	claims, _ := e.signer.Verify(e.bobTok)
	wantStatus(t, e.do("POST", "/admin/revocations/tokens", e.adminTok, map[string]any{"tokenId": claims.ID}), http.StatusCreated)
	e.checker.Sync(t.Context()) // the copy now includes Bob's revocation

	e.blacklist.down.Store(true)

	// Normal users keep working from the in-memory copy...
	wantStatus(t, e.do("GET", "/todos", e.aliceTok, nil), http.StatusOK)
	// ...revoked tokens stay revoked...
	wantStatus(t, e.do("GET", "/todos", e.bobTok, nil), http.StatusUnauthorized)
	// ...and admin routes fail closed.
	r := e.do("GET", "/admin/users", e.adminTok, nil)
	wantStatus(t, r, http.StatusServiceUnavailable)
	if r.code() != "REVOCATION_UNAVAILABLE" {
		t.Fatalf("code = %s", r.code())
	}

	if st := e.checker.Stats(); st.Fallbacks != 2 || st.Unavailable != 1 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestAdminLogin(t *testing.T) {
	e := newEnv(t)
	r := e.do("POST", "/auth/admin/login", "", map[string]any{"userName": "admin", "password": e.adminPW})
	wantStatus(t, r, http.StatusOK)
	var tok struct {
		AccessToken, TokenID string
		User                 struct{ Role string }
	}
	r.decode(t, &tok)
	if tok.User.Role != "ADMIN" || tok.TokenID == "" {
		t.Fatalf("token = %+v", tok)
	}
	wantStatus(t, e.do("GET", "/admin/users", tok.AccessToken, nil), http.StatusOK)

	for _, body := range []map[string]any{
		{"userName": "admin", "password": "wrong"},
		{"userName": "alice", "password": e.adminPW}, // not an admin
	} {
		r := e.do("POST", "/auth/admin/login", "", body)
		wantStatus(t, r, http.StatusUnauthorized)
		if r.code() != "INVALID_CREDENTIALS" {
			t.Fatalf("code = %s", r.code())
		}
	}
	wantStatus(t, e.do("POST", "/auth/admin/login", "", map[string]any{"userName": "admin", "password": "x", "extra": 1}),
		http.StatusBadRequest)
}

func TestBadTokens(t *testing.T) {
	e := newEnv(t)
	for name, tok := range map[string]string{
		"garbage":       "not-a-jwt",
		"tampered role": strings.Replace(e.aliceTok, ".", ".x", 1),
	} {
		t.Run(name, func(t *testing.T) {
			r := e.do("GET", "/todos", tok, nil)
			wantStatus(t, r, http.StatusUnauthorized)
			if r.header.Get("WWW-Authenticate") == "" {
				t.Error("missing WWW-Authenticate header")
			}
		})
	}
}
