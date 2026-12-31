package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/acquisition"
	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func (s *Server) registerActivityRoutes(mux *http.ServeMux) {
	manage := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, auth.Require(model.PermManageLibrary, h))
	}
	manage("GET /api/v1/queue", s.handleQueue)
	manage("DELETE /api/v1/queue/{id}", s.handleRemoveDownload)
	manage("GET /api/v1/history", s.handleHistory)
	manage("GET /api/v1/wanted/missing", s.handleWantedMissing)
	manage("GET /api/v1/blocklist", s.handleBlocklist)
	manage("DELETE /api/v1/blocklist/{id}", s.handleDeleteBlocklist)
	s.registerSeriesAcqRoutes(mux)
}

// handleQueue lists the downloads that are neither imported nor failed, and the
// failed ones nobody has retried or removed yet.
func (s *Server) handleQueue(w http.ResponseWriter, r *http.Request) {
	downloads, err := s.Store.ActiveDownloads(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	failed, err := s.Store.FailedDownloads(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	downloads = append(downloads, failed...)
	out, err := s.downloadDTOs(r.Context(), downloads)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// downloadDTOs joins downloads with their media, book and client, in order.
func (s *Server) downloadDTOs(ctx context.Context, downloads []store.Download) ([]model.DownloadDTO, error) {
	covered, err := s.Store.DownloadMedia(ctx, downloads)
	if err != nil {
		return nil, err
	}
	var mediaIDs []int64
	for _, ids := range covered {
		mediaIDs = append(mediaIDs, ids...)
	}
	media, books, err := s.mediaBooks(ctx, mediaIDs)
	if err != nil {
		return nil, err
	}
	clients, err := s.Store.ListDownloadClients(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]model.DownloadDTO, len(downloads))
	for i, d := range downloads {
		out[i] = model.DownloadDTO{
			ID: d.ID, MediaID: d.MediaID, Title: d.ReleaseTitle, Indexer: d.Indexer, Protocol: d.Protocol, Size: d.Size,
			Status: d.Status, Progress: d.Progress, ETASeconds: d.ETASeconds, Error: d.Error, Message: d.Message, AddedAt: d.AddedAt,
			InfoURL: d.InfoURL,
		}
		if j := slices.IndexFunc(clients, func(c store.DownloadClient) bool { return c.ID == d.DownloadClientID }); j >= 0 {
			out[i].DownloadClient = clients[j].Name
		}
		var pack []model.PackBook
		series := ""
		for _, id := range covered[d.ID] {
			m, ok := media[id]
			b := books[m.BookID]
			if !ok || b == nil {
				continue
			}
			if len(pack) == 0 {
				out[i].MediaID, out[i].BookID, out[i].MediaType = m.ID, m.BookID, m.MediaType
				out[i].BookTitle, out[i].CoverURL = b.Title, b.CoverURL
				series = b.Series
			}
			pack = append(pack, model.PackBook{BookID: b.ID, MediaID: m.ID, Title: b.Title, Position: b.SeriesPosition})
		}
		if len(pack) > 1 {
			slices.SortStableFunc(pack, func(a, b model.PackBook) int {
				x, _ := strconv.ParseFloat(a.Position, 64)
				y, _ := strconv.ParseFloat(b.Position, 64)
				return cmp.Compare(x, y)
			})
			out[i].Books = pack
			out[i].BookTitle = fmt.Sprintf("%s (%d books)", cmp.Or(series, out[i].BookTitle), len(pack))
		}
	}
	return out, nil
}

// mediaBooks loads the given media and their books.
func (s *Server) mediaBooks(ctx context.Context, mediaIDs []int64) (map[int64]store.BookMedia, map[int64]*store.Book, error) {
	media, err := s.Store.MediaByIDs(ctx, mediaIDs)
	if err != nil {
		return nil, nil, err
	}
	bookIDs := make([]int64, 0, len(media))
	for _, m := range media {
		bookIDs = append(bookIDs, m.BookID)
	}
	books, err := s.Store.BooksByIDs(ctx, bookIDs)
	return media, books, err
}

func (s *Server) handleRemoveDownload(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	q := r.URL.Query()
	removeFromClient, _ := strconv.ParseBool(q.Get("removeFromClient"))
	blocklist, _ := strconv.ParseBool(q.Get("blocklist"))
	switch err := s.Acquisition.RemoveDownload(r.Context(), id, removeFromClient, blocklist); {
	case errors.Is(err, acquisition.ErrClient):
		writeError(w, http.StatusBadGateway, err.Error())
	case err != nil:
		s.fail(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	take, skip := pageParams(r)
	events, total, err := s.Store.ListHistory(r.Context(), store.HistoryFilter{
		Event: r.URL.Query().Get("event"), Limit: take, Offset: skip,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.historyDTOs(r.Context(), events)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, model.Page[model.HistoryDTO]{Results: out, Total: total})
}

// historyDTOs resolves the book title and user of every event, in order.
func (s *Server) historyDTOs(ctx context.Context, events []store.HistoryEvent) ([]model.HistoryDTO, error) {
	var bookIDs, userIDs []int64
	for _, e := range events {
		if e.BookID != 0 {
			bookIDs = append(bookIDs, e.BookID)
		}
		if e.UserID != 0 {
			userIDs = append(userIDs, e.UserID)
		}
	}
	books, err := s.Store.BooksByIDs(ctx, bookIDs)
	if err != nil {
		return nil, err
	}
	users, err := s.Store.UsersByIDs(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	var ownerID int64
	if len(users) > 0 {
		owner, err := s.Store.Owner(ctx)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		if owner != nil {
			ownerID = owner.ID
		}
	}
	var grabbed []int64 // media of the grabbed events
	for _, e := range events {
		if e.Event == "grabbed" && !slices.Contains(grabbed, e.MediaID) {
			grabbed = append(grabbed, e.MediaID)
		}
	}
	blocked, err := s.Store.BlocklistForMedia(ctx, grabbed)
	if err != nil {
		return nil, err
	}
	out := make([]model.HistoryDTO, len(events))
	for i, e := range events {
		// Matched like a search does: by GUID or by title.
		if e.Event == "grabbed" && slices.ContainsFunc(blocked, func(b store.BlocklistEntry) bool {
			guid, _ := e.Data["guid"].(string)
			return b.MediaID == e.MediaID && ((guid != "" && b.GUID == guid) || strings.EqualFold(b.SourceTitle, e.SourceTitle))
		}) {
			if e.Data == nil {
				e.Data = map[string]any{}
			}
			e.Data["blocklisted"] = true
		}
		out[i] = model.HistoryDTO{
			ID: e.ID, BookID: e.BookID, MediaType: e.MediaType, Event: e.Event,
			SourceTitle: e.SourceTitle, Data: e.Data, CreatedAt: e.CreatedAt,
		}
		if b := books[e.BookID]; b != nil {
			out[i].BookTitle = b.Title
		}
		if u, ok := users[e.UserID]; ok {
			dto := userRefDTO(u, ownerID)
			out[i].User = &dto
		}
	}
	return out, nil
}

func (s *Server) handleWantedMissing(w http.ResponseWriter, r *http.Request) {
	take, skip := pageParams(r)
	books, total, err := s.Store.ListMissing(r.Context(), take, skip)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	user, _ := auth.UserFrom(r.Context())
	out, err := s.libraryDTOs(r.Context(), books, user)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, model.Page[model.BookDTO]{Results: out, Total: total})
}

type blocklistDTO struct {
	ID          int64           `json:"id"`
	BookID      int64           `json:"bookId,omitempty"`
	BookTitle   string          `json:"bookTitle,omitempty"`
	MediaID     int64           `json:"mediaId"`
	MediaType   model.MediaType `json:"mediaType,omitempty"`
	SourceTitle string          `json:"sourceTitle"`
	Indexer     string          `json:"indexer"`
	Reason      string          `json:"reason"`
	CreatedAt   time.Time       `json:"createdAt"`
	InfoURL     string          `json:"infoUrl,omitempty"`
}

func (s *Server) handleBlocklist(w http.ResponseWriter, r *http.Request) {
	entries, err := s.Store.ListBlocklist(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.blocklistDTOs(r.Context(), entries)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// blocklistDTOs joins blocklist entries with their book, in order.
func (s *Server) blocklistDTOs(ctx context.Context, entries []store.BlocklistEntry) ([]blocklistDTO, error) {
	mediaIDs := make([]int64, len(entries))
	for i := range entries {
		mediaIDs[i] = entries[i].MediaID
	}
	media, books, err := s.mediaBooks(ctx, mediaIDs)
	if err != nil {
		return nil, err
	}
	out := make([]blocklistDTO, len(entries))
	for i, e := range entries {
		out[i] = blocklistDTO{
			ID: e.ID, MediaID: e.MediaID, SourceTitle: e.SourceTitle, Indexer: e.Indexer, Reason: e.Reason, CreatedAt: e.CreatedAt,
			InfoURL: e.InfoURL,
		}
		if m, ok := media[e.MediaID]; ok {
			out[i].BookID, out[i].MediaType = m.BookID, m.MediaType
			if b := books[m.BookID]; b != nil {
				out[i].BookTitle = b.Title
			}
		}
	}
	return out, nil
}

func (s *Server) handleDeleteBlocklist(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.Store.DeleteBlocklist(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
