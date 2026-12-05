# Todo backend

The Go implementation of `../../iteration1.md`. Design and phases are in `../../PLAN.md`; the API contract is `../../API-Specs/api.json`.

| Data | Store |
|---|---|
| Users, todos, admin audit log | **MariaDB** (`internal/store/mariadb`, through `database/sql`) |
| Token blacklist | **Aerospike** (`internal/store/aerospike`) |

The core uses the standard library. The only third-party modules are the MariaDB driver (`go-sql-driver/mysql`) and the Aerospike client (`aerospike-client-go/v8`).

## Run locally

Settings live in `.env`, which is gitignored. `.env.example` is the committed template and explains each value.

```sh
# 1. Create your settings file (once)
cp .env.example .env && chmod 600 .env
#    In .env, fill in:
#    - JWT_SECRET: openssl rand -base64 48
#    - ADMIN_PASSWORD_HASH: read -rs PW && printf '%s\n' "$PW" | go run ./cmd/hashpw && unset PW
#    - GITHUB_* / GOOGLE_*: your OAuth client ID and secret
#    Keep each value in single quotes: the hash contains '$'.

# 2. Start the server (loads .env; anything set on the command line wins)
./run.sh
STORE=mariadb MARIADB_DSN='root:test@tcp(127.0.0.1:3306)/todo' ./run.sh   # one-off override

# 3. Start the frontend: cd ../frontend && npm run dev, then open http://localhost:5173
```

`.env.example` uses in-memory stores, which need nothing installed but lose data on restart. To use the real stores, run `docker compose up -d --wait` and switch `STORE` and `BLACKLIST_STORE` in `.env` (tables are created on first start).

## Configuration

| Variable | Default | Notes |
|---|---|---|
| `JWT_SECRET` | none, **required** | At least 32 bytes |
| `ADMIN_PASSWORD_HASH` | none, **required** | From `cmd/hashpw`. There is no default password |
| `ADMIN_USER_NAME` / `ADMIN_EMAIL` | `admin` / `admin@todo.local` | The seeded admin |
| `STORE` | `mariadb` | `mariadb` or `memory` |
| `MARIADB_DSN` | none | Required for `STORE=mariadb`, e.g. `user:pass@tcp(host:3306)/todo`. Time zone and time parsing are forced to UTC whatever the DSN says |
| `DB_MIGRATE` | `true` | Create missing tables on startup |
| `BLACKLIST_STORE` | `aerospike` | `aerospike` or `memory` |
| `AEROSPIKE_HOSTS` | `127.0.0.1:3000` | `host:port,host:port` |
| `AEROSPIKE_NAMESPACE` | `auth` | |
| `AEROSPIKE_READER_USER` / `_PASSWORD` | empty | Read-only account (`svc_app`), used on every request. Enterprise Edition only |
| `AEROSPIKE_WRITER_USER` / `_PASSWORD` | empty | Read-write account (`svc_revoker`), used only by `/admin/revocations/*` |
| `ADDR` | `:8080` | API |
| `METRICS_ADDR` | `127.0.0.1:9090` | Internal: `/healthz`, `/readyz`, `/debug/vars` |
| `ACCESS_TOKEN_TTL` | `15m` | Also the longest a blacklist copy may be used during an outage |
| `CLOCK_SKEW` | `1m` | |
| `BLACKLIST_SYNC_INTERVAL` | `5s` | How often each instance refreshes its full blacklist copy |
| `BLACKLIST_LOOKUP_TIMEOUT` | `20ms` | The live blacklist read on each request |
| `PUBLIC_BASE_URL` | `http://localhost:8080` | Used to build the OAuth callback URLs |
| `ALLOWED_REDIRECTS` | none | Comma-separated, exact-match frontend URLs. After an OAuth sign-in the API redirects there with the token in the URL fragment. With the React dev server: `http://localhost:5173/auth/callback`, and `PUBLIC_BASE_URL=http://localhost:5173` so the provider calls back through the same origin |
| `GOOGLE_CLIENT_ID` / `_SECRET`, `GITHUB_CLIENT_ID` / `_SECRET` | none | Turn on OAuth providers |

**Readiness:** `/readyz` returns 503 until MariaDB answers and the blacklist has synced at least once. The server starts even if Aerospike is down, and fails closed until it comes back.

## Test

```sh
go test -race ./...                       # unit tests; tests that need a database skip

docker compose up -d --wait               # integration tests against real databases
TEST_MARIADB_DSN='root:test@tcp(127.0.0.1:3306)/' \
TEST_AEROSPIKE_HOSTS=127.0.0.1:3000 \
  go test -race ./internal/store/...
```

`internal/store/storetest` is one contract suite that every store must pass: memory, MariaDB and Aerospike. `internal/httpapi/api_test.go` reads `API-Specs/api.json` and checks that a normal user gets `403` on every operation marked `x-required-role: ADMIN`.

## Layout

| Package | What it holds |
|---|---|
| `cmd/server`, `cmd/hashpw` | Entry points; `cmd/server/stores.go` picks the stores |
| `internal/httpapi` | Routes, middleware, handlers. Admin routes sit on their own mux behind one role check |
| `internal/todo`, `internal/user` | Domain types, rules and authorization checks |
| `internal/revocation` | Token blacklist: admin service, and a checker with an in-memory fallback copy |
| `internal/auth` | JWT (HS256), OAuth with PKCE, encrypted login-state cookie |
| `internal/store/mariadb` | MariaDB stores; `schema.sql` is embedded and applied on startup |
| `internal/store/aerospike` | Aerospike blacklist |
| `internal/store/memory` | In-memory stores |
| `internal/store/storetest` | Contract tests shared by all stores |
| `internal/store/cursor` | Opaque pagination cursors |
| `internal/password`, `internal/apperr`, `internal/audit`, `internal/id` | Hashing, shared errors, the audit log interface, UUIDs |
