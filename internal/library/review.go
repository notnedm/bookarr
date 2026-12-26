package library

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/parser"
	"github.com/notnedm/bookarr/internal/store"
)

// ImportReview is a download listed file by file for splitting into books.
type ImportReview struct {
	DownloadID int64           `json:"downloadId"`
	Title      string          `json:"title"`
	SeriesID   int64           `json:"seriesId,omitempty"`
	MediaType  model.MediaType `json:"mediaType"`
	Files      []ReviewFile    `json:"files"`
	Candidates []Candidate     `json:"candidates"`
}

// ReviewFile is one importable file of a download.
type ReviewFile struct {
	Path      string          `json:"path"` // relative to the download
	Name      string          `json:"name"`
	Size      int64           `json:"size"`
	Format    string          `json:"format"`
	MediaType model.MediaType `json:"mediaType"`
	// Group is the folder of a multi-file audiobook: its files belong to one book.
	Group      string      `json:"group,omitempty"`
	Suggestion *Suggestion `json:"suggestion,omitempty"`
}

// Suggestion is the candidate a file appears to belong to.
type Suggestion struct {
	Key        string  `json:"key"`
	Confidence float64 `json:"confidence"` // 0..1
	Reason     string  `json:"reason"`
}

// Candidate is a book files can be assigned to.
type Candidate struct {
	Key       string `json:"key"` // "media:<id>" or "work:<foreignId>"
	BookID    int64  `json:"bookId,omitempty"`
	MediaID   int64  `json:"mediaId,omitempty"`
	ForeignID string `json:"foreignId"`
	Title     string `json:"title"`
	Position  string `json:"position,omitempty"`
	InLibrary bool   `json:"inLibrary"`
	CoverURL  string `json:"coverUrl,omitempty"`
}

// Assignment puts a file into a media (MediaID) or into a work that may not be
// in the library yet (ForeignID).
type Assignment struct {
	Path      string          `json:"path"`
	MediaType model.MediaType `json:"mediaType"`
	MediaID   int64           `json:"mediaId,omitempty"`
	ForeignID string          `json:"foreignId,omitempty"`
}

// ImportPreview is what importing a set of assignments would do.
type ImportPreview struct {
	Items  []PreviewItem `json:"items"`
	Errors []string      `json:"errors"`
}

// PreviewItem is one assigned file and where it would go.
type PreviewItem struct {
	Path        string `json:"path"`
	Destination string `json:"destination"`
	Conflict    string `json:"conflict,omitempty"`
}

// downloadFiles are the importable files of a download.
type downloadFiles struct {
	source string
	byType map[model.MediaType][]diskFile
}

func readDownload(source string) (downloadFiles, error) {
	d := downloadFiles{source: filepath.Clean(source), byType: map[model.MediaType][]diskFile{}}
	for _, mt := range model.MediaTypes {
		found, err := collect(d.source, mt)
		if err != nil {
			return d, fmt.Errorf("reading %s: %w", source, err)
		}
		d.byType[mt] = found
	}
	return d, nil
}

func (d downloadFiles) find(mt model.MediaType, rel string) (diskFile, bool) {
	i := slices.IndexFunc(d.byType[mt], func(f diskFile) bool { return f.rel == rel })
	if i < 0 {
		return diskFile{}, false
	}
	return d.byType[mt][i], true
}

// mediaType is what the download was grabbed as, else what it mostly holds.
func (d downloadFiles) mediaType(covered []importTarget) model.MediaType {
	if len(covered) > 0 {
		return covered[0].media.MediaType
	}
	if len(d.byType[model.MediaAudiobook]) > len(d.byType[model.MediaEbook]) {
		return model.MediaAudiobook
	}
	return model.MediaEbook
}

var discRe = regexp.MustCompile(`(?i)^(?:cd|dis[ck])[\s._-]*\d+$`)

// groups returns the group of each audio file: its top folder, below any folder
// that wraps the whole download. Loose files have none.
func groups(files []diskFile) []string {
	dirs := make([][]string, len(files))
	for i, f := range files {
		parts := strings.Split(f.rel, "/")
		dirs[i] = parts[:len(parts)-1]
	}
	prefix := 0
	for len(files) > 0 && len(dirs[0]) > prefix {
		next := dirs[0][prefix]
		if discRe.MatchString(next) || slices.ContainsFunc(dirs, func(d []string) bool {
			// Stripping must leave every file inside a folder of its own book.
			return len(d) <= prefix+1 || d[prefix] != next || discRe.MatchString(d[prefix+1])
		}) {
			break
		}
		prefix++
	}
	out := make([]string, len(files))
	for i, d := range dirs {
		if len(d) > prefix && !discRe.MatchString(d[prefix]) {
			out[i] = strings.Join(d[:prefix+1], "/")
		}
	}
	return out
}

// seriesOf returns the series shared by most of the covered books.
func (s *Service) seriesOf(ctx context.Context, covered []importTarget) (*store.Series, error) {
	ids := make([]int64, len(covered))
	for i, t := range covered {
		ids[i] = t.book.ID
	}
	bySeries, err := s.st.SeriesForBooks(ctx, ids)
	if err != nil {
		return nil, err
	}
	var best int64
	count := map[int64]int{}
	for _, id := range ids {
		for _, v := range bySeries[id] {
			if count[v.SeriesID]++; count[v.SeriesID] > count[best] {
				best = v.SeriesID
			}
		}
	}
	if best == 0 {
		return nil, nil
	}
	return s.st.GetSeries(ctx, best)
}

// seriesWorks lists the series' works known to the metadata providers. Library
// books still work as candidates when the providers cannot be asked.
func (s *Service) seriesWorks(ctx context.Context, series *store.Series) []model.Work {
	if s.meta == nil || series == nil || series.ForeignID == "" {
		return nil
	}
	general, err := s.st.General(ctx)
	if err == nil {
		var detail *model.SeriesDetail
		if detail, err = s.meta.Series(ctx, series.ForeignID, general.Languages); err == nil {
			return detail.Works
		}
	}
	s.logger.Warn("library: listing series for import", "series", series.Name, "error", err)
	return nil
}

// candidates lists the books of the covered books' series and the covered books
// themselves: library books first, then the rest of the series.
func (s *Service) candidates(ctx context.Context, covered []importTarget, mt model.MediaType) (*store.Series, []Candidate, error) {
	series, err := s.seriesOf(ctx, covered)
	if err != nil {
		return nil, nil, err
	}
	var ids []int64
	if series != nil {
		bySeries, err := s.st.SeriesBookIDs(ctx, []int64{series.ID}, false)
		if err != nil {
			return nil, nil, err
		}
		ids = bySeries[series.ID]
	}
	for _, t := range covered {
		if !slices.Contains(ids, t.book.ID) {
			ids = append(ids, t.book.ID)
		}
	}
	books, err := s.st.BooksByIDs(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	media, err := s.st.MediaByBookIDs(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	memberships, err := s.st.SeriesForBooks(ctx, ids)
	if err != nil {
		return nil, nil, err
	}

	out := []Candidate{}
	seen := map[string]bool{}
	titleKey := func(title string) string { return "title:" + strings.Join(parser.TitleWords(title), " ") }
	for _, id := range ids {
		b := books[id]
		if b == nil {
			continue
		}
		c := Candidate{
			Key: "work:" + b.ForeignID, BookID: b.ID, ForeignID: b.ForeignID, Title: b.Title,
			Position: b.SeriesPosition, InLibrary: true, CoverURL: b.CoverURL,
		}
		if series != nil {
			if i := slices.IndexFunc(memberships[id], func(v store.BookSeries) bool { return v.SeriesID == series.ID }); i >= 0 {
				c.Position = memberships[id][i].Position
			}
		}
		if i := slices.IndexFunc(media[id], func(m store.BookMedia) bool { return m.MediaType == mt }); i >= 0 {
			c.MediaID = media[id][i].ID
			c.Key = "media:" + strconv.FormatInt(c.MediaID, 10)
		}
		seen[b.ForeignID], seen[titleKey(b.Title)] = true, true
		out = append(out, c)
	}
	for _, w := range s.seriesWorks(ctx, series) {
		if seen[w.ForeignID] || seen[titleKey(w.Title)] {
			continue
		}
		seen[w.ForeignID], seen[titleKey(w.Title)] = true, true
		out = append(out, Candidate{
			Key: "work:" + w.ForeignID, ForeignID: w.ForeignID, Title: w.Title,
			Position: w.SeriesPosition, CoverURL: w.CoverURL,
		})
	}
	return series, out, nil
}

// ReviewDownload lists the files at source with the book each appears to belong
// to. covered are the media the download was grabbed for.
func (s *Service) ReviewDownload(ctx context.Context, source string, covered []int64) (*ImportReview, error) {
	targets, err := s.targets(ctx, covered)
	if err != nil {
		return nil, err
	}
	d, err := readDownload(source)
	if err != nil {
		return nil, err
	}
	out := &ImportReview{MediaType: d.mediaType(targets), Files: []ReviewFile{}}
	series, candidates, err := s.candidates(ctx, targets, out.MediaType)
	if err != nil {
		return nil, err
	}
	out.Candidates = candidates
	if series != nil {
		out.SeriesID = series.ID
	}
	books := make([]matchBook, len(candidates))
	for i, c := range candidates {
		books[i] = matchBook{c.Title, c.Position}
	}
	for _, mt := range model.MediaTypes {
		files := d.byType[mt]
		var group []string
		if mt == model.MediaAudiobook {
			group = groups(files)
		}
		best := map[string]*Suggestion{}
		first := len(out.Files)
		for i, match := range matchFiles(files, books) {
			f := files[i]
			rf := ReviewFile{Path: f.rel, Name: path.Base(f.rel), Size: f.size, Format: f.format, MediaType: mt}
			switch {
			case match.book >= 0:
				rf.Suggestion = &Suggestion{candidates[match.book].Key, match.confidence, match.reason}
			case len(candidates) == 1:
				rf.Suggestion = &Suggestion{candidates[0].Key, 0.9, "The only book of this download"}
			}
			if group != nil && group[i] != "" {
				rf.Group = group[i]
				if rf.Suggestion != nil && (best[rf.Group] == nil || rf.Suggestion.Confidence > best[rf.Group].Confidence) {
					best[rf.Group] = rf.Suggestion
				}
			}
			out.Files = append(out.Files, rf)
		}
		for i := first; i < len(out.Files); i++ {
			if g := out.Files[i].Group; g != "" {
				out.Files[i].Suggestion = best[g]
			}
		}
	}
	return out, nil
}

// bookImport is the files assigned to one book.
type bookImport struct {
	mediaID   int64  // 0 until the work is added
	foreignID string // set when mediaID is 0
	mt        model.MediaType
	files     []diskFile
}

// resolve validates assignments and groups them by book. Invalid ones are
// reported in problems and left out.
func (s *Service) resolve(ctx context.Context, d downloadFiles, assignments []Assignment, skip []string) (imports []*bookImport, problems []string, err error) {
	used := map[string]bool{}
	audioGroup := map[string]string{} // track -> group
	for i, g := range groups(d.byType[model.MediaAudiobook]) {
		if g != "" {
			audioGroup[d.byType[model.MediaAudiobook][i].rel] = g
		}
	}
	targets := map[string][]*bookImport{} // group -> books its named tracks go to
	byKey := map[string]*bookImport{}
	for _, a := range assignments {
		problem := func(format string, args ...any) {
			problems = append(problems, a.Path+": "+fmt.Sprintf(format, args...))
		}
		f, ok := d.find(a.MediaType, a.Path)
		switch {
		case !ok:
			problem("not an importable %s file of this download", a.MediaType)
			continue
		case used[a.Path] || slices.Contains(skip, a.Path):
			problem("assigned or skipped more than once")
			continue
		case (a.MediaID == 0) == (a.ForeignID == ""):
			problem("needs exactly one of mediaId and foreignId")
			continue
		}
		b := bookImport{mediaID: a.MediaID, mt: a.MediaType}
		if a.MediaID != 0 {
			m, err := s.st.GetMedia(ctx, a.MediaID)
			if errors.Is(err, store.ErrNotFound) || (err == nil && m.MediaType != a.MediaType) {
				problem("media %d is not a library %s", a.MediaID, a.MediaType)
				continue
			}
			if err != nil {
				return nil, nil, err
			}
		} else {
			// A work already in the library needs no metadata lookup.
			book, err := s.st.GetBookByForeignID(ctx, a.ForeignID)
			if err == nil {
				var m *store.BookMedia
				if m, err = s.st.GetBookMedia(ctx, book.ID, a.MediaType); err == nil {
					b.mediaID = m.ID
				}
			}
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return nil, nil, err
			}
			if b.mediaID == 0 {
				b.foreignID = a.ForeignID
			}
		}
		used[a.Path] = true
		key := string(b.mt) + "|" + strconv.FormatInt(b.mediaID, 10) + "|" + b.foreignID
		if byKey[key] == nil {
			byKey[key] = &b
			imports = append(imports, &b)
		}
		byKey[key].files = append(byKey[key].files, f)
		if g := audioGroup[f.rel]; a.MediaType == model.MediaAudiobook && g != "" && !slices.Contains(targets[g], byKey[key]) {
			targets[g] = append(targets[g], byKey[key])
		}
	}
	// A track stands for its group: the tracks not named follow it, unless the
	// named ones disagree about the book.
	for _, f := range d.byType[model.MediaAudiobook] {
		if t := targets[audioGroup[f.rel]]; len(t) == 1 && !used[f.rel] && !slices.Contains(skip, f.rel) {
			t[0].files = append(t[0].files, f)
		}
	}
	for _, b := range imports {
		slices.SortFunc(b.files, func(x, y diskFile) int { return naturalCompare(x.rel, y.rel) })
	}
	return imports, problems, nil
}

// work fetches the metadata of a work about to be added, filling in the series
// of the download when the providers leave it out.
func (s *Service) work(ctx context.Context, foreignID string, series *store.Series, listed []model.Work) (*model.Work, error) {
	if s.meta == nil {
		return nil, errors.New("metadata is not available")
	}
	w, err := s.meta.Get(ctx, foreignID)
	if err != nil {
		return nil, fmt.Errorf("looking up %s: %w", foreignID, err)
	}
	if i := slices.IndexFunc(listed, func(l model.Work) bool { return l.ForeignID == foreignID }); i >= 0 && series != nil {
		w.Series, w.SeriesForeignID, w.SeriesPosition = series.Name, series.ForeignID, listed[i].SeriesPosition
	}
	return w, nil
}

// newWorks looks up every work the imports would add.
func (s *Service) newWorks(ctx context.Context, covered []importTarget, imports []*bookImport) (map[string]*model.Work, error) {
	out := map[string]*model.Work{}
	if !slices.ContainsFunc(imports, func(b *bookImport) bool { return b.mediaID == 0 }) {
		return out, nil
	}
	series, err := s.seriesOf(ctx, covered)
	if err != nil {
		return nil, err
	}
	listed := s.seriesWorks(ctx, series)
	for _, b := range imports {
		if b.mediaID != 0 || out[b.foreignID] != nil {
			continue
		}
		w, err := s.work(ctx, b.foreignID, series, listed)
		if err != nil {
			return nil, err
		}
		if len(w.Collection) > 0 {
			return nil, fmt.Errorf("%w: %s: this is an omnibus edition — assign its parts", ErrAssignment, w.Title)
		}
		out[b.foreignID] = w
	}
	return out, nil
}

// PreviewAssignments resolves where ImportAssignments would put each file and
// what stands in the way. Nothing is changed.
func (s *Service) PreviewAssignments(ctx context.Context, source string, covered []int64, assignments []Assignment, skip []string) (*ImportPreview, error) {
	targets, err := s.targets(ctx, covered)
	if err != nil {
		return nil, err
	}
	d, err := readDownload(source)
	if err != nil {
		return nil, err
	}
	imports, problems, err := s.resolve(ctx, d, assignments, skip)
	if err != nil {
		return nil, err
	}
	out := &ImportPreview{Items: []PreviewItem{}, Errors: append([]string{}, problems...)}
	works, err := s.newWorks(ctx, targets, imports)
	if err != nil {
		out.Errors = append(out.Errors, err.Error())
		return out, nil
	}
	groupOf := map[string]string{}
	for i, g := range groups(d.byType[model.MediaAudiobook]) {
		groupOf[d.byType[model.MediaAudiobook][i].rel] = g
	}

	planned := map[string]bool{}
	for _, b := range imports {
		var t importTarget
		if b.mediaID != 0 {
			if t, err = s.target(ctx, b.mediaID); err != nil {
				return nil, err
			}
		} else {
			book := bookFromWork(works[b.foreignID])
			media := &store.BookMedia{MediaType: b.mt}
			// The work may be in the library for the other media type.
			if old, err := s.st.GetBookByForeignID(ctx, book.ForeignID); err == nil {
				book, media.BookID = *old, old.ID
			} else if !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
			t = importTarget{media: media, book: &book}
		}
		items, err := s.previewBook(ctx, t, d.source, b.files, groupOf)
		if err != nil {
			return nil, err
		}
		for i := range items {
			if dst := items[i].Destination; dst != "" {
				if planned[dst] {
					items[i].Conflict = "Another file goes to the same destination"
				}
				planned[dst] = true
			}
		}
		out.Items = append(out.Items, items...)
	}
	return out, nil
}

func (s *Service) previewBook(ctx context.Context, t importTarget, source string, files []diskFile, groupOf map[string]string) ([]PreviewItem, error) {
	items := make([]PreviewItem, len(files))
	for i, f := range files {
		items[i] = PreviewItem{Path: f.rel}
	}
	p, err := s.plan(ctx, t, source, files)
	if err != nil {
		for i := range items {
			items[i].Conflict = err.Error()
		}
		return items, nil
	}
	owners, err := s.st.FileOwners(ctx, p.dsts)
	if err != nil {
		return nil, err
	}
	twoGroups := false
	if t.media.MediaType == model.MediaAudiobook {
		seen := map[string]bool{}
		for _, f := range files {
			g := groupOf[f.rel]
			if g == "" && f.format == "m4b" {
				g = f.rel // a whole book in one file
			}
			if g != "" {
				seen[g] = true
			}
		}
		twoGroups = len(seen) > 1
	}
	for i := range items {
		j := slices.IndexFunc(p.found, func(f diskFile) bool { return f.rel == items[i].Path })
		if j < 0 {
			items[i].Conflict = "Not imported: the quality profile excludes this format, or a larger file of it is assigned to this book"
			continue
		}
		items[i].Destination = p.dsts[j]
		owner, owned := owners[p.dsts[j]]
		switch {
		case owned && owner != t.media.ID:
			items[i].Conflict = "The destination belongs to another book"
		case twoGroups:
			items[i].Conflict = "Several audiobooks are assigned to this book"
		default:
			if err := s.checkSources(ctx, t.media.ID, p.found[j:j+1]); err != nil {
				items[i].Conflict = err.Error()
			}
		}
	}
	return items, nil
}

// ImportAssignments adds any missing works and imports each book's files like a
// normal download. complete reports that every file (or audiobook group) of the
// download's media type was assigned or skipped, and imported. covered are the
// media the download was grabbed for.
func (s *Service) ImportAssignments(ctx context.Context, source string, covered []int64, assignments []Assignment, skip []string) (complete bool, err error) {
	targets, err := s.targets(ctx, covered)
	if err != nil {
		return false, err
	}
	d, err := readDownload(source)
	if err != nil {
		return false, err
	}
	imports, problems, err := s.resolve(ctx, d, assignments, skip)
	if err != nil {
		return false, err
	}
	if len(problems) > 0 {
		return false, fmt.Errorf("%w: %s", ErrAssignment, strings.Join(problems, "; "))
	}
	if len(imports) == 0 && len(skip) == 0 {
		return false, fmt.Errorf("%w: no files assigned or skipped", ErrAssignment)
	}
	// Decided before importing: move mode takes the files away.
	complete = handled(d.byType[d.mediaType(targets)], imports, skip)

	// Look everything up before changing anything.
	works, err := s.newWorks(ctx, targets, imports)
	if err != nil {
		return false, err
	}
	var existing []int64
	for _, b := range imports {
		if b.mediaID != 0 {
			existing = append(existing, b.mediaID)
			continue
		}
		bookID, err := s.AddBook(ctx, works[b.foreignID], []model.MediaType{b.mt}, true)
		if err != nil {
			return false, err
		}
		m, err := s.st.GetBookMedia(ctx, bookID, b.mt)
		if err != nil {
			return false, err
		}
		b.mediaID = m.ID
	}

	done, errs := s.importBooks(ctx, d.source, imports)
	for _, id := range done {
		if slices.Contains(existing, id) {
			s.refreshImported(ctx, id)
		}
		s.AfterImport(context.WithoutCancel(ctx), id)
	}
	return complete && len(errs) == 0, errors.Join(errs...)
}

func (s *Service) importBooks(ctx context.Context, source string, imports []*bookImport) (done []int64, errs []error) {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	for _, b := range imports {
		t, err := s.target(ctx, b.mediaID)
		if err == nil {
			if _, err = s.organiseFiles(ctx, t, source, b.files); err != nil {
				err = fmt.Errorf("%s: %w", t.book.Title, err)
			}
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		done = append(done, b.mediaID)
	}
	return done, errs
}

// refreshImported updates the metadata of an imported book, best effort.
func (s *Service) refreshImported(ctx context.Context, mediaID int64) {
	if s.meta == nil {
		return
	}
	t, err := s.target(ctx, mediaID)
	if err == nil {
		err = s.RefreshBook(ctx, t.book.ID)
	}
	if err != nil {
		s.logger.Warn("library: refreshing imported book", "media", mediaID, "error", err)
	}
}

// handled reports whether every one of files is imported or skipped.
func handled(files []diskFile, imports []*bookImport, skip []string) bool {
	named := make(map[string]bool, len(files))
	for _, b := range imports {
		for _, f := range b.files {
			named[f.path] = true
		}
	}
	return !slices.ContainsFunc(files, func(f diskFile) bool { return !named[f.path] && !slices.Contains(skip, f.rel) })
}
