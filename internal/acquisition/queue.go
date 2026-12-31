package acquisition

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/downloadclient"
	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/notify"
	"github.com/notnedm/bookarr/internal/store"
)

const (
	searchPause = 2 * time.Second

	// vanishPolls is how many consecutive polls a download must be missing
	// from its client before it counts as gone.
	vanishPolls = 3
	// stallTimeout is how long a download may make no progress.
	stallTimeout = 6 * time.Hour

	clientRemoved  = "download client was removed"
	clientDisabled = "download client is disabled"
)

// watch is the in-memory state of one tracked download.
type watch struct {
	misses   int
	progress float64
	since    time.Time // when progress last changed; zero while not downloading
}

// failure is a failed download of a media.
type failure struct {
	mediaID int64
	reason  string
}

// completed is a finished download waiting to be imported.
type completed struct {
	download store.Download
	media    []int64 // covered media, primary first
	pack     bool
	row      store.DownloadClient
	client   downloadclient.Client
	path     string // local content path, "" when the client reported none
}

// PollQueue refreshes the tracked downloads from their clients, imports the
// finished ones and handles failures.
func (s *Service) PollQueue(ctx context.Context) error {
	ready, failed, err := s.syncQueue(ctx)
	errs := []error{err}
	// Imports and searches run outside the queue lock: they can take long.
	for _, c := range ready {
		if ctx.Err() != nil {
			break
		}
		errs = append(errs, s.importCompleted(ctx, c))
	}
	if len(failed) > 0 {
		settings, err := s.st.Acquisition(ctx)
		errs = append(errs, err)
		for _, f := range failed {
			if ctx.Err() != nil {
				break
			}
			if settings.RetryFailed {
				grabbed, err := s.AutoSearch(ctx, f.mediaID)
				if err != nil {
					s.logger.Warn("searching again after failed download", "media", f.mediaID, "error", err)
				}
				if grabbed {
					continue
				}
			}
			errs = append(errs, s.failRequests(ctx, f))
		}
	}
	return errors.Join(errs...)
}

// failRequests marks the approved requests of a media failed, unless another
// download or search for it is under way.
func (s *Service) failRequests(ctx context.Context, f failure) error {
	if _, busy := s.searching.Load(f.mediaID); busy || ctx.Err() != nil {
		return nil
	}
	active, err := s.st.ActiveDownloadsByMediaIDs(ctx, []int64{f.mediaID})
	if err != nil || len(active) > 0 {
		return err
	}
	media, err := s.st.GetMedia(ctx, f.mediaID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.st.TransitionRequests(ctx, media.BookID, media.MediaType, model.RequestFailed, f.reason, model.RequestApproved)
}

// syncQueue updates the download rows and returns the downloads ready to
// import and those that failed.
func (s *Service) syncQueue(ctx context.Context) (ready []completed, failed []failure, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Rows are read before the clients are asked, so every row's torrent had
	// been added by then.
	active, err := s.st.ActiveDownloads(ctx)
	if err != nil {
		return nil, nil, err
	}
	var errs []error
	covered, err := s.st.DownloadMedia(ctx, active)
	if err != nil {
		return nil, nil, err
	}
	byClient := map[int64][]store.Download{}
	tracked := make(map[int64]bool, len(active))
	for _, d := range active {
		switch {
		case d.Status == model.DownloadImportBlocked: // waits for the user
		case d.DownloadClientID == 0:
			d.Status, d.Error, d.Message, d.ETASeconds = model.DownloadImportBlocked, clientRemoved, "", 0
			errs = append(errs, s.save(ctx, &d))
			s.alert(ctx, notify.ImportBlocked, d)
		default:
			tracked[d.ID] = true
			byClient[d.DownloadClientID] = append(byClient[d.DownloadClientID], d)
		}
	}
	for id := range s.watches {
		if !tracked[id] {
			delete(s.watches, id)
		}
	}
	if len(byClient) == 0 {
		return nil, nil, errors.Join(errs...)
	}
	rows, err := s.st.ListDownloadClients(ctx)
	if err != nil {
		return nil, nil, errors.Join(append(errs, err)...)
	}

	for _, row := range rows {
		downloads := byClient[row.ID]
		if len(downloads) == 0 {
			continue
		}
		if !row.Enabled {
			for _, d := range downloads {
				delete(s.watches, d.ID)
				if d.Error != clientDisabled {
					d.Error, d.Message, d.ETASeconds = clientDisabled, "", 0
					errs = append(errs, s.save(ctx, &d))
				}
			}
			continue
		}
		client, err := s.client(row)
		var items []downloadclient.Item
		if err == nil {
			items, err = client.Items(ctx)
		}
		if err != nil {
			s.logger.Warn("download client unavailable", "client", row.Name, "error", err)
			for _, d := range downloads {
				delete(s.watches, d.ID)
			}
			continue
		}
		byHash := make(map[string]downloadclient.Item, len(items))
		for _, item := range items {
			byHash[strings.ToLower(item.ID)] = item
		}

		// A client listing nothing while several downloads are expected is
		// more likely still starting up than emptied.
		suspect := len(items) == 0 && len(downloads) > 1
		for _, d := range downloads {
			item, found := byHash[strings.ToLower(d.ClientItemID)]
			if !found {
				// Items is filtered by label, which the user may have changed.
				other, err := client.Lookup(ctx, d.ClientItemID)
				switch {
				case err == nil:
					item, found = *other, true
				case !errors.Is(err, downloadclient.ErrNotFound):
					s.logger.Warn("looking up download", "client", row.Name, "release", d.ReleaseTitle, "error", err)
					delete(s.watches, d.ID)
					continue
				case suspect:
					delete(s.watches, d.ID)
					continue
				}
			}
			w := s.watches[d.ID]
			if found {
				w.misses = 0
			} else if w.misses++; w.misses < vanishPolls {
				s.watches[d.ID] = w
				continue
			}
			done := found && item.Progress >= 1
			switch {
			case !found && (d.Status == model.DownloadCompleted || d.Status == model.DownloadImporting):
				d.Status, d.Error, d.Message = model.DownloadImportBlocked, "download was removed from the client before it could be imported", ""
				errs = append(errs, s.save(ctx, &d))
				s.alert(ctx, notify.ImportBlocked, d)
			case !found:
				failed, err = s.fail(ctx, d, covered[d.ID], "download disappeared from the client", failed)
				errs = append(errs, err)
			case !done && item.Status == "error":
				reason := item.Error
				if reason == "" {
					reason = "the download client reported an error"
				}
				failed, err = s.fail(ctx, d, covered[d.ID], reason, failed)
				errs = append(errs, err)
			case done && (item.Status == "seeding" || item.Status == "completed" || item.Status == "error"):
				d.Status, d.Progress, d.ETASeconds, d.Error, d.Message = model.DownloadImporting, 1, 0, "", ""
				if item.Size > 0 {
					d.Size = item.Size
				}
				if err := s.save(ctx, &d); err != nil {
					errs = append(errs, err)
					continue
				}
				path := ""
				if item.ContentPath != "" {
					path = localPath(item.ContentPath, row.RemotePath, row.LocalPath)
				}
				pack, err := s.st.IsPackDownload(ctx, d.ID)
				if err != nil {
					errs = append(errs, err)
					continue
				}
				ready = append(ready, completed{download: d, media: covered[d.ID], pack: pack, row: row, client: client, path: path})
			default:
				next := d
				switch item.Status {
				case "queued":
					next.Status = model.DownloadQueued
				case "paused":
					next.Status = model.DownloadPaused
				default:
					next.Status = model.DownloadDownloading
				}
				next.Progress, next.ETASeconds, next.Error, next.Message = item.Progress, item.ETASeconds, item.Error, item.Message
				if item.Size > 0 {
					next.Size = item.Size
				}
				if done || next.Status != model.DownloadDownloading {
					w.since = time.Time{}
				} else if now := s.now(); w.since.IsZero() || w.progress != item.Progress {
					w.progress, w.since = item.Progress, now
				} else if now.Sub(w.since) >= stallTimeout {
					failed, err = s.fail(ctx, next, covered[d.ID], "download stalled: no progress for 6 hours", failed)
					errs = append(errs, err)
					continue
				}
				s.watches[d.ID] = w
				if next != d {
					errs = append(errs, s.save(ctx, &next))
				}
			}
		}
	}
	return ready, failed, errors.Join(errs...)
}

// save updates a download row, ignoring one that has been deleted meanwhile.
func (s *Service) save(ctx context.Context, d *store.Download) error {
	switch err := s.st.UpdateDownload(ctx, d); {
	case errors.Is(err, store.ErrNotFound):
		return nil
	case err != nil:
		return err
	}
	s.publish(ctx, *d, nil)
	return nil
}

// fail marks a download failed, blocklists its release for every covered media
// and appends them to failed.
func (s *Service) fail(ctx context.Context, d store.Download, mediaIDs []int64, reason string, failed []failure) ([]failure, error) {
	delete(s.watches, d.ID)
	d.Status, d.Error, d.Message, d.ETASeconds = model.DownloadFailed, reason, "", 0
	if err := s.save(ctx, &d); err != nil {
		return failed, err
	}
	s.alert(ctx, notify.DownloadFailed, d)
	for _, mediaID := range mediaIDs {
		if err := s.blocklist(ctx, d, mediaID, reason); err != nil {
			return failed, err
		}
		if err := s.resetMedia(ctx, mediaID); err != nil {
			return failed, err
		}
		media, err := s.st.GetMedia(ctx, mediaID)
		if err != nil {
			return failed, err
		}
		s.history(ctx, media, "downloadFailed", d.ReleaseTitle, map[string]any{"indexer": d.Indexer, "error": reason})
		failed = append(failed, failure{mediaID, reason})
	}
	return failed, nil
}

func (s *Service) blocklist(ctx context.Context, d store.Download, mediaID int64, reason string) error {
	return s.st.AddBlocklist(ctx, &store.BlocklistEntry{
		MediaID: mediaID, GUID: d.GUID, SourceTitle: d.ReleaseTitle, Indexer: d.Indexer, Reason: reason,
	})
}

// resetMedia takes a media out of the downloading state once nothing is being
// downloaded for it.
func (s *Service) resetMedia(ctx context.Context, mediaID int64) error {
	active, err := s.st.ActiveDownloadsByMediaIDs(ctx, []int64{mediaID})
	if err != nil || len(active) > 0 {
		return err
	}
	files, err := s.st.ListFiles(ctx, mediaID)
	if err != nil {
		return err
	}
	status := store.MediaMissing
	if len(files) > 0 {
		status = store.MediaAvailable
	}
	if err := s.st.SetMediaStatus(ctx, mediaID, status); !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return nil
}

// saveResult saves the outcome of an import. The row was read before the
// import, so its primary media, which DetachMedia may have changed, is kept.
func (s *Service) saveResult(ctx context.Context, d store.Download) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.st.GetDownload(ctx, d.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	d.MediaID = current.MediaID
	return s.save(ctx, &d)
}

// DetachMedia stops a pack download covering a media nobody wants any more; the
// download goes on for the others. It does nothing when the download is gone,
// does not cover the media, or covers nothing else.
func (s *Service) DetachMedia(ctx context.Context, downloadID, mediaID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.st.GetDownload(ctx, downloadID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	covered, err := s.st.DownloadMedia(ctx, []store.Download{*d})
	if err != nil {
		return err
	}
	media := covered[downloadID]
	i := slices.Index(media, mediaID)
	if i < 0 || len(media) == 1 {
		return nil
	}
	media = slices.Delete(media, i, i+1)
	if d.MediaID == mediaID {
		d.MediaID = media[0]
	}
	if err := s.st.DetachDownloadMedia(ctx, downloadID, mediaID, media[0]); err != nil {
		return err
	}
	s.forget(downloadID)
	s.publish(ctx, *d, media)
	return s.resetMedia(ctx, mediaID)
}

// importCompleted hands a finished download to the library. An import failure
// blocks the download rather than failing the job.
func (s *Service) importCompleted(ctx context.Context, c completed) error {
	d := c.download
	var (
		imported int
		err      error
	)
	switch {
	case len(c.media) == 0:
		err = errors.New("the book was removed from the library")
	case c.path == "":
		err = errors.New("the download client did not report a content path")
	default:
		if c.pack {
			imported, err = s.lib.ImportPack(ctx, d.ID, c.path, c.media)
		} else {
			imported, err = s.lib.ImportDownload(library.WithDownload(ctx, d.ID), c.media[0], c.path)
		}
		// A retried pack may find everything already imported.
		if err == nil && imported == 0 && !c.pack {
			err = fmt.Errorf("no importable files found in %s", c.path)
		}
	}
	if err != nil && ctx.Err() != nil {
		return nil // interrupted by shutdown: the row stays "importing" and is retried
	}
	// The import has happened (or failed): record it even during shutdown.
	ctx = context.WithoutCancel(ctx)
	if err != nil {
		s.logger.Warn("import failed", "release", d.ReleaseTitle, "path", c.path, "error", err)
		d.Status, d.Error = model.DownloadImportBlocked, err.Error()
		if len(c.media) > 0 {
			media, merr := s.st.GetMedia(ctx, c.media[0])
			if merr == nil {
				s.history(ctx, media, "importFailed", d.ReleaseTitle, map[string]any{"error": err.Error(), "path": c.path})
			} else if !errors.Is(merr, store.ErrNotFound) {
				return errors.Join(merr, s.saveResult(ctx, d))
			}
		}
		s.alert(ctx, notify.ImportBlocked, d)
		return s.saveResult(ctx, d)
	}
	return s.markImported(ctx, c)
}

// markImported records a finished import and tidies up the client.
func (s *Service) markImported(ctx context.Context, c completed) error {
	d := c.download
	now := time.Now().UTC()
	d.Status, d.Error, d.ImportedAt = model.DownloadImported, "", &now
	if err := s.saveResult(ctx, d); err != nil {
		return err
	}
	if c.row.RemoveOnImport {
		// A torrent's data may still be seeding; usenet and IRC downloads have
		// no further use once imported.
		deleteData := downloadclient.Protocol(c.row.Kind) != protocolTorrent
		if err := c.client.Remove(ctx, d.ClientItemID, deleteData); err != nil {
			s.logger.Warn("removing imported download from client", "client", c.row.Name, "release", d.ReleaseTitle, "error", err)
		}
	}
	return nil
}

// localPath translates a path reported by a download client by replacing the
// remote prefix with the local one.
func localPath(path, remote, local string) string {
	if remote == "" || local == "" {
		return path
	}
	rest, ok := strings.CutPrefix(path, strings.TrimRight(remote, `/\`))
	if !ok || (rest != "" && rest[0] != '/' && rest[0] != '\\') {
		return path
	}
	if strings.Contains(remote, `\`) { // Windows client
		rest = strings.ReplaceAll(rest, `\`, "/")
	}
	return filepath.Join(local, rest)
}

// SearchMissing searches for every monitored media that is missing, or
// available below its profile's cutoff, one at a time.
func (s *Service) SearchMissing(ctx context.Context) error {
	media, err := s.st.ListMonitoredMedia(ctx, store.MediaMissing, store.MediaAvailable)
	if err != nil {
		return err
	}
	var first error
	searched, failed := 0, 0
	// pause spaces the searches out; it fails once ctx is done.
	pause := func() error {
		if searched > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(searchPause):
			}
		}
		searched++
		return ctx.Err()
	}
	failure := func(err error, kind string, id int64) {
		s.logger.Warn("automatic search failed", kind, id, "error", err)
		if failed++; first == nil {
			first = err
		}
	}

	bookIDs := make([]int64, len(media))
	for i := range media {
		bookIDs[i] = media[i].BookID
	}
	memberships, err := s.st.SeriesForBooks(ctx, bookIDs)
	if err != nil {
		return err
	}

	// Packs first: one download can fill several books of a series.
	for _, k := range missingSeries(media, memberships) {
		if err := pause(); err != nil {
			return err
		}
		t, err := s.seriesTarget(ctx, k.id, k.mt)
		if err == nil {
			err = s.grabPack(ctx, t, k.mt)
		}
		if err != nil {
			failure(err, "series", k.id)
		}
	}

	ids := make([]int64, len(media))
	for i := range media {
		ids[i] = media[i].ID
	}
	active, err := s.st.ActiveDownloadsByMediaIDs(ctx, ids)
	if err != nil {
		return err
	}
	files, err := s.st.FilesByMediaIDs(ctx, ids)
	if err != nil {
		return err
	}

	// Excluding a book only takes it out of series automation: one that was
	// asked for by itself is still searched.
	excluded := func(bookID int64) bool {
		return slices.ContainsFunc(memberships[bookID], func(bs store.BookSeries) bool { return bs.Excluded })
	}
	var excludedIDs []int64
	for _, id := range bookIDs {
		if excluded(id) {
			excludedIDs = append(excludedIDs, id)
		}
	}
	requests, err := s.st.LatestRequests(ctx, excludedIDs)
	if err != nil {
		return err
	}

	for i := range media {
		m := &media[i]
		if _, ok := active[m.ID]; ok {
			continue
		}
		if excluded(m.BookID) {
			// A fulfilled request is "available"; it still covers upgrades.
			status := requests[m.BookID][m.MediaType].Status
			if status != model.RequestApproved && status != model.RequestAvailable {
				continue
			}
		}
		if m.Status == store.MediaAvailable {
			profile, err := s.profile(ctx, m)
			if err != nil {
				return err
			}
			if _, upgrade := upgradeFrom(target{media: m, profile: profile}, files[m.ID]); len(files[m.ID]) == 0 || !upgrade {
				continue
			}
		}
		if err := pause(); err != nil {
			return err
		}
		if _, err := s.AutoSearch(ctx, m.ID); err != nil {
			failure(err, "media", m.ID)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d searches failed: %w", failed, searched, first)
	}
	return nil
}

// RemoveDownload forgets a download, optionally deleting it (with its data)
// from the client and blocklisting the release.
func (s *Service) RemoveDownload(ctx context.Context, id int64, removeFromClient, blocklist bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.st.GetDownload(ctx, id)
	if err != nil {
		return err
	}
	if removeFromClient && d.DownloadClientID != 0 && d.ClientItemID != "" {
		row, err := s.st.GetDownloadClient(ctx, d.DownloadClientID)
		if err != nil {
			return err
		}
		client, err := s.client(*row)
		if err == nil {
			err = client.Remove(ctx, d.ClientItemID, true)
		}
		if err != nil {
			return fmt.Errorf("%w: %s: %w", ErrClient, row.Name, err)
		}
		ctx = context.WithoutCancel(ctx)
	}
	// Read before the delete cascades to download_media.
	covered, err := s.st.DownloadMedia(ctx, []store.Download{*d})
	if err != nil {
		return err
	}
	if blocklist {
		for _, mediaID := range covered[id] {
			if err := s.blocklist(ctx, *d, mediaID, "removed from the queue"); err != nil {
				return err
			}
		}
	}
	if err := s.st.DeleteDownload(ctx, id); err != nil {
		return err
	}
	delete(s.watches, id) // the id may be reused
	d.Status = downloadRemoved
	s.publish(ctx, *d, append([]int64{}, covered[id]...))
	for _, mediaID := range covered[id] {
		if err := s.resetMedia(ctx, mediaID); err != nil {
			return err
		}
	}
	return nil
}
