package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

type conversionDTO struct {
	store.Conversion
	EnvManaged   []string `json:"envManaged"`
	DetectedPath string   `json:"detectedPath"` // read-only, "" when not found
	Version      string   `json:"version"`      // read-only, "" when not found
}

func (s *Server) writeConversion(w http.ResponseWriter, r *http.Request, v store.Conversion) {
	// A missing converter is a normal state: both fields stay empty.
	path, version, _ := s.Library.ConverterStatus(r.Context(), v)
	writeJSON(w, http.StatusOK, conversionDTO{v, s.Store.EnvManaged("conversion"), path, version})
}

func (s *Server) handleGetConversion(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.Conversion(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeConversion(w, r, v)
}

func (s *Server) handlePutConversion(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.Conversion(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !readBody(w, r, &v) {
		return
	}
	v.EbookConvertPath = strings.TrimSpace(v.EbookConvertPath)
	s.Store.ApplyEnv("conversion", &v)
	if v.KindleFormat != "azw3" && v.KindleFormat != "mobi" {
		writeError(w, http.StatusBadRequest, "kindleFormat must be azw3 or mobi")
		return
	}
	if err := s.Store.SetConversion(r.Context(), v); err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeConversion(w, r, v)
}

func (s *Server) handleTestConversion(w http.ResponseWriter, r *http.Request) {
	var body struct {
		EbookConvertPath string `json:"ebookConvertPath"`
	}
	if !readBody(w, r, &body) {
		return
	}
	path, version, err := s.Library.TestConverter(r.Context(), strings.TrimSpace(body.EbookConvertPath))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": path, "version": version})
}

func (s *Server) handleMediaConvert(w http.ResponseWriter, r *http.Request) {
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
	err = s.Library.ConvertForKindle(r.Context(), m.ID)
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
