package todo

import (
	"testing"
	"time"
)

func TestCanTransition(t *testing.T) {
	all := []Status{StatusCreated, StatusInProgress, StatusBlocked, StatusDone}
	allowed := map[[2]Status]bool{
		{StatusCreated, StatusInProgress}: true,
		{StatusCreated, StatusBlocked}:    true,
		{StatusCreated, StatusDone}:       true,
		{StatusInProgress, StatusBlocked}: true,
		{StatusInProgress, StatusDone}:    true,
		{StatusBlocked, StatusInProgress}: true,
		{StatusBlocked, StatusDone}:       true,
		{StatusDone, StatusInProgress}:    true,
	}
	for _, from := range all {
		for _, to := range all {
			if got, want := CanTransition(from, to), allowed[[2]Status{from, to}]; got != want {
				t.Errorf("CanTransition(%s, %s) = %v, want %v", from, to, got, want)
			}
		}
	}
}

func TestBucketIndex(t *testing.T) {
	tests := []struct {
		age  time.Duration
		want string
	}{
		{-time.Minute, "0-1d"},
		{0, "0-1d"},
		{day - time.Nanosecond, "0-1d"},
		{day, "1-3d"},
		{3 * day, "3-7d"},
		{13 * day, "7-14d"},
		{14 * day, "14-30d"},
		{30 * day, "30d+"},
		{400 * day, "30d+"},
	}
	for _, tt := range tests {
		if got := AgingBuckets[BucketIndex(tt.age)].Label; got != tt.want {
			t.Errorf("BucketIndex(%v) = %s, want %s", tt.age, got, tt.want)
		}
	}
}

func TestZeroScopeMatchesNothing(t *testing.T) {
	var s Scope
	if s.Allows(Todo{AssigneeID: ""}) || s.Allows(Todo{AssigneeID: "someone"}) {
		t.Fatal("zero Scope must not match any todo")
	}
	if !AssignedTo("a").Allows(Todo{AssigneeID: "a"}) || AssignedTo("a").Allows(Todo{AssigneeID: "b"}) {
		t.Fatal("AssignedTo must match only the assignee")
	}
}
