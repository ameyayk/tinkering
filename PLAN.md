# Todo service: implementation plan

The source of truth for the specs is `iteration1.md`. The files that implement them:

| Artifact | Path |
|---|---|
| API contract | `API-Specs/api.json` |
| Relational model (MariaDB) | `DB-Specs/model.sql` |
| NoSQL model and token blacklist (Aerospike) | `DB-Specs/aerospike-model.md` |
| Go backend | `code/backend/` |

---

## 1. Design decisions

### 1.1 Authorization (security concerns 1 and 2)

Access is checked in three layers, so no single forgotten check exposes data.

1. **Router.** Every admin-only route is registered on a separate `ServeMux` mounted at `/api/v1/admin/`. That mux sits behind a single `authenticate(strict) → requireRole(ADMIN)` chain, so an admin route cannot be added without the check.
2. **Service.** Every service method takes a `user.Actor` and checks its role again. Examples: `Reassign`, `AgingReport`, `List` with someone else's `assigneeId`, and every revocation method.
3. **Store (IDOR).** Every todo read and write takes a `todo.Scope` (`AllTodos()` or `AssignedTo(id)`). The **zero `Scope` matches nothing**, so a forgotten scope returns nothing instead of everything.

Further rules:
- A todo outside the caller's scope returns **404, not 403**, so the API does not reveal that it exists. Ids are random UUIDv4.
- A `USER` who sends another user's `assigneeId` gets **403**. The service never quietly widens or narrows a user's scope.
- `api.json` gives every operation an `x-required-role` field. A test reads the spec and checks that a `USER` token gets 403 on every `ADMIN` route.

### 1.2 Authentication

- **Admin**: seeded with a fixed id and signs in with user name and password. The password hash is **PBKDF2-HMAC-SHA256, 600k iterations**, using `crypto/pbkdf2` from the standard library. The format is `pbkdf2-sha256$<iter>$<salt>$<key>`. Make a hash with `go run ./cmd/hashpw`. **There is no default password**: the server refuses to start without `ADMIN_PASSWORD_HASH`.
- A wrong user name still runs one PBKDF2 check against a dummy hash. Without that, the response time would reveal which user names exist.
- **Users**: OAuth 2.0 authorization code flow with **PKCE (S256)** for Google and GitHub. It is written with `net/http` directly, without `x/oauth2`. The `state`, the PKCE verifier and the provider are kept in an **AES-GCM-encrypted**, HttpOnly, SameSite=Lax cookie that lasts 10 minutes.
- **An account is linked by email only if the provider says the email is verified.** Otherwise someone could create a provider account with an unverified email and take over an existing account.
- **OAuth sign-in is never linked to an `ADMIN` account**: admins sign in only with their password.
- **Access tokens**: JWT signed with HS256 (`crypto/hmac`). The claims are `iss, sub, role, jti, iat, exp`. Verification accepts only `alg == HS256` (rejecting `none` and any other algorithm), compares the signature in constant time, and allows `CLOCK_SKEW` of clock drift. Tokens last 15 minutes and there are no refresh tokens in this iteration.

### 1.3 Token revocation (security concern 3)

- The blacklist lives in Aerospike namespace `auth`, **whichever store holds the todos**.
- Revoking one token creates `revoked_tokens/<jti>`.
- Revoking a whole user creates `revoked_users/<userId>` holding `revokedBefore`, in epoch seconds like the JWT `iat`. A token is rejected when `iat <= revokedBefore`.
- Each record expires after `ACCESS_TOKEN_TTL + CLOCK_SKEW`, so entries remove themselves once every token they block has expired.
- Only `/admin/revocations/*` writes to the blacklist. Every write also goes to a **permanent `admin_audit`** log, because blacklist entries expire.
- **Separate credentials** (defense in depth). The Go interfaces are split to match:
  - `revocation.Reader` is used by the request path and maps to the Aerospike user `svc_app`, which can only read namespace `auth`.
  - `revocation.Writer` is used only by the admin revocation service and maps to `svc_revoker`, which can write it.

### 1.4 Fail-open vs fail-closed: the nuance

| Aerospike is down | Normal requests | Revoked tokens |
|---|---|---|
| Strict fail-closed | **All rejected (503)**. The whole app is down | Rejected |
| Strict fail-open | Served | **Served again**. Revocation is silently bypassed |
| **Chosen: in-memory copy, then fail closed** | Served for the first 15 min of the outage | Rejected, except revocations from the ≤ 5 s before the outage |

The reasoning:
- **Fail-closed costs availability.** It makes Aerospike a dependency of every request, so the app can be no more available than Aerospike. An outage rarely happening keeps that cost acceptable, but does not remove it.
- **Fail-open's risk has a ceiling.** Tokens live at most 15 minutes, so the only exposure is tokens revoked up to 15 minutes before the outage.
- **During an outage no new revocations can be made**, because they are written to Aerospike. So a recent full copy of the blacklist holds almost everything there is to enforce.

How it works:
1. **Aerospike up:** read live on every request, with a 20 ms timeout. No caching, so a revocation applies to the very next request.
2. **Each instance** re-reads the whole blacklist every `BLACKLIST_SYNC_INTERVAL` (5 s). If a re-read fails, it keeps its last good copy.
3. **When the live read fails**, the request is checked against that copy.
4. **Fail closed (503)** in three cases:
   - (a) any `/admin/*` route, always;
   - (b) the instance has never synced, for example it started during the outage;
   - (c) the copy is older than `ACCESS_TOKEN_TTL`. By then every token issued before the outage has expired anyway.
5. **Monitoring:** `blacklist.syncAgeSeconds`, `blacklist.fallbacks` and `blacklist.unavailable` are published through `expvar` on a separate internal port. Alert when the sync age is over 30 s.

### 1.5 Data and concurrency

- **Optimistic locking:** each todo has a `version`, sent to clients as the `ETag` and checked against `If-Match`.
  - With `If-Match`, a stale version gets 412.
  - Without it, the service retries a version clash up to 3 times.
- **Status changes:** CREATED→{IN_PROGRESS, BLOCKED, DONE}, IN_PROGRESS→{BLOCKED, DONE}, BLOCKED→{IN_PROGRESS, DONE}, DONE→{IN_PROGRESS}. Nothing goes back to CREATED. Setting the status a todo already has succeeds without changing anything. Any other change returns 409.
- **`dueBy=<date>&tz=<zone>`** means `due_by < start of the next day in tz`. The server bundles the time zone database (`time/tzdata`) so it does not depend on the host's.
- **Aging buckets**: [0,1) [1,3) [3,7) [7,14) [14,30) [30,∞) days, computed when the report runs. Only todos not in `DONE` are counted.

### 1.6 Implementation notes (P2/P3)

- **Store contract tests.** `internal/store/storetest` is one suite that every implementation of `user.Store`, `todo.Store` and the blacklist must pass: memory, MariaDB and Aerospike. One function, `todo.Compare`, defines list order: the sort key, then id ascending, with todos lacking a due date last.
- **Timestamps** are in milliseconds everywhere. The services truncate to milliseconds, which is what `DATETIME(3)` stores, so a response and a later read agree.
- **MariaDB:**
  - `Open` forces `parseTime`, `loc=UTC`, session `time_zone='+00:00'` and `clientFoundRows`, whatever the DSN says.
  - Every query is parameterised. Any SQL built from fragments uses only constants.
  - A zero `Scope` returns before querying.
  - Lists use keyset pagination. The due-date sorts use `COALESCE(due_by, sentinel)` to put todos without a due date last, so the `(assignee_id, due_by)` index does not help those two sorts. That is fine at one user's scale.
  - The aging query turns the bucket bounds into `created_at` cut-offs, so it can use the `(assignee_id, status, created_at)` index.
- **Aerospike:**
  - **Users and roles (the `svc_app`/`svc_revoker` split) and strong consistency need Enterprise Edition.** Community Edition, used in `compose.yaml`, runs without credentials.
  - The client runs with `FailIfNotConnected=false`. If Aerospike is down at startup, the service still starts, `/readyz` reports 503, and requests fail closed until the first sync.
  - The blacklist ids and `expiresAt` are stored as bins as well, so scans do not depend on `SendKey`, and reads double-check expiry.
- **Readiness:** `/readyz` on the internal port checks MariaDB and that the blacklist has synced. `/healthz` is for liveness.

---

## 2. Standard library first

| Need | Choice |
|---|---|
| HTTP routing | `net/http.ServeMux` with method and wildcard patterns |
| JSON | `encoding/json` (with `DisallowUnknownFields` and a 1 MiB body limit) |
| JWT | `crypto/hmac` + `crypto/sha256` + `encoding/base64` |
| Password hashing | `crypto/pbkdf2` |
| OAuth 2.0 + PKCE | `net/http`, `net/url`, `crypto/sha256` |
| State cookie | `crypto/aes` + `crypto/cipher` (GCM) |
| UUIDs and random tokens | `crypto/rand` (`rand.Text`) |
| Logging | `log/slog` (JSON) |
| Metrics | `expvar` |
| Config | `os` environment variables, `time.ParseDuration` |
| Tests | `testing`, `net/http/httptest` |
| **Third-party, only where unavoidable** | MariaDB driver (`go-sql-driver/mysql`, used through `database/sql`) and the Aerospike Go client |

---

## 3. Code layout (`code/backend`)

```
cmd/server        main: config, store selection, probes, graceful shutdown
cmd/hashpw        prints a password hash for ADMIN_PASSWORD_HASH
internal/apperr   errors safe to show clients (kind → HTTP status)
internal/id       UUIDv4
internal/password PBKDF2 hashing
internal/auth     JWT signer, OAuth providers, PKCE, login-state cookie
internal/user     User, Role, Actor, Store, Service (admin login, OAuth sign-in)
internal/todo     Todo, Status, Scope, aging buckets, Store, Service (authz rules)
internal/audit    admin audit log interface
internal/revocation  Reader/Writer, admin Service, Checker (live read + fallback copy)
internal/store/mariadb    MariaDB stores (users, todos, audit); embedded schema.sql
internal/store/aerospike  Aerospike token blacklist
internal/store/memory     in-memory stores (dev and tests)
internal/store/storetest  contract tests every store must pass
internal/store/cursor     opaque pagination cursors
internal/httpapi  routes, middleware, handlers
```

---

## 4. Phases

- [x] **P0: specs.** API, SQL model, Aerospike model, security design
- [x] **P1: core service on in-memory stores.** Domain, authz, auth, revocation checker with fallback, HTTP API, tests
- [x] **P2: Aerospike blacklist adapter** (`internal/store/aerospike`, client `aerospike-client-go/v8`). `Lookup` is one batch get, `Snapshot` scans both sets, record TTLs, two clients with separate credentials
- [x] **P3: MariaDB as the main store** (decided). `internal/store/mariadb` through `database/sql`: embedded idempotent schema applied on startup, keyset pagination, the aging `GROUP BY`
  - The code is finished and unit-tested. **The contract tests against real MariaDB and Aerospike have not run yet.** No database was available while writing the code. Run them with `docker compose up` (see `code/backend/README.md`)
- [ ] **P4: hardening**
  - one transaction for a reassignment and its audit row (today: two writes, and an audit failure is reported as a 500)
  - rate limits on admin and OAuth login
  - JWT key rotation (`kid`)
  - `todo_events` audit for every change
  - integration tests against real databases (testcontainers or docker compose)
- [x] **P5: frontend** (`code/frontend`: React 19, React Router 7, Vite, TypeScript; see its README)
  - Types are generated from `api.json` (`npm run gen:api`), so the client cannot drift from the spec unnoticed.
  - OAuth: the API redirects to the allow-listed `redirect_uri` with the token in the URL fragment; the app reads it and removes it from the address bar and history at once.
  - Token in `sessionStorage` (per tab, gone when the tab closes). Any `401` on a signed-in call ends the session; `TOKEN_REVOKED` says an admin ended it. No refresh tokens, so the app signs out at expiry.
  - Admin screens are hidden from users, but that is only for convenience: the API's three authorization layers are what protect them.
  - Edits send `If-Match`; on `412` the app reloads the todo and says why the change was not applied.
  - Same origin in development through the Vite proxy, so the API needs no CORS.

## 5. Open questions

1. ~~MariaDB or Aerospike for the main data?~~ **MariaDB.** Aerospike is used only for the token blacklist.
2. Should users be able to log out, which would revoke their own token? The spec says only an admin can change the blacklist.
3. Do we need "disable account"? That would block sign-in completely, which is more than revoking tokens.
4. Should admins be able to list a user's active sessions? That would mean recording every issued token.
