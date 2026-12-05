package httpapi

import (
	"net/http"

	"todoapp/internal/apperr"
	"todoapp/internal/id"
	"todoapp/internal/revocation"
	"todoapp/internal/user"
)

// Everything here is mounted on the admin mux, behind requireRole(ADMIN).
// The services check the role again.

func (s *server) listUsers(w http.ResponseWriter, r *http.Request) {
	limit, err := queryLimit(r)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	q := r.URL.Query()
	page, err := s.Users.List(r.Context(), actorFrom(r.Context()), user.ListParams{
		Query: q.Get("q"), Limit: limit, Cursor: q.Get("cursor"),
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	items := make([]userJSON, len(page.Items))
	for i, u := range page.Items {
		items[i] = toUserJSON(u)
	}
	writeJSON(w, http.StatusOK, newPage(items, page.NextCursor))
}

func (s *server) reassignTodo(w http.ResponseWriter, r *http.Request) {
	version, err := ifMatch(r)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	var body struct {
		AssigneeID string `json:"assigneeId"`
	}
	if err := decodeJSON(w, r, &body, false); err != nil {
		s.writeError(w, r, err)
		return
	}
	t, err := s.Todos.Reassign(r.Context(), actorFrom(r.Context()), r.PathValue("todoId"), version, body.AssigneeID)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	s.writeTodo(w, r, http.StatusOK, t)
}

func (s *server) agingReport(w http.ResponseWriter, r *http.Request) {
	// The service checks the role before it validates userId.
	rep, err := s.Todos.AgingReport(r.Context(), actorFrom(r.Context()), r.URL.Query().Get("userId"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toAgingReportJSON(rep))
}

// --- token blacklist ---

func (s *server) revokeToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TokenID string `json:"tokenId"`
		Reason  string `json:"reason"`
	}
	if err := decodeJSON(w, r, &body, false); err != nil {
		s.writeError(w, r, err)
		return
	}
	e, created, err := s.Revocations.RevokeToken(r.Context(), actorFrom(r.Context()), body.TokenID, body.Reason)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	s.writeTokenRevocation(w, r, status, e)
}

func (s *server) listTokenRevocations(w http.ResponseWriter, r *http.Request) {
	limit, err := queryLimit(r)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	q := r.URL.Query()
	userID := q.Get("userId")
	if userID != "" && !id.Valid(userID) {
		s.writeError(w, r, apperr.Invalid("userId", "must be a UUID"))
		return
	}
	es, next, err := s.Revocations.ListTokens(r.Context(), actorFrom(r.Context()), userID, limit, q.Get("cursor"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	items, err := s.renderTokenRevocations(r.Context(), es)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newPage(items, next))
}

func (s *server) getTokenRevocation(w http.ResponseWriter, r *http.Request) {
	e, err := s.Revocations.GetToken(r.Context(), actorFrom(r.Context()), r.PathValue("tokenId"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	s.writeTokenRevocation(w, r, http.StatusOK, e)
}

func (s *server) deleteTokenRevocation(w http.ResponseWriter, r *http.Request) {
	if err := s.Revocations.RestoreToken(r.Context(), actorFrom(r.Context()), r.PathValue("tokenId")); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) listUserRevocations(w http.ResponseWriter, r *http.Request) {
	limit, err := queryLimit(r)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	es, next, err := s.Revocations.ListUsers(r.Context(), actorFrom(r.Context()), limit, r.URL.Query().Get("cursor"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	items, err := s.renderUserRevocations(r.Context(), es)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newPage(items, next))
}

func (s *server) revokeUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Reason string `json:"reason"`
	}
	if err := decodeJSON(w, r, &body, true); err != nil {
		s.writeError(w, r, err)
		return
	}
	e, err := s.Revocations.RevokeUser(r.Context(), actorFrom(r.Context()), r.PathValue("userId"), body.Reason)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	s.writeUserRevocation(w, r, e)
}

func (s *server) getUserRevocation(w http.ResponseWriter, r *http.Request) {
	e, err := s.Revocations.GetUser(r.Context(), actorFrom(r.Context()), r.PathValue("userId"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	s.writeUserRevocation(w, r, e)
}

func (s *server) deleteUserRevocation(w http.ResponseWriter, r *http.Request) {
	if err := s.Revocations.RestoreUser(r.Context(), actorFrom(r.Context()), r.PathValue("userId")); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) writeTokenRevocation(w http.ResponseWriter, r *http.Request, status int, e revocation.TokenEntry) {
	out, err := s.renderTokenRevocations(r.Context(), []revocation.TokenEntry{e})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, status, out[0])
}

func (s *server) writeUserRevocation(w http.ResponseWriter, r *http.Request, e revocation.UserEntry) {
	out, err := s.renderUserRevocations(r.Context(), []revocation.UserEntry{e})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out[0])
}
