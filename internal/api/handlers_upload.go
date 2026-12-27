package api

import (
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

const (
	// uploadOverhead is what a request may carry besides the files: boundaries,
	// part headers and the text fields.
	uploadOverhead = 16 << 20
	// The text fields are held in memory, so their number and size are bounded.
	maxUploadFields     = 16
	maxUploadFieldBytes = 256 << 10
)

// registerUploadRoutes adds the §20.3 routes. Owned by slice Imports.
func (s *Server) registerUploadRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/library/upload", auth.Require(model.PermManageLibrary, s.handleUpload))
}

// uploadFields reads the text fields and returns the first file part, nil when
// there is none.
func uploadFields(mr *multipart.Reader) (map[string]string, *multipart.Part, error) {
	fields := map[string]string{}
	left := int64(maxUploadFieldBytes)
	for n := 0; ; n++ {
		part, err := mr.NextPart()
		if err == io.EOF {
			return fields, nil, nil
		}
		if err != nil {
			return nil, nil, err
		}
		if part.FileName() != "" {
			return fields, part, nil
		}
		if n == maxUploadFields {
			return nil, nil, errors.New("too many form fields")
		}
		value, err := io.ReadAll(io.LimitReader(part, left+1))
		if err != nil {
			return nil, nil, err
		}
		if left -= int64(len(value)); left < 0 {
			return nil, nil, errors.New("form fields are too long")
		}
		fields[part.FormName()] = string(value)
	}
}

// failUpload answers for a body that could not be read or stored.
func (s *Server) failUpload(w http.ResponseWriter, r *http.Request, err error) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge), errors.Is(err, library.ErrUploadTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge,
			"upload is larger than the limit of "+strconv.Itoa(s.Config.Upload.MaxSizeMB)+" MB")
	case errors.Is(err, library.ErrUploadType):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, library.ErrUploadRead):
		writeError(w, http.StatusBadRequest, "upload was interrupted or malformed")
	default:
		s.fail(w, r, err)
	}
}

// refuseBusy answers 409 while a download or conversion of the media runs.
func (s *Server) refuseBusy(w http.ResponseWriter, r *http.Request, mediaID int64) bool {
	busy, err := s.Library.MediaBusy(r.Context(), mediaID)
	if err != nil {
		s.fail(w, r, err)
		return true
	}
	if busy {
		writeError(w, http.StatusConflict, "a download or conversion is active for this book")
	}
	return busy
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	maxSize := int64(s.Config.Upload.MaxSizeMB) << 20
	if r.ContentLength > maxSize+uploadOverhead {
		s.failUpload(w, r, library.ErrUploadTooLarge)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSize+uploadOverhead)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "a multipart body is required")
		return
	}
	// badBody reports a body that is not valid multipart, or too large.
	badBody := func(err error) {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			s.failUpload(w, r, err)
			return
		}
		writeError(w, http.StatusBadRequest, "invalid upload: "+err.Error())
	}
	fields, part, err := uploadFields(mr)
	if err != nil {
		badBody(err)
		return
	}

	mt := model.MediaType(fields["mediaType"])
	foreignID := strings.TrimSpace(fields["foreignId"])
	switch {
	case !mt.Valid():
		writeError(w, http.StatusBadRequest, "mediaType is required before the files")
		return
	case (fields["bookId"] == "") == (foreignID == ""):
		writeError(w, http.StatusBadRequest, "either bookId or foreignId is required before the files")
		return
	case part == nil:
		writeError(w, http.StatusBadRequest, "no files to upload")
		return
	}

	// Everything that can be refused is refused before the files are received.
	ctx := r.Context()
	var bookID int64
	var work *model.Work
	if foreignID != "" {
		var pins model.ProviderIDs
		if v := fields["providerIds"]; v != "" {
			if err := json.Unmarshal([]byte(v), &pins); err != nil {
				writeError(w, http.StatusBadRequest, "invalid providerIds")
				return
			}
		}
		var ok bool
		if work, ok = s.lookupWork(w, r, foreignID, pins); !ok {
			return
		}
	} else {
		bookID, err = strconv.ParseInt(fields["bookId"], 10, 64)
		if err != nil || bookID <= 0 {
			writeError(w, http.StatusBadRequest, "invalid bookId")
			return
		}
		book, err := s.Store.GetBook(ctx, bookID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		m, err := s.Store.GetBookMedia(ctx, bookID, mt)
		switch {
		case errors.Is(err, store.ErrNotFound):
			stored := workFromBook(*book)
			work = &stored
		case err != nil:
			s.fail(w, r, err)
			return
		case s.refuseBusy(w, r, m.ID):
			return
		}
	}

	staged, err := library.NewStaging(s.Config.Upload.TempDir)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer func() {
		if err := staged.Remove(); err != nil {
			s.Logger.Warn("removing upload staging folder", "path", staged.Dir, "error", err)
		}
	}()
	for part != nil {
		if part.FileName() == "" {
			writeError(w, http.StatusBadRequest, "text fields must come before the files")
			return
		}
		if err := staged.Add(mt, part.FileName(), part, maxSize); err != nil {
			s.failUpload(w, r, err)
			return
		}
		if part, err = mr.NextPart(); err == io.EOF {
			break
		} else if err != nil {
			badBody(err)
			return
		}
	}

	// Unmonitored until the import works, so a failed one triggers no search.
	if work != nil {
		if bookID, err = s.Library.AddBook(ctx, work, []model.MediaType{mt}, false); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	m, err := s.Store.GetBookMedia(ctx, bookID, mt)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// A grab may have started while the files arrived.
	if s.refuseBusy(w, r, m.ID) {
		return
	}
	u, _ := auth.UserFrom(ctx)
	if err := s.Library.ImportUpload(ctx, m.ID, staged, u.Username); err != nil {
		s.Logger.Warn("importing upload failed", "mediaId", m.ID, "error", err)
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if foreignID != "" {
		if _, err := s.Library.AddBook(ctx, work, []model.MediaType{mt}, true); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.writeBook(w, r, bookID)
}
