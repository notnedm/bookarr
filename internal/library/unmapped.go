package library

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/notnedm/bookarr/internal/store"
)

const unmappedScanTimeout = 10 * time.Minute

// ErrNotDeletable means a path is not an unmapped folder that may be removed.
var ErrNotDeletable = errors.New("folder cannot be deleted")

// UnmatchedCount is the number of folders Unmapped listed when it last ran; 0
// before it has.
func (s *Service) UnmatchedCount() int { return int(s.unmatched.Load()) }

// RefreshUnmapped updates UnmatchedCount in the background. Calls made while a
// scan is waiting to start are served by that scan.
func (s *Service) RefreshUnmapped() {
	if s.unmappedPending.Swap(true) {
		return
	}
	go func() {
		s.unmappedMu.Lock()
		defer s.unmappedMu.Unlock()
		s.unmappedPending.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), unmappedScanTimeout)
		defer cancel()
		if _, err := s.Unmapped(ctx); err != nil {
			s.logger.Warn("library: listing unmapped folders", "error", err)
		}
	}()
}

// DeleteUnmapped removes a folder from disk and returns how many files and
// bytes went with it. path must be exactly one Unmapped lists right now and
// hold nothing the library tracks; otherwise ErrNotDeletable is returned.
func (s *Service) DeleteUnmapped(ctx context.Context, path string) (files int, size int64, err error) {
	// No import may put files there between the checks and the removal.
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	folders, err := s.Unmapped(ctx)
	if err != nil {
		return 0, 0, err
	}
	if !slices.ContainsFunc(folders, func(f UnmappedFolder) bool { return f.Path == path }) {
		return 0, 0, fmt.Errorf("%w: %s is not an unmapped folder", ErrNotDeletable, path)
	}
	if err := s.checkDeletable(ctx, path); err != nil {
		return 0, 0, err
	}
	err = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		files++
		size += info.Size()
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	roots, err := s.st.ListRootFolders(ctx)
	if err != nil {
		return 0, 0, err
	}
	if err := os.RemoveAll(path); err != nil {
		return 0, 0, err
	}
	prune(filepath.Dir(path), roots) // an emptied author or series folder
	s.logger.Info("library: deleted unmapped folder", "path", path, "files", files, "bytes", size)
	s.RefreshUnmapped()
	return files, size, nil
}

// checkDeletable refuses a folder that contains a root folder, the data
// directory, a book's folder or a tracked file, or lies inside a book's folder,
// under either spelling of a symlinked path.
func (s *Service) checkDeletable(ctx context.Context, path string) error {
	realDir := realPath(path)
	covers := func(p string) bool {
		if p == path || within(path, p) {
			return true
		}
		resolved := realPath(p)
		return resolved == realDir || within(realDir, resolved)
	}
	roots, err := s.st.ListRootFolders(ctx)
	if err != nil {
		return err
	}
	for _, r := range roots {
		if covers(filepath.Clean(r.Path)) {
			return fmt.Errorf("%w: %s contains the root folder %s", ErrNotDeletable, path, r.Path)
		}
	}
	if s.DataDir != "" {
		data, err := filepath.Abs(s.DataDir)
		if err != nil {
			return err
		}
		if covers(data) {
			return fmt.Errorf("%w: %s contains the Bookarr data directory", ErrNotDeletable, path)
		}
	}
	media, err := s.st.ListMedia(ctx)
	if err != nil {
		return err
	}
	ids := make([]int64, len(media))
	for i, m := range media {
		ids[i] = m.ID
		if m.Path == "" {
			continue
		}
		book := filepath.Clean(m.Path)
		// A book recorded at or above a root folder does not own everything
		// below it.
		aboveRoot := slices.ContainsFunc(roots, func(r store.RootFolder) bool {
			root := filepath.Clean(r.Path)
			return book == root || within(book, root)
		})
		if covers(book) || !aboveRoot && (within(book, path) || within(realPath(book), realDir)) {
			return fmt.Errorf("%w: %s belongs to a book in the library", ErrNotDeletable, path)
		}
	}
	tracked, err := s.st.FilesByMediaIDs(ctx, ids)
	if err != nil {
		return err
	}
	seen := map[string]bool{} // folders already found to be outside
	for _, list := range tracked {
		for _, f := range list {
			dir := filepath.Dir(f.Path)
			if seen[dir] {
				continue
			}
			if covers(dir) {
				return fmt.Errorf("%w: %s holds files of a book in the library", ErrNotDeletable, path)
			}
			seen[dir] = true
		}
	}
	return nil
}
