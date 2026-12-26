package library

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

var (
	// ErrRenameBusy refuses a rename while the book's files are still changing.
	ErrRenameBusy = errors.New("a download, import or conversion of this book is in progress")
	// ErrRenameConflict is a rename the state of the disk does not allow.
	ErrRenameConflict = errors.New("cannot rename")
)

// RenameItem is one file whose path differs from the naming templates. From and
// To are slash-separated and relative to the root folder.
type RenameItem struct {
	FileID    int64           `json:"fileId"`
	MediaType model.MediaType `json:"mediaType"`
	From      string          `json:"from"`
	To        string          `json:"to"`
}

type renameMove struct {
	item     RenameItem
	mediaID  int64
	src, dst string // absolute
}

type renamePlan struct {
	mm      store.MediaManagement
	roots   []store.RootFolder
	moves   []renameMove
	folders map[int64]string // new folder of every media with a file to move
}

func (p *renamePlan) items() []RenameItem {
	out := make([]RenameItem, len(p.moves))
	for i, m := range p.moves {
		out[i] = m.item
	}
	return out
}

// RenamePlan lists the files of a book that Rename would move.
func (s *Service) RenamePlan(ctx context.Context, bookID int64) ([]RenameItem, error) {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	p, err := s.planRename(ctx, bookID)
	if err != nil {
		return nil, err
	}
	return p.items(), nil
}

// Rename moves the files of a book to where an import would put them today and
// returns what moved. Either every file moves or none does.
func (s *Service) Rename(ctx context.Context, bookID int64) ([]RenameItem, error) {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	p, err := s.planRename(ctx, bookID)
	if err != nil {
		return nil, err
	}
	if err := s.checkRenameIdle(ctx, bookID); err != nil {
		return nil, err
	}
	if len(p.moves) == 0 {
		return []RenameItem{}, nil
	}
	// From here files move: a gone client must not leave them unrecorded.
	ctx = context.WithoutCancel(ctx)

	done, err := moveAll(p.moves, p.mm.FolderChmod)
	if err == nil {
		rows := make([]store.RenamedFile, len(p.moves))
		for i, m := range p.moves {
			rows[i] = store.RenamedFile{ID: m.item.FileID, MediaID: m.mediaID, Path: m.dst}
		}
		err = s.st.RenamePaths(ctx, rows, p.folders)
	}
	if err != nil {
		for _, t := range slices.Backward(done) {
			if back := moveFile(t.dst, t.src); back != nil {
				s.logger.Error("library: undoing rename", "path", t.dst, "error", back)
				err = errors.Join(err, back)
				continue
			}
			prune(filepath.Dir(t.dst), p.roots)
		}
		return nil, fmt.Errorf("library: renaming: %w", err)
	}

	mode, chmod := parseMode(p.mm.FileChmod)
	for _, m := range p.moves {
		if chmod {
			if err := os.Chmod(m.dst, mode); err != nil {
				s.logger.Warn("library: setting file mode", "path", m.dst, "error", err)
			}
		}
		prune(filepath.Dir(m.src), p.roots)
	}
	for mediaID, folder := range p.folders {
		var mt model.MediaType
		var files []map[string]string
		for _, m := range p.moves {
			if m.mediaID == mediaID {
				mt = m.item.MediaType
				files = append(files, map[string]string{"from": m.item.From, "to": m.item.To})
			}
		}
		s.addHistory(ctx, bookID, mediaID, mt, "renamed", filepath.Base(folder), map[string]any{"files": files})
	}
	return p.items(), nil
}

// checkRenameIdle fails with ErrRenameBusy while a download or conversion of
// the book is unfinished. Imports hold diskMu, as the caller does.
func (s *Service) checkRenameIdle(ctx context.Context, bookID int64) error {
	media, err := s.st.MediaByBookIDs(ctx, []int64{bookID})
	if err != nil {
		return err
	}
	ids := make([]int64, len(media[bookID]))
	for i, m := range media[bookID] {
		ids[i] = m.ID
	}
	downloads, err := s.st.ActiveDownloadsByMediaIDs(ctx, ids)
	if err != nil {
		return err
	}
	if len(downloads) > 0 {
		return ErrRenameBusy
	}
	conversions, err := s.st.ConversionStates(ctx)
	if err != nil {
		return err
	}
	for _, c := range conversions {
		if c.Status != model.ConversionFailed && slices.Contains(ids, c.MediaID) {
			return ErrRenameBusy
		}
	}
	return nil
}

// planRename resolves the naming templates for every file of a book. diskMu is
// held.
func (s *Service) planRename(ctx context.Context, bookID int64) (p renamePlan, err error) {
	book, err := s.st.GetBook(ctx, bookID)
	if err != nil {
		return p, err
	}
	media, err := s.st.MediaByBookIDs(ctx, []int64{bookID})
	if err != nil {
		return p, err
	}
	if p.mm, err = s.st.MediaManagement(ctx); err != nil {
		return p, err
	}
	if p.roots, err = s.st.ListRootFolders(ctx); err != nil {
		return p, err
	}
	p.folders = map[int64]string{}
	for _, m := range media[bookID] {
		if err := s.planMediaRename(ctx, &p, book, &m); err != nil {
			return p, err
		}
	}
	return p, nil
}

// planMediaRename adds the moves of one media, naming files as plan does at
// import.
func (s *Service) planMediaRename(ctx context.Context, p *renamePlan, book *store.Book, m *store.BookMedia) error {
	rows, err := s.st.ListFiles(ctx, m.ID)
	if err != nil || len(rows) == 0 {
		return err
	}
	root, err := s.rootFor(ctx, m)
	if err != nil {
		return err
	}
	if info, err := os.Stat(root.Path); err != nil || !info.IsDir() {
		return fmt.Errorf("%w: root folder %s is not accessible", ErrRenameConflict, root.Path)
	}

	type tracked struct {
		row  store.MediaFile
		from string // relative to the root folder that holds the file
		disk diskFile
	}
	ownFolder := removableDir(p.roots, m.Path)
	files := make([]tracked, 0, len(rows))
	for _, row := range rows {
		// Only files inside the library are ours to move.
		i := slices.IndexFunc(p.roots, func(r store.RootFolder) bool { return within(r.Path, row.Path) })
		if i < 0 {
			continue
		}
		if _, err := os.Stat(row.Path); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		from, err := filepath.Rel(p.roots[i].Path, row.Path)
		if err != nil {
			return err
		}
		rel := filepath.Base(row.Path)
		if ownFolder && within(m.Path, row.Path) {
			if rel, err = filepath.Rel(m.Path, row.Path); err != nil {
				return err
			}
		}
		files = append(files, tracked{row: row, from: filepath.ToSlash(from),
			disk: diskFile{path: row.Path, rel: filepath.ToSlash(rel), format: row.Format, size: row.Size}})
	}
	if len(files) == 0 {
		return nil
	}
	slices.SortFunc(files, func(a, b tracked) int { return naturalCompare(a.disk.rel, b.disk.rel) })

	folderTmpl, fileTmpl := p.mm.EbookFolder, p.mm.EbookFile
	format := files[0].row.Format
	if m.MediaType == model.MediaAudiobook {
		folderTmpl, fileTmpl = p.mm.AudiobookFolder, p.mm.AudiobookFile
	} else {
		found := make([]diskFile, len(files))
		for i, f := range files {
			found[i] = f.disk
		}
		best, err := s.pickEbooks(ctx, m, found)
		if err != nil {
			return err
		}
		if len(best) > 0 {
			format = best[0].format
		}
	}
	folder := (nameVars{book: book, format: format}).folder(folderTmpl)
	dest := filepath.Join(root.Path, filepath.FromSlash(folder))

	names := make([]string, len(files))
	for i, f := range files {
		// Without renaming, files keep their place inside the book folder.
		names[i] = f.disk.rel
		if p.mm.RenameFiles {
			v := nameVars{book: book, format: f.row.Format}
			if m.MediaType == model.MediaAudiobook {
				v.part = partSuffix(i+1, len(files))
			}
			names[i] = v.file(fileTmpl, strings.ToLower(filepath.Ext(f.row.Path)))
		}
	}
	// Names must be distinct (two EPUBs of one book). Files already in place
	// claim theirs first, so that a second run changes nothing.
	used := make(map[string]bool, len(files))
	dsts := make([]string, len(files))
	for i, f := range files {
		if dst := filepath.Join(dest, filepath.FromSlash(names[i])); dst == f.row.Path {
			dsts[i], used[strings.ToLower(dst)] = dst, true
		}
	}
	for i, f := range files {
		if dsts[i] != "" {
			continue
		}
		dst := filepath.Join(dest, filepath.FromSlash(names[i]))
		ext := filepath.Ext(dst)
		for n, stem := 2, strings.TrimSuffix(dst, ext); used[strings.ToLower(dst)]; n++ {
			dst = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		}
		dsts[i], used[strings.ToLower(dst)] = dst, true
		if dst == f.row.Path {
			continue
		}
		to, err := filepath.Rel(root.Path, dst)
		if err != nil {
			return err
		}
		p.moves = append(p.moves, renameMove{
			item:    RenameItem{FileID: f.row.ID, MediaType: m.MediaType, From: f.from, To: filepath.ToSlash(to)},
			mediaID: m.ID, src: f.row.Path, dst: dst,
		})
		p.folders[m.ID] = dest
	}
	return nil
}

// moveAll performs the moves without ever overwriting a file. It returns the
// steps taken, in order, for the caller to undo after a failure.
func moveAll(moves []renameMove, folderMode string) (done []transfer, err error) {
	step := func(src, dst string) error {
		if err := moveFile(src, dst); err != nil {
			return err
		}
		done = append(done, transfer{src: src, dst: dst})
		return nil
	}
	targets := make(map[string]int, len(moves))
	for i, m := range moves {
		targets[strings.ToLower(m.dst)] = i
	}
	// A file sitting where another one has to go steps aside first.
	srcs := make([]string, len(moves))
	for i, m := range moves {
		srcs[i] = m.src
		if j, ok := targets[strings.ToLower(m.src)]; ok && j != i {
			srcs[i] = tempName(m.src)
			if err := step(m.src, srcs[i]); err != nil {
				return done, err
			}
		}
	}
	for i, m := range moves {
		// An existing destination is fine only when it is the source under
		// another letter case.
		if _, err := os.Lstat(m.dst); err == nil {
			if !strings.EqualFold(srcs[i], m.dst) || !sameFile(srcs[i], m.dst) {
				return done, fmt.Errorf("%w: %s already exists", ErrRenameConflict, m.item.To)
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return done, err
		}
		if err := mkdirAll(filepath.Dir(m.dst), folderMode); err != nil {
			return done, fmt.Errorf("creating library folder: %w", err)
		}
		if err := step(srcs[i], m.dst); err != nil {
			return done, err
		}
	}
	return done, nil
}

// moveFile renames src to dst, copying when they are on different filesystems.
func moveFile(src, dst string) error {
	err := os.Rename(src, dst)
	if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := copyFile(src, dst); err != nil {
		return err
	}
	if err := os.Chmod(dst, info.Mode().Perm()); err != nil {
		return errors.Join(err, os.Remove(dst))
	}
	if err := os.Remove(src); err != nil {
		return errors.Join(err, os.Remove(dst))
	}
	return nil
}
