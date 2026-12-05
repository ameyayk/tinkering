// Package httpapi serves the REST API described in API-Specs/api.json.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"todoapp/internal/apperr"
	"todoapp/internal/auth"
	"todoapp/internal/revocation"
	"todoapp/internal/todo"
	"todoapp/internal/user"
)

// Prefix is the base path of every route.
const Prefix = "/api/v1"

// Config holds the handler's dependencies.
type Config struct {
	Users       *user.Service
	Todos       *todo.Service
	Revocations *revocation.Service
	Checker     *revocation.Checker
	Tokens      *auth.Signer
	States      *auth.StateSealer
	Providers   map[string]auth.Provider
	// PublicBaseURL is the externally visible origin, e.g. https://todo.example.com.
	// It is used to build OAuth callback URLs.
	PublicBaseURL string
	// AllowedRedirects are the exact frontend URLs allowed as redirect_uri.
	AllowedRedirects []string
	Logger           *slog.Logger
}

type server struct {
	Config
}

// NewHandler returns the API handler.
func NewHandler(cfg Config) http.Handler {
	s := &server{Config: cfg}
	mux := http.NewServeMux()

	// Public.
	mux.HandleFunc("GET "+Prefix+"/auth/oauth/{provider}/authorize", s.oauthAuthorize)
	mux.HandleFunc("GET "+Prefix+"/auth/oauth/{provider}/callback", s.oauthCallback)
	mux.HandleFunc("POST "+Prefix+"/auth/admin/login", s.adminLogin)

	// Any signed-in user. Ownership is enforced by the todo service and store.
	signedIn := s.authenticate(revocation.AllowFallback)
	mux.Handle("GET "+Prefix+"/users/me", signedIn(http.HandlerFunc(s.me)))
	mux.Handle("POST "+Prefix+"/todos", signedIn(http.HandlerFunc(s.createTodo)))
	mux.Handle("GET "+Prefix+"/todos", signedIn(http.HandlerFunc(s.listTodos)))
	mux.Handle("GET "+Prefix+"/todos/{todoId}", signedIn(http.HandlerFunc(s.getTodo)))
	mux.Handle("PATCH "+Prefix+"/todos/{todoId}", signedIn(http.HandlerFunc(s.updateTodo)))
	mux.Handle("DELETE "+Prefix+"/todos/{todoId}", signedIn(http.HandlerFunc(s.deleteTodo)))
	mux.Handle("PUT "+Prefix+"/todos/{todoId}/status", signedIn(http.HandlerFunc(s.changeStatus)))

	// Admin. Every route on this mux sits behind one strict authentication
	// and one role check, so an admin route cannot be added without them.
	admin := http.NewServeMux()
	admin.HandleFunc("GET "+Prefix+"/admin/users", s.listUsers)
	admin.HandleFunc("PUT "+Prefix+"/admin/todos/{todoId}/assignee", s.reassignTodo)
	admin.HandleFunc("GET "+Prefix+"/admin/reports/todo-aging", s.agingReport)
	admin.HandleFunc("POST "+Prefix+"/admin/revocations/tokens", s.revokeToken)
	admin.HandleFunc("GET "+Prefix+"/admin/revocations/tokens", s.listTokenRevocations)
	admin.HandleFunc("GET "+Prefix+"/admin/revocations/tokens/{tokenId}", s.getTokenRevocation)
	admin.HandleFunc("DELETE "+Prefix+"/admin/revocations/tokens/{tokenId}", s.deleteTokenRevocation)
	admin.HandleFunc("GET "+Prefix+"/admin/revocations/users", s.listUserRevocations)
	admin.HandleFunc("PUT "+Prefix+"/admin/revocations/users/{userId}", s.revokeUser)
	admin.HandleFunc("GET "+Prefix+"/admin/revocations/users/{userId}", s.getUserRevocation)
	admin.HandleFunc("DELETE "+Prefix+"/admin/revocations/users/{userId}", s.deleteUserRevocation)
	mux.Handle(Prefix+"/admin/", s.authenticate(revocation.Strict)(requireRole(user.RoleAdmin, s, admin)))

	return s.logRequests(s.recoverPanics(securityHeaders(mux)))
}

// --- request context ---

type actorKey struct{}

func withActor(ctx context.Context, a user.Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, a)
}

// actorFrom returns the authenticated caller. Handlers behind authenticate
// always have one; the zero Actor has no role and no scope.
func actorFrom(ctx context.Context) user.Actor {
	a, _ := ctx.Value(actorKey{}).(user.Actor)
	return a
}

// reqInfo is filled in while a request runs so the access log can say who
// made it.
type reqInfo struct {
	tokenID, userID string
}

type reqInfoKey struct{}

// --- middleware ---

// authenticate checks the bearer token and the blacklist, then puts the
// caller in the request context. mode says what to do if the blacklist
// cannot be read.
func (s *server) authenticate(mode revocation.Mode) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, ok := bearerToken(r)
			if !ok {
				s.writeError(w, r, apperr.ErrUnauthenticated)
				return
			}
			claims, err := s.Tokens.Verify(raw)
			if err != nil {
				s.writeError(w, r, err)
				return
			}
			role := user.Role(claims.Role)
			if !role.Valid() {
				s.writeError(w, r, auth.ErrInvalidToken)
				return
			}
			if info, ok := r.Context().Value(reqInfoKey{}).(*reqInfo); ok {
				info.tokenID, info.userID = claims.ID, claims.Subject
			}
			if err := s.Checker.Check(r.Context(), claims.ID, claims.Subject, time.Unix(claims.IssuedAt, 0), mode); err != nil {
				s.writeError(w, r, err)
				return
			}
			ctx := withActor(r.Context(), user.Actor{ID: claims.Subject, Role: role})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func bearerToken(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}

// requireRole lets the request through only if the caller has the role.
func requireRole(role user.Role, s *server, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if actorFrom(r.Context()).Role != role {
			s.writeError(w, r, apperr.ErrForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (s *server) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v)
			}
			s.Logger.ErrorContext(r.Context(), "panic serving request", "panic", v, "path", r.URL.Path)
			writeJSON(w, http.StatusInternalServerError, errorBody{Code: "INTERNAL", Message: "internal error"})
		}()
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (rec *statusRecorder) WriteHeader(code int) {
	rec.status = code
	rec.ResponseWriter.WriteHeader(code)
}

func (rec *statusRecorder) Unwrap() http.ResponseWriter { return rec.ResponseWriter }

// logRequests writes one access-log line per request, with the token id and
// user id, so an admin can find the jti to revoke.
func (s *server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		info := &reqInfo{}
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), reqInfoKey{}, info)))
		s.Logger.LogAttrs(r.Context(), slog.LevelInfo, "request",
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path), // no query string: it may hold OAuth codes
			slog.Int("status", rec.status),
			slog.Duration("duration", time.Since(start)),
			slog.String("jti", info.tokenID),
			slog.String("sub", info.userID),
		)
	})
}
