package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/model"
)

func TestListeningProgress(t *testing.T) {
	ctx := context.Background()
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	st := New(conn)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	u := User{PlexID: 1}
	must(st.CreateUser(ctx, &u))
	var media []BookMedia
	for _, title := range []string{"Older", "Newer", "Done"} {
		b := Book{ForeignID: "ol:" + title, Title: title}
		must(st.UpsertBook(ctx, &b))
		m := BookMedia{BookID: b.ID, MediaType: model.MediaAudiobook, Status: MediaAvailable}
		must(st.CreateMedia(ctx, &m))
		media = append(media, m)
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	save := func(m int, position float64, finished bool, when time.Time) ListeningProgress {
		t.Helper()
		p := ListeningProgress{UserID: u.ID, MediaID: media[m].ID, Position: position, Finished: finished, UpdatedAt: when}
		must(st.SaveListeningProgress(ctx, &p))
		return p
	}

	if _, err := st.GetListeningProgress(ctx, u.ID, media[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unstarted: %v", err)
	}
	save(0, 10, false, at)
	save(1, 20, false, at.Add(time.Hour))
	save(2, 30, true, at.Add(2*time.Hour))

	// A write from before the stored one loses and reports what is stored.
	if p := save(1, 5, false, at); p.Position != 20 || !p.UpdatedAt.Equal(at.Add(time.Hour)) {
		t.Errorf("stale write = %+v", p)
	}
	if p := save(0, 15, false, at.Add(time.Minute)); p.Position != 15 {
		t.Errorf("newer write = %+v", p)
	}

	list, err := st.ListInProgress(ctx, u.ID, 10)
	must(err)
	if len(list) != 2 || list[0].Book.Title != "Newer" || list[1].Book.Title != "Older" || list[1].Position != 15 {
		t.Fatalf("in progress = %+v", list)
	}
}
