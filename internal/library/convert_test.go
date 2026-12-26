package library

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/events"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// fakeConverter installs an ebook-convert script running body and configures
// the service to use it.
func (e *env) fakeConverter(body string) store.Conversion {
	e.t.Helper()
	if runtime.GOOS == "windows" {
		e.t.Skip("needs a POSIX shell")
	}
	path := filepath.Join(e.t.TempDir(), "ebook-convert")
	script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'ebook-convert (calibre 7.21.0)'; exit 0; fi\n" + body + "\n"
	e.must(os.WriteFile(path, []byte(script), 0o755))
	conv := store.Conversion{Enabled: true, EbookConvertPath: path, KindleFormat: "azw3"}
	e.must(e.st.SetConversion(e.ctx, conv))
	e.s.ConverterDataDir = e.t.TempDir()
	return conv
}

// ebook adds an ebook media holding one file per format.
func (e *env) ebook(title string, formats ...string) (bookID, mediaID int64, dir string) {
	e.t.Helper()
	bookID, mediaID = e.add(title, model.MediaEbook)
	dir = filepath.Join(e.ebooks, title)
	for _, format := range formats {
		path := e.write(filepath.Join(dir, title+"."+format), "content")
		e.must(e.st.UpsertFile(e.ctx, &store.MediaFile{MediaID: mediaID, Path: path, Size: 7, Format: format}))
	}
	return bookID, mediaID, dir
}

func (e *env) kindle(mediaID int64, conv store.Conversion) *model.KindleInfo {
	e.t.Helper()
	files, err := e.st.ListFiles(e.ctx, mediaID)
	e.must(err)
	return e.s.KindleInfo(mediaID, files, conv)
}

// startQueue runs the conversion workers until the test ends.
func (e *env) startQueue() {
	ctx, cancel := context.WithCancel(e.ctx)
	e.s.StartConversions(ctx)
	e.t.Cleanup(func() { cancel(); e.s.WaitConversions() })
}

// waitFor polls until done reports true.
func (e *env) waitFor(what string, done func() bool) {
	e.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			e.t.Fatal("timed out waiting for " + what)
		}
	}
}

// convert queues a conversion and waits for it to finish.
func (e *env) convert(mediaID int64, conv store.Conversion) *model.KindleInfo {
	e.t.Helper()
	_, err := e.s.EnqueueConversion(e.ctx, mediaID, 0)
	e.must(err)
	e.waitFor("the conversion", func() bool { return !e.kindle(mediaID, conv).Converting })
	return e.kindle(mediaID, conv)
}

// inbox collects and stores notifications like the API server does.
type inbox struct {
	mu  sync.Mutex
	got []string // "<user> <type>"
}

func (e *env) inbox() *inbox {
	in := &inbox{}
	e.s.Notify = func(ctx context.Context, userID int64, n model.NotificationDTO) {
		if err := e.st.CreateNotification(ctx, userID, &n); err != nil {
			e.t.Error(err)
		}
		in.mu.Lock()
		defer in.mu.Unlock()
		in.got = append(in.got, fmt.Sprintf("%d %s", userID, n.Type))
	}
	return in
}

func (in *inbox) sorted() []string {
	in.mu.Lock()
	defer in.mu.Unlock()
	return slices.Sorted(slices.Values(in.got))
}

func (e *env) user(plexID int64) int64 {
	e.t.Helper()
	u := &store.User{PlexID: plexID, Username: fmt.Sprint("user", plexID)}
	e.must(e.st.CreateUser(e.ctx, u))
	return u.ID
}

func TestConverterDetection(t *testing.T) {
	e := newEnv(t)
	conv := e.fakeConverter("")
	path, version, err := e.s.ConverterStatus(e.ctx, conv)
	if err != nil || path != conv.EbookConvertPath || version != "7.21.0" {
		t.Fatalf("status = %q %q %v", path, version, err)
	}
	if _, _, err := e.s.TestConverter(e.ctx, filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("a missing converter passed the test")
	}
}

func TestKindleInfo(t *testing.T) {
	e := newEnv(t)
	conv := e.fakeConverter("")
	disabled := conv
	disabled.Enabled = false
	for _, tc := range []struct {
		title                   string
		formats                 []string
		conv                    store.Conversion
		compatible, convertible bool
	}{
		{"epub", []string{"epub"}, conv, false, true},
		{"both", []string{"epub", "mobi"}, conv, true, false},
		{"pdf", []string{"pdf"}, conv, true, false},
		{"off", []string{"epub"}, disabled, false, false},
	} {
		_, mediaID, _ := e.ebook(tc.title, tc.formats...)
		info := e.kindle(mediaID, tc.conv)
		if info.Compatible != tc.compatible || info.Convertible != tc.convertible || info.Format != "azw3" {
			t.Errorf("%s: %+v", tc.title, info)
		}
	}
}

func TestConversion(t *testing.T) {
	e := newEnv(t)
	conv := e.fakeConverter(`echo '1% Converting input to HTML...'; echo 'InputFormatPlugin: EPUB'; echo '67% Creating'; printf converted > "$2"`)
	e.s.Events = events.New()
	in := e.inbox()
	userID := e.user(1)
	stream, cancel := e.s.Events.Subscribe(userID, 0)
	defer cancel()
	bookID, mediaID, dir := e.ebook("Dune", "epub")
	e.startQueue()

	_, err := e.s.EnqueueConversion(e.ctx, mediaID, userID)
	e.must(err)
	var seen []string
	var done model.ConversionDTO
	for done.ID == 0 {
		select {
		case ev := <-stream:
			dto := ev.Data.(model.ConversionDTO)
			seen = append(seen, fmt.Sprintf("%s %.2f", ev.Type, dto.Progress))
			if ev.Type == "conversion.completed" {
				done = dto
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("no completion after %v", seen)
		}
	}
	if !slices.Contains(seen, "conversion.progress 0.67") || done.Progress != 1 || done.FileID == 0 ||
		done.RequestedBy == nil || done.RequestedBy.ID != userID {
		t.Fatalf("events = %v, completed = %+v", seen, done)
	}
	e.waitFor("the notification", func() bool { return len(in.sorted()) == 1 })

	if info := e.kindle(mediaID, conv); !info.Compatible || info.Converting || info.Convertible || info.Error != "" {
		t.Fatalf("after conversion: %+v", info)
	}
	files, err := e.st.ListFiles(e.ctx, mediaID)
	e.must(err)
	want := filepath.Join(dir, "Dune.azw3")
	if len(files) != 2 || files[0].Path != want || files[0].ID != done.FileID || files[0].Size != int64(len("converted")) {
		t.Fatalf("files = %+v", files)
	}
	history, _, err := e.st.ListHistory(e.ctx, store.HistoryFilter{BookID: bookID, Event: "converted"})
	e.must(err)
	if len(history) != 1 || history[0].Data["source"] != "Dune.epub" || history[0].Data["format"] != "azw3" {
		t.Fatalf("history = %+v", history)
	}
	if _, err := e.s.EnqueueConversion(e.ctx, mediaID, 0); !errors.Is(err, ErrKindleCompatible) {
		t.Fatalf("second conversion: %v", err)
	}
	_, other, _ := e.ebook("Other", "fb2")
	if _, err := e.s.EnqueueConversion(e.ctx, other, 0); !errors.Is(err, ErrNoEPUB) {
		t.Fatalf("without epub: %v", err)
	}
}

func TestConversionFailure(t *testing.T) {
	e := newEnv(t)
	conv := e.fakeConverter(`echo partial > "$2"; echo "cannot parse $1" >&2; exit 1`)
	_, mediaID, dir := e.ebook("Dune", "epub")
	e.startQueue()

	info := e.convert(mediaID, conv)
	if !info.Convertible || !strings.Contains(info.Error, "cannot parse Dune.epub") || strings.Contains(info.Error, dir) {
		t.Fatalf("after failure: %+v", info)
	}
	entries, err := os.ReadDir(dir)
	e.must(err)
	if len(entries) != 1 {
		t.Fatalf("left behind: %v", entries)
	}
}

// A claimed job that cannot even be read must not stay running and block its
// media.
func TestConversionUnreadableJobFails(t *testing.T) {
	e := newEnv(t)
	e.fakeConverter(`printf converted > "$2"`)
	_, mediaID, _ := e.ebook("Dune", "epub")
	id, err := e.s.EnqueueConversion(e.ctx, mediaID, 0)
	e.must(err)
	_, err = e.st.DB.ExecContext(e.ctx, `UPDATE conversions SET created_at = 'garbage' WHERE id = ?`, id)
	e.must(err)
	e.startQueue()

	var status, message string
	e.waitFor("the job to fail", func() bool {
		e.must(e.st.DB.QueryRowContext(e.ctx, `SELECT status, error FROM conversions WHERE id = ?`, id).Scan(&status, &message))
		return status == string(model.ConversionFailed)
	})
	if message == "" {
		t.Fatal("no error recorded")
	}
	if _, err := e.s.EnqueueConversion(e.ctx, mediaID, 0); err != nil {
		t.Fatalf("media still blocked: %v", err)
	}
}

func TestConversionQueueOrderAndRestart(t *testing.T) {
	e := newEnv(t)
	order := filepath.Join(t.TempDir(), "order")
	conv := e.fakeConverter(`basename "$1" >> '` + order + `'; printf converted > "$2"`)
	_, first, _ := e.ebook("First", "epub")
	_, second, _ := e.ebook("Second", "epub")
	_, third, _ := e.ebook("Third", "epub")
	var ids []int64
	for _, mediaID := range []int64{first, second, third} {
		id, err := e.s.EnqueueConversion(e.ctx, mediaID, 0)
		e.must(err)
		ids = append(ids, id)
	}
	if _, err := e.s.EnqueueConversion(e.ctx, first, 0); !errors.Is(err, ErrConversionRunning) {
		t.Fatalf("duplicate: %v", err)
	}
	if info := e.kindle(third, conv); !info.Converting || info.ConversionID != ids[2] || info.QueuePosition != 3 {
		t.Fatalf("third: %+v", info)
	}
	e.must(e.s.CancelConversion(e.ctx, ids[1]))
	if info := e.kindle(third, conv); info.QueuePosition != 2 {
		t.Fatalf("after cancelling: %+v", info)
	}
	// A job the previous process was running starts over.
	claimed, err := e.st.ClaimConversionJob(e.ctx)
	e.must(err)
	if claimed != ids[0] {
		t.Fatalf("claimed %d, want %d", claimed, ids[0])
	}
	e.startQueue()
	e.waitFor("the queue", func() bool { return !e.kindle(third, conv).Converting })
	ran, err := os.ReadFile(order)
	e.must(err)
	if string(ran) != "First.epub\nThird.epub\n" {
		t.Fatalf("ran %q", ran)
	}
}

func TestAfterImport(t *testing.T) {
	e := newEnv(t)
	e.fakeConverter(`printf converted > "$2"`)
	in := e.inbox()
	first, second, plain := e.user(1), e.user(2), e.user(3)
	bookID, mediaID, _ := e.ebook("Dune", "epub")
	for _, r := range []struct {
		user   int64
		kindle bool
	}{{first, true}, {second, true}, {plain, false}} {
		q := store.Request{BookID: bookID, MediaType: model.MediaEbook, Status: model.RequestAvailable, RequestedBy: r.user}
		e.must(e.st.CreateRequest(e.ctx, &q))
		_, err := e.st.DB.ExecContext(e.ctx, `UPDATE requests SET kindle = ? WHERE id = ?`, r.kindle, q.ID)
		e.must(err)
	}

	e.s.AfterImport(e.ctx, mediaID)
	e.s.AfterImport(e.ctx, mediaID) // e.g. an upgrade: nothing new
	jobs, err := e.st.ListConversionJobs(e.ctx, 0, "", 10)
	e.must(err)
	if len(jobs) != 1 || jobs[0].RequestedBy != first {
		t.Fatalf("jobs = %+v", jobs)
	}
	e.startQueue()
	want := []string{
		fmt.Sprintf("%d conversion.completed", first), fmt.Sprintf("%d request.available", first),
		fmt.Sprintf("%d conversion.completed", second), fmt.Sprintf("%d request.available", second),
		fmt.Sprintf("%d request.available", plain),
	}
	slices.Sort(want)
	e.waitFor("notifications", func() bool { return len(in.sorted()) >= len(want) })
	if got := in.sorted(); !slices.Equal(got, want) {
		t.Fatalf("notifications = %v, want %v", got, want)
	}
}

func TestProgressWriter(t *testing.T) {
	var got []int
	w := &progressWriter{report: func(p int) { got = append(got, p) }}
	// Split anywhere; only a percentage starting a line counts.
	for _, chunk := range []string{"1", "% Converting\n34", "%\r100% done\n", "size 50% of\n1234%\n", "101%\n"} {
		w.Write([]byte(chunk))
	}
	if !slices.Equal(got, []int{1, 34, 100}) {
		t.Fatalf("progress = %v", got)
	}
}
