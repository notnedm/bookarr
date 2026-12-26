// Package notify delivers Bookarr events to the external notification agents:
// email, webhook and ntfy (ARCHITECTURE §18.2).
package notify

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// Event types. Test is only sent by Service.Test.
const (
	RequestPending      = store.EventRequestPending
	RequestApproved     = store.EventRequestApproved
	RequestDeclined     = store.EventRequestDeclined
	MediaAvailable      = store.EventMediaAvailable
	DownloadFailed      = store.EventDownloadFailed
	ImportBlocked       = store.EventImportBlocked
	ConversionCompleted = store.EventConversionCompleted
	ConversionFailed    = store.EventConversionFailed
	WatchlistAvailable  = store.EventWatchlistAvailable
	Test                = "test"
)

// Agent names.
const (
	AgentEmail   = "email"
	AgentWebhook = "webhook"
	AgentNtfy    = "ntfy"
)

// Audience says whom an event concerns.
type Audience string

const (
	AudienceUser     Audience = "user"     // the subject user
	AudienceManagers Audience = "managers" // whoever manages requests or the library
)

// Book is the book an event is about.
type Book struct {
	ForeignID string          `json:"foreignId"`
	Title     string          `json:"title"`
	Authors   []string        `json:"authors"`
	CoverURL  string          `json:"coverUrl"`
	MediaType model.MediaType `json:"mediaType"`
}

// User is the subject user of an event.
type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
}

// Event is one thing worth telling somebody. Emitters may leave Book, the
// details of User and URL empty: they are filled in before delivery from
// MediaID (or BookID and MediaType), User.ID and Path.
type Event struct {
	Type     string
	Title    string
	Message  string
	URL      string // absolute
	Book     *Book
	User     *User
	Audience Audience
	Time     time.Time

	MediaID   int64
	BookID    int64
	MediaType model.MediaType
	// Path is the SPA path the event links to; "" means the book's page.
	Path string
}

// Sender accepts events for delivery.
type Sender interface {
	Send(ctx context.Context, e Event)
}

// Emit sends e unless s is nil.
func Emit(ctx context.Context, s Sender, e Event) {
	if s != nil {
		s.Send(ctx, e)
	}
}

const (
	queueSize   = 256
	workers     = 2
	sendTimeout = 15 * time.Second
	retryDelay  = 30 * time.Second
)

// job is one queued delivery. agent is "" for a new event, which goes to every
// agent that wants it, and names the agent being retried otherwise.
type job struct {
	event Event
	agent string
}

// Service delivers events asynchronously.
type Service struct {
	st     *store.Store
	hc     *http.Client
	logger *slog.Logger

	queue      chan job
	quit       chan struct{}
	quitOnce   sync.Once
	wg         sync.WaitGroup
	ctx        context.Context // ends deliveries that outlast Stop
	cancel     context.CancelFunc
	retryDelay time.Duration
}

// New returns a service. Events queue up until Start.
func New(st *store.Store, hc *http.Client, logger *slog.Logger) *Service {
	client := *hc
	// A redirected POST would turn into a GET and look delivered.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	s := &Service{
		st: st, hc: &client, logger: logger,
		queue: make(chan job, queueSize), quit: make(chan struct{}), retryDelay: retryDelay,
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	return s
}

// Start launches the delivery workers.
func (s *Service) Start() {
	for range workers {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.work()
		}()
	}
}

// Stop delivers what is queued, giving up after wait. Pending retries are
// dropped.
func (s *Service) Stop(wait time.Duration) {
	s.quitOnce.Do(func() { close(s.quit) })
	timer := time.AfterFunc(wait, s.cancel)
	defer timer.Stop()
	s.wg.Wait()
}

// Send queues e without blocking; it is dropped when the queue is full. A nil
// service discards everything.
func (s *Service) Send(_ context.Context, e Event) {
	if s == nil {
		return
	}
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	s.enqueue(job{event: e})
}

func (s *Service) enqueue(j job) {
	select {
	case s.queue <- j:
	default:
		s.logger.Warn("notification queue full, dropping", "event", j.event.Type, "agent", j.agent)
	}
}

func (s *Service) work() {
	for {
		select {
		case j := <-s.queue:
			s.deliver(j)
		case <-s.quit:
			for {
				select {
				case j := <-s.queue:
					s.deliver(j)
				default:
					return
				}
			}
		}
	}
}

func (s *Service) deliver(j job) {
	cfg, err := s.st.Notifications(s.ctx)
	if err != nil {
		s.logger.Warn("reading notification settings", "event", j.event.Type, "error", err)
		return
	}
	var agents []string
	for _, a := range [...]struct {
		name    string
		enabled bool
		events  []string
	}{
		{AgentEmail, cfg.EmailEnabled, cfg.EmailEvents},
		{AgentWebhook, cfg.WebhookEnabled, cfg.WebhookEvents},
		{AgentNtfy, cfg.NtfyEnabled, cfg.NtfyEvents},
	} {
		if a.enabled && (j.agent == "" || j.agent == a.name) && slices.Contains(a.events, j.event.Type) {
			agents = append(agents, a.name)
		}
	}
	if len(agents) == 0 {
		return
	}
	e := j.event
	if err := s.resolve(s.ctx, &e); err != nil {
		s.logger.Warn("preparing notification", "event", e.Type, "error", err)
		return
	}
	for _, agent := range agents {
		ctx, cancel := context.WithTimeout(s.ctx, sendTimeout)
		err := s.send(ctx, agent, cfg, e, "")
		cancel()
		if err == nil {
			continue
		}
		retry := j.agent == ""
		s.logger.Warn("notification failed", "agent", agent, "event", e.Type, "retry", retry, "error", err)
		if retry {
			next := job{event: e, agent: agent}
			time.AfterFunc(s.retryDelay, func() {
				select {
				case <-s.quit:
				default:
					s.enqueue(next)
				}
			})
		}
	}
}

// resolve fills in the book, the user and the link of e. Rows deleted meanwhile
// are left out.
func (s *Service) resolve(ctx context.Context, e *Event) error {
	if e.Book == nil {
		if e.MediaID != 0 {
			media, err := s.st.GetMedia(ctx, e.MediaID)
			switch {
			case err == nil:
				e.BookID, e.MediaType = media.BookID, media.MediaType
			case !errors.Is(err, store.ErrNotFound):
				return err
			}
		}
		if e.BookID != 0 {
			b, err := s.st.GetBook(ctx, e.BookID)
			switch {
			case err == nil:
				authors := make([]string, len(b.Authors))
				for i, a := range b.Authors {
					authors[i] = a.Name
				}
				e.Book = &Book{ForeignID: b.ForeignID, Title: b.Title, Authors: authors, CoverURL: b.CoverURL, MediaType: e.MediaType}
			case !errors.Is(err, store.ErrNotFound):
				return err
			}
		}
	}
	if e.User != nil && e.User.Username == "" {
		u, err := s.st.GetUser(ctx, e.User.ID)
		switch {
		case err == nil:
			e.User = &User{ID: u.ID, Username: u.Username, Email: u.Email}
		case !errors.Is(err, store.ErrNotFound):
			return err
		}
	}
	if e.URL != "" {
		return nil
	}
	path := e.Path
	if path == "" && e.Book != nil {
		path = "/book/" + strings.ReplaceAll(url.QueryEscape(e.Book.ForeignID), "+", "%20")
	}
	general, err := s.st.General(ctx)
	if err != nil {
		return err
	}
	if base := strings.TrimRight(general.ApplicationURL, "/"); base != "" {
		e.URL = base + path
	}
	return nil
}

// send delivers e through one agent. testTo overrides the email recipients.
func (s *Service) send(ctx context.Context, agent string, cfg store.Notifications, e Event, testTo string) (err error) {
	switch agent {
	case AgentEmail:
		err = s.sendEmail(ctx, cfg, e, testTo)
	case AgentWebhook:
		err = s.sendWebhook(ctx, cfg, e)
	case AgentNtfy:
		err = s.sendNtfy(ctx, cfg, e)
	default:
		return errors.New("unknown notification agent")
	}
	return scrub(err, cfg.SMTPPassword, cfg.WebhookAuthHeader, cfg.NtfyToken)
}

// scrub keeps secrets a server echoed back out of logs and API errors.
func scrub(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	for _, secret := range secrets {
		if secret != "" {
			msg = strings.ReplaceAll(msg, secret, "[redacted]")
		}
	}
	return errors.New(msg)
}

// Test sends a test event through agent with cfg, ignoring the enabled flag and
// event selection. The email goes to user's address, else to the first extra
// recipient.
func (s *Service) Test(ctx context.Context, agent string, cfg store.Notifications, user *store.User) error {
	title := "Bookarr test notification"
	e := Event{Type: Test, Title: title, Message: "Notifications from Bookarr are working.", Audience: AudienceUser, Time: time.Now(), Path: "/settings/notifications"}
	if user != nil && user.ID != 0 {
		e.User = &User{ID: user.ID, Username: user.Username, Email: user.Email}
	}
	if err := s.resolve(ctx, &e); err != nil {
		return err
	}
	to := ""
	if agent == AgentEmail {
		if user != nil {
			to = user.Email
		}
		if to == "" && len(cfg.EmailExtraRecipients) > 0 {
			to = cfg.EmailExtraRecipients[0]
		}
		if to == "" {
			return errors.New("no recipient: set an email address on your account or add an extra recipient")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	return s.send(ctx, agent, cfg, e, to)
}
