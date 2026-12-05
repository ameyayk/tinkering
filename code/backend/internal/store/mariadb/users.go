package mariadb

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"todoapp/internal/apperr"
	"todoapp/internal/store/cursor"
	"todoapp/internal/user"
)

// Users is a user.Store backed by the users and user_identities tables.
type Users struct {
	db *sql.DB
}

// NewUsers returns a Users store.
func NewUsers(db *sql.DB) *Users { return &Users{db: db} }

var _ user.Store = (*Users)(nil)

const userCols = "id, email, user_name, role, password_hash, created_at, updated_at"

func scanUser(row scanner) (user.User, error) {
	var u user.User
	var role string
	var hash sql.NullString
	err := row.Scan(&u.ID, &u.Email, &u.UserName, &role, &hash, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return user.User{}, apperr.ErrNotFound
	}
	if err != nil {
		return user.User{}, err
	}
	u.Role, u.PasswordHash = user.Role(role), hash.String
	return u, nil
}

func (s *Users) getBy(ctx context.Context, column, value string) (user.User, error) {
	// column is always one of the constants below, never user input.
	return scanUser(s.db.QueryRowContext(ctx, "SELECT "+userCols+" FROM users WHERE "+column+" = ?", value))
}

func (s *Users) Get(ctx context.Context, id string) (user.User, error) {
	return s.getBy(ctx, "id", id)
}

func (s *Users) GetByEmail(ctx context.Context, email string) (user.User, error) {
	return s.getBy(ctx, "email", strings.ToLower(email))
}

func (s *Users) GetByUserName(ctx context.Context, userName string) (user.User, error) {
	return s.getBy(ctx, "user_name", userName)
}

func (s *Users) GetByIdentity(ctx context.Context, provider, subject string) (user.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `
		SELECT u.id, u.email, u.user_name, u.role, u.password_hash, u.created_at, u.updated_at
		  FROM user_identities i JOIN users u ON u.id = i.user_id
		 WHERE i.provider = ? AND i.provider_subject = ?`, provider, subject))
}

func (s *Users) Create(ctx context.Context, u user.User) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO users (id, email, user_name, role, password_hash, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		u.ID, u.Email, u.UserName, string(u.Role), nullString(u.PasswordHash), u.CreatedAt, u.UpdatedAt)
	if isError(err, errDuplicateKey) {
		return user.ErrDuplicate
	}
	return err
}

func (s *Users) LinkIdentity(ctx context.Context, ident user.Identity) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO user_identities (provider, provider_subject, user_id, created_at, last_login_at)
		VALUES (?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE last_login_at = VALUES(last_login_at)`,
		ident.Provider, ident.Subject, ident.UserID, ident.CreatedAt, ident.LastLoginAt)
	if isError(err, errNoReferenced) {
		return apperr.ErrNotFound
	}
	return err
}

// List pages through users ordered by user name. The cursor is the last
// user name returned (keyset pagination).
func (s *Users) List(ctx context.Context, p user.ListParams) (user.Page, error) {
	var after string
	if p.Cursor != "" {
		if err := cursor.Decode(p.Cursor, &after); err != nil {
			return user.Page{}, err
		}
	}
	q := "SELECT " + userCols + " FROM users WHERE user_name > ?"
	args := []any{after}
	if p.Query != "" {
		// The column collation is case-insensitive.
		like := escapeLike(p.Query) + "%"
		q += " AND (email LIKE ? OR user_name LIKE ?)"
		args = append(args, like, like)
	}
	q += " ORDER BY user_name LIMIT ?"
	args = append(args, p.Limit+1)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return user.Page{}, err
	}
	defer rows.Close()
	var items []user.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return user.Page{}, err
		}
		items = append(items, u)
	}
	if err := rows.Err(); err != nil {
		return user.Page{}, err
	}
	page := user.Page{Items: items}
	if len(items) > p.Limit {
		page.Items = items[:p.Limit]
		page.NextCursor = cursor.Encode(page.Items[p.Limit-1].UserName)
	}
	return page, nil
}
