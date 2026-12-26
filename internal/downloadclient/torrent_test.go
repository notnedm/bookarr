package downloadclient

import (
	"context"
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	testInfo    = "d6:lengthi3e4:name4:book12:piece lengthi16384e6:pieces20:aaaaaaaaaaaaaaaaaaaae"
	testTorrent = "d8:announce14:http://tracker4:info" + testInfo + "7:privateli1eee"
)

func testHash() string {
	sum := sha1.Sum([]byte(testInfo))
	return hex.EncodeToString(sum[:])
}

func TestInfoHash(t *testing.T) {
	got, err := InfoHash([]byte(testTorrent))
	if err != nil || got != testHash() {
		t.Fatalf("InfoHash = %q, %v; want %q", got, err, testHash())
	}
	for _, bad := range []string{
		"", "<html>", "de", "d4:infoi1ee", testTorrent[:len(testTorrent)-1],
		"d4:info99999999999999999:xe", "d4:info-1:e", strings.Repeat("d1:a", 1000),
	} {
		if _, err := InfoHash([]byte(bad)); err == nil {
			t.Errorf("InfoHash(%.40q) succeeded", bad)
		}
	}
}

func TestMagnetInfoHash(t *testing.T) {
	want := testHash()
	raw, _ := hex.DecodeString(want)
	for _, magnet := range []string{
		"magnet:?xt=urn:btih:" + strings.ToUpper(want) + "&dn=Some+Book",
		"magnet:?dn=x&xt=urn:btih:" + base32.StdEncoding.EncodeToString(raw),
		"magnet:?xt=urn:btih:" + strings.ToLower(base32.StdEncoding.EncodeToString(raw)),
	} {
		got, err := MagnetInfoHash(magnet)
		if err != nil || got != want {
			t.Errorf("MagnetInfoHash(%q) = %q, %v; want %q", magnet, got, err, want)
		}
	}
	for _, bad := range []string{"http://x", "magnet:?dn=x", "magnet:?xt=urn:btih:zz"} {
		if _, err := MagnetInfoHash(bad); err == nil {
			t.Errorf("MagnetInfoHash(%q) succeeded", bad)
		}
	}
}

func TestFetchTorrent(t *testing.T) {
	const magnet = "magnet:?xt=urn:btih:0123456789012345678901234567890123456789"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			io.WriteString(w, testTorrent)
		case "/hop":
			http.Redirect(w, r, "/ok", http.StatusFound)
		case "/magnet":
			w.Header().Set("Location", magnet)
			w.WriteHeader(http.StatusMovedPermanently)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/html":
			io.WriteString(w, "<html>login</html>")
		case "/huge":
			io.WriteString(w, "d4:infod1:a")
			w.Write(make([]byte, maxTorrentBytes))
		}
	}))
	defer srv.Close()
	ctx := context.Background()

	torrent, m, err := FetchTorrent(ctx, srv.Client(), srv.URL+"/hop")
	if err != nil || m != "" || string(torrent) != testTorrent {
		t.Fatalf("redirected fetch = %q, %q, %v", torrent, m, err)
	}
	if _, m, err := FetchTorrent(ctx, srv.Client(), srv.URL+"/magnet"); err != nil || m != magnet {
		t.Fatalf("magnet redirect = %q, %v", m, err)
	}
	// "/empty" answers 200 with no body; its query must not leak into the error.
	for path, want := range map[string]string{"/loop": "redirects", "/html": "not a torrent", "/huge": "exceeds", "/empty?apikey=secret": "not a torrent"} {
		_, _, err := FetchTorrent(ctx, srv.Client(), srv.URL+path)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "secret") {
			t.Errorf("fetch %s: err = %v, want %q", path, err, want)
		}
	}
}
