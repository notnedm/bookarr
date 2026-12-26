package api

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/notnedm/bookarr/internal/acquisition"
	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

const (
	maxManualBody  = acquisition.MaxNZBFileBytes + maxBodyBytes
	maxManualField = 16 << 10
)

// registerManualDownloadRoutes registers the routes of slice Acquire (§18.3).
func (s *Server) registerManualDownloadRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/library/{id}/media/{mediaType}/manual", auth.Require(model.PermManageLibrary, s.handleManualDownload))
	mux.HandleFunc("POST /api/v1/library/series/{id}/media/{mediaType}/manual", auth.Require(model.PermManageLibrary, s.handleSeriesManualDownload))
}

func (s *Server) handleManualDownload(w http.ResponseWriter, r *http.Request) {
	media, ok := s.libraryMedia(w, r)
	if !ok {
		return
	}
	m, ok := readManualDownload(w, r)
	if !ok {
		return
	}
	id, err := s.Acquisition.AddManual(r.Context(), media.ID, m)
	s.writeManualDownload(w, r, id, err)
}

func (s *Server) handleSeriesManualDownload(w http.ResponseWriter, r *http.Request) {
	seriesID, mt, ok := s.seriesMediaPath(w, r)
	if !ok {
		return
	}
	m, ok := readManualDownload(w, r)
	if !ok {
		return
	}
	id, err := s.Acquisition.AddManualSeries(r.Context(), seriesID, mt, m)
	s.writeManualDownload(w, r, id, err)
}

// readManualDownload reads a JSON or multipart body, answering 400 itself.
func readManualDownload(w http.ResponseWriter, r *http.Request) (acquisition.ManualDownload, bool) {
	var m acquisition.ManualDownload
	var err error
	if contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); contentType == "multipart/form-data" {
		r.Body = http.MaxBytesReader(w, r.Body, maxManualBody)
		m, err = readManualMultipart(r)
	} else {
		var body struct {
			Magnet   string `json:"magnet"`
			URL      string `json:"url"`
			ClientID int64  `json:"clientId"`
			Title    string `json:"title"`
		}
		err = decodeJSON(r, &body)
		m = acquisition.ManualDownload{Magnet: body.Magnet, URL: body.URL, ClientID: body.ClientID, Title: body.Title}
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return m, false
	}
	return m, true
}

// readManualMultipart streams the form; nothing is spooled to disk.
func readManualMultipart(r *http.Request) (acquisition.ManualDownload, error) {
	var m acquisition.ManualDownload
	form, err := r.MultipartReader()
	if err != nil {
		return m, fmt.Errorf("invalid request body: %w", err)
	}
	for {
		part, err := form.NextPart()
		if err == io.EOF {
			return m, nil
		}
		if err != nil {
			return m, fmt.Errorf("invalid request body: %w", err)
		}
		name, limit := part.FormName(), maxManualField
		if name == "file" {
			limit = acquisition.MaxNZBFileBytes
		}
		data, err := io.ReadAll(io.LimitReader(part, int64(limit)+1))
		if err != nil {
			return m, fmt.Errorf("invalid request body: %w", err)
		}
		if len(data) > limit {
			return m, fmt.Errorf("%s is too large", name)
		}
		switch name {
		case "file":
			m.File, m.FileName = data, part.FileName()
		case "magnet":
			m.Magnet = string(data)
		case "url":
			m.URL = string(data)
		case "title":
			m.Title = string(data)
		case "clientId":
			if len(data) == 0 {
				continue
			}
			if m.ClientID, err = strconv.ParseInt(string(data), 10, 64); err != nil {
				return m, errors.New("invalid clientId")
			}
		}
	}
}

// writeManualDownload answers with the new download, or why there is none.
func (s *Server) writeManualDownload(w http.ResponseWriter, r *http.Request, id int64, err error) {
	switch {
	case errors.Is(err, acquisition.ErrManualInput):
		writeError(w, http.StatusBadRequest, err.Error())
		return
	case errors.Is(err, acquisition.ErrNoClient), errors.Is(err, acquisition.ErrNothingMissing):
		writeError(w, http.StatusConflict, err.Error())
		return
	case errors.Is(err, acquisition.ErrClient):
		s.Logger.Warn("manual download failed", "path", r.URL.Path, "error", err)
		writeError(w, http.StatusBadGateway, err.Error())
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	d, err := s.Store.GetDownload(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	dtos, err := s.downloadDTOs(r.Context(), []store.Download{*d})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dtos[0])
}
