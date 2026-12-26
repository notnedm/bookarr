package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/model"
)

func TestPurgeNotifications(t *testing.T) {
	ctx := context.Background()
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	s := New(conn)
	u := &User{PlexID: 1}
	if err := s.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	for _, age := range []time.Duration{100 * 24 * time.Hour, time.Hour} {
		n := model.NotificationDTO{Type: "t", Title: age.String(), CreatedAt: time.Now().Add(-age)}
		if err := s.CreateNotification(ctx, u.ID, &n); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PurgeNotifications(ctx, time.Now().Add(-90*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	left, total, err := s.ListNotifications(ctx, u.ID, 10, 0)
	if err != nil || total != 1 || left[0].Title != "1h0m0s" {
		t.Fatalf("left = %+v, %d, %v", left, total, err)
	}
}
