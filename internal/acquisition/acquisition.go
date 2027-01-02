// Package acquisition searches indexers, grabs releases into download clients
// and tracks the queue until the library imports the files.
package acquisition

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/notnedm/bookarr/internal/downloadclient"
	"github.com/notnedm/bookarr/internal/events"
	"github.com/notnedm/bookarr/internal/indexer"
	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/notify"
	"github.com/notnedm/bookarr/internal/parser"
	"github.com/notnedm/bookarr/internal/store"
)

var (
	// ErrNoClient means no enabled download client can take the release.
	ErrNoClient = errors.New("no enabled download client")
	// ErrClient wraps failures reported by a download client.
	ErrClient = errors.New("download client error")
)

const (
	indexerTimeout     = 45 * time.Second
	indexerConcurrency = 4
	noUsenetClient     = "no usenet download client configured"
	protocolTorrent    = "torrent"
	protocolUsenet     = "usenet"
)

// importer is the part of the library service the queue needs.
type importer interface {
	ImportDownload(ctx context.Context, mediaID int64, path string) (int, error)
	ImportPack(ctx context.Context, downloadID int64, path string, mediaIDs []int64) (int, error)
	ReviewDownload(ctx context.Context, path string, covered []int64) (*library.ImportReview, error)
	PreviewAssignments(ctx context.Context, path string, covered []int64, assignments []library.Assignment, skip []string) (*library.ImportPreview, error)
	ImportAssignments(ctx context.Context, path string, covered []int64, assignments []library.Assignment, skip []string) (bool, error)
}

// Service runs searches and tracks downloads.
type Service struct {
	// Events receives download.updated; nil publishes nothing. Set it before
	// the service is used.
	Events *events.Hub
	// Sender receives failed and blocked downloads; nil sends nothing.
	Sender notify.Sender
	// IRC serves IRC indexers and irc download clients; nil makes them fail.
	// Set it before the service is used.
	IRC IRC

	eventMu   sync.Mutex
	published map[int64]published // guarded by eventMu
	st        *store.Store
	lib       importer
	hc        *http.Client
	logger    *slog.Logger

	// mu serialises queue state changes, so that a download being removed by
	// the user is never mistaken for one that vanished from its client.
	mu sync.Mutex
	// searching holds the media ids (int64), series (seriesKey) and manual
	// imports (importKey) in flight.
	searching sync.Map
	// watches tracks, per download id, what only consecutive polls can tell.
	// Guarded by mu.
	watches map[int64]watch

	// cache holds the latest interactive search results per media or series.
	cacheMu sync.Mutex
	cache   map[any]releaseBatch

	now func() time.Time
}

// New returns an acquisition service.
func New(st *store.Store, lib *library.Service, hc *http.Client, logger *slog.Logger) *Service {
	return &Service{st: st, lib: lib, hc: hc, logger: logger, watches: map[int64]watch{}, now: time.Now}
}

// target is one media to acquire, with everything a search needs.
type target struct {
	media   *store.BookMedia
	book    *store.Book
	profile store.QualityProfile
}

func (s *Service) target(ctx context.Context, mediaID int64) (target, error) {
	var t target
	var err error
	if t.media, err = s.st.GetMedia(ctx, mediaID); err != nil {
		return t, err
	}
	if t.book, err = s.st.GetBook(ctx, t.media.BookID); err != nil {
		return t, err
	}
	t.profile, err = s.profile(ctx, t.media)
	return t, err
}

// profile returns the media's quality profile, else the default of its type,
// else one that allows anything.
func (s *Service) profile(ctx context.Context, m *store.BookMedia) (store.QualityProfile, error) {
	if m.QualityProfileID != 0 {
		p, err := s.st.GetQualityProfile(ctx, m.QualityProfileID)
		if err == nil {
			return *p, nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return store.QualityProfile{}, err
		}
	}
	p, err := s.st.DefaultQualityProfile(ctx, m.MediaType)
	if errors.Is(err, store.ErrNotFound) {
		return store.QualityProfile{MediaType: m.MediaType}, nil
	}
	if err != nil {
		return store.QualityProfile{}, err
	}
	return *p, nil
}

func parserProfile(mt model.MediaType, p store.QualityProfile) parser.Profile {
	return parser.Profile{
		MediaType:      mt,
		Formats:        p.Formats,
		CutoffFormat:   p.CutoffFormat,
		MinBitrateKbps: p.MinBitrateKbps,
		Languages:      p.Languages,
		MinSizeMB:      p.MinSizeMB,
		MaxSizeMB:      p.MaxSizeMB,
		RejectAbridged: p.RejectAbridged,
	}
}

// Search queries every enabled indexer and returns the evaluated releases,
// accepted and best first. It fails only when every indexer fails. The
// releases carry no download links; GrabCached takes them by GUID.
//
// partial, if set, gets the results so far each time an indexer answers while
// others are still searching; those can be grabbed already.
func (s *Service) Search(ctx context.Context, mediaID int64, partial func([]model.ReleaseDTO)) ([]model.ReleaseDTO, error) {
	t, err := s.target(ctx, mediaID)
	if err != nil {
		return nil, err
	}
	var progress func([]model.ReleaseDTO)
	if partial != nil {
		progress = func(out []model.ReleaseDTO) {
			s.remember(mediaID, out)
			partial(out)
		}
	}
	out, err := s.search(ctx, t, progress)
	if err != nil {
		return nil, err
	}
	s.remember(mediaID, out)
	return out, nil
}

// releaseRules are the settings every release is judged by.
type releaseRules struct {
	languages  []string // used when a profile names none
	minSeeders int
	clients    []store.DownloadClient // in priority order
	indexers   []store.Indexer        // in priority order
	byID       map[int64]*store.Indexer
}

func (s *Service) releaseRules(ctx context.Context) (releaseRules, error) {
	general, err := s.st.General(ctx)
	if err != nil {
		return releaseRules{}, err
	}
	settings, err := s.st.Acquisition(ctx)
	if err != nil {
		return releaseRules{}, err
	}
	clients, err := s.st.ListDownloadClients(ctx)
	if err != nil {
		return releaseRules{}, err
	}
	indexers, err := s.st.ListIndexers(ctx)
	if err != nil {
		return releaseRules{}, err
	}
	byID := make(map[int64]*store.Indexer, len(indexers))
	for i := range indexers {
		byID[indexers[i].ID] = &indexers[i]
	}
	return releaseRules{
		languages: general.Languages, minSeeders: settings.MinSeeders,
		clients: clients, indexers: indexers, byID: byID,
	}, nil
}

// priority is the priority of an indexer, lower first.
func (u releaseRules) priority(indexerID int64) int {
	if i := u.byID[indexerID]; i != nil {
		return i.Priority
	}
	return 0
}

func (u releaseRules) profile(mt model.MediaType, p store.QualityProfile) parser.Profile {
	out := parserProfile(mt, p)
	if len(out.Languages) == 0 {
		out.Languages = u.languages
	}
	return out
}

// dto turns a parser decision into an API result, adding the rejections the
// parser cannot know about.
func (u releaseRules) dto(r model.Release, d parser.Decision, reasons []string) model.ReleaseDTO {
	rejections := append(append([]string{}, d.Rejections...), reasons...)
	protocol := releaseProtocol(r)
	var required int64
	if i := u.byID[r.IndexerID]; i != nil {
		required = i.DownloadClientID
	}
	if _, reason := pickClient(u.clients, required, protocol); reason != "" {
		rejections = append(rejections, reason)
	}
	switch protocol {
	case protocolIRC:
		if reason := archiveRejection(r.Title); reason != "" {
			rejections = append(rejections, reason)
		}
	case protocolTorrent:
		// The parser already reports torrents without any seeder.
		if r.Seeders < u.minSeeders && (r.Seeders > 0 || r.Protocol != protocolTorrent) {
			rejections = append(rejections, fmt.Sprintf("%d seeders is below the minimum of %d", r.Seeders, u.minSeeders))
		}
	}
	languages := d.Languages
	if languages == nil {
		languages = []string{}
	}
	return model.ReleaseDTO{
		Release: r, Format: d.Format, BitrateKbps: d.BitrateKbps, Languages: languages,
		Accepted: len(rejections) == 0, Rejections: rejections, Score: d.Score,
	}
}

// blocklisted holds the releases one media must not get again.
type blocklisted struct{ guids, titles map[string]bool }

func (s *Service) blocklisted(ctx context.Context, mediaID int64) (blocklisted, error) {
	entries, err := s.st.MediaBlocklist(ctx, mediaID)
	b := blocklisted{guids: make(map[string]bool, len(entries)), titles: make(map[string]bool, len(entries))}
	for _, e := range entries {
		if e.GUID != "" {
			b.guids[e.GUID] = true
		}
		if e.SourceTitle != "" {
			b.titles[strings.ToLower(e.SourceTitle)] = true
		}
	}
	return b, err
}

// has matches by GUID or title, but an IRC release by GUID only: its title is
// the file name, which every bot serving the file shares.
func (b blocklisted) has(r model.Release) bool {
	return b.guids[r.GUID] || r.Protocol != protocolIRC && b.titles[strings.ToLower(r.Title)]
}

func compareAccepted(a, b model.ReleaseDTO) int {
	if a.Accepted == b.Accepted {
		return 0
	}
	if a.Accepted {
		return -1
	}
	return 1
}

func (s *Service) search(ctx context.Context, t target, partial func([]model.ReleaseDTO)) ([]model.ReleaseDTO, error) {
	rules, err := s.releaseRules(ctx)
	if err != nil {
		return nil, err
	}
	profile := rules.profile(t.media.MediaType, t.profile)
	blocked, err := s.blocklisted(ctx, t.media.ID)
	if err != nil {
		return nil, err
	}
	query := indexer.SearchQuery{Title: t.book.Title, MediaType: t.media.MediaType}
	if len(t.book.Authors) > 0 {
		query.Author = t.book.Authors[0].Name
	}
	ref := parser.BookRef{Title: t.book.Title, Authors: make([]string, len(t.book.Authors))}
	for i, a := range t.book.Authors {
		ref.Authors[i] = a.Name
	}
	evaluate := func(releases []model.Release) []model.ReleaseDTO {
		out := make([]model.ReleaseDTO, 0, len(releases))
		for _, r := range releases {
			var reasons []string
			if blocked.has(r) {
				reasons = []string{"Release is blocklisted"}
			}
			out = append(out, rules.dto(r, parser.Evaluate(profile, ref, r), reasons))
		}
		slices.SortStableFunc(out, func(a, b model.ReleaseDTO) int {
			return cmp.Or(compareAccepted(a, b), cmp.Compare(b.Score, a.Score),
				cmp.Compare(rules.priority(a.IndexerID), rules.priority(b.IndexerID)), cmp.Compare(b.Seeders, a.Seeders))
		})
		return out
	}
	var progress func([]model.Release)
	if partial != nil {
		progress = func(releases []model.Release) { partial(evaluate(releases)) }
	}
	releases, err := s.queryIndexers(ctx, progress, rules.indexers, query)
	if err != nil {
		return nil, err
	}
	return evaluate(releases), nil
}

// queryIndexers runs the queries against the enabled ones of indexers, which are
// in priority order, and returns the distinct releases in that order. IRC
// indexers get only the first query, and only for media their categories cover.
// It fails only when every search fails. partial, if set, gets the releases so
// far after each successful search that leaves others running; it is called on
// the caller's goroutine.
func (s *Service) queryIndexers(ctx context.Context, partial func([]model.Release), indexers []store.Indexer, queries ...indexer.SearchQuery) ([]model.Release, error) {
	// The per-indexer context bounds the request, not the client's own timeout.
	hc := *s.hc
	hc.Timeout = 0

	type answer struct {
		n        int
		releases []model.Release
		err      error
	}
	results := make([][]model.Release, len(indexers)*len(queries))
	errs := make([]error, len(results))
	answers := make(chan answer, len(results))
	searches := 0
	slots := make(chan struct{}, indexerConcurrency)
	for i, row := range indexers {
		if !row.Enabled {
			continue
		}
		for j, query := range queries {
			n := i*len(queries) + j
			if row.Kind == KindIRC {
				if j > 0 || !coversMedia(row.Categories, query.MediaType) {
					continue
				}
				searches++
				// No slot: a slow bot must not hold up the other indexers.
				go func() {
					releases, err := s.searchIRC(ctx, row, query)
					answers <- answer{n, releases, err}
				}()
				continue
			}
			searches++
			go func() {
				// Taken here so that starting the searches never blocks.
				slots <- struct{}{}
				defer func() { <-slots }()
				ictx, cancel := context.WithTimeout(ctx, indexerTimeout)
				defer cancel()
				releases, err := indexer.Search(ictx, &hc, indexer.Config{
					ID: row.ID, Name: row.Name, Kind: row.Kind, BaseURL: row.BaseURL, APIKey: row.APIKey, Categories: row.Categories,
				}, query)
				answers <- answer{n, releases, err}
			}()
		}
	}
	for left := searches - 1; left >= 0; left-- {
		a := <-answers
		results[a.n], errs[a.n] = a.releases, a.err
		if partial != nil && left > 0 && a.err == nil && ctx.Err() == nil {
			partial(distinctReleases(results))
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	failed := 0
	for _, err := range errs {
		if err != nil {
			failed++
			s.logger.Warn("indexer search failed", "error", err)
		}
	}
	if failed > 0 && failed == searches {
		return nil, fmt.Errorf("all indexers failed: %w", errors.Join(errs...))
	}
	return distinctReleases(results), nil
}

// distinctReleases flattens the results of the searches, which are in indexer
// priority order, dropping repeats.
func distinctReleases(results [][]model.Release) []model.Release {
	// The same release is often listed by several indexers; the one from the
	// highest priority indexer comes first and wins.
	var out []model.Release
	seenGUID, seenTitle := map[string]bool{}, map[string]bool{}
	for _, list := range results {
		for _, r := range list {
			// Bot is set for IRC only: each bot's copy is a separate source.
			titleKey := parser.Squash(r.Title) + "|" + strconv.FormatInt(r.Size, 10) + "|" + r.Bot
			if (r.GUID != "" && seenGUID[r.GUID]) || seenTitle[titleKey] {
				continue
			}
			seenGUID[r.GUID], seenTitle[titleKey] = true, true
			out = append(out, r)
		}
	}
	return out
}

// bestFormat returns the highest ranked format among the files.
func bestFormat(p parser.Profile, files []store.MediaFile) string {
	best := ""
	for _, f := range files {
		if best == "" || parser.Better(p, f.Format, best) {
			best = f.Format
		}
	}
	return best
}

// upgradeFrom reports whether the profile wants something better than the
// files on disk, and the best format they have.
func upgradeFrom(t target, files []store.MediaFile) (string, bool) {
	p := parserProfile(t.media.MediaType, t.profile)
	best := bestFormat(p, files)
	return best, t.profile.UpgradeAllowed && parser.Better(p, p.CutoffFormat, best)
}

// AutoSearch grabs the best accepted release. It does nothing when the media
// already has an active download, or has files that the profile does not want
// upgraded; with files on disk only a better format is grabbed.
func (s *Service) AutoSearch(ctx context.Context, mediaID int64) (bool, error) {
	if _, busy := s.searching.LoadOrStore(mediaID, struct{}{}); busy {
		return false, nil
	}
	defer s.searching.Delete(mediaID)

	active, err := s.st.ActiveDownloadsByMediaIDs(ctx, []int64{mediaID})
	if err != nil || len(active) > 0 {
		return false, err
	}
	t, err := s.target(ctx, mediaID)
	if err != nil {
		return false, err
	}
	files, err := s.st.ListFiles(ctx, mediaID)
	if err != nil {
		return false, err
	}
	best, upgrade := upgradeFrom(t, files)
	if len(files) > 0 && !upgrade {
		return false, nil
	}
	releases, err := s.search(ctx, t, nil)
	if err != nil {
		return false, err
	}
	profile := parserProfile(t.media.MediaType, t.profile)
	var noClient error
	for _, r := range releases {
		if !r.Accepted {
			break // accepted releases sort first
		}
		if len(files) > 0 && !parser.Better(profile, r.Format, best) {
			continue
		}
		_, err := s.Grab(ctx, mediaID, r.Release)
		if errors.Is(err, ErrNoClient) {
			noClient = err // a release of the other protocol may still be grabbable
			continue
		}
		return err == nil, err
	}
	return false, noClient
}

// takes matches the enabled download clients of a protocol.
func takes(protocol string) func(store.DownloadClient) bool {
	return func(c store.DownloadClient) bool { return c.Enabled && downloadclient.Protocol(c.Kind) == protocol }
}

// Grab hands a release to the download client its indexer requires, else the
// preferred one of its protocol, and tracks it.
func (s *Service) Grab(ctx context.Context, mediaID int64, r model.Release) (int64, error) {
	return s.grab(ctx, []int64{mediaID}, false, r)
}

// grab tracks one download covering the given media, the first being primary.
// A pack is split between its books on import, even when only one is wanted.
func (s *Service) grab(ctx context.Context, mediaIDs []int64, pack bool, r model.Release) (int64, error) {
	media, err := s.loadMedia(ctx, mediaIDs)
	if err != nil {
		return 0, err
	}
	protocol := releaseProtocol(r)
	url := cmp.Or(r.MagnetURL, r.DownloadURL)
	if protocol != protocolTorrent {
		url = r.DownloadURL // irc: the request line
	}
	clients, err := s.st.ListDownloadClients(ctx) // ordered by priority, id
	if err != nil {
		return 0, err
	}
	var required int64
	switch row, err := s.st.GetIndexer(ctx, r.IndexerID); {
	case err == nil:
		required = row.DownloadClientID
	case !errors.Is(err, store.ErrNotFound): // the indexer may be gone since the search
		return 0, err
	}
	i, reason := pickClient(clients, required, protocol)
	if i < 0 {
		if reason == "" {
			return 0, ErrNoClient
		}
		return 0, fmt.Errorf("%w: %s", ErrNoClient, reason)
	}
	if url == "" {
		return 0, errors.New("release has no magnet or download URL")
	}
	row := clients[i]
	req := downloadclient.AddRequest{URL: url, DownloadDir: row.DownloadDir}
	switch protocol {
	case protocolUsenet:
		// The client gets the file itself: it may not be able to reach the indexer.
		nzb, err := downloadclient.FetchNZB(ctx, s.hc, url)
		if err != nil {
			return 0, fmt.Errorf("%w: %s: %w", ErrClient, row.Name, err)
		}
		req = downloadclient.AddRequest{NZB: nzb, Name: r.Title}
	case protocolIRC:
		req = downloadclient.AddRequest{IRC: &downloadclient.IRCRequest{
			IndexerID: r.IndexerID, Bot: r.Bot, Line: url, File: r.Title, Size: r.Size,
		}}
	}
	data := map[string]any{"indexer": r.Indexer, "indexerId": r.IndexerID, "size": r.Size, "client": row.Name}
	if guid := publicGUID(r); guid != "" {
		data["guid"] = guid
	}
	return s.send(ctx, row, req, media, pack, store.Download{
		ReleaseTitle: r.Title, Indexer: r.Indexer, GUID: r.GUID, Protocol: r.Protocol, Size: r.Size, InfoURL: infoURL(r),
	}, data)
}

func (s *Service) loadMedia(ctx context.Context, ids []int64) ([]*store.BookMedia, error) {
	media := make([]*store.BookMedia, len(ids))
	for i, id := range ids {
		m, err := s.st.GetMedia(ctx, id)
		if err != nil {
			return nil, err
		}
		media[i] = m
	}
	return media, nil
}

// send gives a download to a client and tracks it for the media, the first
// being primary. download describes what is being fetched; data goes into the
// media's history.
func (s *Service) send(ctx context.Context, row store.DownloadClient, req downloadclient.AddRequest,
	media []*store.BookMedia, pack bool, download store.Download, data map[string]any) (int64, error) {
	client, err := s.client(row)
	if err != nil {
		return 0, fmt.Errorf("%w: %s: %w", ErrClient, row.Name, err)
	}
	id, err := client.Add(ctx, req)
	if err != nil {
		return 0, fmt.Errorf("%w: %s: %w", ErrClient, row.Name, err)
	}
	mediaIDs := make([]int64, len(media))
	for i, m := range media {
		mediaIDs[i] = m.ID
	}

	// The client has the download now: record it even if the caller gave up.
	ctx = context.WithoutCancel(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	active, err := s.st.ActiveDownloads(ctx)
	if err != nil {
		return 0, err
	}
	covered, err := s.st.DownloadMedia(ctx, active)
	if err != nil {
		return 0, err
	}
	for _, d := range active {
		if d.DownloadClientID == row.ID && d.ClientItemID == id && slices.Contains(covered[d.ID], mediaIDs[0]) {
			return d.ID, nil
		}
	}
	download.MediaID, download.DownloadClientID, download.ClientItemID = mediaIDs[0], row.ID, id
	download.Status = model.DownloadQueued
	if err := s.st.CreateDownload(ctx, &download); err != nil {
		return 0, err
	}
	if pack || len(mediaIDs) > 1 {
		if err := s.st.SetDownloadMedia(ctx, download.ID, mediaIDs); err != nil {
			return 0, err
		}
	}
	s.publish(ctx, download, mediaIDs)
	data["downloadId"], data["protocol"] = download.ID, download.Protocol
	if download.InfoURL != "" {
		data["infoUrl"] = download.InfoURL
	}
	for _, m := range media {
		if err := s.st.SetMediaStatus(ctx, m.ID, store.MediaDownloading); err != nil {
			return 0, err
		}
		s.history(ctx, m, "grabbed", download.ReleaseTitle, data)
	}
	return download.ID, nil
}

func (s *Service) client(row store.DownloadClient) (downloadclient.Client, error) {
	if row.Kind == downloadclient.KindIRC {
		return NewIRCClient(s.IRC, s.st, row)
	}
	return downloadclient.New(downloadclient.Config{
		ID: row.ID, Name: row.Name, Kind: row.Kind, Host: row.Host, Port: row.Port, UseTLS: row.UseTLS, URLBase: row.URLBase,
		Username: row.Username, Password: row.Password, APIKey: row.APIKey, Label: cmp.Or(row.Label, downloadclient.DefaultLabel),
		DownloadDir: row.DownloadDir,
	}, s.hc)
}

// history records an event; a failure is logged, not returned.
func (s *Service) history(ctx context.Context, media *store.BookMedia, event, sourceTitle string, data map[string]any) {
	err := s.st.AddHistory(ctx, &store.HistoryEvent{
		BookID: media.BookID, MediaID: media.ID, MediaType: media.MediaType,
		Event: event, SourceTitle: sourceTitle, Data: data,
	})
	if err != nil {
		s.logger.Warn("recording history", "event", event, "media", media.ID, "error", err)
	}
}
