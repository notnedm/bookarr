package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
)

func TestNotificationSettingsSecrets(t *testing.T) {
	f := newCoreFixture(t)
	_, admin := f.user(1, model.PermAdmin)
	_, plain := f.user(2, model.PermRequest)
	f.call(plain, "GET", "settings/notifications", "", http.StatusForbidden)

	const path = "settings/notifications"
	f.call(admin, "PUT", path, `{"smtpPassword":"pw","webhookAuthHeader":"Bearer x","ntfyToken":"tk"}`, http.StatusOK)
	body := f.call(admin, "PUT", path, `{"smtpPassword":"********","webhookAuthHeader":"********","ntfyToken":"","smtpPort":25}`, http.StatusOK).Body.String()
	if strings.Contains(body, "Bearer x") || strings.Contains(body, `"pw"`) {
		t.Errorf("secret in response: %s", body)
	}
	got, err := f.st.Notifications(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.SMTPPassword != "pw" || got.WebhookAuthHeader != "Bearer x" || got.NtfyToken != "" || got.SMTPPort != 25 {
		t.Errorf("stored = %+v", got)
	}
	f.call(admin, "PUT", path, `{"webhookUrl":"file:///etc/passwd"}`, http.StatusBadRequest)
}
