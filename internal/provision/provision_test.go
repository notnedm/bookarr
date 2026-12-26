package provision

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/notnedm/bookarr/internal/config"
	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestApply(t *testing.T) {
	ctx := context.Background()
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st := store.New(conn)
	apply := func(env *config.Env) {
		t.Helper()
		if err := Apply(ctx, st, env, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
			t.Fatal(err)
		}
	}
	folders := func() []store.RootFolder {
		t.Helper()
		rows, err := st.ListRootFolders(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	clients := func() []store.DownloadClient {
		t.Helper()
		rows, err := st.ListDownloadClients(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	mine := store.DownloadClient{Name: "mine", Kind: "transmission", Host: "other", Port: 9091, Enabled: true}
	if err := st.CreateDownloadClient(ctx, &mine); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(t.TempDir(), "media", "ebooks")
	env := &config.Env{
		RootFolders:     map[model.MediaType]string{model.MediaEbook: dir},
		DownloadClients: []store.DownloadClient{{Name: "Transmission", Kind: "transmission", Host: "transmission", Port: 9091, Label: "bookarr", Enabled: true, EnvKey: "TRANSMISSION"}},
	}
	apply(env)
	first := clients()[1]
	// The user may disable the client; a restart keeps that.
	first.Enabled = false
	if err := st.UpdateDownloadClient(ctx, &first); err != nil {
		t.Fatal(err)
	}
	env.DownloadClients[0].Port = 9999
	apply(env)
	apply(env)

	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("root folder not created: %v", err)
	}
	if rows := folders(); len(rows) != 1 || rows[0].ManagedBy != "env" || !rows[0].IsDefault {
		t.Fatalf("folders = %+v", rows)
	}
	if rows := clients(); len(rows) != 2 || rows[1].ID != first.ID || rows[1].Port != 9999 || rows[1].Enabled || rows[1].ManagedBy != "env" {
		t.Fatalf("clients = %+v", rows)
	}

	apply(&config.Env{})
	if rows := folders(); len(rows) != 1 || rows[0].ManagedBy != "" || !rows[0].IsDefault {
		t.Fatalf("folders after removal = %+v", rows)
	}
	if rows := clients(); len(rows) != 1 || rows[0].ID != mine.ID {
		t.Fatalf("clients after removal = %+v", rows)
	}
}

func TestApplyNamedClients(t *testing.T) {
	ctx := context.Background()
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st := store.New(conn)
	apply := func(want ...store.DownloadClient) map[string]store.DownloadClient {
		t.Helper()
		env := &config.Env{DownloadClients: want}
		if err := Apply(ctx, st, env, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
			t.Fatal(err)
		}
		rows, err := st.ListDownloadClients(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]store.DownloadClient{}
		for _, c := range rows {
			out[c.EnvKey] = c
		}
		if len(out) != len(rows) {
			t.Fatalf("duplicate keys: %+v", rows)
		}
		return out
	}
	sab := store.DownloadClient{Name: "SABnzbd", Kind: "sabnzbd", Host: "sab", Port: 8080, APIKey: "k", Label: "bookarr", Enabled: true, EnvKey: "SABNZBD"}
	trans := store.DownloadClient{Name: "Transmission", Kind: "transmission", Host: "transmission", Port: 9091, Label: "bookarr", Enabled: true, EnvKey: "TRANSMISSION"}

	first := apply(sab, trans)
	if len(first) != 2 || first["SABNZBD"].APIKey != "k" || first["TRANSMISSION"].Host != "transmission" {
		t.Fatalf("clients = %+v", first)
	}
	if again := apply(sab, trans); again["SABNZBD"] != first["SABNZBD"] || again["TRANSMISSION"] != first["TRANSMISSION"] {
		t.Fatalf("not idempotent: %+v", again)
	}
	sab.Name = "Usenet"
	if got := apply(sab, trans); got["SABNZBD"].Name != "Usenet" || got["SABNZBD"].ID != first["SABNZBD"].ID {
		t.Fatalf("rename: %+v", got)
	}
	if got := apply(trans); len(got) != 1 || got["TRANSMISSION"].ID != first["TRANSMISSION"].ID {
		t.Fatalf("removal: %+v", got)
	}
}
