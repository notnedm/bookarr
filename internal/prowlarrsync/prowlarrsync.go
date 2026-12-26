// Package prowlarrsync imports the indexers configured in Prowlarr into
// Bookarr as Torznab indexers and keeps them in sync, so Prowlarr only has to
// be connected once.
package prowlarrsync

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/notnedm/bookarr/internal/indexer"
	"github.com/notnedm/bookarr/internal/store"
)

const (
	protocolTorrent = "torrent"
	protocolUsenet  = "usenet"

	nameSuffix      = " (Prowlarr)"
	defaultPriority = 25
)

// RemoteIndexer is one indexer as configured in Prowlarr, with its sync state.
type RemoteIndexer struct {
	ID               int64    `json:"id"` // Prowlarr indexer id
	Name             string   `json:"name"`
	Protocol         string   `json:"protocol"` // torrent|usenet
	Privacy          string   `json:"privacy"`  // public|semiPrivate|private
	Enabled          bool     `json:"enabled"`  // enabled in Prowlarr
	Tags             []string `json:"tags"`     // tag labels
	BookCategories   []int    `json:"bookCategories"`
	Eligible         bool     `json:"eligible"`         // would be synced under current settings
	Reason           string   `json:"reason,omitempty"` // why not eligible
	BookarrIndexerID int64    `json:"bookarrIndexerId,omitempty"`
}

// Result summarises one sync run.
type Result struct {
	Added   int `json:"added"`
	Updated int `json:"updated"`
	Removed int `json:"removed"`
	Skipped int `json:"skipped"`
}

// Service syncs Prowlarr indexers.
type Service struct {
	st     *store.Store
	hc     *http.Client
	logger *slog.Logger
	mu     sync.Mutex // serialises Sync
}

// New returns a sync service.
func New(st *store.Store, hc *http.Client, logger *slog.Logger) *Service {
	return &Service{st: st, hc: hc, logger: logger}
}

// Test checks the connection and API key of cfg.
func (s *Service) Test(ctx context.Context, cfg store.Prowlarr) (version string, err error) {
	c, err := s.client(cfg)
	if err != nil {
		return "", err
	}
	return c.version(ctx)
}

// remote lists Prowlarr's indexers with their eligibility under cfg.
func (c *client) remote(ctx context.Context, cfg store.Prowlarr) ([]RemoteIndexer, error) {
	labels := map[int64]string{}
	if err := getList(ctx, c, "/api/v1/tag", func(t apiTag) { labels[t.ID] = t.Label }); err != nil {
		return nil, err
	}
	out := []RemoteIndexer{}
	err := getList(ctx, c, "/api/v1/indexer", func(a apiIndexer) {
		r := RemoteIndexer{
			ID: a.ID, Name: a.Name, Protocol: a.Protocol, Privacy: a.Privacy, Enabled: a.Enable,
			Tags: []string{}, BookCategories: bookCategories([]int{}, a.Capabilities.Categories),
		}
		for _, id := range a.Tags {
			if label, ok := labels[id]; ok {
				r.Tags = append(r.Tags, label)
			}
		}
		slices.Sort(r.BookCategories)
		r.BookCategories = slices.Compact(r.BookCategories)
		r.Reason = ineligible(r, cfg)
		r.Eligible = r.Reason == ""
		out = append(out, r)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// bookCategories appends the book category ids of cats and their subcategories.
func bookCategories(out []int, cats []apiCategory) []int {
	for _, c := range cats {
		if (c.ID >= indexer.CatBooks && c.ID < indexer.CatBooks+1000) || c.ID == indexer.CatAudiobook {
			out = append(out, c.ID)
		}
		out = bookCategories(out, c.SubCategories)
	}
	return out
}

// ineligible is why r is not synced under cfg, "" when it is.
func ineligible(r RemoteIndexer, cfg store.Prowlarr) string {
	switch {
	case !r.Enabled:
		return "disabled in Prowlarr"
	case r.Protocol != protocolTorrent && !(r.Protocol == protocolUsenet && cfg.IncludeUsenet):
		return "usenet indexers are not synced"
	case len(r.BookCategories) == 0:
		return "no book categories"
	case len(cfg.Tags) > 0 && !slices.ContainsFunc(cfg.Tags, func(want string) bool {
		return slices.ContainsFunc(r.Tags, func(have string) bool { return strings.EqualFold(want, have) })
	}):
		return "missing tag: " + strings.Join(cfg.Tags, ", ")
	}
	return ""
}

// Indexers lists Prowlarr's indexers with their eligibility and sync state.
func (s *Service) Indexers(ctx context.Context) ([]RemoteIndexer, error) {
	cfg, err := s.st.Prowlarr(ctx)
	if err != nil {
		return nil, err
	}
	c, err := s.client(cfg)
	if err != nil {
		return nil, err
	}
	out, err := c.remote(ctx, cfg)
	if err != nil {
		return nil, err
	}
	rows, err := s.st.ListIndexers(ctx)
	if err != nil {
		return nil, err
	}
	ids := map[int64]int64{}
	for _, row := range rows {
		if row.ManagedBy == store.ManagedByProwlarr {
			ids[row.ProwlarrID] = row.ID
		}
	}
	for i := range out {
		out[i].BookarrIndexerID = ids[out[i].ID]
	}
	return out, nil
}

// Sync imports/updates eligible indexers and removes managed ones that are no
// longer eligible. A no-op when no URL/API key is configured.
func (s *Service) Sync(ctx context.Context) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Read under the lock: a queued run must use the newest settings.
	cfg, err := s.st.Prowlarr(ctx)
	if err != nil {
		return Result{}, err
	}
	c, err := s.client(cfg)
	if errors.Is(err, ErrNotConfigured) {
		return Result{}, nil
	}
	if err != nil {
		return Result{}, err
	}
	remote, err := c.remote(ctx, cfg)
	if err != nil {
		return Result{}, err
	}

	var res Result
	want := make([]store.Indexer, 0, len(remote))
	for _, r := range remote {
		if !r.Eligible {
			res.Skipped++
			continue
		}
		// Prowlarr serves Newznab, not Torznab, for usenet indexers; the kind
		// is what marks their releases as usenet.
		kind := "torznab"
		if r.Protocol == protocolUsenet {
			kind = "newznab"
		}
		want = append(want, store.Indexer{
			Name: r.Name + nameSuffix, Kind: kind, BaseURL: c.base + "/" + strconv.FormatInt(r.ID, 10) + "/",
			APIKey: cfg.APIKey, Categories: r.BookCategories, Enabled: true, Priority: defaultPriority,
			ManagedBy: store.ManagedByProwlarr, ProwlarrID: r.ID,
		})
	}
	res.Added, res.Updated, res.Removed, err = s.st.SyncProwlarrIndexers(ctx, want)
	if err != nil {
		return Result{}, err
	}
	s.logger.Info("Prowlarr indexers synced",
		"added", res.Added, "updated", res.Updated, "removed", res.Removed, "skipped", res.Skipped)
	return res, nil
}

// Job is the scheduled sync: Sync when syncEnabled, otherwise nothing.
func (s *Service) Job(ctx context.Context) error {
	cfg, err := s.st.Prowlarr(ctx)
	if err != nil || !cfg.SyncEnabled {
		return err
	}
	_, err = s.Sync(ctx) // a no-op when unconfigured
	return err
}
