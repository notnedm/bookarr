package store

import (
	"context"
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
