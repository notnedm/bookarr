package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/events"
	"github.com/notnedm/bookarr/internal/model"
)

const (
	heartbeatInterval = 25 * time.Second
	// maxStreamAge makes EventSource reconnect now and then, which applies
	// revoked sessions and changed permissions.
	maxStreamAge = 30 * time.Minute
)

// streamWriteTimeout bounds each write to a client that stopped reading; a
// variable for tests.
var streamWriteTimeout = 30 * time.Second

// registerLiveRoutes registers the event stream, notification and conversion
// queue endpoints and connects the library's live updates to the server.
func (s *Server) registerLiveRoutes(mux *http.ServeMux) {
	if s.Library != nil {
		s.Library.Events, s.Library.Notify = s.Events, s.notify
	}
	mux.HandleFunc("GET /api/v1/events", auth.RequireUser(s.handleEvents))
	mux.HandleFunc("GET /api/v1/notifications", auth.RequireUser(s.handleListNotifications))
	mux.HandleFunc("GET /api/v1/notifications/unread-count", auth.RequireUser(s.handleUnreadCount))
	mux.HandleFunc("POST /api/v1/notifications/read", auth.RequireUser(s.handleReadNotifications))
	mux.HandleFunc("GET /api/v1/conversions", auth.RequireUser(s.handleListConversions))
	mux.HandleFunc("DELETE /api/v1/conversions/{id}", auth.RequireUser(s.handleCancelConversion))
}

// publish sends a live update to the connected clients it concerns.
func (s *Server) publish(e events.Event) {
	if s.Events != nil {
		s.Events.Publish(e)
	}
}

// notify stores a notification for the user and pushes it to their clients.
// userID 0 (the API key before a user exists) is ignored.
func (s *Server) notify(ctx context.Context, userID int64, n model.NotificationDTO) {
	if userID == 0 {
		return
	}
	// The change being announced has happened even if the caller has gone.
	if err := s.Store.CreateNotification(context.WithoutCancel(ctx), userID, &n); err != nil {
		s.Logger.Warn("saving notification", "user", userID, "type", n.Type, "error", err)
		return
	}
	s.publish(events.Event{Type: "notification", UserID: userID, Data: n})
}

// CloseStreams ends the event streams (and background work) so that a graceful
// shutdown does not wait for them; register it with
// http.Server.RegisterOnShutdown.
func (s *Server) CloseStreams() {
	s.bgMu.Lock()
	defer s.bgMu.Unlock()
	s.bgCancel()
}

// handleEvents streams the user's events as server-sent events until the client
// leaves or the server closes.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if s.Events == nil {
		writeError(w, http.StatusServiceUnavailable, "live updates are not available")
		return
	}
	u := currentUser(r)
	stream, cancel := s.Events.Subscribe(u.ID, u.Permissions)
	defer cancel()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx would hold events back
	// The write deadline must not outlive the stream on a reused connection.
	h.Set("Connection", "close")
	rc := http.NewResponseController(w)
	send := func(format string, args ...any) bool {
		err := rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
		if err != nil && !errors.Is(err, http.ErrNotSupported) {
			return false
		}
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send(": connected\n\n") {
		return
	}

	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()
	expired := time.After(maxStreamAge)
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.bgCtx.Done():
			return
		case <-expired:
			return
		case <-heartbeat.C:
			if !send(": ping\n\n") {
				return
			}
		case e := <-stream:
			data, err := json.Marshal(e.Data)
			if err != nil {
				s.Logger.Error("encoding event", "type", e.Type, "error", err)
				continue
			}
			if !send("event: %s\ndata: %s\n\n", e.Type, data) {
				return
			}
		}
	}
}
