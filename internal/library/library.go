// Package library organises book files on disk: adding books, importing
// downloads, scanning, naming and serving files.
package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/events"
	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/notify"
	"github.com/notnedm/bookarr/internal/store"
)

// UnmappedFolder is a folder under a root folder that no book_media tracks.
type UnmappedFolder struct {
	Path        string          `json:"path"`
	Name        string          `json:"name"`
	MediaType   model.MediaType `json:"mediaType"`
	Files       int             `json:"files"`
	Size        int64           `json:"size"`
	GuessTitle  string          `json:"guessTitle"`
	GuessAuthor string          `json:"guessAuthor"`
}

// Service manages the on-disk library.
type Service struct {
	st     *store.Store
	meta   *metadata.Service
	logger *slog.Logger

	// addMu serialises the check-then-create of books and media.
	addMu sync.Mutex
	// diskMu serialises everything that changes files or their records, so a
	// scan never observes a half-finished import.
	diskMu sync.Mutex

	// ConverterDataDir holds calibre's configuration ("" = the temp
	// directory). Set it before the service is used.
	ConverterDataDir string
	// ConversionConcurrency is the number of parallel conversions (1-4). Set it
	// before StartConversions.
	ConversionConcurrency int
	convert               converter
	kepubSlots            chan struct{} // held while converting to KEPUB

	// The number of folders Unmapped last listed, and the state of the
	// background rescan that keeps it current.
	unmatched       atomic.Int64
	unmappedPending atomic.Bool
	unmappedMu      sync.Mutex

	// Events receives conversion updates and Notify delivers notifications;
	// both may be nil. Set them before the service is used.
	Events *events.Hub
	Notify func(ctx context.Context, userID int64, n model.NotificationDTO)
	// Sender mirrors those notifications to the external agents; nil sends
	// nothing.
	Sender notify.Sender

	// DataDir is the application's data directory; ManualImport refuses paths
	// inside it ("" = no restriction). Set it before the service is used.
	DataDir string
}

// New returns a library service.
func New(st *store.Store, meta *metadata.Service, logger *slog.Logger) *Service {
	return &Service{st: st, meta: meta, logger: logger, convert: newConverter(),
		kepubSlots: make(chan struct{}, maxKepubConversions)}
}

// AddBook upserts the book and its authors and makes sure it has a media row
// for every type in media. Existing rows are only ever switched to monitored,
// never back. An empty media only stores the book. A book already stored under
// another provider's id (see store.MatchWork) is reused.
func (s *Service) AddBook(ctx context.Context, w *model.Work, media []model.MediaType, monitored bool) (int64, error) {
	if w == nil || w.ForeignID == "" || w.Title == "" {
		return 0, errors.New("library: a book needs a foreign id and a title")
	}
	for _, mt := range media {
		if !mt.Valid() {
			return 0, fmt.Errorf("library: unknown media type %q", mt)
		}
	}
	s.addMu.Lock()
	defer s.addMu.Unlock()

	b := bookFromWork(w)
	old, err := s.st.FindBookForWork(ctx, w)
	switch {
	case errors.Is(err, store.ErrNotFound):
		b.FillProviderIDs(w)
	case err != nil:
		return 0, err
	case old.ForeignID != w.ForeignID:
		// Another provider's record only fills gaps of the stored book.
		b = fillGaps(*old, b)
		b.FillProviderIDs(w)
	default:
		// A thinner provider result must not erase ids or the audiobook edition.
		b.FillProviderIDs(w)
		b.OpenLibraryID = cmp.Or(b.OpenLibraryID, old.OpenLibraryID)
		b.HardcoverID = cmp.Or(b.HardcoverID, old.HardcoverID)
		b.GoogleID = cmp.Or(b.GoogleID, old.GoogleID)
		if b.Audiobook == nil {
			b.Audiobook = old.Audiobook
		}
	}
	if err := s.st.UpsertBook(ctx, &b); err != nil {
		return 0, fmt.Errorf("library: saving book: %w", err)
	}
	if err := s.linkSeries(ctx, b.ID, w); err != nil {
		return 0, err
	}
	if err := s.st.LinkShelfBook(ctx, &b, w); err != nil {
		return 0, fmt.Errorf("library: linking reading shelves: %w", err)
	}

	for _, mt := range media {
		m, err := s.st.GetBookMedia(ctx, b.ID, mt)
		if err == nil {
			if monitored && !m.Monitored {
				if err := s.st.UpdateMediaSettings(ctx, m.ID, true, m.QualityProfileID, m.RootFolderID); err != nil {
					return 0, err
				}
			}
			continue
		}
		if !errors.Is(err, store.ErrNotFound) {
			return 0, err
		}
		m = &store.BookMedia{BookID: b.ID, MediaType: mt, Monitored: monitored, Status: store.MediaMissing}
		if p, err := s.st.DefaultQualityProfile(ctx, mt); err == nil {
			m.QualityProfileID = p.ID
		} else if !errors.Is(err, store.ErrNotFound) {
			return 0, err
		}
		if f, err := s.st.DefaultRootFolder(ctx, mt); err == nil {
			m.RootFolderID = f.ID
		} else if !errors.Is(err, store.ErrNotFound) {
			return 0, err
		}
		if err := s.st.CreateMedia(ctx, m); err != nil {
			return 0, fmt.Errorf("library: adding %s: %w", mt, err)
		}
		s.addHistory(ctx, b.ID, m.ID, mt, "bookAdded", b.Title, nil)
	}
	return b.ID, nil
}

// RefreshBook re-reads the book's metadata from the providers.
func (s *Service) RefreshBook(ctx context.Context, bookID int64) error {
	old, err := s.st.GetBook(ctx, bookID)
	if err != nil {
		return err
	}
	pins := model.ProviderIDs{OpenLibraryID: old.OpenLibraryID, HardcoverID: old.HardcoverID, GoogleID: old.GoogleID}
	if old.Audiobook != nil {
		pins.ASIN = old.Audiobook.ASIN
	}
	w, err := s.meta.GetPinned(ctx, old.ForeignID, pins)
	if err != nil {
		return fmt.Errorf("library: refreshing %q: %w", old.Title, err)
	}
	b := bookFromWork(w)
	b.ForeignID = old.ForeignID // the stored identity is permanent
	if b.Title == "" {
		b.Title = old.Title
	}
	if b.Audiobook == nil {
		b.Audiobook = old.Audiobook
	}
	now := time.Now().UTC()
	b.RefreshedAt = &now
	if err := s.st.UpsertBook(ctx, &b); err != nil {
		return err
	}
	return s.linkSeries(ctx, b.ID, w)
}

// linkSeries records the series w belongs to. A work naming none leaves the
// stored link alone: a thinner provider result must not erase it.
func (s *Service) linkSeries(ctx context.Context, bookID int64, w *model.Work) error {
	if w.SeriesForeignID == "" || w.Series == "" {
		return nil
	}
	series := store.Series{ForeignID: w.SeriesForeignID, Name: w.Series}
	if len(w.Authors) > 0 {
		series.AuthorName = w.Authors[0].Name
	}
	if err := s.st.LinkBookSeries(ctx, bookID, &series, w.SeriesPosition); err != nil {
		return fmt.Errorf("library: linking series %q: %w", w.Series, err)
	}
	return nil
}

// DeleteBook removes a book from the library, with its files when asked. Only
// tracked files inside a configured root folder are removed from disk, along
// with the folders that leaves empty.
func (s *Service) DeleteBook(ctx context.Context, bookID int64, deleteFiles bool) error {
	b, err := s.st.GetBook(ctx, bookID)
	if err != nil {
		return err
	}
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	if deleteFiles {
		if err := s.deleteBookFiles(ctx, bookID); err != nil {
			return fmt.Errorf("library: deleting files of %q: %w", b.Title, err)
		}
	}
	if err := s.st.DeleteBook(ctx, bookID); err != nil {
		return err
	}
	if err := s.st.DeleteOrphanSeries(ctx); err != nil {
		s.logger.Error("library: removing empty series", "book", bookID, "error", err)
	}
	s.addHistory(ctx, bookID, 0, "", "bookDeleted", b.Title, map[string]any{"deleteFiles": deleteFiles})
	return nil
}

func (s *Service) deleteBookFiles(ctx context.Context, bookID int64) error {
	roots, err := s.st.ListRootFolders(ctx)
	if err != nil {
		return err
	}
	media, err := s.st.MediaByBookIDs(ctx, []int64{bookID})
	if err != nil {
		return err
	}
	for _, m := range media[bookID] {
		files, err := s.st.ListFiles(ctx, m.ID)
		if err != nil {
			return err
		}
		for _, f := range files {
			if !insideRoot(roots, f.Path) {
				continue
			}
			if err := os.Remove(f.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			prune(filepath.Dir(f.Path), roots)
		}
	}
	return nil
}

// DeleteFile removes one library file and updates its media. The file is only
// removed from disk when it lies inside a configured root folder.
func (s *Service) DeleteFile(ctx context.Context, fileID int64) error {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	f, err := s.st.GetFile(ctx, fileID)
	if err != nil {
		return err
	}
	m, err := s.st.GetMedia(ctx, f.MediaID)
	if err != nil {
		return err
	}
	roots, err := s.st.ListRootFolders(ctx)
	if err != nil {
		return err
	}
	mm, err := s.st.MediaManagement(ctx)
	if err != nil {
		return err
	}
	inside := insideRoot(roots, f.Path)
	if inside {
		if err := os.Remove(f.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("library: deleting file: %w", err)
		}
	}
	if err := s.st.DeleteFile(ctx, f.ID); err != nil {
		return err
	}
	if inside && mm.DeleteEmptyFolders {
		prune(filepath.Dir(f.Path), roots)
	}
	s.addHistory(ctx, m.BookID, m.ID, m.MediaType, "fileDeleted", filepath.Base(f.Path), nil)
	// The rescan must not pick a file that stayed on disk up again.
	return s.scanOne(ctx, m, f.Path)
}

// addHistory records an event. The action it describes has already happened,
// so a failure is only logged.
func (s *Service) addHistory(ctx context.Context, bookID, mediaID int64, mt model.MediaType, event, source string, data map[string]any) {
	h := store.HistoryEvent{BookID: bookID, MediaID: mediaID, MediaType: mt, Event: event, SourceTitle: source, Data: data}
	if u, ok := auth.UserFrom(ctx); ok {
		h.UserID = u.ID
	}
	if err := s.st.AddHistory(ctx, &h); err != nil {
		s.logger.Error("library: recording history", "event", event, "book", bookID, "error", err)
	}
}

func bookFromWork(w *model.Work) store.Book {
	b := store.Book{
		ForeignID: w.ForeignID, Title: w.Title, Subtitle: w.Subtitle, Description: w.Description,
		CoverURL: w.CoverURL, Language: w.Language, PublishedDate: w.PublishedDate, Publisher: w.Publisher,
		PageCount: w.PageCount, Series: w.Series, SeriesPosition: w.SeriesPosition, ISBN10: w.ISBN10,
		ISBN13: w.ISBN13, OpenLibraryID: w.OpenLibraryID, GoogleID: w.GoogleID, HardcoverID: w.HardcoverID,
		Genres: w.Genres, Rating: w.Rating, RatingCount: w.RatingCount, Audiobook: w.Audiobook,
	}
	if len(w.Authors) > 0 { // nil keeps the stored authors
		b.Authors = w.Authors
	}
	return b
}

// fillGaps returns old with its empty fields taken from b. Authors are kept
// unless old has none.
func fillGaps(old, b store.Book) store.Book {
	old.Subtitle = cmp.Or(old.Subtitle, b.Subtitle)
	old.Description = cmp.Or(old.Description, b.Description)
	old.CoverURL = cmp.Or(old.CoverURL, b.CoverURL)
	old.Language = cmp.Or(old.Language, b.Language)
	old.PublishedDate = cmp.Or(old.PublishedDate, b.PublishedDate)
	old.Publisher = cmp.Or(old.Publisher, b.Publisher)
	old.PageCount = cmp.Or(old.PageCount, b.PageCount)
	old.Series = cmp.Or(old.Series, b.Series)
	old.SeriesPosition = cmp.Or(old.SeriesPosition, b.SeriesPosition)
	old.Rating = cmp.Or(old.Rating, b.Rating)
	old.RatingCount = cmp.Or(old.RatingCount, b.RatingCount)
	if len(old.Genres) == 0 {
		old.Genres = b.Genres
	}
	if old.Audiobook == nil {
		old.Audiobook = b.Audiobook
	}
	if len(old.Authors) == 0 {
		old.Authors = b.Authors
	} else {
		old.Authors = nil // nil keeps the stored authors
	}
	old.RefreshedAt = nil // keeps the stored time
	return old
}

// within reports whether p lies strictly below dir.
func within(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// insideRoot reports whether p lies strictly inside a root folder.
func insideRoot(roots []store.RootFolder, p string) bool {
	return slices.ContainsFunc(roots, func(r store.RootFolder) bool { return within(r.Path, p) })
}

// removableDir reports whether dir is inside a root folder and neither is nor
// contains one.
func removableDir(roots []store.RootFolder, dir string) bool {
	return insideRoot(roots, dir) && !slices.ContainsFunc(roots, func(r store.RootFolder) bool {
		p := filepath.Clean(r.Path)
		return p == filepath.Clean(dir) || within(dir, p)
	})
}

// prune removes dir and its parents while they are empty, stopping at the
// root folders.
func prune(dir string, roots []store.RootFolder) {
	for removableDir(roots, dir) {
		// os.Remove would unlink a symlinked folder whatever it holds.
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			return
		}
		if os.Remove(dir) != nil { // not empty
			return
		}
		dir = filepath.Dir(dir)
	}
}
