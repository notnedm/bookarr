package api

import (
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/store"
)

func TestUserDTOActivity(t *testing.T) {
	login, seen := time.Unix(1000, 0).UTC(), time.Unix(2000, 0).UTC()
	dto := userDTO(store.User{ID: 1, LastLoginAt: &login, LastSeenAt: &seen}, 1)
	if dto.LastLoginAt == nil || !dto.LastLoginAt.Equal(login) || dto.LastSeenAt == nil || !dto.LastSeenAt.Equal(seen) {
		t.Fatalf("login %v, seen %v", dto.LastLoginAt, dto.LastSeenAt)
	}
}
