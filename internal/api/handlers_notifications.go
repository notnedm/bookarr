package api

import (
	"net/http"

	"github.com/notnedm/bookarr/internal/model"
)

type notificationPage struct {
	model.Page[model.NotificationDTO]
	Unread int `json:"unread"`
}

func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	ctx, userID := r.Context(), currentUser(r).ID
	take, skip := pageParams(r)
	results, total, err := s.Store.ListNotifications(ctx, userID, take, skip)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	unread, err := s.Store.UnreadNotifications(ctx, userID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, notificationPage{model.Page[model.NotificationDTO]{Results: results, Total: total}, unread})
}

func (s *Server) handleUnreadCount(w http.ResponseWriter, r *http.Request) {
	n, err := s.Store.UnreadNotifications(r.Context(), currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"count": n})
}

func (s *Server) handleReadNotifications(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []int64 `json:"ids"`
		All bool    `json:"all"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if !body.All && len(body.IDs) == 0 {
		writeError(w, http.StatusBadRequest, "ids or all is required")
		return
	}
	if err := s.Store.MarkNotificationsRead(r.Context(), currentUser(r).ID, body.IDs, body.All); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
