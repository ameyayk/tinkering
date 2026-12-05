package httpapi

import (
	"context"
	"time"

	"todoapp/internal/revocation"
	"todoapp/internal/todo"
	"todoapp/internal/user"
)

// JSON shapes, matching components.schemas in API-Specs/api.json.

type userJSON struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	UserName  string    `json:"userName"`
	Role      user.Role `json:"role"`
	CreatedAt time.Time `json:"createdAt"`
}

func toUserJSON(u user.User) userJSON {
	return userJSON{ID: u.ID, Email: u.Email, UserName: u.UserName, Role: u.Role, CreatedAt: u.CreatedAt}
}

type userSummaryJSON struct {
	ID       string `json:"id"`
	UserName string `json:"userName"`
	Email    string `json:"email"`
}

// summary renders a user from the lookup map. A missing user still shows its id.
func summary(users map[string]user.User, id string) userSummaryJSON {
	u := users[id]
	return userSummaryJSON{ID: id, UserName: u.UserName, Email: u.Email}
}

type todoJSON struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Summary   *string         `json:"summary"`
	Status    todo.Status     `json:"status"`
	Assignee  userSummaryJSON `json:"assignee"`
	CreatedBy userSummaryJSON `json:"createdBy"`
	DueBy     *time.Time      `json:"dueBy"`
	CreatedAt time.Time       `json:"createdAt"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

type pageJSON[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

func newPage[T any](items []T, next string) pageJSON[T] {
	p := pageJSON[T]{Items: items}
	if p.Items == nil {
		p.Items = []T{}
	}
	if next != "" {
		p.NextCursor = &next
	}
	return p
}

// renderTodos turns todos into JSON, looking up all the users they mention
// in one batch.
func (s *server) renderTodos(ctx context.Context, ts []todo.Todo) ([]todoJSON, error) {
	ids := make([]string, 0, 2*len(ts))
	for _, t := range ts {
		ids = append(ids, t.AssigneeID, t.CreatedBy)
	}
	users, err := s.Users.Summaries(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]todoJSON, len(ts))
	for i, t := range ts {
		out[i] = todoJSON{
			ID:        t.ID,
			Title:     t.Title,
			Summary:   nonEmpty(t.Summary),
			Status:    t.Status,
			Assignee:  summary(users, t.AssigneeID),
			CreatedBy: summary(users, t.CreatedBy),
			DueBy:     nonZero(t.DueBy),
			CreatedAt: t.CreatedAt,
			UpdatedAt: t.UpdatedAt,
		}
	}
	return out, nil
}

type authTokenJSON struct {
	AccessToken string   `json:"accessToken"`
	TokenID     string   `json:"tokenId"`
	TokenType   string   `json:"tokenType"`
	ExpiresIn   int      `json:"expiresIn"`
	User        userJSON `json:"user"`
}

type agingBucketJSON struct {
	Label   string `json:"label"`
	MinDays int    `json:"minDays"`
	MaxDays *int   `json:"maxDays"`
	Count   int    `json:"count"`
}

type agingReportJSON struct {
	User        userSummaryJSON   `json:"user"`
	GeneratedAt time.Time         `json:"generatedAt"`
	TotalOpen   int               `json:"totalOpen"`
	Buckets     []agingBucketJSON `json:"buckets"`
}

func toAgingReportJSON(rep todo.AgingReport) agingReportJSON {
	out := agingReportJSON{
		User:        userSummaryJSON{ID: rep.User.ID, UserName: rep.User.UserName, Email: rep.User.Email},
		GeneratedAt: rep.GeneratedAt,
		TotalOpen:   rep.TotalOpen,
		Buckets:     make([]agingBucketJSON, len(todo.AgingBuckets)),
	}
	for i, b := range todo.AgingBuckets {
		bj := agingBucketJSON{Label: b.Label, MinDays: days(b.Min), Count: rep.Counts[i]}
		if b.Max != 0 {
			maxDays := days(b.Max)
			bj.MaxDays = &maxDays
		}
		out.Buckets[i] = bj
	}
	return out
}

func days(d time.Duration) int { return int(d / (24 * time.Hour)) }

type tokenRevocationJSON struct {
	TokenID   string          `json:"tokenId"`
	UserID    *string         `json:"userId"`
	Reason    *string         `json:"reason"`
	RevokedBy userSummaryJSON `json:"revokedBy"`
	RevokedAt time.Time       `json:"revokedAt"`
	ExpiresAt time.Time       `json:"expiresAt"`
}

type userRevocationJSON struct {
	User          userSummaryJSON `json:"user"`
	RevokedBefore time.Time       `json:"revokedBefore"`
	Reason        *string         `json:"reason"`
	RevokedBy     userSummaryJSON `json:"revokedBy"`
	RevokedAt     time.Time       `json:"revokedAt"`
	ExpiresAt     time.Time       `json:"expiresAt"`
}

func (s *server) renderTokenRevocations(ctx context.Context, es []revocation.TokenEntry) ([]tokenRevocationJSON, error) {
	ids := make([]string, 0, len(es))
	for _, e := range es {
		ids = append(ids, e.RevokedBy)
	}
	users, err := s.Users.Summaries(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]tokenRevocationJSON, len(es))
	for i, e := range es {
		out[i] = tokenRevocationJSON{
			TokenID:   e.TokenID,
			UserID:    nonEmpty(e.UserID),
			Reason:    nonEmpty(e.Reason),
			RevokedBy: summary(users, e.RevokedBy),
			RevokedAt: e.RevokedAt,
			ExpiresAt: e.ExpiresAt,
		}
	}
	return out, nil
}

func (s *server) renderUserRevocations(ctx context.Context, es []revocation.UserEntry) ([]userRevocationJSON, error) {
	ids := make([]string, 0, 2*len(es))
	for _, e := range es {
		ids = append(ids, e.UserID, e.RevokedBy)
	}
	users, err := s.Users.Summaries(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]userRevocationJSON, len(es))
	for i, e := range es {
		out[i] = userRevocationJSON{
			User:          summary(users, e.UserID),
			RevokedBefore: e.RevokedBefore,
			Reason:        nonEmpty(e.Reason),
			RevokedBy:     summary(users, e.RevokedBy),
			RevokedAt:     e.RevokedAt,
			ExpiresAt:     e.ExpiresAt,
		}
	}
	return out, nil
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nonZero(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
