package events

import (
	"testing"

	"github.com/notnedm/bookarr/internal/model"
)

func TestPublishRouting(t *testing.T) {
	h := New()
	user, cancelUser := h.Subscribe(7, model.PermRequest)
	defer cancelUser()
	mgr, cancelMgr := h.Subscribe(1, model.PermManageLibrary)
	defer cancelMgr()
	other, cancelOther := h.Subscribe(9, model.PermRequest)
	defer cancelOther()

	h.Publish(Event{Type: "notification", UserID: 7})
	h.Publish(Event{Type: "conversion.progress", UserID: 7, ManagersToo: true})

	if got := len(user); got != 2 {
		t.Fatalf("user got %d events, want 2", got)
	}
	if got := len(mgr); got != 1 {
		t.Fatalf("manager got %d events, want 1", got)
	}
	if got := len(other); got != 0 {
		t.Fatalf("other user got %d events, want 0", got)
	}
}

func TestSlowSubscriberDoesNotBlock(t *testing.T) {
	h := New()
	_, cancel := h.Subscribe(1, 0)
	defer cancel()
	for range bufferSize * 3 {
		h.Publish(Event{Type: "x", UserID: 1})
	}
	cancel() // idempotent
}
