package memory_test

import (
	"testing"

	"todoapp/internal/id"
	"todoapp/internal/store/memory"
	"todoapp/internal/store/storetest"
	"todoapp/internal/todo"
	"todoapp/internal/user"
)

func TestUsers(t *testing.T) {
	storetest.Users(t, func(*testing.T) user.Store { return memory.NewUsers() })
}

func TestTodos(t *testing.T) {
	storetest.Todos(t, func(*testing.T) (todo.Store, func(*testing.T) string) {
		return memory.NewTodos(), func(*testing.T) string { return id.New() }
	})
}

func TestRevocations(t *testing.T) {
	storetest.Revocations(t, func(*testing.T) storetest.Blacklist { return memory.NewRevocations() })
}
