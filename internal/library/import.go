package library

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// importTarget is the media an import is for.
type importTarget struct {
	media *store.BookMedia
	book  *store.Book
	// upload is set for a staged upload, which is always moved into place.
	upload *uploadInfo
}

func (s *Service) target(ctx context.Context, mediaID int64) (importTarget, error) {
	m, err := s.st.GetMedia(ctx, mediaID)
	if err != nil {
		return importTarget{}, err
	}
	b, err := s.st.GetBook(ctx, m.BookID)
	if err != nil {
		return importTarget{}, err
	}
	return importTarget{media: m, book: b}, nil
}

type downloadKey struct{}

// WithDownload marks the imports run with ctx as coming from a download, so
// that their history can be traced back to it.
func WithDownload(ctx context.Context, downloadID int64) context.Context {
	return context.WithValue(ctx, downloadKey{}, downloadID)
}

// ImportDownload organises the files at localPath (a file or folder) under the
// media's root folder and returns how many were imported. Files it replaces
// (all previous audiobook files, or ebooks of the same format) are removed.
func (s *Service) ImportDownload(ctx context.Context, mediaID int64, localPath string) (int, error) {
	n, err := s.importDownload(ctx, mediaID, localPath)
	if err == nil && n > 0 {
		s.AfterImport(context.WithoutCancel(ctx), mediaID)
	}
	return n, err
}

func (s *Service) importDownload(ctx context.Context, mediaID int64, localPath string) (int, error) {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	t, err := s.target(ctx, mediaID)
	if err != nil {
		return 0, err
	}
	return s.organise(ctx, t, filepath.Clean(localPath))
}

// ManualImport imports path for a media. A path already inside a root folder
// of that media type is registered where it is; anything else is organised
// like a download. The filesystem root, anything that is or contains a root
// folder, and the data directory are refused.
func (s *Service) ManualImport(ctx context.Context, path string, mediaID int64) (int, error) {
	n, err := s.manualImport(ctx, path, mediaID)
	if err == nil && n > 0 {
		s.AfterImport(context.WithoutCancel(ctx), mediaID)
	}
	return n, err
}

func (s *Service) manualImport(ctx context.Context, path string, mediaID int64) (int, error) {
	if !filepath.IsAbs(path) {
		return 0, fmt.Errorf("import path %q must be absolute", path)
	}
	path = filepath.Clean(path)
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	t, err := s.target(ctx, mediaID)
	if err != nil {
		return 0, err
	}
	roots, err := s.st.ListRootFolders(ctx)
	if err != nil {
		return 0, err
	}
	if err := s.checkImportPath(path, roots); err != nil {
		return 0, err
	}
	var root *store.RootFolder
	for i := range roots {
		r := &roots[i]
		if r.MediaType != t.media.MediaType {
			continue
		}
		// The deepest root folder wins when they are nested.
		if within(r.Path, path) && (root == nil || len(r.Path) > len(root.Path)) {
			root = r
		}
	}
	if root == nil {
		return s.organise(ctx, t, path)
	}

	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	folder := path
	if !info.IsDir() {
		folder = filepath.Dir(path)
		// A loose file in the root, or among other books' files, needs a
		// folder of its own.
		if folder == filepath.Clean(root.Path) {
			return s.organise(ctx, t, path)
		}
		siblings, err := collect(folder, t.media.MediaType)
		if err != nil {
			return 0, err
		}
		stem := func(p string) string { return strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)) }
		if slices.ContainsFunc(siblings, func(f diskFile) bool { return stem(f.path) != stem(path) }) {
			return s.organise(ctx, t, path)
		}
	}
	found, err := collect(folder, t.media.MediaType)
	if err != nil {
		return 0, err
	}
	if len(found) == 0 {
		return 0, fmt.Errorf("no %s files found in %s", t.media.MediaType, path)
	}
	paths := make([]string, len(found))
	for i, f := range found {
		paths[i] = f.path
	}
	owners, err := s.st.FileOwners(ctx, paths)
	if err != nil {
		return 0, err
	}
	var rows []store.MediaFile
	var names []string
	for _, f := range found {
		if owner, ok := owners[f.path]; ok && owner != t.media.ID {
			continue
		}
		rows = append(rows, store.MediaFile{Path: f.path, Size: f.size, Format: f.format})
		names = append(names, f.rel)
	}
	if len(rows) == 0 {
		return 0, fmt.Errorf("the files in %s already belong to another book", path)
	}
	if err := s.st.ReplaceFiles(ctx, t.media.ID, rows); err != nil {
		return 0, err
	}
	return len(rows), s.finishImport(ctx, t, root.ID, folder, path, names)
}

// realPath resolves the symlinks of p, or returns p when that fails.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// checkImportPath rejects paths whose import would sweep up (and in move mode
// relocate) the library or the application's own files.
func (s *Service) checkImportPath(path string, roots []store.RootFolder) error {
	if filepath.Dir(path) == path {
		return fmt.Errorf("cannot import the filesystem root %s; pick a book folder", path)
	}
	// Both spellings, so that a symlink cannot get around the checks.
	forms := []string{path, realPath(path)}
	covers := func(dir, p string) bool { return dir == p || within(dir, p) }
	anyCovers := func(dirs, paths []string) bool {
		return slices.ContainsFunc(dirs, func(d string) bool {
			return slices.ContainsFunc(paths, func(p string) bool { return covers(d, p) })
		})
	}
	for _, r := range roots {
		if anyCovers(forms, []string{filepath.Clean(r.Path), realPath(r.Path)}) {
			return fmt.Errorf("%s is or contains the root folder %s; pick a book folder inside it", path, r.Path)
		}
	}
	if s.DataDir == "" {
		return nil
	}
	abs, err := filepath.Abs(s.DataDir)
	if err != nil {
		return err
	}
	data := []string{abs, realPath(abs)}
	if !anyCovers(data, forms) {
		return nil
	}
	// A root folder kept below the data directory is still library space.
	for _, r := range roots {
		root := []string{filepath.Clean(r.Path), realPath(r.Path)}
		if anyCovers(data, root) && anyCovers(root, forms) {
			return nil
		}
	}
	return fmt.Errorf("%s is inside the Bookarr data directory and cannot be imported", path)
}

// checkSources fails when a file to be imported is tracked by another media,
// which importing would duplicate or, in move mode, take away.
func (s *Service) checkSources(ctx context.Context, mediaID int64, files []diskFile) error {
	roots, err := s.st.ListRootFolders(ctx)
	if err != nil {
		return err
	}
	realRoots := make([]string, len(roots))
	for i, r := range roots {
		realRoots[i] = realPath(r.Path)
	}
	// source maps every spelling a record could use back to the source file.
	source := make(map[string]string, len(files))
	for _, f := range files {
		source[f.path] = f.path
		resolved := realPath(f.path)
		source[resolved] = f.path
		for i, r := range roots {
			if rel, err := filepath.Rel(realRoots[i], resolved); err == nil && within(realRoots[i], resolved) {
				source[filepath.Join(r.Path, rel)] = f.path
			}
		}
	}
	owners, err := s.st.FileOwners(ctx, slices.Collect(maps.Keys(source)))
	if err != nil {
		return err
	}
	for p, owner := range owners {
		if owner != mediaID {
			return fmt.Errorf("%s is already tracked by another book in the library and cannot be imported", source[p])
		}
	}
	return nil
}

// organise transfers the files at source into the library. diskMu is held.
func (s *Service) organise(ctx context.Context, t importTarget, source string) (int, error) {
	found, err := collect(source, t.media.MediaType)
	if err != nil {
		return 0, fmt.Errorf("reading %s: %w", source, err)
	}
	return s.organiseFiles(ctx, t, source, found)
}

// importPlan is where the files of one import would go.
type importPlan struct {
	mm    store.MediaManagement
	root  *store.RootFolder
	dest  string     // the book's folder
	found []diskFile // files to import; dsts[i] is where found[i] goes
	names []string
	dsts  []string
}

// plan resolves destinations without touching the disk or the database, so
// t need not be stored yet.
func (s *Service) plan(ctx context.Context, t importTarget, source string, found []diskFile) (p importPlan, err error) {
	m := t.media
	if m.MediaType == model.MediaEbook {
		if found, err = s.pickEbooks(ctx, m, found); err != nil {
			return p, err
		}
	}
	if len(found) == 0 {
		return p, fmt.Errorf("no %s files found in %s", m.MediaType, source)
	}

	mm, err := s.st.MediaManagement(ctx)
	if err != nil {
		return p, err
	}
	root, err := s.rootFor(ctx, m)
	if err != nil {
		return p, err
	}
	// Creating a missing root would fill the wrong disk when a mount is gone.
	if info, err := os.Stat(root.Path); err != nil || !info.IsDir() {
		return p, fmt.Errorf("root folder %s is not accessible", root.Path)
	}

	folderTmpl, fileTmpl := mm.EbookFolder, mm.EbookFile
	if m.MediaType == model.MediaAudiobook {
		folderTmpl, fileTmpl = mm.AudiobookFolder, mm.AudiobookFile
	}
	vars := nameVars{book: t.book, format: found[0].format}
	dest := filepath.Join(root.Path, filepath.FromSlash(vars.folder(folderTmpl)))

	var names []string
	if mm.RenameFiles {
		names = make([]string, len(found))
		for i, f := range found {
			v := nameVars{book: t.book, format: f.format}
			if m.MediaType == model.MediaAudiobook {
				v.part = partSuffix(i+1, len(found))
			}
			names[i] = v.file(fileTmpl, strings.ToLower(filepath.Ext(f.path)))
		}
	} else {
		names = originalNames(found)
	}

	dsts := make([]string, len(found))
	for i := range found {
		dsts[i] = filepath.Join(dest, filepath.FromSlash(names[i]))
	}
	return importPlan{mm: mm, root: root, dest: dest, found: found, names: names, dsts: dsts}, nil
}

// organiseFiles transfers found, files of the media's type below source, into
// the library. diskMu is held.
func (s *Service) organiseFiles(ctx context.Context, t importTarget, source string, found []diskFile) (int, error) {
	m := t.media
	p, err := s.plan(ctx, t, source, found)
	if err != nil {
		return 0, err
	}
	found, dest, dsts, names, mm, root := p.found, p.dest, p.dsts, p.names, p.mm, p.root
	if t.upload != nil {
		mm.ImportMode = "move"
	}
	if err := s.checkSources(ctx, m.ID, found); err != nil {
		return 0, err
	}
	// From here files move: a shutdown or a gone client must not leave them
	// unrecorded.
	ctx = context.WithoutCancel(ctx)
	transfers := make([]transfer, len(found))
	sources := make(map[string]int, len(found))
	for i, f := range found {
		transfers[i] = transfer{src: f.path, dst: dsts[i]}
		sources[f.path] = i
	}
	owners, err := s.st.FileOwners(ctx, dsts)
	if err != nil {
		return 0, err
	}
	for i, dst := range dsts {
		if owner, ok := owners[dst]; ok && owner != m.ID {
			return 0, fmt.Errorf("destination %s belongs to another book", dst)
		}
		if j, ok := sources[dst]; ok && j != i {
			return 0, fmt.Errorf("importing %s would overwrite its own source files", source)
		}
		if err := mkdirAll(filepath.Dir(dst), mm.FolderChmod); err != nil {
			return 0, fmt.Errorf("creating library folder: %w", err)
		}
	}
	old, err := s.st.ListFiles(ctx, m.ID)
	if err != nil {
		return 0, err
	}
	if err := apply(transfers, mm.ImportMode); err != nil {
		return 0, fmt.Errorf("importing into %s: %w", dest, err)
	}

	mode, chmod := parseMode(mm.FileChmod)
	formats := make(map[string]bool)
	for i, f := range found {
		if chmod {
			if err := os.Chmod(dsts[i], mode); err != nil {
				s.logger.Warn("library: setting file mode", "path", dsts[i], "error", err)
			}
		}
		formats[f.format] = true
		row := store.MediaFile{MediaID: m.ID, Path: dsts[i], Size: f.size, Format: f.format}
		if err := s.st.UpsertFile(ctx, &row); err != nil {
			return 0, err
		}
	}
	if err := s.removeReplaced(ctx, m, old, dsts, formats); err != nil {
		return 0, err
	}
	if mm.ImportMode == "move" && mm.DeleteEmptyFolders {
		removeEmptied(source, found)
	}
	return len(found), s.finishImport(ctx, t, root.ID, dest, source, names)
}

// removeReplaced drops the previous files superseded by an import.
func (s *Service) removeReplaced(ctx context.Context, m *store.BookMedia, old []store.MediaFile, imported []string, formats map[string]bool) error {
	roots, err := s.st.ListRootFolders(ctx)
	if err != nil {
		return err
	}
	for _, f := range old {
		if slices.Contains(imported, f.Path) || (m.MediaType == model.MediaEbook && !formats[f.Format]) {
			continue
		}
		// On a case-insensitive filesystem an old path can name a new file.
		if insideRoot(roots, f.Path) && !slices.ContainsFunc(imported, func(p string) bool { return sameFile(p, f.Path) && strings.EqualFold(p, f.Path) }) {
			if err := os.Remove(f.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
				s.logger.Warn("library: removing replaced file", "path", f.Path, "error", err)
				continue
			}
			prune(filepath.Dir(f.Path), roots)
		}
		if err := s.st.DeleteFile(ctx, f.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) finishImport(ctx context.Context, t importTarget, rootID int64, folder, source string, files []string) error {
	m := t.media
	if err := s.st.SetMediaLocation(ctx, m.ID, rootID, folder, store.MediaAvailable); err != nil {
		return err
	}
	if err := s.st.TransitionRequests(ctx, t.book.ID, m.MediaType, model.RequestAvailable, "",
		model.RequestApproved, model.RequestPending, model.RequestFailed); err != nil {
		return err
	}
	// The ids say which files a later "blocklist and remove" may delete (§20.4).
	rows, err := s.st.ListFiles(ctx, m.ID)
	if err != nil {
		return err
	}
	ids := make([]int64, 0, len(files))
	for _, name := range files {
		path := filepath.Join(folder, filepath.FromSlash(name))
		if i := slices.IndexFunc(rows, func(f store.MediaFile) bool { return f.Path == path }); i >= 0 {
			ids = append(ids, rows[i].ID)
		}
	}
	data := map[string]any{"source": source, "files": files, "fileIds": ids}
	if id, ok := ctx.Value(downloadKey{}).(int64); ok {
		data["downloadId"] = id
	}
	if u := t.upload; u != nil {
		// Neither the staging path nor a download id means anything here.
		s.addHistory(ctx, t.book.ID, m.ID, m.MediaType, "uploaded", strings.Join(u.names, ", "),
			map[string]any{"files": u.names, "size": u.size, "user": u.user, "fileIds": ids})
		return nil
	}
	s.addHistory(ctx, t.book.ID, m.ID, m.MediaType, "imported", filepath.Base(source), data)
	return nil
}

// rootFor returns the media's root folder, or the default of its type.
func (s *Service) rootFor(ctx context.Context, m *store.BookMedia) (*store.RootFolder, error) {
	if m.RootFolderID != 0 {
		r, err := s.st.GetRootFolder(ctx, m.RootFolderID)
		if !errors.Is(err, store.ErrNotFound) {
			return r, err
		}
	}
	r, err := s.st.DefaultRootFolder(ctx, m.MediaType)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("no root folder configured for %ss", m.MediaType)
	}
	return r, err
}

// pickEbooks keeps the largest file of every format the quality profile
// allows, best format first.
func (s *Service) pickEbooks(ctx context.Context, m *store.BookMedia, found []diskFile) ([]diskFile, error) {
	var allowed []string
	p, err := s.st.GetQualityProfile(ctx, m.QualityProfileID)
	if errors.Is(err, store.ErrNotFound) {
		p, err = s.st.DefaultQualityProfile(ctx, m.MediaType)
	}
	if err == nil {
		allowed = p.Formats
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}

	best := make(map[string]diskFile)
	var order []string
	for _, f := range found {
		if len(allowed) > 0 && !slices.Contains(allowed, f.format) {
			continue
		}
		cur, ok := best[f.format]
		if !ok {
			order = append(order, f.format)
		}
		if !ok || f.size > cur.size {
			best[f.format] = f
		}
	}
	slices.SortStableFunc(order, func(a, b string) int { return slices.Index(allowed, a) - slices.Index(allowed, b) })
	out := make([]diskFile, len(order))
	for i, format := range order {
		out[i] = best[format]
	}
	return out, nil
}

// originalNames keeps the base names, falling back to the relative path where
// they collide (e.g. "01.mp3" on every disc).
func originalNames(files []diskFile) []string {
	count := make(map[string]int, len(files))
	for _, f := range files {
		count[strings.ToLower(filepath.Base(f.path))]++
	}
	used := make(map[string]bool, len(files))
	out := make([]string, len(files))
	for i, f := range files {
		name := filepath.Base(f.path)
		if count[strings.ToLower(name)] > 1 {
			name = f.rel
		}
		var parts []string
		for _, p := range strings.Split(name, "/") {
			if p = sanitize(p); p != "" {
				parts = append(parts, p)
			}
		}
		name = strings.Join(parts, "/")
		ext := filepath.Ext(name)
		for n, stem := 2, strings.TrimSuffix(name, ext); used[strings.ToLower(name)]; n++ {
			name = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		}
		used[strings.ToLower(name)] = true
		out[i] = name
	}
	return out
}

// removeEmptied removes the folders of a moved download that are now empty, up
// to and including source.
func removeEmptied(source string, moved []diskFile) {
	for _, f := range moved {
		for dir := filepath.Dir(f.path); dir == source || within(source, dir); dir = filepath.Dir(dir) {
			if os.Remove(dir) != nil {
				break
			}
		}
	}
}
