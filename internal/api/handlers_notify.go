package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/notify"
	"github.com/notnedm/bookarr/internal/store"
)

// registerNotifyRoutes registers the routes of slice Notify (§18.2).
func (s *Server) registerNotifyRoutes(mux *http.ServeMux) {
	handle := func(method, path string, h http.HandlerFunc) {
		mux.HandleFunc(method+" /api/v1/settings/notifications"+path, auth.Require(model.PermManageSettings, h))
	}
	handle("GET", "", s.handleGetNotificationSettings)
	handle("PUT", "", s.handlePutNotificationSettings)
	handle("POST", "/test", s.handleTestNotification)
}

type notificationSettingsDTO struct {
	store.Notifications
	EnvManaged []string `json:"envManaged"`
}

func (s *Server) writeNotificationSettings(w http.ResponseWriter, v store.Notifications) {
	v.SMTPPassword = maskSecret(v.SMTPPassword)
	v.WebhookAuthHeader = maskSecret(v.WebhookAuthHeader)
	v.NtfyToken = maskSecret(v.NtfyToken)
	writeJSON(w, http.StatusOK, notificationSettingsDTO{v, s.Store.EnvManaged("notifications")})
}

// mergeNotificationSettings applies what the client sent over the stored
// section: masked secrets keep their value and the environment wins.
func (s *Server) mergeNotificationSettings(old store.Notifications, decode func(*store.Notifications) bool) (store.Notifications, bool) {
	v := old
	// Decoding reuses backing arrays.
	v.EmailEvents, v.EmailExtraRecipients = slices.Clone(old.EmailEvents), slices.Clone(old.EmailExtraRecipients)
	v.WebhookEvents, v.NtfyEvents = slices.Clone(old.WebhookEvents), slices.Clone(old.NtfyEvents)
	if !decode(&v) {
		return v, false
	}
	v.SMTPPassword = unmaskSecret(v.SMTPPassword, old.SMTPPassword)
	v.WebhookAuthHeader = unmaskSecret(v.WebhookAuthHeader, old.WebhookAuthHeader)
	v.NtfyToken = unmaskSecret(v.NtfyToken, old.NtfyToken)
	for _, field := range []*string{&v.SMTPHost, &v.SMTPUsername, &v.EmailFrom, &v.EmailFromName, &v.WebhookURL, &v.NtfyURL, &v.NtfyTopic, &v.NtfyToken} {
		*field = strings.TrimSpace(*field)
	}
	s.Store.ApplyEnv("notifications", &v)
	for _, list := range []*[]string{&v.EmailEvents, &v.EmailExtraRecipients, &v.WebhookEvents, &v.NtfyEvents} {
		out := []string{}
		for _, item := range *list {
			if item = strings.TrimSpace(item); item != "" && !slices.Contains(out, item) {
				out = append(out, item)
			}
		}
		*list = out
	}
	return v, true
}

func (s *Server) handleGetNotificationSettings(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.Notifications(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeNotificationSettings(w, v)
}

func (s *Server) handlePutNotificationSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	old, err := s.Store.Notifications(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, ok := s.mergeNotificationSettings(old, func(v *store.Notifications) bool { return readBody(w, r, v) })
	if !ok {
		return
	}
	if err := notify.Validate(v, s.Store.EnvManaged("notifications")); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Store.SetNotifications(ctx, v); err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeNotificationSettings(w, v)
}

func (s *Server) handleTestNotification(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var body struct {
		Agent    string          `json:"agent"`
		Settings json.RawMessage `json:"settings"`
	}
	if !readBody(w, r, &body) {
		return
	}
	old, err := s.Store.Notifications(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, ok := s.mergeNotificationSettings(old, func(v *store.Notifications) bool {
		if len(body.Settings) == 0 {
			return true
		}
		if err := json.Unmarshal(body.Settings, v); err != nil {
			writeError(w, http.StatusBadRequest, "invalid settings: "+err.Error())
			return false
		}
		return true
	})
	if !ok {
		return
	}
	// Only the tested agent has to be complete.
	switch body.Agent {
	case notify.AgentEmail:
		v.EmailEnabled, v.WebhookEnabled, v.NtfyEnabled = true, false, false
	case notify.AgentWebhook:
		v.EmailEnabled, v.WebhookEnabled, v.NtfyEnabled = false, true, false
	case notify.AgentNtfy:
		v.EmailEnabled, v.WebhookEnabled, v.NtfyEnabled = false, false, true
	default:
		writeError(w, http.StatusBadRequest, "agent must be email, webhook or ntfy")
		return
	}
	err = notify.Validate(v, s.Store.EnvManaged("notifications"))
	if err == nil {
		err = s.Notify.Test(ctx, body.Agent, v, currentUser(r))
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
