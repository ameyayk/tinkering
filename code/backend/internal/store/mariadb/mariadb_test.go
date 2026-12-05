package mariadb_test

import (
	"crypto/rand"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"todoapp/internal/id"
	"todoapp/internal/store/mariadb"
	"todoapp/internal/store/storetest"
	"todoapp/internal/todo"
	"todoapp/internal/user"
)

// newDB creates a fresh, migrated database for one test and drops it after.
// It needs TEST_MARIADB_DSN, for a user allowed to create databases, e.g.
//
//	TEST_MARIADB_DSN='root:test@tcp(127.0.0.1:3306)/'
func newDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_MARIADB_DSN")
	if dsn == "" {
		t.Skip("TEST_MARIADB_DSN not set; see README (docker compose up)")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := "todo_test_" + strings.ToLower(rand.Text()[:10])

	cfg.DBName = ""
	admin, err := mariadb.Open(cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	if _, err := admin.ExecContext(t.Context(), "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// t.Context() is already cancelled when cleanups run.
		ctx, cancel := contextWithTimeout()
		defer cancel()
		_, _ = admin.ExecContext(ctx, "DROP DATABASE "+name)
	})

	cfg.DBName = name
	db, err := mariadb.Open(cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := mariadb.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestUsers(t *testing.T) {
	storetest.Users(t, func(t *testing.T) user.Store { return mariadb.NewUsers(newDB(t)) })
}

func TestTodos(t *testing.T) {
	storetest.Todos(t, func(t *testing.T) (todo.Store, func(*testing.T) string) {
		db := newDB(t)
		users := mariadb.NewUsers(db)
		newUser := func(t *testing.T) string {
			t.Helper()
			uid := id.New()
			now := time.Now().UTC().Truncate(time.Millisecond)
			err := users.Create(t.Context(), user.User{ID: uid, Email: uid + "@x.com", UserName: uid, Role: user.RoleUser, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			return uid
		}
		return mariadb.NewTodos(db), newUser
	})
}

func TestMigrateIsIdempotent(t *testing.T) {
	db := newDB(t) // already migrated once
	if err := mariadb.Migrate(t.Context(), db); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
}

func TestAudit(t *testing.T) {
	db := newDB(t)
	users := mariadb.NewUsers(db)
	now := time.Now().UTC().Truncate(time.Millisecond)
	admin := user.User{ID: id.New(), Email: "a@x.com", UserName: "admin", Role: user.RoleAdmin, PasswordHash: "h", CreatedAt: now, UpdatedAt: now}
	if err := users.Create(t.Context(), admin); err != nil {
		t.Fatal(err)
	}
	log := mariadb.NewAudit(db)
	if err := log.Record(t.Context(), auditEntry(admin.ID, now)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM admin_audit WHERE actor_id = ?", admin.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit rows = %d, %v", n, err)
	}
}
