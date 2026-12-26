package store

import (
	"context"
	"slices"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
)

func TestDeleteFailedDownloadKeepsWiderPacks(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	var media []int64
	for _, id := range []string{"ol:OL1W", "ol:OL2W"} {
		b := &Book{ForeignID: id, Title: id}
		must(t, s.UpsertBook(ctx, b))
		m := &BookMedia{BookID: b.ID, MediaType: model.MediaEbook, Monitored: true, Status: MediaMissing}
		must(t, s.CreateMedia(ctx, m))
		media = append(media, m.ID)
	}
	failed := func(mediaIDs ...int64) int64 {
		d := &Download{MediaID: mediaIDs[0], Status: model.DownloadFailed}
		must(t, s.CreateDownload(ctx, d))
		must(t, s.SetDownloadMedia(ctx, d.ID, mediaIDs))
		return d.ID
	}
	left := func() (ids []int64) {
		all, err := s.ListDownloads(ctx)
		must(t, err)
		for _, d := range all {
			ids = append(ids, d.ID)
		}
		return ids
	}

	pack := failed(media[0], media[1])
	single := failed(media[0])
	must(t, s.DeleteDownload(ctx, failed(media[0])))
	if got := left(); !slices.Equal(got, []int64{pack}) {
		t.Fatalf("left %v after removing a single, want only the pack %d (not %d)", got, pack, single)
	}

	failed(media[1])
	must(t, s.DeleteDownload(ctx, failed(media[0], media[1])))
	if got := left(); len(got) != 0 {
		t.Fatalf("left %v after removing a pack covering all earlier attempts", got)
	}
}
