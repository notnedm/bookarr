package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// registerHistoryActionRoutes adds the §20.4 routes.
func (s *Server) registerHistoryActionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/history/{id}/blocklist", auth.Require(model.PermManageLibrary, s.handleBlocklistHistory))
}

// handleBlocklistHistory blocklists the release of a "grabbed" event, and on
// request removes what was imported from it and searches again.
func (s *Server) handleBlocklistHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		RemoveFiles bool `json:"removeFiles"`
		Search      bool `json:"search"`
	}
	// The body is optional.
	if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	event, err := s.Store.GetHistory(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if event.Event != "grabbed" {
		writeError(w, http.StatusBadRequest, "only grabbed releases can be blocklisted")
		return
	}
	media, err := s.Store.GetMedia(ctx, event.MediaID)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	// Events recorded before 0.5 have none of these.
	text := func(key string) string { v, _ := event.Data[key].(string); return v }
	number, _ := event.Data["downloadId"].(float64)
	downloadID := int64(number)
	entry := store.BlocklistEntry{
		MediaID: media.ID, GUID: text("guid"), SourceTitle: event.SourceTitle, Indexer: text("indexer"), InfoURL: text("infoUrl"),
	}
	// A GUID that must not be shown is left out of the history; the download
	// still has it.
	if entry.GUID == "" && downloadID != 0 {
		d, err := s.Store.GetDownload(ctx, downloadID)
		switch {
		case err == nil:
			entry.GUID = d.GUID
		case !errors.Is(err, store.ErrNotFound):
			s.fail(w, r, err)
			return
		}
	}
	user := currentUser(r)
	name := user.Username
	if auth.IsSystem(user) {
		name = "API key"
	}
	entry.Reason = "Blocklisted from history by " + name

	// From here on the outcome must not depend on the client staying around.
	ctx = context.WithoutCancel(ctx)
	var files []int64 // still to be removed
	if body.RemoveFiles && downloadID != 0 {
		if files, err = s.downloadFiles(ctx, media.ID, downloadID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	status := http.StatusCreated
	added, err := s.Store.AddBlocklistOnce(ctx, &entry)
	switch {
	case err != nil:
		s.fail(w, r, err)
		return
	case added:
		data := map[string]any{"indexer": entry.Indexer}
		if entry.InfoURL != "" {
			data["infoUrl"] = entry.InfoURL
		}
		if err := s.Store.AddHistory(ctx, &store.HistoryEvent{
			BookID: media.BookID, MediaID: media.ID, MediaType: media.MediaType,
			Event: "blocklisted", SourceTitle: entry.SourceTitle, Data: data, UserID: user.ID,
		}); err != nil {
			s.fail(w, r, err)
			return
		}
	case len(files) == 0:
		writeError(w, http.StatusConflict, "this release is already blocklisted")
		return
	default:
		// An earlier request blocklisted it but left files behind: finish that.
		status = http.StatusOK
		entries, err := s.Store.MediaBlocklist(ctx, media.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if i := slices.IndexFunc(entries, func(e store.BlocklistEntry) bool {
			if entry.GUID != "" {
				return e.GUID == entry.GUID
			}
			return strings.EqualFold(e.SourceTitle, entry.SourceTitle)
		}); i >= 0 {
			entry = entries[i]
		}
	}
	for _, id := range files {
		if err := s.Library.DeleteFile(ctx, id); err != nil && !errors.Is(err, store.ErrNotFound) {
			s.fail(w, r, err)
			return
		}
	}
	if body.Search {
		s.startSearch(media.ID)
	}
	out, err := s.blocklistDTOs(ctx, []store.BlocklistEntry{entry})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, status, out[0])
}

// downloadFiles returns the ids of the files of a media that were imported from
// a download and are still there.
func (s *Server) downloadFiles(ctx context.Context, mediaID, downloadID int64) ([]int64, error) {
	ids, err := s.Store.DownloadFileIDs(ctx, mediaID, downloadID)
	if err != nil {
		return nil, err
	}
	files, err := s.Store.ListFiles(ctx, mediaID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(ids, func(id int64) bool {
		return !slices.ContainsFunc(files, func(f store.MediaFile) bool { return f.ID == id })
	}), nil
}
