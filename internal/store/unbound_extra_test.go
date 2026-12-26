package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

func TestFinishedShelfPeriodIsHalfOpen(t *testing.T) {
	st, ctx := newStore(t), context.Background()
	u := &User{PlexID: 1}
	must(t, st.CreateUser(ctx, u))
	// A zone ahead of UTC: its new year starts on 31 December in UTC.
	zone := time.FixedZone("UTC+10", 10*60*60)
	from := time.Date(2025, 1, 1, 0, 0, 0, 0, zone)
	to := from.AddDate(1, 0, 0)
	for id, at := range map[string]time.Time{
		"ol:before": from.Add(-time.Second), "ol:first": from,
		"ol:last": to.Add(-time.Second), "ol:after": to,
	} {
		must(t, st.UpsertShelfBook(ctx, &ShelfBook{
			UserID: u.ID, ForeignID: id, Title: id,
			ShelfEntry: model.ShelfEntry{Status: model.ShelfFinished, FinishedAt: &at},
		}))
	}
	rows, err := st.FinishedShelf(ctx, u.ID, from, to)
	must(t, err)
	if len(rows) != 2 || rows[0].ForeignID != "ol:first" || rows[1].ForeignID != "ol:last" {
		t.Fatalf("rows = %+v", rows)
	}
	perUser, err := st.FinishedPerUser(ctx, from, to)
	must(t, err)
	if perUser[u.ID] != 2 {
		t.Errorf("per user = %v", perUser)
	}
}

func TestUnboundYears(t *testing.T) {
	st, ctx := newStore(t), context.Background()
	u := &User{PlexID: 1}
	must(t, st.CreateUser(ctx, u))
	zone := time.FixedZone("UTC+10", 10*60*60)
	years, err := st.UnboundYears(ctx, u.ID, zone)
	must(t, err)
	if len(years) != 0 {
		t.Fatalf("empty = %v", years)
	}
	add := func(id string, status model.ShelfStatus, at time.Time) {
		t.Helper()
		must(t, st.UpsertShelfBook(ctx, &ShelfBook{
			UserID: u.ID, ForeignID: id, Title: id,
			ShelfEntry: model.ShelfEntry{Status: status, FinishedAt: &at},
		}))
	}
	// 31 December 2024 UTC is already 2025 in this zone.
	add("a", model.ShelfFinished, time.Date(2024, 12, 31, 20, 0, 0, 0, time.UTC))
	add("b", model.ShelfFinished, time.Date(2022, 6, 1, 0, 0, 0, 0, time.UTC))
	add("c", model.ShelfWant, time.Date(2020, 6, 1, 0, 0, 0, 0, time.UTC))
	_, err = st.DB.ExecContext(ctx, `INSERT INTO download_events(user_id, media_type, created_at) VALUES(?, 'ebook', '2023-03-01T00:00:00Z')`, u.ID)
	must(t, err)
	years, err = st.UnboundYears(ctx, u.ID, zone)
	must(t, err)
	if !slices.Equal(years, []int{2025, 2023, 2022}) {
		t.Fatalf("years = %v", years)
	}
}
