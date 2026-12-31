// Package downloadclient talks to Transmission, qBittorrent, SABnzbd and
// NZBGet. Every download added through it carries the configured label or
// category ("bookarr" by default), and only downloads carrying it are reported
// back.
package downloadclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// DefaultLabel is applied when Config.Label is empty.
const DefaultLabel = "bookarr"

// Client kinds accepted by New.
const (
	KindTransmission = "transmission"
	KindQBittorrent  = "qbittorrent"
	KindSABnzbd      = "sabnzbd"
	KindNZBGet       = "nzbget"
	// KindIRC is Bookarr's built-in DCC receiver (internal/irc). New does not
	// build it; irc.Manager.Client does.
	KindIRC = "irc"
)

// Download protocols returned by Protocol.
const (
	protocolTorrent = "torrent"
	protocolUsenet  = "usenet"
	protocolIRC     = "irc"
)

// Protocol returns the protocol a client kind downloads, "torrent", "usenet"
// or "irc", and "" for an unknown kind.
func Protocol(kind string) string {
	switch kind {
	case KindTransmission, KindQBittorrent:
		return protocolTorrent
	case KindSABnzbd, KindNZBGet:
		return protocolUsenet
	case KindIRC:
		return protocolIRC
	}
	return ""
}

// Item statuses.
const (
	statusQueued      = "queued"
	statusDownloading = "downloading"
	statusPaused      = "paused"
	statusSeeding     = "seeding"
	statusCompleted   = "completed"
	statusError       = "error"
)

const (
	defaultTimeout = 30 * time.Second
	// maxResponseBytes bounds API responses decoded from a download client.
	maxResponseBytes = 32 << 20
)

// ErrNotFound is returned by Client.Item and Client.Lookup when there is no
// such download.
var ErrNotFound = errors.New("downloadclient: download not found")

// Config describes one download client.
type Config struct {
	ID          int64
	Name        string
	Kind        string // "transmission", "qbittorrent", "sabnzbd", "nzbget" or "irc"
	Host        string
	Port        int
	UseTLS      bool
	URLBase     string
	Username    string
	Password    string
	APIKey      string // SABnzbd
	Label       string // default "bookarr"
	DownloadDir string
}

// AddRequest is a new download. Torrent clients take TorrentFile, which has
// precedence, or URL; usenet clients take NZB; the IRC client takes IRC.
type AddRequest struct {
	URL         string // magnet or http(s) .torrent
	TorrentFile []byte
	NZB         []byte
	Name        string // usenet job name
	DownloadDir string // overrides Config.DownloadDir; usenet clients ignore both
	Paused      bool
	IRC         *IRCRequest
}

// IRCRequest is a file to ask an IRC bot for (§23).
type IRCRequest struct {
	IndexerID int64  // the IRC indexer whose channel listed the file
	Bot       string // nick that serves the file
	Line      string // the request line, "!Bot file name.epub"
	File      string // expected file name
	Size      int64  // expected size; 0 when unknown
}

// Item is one download as reported by the client.
type Item struct {
	ID          string // lowercase info-hash, SABnzbd nzo_id or NZBGet NZBID
	Name        string
	Status      string // queued|downloading|paused|seeding|completed|error
	Progress    float64
	Size        int64
	ETASeconds  int64
	SavePath    string
	ContentPath string
	Error       string
	Message     string // what a queued download waits for; not an error
	Labels      []string
}

// Client is a download client.
type Client interface {
	// Test checks connectivity and credentials.
	Test(ctx context.Context) error
	// Add submits a download, labels it and returns its Item.ID. Adding a
	// torrent the client already has succeeds.
	Add(ctx context.Context, req AddRequest) (id string, err error)
	// Items lists only the downloads carrying the configured label.
	Items(ctx context.Context) ([]Item, error)
	Item(ctx context.Context, id string) (*Item, error)
	// Lookup is Item regardless of the download's label.
	Lookup(ctx context.Context, id string) (*Item, error)
	Remove(ctx context.Context, id string, deleteData bool) error
}

// New returns a client for cfg.Kind. A nil hc uses a client with a timeout.
func New(cfg Config, hc *http.Client) (Client, error) {
	if cfg.Kind == KindIRC {
		return nil, errors.New("downloadclient: the irc client is built in; use irc.Manager.Client")
	}
	cfg.Host = strings.Trim(strings.TrimSpace(cfg.Host), "[]")
	if cfg.Host == "" {
		return nil, errors.New("downloadclient: host is required")
	}
	if strings.ContainsAny(cfg.Host, "/?#@") {
		return nil, fmt.Errorf("downloadclient: host %q must be a hostname or IP address, not a URL", cfg.Host)
	}
	if cfg.Label == "" {
		cfg.Label = DefaultLabel
	}
	if hc == nil {
		hc = &http.Client{Timeout: defaultTimeout}
	}
	switch cfg.Kind {
	case KindTransmission:
		return newTransmission(cfg, hc), nil
	case KindQBittorrent:
		return newQBittorrent(cfg, hc)
	case KindSABnzbd:
		return newSABnzbd(cfg, hc), nil
	case KindNZBGet:
		return newNZBGet(cfg, hc), nil
	default:
		return nil, fmt.Errorf("downloadclient: unknown kind %q", cfg.Kind)
	}
}

// baseURL builds scheme://host[:port][/urlBase].
func baseURL(cfg Config, defaultURLBase string) string {
	scheme := "http"
	if cfg.UseTLS {
		scheme = "https"
	}
	host := cfg.Host
	if cfg.Port > 0 {
		host = net.JoinHostPort(host, strconv.Itoa(cfg.Port))
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	base := strings.Trim(cfg.URLBase, "/")
	if base == "" {
		base = defaultURLBase
	}
	if base != "" {
		base = "/" + base
	}
	return scheme + "://" + host + base
}

// drain consumes what is left of a response body so the connection is reused.
func drain(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 64<<10))
	_ = body.Close()
}
