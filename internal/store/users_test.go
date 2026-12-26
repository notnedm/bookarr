package store

import (
	"context"
	"errors"
	"testing"
)

func TestTouchLoginAndSeen(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	u := User{PlexID: 1, Username: "a"}
	if err := s.CreateUser(ctx, &u); err != nil {
		t.Fatal(err)
	}
	get := func() *User {
		t.Helper()
		got, err := s.GetUser(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := get(); got.LastLoginAt != nil || got.LastSeenAt != nil {
		t.Fatalf("new user has login %v, seen %v", got.LastLoginAt, got.LastSeenAt)
	}
	if err := s.TouchSeen(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if got := get(); got.LastLoginAt != nil || got.LastSeenAt == nil {
		t.Fatalf("after TouchSeen: login %v, seen %v", got.LastLoginAt, got.LastSeenAt)
	}
	if err := s.TouchLogin(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	got := get()
	if got.LastLoginAt == nil || got.LastSeenAt == nil || !got.LastLoginAt.Equal(*got.LastSeenAt) {
		t.Fatalf("after TouchLogin: login %v, seen %v", got.LastLoginAt, got.LastSeenAt)
	}
	// Editing a user keeps the activity times.
	got.Username = "b"
	if err := s.UpdateUser(ctx, got); err != nil {
		t.Fatal(err)
	}
	if after := get(); after.LastLoginAt == nil || after.LastSeenAt == nil {
		t.Fatalf("UpdateUser cleared activity: %+v", after)
	}
	if err := s.TouchLogin(ctx, u.ID+1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}
