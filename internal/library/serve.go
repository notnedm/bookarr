package library

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

var contentTypes = map[string]string{
	".epub": "application/epub+zip",
	".pdf":  "application/pdf",
	".mobi": "application/x-mobipocket-ebook",
	".azw3": "application/vnd.amazon.ebook",
	".cbz":  "application/vnd.comicbook+zip",
	".cbr":  "application/vnd.comicbook-rar",
	".txt":  "text/plain; charset=utf-8",
	".mp3":  "audio/mpeg",
	".m4a":  "audio/mp4",
	".m4b":  "audio/mp4",
	".aac":  "audio/aac",
	".flac": "audio/flac",
	".ogg":  "audio/ogg",
	".opus": "audio/ogg",
}

// ServeFile sends one library file as an attachment, with Range support.
func (s *Service) ServeFile(w http.ResponseWriter, r *http.Request, fileID int64) {
	f, err := s.st.GetFile(r.Context(), fileID)
	if err != nil {
		s.serveError(w, err)
		return
	}
	s.serveDisk(w, r, f.Path)
}

// ServeMedia sends the single file of a media, or all of them as a zip that is
// streamed without compression.
func (s *Service) ServeMedia(w http.ResponseWriter, r *http.Request, mediaID int64) {
	ctx := r.Context()
	m, err := s.st.GetMedia(ctx, mediaID)
	if err != nil {
		s.serveError(w, err)
		return
	}
	files, err := s.st.ListFiles(ctx, mediaID)
	if err != nil {
		s.serveError(w, err)
		return
	}
	// Check now: once the zip has started, an error can only cut it off.
	files = slices.DeleteFunc(files, func(f store.MediaFile) bool {
		info, err := os.Stat(f.Path)
		return err != nil || !info.Mode().IsRegular()
	})
	switch len(files) {
	case 0:
		s.serveError(w, store.ErrNotFound)
		return
	case 1:
		s.serveDisk(w, r, files[0].Path)
		return
	}
	book, err := s.st.GetBook(ctx, m.BookID)
	if err != nil {
		s.serveError(w, err)
		return
	}

	name := book.Title
	if len(book.Authors) > 0 {
		name += " - " + book.Authors[0].Name
	}
	kind := "Ebook"
	if m.MediaType == model.MediaAudiobook {
		kind = "Audiobook"
	}
	suffix := " (" + kind + ").zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", attachment(truncate(sanitize(name), maxComponentBytes-len(suffix))+suffix))
	if r.Method == http.MethodHead {
		return
	}

	type entry struct{ name, path string }
	entries := make([]entry, len(files))
	for i, f := range files {
		rel := filepath.Base(f.Path)
		if m.Path != "" && within(m.Path, f.Path) {
			if p, err := filepath.Rel(m.Path, f.Path); err == nil {
				rel = filepath.ToSlash(p)
			}
		}
		entries[i] = entry{name: rel, path: f.Path}
	}
	slices.SortFunc(entries, func(a, b entry) int { return naturalCompare(a.name, b.name) })

	zw := zip.NewWriter(w)
	used := make(map[string]bool, len(entries))
	for _, e := range entries {
		entryName := e.name
		ext := filepath.Ext(entryName)
		for n := 2; used[entryName]; n++ {
			entryName = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(e.name, ext), n, ext)
		}
		used[entryName] = true
		if err := addToZip(zw, entryName, e.path); err != nil {
			s.logger.Warn("library: streaming zip", "media", mediaID, "error", err)
			// Abort the connection so the client sees a failed download
			// rather than a short but well-formed archive.
			panic(http.ErrAbortHandler)
		}
	}
	if err := zw.Close(); err != nil {
		panic(http.ErrAbortHandler)
	}
}

func addToZip(zw *zip.Writer, name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	out, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: info.ModTime()})
	if err != nil {
		return err
	}
	_, err = io.Copy(out, f)
	return err
}

func (s *Service) serveDisk(w http.ResponseWriter, r *http.Request, path string) {
	f, err := os.Open(path)
	if err != nil {
		s.serveError(w, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		s.serveError(w, err)
		return
	}
	if !info.Mode().IsRegular() {
		s.serveError(w, fs.ErrNotExist)
		return
	}
	name := filepath.Base(path)
	contentType := contentTypes[strings.ToLower(filepath.Ext(name))]
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", attachment(name))
	http.ServeContent(w, r, name, info.ModTime(), f)
}

// serveError writes the API's {"error": message} shape.
func (s *Service) serveError(w http.ResponseWriter, err error) {
	status, msg := http.StatusInternalServerError, "internal server error"
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		status, msg = http.StatusNotFound, "file not found"
	} else {
		s.logger.Error("library: serving file", "error", err)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// attachment builds a Content-Disposition value with an ASCII fallback and the
// exact name per RFC 6266.
func attachment(name string) string {
	var ascii, encoded strings.Builder
	for _, r := range name {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			ascii.WriteByte('_')
		} else {
			ascii.WriteRune(r)
		}
	}
	for i := range len(name) {
		c := name[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("!#$&+-.^_`|~", c) >= 0 {
			encoded.WriteByte(c)
		} else {
			fmt.Fprintf(&encoded, "%%%02X", c)
		}
	}
	return `attachment; filename="` + ascii.String() + `"; filename*=UTF-8''` + encoded.String()
}
