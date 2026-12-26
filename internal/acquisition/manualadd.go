package acquisition

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/notnedm/bookarr/internal/downloadclient"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// Size limits of hand-supplied files.
const (
	MaxTorrentFileBytes = 5 << 20
	MaxNZBFileBytes     = 20 << 20
)

const (
	sourceManual  = "manual"
	maxTitleBytes = 300
)

var (
	// ErrManualInput means the magnet, link, file or client cannot be used.
	ErrManualInput = errors.New("invalid download")
	// ErrNothingMissing means a series has no book left to download.
	ErrNothingMissing = errors.New("no book of the series is missing")
)

// ManualDownload is a download supplied by a person. Exactly one of Magnet, URL
// and File is set.
type ManualDownload struct {
	Magnet   string
	URL      string // http(s) link to a .torrent or .nzb, or a magnet link
	File     []byte // a .torrent or .nzb
	FileName string // of File
	ClientID int64  // 0 = the preferred client of the protocol
	Title    string // overrides the name found in the input
}

// manualPayload is a checked ManualDownload: one of magnet, torrent and nzb.
type manualPayload struct {
	protocol     string
	magnet       string
	torrent, nzb []byte
	name         string // found in the input, may be ""
}

func inputError(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrManualInput}, args...)...)
}

// AddManual sends a hand-supplied download to a client for one media.
func (s *Service) AddManual(ctx context.Context, mediaID int64, m ManualDownload) (int64, error) {
	media, err := s.st.GetMedia(ctx, mediaID)
	if err != nil {
		return 0, err
	}
	book, err := s.st.GetBook(ctx, media.BookID)
	if err != nil {
		return 0, err
	}
	return s.addManual(ctx, []*store.BookMedia{media}, false, book.Title, m)
}

// AddManualSeries sends a hand-supplied pack to a client for every missing book
// of the series; the files are matched to the books on import.
func (s *Service) AddManualSeries(ctx context.Context, seriesID int64, mt model.MediaType, m ManualDownload) (int64, error) {
	t, err := s.seriesTarget(ctx, seriesID, mt)
	if err != nil {
		return 0, err
	}
	var media []*store.BookMedia
	for i := range t.books {
		if t.books[i].missing() {
			media = append(media, t.books[i].media)
		}
	}
	if len(media) == 0 {
		return 0, ErrNothingMissing
	}
	return s.addManual(ctx, media, true, t.name, m)
}

func (s *Service) addManual(ctx context.Context, media []*store.BookMedia, pack bool, fallbackTitle string, m ManualDownload) (int64, error) {
	payload, err := s.resolveManual(ctx, m)
	if err != nil {
		return 0, err
	}
	row, err := s.manualClient(ctx, payload.protocol, m.ClientID)
	if err != nil {
		return 0, err
	}
	title := truncateUTF8(cmp.Or(strings.TrimSpace(m.Title), strings.TrimSpace(payload.name), fallbackTitle), maxTitleBytes)
	req := downloadclient.AddRequest{URL: payload.magnet, TorrentFile: payload.torrent, DownloadDir: row.DownloadDir}
	if payload.protocol == protocolUsenet {
		req = downloadclient.AddRequest{NZB: payload.nzb, Name: title}
	}
	return s.send(ctx, row, req, media, pack,
		store.Download{ReleaseTitle: title, Protocol: payload.protocol, Source: sourceManual},
		map[string]any{"source": sourceManual, "client": row.Name})
}

// manualClient picks the chosen client, or the preferred one of the protocol.
func (s *Service) manualClient(ctx context.Context, protocol string, id int64) (store.DownloadClient, error) {
	clients, err := s.st.ListDownloadClients(ctx) // ordered by priority, id
	if err != nil {
		return store.DownloadClient{}, err
	}
	if id != 0 {
		i := slices.IndexFunc(clients, func(c store.DownloadClient) bool { return c.ID == id })
		if i < 0 || !takes(protocol)(clients[i]) {
			return store.DownloadClient{}, inputError("the selected client is not an enabled %s client", protocol)
		}
		return clients[i], nil
	}
	i := slices.IndexFunc(clients, takes(protocol))
	if i < 0 {
		return store.DownloadClient{}, fmt.Errorf("%w for %s downloads", ErrNoClient, protocol)
	}
	return clients[i], nil
}

// resolveManual works out what the input is, fetching links.
func (s *Service) resolveManual(ctx context.Context, m ManualDownload) (manualPayload, error) {
	magnet, link := strings.TrimSpace(m.Magnet), strings.TrimSpace(m.URL)
	given := 0
	for _, set := range [...]bool{magnet != "", link != "", len(m.File) > 0} {
		if set {
			given++
		}
	}
	switch {
	case given != 1:
		return manualPayload{}, inputError("give exactly one of a magnet link, a URL or a file")
	case magnet != "":
		return magnetPayload(magnet)
	case link == "":
		return filePayload(m.File, m.FileName)
	case len(link) >= 7 && strings.EqualFold(link[:7], "magnet:"):
		return magnetPayload(link)
	}
	data, name, redirect, err := downloadclient.FetchFile(ctx, s.hc, link)
	switch {
	case err != nil:
		return manualPayload{}, fmt.Errorf("%w: %w", ErrManualInput, err)
	case redirect != "":
		return magnetPayload(redirect)
	}
	return filePayload(data, name)
}

func magnetPayload(magnet string) (manualPayload, error) {
	if _, err := downloadclient.MagnetInfoHash(magnet); err != nil {
		return manualPayload{}, fmt.Errorf("%w: %w", ErrManualInput, err)
	}
	u, err := url.Parse(magnet)
	if err != nil {
		return manualPayload{}, inputError("malformed magnet link")
	}
	return manualPayload{protocol: protocolTorrent, magnet: magnet, name: u.Query().Get("dn")}, nil
}

// filePayload tells a torrent (a bencoded dictionary) from an NZB by content.
func filePayload(data []byte, fileName string) (manualPayload, error) {
	if len(data) > 0 && data[0] == 'd' {
		if len(data) > MaxTorrentFileBytes {
			return manualPayload{}, inputError("the torrent file exceeds %d MiB", MaxTorrentFileBytes>>20)
		}
		name, err := downloadclient.TorrentName(data)
		if err != nil {
			return manualPayload{}, fmt.Errorf("%w: %w", ErrManualInput, err)
		}
		return manualPayload{protocol: protocolTorrent, torrent: data, name: cmp.Or(name, baseName(fileName))}, nil
	}
	if len(data) > MaxNZBFileBytes {
		return manualPayload{}, inputError("the NZB file exceeds %d MiB", MaxNZBFileBytes>>20)
	}
	if err := downloadclient.CheckNZB(data); err != nil {
		return manualPayload{}, inputError("neither a torrent nor an NZB file")
	}
	return manualPayload{protocol: protocolUsenet, nzb: data, name: baseName(fileName)}, nil
}

// baseName is the file name without directories and its .nzb/.torrent ending.
func baseName(fileName string) string {
	name := path.Base(strings.ReplaceAll(fileName, `\`, "/"))
	switch ext := path.Ext(name); strings.ToLower(ext) {
	case ".nzb", ".torrent":
		name = strings.TrimSuffix(name, ext)
	}
	if name == "." || name == "/" {
		return ""
	}
	return name
}

// truncateUTF8 cuts s to at most n bytes without splitting a rune.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
