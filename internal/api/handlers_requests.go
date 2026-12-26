package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/events"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/notify"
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
	mux.HandleFunc("POST /api/v1/requests/batch", auth.Require(model.PermRequest, requireAccount(s.handleBatchRequests)))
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
	case "needs-action":
		filter.NeedsAction = true
	case "other": // everything "needs-action" does not list
		filter.ExcludeNeedsAction = true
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
			ID: q.ID, MediaType: q.MediaType, Status: q.Status, Note: q.Note, Kindle: q.Kindle,
			Book:        bookDTOs[q.BookID],
			RequestedBy: userRefDTO(users[q.RequestedBy], ownerID),
			CreatedAt:   q.CreatedAt, UpdatedAt: q.UpdatedAt,
		}
		if u, ok := users[q.ModifiedBy]; ok {
			dto := userRefDTO(u, ownerID)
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

// requestedMediaTypes validates and deduplicates the media types of a request,
// answering 400 itself.
func requestedMediaTypes(w http.ResponseWriter, mediaTypes []model.MediaType) ([]model.MediaType, bool) {
	for _, mt := range mediaTypes {
		if !mt.Valid() {
			writeError(w, http.StatusBadRequest, "unknown media type "+string(mt))
			return nil, false
		}
	}
	slices.Sort(mediaTypes)
	slices.Reverse(mediaTypes) // display order: ebook, audiobook
	return slices.Compact(mediaTypes), true
}

// requestConflict says why a media type cannot be requested again.
type requestConflict string

func (e requestConflict) Error() string { return string(e) }

// errCollection refuses requests for omnibus editions: collections are never
// library books, their parts are.
var errCollection = errors.New("This is an omnibus edition — request its books instead")

// requestWork requests the media types of work for user, approving at once
// when the user may. A type already available or requested is skipped when
// skipExisting is set; otherwise nothing is created and a requestConflict is
// returned. A collection is refused with errCollection. The caller holds
// requestMu.
func (s *Server) requestWork(ctx context.Context, user *store.User, work *model.Work, mediaTypes []model.MediaType, kindle, skipExisting bool) ([]store.Request, error) {
	if len(work.Collection) > 0 {
		return nil, errCollection
	}
	bookID, err := s.Library.AddBook(ctx, work, nil, false)
	if err != nil {
		return nil, err
	}
	existing, _, err := s.Store.ListRequests(ctx, store.RequestFilter{BookID: bookID})
	if err != nil {
		return nil, err
	}
	// Check every media type before creating anything.
	wanted := make([]model.MediaType, 0, len(mediaTypes))
	for _, mt := range mediaTypes {
		media, err := s.Store.GetBookMedia(ctx, bookID, mt)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		var conflict requestConflict
		if media != nil && media.Status == store.MediaAvailable {
			conflict = requestConflict("the " + string(mt) + " is already available")
		} else if slices.ContainsFunc(existing, func(q store.Request) bool {
			return q.MediaType == mt && (q.Status == model.RequestPending || q.Status == model.RequestApproved)
		}) {
			conflict = requestConflict("the " + string(mt) + " has already been requested")
		}
		switch {
		case conflict == "":
			wanted = append(wanted, mt)
		case !skipExisting:
			return nil, conflict
		}
	}
	if len(wanted) == 0 {
		return nil, nil
	}

	autoApprove := user.Permissions.Has(model.PermAutoApprove) || user.Permissions.Has(model.PermManageRequests)
	settings, err := s.Store.Acquisition(ctx)
	if err != nil {
		return nil, err
	}
	created := make([]store.Request, 0, len(wanted))
	for _, mt := range wanted {
		q := store.Request{
			BookID: bookID, MediaType: mt, Status: model.RequestPending, RequestedBy: user.ID,
			Kindle: kindle && mt == model.MediaEbook,
		}
		if err := s.Store.CreateRequest(ctx, &q); err != nil {
			return nil, err
		}
		if err := s.requestHistory(ctx, q, "requested", work.Title, user.ID, nil); err != nil {
			return nil, err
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
		if q.Status == model.RequestPending {
			s.Notify.Send(ctx, notify.Event{
				Type: notify.RequestPending, Title: "New " + string(mt) + " request: " + work.Title,
				Message: user.Username + " requested the " + string(mt) + ".", BookID: bookID, MediaType: mt,
				User: &notify.User{ID: user.ID}, Path: "/requests", Audience: notify.AudienceManagers,
			})
		}
		created = append(created, q)
	}
	return created, nil
}

func (s *Server) writeCreatedRequests(w http.ResponseWriter, r *http.Request, created []store.Request) {
	dtos, err := s.requestDTOs(r.Context(), created, currentUser(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, dtos)
}

func (s *Server) handleCreateRequests(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var body struct {
		ForeignID   string            `json:"foreignId"`
		ProviderIDs model.ProviderIDs `json:"providerIds"`
		MediaTypes  []model.MediaType `json:"mediaTypes"`
		Kindle      bool              `json:"kindle"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.ForeignID) == "" || len(body.MediaTypes) == 0 {
		writeError(w, http.StatusBadRequest, "foreignId and mediaTypes are required")
		return
	}
	mediaTypes, ok := requestedMediaTypes(w, body.MediaTypes)
	if !ok {
		return
	}
	work, err := s.Metadata.GetPinned(ctx, body.ForeignID, body.ProviderIDs)
	if err != nil {
		s.failUpstream(w, r, "Metadata lookup failed", err)
		return
	}

	requestMu.Lock()
	defer requestMu.Unlock()
	created, err := s.requestWork(ctx, currentUser(r), work, mediaTypes, body.Kindle, false)
	var conflict requestConflict
	switch {
	case errors.As(err, &conflict):
		writeError(w, http.StatusConflict, string(conflict))
	case errors.Is(err, errCollection):
		writeError(w, http.StatusBadRequest, err.Error())
	case err != nil:
		s.fail(w, r, err)
	default:
		s.writeCreatedRequests(w, r, created)
	}
}

const (
	maxBatchBooks    = 100
	batchConcurrency = 4
)

// handleBatchRequests requests several books at once ("Request series"),
// skipping collections and what is already available or requested.
func (s *Server) handleBatchRequests(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var body struct {
		ForeignIDs  []string                     `json:"foreignIds"`
		ProviderIDs map[string]model.ProviderIDs `json:"providerIds"` // by foreign id
		MediaTypes  []model.MediaType            `json:"mediaTypes"`
		Kindle      bool                         `json:"kindle"`
	}
	if !readBody(w, r, &body) {
		return
	}
	ids := make([]string, 0, len(body.ForeignIDs))
	seen := make(map[string]bool, len(body.ForeignIDs))
	for _, id := range body.ForeignIDs {
		if strings.TrimSpace(id) != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 || len(body.MediaTypes) == 0 {
		writeError(w, http.StatusBadRequest, "foreignIds and mediaTypes are required")
		return
	}
	if len(ids) > maxBatchBooks {
		writeError(w, http.StatusBadRequest, "too many books in one request")
		return
	}
	mediaTypes, ok := requestedMediaTypes(w, body.MediaTypes)
	if !ok {
		return
	}

	// Every book is looked up before anything is created.
	works := make([]*model.Work, len(ids))
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	slots := make(chan struct{}, batchConcurrency)
	for i, id := range ids {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			works[i], errs[i] = s.Metadata.GetPinned(ctx, id, body.ProviderIDs[id])
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			s.failUpstream(w, r, "Metadata lookup failed", err)
			return
		}
	}

	requestMu.Lock()
	defer requestMu.Unlock()
	created := []store.Request{}
	for _, work := range works {
		requests, err := s.requestWork(ctx, currentUser(r), work, mediaTypes, body.Kindle, true)
		if errors.Is(err, errCollection) {
			s.Logger.Info("batch request skipped a book", "foreignId", work.ForeignID, "reason", err)
			continue
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		created = append(created, requests...)
	}
	s.writeCreatedRequests(w, r, created)
}

// announceRequest tells the requester that q was approved or declined.
func (s *Server) announceRequest(ctx context.Context, q store.Request, outcome string) error {
	// Without a viewer the DTO holds nothing the requester may not see.
	dtos, err := s.requestDTOs(ctx, []store.Request{q}, nil)
	if err != nil {
		return err
	}
	dto := dtos[0]
	n := model.NotificationDTO{
		Type:  "request." + outcome,
		Title: "Your " + string(q.MediaType) + " request for " + dto.Book.Title + " was " + outcome,
		Link:  "/book/" + url.QueryEscape(dto.Book.ForeignID),
	}
	if q.Status == model.RequestDeclined {
		n.Body = q.Note
	}
	s.notify(ctx, q.RequestedBy, n)
	s.Notify.Send(ctx, notify.Event{
		Type: n.Type, Title: n.Title, Message: n.Body, BookID: q.BookID, MediaType: q.MediaType,
		User: &notify.User{ID: q.RequestedBy}, Audience: notify.AudienceUser,
	})
	// The requester only: the DTO carries their email and the decline reason.
	s.publish(events.Event{Type: "request.updated", UserID: q.RequestedBy, Data: dto})
	return nil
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
// removed; a pack that also covers wanted media is kept and only stops covering
// this one. A download that cannot be removed is logged and stays in the queue.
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
	covered, err := s.Store.DownloadMedia(ctx, downloads)
	if err != nil {
		return err
	}
	for _, d := range downloads {
		if !slices.Contains(covered[d.ID], media.ID) {
			continue
		}
		other, err := s.wantedMedia(ctx, covered[d.ID], media.ID)
		if err != nil {
			return err
		}
		if other == 0 {
			if err := s.Acquisition.RemoveDownload(ctx, d.ID, true, false); err != nil {
				s.Logger.Warn("removing download of abandoned request", "download", d.ID, "media", media.ID, "error", err)
			}
			continue
		}
		if err := s.Acquisition.DetachMedia(ctx, d.ID, media.ID); err != nil {
			return err
		}
	}
	return nil
}

// wantedMedia returns the first of mediaIDs other than except that is monitored
// or has an open request, or 0.
func (s *Server) wantedMedia(ctx context.Context, mediaIDs []int64, except int64) (int64, error) {
	for _, id := range mediaIDs {
		if id == except {
			continue
		}
		m, err := s.Store.GetMedia(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if m.Monitored {
			return id, nil
		}
		requests, _, err := s.Store.ListRequests(ctx, store.RequestFilter{BookID: m.BookID})
		if err != nil {
			return 0, err
		}
		if slices.ContainsFunc(requests, func(q store.Request) bool {
			return q.MediaType == m.MediaType && (q.Status == model.RequestPending || q.Status == model.RequestApproved)
		}) {
			return id, nil
		}
	}
	return 0, nil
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
	if err == nil {
		err = s.announceRequest(r.Context(), *q, "approved")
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
	if err := s.announceRequest(ctx, *q, "declined"); err != nil {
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
