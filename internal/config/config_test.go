package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// setenv replaces every BOOKARR__* variable with vars for the test.
func setenv(t *testing.T, vars map[string]string) {
	t.Helper()
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, prefix) {
			t.Setenv(name, "")
		}
	}
	t.Setenv("BOOKARR__APP__CONFIGDIR", t.TempDir())
	for name, value := range vars {
		t.Setenv(name, value)
	}
}

func secretFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoad(t *testing.T) {
	key := strings.Repeat("k", 32)
	setenv(t, map[string]string{
		"BOOKARR__SERVER__PORT":              "9000",
		"BOOKARR__SERVER__URLBASE":           "books/",
		"BOOKARR__APP__DEV":                  "Yes",
		"BOOKARR__AUTH__APIKEY_FILE":         secretFile(t, key+"\n"),
		"BOOKARR__GENERAL__LANGUAGES":        "en, de",
		"BOOKARR__METADATA__HARDCOVERAPIKEY": "hc",
		"BOOKARR__ACQUISITION__SEARCHONADD":  "0",
		"BOOKARR__ROOTFOLDERS__EBOOK":        "/data/media/ebooks/",
		"BOOKARR__SERVER__TYPO":              "1",
		"BOOKARR__NOTASECTION__X":            "1",
		"BOOKARR__ACQUISITION__MINSEEDERS":   "",
	})
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 9000 || c.BindAddr != "*" || c.URLBase != "/books" || !c.DevMode || c.APIKey != key {
		t.Fatalf("config = %+v", c)
	}
	settings := c.Env.Settings
	if settings["general"]["languages"] != "en, de" || settings["metadata"]["hardcoverApiKey"] != "hc" ||
		settings["acquisition"]["searchOnAdd"] != "0" || len(settings["acquisition"]) != 1 {
		t.Fatalf("settings = %v", settings)
	}
	if got := c.Env.RootFolders[model.MediaEbook]; got != "/data/media/ebooks" {
		t.Errorf("ebook root = %q", got)
	}
	warnings := strings.Join(c.Warnings, "\n")
	for _, name := range []string{"BOOKARR__SERVER__TYPO", "BOOKARR__NOTASECTION__X"} {
		if !strings.Contains(warnings, name) {
			t.Errorf("no warning for %s: %q", name, warnings)
		}
	}
	if len(c.Warnings) != 2 {
		t.Errorf("warnings = %q", c.Warnings)
	}
}

func TestLoadUpload(t *testing.T) {
	setenv(t, nil)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Upload.MaxSizeMB != 20480 || c.Upload.TempDir != filepath.Join(c.DataDir, "uploads") {
		t.Fatalf("defaults = %+v", c.Upload)
	}
	dir := t.TempDir()
	setenv(t, map[string]string{"BOOKARR__UPLOAD__MAXSIZEMB": "5", "BOOKARR__UPLOAD__TEMPDIR": dir})
	if c, err = Load(); err != nil {
		t.Fatal(err)
	}
	if c.Upload.MaxSizeMB != 5 || c.Upload.TempDir != dir || len(c.Warnings) != 0 {
		t.Fatalf("upload = %+v, warnings %q", c.Upload, c.Warnings)
	}
	setenv(t, map[string]string{"BOOKARR__UPLOAD__MAXSIZEMB": "0"})
	if _, err := Load(); err == nil {
		t.Error("a limit of 0 was accepted")
	}
}

func TestLoadCache(t *testing.T) {
	setenv(t, map[string]string{"BOOKARR__CACHE__IMAGEHOSTS": " Img.Example.org, *.cdn.example ,"})
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Cache.ImageMaxMB != 512 || !slices.Equal(c.Cache.ImageHosts, []string{"img.example.org", "*.cdn.example"}) {
		t.Fatalf("cache = %+v", c.Cache)
	}
	if len(c.Warnings) != 0 {
		t.Errorf("warnings = %q", c.Warnings)
	}
	for name, value := range map[string]string{
		"BOOKARR__CACHE__IMAGEMAXMB": "0",
		"BOOKARR__CACHE__IMAGEHOSTS": "https://example.org/x",
	} {
		setenv(t, map[string]string{name: value})
		if _, err := Load(); err == nil {
			t.Errorf("%s=%q accepted", name, value)
		}
	}
}

func TestLoadDownloadClients(t *testing.T) {
	setenv(t, map[string]string{
		"BOOKARR__DOWNLOADCLIENTS__TRANSMISSION__KIND":       "transmission",
		"BOOKARR__DOWNLOADCLIENTS__TRANSMISSION__HOST":       "transmission",
		"BOOKARR__DOWNLOADCLIENTS__TRANSMISSION__USETLS":     "true",
		"BOOKARR__DOWNLOADCLIENTS__TRANSMISSION__PASSWORD":   " p w ",
		"BOOKARR__DOWNLOADCLIENTS__TRANSMISSION__LABEL_FILE": secretFile(t, "books\r\n"),
		"BOOKARR__DOWNLOADCLIENTS__SABNZBD__KIND":            "SABnzbd",
		"BOOKARR__DOWNLOADCLIENTS__SABNZBD__HOST":            "sab",
		"BOOKARR__DOWNLOADCLIENTS__SABNZBD__APIKEY_FILE":     secretFile(t, "k3y\n"),
		"BOOKARR__DOWNLOADCLIENTS__SABNZBD__PRIORITY":        "5",
	})
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := []store.DownloadClient{
		{Name: "SABnzbd", Kind: "sabnzbd", Host: "sab", Port: 8080, APIKey: "k3y", Label: "bookarr", Priority: 5,
			Enabled: true, ManagedBy: "env", EnvKey: "SABNZBD"},
		{Name: "Transmission", Kind: "transmission", Host: "transmission", Port: 9091, UseTLS: true, Password: " p w ",
			Label: "books", Priority: 1, Enabled: true, ManagedBy: "env", EnvKey: "TRANSMISSION"},
	}
	if !slices.Equal(c.Env.DownloadClients, want) || len(c.Warnings) != 0 {
		t.Fatalf("clients = %+v, warnings %q", c.Env.DownloadClients, c.Warnings)
	}
}

func TestLoadIRCClient(t *testing.T) {
	const block = "BOOKARR__DOWNLOADCLIENTS__IRC__"
	setenv(t, map[string]string{block + "KIND": "IRC", block + "DOWNLOADDIR": "/data/irc/"})
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := []store.DownloadClient{{Name: "IRC", Kind: "irc", DownloadDir: "/data/irc", Label: "bookarr", Priority: 1,
		Enabled: true, RemoveOnImport: true, ManagedBy: "env", EnvKey: "IRC"}}
	if !slices.Equal(c.Env.DownloadClients, want) || len(c.Warnings) != 0 {
		t.Fatalf("clients = %+v, warnings %q", c.Env.DownloadClients, c.Warnings)
	}

	for field, value := range map[string]string{
		"DOWNLOADDIR": "relative", "HOST": "h", "PORT": "6667", "USETLS": "false", "URLBASE": "/x", "USERNAME": "u",
		"PASSWORD": "p", "APIKEY": "k", "LABEL": "l", "REMOTEPATH": "/r", "LOCALPATH": "/l",
	} {
		vars := map[string]string{block + "KIND": "irc", block + "DOWNLOADDIR": "/data/irc"}
		vars[block+field] = value
		setenv(t, vars)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), block+field) {
			t.Errorf("%s=%q: Load() = %v", field, value, err)
		}
	}
	setenv(t, map[string]string{block + "KIND": "irc"})
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), block+"DOWNLOADDIR") {
		t.Errorf("without DOWNLOADDIR: Load() = %v", err)
	}
}

func TestLoadErrorsNameTheVariable(t *testing.T) {
	for _, tc := range []struct {
		want string
		vars map[string]string
	}{
		{"BOOKARR__SERVER__PORT", map[string]string{"BOOKARR__SERVER__PORT": "0"}},
		{"BOOKARR__APP__DEV", map[string]string{"BOOKARR__APP__DEV": "on"}},
		{"BOOKARR__AUTH__APIKEY", map[string]string{"BOOKARR__AUTH__APIKEY": "short"}},
		{"BOOKARR__LOG__LEVEL_FILE are both set", map[string]string{"BOOKARR__LOG__LEVEL": "info", "BOOKARR__LOG__LEVEL_FILE": "x"}},
		{"BOOKARR__LOG__LEVEL_FILE", map[string]string{"BOOKARR__LOG__LEVEL_FILE": "/nonexistent/secret"}},
		{"BOOKARR__GENERAL__NOPE", map[string]string{"BOOKARR__GENERAL__NOPE": "x"}},
		{"BOOKARR__METADATA__ENABLEAUDIBLE", map[string]string{"BOOKARR__METADATA__ENABLEAUDIBLE": "maybe"}},
		{"BOOKARR__ROOTFOLDERS__AUDIOBOOK", map[string]string{"BOOKARR__ROOTFOLDERS__AUDIOBOOK": "relative"}},
		{"BOOKARR__DOWNLOADCLIENTS__A__KIND", map[string]string{"BOOKARR__DOWNLOADCLIENTS__A__KIND": "deluge"}},
		{"BOOKARR__DOWNLOADCLIENTS__A__KIND", map[string]string{"BOOKARR__DOWNLOADCLIENTS__A__HOST": "h"}},
		{"BOOKARR__DOWNLOADCLIENTS__A__HOST", map[string]string{"BOOKARR__DOWNLOADCLIENTS__A__KIND": "transmission"}},
		{"BOOKARR__DOWNLOADCLIENTS__A__APIKEY", map[string]string{
			"BOOKARR__DOWNLOADCLIENTS__A__KIND": "sabnzbd", "BOOKARR__DOWNLOADCLIENTS__A__HOST": "h"}},
		{"BOOKARR__DOWNLOADCLIENTS__A__HOTS", map[string]string{"BOOKARR__DOWNLOADCLIENTS__A__HOTS": "h"}},
		{"BOOKARR__DOWNLOADCLIENTS__my-sab__KIND", map[string]string{"BOOKARR__DOWNLOADCLIENTS__my-sab__KIND": "sabnzbd"}},
		{"BOOKARR__AUTH__METHOD", map[string]string{"BOOKARR__AUTH__METHOD": "ldap"}},
		{"BOOKARR__AUTH__METHOD: oidc needs", map[string]string{"BOOKARR__AUTH__METHOD": "oidc"}},
		{"BOOKARR__AUTH__METHODS", map[string]string{"BOOKARR__AUTH__METHOD": "local", "BOOKARR__AUTH__METHODS": "plex"}},
		{"BOOKARR__OIDC__ISSUER", map[string]string{"BOOKARR__OIDC__ISSUER": "id.example.com"}},
		{"BOOKARR__OIDC__AUTOCREATEUSERS", map[string]string{"BOOKARR__OIDC__AUTOCREATEUSERS": "maybe"}},
	} {
		t.Run(tc.want, func(t *testing.T) {
			setenv(t, tc.vars)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load() = %v, want an error naming %s", err, tc.want)
			}
		})
	}
}

func TestLoadAuth(t *testing.T) {
	setenv(t, nil)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Auth.Method != "local" || !slices.Equal(c.Auth.Methods, []string{"local"}) || c.MethodEnabled("plex") {
		t.Errorf("auth = %+v", c.Auth)
	}
	o := c.OIDC
	if o.Configured() || o.ProviderName != "SSO" || o.GroupsClaim != "groups" || !o.AutoCreateUsers || o.AutoRedirect || o.LinkByEmail ||
		!slices.Equal(o.Scopes, []string{"openid", "profile", "email"}) {
		t.Errorf("oidc = %+v", o)
	}

	setenv(t, map[string]string{
		"BOOKARR__AUTH__METHOD":            "Local",
		"BOOKARR__OIDC__ISSUER":            "https://id.example.com/app/",
		"BOOKARR__OIDC__CLIENTID":          "bookarr",
		"BOOKARR__OIDC__CLIENTSECRET_FILE": secretFile(t, "s3cret\n"),
		"BOOKARR__OIDC__SCOPES":            "openid, email groups",
		"BOOKARR__OIDC__AUTOCREATEUSERS":   "no",
		"BOOKARR__OIDC__ADMINGROUPS":       "Book Admins, root,",
		"BOOKARR__OIDC__ALLOWEDGROUPS":     "readers",
		"BOOKARR__OIDC__REDIRECTURL":       "https://books.example.com/cb",
		"BOOKARR__OIDC__AUTOREDIRECT":      "true",
		"BOOKARR__OIDC__LINKBYEMAIL":       "1",
		"BOOKARR__OIDC__PROVIDERNAME":      "Authentik",
		"BOOKARR__OIDC__GROUPSCLAIM":       "roles",
	})
	if c, err = Load(); err != nil {
		t.Fatal(err)
	}
	o = c.OIDC
	if !slices.Equal(c.Auth.Methods, []string{"local", "oidc"}) || o.ClientSecret != "s3cret" || o.Issuer != "https://id.example.com/app/" ||
		o.AutoCreateUsers || !o.AutoRedirect || !o.LinkByEmail || o.ProviderName != "Authentik" || o.GroupsClaim != "roles" ||
		!slices.Equal(o.Scopes, []string{"openid", "email", "groups"}) || !slices.Equal(o.AdminGroups, []string{"Book Admins", "root"}) ||
		!slices.Equal(o.AllowedGroups, []string{"readers"}) || len(c.Warnings) != 0 {
		t.Errorf("config = %+v %+v warnings %q", c.Auth, o, c.Warnings)
	}
}
