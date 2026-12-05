# Todo frontend

A React app for the Todo API described in `API-Specs/api.json`. It uses React 19, React Router 7, Vite and TypeScript, styled with plain CSS.

## Run it

Start the backend first (see `code/backend/README.md`) with these settings, so that OAuth sign-ins come back to this app:

```sh
PUBLIC_BASE_URL=http://localhost:5173
ALLOWED_REDIRECTS=http://localhost:5173/auth/callback
```

Then start the frontend:

```sh
npm install
npm run dev          # http://localhost:5173
```

The dev server forwards `/api` to `http://localhost:8080`; to use another address, set `API_URL`. Because the app and the API share one origin, the API needs no CORS. In production, serve `dist/` and `/api` from one origin the same way, and send every unknown path to `index.html`, since the app uses client-side routes.

For each OAuth provider, register the callback URL `http://localhost:5173/api/v1/auth/oauth/{google|github}/callback`.

| Command | What it does |
|---|---|
| `npm run dev` | Dev server with the API proxy |
| `npm test` | Unit and component tests (Vitest, Testing Library, jsdom) |
| `npm run typecheck` | Strict TypeScript check |
| `npm run build` | Type-check, then build into `dist/` |
| `npm run gen:api` | Regenerate `src/api/schema.d.ts` from `api.json`. Run it after changing the spec: the type-check then shows any code the change breaks |

## What it does

| Screen | Who sees it | API |
|---|---|---|
| Sign in: Google, GitHub, or the admin's user name and password | everyone | `/auth/oauth/*`, `/auth/admin/login` |
| Todo list, filtered by status (several at once) and due date, sorted, loaded page by page | users see their own; admins see everyone's and can filter by assignee | `GET /todos` |
| New todo | users create todos for themselves; admins can choose an assignee | `POST /todos` |
| Todo detail: edit, change status, delete | owner or admin | `GET/PATCH/DELETE /todos/{id}`, `PUT /todos/{id}/status` |
| Reassign | admin | `PUT /admin/todos/{id}/assignee` |
| Reports: open todos by age for one user | admin | `GET /admin/reports/todo-aging` |
| Sessions: end one session, or sign a user out everywhere; restore either | admin | `/admin/revocations/*` |

Filters are kept in the URL, so a filtered list can be bookmarked or shared.

## How it handles security

- **Sign-in.** After an OAuth sign-in, the API redirects to `/auth/callback` and puts the token in the URL fragment. Browsers never send the fragment to a server. The app reads the token, then removes it from the address bar and history at once.
- **Token storage.** The token is kept in `sessionStorage`: it lasts until the tab closes and is not shared with other tabs. There are no refresh tokens, so the app signs out when the token expires (15 minutes).
- **Ending sessions.** Any `401` on a signed-in request ends the session. If the session was revoked (`TOKEN_REVOKED`), the login page tells the user that an administrator ended it. Each user can see their session ID in the account menu, which is the ID an admin needs to end that one session.
- **Admin screens.** The app hides admin links and pages from normal users, but only for convenience. The API enforces roles on every request, and asking for another user's todo returns "not found".
- **Concurrent edits.** Changes send `If-Match` with the todo's ETag. If someone else changed the todo first (`412`), the app shows the latest version and explains why the change was not applied.
- **Outages.** If the revocation store can't be reached, the API refuses the request (`503`), and the app says the service can't check the session right now.

## Layout

```
src/
  api/          schema.d.ts (generated), types.ts, client.ts (fetch, errors, 401 handling), endpoints.ts
  auth/         session storage, AuthContext, login page, OAuth callback
  components/   layout and route guards, status badge, user picker, error message
  todos/        list, create form, detail
  admin/        reports, sessions
  lib/          status lifecycle, dates, error messages
  test/         test setup and a fake API
```
