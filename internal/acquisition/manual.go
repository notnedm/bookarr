package acquisition

import (
	"context"
	"errors"
	"fmt"

	"github.com/notnedm/bookarr/internal/downloadclient"
	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// ErrNotImportable means a download has no finished files to import by hand.
var ErrNotImportable = errors.New("download cannot be imported")

type importKey int64

// located is a finished download and where its files are.
type located struct {
	completed
	covered []int64
}

func (s *Service) locate(ctx context.Context, id int64) (located, error) {
	var l located
	d, err := s.st.GetDownload(ctx, id)
	if err != nil {
		return l, err
	}
	if d.Status != model.DownloadCompleted && d.Status != model.DownloadImportBlocked {
		return l, fmt.Errorf("%w: it is %s", ErrNotImportable, d.Status)
	}
	if d.DownloadClientID == 0 {
		return l, fmt.Errorf("%w: %s", ErrNotImportable, clientRemoved)
	}
	row, err := s.st.GetDownloadClient(ctx, d.DownloadClientID)
	if err != nil {
		return l, err
	}
	client, err := s.client(*row)
	var item *downloadclient.Item
	if err == nil {
		item, err = client.Lookup(ctx, d.ClientItemID)
	}
	switch {
	case errors.Is(err, downloadclient.ErrNotFound):
		return l, fmt.Errorf("%w: it was removed from the download client", ErrNotImportable)
	case err != nil:
		return l, fmt.Errorf("%w: %s: %w", ErrClient, row.Name, err)
	case item.Progress < 1:
		return l, fmt.Errorf("%w: it has not finished", ErrNotImportable)
	case item.ContentPath == "":
		return l, fmt.Errorf("%w: the client did not report a content path", ErrNotImportable)
	}
	covered, err := s.st.DownloadMedia(ctx, []store.Download{*d})
	if err != nil {
		return l, err
	}
	l.completed = completed{download: *d, row: *row, client: client,
		path: localPath(item.ContentPath, row.RemotePath, row.LocalPath)}
	l.covered = covered[d.ID]
	return l, nil
}

// ReviewDownload lists the files of a completed or blocked download with the
// books they can be assigned to.
func (s *Service) ReviewDownload(ctx context.Context, id int64) (*library.ImportReview, error) {
	l, err := s.locate(ctx, id)
	if err != nil {
		return nil, err
	}
	review, err := s.lib.ReviewDownload(ctx, l.path, l.covered)
	if err != nil {
		return nil, err
	}
	review.DownloadID, review.Title = id, l.download.ReleaseTitle
	return review, nil
}

// PreviewImport shows where the assignments would put a download's files.
func (s *Service) PreviewImport(ctx context.Context, id int64, assignments []library.Assignment, skip []string) (*library.ImportPreview, error) {
	l, err := s.locate(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.lib.PreviewAssignments(ctx, l.path, l.covered, assignments, skip)
}

// ImportAssignments imports a download as assigned by the user. It stays
// blocked while files are neither assigned nor skipped; once imported, covered
// media that got nothing go back to missing.
func (s *Service) ImportAssignments(ctx context.Context, id int64, assignments []library.Assignment, skip []string) error {
	if _, busy := s.searching.LoadOrStore(importKey(id), struct{}{}); busy {
		return fmt.Errorf("%w: it is already being imported", ErrNotImportable)
	}
	defer s.searching.Delete(importKey(id))
	l, err := s.locate(ctx, id)
	if err != nil {
		return err
	}
	complete, err := s.lib.ImportAssignments(library.WithDownload(ctx, id), l.path, l.covered, assignments, skip)
	if err != nil || !complete {
		return err
	}

	ctx = context.WithoutCancel(ctx)
	if err := s.markImported(ctx, l.completed); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, mediaID := range l.covered {
		if err := s.resetMedia(ctx, mediaID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	return nil
}
