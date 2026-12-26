package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	htmltemplate "html/template"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// recipients are the addresses an event is mailed to.
func (s *Service) recipients(ctx context.Context, cfg store.Notifications, e Event) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	add := func(address string) {
		a, err := mail.ParseAddress(address)
		if err != nil {
			return
		}
		if key := strings.ToLower(a.Address); !seen[key] {
			seen[key] = true
			out = append(out, a.Address)
		}
	}
	if e.Audience != AudienceManagers {
		if cfg.EmailToUsers && e.User != nil {
			add(e.User.Email)
		}
		return out, nil
	}
	if cfg.EmailToManagers {
		want := model.PermManageLibrary
		if strings.HasPrefix(e.Type, "request.") {
			want = model.PermManageRequests
		}
		users, err := s.st.ListUsers(ctx)
		if err != nil {
			return nil, err
		}
		for _, u := range users {
			if u.Permissions.Has(want) {
				add(u.Email)
			}
		}
	}
	for _, address := range cfg.EmailExtraRecipients {
		add(address)
	}
	return out, nil
}

func (s *Service) sendEmail(ctx context.Context, cfg store.Notifications, e Event, testTo string) error {
	var to []string
	if testTo != "" {
		a, err := mail.ParseAddress(testTo)
		if err != nil {
			return fmt.Errorf("invalid recipient %q", testTo)
		}
		to = []string{a.Address}
	} else {
		var err error
		if to, err = s.recipients(ctx, cfg, e); err != nil || len(to) == 0 {
			return err
		}
	}
	from, err := mail.ParseAddress(cfg.EmailFrom)
	if err != nil {
		return errors.New("emailFrom is not a valid address")
	}
	from.Name = oneLine(cfg.EmailFromName)
	message, err := buildMessage(*from, to, e)
	if err != nil {
		return err
	}
	rejected, err := deliverSMTP(ctx, cfg, from.Address, to, message)
	if rejected > 0 && err == nil {
		s.logger.Warn("mail server rejected recipients", "agent", AgentEmail, "event", e.Type, "rejected", rejected)
	}
	return err
}

var htmlBody = htmltemplate.Must(htmltemplate.New("email").Parse(`<!doctype html>
<html><body style="margin:0;padding:24px;background:#111827;font-family:-apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:#e5e7eb">
<div style="max-width:520px;margin:0 auto;background:#1f2937;border-radius:12px;padding:24px">
<h1 style="margin:0 0 12px;font-size:20px;color:#ffffff">{{.Title}}</h1>
{{with .Message}}<p style="margin:0 0 16px;line-height:1.5">{{.}}</p>{{end}}
{{with .Book}}{{if .CoverURL}}<p style="margin:0 0 16px"><a href="{{.CoverURL}}"><img src="{{.CoverURL}}" alt="Cover of {{.Title}}" width="120" style="border-radius:8px"></a></p>{{end}}{{end}}
{{with .URL}}<p style="margin:0"><a href="{{.}}" style="display:inline-block;background:#4f46e5;color:#ffffff;text-decoration:none;padding:10px 18px;border-radius:8px;font-weight:600">Open Bookarr</a></p>{{end}}
</div></body></html>
`))

// buildMessage renders e as a multipart/alternative mail.
func buildMessage(from mail.Address, to []string, e Event) ([]byte, error) {
	text := e.Title + "\n"
	if e.Message != "" {
		text += "\n" + e.Message + "\n"
	}
	if e.URL != "" {
		text += "\n" + e.URL + "\n"
	}
	var html bytes.Buffer
	if err := htmlBody.Execute(&html, e); err != nil {
		return nil, err
	}

	var body bytes.Buffer
	parts := multipart.NewWriter(&body)
	for _, p := range []struct {
		contentType string
		content     string
	}{{"text/plain", text}, {"text/html", html.String()}} {
		w, err := parts.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {p.contentType + "; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, err
		}
		qp := quotedprintable.NewWriter(w)
		if _, err := io.WriteString(qp, p.content); err != nil {
			return nil, err
		}
		if err := qp.Close(); err != nil {
			return nil, err
		}
	}
	if err := parts.Close(); err != nil {
		return nil, err
	}

	// Several recipients are not shown each other's addresses.
	toHeader := "undisclosed-recipients:;"
	if len(to) == 1 {
		toHeader = (&mail.Address{Address: to[0]}).String()
	}
	_, domain, _ := strings.Cut(from.Address, "@")
	var out bytes.Buffer
	for _, h := range [][2]string{
		{"Date", e.Time.Format(time.RFC1123Z)},
		{"Message-ID", "<" + rand.Text() + "@" + domain + ">"},
		{"From", from.String()},
		{"To", toHeader},
		{"Subject", mime.QEncoding.Encode("utf-8", oneLine(e.Title))},
		{"Auto-Submitted", "auto-generated"},
		{"MIME-Version", "1.0"},
		{"Content-Type", `multipart/alternative; boundary="` + parts.Boundary() + `"`},
	} {
		out.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	out.WriteString("\r\n")
	out.Write(body.Bytes())
	return out.Bytes(), nil
}

// plainAuth is AUTH PLAIN over a connection the settings chose not to encrypt,
// which smtp.PlainAuth refuses.
type plainAuth struct{ username, password string }

func (a plainAuth) Start(*smtp.ServerInfo) (string, []byte, error) {
	return "PLAIN", []byte("\x00" + a.username + "\x00" + a.password), nil
}

func (a plainAuth) Next(_ []byte, more bool) ([]byte, error) {
	if more {
		return nil, errors.New("unexpected server challenge")
	}
	return nil, nil
}

// deliverSMTP sends message in one transaction. Recipients the server refuses
// are counted and skipped unless it refuses them all.
func deliverSMTP(ctx context.Context, cfg store.Notifications, from string, to []string, message []byte) (rejected int, err error) {
	address := net.JoinHostPort(cfg.SMTPHost, strconv.Itoa(cfg.SMTPPort))
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return 0, fmt.Errorf("connecting to %s: %w", address, err)
	}
	defer conn.Close()
	// net/smtp knows nothing of contexts: closing the socket ends it.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	tlsConfig := &tls.Config{ServerName: cfg.SMTPHost, MinVersion: tls.VersionTLS12}
	if cfg.SMTPSecurity == "tls" {
		secured := tls.Client(conn, tlsConfig)
		if err := secured.HandshakeContext(ctx); err != nil {
			return 0, fmt.Errorf("TLS handshake with %s: %w", address, err)
		}
		conn = secured
	}
	c, err := smtp.NewClient(conn, cfg.SMTPHost)
	if err != nil {
		return 0, fmt.Errorf("SMTP greeting from %s: %w", address, err)
	}
	defer c.Close()
	if cfg.SMTPSecurity == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return 0, errors.New("the mail server does not offer STARTTLS")
		}
		if err := c.StartTLS(tlsConfig); err != nil {
			return 0, fmt.Errorf("STARTTLS: %w", err)
		}
	}
	if cfg.SMTPUsername != "" {
		var auth smtp.Auth = smtp.PlainAuth("", cfg.SMTPUsername, cfg.SMTPPassword, cfg.SMTPHost)
		if cfg.SMTPSecurity == "none" {
			auth = plainAuth{cfg.SMTPUsername, cfg.SMTPPassword}
		}
		if err := c.Auth(auth); err != nil {
			return 0, fmt.Errorf("SMTP authentication: %w", err)
		}
	}
	if err := c.Mail(from); err != nil {
		return 0, fmt.Errorf("sender refused: %w", err)
	}
	var refusals []error
	for _, address := range to {
		if err := c.Rcpt(address); err != nil {
			refusals = append(refusals, err)
		}
	}
	if len(refusals) == len(to) {
		return len(refusals), fmt.Errorf("recipient refused: %w", errors.Join(slices.Compact(refusals)...))
	}
	w, err := c.Data()
	if err != nil {
		return 0, fmt.Errorf("SMTP DATA: %w", err)
	}
	if _, err := w.Write(message); err != nil {
		return 0, fmt.Errorf("sending message: %w", err)
	}
	if err := w.Close(); err != nil {
		return 0, fmt.Errorf("message refused: %w", err)
	}
	// The message is accepted: a failing QUIT must not send it again.
	_ = c.Quit()
	return len(refusals), nil
}
