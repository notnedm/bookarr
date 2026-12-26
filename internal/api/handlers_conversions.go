package api

import (
	"errors"
	"net/http"

	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// finishedConversions is how many finished jobs the list includes.
const finishedConversions = 50

// handleEnqueueConversion queues a Kindle conversion of a book's ebook.
func (s *Server) handleEnqueueConversion(w http.ResponseWriter, r *http.Request) {
	id, mt, ok := libraryMediaPath(w, r)
	if !ok {
		return
	}
	if mt != model.MediaEbook {
		writeError(w, http.StatusBadRequest, "only ebooks can be converted")
		return
	}
	m, err := s.Store.GetBookMedia(r.Context(), id, mt)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, err = s.Library.EnqueueConversion(r.Context(), m.ID, currentUser(r).ID)
	switch {
	case errors.Is(err, library.ErrKindleCompatible), errors.Is(err, library.ErrNoEPUB),
		errors.Is(err, library.ErrConversionRunning):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, library.ErrConversionUnavailable):
		writeError(w, http.StatusBadRequest, err.Error())
	case err != nil:
		s.fail(w, r, err)
	default:
		writeJSON(w, http.StatusAccepted, map[string]bool{"started": true})
	}
}

func (s *Server) handleListConversions(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var requestedBy int64 // 0 = everyone's
	if !u.Permissions.Has(model.PermManageLibrary) || r.URL.Query().Get("mine") == "1" {
		requestedBy = u.ID
	}
	status := model.ConversionStatus(r.URL.Query().Get("status"))
	switch status {
	case "", model.ConversionQueued, model.ConversionRunning, model.ConversionCompleted, model.ConversionFailed:
	default:
		writeError(w, http.StatusBadRequest, "invalid status")
		return
	}
	jobs, err := s.Store.ListConversionJobs(r.Context(), requestedBy, status, finishedConversions)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	dtos, err := s.Library.ConversionDTOs(r.Context(), jobs)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dtos)
}

func (s *Server) handleCancelConversion(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	job, err := s.Store.GetConversionJob(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	u := currentUser(r)
	if !u.Permissions.Has(model.PermManageLibrary) && job.RequestedBy != u.ID {
		writeError(w, http.StatusForbidden, "permission denied")
		return
	}
	switch err := s.Library.CancelConversion(r.Context(), id); {
	case errors.Is(err, store.ErrNotFound): // started or finished meanwhile
		writeError(w, http.StatusConflict, "only a queued conversion can be cancelled")
	case err != nil:
		s.fail(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
