package acquisition

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/downloadclient"
	"github.com/notnedm/bookarr/internal/indexer"
	"github.com/notnedm/bookarr/internal/irc"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

const (
	kindIRC     = "irc" // indexers.kind
	protocolIRC = "irc"
	// ircTimeout covers the wait for the search delay and the bot's answer.
	ircTimeout  = 3 * time.Minute
	noIRCClient = "No IRC download client configured"
)

var errNoIRC = errors.New("IRC is not available")

// IRC searches IRC indexers and builds the built-in download client;
// irc.Manager implements it.
type IRC interface {
	Search(ctx context.Context, src irc.Source, query string) ([]model.Release, error)
	Client(cfg irc.ClientConfig) downloadclient.Client
}

// IRCSources resolves IRC indexer rows for irc.ClientConfig.Source.
func IRCSources(st *store.Store) func(context.Context, int64) (irc.Source, error) {
	return func(ctx context.Context, indexerID int64) (irc.Source, error) {
		row, err := st.GetIndexer(ctx, indexerID)
		if err != nil {
			return irc.Source{}, fmt.Errorf("IRC indexer %d: %w", indexerID, err)
		}
		return ircSource(*row)
	}
}

func ircSource(row store.Indexer) (irc.Source, error) {
	if row.Kind != kindIRC || row.IRC == nil {
		return irc.Source{}, fmt.Errorf("%s is not an IRC indexer", row.Name)
	}
	return irc.Source{IndexerID: row.ID, Name: row.Name, IRCSource: *row.IRC}, nil
}

func (s *Service) searchIRC(ctx context.Context, row store.Indexer, q indexer.SearchQuery) ([]model.Release, error) {
	if s.IRC == nil {
		return nil, errNoIRC
	}
	src, err := ircSource(row)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, ircTimeout)
	defer cancel()
	return s.IRC.Search(ctx, src, strings.TrimSpace(q.Title+" "+q.Author))
}

// coversMedia reports whether the categories hold one of the media type's.
func coversMedia(categories []int, mt model.MediaType) bool {
	return slices.ContainsFunc(categories, func(c int) bool {
		if mt == model.MediaAudiobook {
			return c == indexer.CatAudiobook
		}
		return c >= indexer.CatBooks && c < indexer.CatBooks+1000
	})
}

// releaseProtocol is the protocol that downloads r.
func releaseProtocol(r model.Release) string {
	switch r.Protocol {
	case protocolUsenet, protocolIRC:
		return r.Protocol
	}
	return protocolTorrent
}

// pickClient returns the index of the client a release of protocol goes to: the
// one its indexer requires (required, 0 = none), else the first enabled one of
// the protocol; clients are in priority order. It returns -1 when there is none,
// with the reason; a torrent without any client has no reason.
func pickClient(clients []store.DownloadClient, required int64, protocol string) (int, string) {
	if required != 0 {
		i := slices.IndexFunc(clients, func(c store.DownloadClient) bool { return c.ID == required })
		switch {
		case i < 0:
			return -1, "Needs a download client that no longer exists"
		case !clients[i].Enabled:
			return -1, fmt.Sprintf("Needs download client %s, which is disabled", clients[i].Name)
		case downloadclient.Protocol(clients[i].Kind) != protocol:
			return -1, fmt.Sprintf("Needs download client %s, which downloads %s", clients[i].Name, downloadclient.Protocol(clients[i].Kind))
		}
		return i, ""
	}
	i := slices.IndexFunc(clients, takes(protocol))
	switch {
	case i >= 0:
		return i, ""
	case protocol == protocolUsenet:
		return -1, noUsenetClient
	case protocol == protocolIRC:
		return -1, noIRCClient
	}
	return -1, ""
}

// archiveRejection refuses the archives an IRC download cannot unpack.
func archiveRejection(file string) string {
	switch ext := strings.ToLower(path.Ext(file)); ext {
	case ".rar", ".7z", ".tar", ".gz", ".bz2":
		return strings.ToUpper(ext[1:]) + " archives can't be unpacked"
	}
	return ""
}
