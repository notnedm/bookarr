package api

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/preview"
	"github.com/notnedm/bookarr/internal/store"
)

const (
	previewTTL = time.Hour
	// previewCSP keeps book content inert: no scripts, nothing from elsewhere.
	previewCSP  = "default-src 'none'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; font-src 'self' data:"
	previewPath = "/api/v1/preview/"
)

// previewTokens signs resource URLs; its key is new on every start.
var previewTokens = preview.NewSigner()

// registerPreviewRoutes registers the routes of slice Book (§18.4). The GET
// routes take no session: the sandboxed iframe sends no cookies, so the token
// in the path authorises.
func (s *Server) registerPreviewRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/files/{id}/preview", auth.Require(model.PermDownload, s.handlePreview))
	mux.HandleFunc("GET "+previewPath+"{token}/res/{path...}", s.handlePreviewResource)
	mux.HandleFunc("GET "+previewPath+"{token}/pdf", s.handlePreviewPDF)
}

// redactPreviewToken hides the credential in a preview URL from the logs.
func redactPreviewToken(p string) string {
	before, rest, ok := strings.Cut(p, previewPath)
	if !ok {
		return p
	}
	out := before + previewPath + "…"
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		out += rest[i:]
	}
	return out
}

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	id, ok := libraryPathID(w, r)
	if !ok {
		return
	}
	file, err := s.Store.GetFile(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	dto := model.PreviewDTO{
		Kind:  strings.ToLower(file.Format),
		Title: strings.TrimSuffix(filepath.Base(file.Path), filepath.Ext(file.Path)),
	}
	switch dto.Kind {
	case "epub":
		zr, err := zip.OpenReader(file.Path)
		if err != nil {
			s.previewError(w, id, err)
			return
		}
		defer zr.Close()
		book, err := preview.Parse(&zr.Reader)
		if err != nil {
			s.previewError(w, id, err)
			return
		}
		if book.Title != "" {
			dto.Title = book.Title
		}
		dto.Spine, dto.TOC = book.Spine, book.TOC
	case "pdf":
		if _, err := os.Stat(file.Path); err != nil {
			s.previewError(w, id, err)
			return
		}
	default:
		writeError(w, http.StatusUnsupportedMediaType, "Only EPUB and PDF files can be previewed")
		return
	}
	dto.Token = previewTokens.Sign(file.ID, currentUser(r).ID, previewTTL)
	writeJSON(w, http.StatusOK, dto)
}

// previewError answers a failure to read a library file or one of its entries.
func (s *Server) previewError(w http.ResponseWriter, fileID int64, err error) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		writeError(w, http.StatusNotFound, "The file is missing on disk")
	case errors.Is(err, preview.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "Too large to preview")
	case errors.Is(err, preview.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	default:
		s.Logger.Warn("preview failed", "fileId", fileID, "error", err)
		writeError(w, http.StatusUnprocessableEntity, "This file can't be previewed")
	}
}

// previewAllowed reports whether the user a token was issued to may still
// download. User 0 is the API key while there is no owner.
func (s *Server) previewAllowed(ctx context.Context, userID int64) (bool, error) {
	if userID == 0 {
		owner, err := s.ownerID(ctx)
		return owner == 0, err
	}
	u, err := s.Store.GetUser(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return u.Permissions.Has(model.PermDownload), nil
}

// previewFile is the file the token of the path grants, when it has format. It
// answers the request itself otherwise.
func (s *Server) previewFile(w http.ResponseWriter, r *http.Request, format string) (*store.MediaFile, bool) {
	id, userID, err := previewTokens.Verify(r.PathValue("token"))
	if err != nil {
		writeError(w, http.StatusForbidden, "Preview link expired — open the preview again")
		return nil, false
	}
	allowed, err := s.previewAllowed(r.Context(), userID)
	if err != nil {
		s.Logger.Error("preview user lookup", "userId", userID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return nil, false
	}
	if !allowed {
		writeError(w, http.StatusForbidden, "You no longer have download access")
		return nil, false
	}
	file, err := s.Store.GetFile(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) || err == nil && !strings.EqualFold(file.Format, format) {
		writeError(w, http.StatusNotFound, "not found")
		return nil, false
	}
	if err != nil {
		s.Logger.Error("preview lookup", "fileId", id, "error", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return nil, false
	}
	return file, true
}

func previewHeaders(h http.Header, contentType, csp string) {
	h.Set("Content-Type", contentType)
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer") // the URL holds the token
	h.Set("Cache-Control", "private, max-age=3600")
}

func (s *Server) handlePreviewResource(w http.ResponseWriter, r *http.Request) {
	file, ok := s.previewFile(w, r, "epub")
	if !ok {
		return
	}
	zr, err := zip.OpenReader(file.Path)
	if err != nil {
		s.previewError(w, file.ID, err)
		return
	}
	defer zr.Close()
	entry, err := preview.Entry(&zr.Reader, r.PathValue("path"))
	if err != nil {
		s.previewError(w, file.ID, err)
		return
	}
	body, err := entry.Open()
	if err != nil {
		s.previewError(w, file.ID, err)
		return
	}
	defer body.Close()
	contentType := preview.ContentType(entry.Name)
	// Chapters get the reader's settings; everything else is streamed as it is.
	content, length := io.Reader(body), entry.UncompressedSize64
	if (strings.HasPrefix(contentType, "text/html") || contentType == "application/xhtml+xml") && length <= preview.MaxStyledSize {
		doc := make([]byte, length)
		if _, err := io.ReadFull(body, doc); err != nil {
			s.previewError(w, file.ID, err)
			return
		}
		parts := preview.ParseReaderSettings(r.URL.Query().Get("rs")).Apply(doc)
		readers := make([]io.Reader, len(parts))
		length = 0
		for i, part := range parts {
			readers[i] = bytes.NewReader(part)
			length += uint64(len(part))
		}
		content = io.MultiReader(readers...)
	}
	h := w.Header()
	previewHeaders(h, contentType, previewCSP+"; sandbox")
	h.Set("Content-Length", strconv.FormatUint(length, 10))
	if strings.HasPrefix(contentType, "font/") {
		// Fonts are CORS requests, and the sandboxed document has no origin.
		h.Set("Access-Control-Allow-Origin", "*")
	}
	// A failed copy cannot be reported: the status is out.
	_, _ = io.Copy(w, content)
}

func (s *Server) handlePreviewPDF(w http.ResponseWriter, r *http.Request) {
	file, ok := s.previewFile(w, r, "pdf")
	if !ok {
		return
	}
	f, err := os.Open(file.Path)
	if err != nil {
		s.previewError(w, file.ID, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		s.previewError(w, file.ID, err)
		return
	}
	previewHeaders(w.Header(), "application/pdf", previewCSP)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": filepath.Base(file.Path)}))
	http.ServeContent(w, r, "", info.ModTime(), f)
}
