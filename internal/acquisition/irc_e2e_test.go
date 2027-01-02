package acquisition

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/irc"
	"github.com/notnedm/bookarr/internal/irc/irctest"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// readingImporter records the files of each imported folder while they exist.
type readingImporter struct {
	importer
	files map[string]string
}

func (i *readingImporter) ImportDownload(_ context.Context, _ int64, path string) (int, error) {
	err := filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		i.files[filepath.Base(p)] = string(b)
		return err
	})
	return len(i.files), err
}

// A bot's queue notice reaches the download row as a message, not an error.
func TestIRCQueueMessage(t *testing.T) {
	f := newFixture(t)
	const file = "Andy Weir - Project Hail Mary.epub"
	srv := irctest.Start(t, irctest.Config{Files: []irctest.File{{Bot: "Shelf", Name: file, Behavior: irctest.Silent, Notice: "position 3"}}})
	m := irc.NewManager(slog.New(slog.DiscardHandler), "test")
	t.Cleanup(m.Close)
	m.SearchSettle = 0
	f.s.IRC = m
	src := srv.Source()
	source := f.indexer(store.Indexer{Name: "books", Kind: "irc", Categories: []int{7000}, IRC: &src})
	f.client(store.DownloadClient{Name: "IRC", Kind: "irc", DownloadDir: t.TempDir(), Enabled: true})

	ctx, cancel := context.WithTimeout(f.ctx, 30*time.Second)
	defer cancel()
	releases, err := f.s.Search(ctx, f.media.ID, nil)
	f.must(err)
	if len(releases) != 1 {
		t.Fatalf("releases = %+v", releases)
	}
	id, err := f.s.GrabCached(ctx, f.media.ID, source.ID, releases[0].GUID)
	f.must(err)
	for f.download(id).Message != "position 3" {
		if ctx.Err() != nil {
			t.Fatalf("download = %+v", f.download(id))
		}
		f.must(f.s.PollQueue(ctx))
		time.Sleep(50 * time.Millisecond)
	}
	if d := f.download(id); d.Error != "" || d.Status != model.DownloadQueued {
		t.Errorf("download = %+v", d)
	}
}

// TestIRCEndToEnd searches a channel, grabs the result and imports the file the
// bot sends, through the real IRC manager and a fake network.
func TestIRCEndToEnd(t *testing.T) {
	f := newFixture(t)
	importer := &readingImporter{files: map[string]string{}}
	f.s.lib = importer
	const file = "Andy Weir - Project Hail Mary.epub"
	srv := irctest.Start(t, irctest.Config{Files: []irctest.File{{Bot: "Shelf", Name: file, Data: []byte("epub bytes")}}})
	m := irc.NewManager(slog.New(slog.DiscardHandler), "test")
	t.Cleanup(m.Close)
	m.SearchSettle = 0
	f.s.IRC = m

	src := srv.Source()
	source := f.indexer(store.Indexer{Name: "books", Kind: "irc", Priority: 1, Categories: []int{7000, 7020}, IRC: &src})
	dir := t.TempDir()
	f.client(store.DownloadClient{Name: "IRC", Kind: "irc", DownloadDir: dir, Enabled: true, RemoveOnImport: true})

	ctx, cancel := context.WithTimeout(f.ctx, 30*time.Second)
	defer cancel()
	releases, err := f.s.Search(ctx, f.media.ID, nil)
	f.must(err)
	var guid string
	for _, r := range releases {
		if r.Bot == "Shelf" && r.Title == file {
			if !r.Accepted {
				t.Fatalf("release rejected: %q", r.Rejections)
			}
			guid = r.GUID
		}
	}
	if guid == "" {
		t.Fatalf("no release from the bot in %+v", releases)
	}

	id, err := f.s.GrabCached(ctx, f.media.ID, source.ID, guid)
	f.must(err)
	for f.download(id).Status != model.DownloadImported {
		if ctx.Err() != nil {
			t.Fatalf("download = %+v", f.download(id))
		}
		f.must(f.s.PollQueue(ctx))
		time.Sleep(50 * time.Millisecond)
	}
	if got := importer.files[file]; got != "epub bytes" {
		t.Errorf("imported %q", importer.files)
	}
	// Remove on import deleted the item folder.
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("download folder holds %v (%v)", entries, err)
	}
}
