package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/notnedm/bookarr/internal/db"
)

func TestDownloadFileIDsSkipsRewrittenFiles(t *testing.T) {
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	s, ctx := New(conn), context.Background()
	for _, data := range []map[string]any{
		{"fileIds": []int64{1}}, // older import
		{"fileIds": []int64{1, 2, 3, 4}, "downloadId": 7},
		{"fileIds": []int64{2}, "downloadId": 8}, // upgrade over file 2
		{"fileIds": []int64{3}},                  // manual import over file 3
		{"fileIds": []int64{4}, "upload": true},  // upload over file 4
	} {
		event := "imported"
		if data["upload"] == true {
			event = "uploaded"
		}
		if err := s.AddHistory(ctx, &HistoryEvent{MediaID: 4, Event: event, Data: data}); err != nil {
			t.Fatal(err)
		}
	}
	for download, want := range map[int64][]int64{7: {1}, 8: {2}, 9: {}} {
		got, err := s.DownloadFileIDs(ctx, 4, download)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("download %d: %v, %v; want %v", download, got, err, want)
		}
	}
}

func TestBlocklistOnce(t *testing.T) {
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	s, ctx := New(conn), context.Background()
	if err := s.CreateDownload(ctx, &Download{GUID: "g", InfoURL: "https://idx.example/details/1"}); err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		entry BlocklistEntry
		added bool
	}{
		{BlocklistEntry{MediaID: 1, GUID: "g", SourceTitle: "A"}, true},
		{BlocklistEntry{MediaID: 1, GUID: "g", SourceTitle: "B"}, false},
		{BlocklistEntry{MediaID: 2, GUID: "g", SourceTitle: "A"}, true},
		{BlocklistEntry{MediaID: 1, SourceTitle: "a"}, false},
		{BlocklistEntry{MediaID: 1, SourceTitle: "C"}, true},
	} {
		added, err := s.AddBlocklistOnce(ctx, &tc.entry)
		if err != nil || added != tc.added {
			t.Fatalf("case %d: added %v, %v", i, added, err)
		}
		if added && tc.entry.GUID == "g" && tc.entry.InfoURL != "https://idx.example/details/1" {
			t.Errorf("case %d: info URL %q", i, tc.entry.InfoURL)
		}
	}
}
