package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/shelfimport"
	"github.com/notnedm/bookarr/internal/store"
)

func (s *Server) registerShelfRoutes(mux *http.ServeMux) {
	own := func(h http.HandlerFunc) http.HandlerFunc { return auth.RequireUser(requireAccount(h)) }
	mux.HandleFunc("GET /api/v1/me/shelf", own(s.handleShelfList))
	mux.HandleFunc("GET /api/v1/me/shelf/counts", own(s.handleShelfCounts))
	mux.HandleFunc("PUT /api/v1/me/shelf/{foreignId}", own(s.handleShelfPut))
	mux.HandleFunc("DELETE /api/v1/me/shelf/{foreignId}", own(s.handleShelfDelete))
	s.imports = shelfimport.New(s.Store, s.Metadata, s.publish, s.Logger)
	mux.HandleFunc("POST /api/v1/me/shelf/import", own(s.handleShelfImport))
	mux.HandleFunc("GET /api/v1/me/shelf/imports/{id}", own(s.handleShelfImportStatus))
	mux.HandleFunc("GET /api/v1/me/unbound", own(s.handleUnboundYears))
	mux.HandleFunc("GET /api/v1/me/unbound/{year}", own(s.handleUnbound))
	mux.HandleFunc("GET /api/v1/unbound/{year}", auth.Require(model.PermManageUsers, s.handleServerUnbound))
}

func (s *Server) handleShelfList(w http.ResponseWriter, r *http.Request) {
	ctx, u, q := r.Context(), currentUser(r), r.URL.Query()
	status := model.ShelfStatus(q.Get("status"))
	if status != "" && !validShelfStatus(status) {
		writeError(w, http.StatusBadRequest, "invalid status")
		return
	}
	sort := q.Get("sort")
	switch sort {
	case "", "updated", "added", "title":
	default:
		writeError(w, http.StatusBadRequest, "invalid sort")
		return
	}
	take, skip := pageParams(r)
	rows, total, err := s.Store.ListShelf(ctx, u.ID, status, sort, take, skip)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items, err := s.shelfItems(ctx, rows, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, model.Page[model.ShelfItemDTO]{Results: items, Total: total})
}

func (s *Server) handleShelfCounts(w http.ResponseWriter, r *http.Request) {
	counts, err := s.Store.CountShelf(r.Context(), currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, counts)
}

// shelfUpdate is the PUT body; absent optional fields keep the stored value.
type shelfUpdate struct {
	Status     model.ShelfStatus `json:"status"`
	MediaType  *model.MediaType  `json:"mediaType"` // "" clears
	Rating     *int              `json:"rating"`    // 0 clears
	StartedAt  *time.Time        `json:"startedAt"`
	FinishedAt *time.Time        `json:"finishedAt"`
}

func validShelfStatus(s model.ShelfStatus) bool {
	return s == model.ShelfWant || s == model.ShelfReading || s == model.ShelfFinished
}

func (u shelfUpdate) validate(at time.Time) error {
	switch {
	case !validShelfStatus(u.Status):
		return errors.New("status must be want, reading or finished")
	case u.MediaType != nil && *u.MediaType != "" && !u.MediaType.Valid():
		return errors.New("invalid media type")
	case u.Rating != nil && (*u.Rating < 0 || *u.Rating > 5):
		return errors.New("rating must be between 1 and 5")
	}
	// Dates are picked by day, so anything up to the end of today is the past.
	y, m, d := at.Local().Date()
	tomorrow := time.Date(y, m, d+1, 0, 0, 0, 0, time.Local)
	for _, t := range []*time.Time{u.StartedAt, u.FinishedAt} {
		if t != nil && (!t.Before(tomorrow) || t.Year() < 1) {
			return errors.New("dates must be in the past")
		}
	}
	return nil
}

// apply moves e to the requested state, stamping and clearing its dates.
func (u shelfUpdate) apply(e *model.ShelfEntry, at time.Time) error {
	wasFinished := e.Status == model.ShelfFinished
	e.Status = u.Status
	if u.MediaType != nil {
		e.MediaType = *u.MediaType
	}
	if u.Rating != nil {
		e.Rating = *u.Rating
	}
	if u.Status == model.ShelfWant {
		e.StartedAt, e.FinishedAt = nil, nil
		return nil
	}
	if u.StartedAt != nil {
		t := u.StartedAt.UTC().Truncate(time.Second)
		e.StartedAt = &t
	}
	if u.Status == model.ShelfReading {
		if e.StartedAt == nil {
			e.StartedAt = &at
		}
		e.FinishedAt = nil
		return nil
	}
	switch {
	case u.FinishedAt != nil:
		t := u.FinishedAt.UTC().Truncate(time.Second)
		e.FinishedAt = &t
	case !wasFinished || e.FinishedAt == nil:
		e.FinishedAt = &at
	}
	// Contradicting dates are an error only when the caller chose both; else
	// the start gives way, e.g. to a finish backdated before it.
	if u.StartedAt != nil && u.FinishedAt != nil && e.FinishedAt.Before(*e.StartedAt) {
		return errors.New("finishedAt is before startedAt")
	}
	store.ClampShelfDates(e)
	return nil
}

func (s *Server) handleShelfPut(w http.ResponseWriter, r *http.Request) {
	ctx, u, foreignID := r.Context(), currentUser(r), r.PathValue("foreignId")
	var body shelfUpdate
	if !readBody(w, r, &body) {
		return
	}
	at := time.Now().UTC().Truncate(time.Second)
	if err := body.validate(at); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	book, err := s.Store.GetBookByForeignID(ctx, foreignID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	row, err := s.findShelf(ctx, u.ID, foreignID, book)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if book == nil && row.BookID != 0 {
		if book, err = s.Store.GetBook(ctx, row.BookID); err != nil {
			s.fail(w, r, err)
			return
		}
	}

	var work *model.Work
	// No provider knows an unmatched import; its snapshot is all there is.
	if book == nil && !(row.Title != "" && strings.HasPrefix(foreignID, shelfimport.KeyPrefix)) {
		work, err = s.Metadata.Get(ctx, foreignID)
		switch {
		case err != nil && row.Title != "":
			// A provider outage must not block a status change.
			s.Logger.Warn("shelf: keeping the stored snapshot", "id", foreignID, "error", err)
		case err != nil:
			s.failUpstream(w, r, "looking up the book", err)
			return
		default:
			book, err = s.Store.FindBookForWork(ctx, work)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				s.fail(w, r, err)
				return
			}
			if book != nil && row.Title == "" {
				if row, err = s.findShelf(ctx, u.ID, foreignID, book); err != nil {
					s.fail(w, r, err)
					return
				}
			}
		}
	}

	if err := body.apply(&row.ShelfEntry, at); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch {
	case book != nil:
		row.BookID = book.ID
		b := workFromBook(*book)
		row.Snapshot(&b)
	case work != nil && work.Title != "":
		row.Snapshot(work)
	case row.Title == "":
		s.failUpstream(w, r, "looking up the book", fmt.Errorf("%s has no title", foreignID))
		return
	}
	if err := s.Store.UpsertShelfBook(ctx, row); err != nil {
		s.fail(w, r, err)
		return
	}
	items, err := s.shelfItems(ctx, []store.ShelfBook{*row}, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, items[0])
}

// findShelf returns the user's row for the work, or a fresh one.
func (s *Server) findShelf(ctx context.Context, userID int64, foreignID string, book *store.Book) (*store.ShelfBook, error) {
	var bookID int64
	if book != nil {
		bookID = book.ID
	}
	row, err := s.Store.FindShelfBook(ctx, userID, foreignID, bookID)
	if errors.Is(err, store.ErrNotFound) {
		return &store.ShelfBook{UserID: userID, ForeignID: foreignID}, nil
	}
	return row, err
}

// snapshotWork is the metadata shape of a shelf snapshot.
func snapshotWork(row *store.ShelfBook) model.Work {
	w := model.Work{
		ForeignID: row.ForeignID, Title: row.Title, CoverURL: row.CoverURL, PageCount: row.PageCount,
		Genres: row.Genres, Series: row.Series, PublishedDate: row.PublishedDate,
	}
	if row.Author != "" {
		w.Authors = []model.AuthorRef{{Name: row.Author}}
	}
	if row.DurationSeconds > 0 {
		w.Audiobook = &model.AudiobookInfo{DurationSeconds: row.DurationSeconds}
	}
	return w
}

// shelfItems builds the DTOs of rows: library state for linked rows, else the
// snapshot. The number of queries does not depend on len(rows).
func (s *Server) shelfItems(ctx context.Context, rows []store.ShelfBook, u *store.User) ([]model.ShelfItemDTO, error) {
	var ids []int64
	var unlinked []string
	for i := range rows {
		if rows[i].BookID != 0 {
			ids = append(ids, rows[i].BookID)
		} else {
			unlinked = append(unlinked, rows[i].ForeignID)
		}
	}
	linked, err := s.Store.BooksByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	byForeignID, err := s.Store.BooksByForeignIDs(ctx, unlinked)
	if err != nil {
		return nil, err
	}
	works := make([]model.Work, len(rows))
	local := make([]*store.Book, len(rows))
	for i := range rows {
		b := linked[rows[i].BookID]
		if b == nil {
			b = byForeignID[rows[i].ForeignID]
		}
		if b != nil {
			works[i], local[i] = workFromBook(*b), b
		} else {
			works[i] = snapshotWork(&rows[i])
		}
	}
	books, err := s.assembleBooks(ctx, works, local, u)
	if err != nil {
		return nil, err
	}
	out := make([]model.ShelfItemDTO, len(rows))
	for i := range rows {
		out[i] = model.ShelfItemDTO{ShelfEntry: rows[i].ShelfEntry, Book: books[i]}
	}
	return out, nil
}

func (s *Server) handleShelfDelete(w http.ResponseWriter, r *http.Request) {
	ctx, foreignID := r.Context(), r.PathValue("foreignId")
	var bookID int64
	switch b, err := s.Store.GetBookByForeignID(ctx, foreignID); {
	case err == nil:
		bookID = b.ID
	case !errors.Is(err, store.ErrNotFound):
		s.fail(w, r, err)
		return
	}
	if err := s.Store.DeleteShelfBook(ctx, currentUser(r).ID, foreignID, bookID); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// maxImportBytes bounds an uploaded library export.
const maxImportBytes = 10 << 20

// importTimeout is generous: a large library is matched at two lookups a second.
const importTimeout = 24 * time.Hour

// handleShelfImport reads a Goodreads or StoryGraph export from the multipart
// part "file" and imports it in the background.
func (s *Server) handleShelfImport(w http.ResponseWriter, r *http.Request) {
	// The margin covers the multipart framing.
	r.Body = http.MaxBytesReader(w, r.Body, maxImportBytes+64<<10)
	form, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "expected a multipart upload")
		return
	}
	for {
		part, err := form.NextPart()
		if err != nil {
			writeImportError(w, err, `missing "file" part`)
			return
		}
		if part.FormName() != "file" {
			continue
		}
		file, err := shelfimport.Parse(part)
		if err != nil {
			writeImportError(w, err, err.Error())
			return
		}
		job, err := s.imports.Begin(currentUser(r).ID, file)
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		s.runBackground(importTimeout, job.Run)
		writeJSON(w, http.StatusAccepted, map[string]string{"importId": job.ID})
		return
	}
}

// writeImportError answers 413 for an oversized upload, else 400 with msg.
func writeImportError(w http.ResponseWriter, err error, msg string) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "the file is larger than 10 MiB")
		return
	}
	writeError(w, http.StatusBadRequest, msg)
}

// handleShelfImportStatus reports one of the caller's imports; the id "latest"
// names the most recent one.
func (s *Server) handleShelfImportStatus(w http.ResponseWriter, r *http.Request) {
	summary, ok := s.imports.Summary(currentUser(r).ID, r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	writeJSON(w, http.StatusOK, summary)
}
