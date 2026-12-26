package store

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestEnvOverridesAreAppliedButNeverStored(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	must(t, s.SetGeneral(ctx, General{AppTitle: "Stored", Languages: []string{"fr"}, DefaultPermissions: 16}))
	must(t, s.SetEnv(map[string]map[string]string{
		"general": {"APPTITLE": "Env", "languages": "DE, en,de", "defaultpermissions": "64", "hideAvailable": "yes"},
	}))
	if got, want := s.EnvManaged("general"), []string{"appTitle", "defaultPermissions", "hideAvailable", "languages"}; !slices.Equal(got, want) {
		t.Fatalf("EnvManaged = %v", got)
	}
	if got := s.EnvManaged("plex"); got == nil || len(got) != 0 {
		t.Fatalf("EnvManaged(plex) = %#v", got)
	}

	g, err := s.General(ctx)
	must(t, err)
	if g.AppTitle != "Env" || !slices.Equal(g.Languages, []string{"de", "en"}) || g.DefaultPermissions != 64 || !g.HideAvailable {
		t.Fatalf("general = %+v", g)
	}
	g.Languages[0] = "xx" // must not reach the override
	g.ApplicationURL = "http://books.example"
	must(t, s.SetGeneral(ctx, g))
	if again, err := s.General(ctx); err != nil || again.Languages[0] != "de" {
		t.Fatalf("general = %+v, %v", again, err)
	}

	must(t, s.SetEnv(nil))
	g, err = s.General(ctx)
	must(t, err)
	if g.AppTitle != "Stored" || !slices.Equal(g.Languages, []string{"fr"}) || g.DefaultPermissions != 16 ||
		g.HideAvailable || g.ApplicationURL != "http://books.example" {
		t.Fatalf("stored general = %+v", g)
	}
}

func TestEnvOverrideRejectsBadValues(t *testing.T) {
	s := newStore(t)
	for _, bad := range []struct{ section, field, value string }{
		{"general", "nope", "x"},
		{"nope", "url", "x"},
		{"acquisition", "searchOnAdd", "maybe"},
		{"acquisition", "queuePollSeconds", "0"},
		{"conversion", "kindleFormat", "epub"},
	} {
		if err := s.SetEnv(map[string]map[string]string{bad.section: {bad.field: bad.value}}); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestEnvAPIKey(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	must(t, s.SetAPIKey(ctx, "stored"))
	s.SetEnvAPIKey("fromenv")
	if key, err := s.APIKey(ctx); err != nil || key != "fromenv" {
		t.Fatalf("key = %q, %v", key, err)
	}
	if err := s.SetAPIKey(ctx, "new"); !errors.Is(err, ErrEnvManaged) {
		t.Fatalf("SetAPIKey = %v", err)
	}
	s.SetEnvAPIKey("")
	if key, err := s.APIKey(ctx); err != nil || key != "stored" {
		t.Fatalf("key = %q, %v", key, err)
	}
}
