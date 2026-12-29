package library

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/pgaskin/kepubify/v5/kepub"

	"github.com/notnedm/bookarr/internal/store"
)

// maxKepubConversions bounds the parallel conversions: a device's first sync
// downloads the whole library.
const maxKepubConversions = 2

// ServeKepub sends an EPUB converted to a Kobo KEPUB, with Range support. The
// copy is temporary; a file that already is a KEPUB is sent unchanged.
func (s *Service) ServeKepub(w http.ResponseWriter, r *http.Request, f store.MediaFile) {
	base := filepath.Base(f.Path)
	if strings.HasSuffix(strings.ToLower(base), ".kepub.epub") {
		s.serveDisk(w, r, f.Path)
		return
	}
	tmp, err := s.kepubify(r.Context(), f.Path)
	if errors.Is(err, kepub.ErrAlreadyKepub) {
		s.serveDisk(w, r, f.Path)
		return
	}
	if err != nil {
		if r.Context().Err() == nil {
			s.serveError(w, fmt.Errorf("converting %s to KEPUB: %w", f.Path, err))
		}
		return
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	name := strings.TrimSuffix(base, filepath.Ext(base)) + ".kepub.epub"
	w.Header().Set("Content-Type", contentTypes[".epub"])
	w.Header().Set("Content-Disposition", attachment(name))
	http.ServeContent(w, r, name, f.AddedAt, tmp)
}

// kepubify converts the EPUB at path into a new temporary file, positioned at
// its start. The caller closes and removes it.
func (s *Service) kepubify(ctx context.Context, path string) (_ *os.File, err error) {
	select {
	case s.kepubSlots <- struct{}{}:
		defer func() { <-s.kepubSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// zip.Reader confines the names inside an untrusted book to the archive.
	src, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	tmp, err := os.CreateTemp("", "bookarr-kepub-*")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if err = kepub.Convert(ctx, tmp, &src.Reader, kepub.Options{}); err != nil {
		return nil, err
	}
	if _, err = tmp.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return tmp, nil
}
