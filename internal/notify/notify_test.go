package notify

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func newService(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	conn, err := db.Open(filepath.Join(t.TempDir(), "bookarr.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st := store.New(conn)
	return New(st, &http.Client{}, slog.New(slog.DiscardHandler)), st
}

type sent struct {
	path   string
	header http.Header
	body   string
}

func capture(t *testing.T, status func(n int) int) (*httptest.Server, chan sent) {
	t.Helper()
	got := make(chan sent, 16)
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		n++
		code := status(n)
		mu.Unlock()
		w.WriteHeader(code)
		got <- sent{r.URL.Path, r.Header, string(body)}
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func ok(int) int { return http.StatusNoContent }

func receive[T any](t *testing.T, c chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("nothing delivered")
		panic("unreachable")
	}
}

func TestWebhook(t *testing.T) {
	s, _ := newService(t)
	srv, got := capture(t, ok)
	cfg := store.Notifications{WebhookURL: srv.URL + "/hook", WebhookAuthHeader: "Basic abc"}
	e := Event{Type: MediaAvailable, Title: `"Dune" is ready`, Book: &Book{ForeignID: "ol:1", Title: "Dune"}, Time: time.Unix(0, 0)}

	if err := s.send(t.Context(), AgentWebhook, cfg, e, ""); err != nil {
		t.Fatal(err)
	}
	r := receive(t, got)
	var body map[string]any
	if err := json.Unmarshal([]byte(r.body), &body); err != nil {
		t.Fatal(err)
	}
	if body["event"] != MediaAvailable || body["title"] != e.Title || body["timestamp"] != "1970-01-01T00:00:00Z" ||
		body["book"].(map[string]any)["foreignId"] != "ol:1" || body["user"] != nil {
		t.Errorf("body = %s", r.body)
	}
	if r.header.Get("Authorization") != "Basic abc" || r.header.Get("Content-Type") != "application/json" {
		t.Errorf("header = %v", r.header)
	}

	cfg.WebhookTemplate, cfg.WebhookAuthHeader = `{"content":{{json .Title}},"book":{{json .Book.Title}}}`, ""
	if err := s.send(t.Context(), AgentWebhook, cfg, e, ""); err != nil {
		t.Fatal(err)
	}
	r = receive(t, got)
	if want := `{"content":"\"Dune\" is ready","book":"Dune"}`; r.body != want || r.header.Get("Authorization") != "" {
		t.Errorf("body = %s, header = %v", r.body, r.header)
	}
}

func TestWebhookErrorsHideSecrets(t *testing.T) {
	s, _ := newService(t)
	srv := httptest.NewServer(http.RedirectHandler("/elsewhere", http.StatusFound))
	defer srv.Close()
	err := s.send(t.Context(), AgentWebhook, store.Notifications{WebhookURL: srv.URL + "/token-in-path"}, Event{}, "")
	if err == nil || strings.Contains(err.Error(), "token-in-path") {
		t.Errorf("redirect: err = %v", err)
	}
}

func TestNtfy(t *testing.T) {
	s, _ := newService(t)
	srv, got := capture(t, ok)
	cfg := store.Notifications{NtfyURL: srv.URL + "/", NtfyTopic: "books", NtfyToken: "tk_secret", NtfyPriority: 4}
	e := Event{Type: DownloadFailed, Title: "Fehlgeschlagen: Ünd\r\nX: y", Message: "no seeders", URL: "https://b.example/activity"}
	if err := s.send(t.Context(), AgentNtfy, cfg, e, ""); err != nil {
		t.Fatal(err)
	}
	r := receive(t, got)
	title, err := new(mime.WordDecoder).DecodeHeader(r.header.Get("Title"))
	if err != nil || title != "Fehlgeschlagen: Ünd X: y" {
		t.Errorf("title = %q, %v", title, err)
	}
	if r.path != "/books" || r.body != "no seeders" || r.header.Get("Priority") != "4" || r.header.Get("Tags") != "warning" ||
		r.header.Get("Click") != e.URL || r.header.Get("Authorization") != "Bearer tk_secret" {
		t.Errorf("request = %+v", r)
	}
}

// TestDelivery covers the queue: filtering by agent and event, resolving the
// book, user and link, and the single retry.
func TestDelivery(t *testing.T) {
	ctx := context.Background()
	s, st := newService(t)
	s.retryDelay = 10 * time.Millisecond
	hook, hooks := capture(t, func(n int) int {
		if n == 1 {
			return http.StatusBadGateway
		}
		return http.StatusOK
	})
	ntfy, pushes := capture(t, ok)

	user := &store.User{AuthProvider: store.ProviderLocal, Username: "ann", Email: "ann@example.com"}
	if err := st.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	book := store.Book{ForeignID: "ol:OL 1", Title: "Dune"}
	if err := st.UpsertBook(ctx, &book); err != nil {
		t.Fatal(err)
	}
	general, _ := st.General(ctx)
	general.ApplicationURL = "https://b.example/base/"
	if err := st.SetGeneral(ctx, general); err != nil {
		t.Fatal(err)
	}
	cfg, err := st.Notifications(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.WebhookEnabled, cfg.WebhookURL = true, hook.URL
	cfg.NtfyEnabled, cfg.NtfyURL, cfg.NtfyTopic = true, ntfy.URL, "t"
	cfg.NtfyEvents = []string{ImportBlocked}
	if err := st.SetNotifications(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	s.Start()
	defer s.Stop(time.Second)
	s.Send(ctx, Event{Type: MediaAvailable, Title: "ready", BookID: book.ID, MediaType: model.MediaEbook, User: &User{ID: user.ID}})

	first, second := receive(t, hooks), receive(t, hooks)
	if first.body != second.body {
		t.Errorf("retry differs: %s / %s", first.body, second.body)
	}
	var p payload
	if err := json.Unmarshal([]byte(second.body), &p); err != nil {
		t.Fatal(err)
	}
	if p.URL != "https://b.example/base/book/ol%3AOL%201" || p.User.Username != "ann" || p.Book.Title != "Dune" || p.Book.MediaType != model.MediaEbook {
		t.Errorf("payload = %s", second.body)
	}
	s.Send(ctx, Event{Type: ImportBlocked, Title: "blocked"})
	if r := receive(t, pushes); r.header.Get("Title") != "blocked" {
		t.Errorf("ntfy got the unsubscribed event: %v", r.header)
	}
}

func TestRecipients(t *testing.T) {
	ctx := context.Background()
	s, st := newService(t)
	for _, u := range []store.User{
		{Username: "admin", Email: "admin@example.com", Permissions: model.PermAdmin},
		{Username: "requests", Email: "req@example.com", Permissions: model.PermManageRequests},
		{Username: "library", Email: "lib@example.com", Permissions: model.PermManageLibrary},
		{Username: "noemail", Permissions: model.PermManageLibrary},
		{Username: "plain", Email: "plain@example.com", Permissions: model.PermRequest},
	} {
		u.AuthProvider = store.ProviderLocal
		if err := st.CreateUser(ctx, &u); err != nil {
			t.Fatal(err)
		}
	}
	cfg := store.Notifications{EmailToManagers: true, EmailToUsers: true, EmailExtraRecipients: []string{"Ops <ops@example.com>", "ADMIN@example.com"}}
	subject := &User{ID: 5, Email: "plain@example.com"}
	for _, tc := range []struct {
		event    string
		audience Audience
		cfg      store.Notifications
		want     []string
	}{
		{RequestPending, AudienceManagers, cfg, []string{"admin@example.com", "req@example.com", "ops@example.com"}},
		{DownloadFailed, AudienceManagers, cfg, []string{"admin@example.com", "lib@example.com", "ops@example.com"}},
		{RequestApproved, AudienceUser, cfg, []string{"plain@example.com"}},
		{RequestApproved, AudienceUser, store.Notifications{EmailExtraRecipients: cfg.EmailExtraRecipients}, nil},
		{ImportBlocked, AudienceManagers, store.Notifications{}, nil},
	} {
		got, err := s.recipients(ctx, tc.cfg, Event{Type: tc.event, Audience: tc.audience, User: subject})
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, %v; want %v", tc.event, got, err, tc.want)
		}
	}
}

type smtpSession struct {
	commands []string
	data     string
}

// fakeSMTP accepts one session without STARTTLS.
func fakeSMTP(t *testing.T) (host string, port int, sessions chan smtpSession) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	sessions = make(chan smtpSession, 1)
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var session smtpSession
		defer func() { sessions <- session }()
		r := bufio.NewReader(conn)
		reply := func(line string) { io.WriteString(conn, line+"\r\n") }
		reply("220 fake")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			session.commands = append(session.commands, line)
			switch verb, _, _ := strings.Cut(line, " "); verb {
			case "EHLO":
				reply("250-fake\r\n250 AUTH PLAIN")
			case "AUTH":
				reply("235 ok")
			case "DATA":
				reply("354 go")
				var data strings.Builder
				for {
					l, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if l == ".\r\n" {
						break
					}
					data.WriteString(l)
				}
				session.data = data.String()
				reply("250 queued")
			case "QUIT":
				reply("221 bye")
				return
			default:
				reply("250 ok")
			}
		}
	}()
	addr := l.Addr().(*net.TCPAddr)
	return addr.IP.String(), addr.Port, sessions
}

func TestEmail(t *testing.T) {
	s, _ := newService(t)
	host, port, sessions := fakeSMTP(t)
	cfg := store.Notifications{
		SMTPHost: host, SMTPPort: port, SMTPSecurity: "none", SMTPUsername: "u", SMTPPassword: "p",
		EmailFrom: "books@example.com", EmailFromName: "Bücherei",
	}
	e := Event{
		Type: Test, Title: "Grüße\r\nBcc: evil@example.com", Message: "<b>hi</b>", URL: "https://b.example/", Time: time.Now(),
		Book: &Book{Title: "Dune", CoverURL: "https://covers.example/1.jpg"},
	}
	if err := s.send(t.Context(), AgentEmail, cfg, e, "ann@example.com"); err != nil {
		t.Fatal(err)
	}
	session := receive(t, sessions)
	auth := "AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00u\x00p"))
	for _, want := range []string{auth, "MAIL FROM:<books@example.com>", "RCPT TO:<ann@example.com>"} {
		if !slices.ContainsFunc(session.commands, func(c string) bool { return strings.HasPrefix(c, want) }) {
			t.Errorf("no %q in %q", want, session.commands)
		}
	}

	m, err := mail.ReadMessage(strings.NewReader(session.data))
	if err != nil {
		t.Fatal(err)
	}
	decode := new(mime.WordDecoder)
	subject, _ := decode.DecodeHeader(m.Header.Get("Subject"))
	from, err := m.Header.AddressList("From")
	if err != nil || from[0].Name != "Bücherei" || subject != "Grüße Bcc: evil@example.com" || m.Header.Get("Bcc") != "" {
		t.Errorf("headers = %v", m.Header)
	}
	if _, err := m.Header.Date(); err != nil || !strings.HasSuffix(m.Header.Get("Message-ID"), "@example.com>") {
		t.Errorf("headers = %v", m.Header)
	}
	mediaType, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" {
		t.Fatal(mediaType, err)
	}
	parts := multipart.NewReader(m.Body, params["boundary"])
	bodies := map[string]string{}
	for {
		p, err := parts.NextPart() // decodes quoted-printable
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p)
		kind, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
		bodies[kind] = string(b)
	}
	if !strings.Contains(bodies["text/plain"], "<b>hi</b>") || !strings.Contains(bodies["text/plain"], e.URL) {
		t.Errorf("text = %q", bodies["text/plain"])
	}
	if html := bodies["text/html"]; !strings.Contains(html, "&lt;b&gt;hi") || !strings.Contains(html, e.Book.CoverURL) || !strings.Contains(html, `href="https://b.example/"`) {
		t.Errorf("html = %q", html)
	}
}

func TestEmailRequiresSTARTTLS(t *testing.T) {
	s, _ := newService(t)
	host, port, sessions := fakeSMTP(t)
	cfg := store.Notifications{SMTPHost: host, SMTPPort: port, SMTPSecurity: "starttls", EmailFrom: "a@example.com"}
	if err := s.send(t.Context(), AgentEmail, cfg, Event{}, "b@example.com"); err == nil {
		t.Fatal("sent in the clear")
	}
	if c := receive(t, sessions).commands; slices.ContainsFunc(c, func(c string) bool { return strings.HasPrefix(c, "MAIL") }) {
		t.Errorf("commands = %q", c)
	}
}

func TestValidate(t *testing.T) {
	_, st := newService(t)
	valid, err := st.Notifications(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate(valid, nil); err != nil {
		t.Fatal(err)
	}
	for field, change := range map[string]func(*store.Notifications){
		"smtpPort":        func(v *store.Notifications) { v.SMTPPort = 65536 },
		"smtpSecurity":    func(v *store.Notifications) { v.SMTPSecurity = "ssl" },
		"webhookUrl":      func(v *store.Notifications) { v.WebhookURL = "ftp://x" },
		"webhookTemplate": func(v *store.Notifications) { v.WebhookTemplate = "{{.Titel}}" },
		"ntfyTopic":       func(v *store.Notifications) { v.NtfyEnabled = true },
		"ntfyEvents":      func(v *store.Notifications) { v.NtfyEvents = []string{"nope"} },
	} {
		v := valid
		change(&v)
		if err := Validate(v, nil); err == nil || !strings.HasPrefix(err.Error(), field) {
			t.Errorf("%s: err = %v", field, err)
		}
		if err := Validate(v, []string{field}); err != nil {
			t.Errorf("%s fixed by the environment: err = %v", field, err)
		}
	}
}

func TestWebhookTemplateWithoutBookOrUser(t *testing.T) {
	s, _ := newService(t)
	srv, got := capture(t, ok)
	cfg := store.Notifications{WebhookURL: srv.URL, WebhookTemplate: `{{.Title}}|{{.Book.Title}}|{{.User.Username}}`}
	if err := s.send(t.Context(), AgentWebhook, cfg, Event{Type: DownloadFailed, Title: "failed"}, ""); err != nil {
		t.Fatal(err)
	}
	if r := receive(t, got); r.body != "failed||" {
		t.Errorf("body = %q", r.body)
	}
}
