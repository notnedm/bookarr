package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

const autoSearchTimeout = 10 * time.Minute

// requestMu makes the check-then-write of request creation and state changes
// atomic.
var requestMu sync.Mutex

func (s *Server) registerRequestRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/requests", auth.RequireUser(s.handleListRequests))
	mux.HandleFunc("GET /api/v1/requests/count", auth.RequireUser(s.handleCountRequests))
	mux.HandleFunc("POST /api/v1/requests", auth.Require(model.PermRequest, requireAccount(s.handleCreateRequests)))
	mux.HandleFunc("POST /api/v1/requests/{id}/approve", auth.Require(model.PermManageRequests, requireAccount(s.handleApproveRequest)))
	mux.HandleFunc("POST /api/v1/requests/{id}/decline", auth.Require(model.PermManageRequests, requireAccount(s.handleDeclineRequest)))
	mux.HandleFunc("POST /api/v1/requests/{id}/retry", auth.Require(model.PermManageRequests, requireAccount(s.handleRetryRequest)))
	mux.HandleFunc("DELETE /api/v1/requests/{id}", auth.RequireUser(s.handleDeleteRequest))
}

// requestScope is the requester to restrict listings to; 0 means everyone.
func requestScope(r *http.Request) int64 {
	u := currentUser(r)
	if !u.Permissions.Has(model.PermManageRequests) || r.URL.Query().Get("mine") == "1" {
		return u.ID
	}
	return 0
}

func (s *Server) handleListRequests(w http.ResponseWriter, r *http.Request) {
	take, skip := pageParams(r)
	filter := store.RequestFilter{RequestedBy: requestScope(r), Limit: take, Offset: skip}
	switch status := model.RequestStatus(r.URL.Query().Get("filter")); status {
	case "", "all":
	case model.RequestPending, model.RequestApproved, model.RequestAvailable, model.RequestDeclined, model.RequestFailed:
		filter.Status = status
	default:
		writeError(w, http.StatusBadRequest, "unknown filter")
		return
	}
	requests, total, err := s.Store.ListRequests(r.Context(), filter)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	dtos, err := s.requestDTOs(r.Context(), requests, currentUser(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, model.Page[model.RequestDTO]{Results: dtos, Total: total})
}

func (s *Server) handleCountRequests(w http.ResponseWriter, r *http.Request) {
	counts, err := s.Store.CountRequests(r.Context(), requestScope(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, counts)
}

// requestDTOs builds DTOs with a number of queries independent of len(requests).
func (s *Server) requestDTOs(ctx context.Context, requests []store.Request, viewer *store.User) ([]model.RequestDTO, error) {
	var bookIDs, userIDs []int64
	for _, q := range requests {
		bookIDs = append(bookIDs, q.BookID)
		userIDs = append(userIDs, q.RequestedBy)
		if q.ModifiedBy != 0 {
			userIDs = append(userIDs, q.ModifiedBy)
		}
	}
	slices.Sort(bookIDs)
	bookIDs = slices.Compact(bookIDs)
	byID, err := s.Store.BooksByIDs(ctx, bookIDs)
	if err != nil {
		return nil, err
	}
	books := make([]store.Book, 0, len(byID))
	for _, b := range byID {
		books = append(books, *b)
	}
	bookList, err := s.libraryDTOs(ctx, books, viewer)
	if err != nil {
		return nil, err
	}
	bookDTOs := make(map[int64]model.BookDTO, len(bookList))
	for _, b := range bookList {
		bookDTOs[b.ID] = b
	}
	users, err := s.Store.UsersByIDs(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	ownerID, err := s.ownerID(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]model.RequestDTO, len(requests))
	for i, q := range requests {
		out[i] = model.RequestDTO{
			ID: q.ID, MediaType: q.MediaType, Status: q.Status, Note: q.Note,
			Book:        bookDTOs[q.BookID],
			RequestedBy: userDTO(users[q.RequestedBy], ownerID),
			CreatedAt:   q.CreatedAt, UpdatedAt: q.UpdatedAt,
		}
		if u, ok := users[q.ModifiedBy]; ok {
			dto := userDTO(u, ownerID)
			out[i].ModifiedBy = &dto
		}
	}
	return out, nil
}

func (s *Server) writeRequest(w http.ResponseWriter, r *http.Request, status int, q store.Request) {
	dtos, err := s.requestDTOs(r.Context(), []store.Request{q}, currentUser(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, status, dtos[0])
}

func (s *Server) handleCreateRequests(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := currentUser(r)
	var body struct {
		ForeignID  string            `json:"foreignId"`
		MediaTypes []model.MediaType `json:"mediaTypes"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.ForeignID) == "" || len(body.MediaTypes) == 0 {
		writeError(w, http.StatusBadRequest, "foreignId and mediaTypes are required")
		return
	}
	for _, mt := range body.MediaTypes {
		if !mt.Valid() {
			writeError(w, http.StatusBadRequest, "unknown media type "+string(mt))
			return
		}
	}
	slices.Sort(body.MediaTypes)
	slices.Reverse(body.MediaTypes) // display order: ebook, audiobook
	mediaTypes := slices.Compact(body.MediaTypes)

	work, err := s.Metadata.Get(ctx, body.ForeignID)
	if err != nil {
		s.failUpstream(w, r, "Metadata lookup failed", err)
		return
	}

	requestMu.Lock()
	defer requestMu.Unlock()

	bookID, err := s.Library.AddBook(ctx, work, nil, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	existing, _, err := s.Store.ListRequests(ctx, store.RequestFilter{BookID: bookID})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Check every media type before creating anything.
	for _, mt := range mediaTypes {
		media, err := s.Store.GetBookMedia(ctx, bookID, mt)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.fail(w, r, err)
			return
		}
		if media != nil && media.Status == store.MediaAvailable {
			writeError(w, http.StatusConflict, "the "+string(mt)+" is already available")
			return
		}
		if slices.ContainsFunc(existing, func(q store.Request) bool {
			return q.MediaType == mt && (q.Status == model.RequestPending || q.Status == model.RequestApproved)
		}) {
			writeError(w, http.StatusConflict, "the "+string(mt)+" has already been requested")
			return
		}
	}

	autoApprove := user.Permissions.Has(model.PermAutoApprove) || user.Permissions.Has(model.PermManageRequests)
	settings, err := s.Store.Acquisition(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	created := make([]store.Request, 0, len(mediaTypes))
	for _, mt := range mediaTypes {
		q := store.Request{BookID: bookID, MediaType: mt, Status: model.RequestPending, RequestedBy: user.ID}
		if err := s.Store.CreateRequest(ctx, &q); err != nil {
			s.fail(w, r, err)
			return
		}
		if err := s.requestHistory(ctx, q, "requested", work.Title, user.ID, nil); err != nil {
			s.fail(w, r, err)
			return
		}
		if autoApprove {
			// On failure the request stays pending and can be approved by hand,
			// which surfaces the error; a new request would be refused.
			approved := q
			if err := s.approveRequest(ctx, &approved, user.ID, settings.SearchOnApprove); err != nil {
				s.Logger.Error("auto-approving request", "request", q.ID, "error", err)
			} else {
				q = approved
			}
		}
		created = append(created, q)
	}
	dtos, err := s.requestDTOs(ctx, created, user)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, dtos)
}

func (s *Server) requestHistory(ctx context.Context, q store.Request, event, title string, userID int64, data map[string]any) error {
	h := store.HistoryEvent{
		BookID: q.BookID, MediaType: q.MediaType, Event: event, SourceTitle: title, UserID: userID, Data: data,
	}
	media, err := s.Store.GetBookMedia(ctx, q.BookID, q.MediaType)
	switch {
	case err == nil:
		h.MediaID = media.ID
	case !errors.Is(err, store.ErrNotFound):
		return err
	}
	return s.Store.AddHistory(ctx, &h)
}

// approveRequest adds the requested media to the library, marks q approved and,
// when search is set, starts an automatic search in the background.
func (s *Server) approveRequest(ctx context.Context, q *store.Request, by int64, search bool) error {
	book, err := s.Store.GetBook(ctx, q.BookID)
	if err != nil {
		return err
	}
	work := workFromBook(*book)
	if _, err := s.Library.AddBook(ctx, &work, []model.MediaType{q.MediaType}, true); err != nil {
		return err
	}
	media, err := s.Store.GetBookMedia(ctx, q.BookID, q.MediaType)
	if err != nil {
		return err
	}
	q.Status, q.Note, q.ModifiedBy = model.RequestApproved, "", by
	if media.Status == store.MediaAvailable {
		q.Status = model.RequestAvailable
	}
	if err := s.Store.UpdateRequest(ctx, q); err != nil {
		return err
	}
	if err := s.requestHistory(ctx, *q, "approved", book.Title, by, nil); err != nil {
		return err
	}
	if search && media.Status != store.MediaAvailable {
		mediaID := media.ID
		s.runBackground(autoSearchTimeout, func(ctx context.Context) {
			// Finding nothing is fine: the request stays approved and the
			// missing search tries again.
			if _, err := s.Acquisition.AutoSearch(ctx, mediaID); err != nil {
				s.Logger.Error("automatic search", "media", mediaID, "error", err)
			}
		})
	}
	return nil
}

// abandonMedia stops acquiring one media type of a book after an approved
// request for it was declined or deleted, unless another request still wants
// it. The media is unmonitored and, when it has no files yet, its downloads are
// removed. A download that cannot be removed is logged and stays in the queue.
func (s *Server) abandonMedia(ctx context.Context, bookID int64, mt model.MediaType) error {
	requests, _, err := s.Store.ListRequests(ctx, store.RequestFilter{BookID: bookID})
	if err != nil {
		return err
	}
	if slices.ContainsFunc(requests, func(q store.Request) bool {
		return q.MediaType == mt && (q.Status == model.RequestPending || q.Status == model.RequestApproved)
	}) {
		return nil
	}
	media, err := s.Store.GetBookMedia(ctx, bookID, mt)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.Store.SetMediaMonitored(ctx, media.ID, false); err != nil {
		return err
	}
	files, err := s.Store.FilesByMediaIDs(ctx, []int64{media.ID})
	if err != nil || len(files[media.ID]) > 0 {
		return err
	}
	downloads, err := s.Store.ActiveDownloads(ctx)
	if err != nil {
		return err
	}
	for _, d := range downloads {
		if d.MediaID != media.ID {
			continue
		}
		if err := s.Acquisition.RemoveDownload(ctx, d.ID, true, false); err != nil {
			s.Logger.Warn("removing download of abandoned request", "download", d.ID, "media", media.ID, "error", err)
		}
	}
	return nil
}

// lockRequest loads the {id} request while holding requestMu and checks that
// its status is one of allowed. The caller must unlock when ok.
func (s *Server) lockRequest(w http.ResponseWriter, r *http.Request, allowed ...model.RequestStatus) (*store.Request, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	requestMu.Lock()
	q, err := s.Store.GetRequest(r.Context(), id)
	if err != nil {
		requestMu.Unlock()
		s.fail(w, r, err)
		return nil, false
	}
	if !slices.Contains(allowed, q.Status) {
		requestMu.Unlock()
		writeError(w, http.StatusConflict, "request is "+string(q.Status))
		return nil, false
	}
	return q, true
}

func (s *Server) handleApproveRequest(w http.ResponseWriter, r *http.Request) {
	q, ok := s.lockRequest(w, r, model.RequestPending, model.RequestDeclined, model.RequestFailed)
	if !ok {
		return
	}
	defer requestMu.Unlock()
	settings, err := s.Store.Acquisition(r.Context())
	if err == nil {
		err = s.approveRequest(r.Context(), q, currentUser(r).ID, settings.SearchOnApprove)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeRequest(w, r, http.StatusOK, *q)
}

func (s *Server) handleRetryRequest(w http.ResponseWriter, r *http.Request) {
	q, ok := s.lockRequest(w, r, model.RequestApproved, model.RequestFailed)
	if !ok {
		return
	}
	defer requestMu.Unlock()
	// Approving again restores a removed media row and always searches.
	if err := s.approveRequest(r.Context(), q, currentUser(r).ID, true); err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeRequest(w, r, http.StatusAccepted, *q)
}

func (s *Server) handleDeclineRequest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Reason string `json:"reason"`
	}
	if r.ContentLength != 0 && !readBody(w, r, &body) {
		return
	}
	q, ok := s.lockRequest(w, r, model.RequestPending, model.RequestApproved, model.RequestFailed)
	if !ok {
		return
	}
	defer requestMu.Unlock()
	ctx := r.Context()
	wasApproved := q.Status == model.RequestApproved
	q.Status, q.Note, q.ModifiedBy = model.RequestDeclined, strings.TrimSpace(body.Reason), currentUser(r).ID
	if err := s.Store.UpdateRequest(ctx, q); err != nil {
		s.fail(w, r, err)
		return
	}
	if wasApproved {
		if err := s.abandonMedia(ctx, q.BookID, q.MediaType); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	book, err := s.Store.GetBook(ctx, q.BookID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var data map[string]any
	if q.Note != "" {
		data = map[string]any{"reason": q.Note}
	}
	if err := s.requestHistory(ctx, *q, "declined", book.Title, q.ModifiedBy, data); err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeRequest(w, r, http.StatusOK, *q)
}

func (s *Server) handleDeleteRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	requestMu.Lock()
	defer requestMu.Unlock()
	q, err := s.Store.GetRequest(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	u := currentUser(r)
	if !u.Permissions.Has(model.PermManageRequests) && (q.RequestedBy != u.ID || q.Status != model.RequestPending) {
		writeError(w, http.StatusForbidden, "permission denied")
		return
	}
	if err := s.Store.DeleteRequest(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	if q.Status == model.RequestApproved {
		if err := s.abandonMedia(r.Context(), q.BookID, q.MediaType); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
