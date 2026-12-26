package api

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/events"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestNotificationsAreScopedToTheUser(t *testing.T) {
	ctx := context.Background()
	f := newCoreFixture(t)
	alice, aliceCookie := f.user(1, model.PermRequest)
	bob, bobCookie := f.user(2, model.PermRequest)
	f.srv.notify(ctx, alice.ID, model.NotificationDTO{Type: "request.approved", Title: "a"})
	f.srv.notify(ctx, bob.ID, model.NotificationDTO{Type: "request.approved", Title: "b"})
	f.srv.notify(ctx, 0, model.NotificationDTO{Type: "request.approved", Title: "nobody"})

	page := decodeBody[notificationPage](t, f.call(aliceCookie, "GET", "notifications", "", http.StatusOK))
	if page.Total != 1 || page.Unread != 1 || page.Results[0].Title != "a" {
		t.Fatalf("alice sees %+v", page)
	}
	// Another user's id is ignored.
	other := strconv.FormatInt(page.Results[0].ID, 10)
	f.call(bobCookie, "POST", "notifications/read", `{"ids":[`+other+`]}`, http.StatusNoContent)
	count := func() int {
		return decodeBody[map[string]int](t, f.call(aliceCookie, "GET", "notifications/unread-count", "", http.StatusOK))["count"]
	}
	if count() != 1 {
		t.Fatal("bob marked alice's notification read")
	}
	f.call(aliceCookie, "POST", "notifications/read", `{}`, http.StatusBadRequest)
	f.call(aliceCookie, "POST", "notifications/read", `{"all":true}`, http.StatusNoContent)
	if count() != 0 {
		t.Fatal("still unread")
	}
}

func TestConversionQueuePermissions(t *testing.T) {
	ctx := context.Background()
	f := newCoreFixture(t)
	_, admin := f.user(1, model.PermAdmin)
	alice, aliceCookie := f.user(2, model.PermDownload)
	_, bobCookie := f.user(3, model.PermDownload)

	var ids []int64
	for _, title := range []string{"one", "two"} {
		book := store.Book{ForeignID: "ol:" + title, Title: title}
		if err := f.st.UpsertBook(ctx, &book); err != nil {
			t.Fatal(err)
		}
		media := store.BookMedia{BookID: book.ID, MediaType: model.MediaEbook}
		if err := f.st.CreateMedia(ctx, &media); err != nil {
			t.Fatal(err)
		}
		job := store.ConversionJob{MediaID: media.ID, Format: "azw3", RequestedBy: alice.ID}
		if added, err := f.st.EnqueueConversionJob(ctx, &job); err != nil || !added {
			t.Fatal(added, err)
		}
		ids = append(ids, job.ID)
	}
	if _, err := f.st.ClaimConversionJob(ctx); err != nil {
		t.Fatal(err)
	}

	list := func(c *http.Cookie, query string) []model.ConversionDTO {
		return decodeBody[[]model.ConversionDTO](t, f.call(c, "GET", "conversions"+query, "", http.StatusOK))
	}
	got := list(aliceCookie, "")
	if len(got) != 2 || got[0].Status != model.ConversionRunning || got[1].QueuePosition != 1 ||
		got[0].RequestedBy == nil || got[0].RequestedBy.ID != alice.ID {
		t.Fatalf("own jobs = %+v", got)
	}
	if len(list(bobCookie, "")) != 0 || len(list(admin, "")) != 2 || len(list(admin, "?mine=1")) != 0 {
		t.Fatal("wrong scope")
	}

	running, queued := "conversions/"+strconv.FormatInt(ids[0], 10), "conversions/"+strconv.FormatInt(ids[1], 10)
	f.call(bobCookie, "DELETE", queued, "", http.StatusForbidden)
	f.call(aliceCookie, "DELETE", running, "", http.StatusConflict)
	f.call(aliceCookie, "DELETE", queued, "", http.StatusNoContent)
	f.call(aliceCookie, "DELETE", queued, "", http.StatusNotFound)
}

// A client that stops reading must not hold its handler: the write deadline has
// to reach the connection through the middleware.
func TestEventStreamDropsStalledClient(t *testing.T) {
	old := streamWriteTimeout
	streamWriteTimeout = 200 * time.Millisecond
	t.Cleanup(func() { streamWriteTimeout = old })
	f := newCoreFixture(t)
	f.srv.Events = events.New()
	user, cookie := f.user(1, model.PermRequest)
	returned := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(returned)
		f.handler.ServeHTTP(w, r)
	}))
	defer server.Close()

	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close() // before server.Close, which waits for the handler
	fmt.Fprintf(conn, "GET /api/v1/events HTTP/1.1\r\nHost: x\r\nCookie: %s\r\n\r\n", cookie)
	if _, err := bufio.NewReader(conn).ReadString('\n'); err != nil { // subscribed; read nothing more
		t.Fatal(err)
	}

	big := strings.Repeat("x", 1<<20)
	deadline := time.After(10 * time.Second)
	for {
		f.srv.publish(events.Event{Type: "notification", UserID: user.ID, Data: big})
		select {
		case <-returned:
			return
		case <-deadline:
			t.Fatal("the handler is still blocked on the stalled client")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// The stream must flush through the logging and recovery middleware and end
// when the server closes its streams.
func TestEventStream(t *testing.T) {
	f := newCoreFixture(t)
	f.srv.Events = events.New()
	user, cookie := f.user(1, model.PermRequest)
	server := httptest.NewServer(f.handler)
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatal(resp.Status, resp.Header)
	}
	lines := bufio.NewScanner(resp.Body)
	until := func(prefix string) string {
		t.Helper()
		for lines.Scan() {
			if strings.HasPrefix(lines.Text(), prefix) {
				return lines.Text()
			}
		}
		t.Fatalf("stream ended before %q: %v", prefix, lines.Err())
		return ""
	}
	until(": connected") // subscribed
	f.srv.notify(ctx, user.ID, model.NotificationDTO{Type: "request.approved", Title: "hello"})
	until("event: notification")
	if data := until("data: "); !strings.Contains(data, `"title":"hello"`) {
		t.Fatal(data)
	}
	f.srv.CloseStreams()
	for lines.Scan() {
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
}
