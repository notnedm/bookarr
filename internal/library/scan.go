package library

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/parser"
	"github.com/notnedm/bookarr/internal/store"
)

// maxUnmappedDepth bounds how far below a root folder book folders are sought
// (Author/Series/Title).
const maxUnmappedDepth = 3

// ScanMedia reconciles the file records of one media with the disk.
func (s *Service) ScanMedia(ctx context.Context, mediaID int64) error {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	m, err := s.st.GetMedia(ctx, mediaID)
	if err != nil {
		return err
	}
	return s.scanOne(ctx, m, "")
}

// ScanAll scans every media; one failure does not stop the others.
func (s *Service) ScanAll(ctx context.Context) error {
	defer s.RefreshUnmapped()
	// Held throughout so the records loaded here stay current.
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	all, err := s.st.ListMedia(ctx)
	if err != nil {
		return err
	}
	roots, err := s.st.ListRootFolders(ctx)
	if err != nil {
		return err
	}
	ids := make([]int64, len(all))
	for i, m := range all {
		ids[i] = m.ID
	}
	files, err := s.st.FilesByMediaIDs(ctx, ids)
	if err != nil {
		return err
	}
	owned := make(map[string]int64)
	for id, fs := range files {
		for _, f := range fs {
			owned[f.Path] = id
		}
	}
	owners := func(context.Context, []string) (map[string]int64, error) { return owned, nil }

	var errs []error
	for i := range all {
		if err := ctx.Err(); err != nil {
			return err
		}
		m := &all[i]
		found, err := s.scan(ctx, m, roots, all, files[m.ID], owners)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			errs = append(errs, fmt.Errorf("media %d: %w", m.ID, err))
		}
		for _, f := range found {
			owned[f.Path] = m.ID
		}
	}
	return errors.Join(errs...)
}

// ownerLookup maps those of paths that are tracked to their media id; it may
// return more entries than asked for.
type ownerLookup func(ctx context.Context, paths []string) (map[string]int64, error)

// scanOne loads what scan needs for a single media. A new file at ignore is
// not picked up. diskMu is held.
func (s *Service) scanOne(ctx context.Context, m *store.BookMedia, ignore string) error {
	all, err := s.st.ListMedia(ctx)
	if err != nil {
		return err
	}
	roots, err := s.st.ListRootFolders(ctx)
	if err != nil {
		return err
	}
	old, err := s.st.ListFiles(ctx, m.ID)
	if err != nil {
		return err
	}
	_, err = s.scan(ctx, m, roots, all, old, func(ctx context.Context, paths []string) (map[string]int64, error) {
		owned, err := s.st.FileOwners(ctx, paths)
		if err == nil && ignore != "" {
			owned[ignore] = m.ID
		}
		return owned, err
	})
	return err
}

// scan reconciles the records old of media m with the disk and returns the
// media's files. diskMu is held.
func (s *Service) scan(ctx context.Context, m *store.BookMedia, roots []store.RootFolder, all []store.BookMedia,
	old []store.MediaFile, owners ownerLookup) ([]store.MediaFile, error) {
	files := make([]store.MediaFile, 0, len(old))
	known := make(map[string]bool, len(old))
	for _, f := range old {
		info, err := os.Stat(f.Path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			// An unmounted root must not mark the library missing and
			// trigger a mass re-download.
			for _, r := range roots {
				if !within(r.Path, f.Path) {
					continue
				}
				if _, err := os.Stat(r.Path); err != nil {
					return nil, fmt.Errorf("root folder unavailable: %w", err)
				}
			}
			continue
		case err == nil:
			f.Size = info.Size()
		}
		files = append(files, f)
		known[f.Path] = true
	}

	if m.Path != "" {
		added, err := newFiles(ctx, m, roots, all, known, owners)
		if err != nil {
			return nil, err
		}
		files = append(files, added...)
	}
	if err := s.st.ReplaceFiles(ctx, m.ID, files); err != nil {
		return nil, err
	}
	status := store.MediaMissing
	if len(files) > 0 {
		status = store.MediaAvailable
	}
	if status == m.Status || m.Status == store.MediaDownloading {
		return files, nil
	}
	// A grab does not take diskMu: re-read before overwriting the status.
	cur, err := s.st.GetMedia(ctx, m.ID)
	if err != nil || cur.Status == store.MediaDownloading {
		return files, err
	}
	return files, s.st.SetMediaStatus(ctx, m.ID, status)
}

// newFiles returns the untracked files of the media's type under its folder.
func newFiles(ctx context.Context, m *store.BookMedia, roots []store.RootFolder, all []store.BookMedia,
	known map[string]bool, owners ownerLookup) ([]store.MediaFile, error) {
	// A root folder, or a folder two books share, says nothing about which
	// book a new file belongs to.
	if slices.ContainsFunc(roots, func(r store.RootFolder) bool {
		p := filepath.Clean(r.Path)
		return p == m.Path || within(m.Path, p)
	}) {
		return nil, nil
	}
	if slices.ContainsFunc(all, func(o store.BookMedia) bool {
		return o.ID != m.ID && o.MediaType == m.MediaType && o.Path == m.Path
	}) {
		return nil, nil
	}
	found, err := collect(m.Path, m.MediaType)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, f := range found {
		if !known[f.path] {
			paths = append(paths, f.path)
		}
	}
	if len(paths) == 0 {
		return nil, nil
	}
	owned, err := owners(ctx, paths)
	if err != nil {
		return nil, err
	}
	var out []store.MediaFile
	for _, f := range found {
		if _, taken := owned[f.path]; !taken && !known[f.path] {
			out = append(out, store.MediaFile{Path: f.path, Size: f.size, Format: f.format})
		}
	}
	return out, nil
}

// Unmapped lists folders under the root folders that hold books no media
// tracks. Unreadable folders are skipped.
func (s *Service) Unmapped(ctx context.Context) ([]UnmappedFolder, error) {
	roots, err := s.st.ListRootFolders(ctx)
	if err != nil {
		return nil, err
	}
	all, err := s.st.ListMedia(ctx)
	if err != nil {
		return nil, err
	}
	tracked := make(map[string]bool, len(all))
	for _, m := range all {
		if m.Path != "" {
			tracked[filepath.Clean(m.Path)] = true
		}
	}
	for _, r := range roots {
		delete(tracked, filepath.Clean(r.Path))
	}

	out := []UnmappedFolder{}
	for _, r := range roots {
		w := unmappedWalk{root: filepath.Clean(r.Path), mt: r.MediaType, tracked: tracked, out: &out}
		if err := w.walk(ctx, w.root, 0); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(out, func(a, b UnmappedFolder) int { return naturalCompare(a.Path, b.Path) })
	s.unmatched.Store(int64(len(out)))
	return out, nil
}

var discFolderRe = regexp.MustCompile(`(?i)^(cd|dis[ck]|part)[\s._-]*\d+`)

type unmappedWalk struct {
	root    string
	mt      model.MediaType
	tracked map[string]bool
	out     *[]UnmappedFolder
}

func (w unmappedWalk) walk(ctx context.Context, dir string, depth int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.tracked[dir] {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil // missing or unreadable
	}
	var files int
	var size int64
	var dirs, discs []string
	for _, e := range entries {
		name := e.Name()
		switch {
		case strings.HasPrefix(name, "."):
		case e.IsDir() && discFolderRe.MatchString(name):
			discs = append(discs, filepath.Join(dir, name))
		case e.IsDir():
			dirs = append(dirs, filepath.Join(dir, name))
		case e.Type().IsRegular():
			if _, mt, ok := parser.FormatFromPath(name); ok && mt == w.mt {
				if info, err := e.Info(); err == nil {
					files++
					size += info.Size()
				}
			}
		}
	}
	if depth > 0 {
		// Disc folders belong to the book folder above them.
		for _, d := range discs {
			if w.tracked[d] {
				continue
			}
			found, err := collect(d, w.mt)
			if err != nil {
				continue
			}
			for _, f := range found {
				files++
				size += f.size
			}
		}
		discs = nil
		if files > 0 {
			u := UnmappedFolder{Path: dir, Name: filepath.Base(dir), MediaType: w.mt, Files: files, Size: size}
			rel, err := filepath.Rel(w.root, dir)
			if err != nil {
				return err
			}
			u.GuessAuthor, u.GuessTitle = guess(filepath.ToSlash(rel))
			*w.out = append(*w.out, u)
		}
	}
	if depth >= maxUnmappedDepth {
		return nil
	}
	for _, d := range append(dirs, discs...) {
		if err := w.walk(ctx, d, depth+1); err != nil {
			return err
		}
	}
	return nil
}

var (
	bracketTagRe = regexp.MustCompile(`\s*(\[[^\]]*\]|\{[^}]*\}|\(\d{4}\))`)
	positionRe   = regexp.MustCompile(`^\d+(\.\d+)?$`)
)

// guess reads author and title from a path relative to the root folder:
// "Author/[Series/]Title (Year)" or "Author - Title".
func guess(rel string) (author, title string) {
	parts := strings.Split(rel, "/")
	name := parts[len(parts)-1]
	if clean := strings.TrimSpace(bracketTagRe.ReplaceAllString(name, "")); clean != "" {
		name = clean
	}
	left, right, dashed := strings.Cut(name, " - ")
	// "03 - Title" is a series position, not an author.
	if dashed && positionRe.MatchString(left) {
		name, dashed = right, false
	}
	if len(parts) > 1 {
		author = parts[0]
		if dashed && strings.EqualFold(left, author) {
			name = right
		}
		return author, strings.TrimSpace(name)
	}
	if dashed {
		return strings.TrimSpace(left), strings.TrimSpace(right)
	}
	return "", name
}
