package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/notnedm/bookarr/internal/store"
)

// payload is the webhook body and the data of a webhook template.
type payload struct {
	Event     string    `json:"event"`
	Title     string    `json:"title"`
	Message   string    `json:"message"`
	URL       string    `json:"url"`
	Book      *Book     `json:"book"`
	User      *User     `json:"user"`
	Timestamp time.Time `json:"timestamp"`
}

// parseTemplate parses a webhook body template. Its "json" function encodes a
// value as JSON, quotes included.
func parseTemplate(text string) (*template.Template, error) {
	return template.New("webhook").Funcs(template.FuncMap{
		"json": func(v any) (string, error) {
			b, err := json.Marshal(v)
			return string(b), err
		},
	}).Parse(text)
}

func (s *Service) sendWebhook(ctx context.Context, cfg store.Notifications, e Event) error {
	p := payload{Event: e.Type, Title: e.Title, Message: e.Message, URL: e.URL, Book: e.Book, User: e.User, Timestamp: e.Time.UTC()}
	var body bytes.Buffer
	if strings.TrimSpace(cfg.WebhookTemplate) == "" {
		if err := json.NewEncoder(&body).Encode(p); err != nil {
			return err
		}
	} else {
		t, err := parseTemplate(cfg.WebhookTemplate)
		// Not every event has a book or a user; their fields render blank.
		if p.Book == nil {
			p.Book = &Book{}
		}
		if p.User == nil {
			p.User = &User{}
		}
		if err == nil {
			err = t.Execute(&body, p)
		}
		if err != nil {
			return fmt.Errorf("webhook template: %w", err)
		}
	}
	header := http.Header{"Content-Type": {"application/json"}}
	if cfg.WebhookAuthHeader != "" {
		header.Set("Authorization", cfg.WebhookAuthHeader)
	}
	return s.post(ctx, cfg.WebhookURL, header, body.Bytes())
}

func (s *Service) sendNtfy(ctx context.Context, cfg store.Notifications, e Event) error {
	tags := "books"
	switch e.Type {
	case DownloadFailed, ImportBlocked, ConversionFailed, RequestDeclined:
		tags = "warning"
	}
	header := http.Header{}
	// ntfy decodes RFC 2047 words, the only safe way to send non-ASCII headers.
	header.Set("Title", mime.BEncoding.Encode("utf-8", oneLine(e.Title)))
	header.Set("Priority", strconv.Itoa(cfg.NtfyPriority))
	header.Set("Tags", tags)
	if e.URL != "" {
		header.Set("Click", e.URL)
	}
	if cfg.NtfyToken != "" {
		header.Set("Authorization", "Bearer "+cfg.NtfyToken)
	}
	message := e.Message
	if message == "" {
		message = e.Title
	}
	return s.post(ctx, strings.TrimRight(cfg.NtfyURL, "/")+"/"+url.PathEscape(cfg.NtfyTopic), header, []byte(message))
}

// post expects a 2xx answer. Errors never carry the URL, which may hold a token.
func (s *Service) post(ctx context.Context, target string, header http.Header, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid URL")
	}
	req.Header = header
	res, err := s.hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("request to %s failed: %w", req.URL.Host, err)
	}
	defer res.Body.Close()
	detail, _ := io.ReadAll(io.LimitReader(res.Body, 200))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("%s answered %s %s", req.URL.Host, res.Status, oneLine(strings.ToValidUTF8(string(detail), "")))
	}
	// Drain what is left of a small reply so the connection is reused.
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	return nil
}

// oneLine flattens line breaks, which would end a header.
func oneLine(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(s))
}
