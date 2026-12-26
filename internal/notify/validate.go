package notify

import (
	"errors"
	"fmt"
	"io"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/store"
)

var ntfyTopic = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)

// Validate checks settings before they are saved or tested. Fields named in
// skip (those the environment fixes) are not the client's to correct.
func Validate(v store.Notifications, skip []string) error {
	var err error
	check := func(field string, ok bool, problem string) {
		if err == nil && !ok && !slices.Contains(skip, field) {
			err = errors.New(field + " " + problem)
		}
	}
	httpURL := func(raw string) bool {
		u, err := url.Parse(raw)
		return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
	}
	address := func(raw string) bool {
		_, err := mail.ParseAddress(raw)
		return err == nil
	}
	known := func(events []string) bool {
		return !slices.ContainsFunc(events, func(e string) bool { return !slices.Contains(store.NotificationEvents, e) })
	}

	check("smtpPort", v.SMTPPort >= 1 && v.SMTPPort <= 65535, "must be 1-65535")
	check("smtpSecurity", v.SMTPSecurity == "starttls" || v.SMTPSecurity == "tls" || v.SMTPSecurity == "none", "must be starttls, tls or none")
	check("smtpHost", !v.EmailEnabled || v.SMTPHost != "", "is required")
	check("emailFrom", (v.EmailFrom == "" && !v.EmailEnabled) || address(v.EmailFrom), "must be an email address")
	check("emailExtraRecipients", !slices.ContainsFunc(v.EmailExtraRecipients, func(a string) bool { return !address(a) }), "must only hold email addresses")
	check("webhookUrl", (v.WebhookURL == "" && !v.WebhookEnabled) || httpURL(v.WebhookURL), "must be an http(s) URL")
	check("webhookAuthHeader", !strings.ContainsAny(v.WebhookAuthHeader, "\r\n"), "must be a single line")
	check("ntfyUrl", (v.NtfyURL == "" && !v.NtfyEnabled) || httpURL(v.NtfyURL), "must be an http(s) URL")
	check("ntfyTopic", (v.NtfyTopic == "" && !v.NtfyEnabled) || ntfyTopic.MatchString(v.NtfyTopic), "must be 1-64 letters, digits, - or _")
	check("ntfyToken", !strings.ContainsAny(v.NtfyToken, "\r\n"), "must be a single line")
	check("ntfyPriority", v.NtfyPriority >= 1 && v.NtfyPriority <= 5, "must be 1-5")
	check("emailEvents", known(v.EmailEvents), "has an unknown event")
	check("webhookEvents", known(v.WebhookEvents), "has an unknown event")
	check("ntfyEvents", known(v.NtfyEvents), "has an unknown event")
	if err == nil && !slices.Contains(skip, "webhookTemplate") {
		if terr := checkTemplate(v.WebhookTemplate); terr != nil {
			err = fmt.Errorf("webhookTemplate is invalid: %w", terr)
		}
	}
	return err
}

// checkTemplate parses text and runs it over a complete sample event, which
// catches misspelt fields.
func checkTemplate(text string) error {
	t, err := parseTemplate(text)
	if err != nil || strings.TrimSpace(text) == "" {
		return err
	}
	return t.Execute(io.Discard, payload{
		Event: Test, Title: "Title", Message: "Message", URL: "https://example.com", Timestamp: time.Unix(0, 0),
		Book: &Book{Title: "Title", Authors: []string{"Author"}},
		User: &User{ID: 1, Username: "user"},
	})
}
