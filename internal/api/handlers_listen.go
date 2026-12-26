package api

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/audio"
	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func (s *Server) registerListenRoutes(mux *http.ServeMux) {
	listen := func(h http.HandlerFunc) http.HandlerFunc { return auth.Require(model.PermDownload, h) }
	mux.HandleFunc("GET /api/v1/listen/{mediaId}", listen(s.handleListen))
	mux.HandleFunc("GET /api/v1/listen/{mediaId}/tracks/{index}", listen(s.handleListenTrack))
	mux.HandleFunc("PUT /api/v1/listen/{mediaId}/progress", listen(requireAccount(s.handleListenProgress)))
	mux.HandleFunc("GET /api/v1/me/listening", listen(requireAccount(s.handleListening)))
}

var audioTypes = map[string]string{
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".m4b": "audio/mp4", ".mp4": "audio/mp4",
	".aac": "audio/aac", ".flac": "audio/flac", ".ogg": "audio/ogg", ".opus": "audio/ogg",
}

type listenTrack struct {
	Index    int     `json:"index"`
	FileID   int64   `json:"fileId"`
	Name     string  `json:"name"`
	MIME     string  `json:"mime"`
	Size     int64   `json:"size"`
	Duration float64 `json:"durationSeconds"`
	Offset   float64 `json:"offsetSeconds"`
}

type listenChapter struct {
	Title string  `json:"title"`
	Start float64 `json:"startSeconds"`
	End   float64 `json:"endSeconds"`
}

type listenProgress struct {
	Position  float64   `json:"positionSeconds"`
	Finished  bool      `json:"finished"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type listenBook struct {
	MediaID   int64    `json:"mediaId"`
	BookID    int64    `json:"bookId"`
	ForeignID string   `json:"foreignId"`
	Title     string   `json:"title"`
	Authors   []string `json:"authors"`
	CoverURL  string   `json:"coverUrl"`
	Duration  float64  `json:"durationSeconds"`
}

type listenResponse struct {
	listenBook
	Narrators []string        `json:"narrators"`
	Tracks    []listenTrack   `json:"tracks"`
	Chapters  []listenChapter `json:"chapters"`
	Progress  *listenProgress `json:"progress,omitempty"`
}

type listeningItem struct {
	listenBook
	listenProgress
}

func listenBookDTO(mediaID int64, b *store.Book) listenBook {
	out := listenBook{
		MediaID: mediaID, BookID: b.ID, ForeignID: b.ForeignID, Title: b.Title,
		Authors: make([]string, len(b.Authors)), CoverURL: b.CoverURL,
	}
	for i, a := range b.Authors {
		out.Authors[i] = a.Name
	}
	if a := b.Audiobook; a != nil {
		if a.CoverURL != "" {
			out.CoverURL = a.CoverURL
		}
		out.Duration = float64(a.DurationSeconds)
	}
	return out
}

func progressDTO(p store.ListeningProgress) listenProgress {
	return listenProgress{Position: p.Position, Finished: p.Finished, UpdatedAt: p.UpdatedAt}
}

// listenMedia resolves {mediaId} to an audiobook, answering 404 for anything
// else.
func (s *Server) listenMedia(w http.ResponseWriter, r *http.Request) (*store.BookMedia, bool) {
	id, err := strconv.ParseInt(r.PathValue("mediaId"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "not found")
		return nil, false
	}
	m, err := s.Store.GetMedia(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	if m.MediaType != model.MediaAudiobook {
		writeError(w, http.StatusNotFound, "not found")
		return nil, false
	}
	return m, true
}

// listenFiles returns the files of a media in play order; a track index is a
// position in this list.
func (s *Server) listenFiles(ctx context.Context, mediaID int64) ([]store.MediaFile, error) {
	files, err := s.Store.ListFiles(ctx, mediaID)
	slices.SortFunc(files, func(a, b store.MediaFile) int {
		return library.NaturalCompare(filepath.ToSlash(a.Path), filepath.ToSlash(b.Path))
	})
	return files, err
}

func (s *Server) handleListen(w http.ResponseWriter, r *http.Request) {
	m, ok := s.listenMedia(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	files, err := s.listenFiles(ctx, m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(files) == 0 {
		writeError(w, http.StatusNotFound, "this audiobook has no files")
		return
	}
	book, err := s.Store.GetBook(ctx, m.BookID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res := listenResponse{listenBook: listenBookDTO(m.ID, book), Narrators: []string{}}
	if book.Audiobook != nil && book.Audiobook.Narrators != nil {
		res.Narrators = book.Audiobook.Narrators
	}
	res.Tracks, res.Chapters, res.Duration = s.listenTimeline(files, book.Title)
	if u := currentUser(r); !auth.IsSystem(u) {
		p, err := s.Store.GetListeningProgress(ctx, u.ID, m.ID)
		switch {
		case err == nil:
			dto := progressDTO(*p)
			res.Progress = &dto
		case !errors.Is(err, store.ErrNotFound):
			s.fail(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, res)
}

// listenTimeline lays the files end to end. A file without chapter marks is
// one chapter. A file that cannot be read keeps its place with no duration.
func (s *Server) listenTimeline(files []store.MediaFile, title string) ([]listenTrack, []listenChapter, float64) {
	tracks := make([]listenTrack, len(files))
	chapters := make([]listenChapter, 0, len(files))
	offset := 0.0
	for i, f := range files {
		name := filepath.Base(f.Path)
		ext := filepath.Ext(name)
		info, err := audio.Probe(f.Path)
		if err != nil {
			s.Logger.Warn("listen: reading audio file", "file", f.ID, "error", err)
		}
		tracks[i] = listenTrack{
			Index: i, FileID: f.ID, Name: name, MIME: audioTypes[strings.ToLower(ext)],
			Size: f.Size, Duration: info.Duration, Offset: offset,
		}
		if len(info.Chapters) == 0 {
			t := strings.TrimSuffix(name, ext)
			if len(files) == 1 {
				t = title
			}
			chapters = append(chapters, listenChapter{Title: t, Start: offset, End: offset + info.Duration})
		}
		for _, c := range info.Chapters {
			t := c.Title
			if t == "" {
				t = "Chapter " + strconv.Itoa(len(chapters)+1)
			}
			chapters = append(chapters, listenChapter{Title: t, Start: offset + c.Start, End: offset + c.End})
		}
		offset += info.Duration
	}
	return tracks, chapters, offset
}

// handleListenTrack streams one file inline with Range support. Playing is not
// downloading: no history is written.
func (s *Server) handleListenTrack(w http.ResponseWriter, r *http.Request) {
	m, ok := s.listenMedia(w, r)
	if !ok {
		return
	}
	files, err := s.listenFiles(r.Context(), m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || index < 0 || index >= len(files) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	path := files[index].Path
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		writeError(w, http.StatusNotFound, "file not found")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !info.Mode().IsRegular() {
		writeError(w, http.StatusNotFound, "file not found")
		return
	}
	contentType := audioTypes[strings.ToLower(filepath.Ext(path))]
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// handleListenProgress saves the caller's place and answers with what is now
// stored. updatedAt, sent for progress saved offline, orders competing writes.
func (s *Server) handleListenProgress(w http.ResponseWriter, r *http.Request) {
	m, ok := s.listenMedia(w, r)
	if !ok {
		return
	}
	var body struct {
		Position  *float64   `json:"positionSeconds"`
		Finished  bool       `json:"finished"`
		UpdatedAt *time.Time `json:"updatedAt"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if body.Position == nil || *body.Position < 0 || math.IsInf(*body.Position, 0) {
		writeError(w, http.StatusBadRequest, "positionSeconds must be a positive number")
		return
	}
	p := store.ListeningProgress{UserID: currentUser(r).ID, MediaID: m.ID, Position: *body.Position, Finished: body.Finished}
	// A clock running ahead must not pin its position forever.
	if at := body.UpdatedAt; at != nil && at.Year() > 2000 && at.Before(time.Now()) {
		p.UpdatedAt = at.UTC().Truncate(time.Second)
	}
	if err := s.Store.SaveListeningProgress(r.Context(), &p); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, progressDTO(p))
}

// maxListening bounds the "Continue listening" list.
const maxListening = 20

func (s *Server) handleListening(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Store.ListInProgress(r.Context(), currentUser(r).ID, maxListening)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]listeningItem, len(rows))
	for i, row := range rows {
		out[i] = listeningItem{listenBookDTO(row.MediaID, row.Book), progressDTO(row.ListeningProgress)}
	}
	writeJSON(w, http.StatusOK, out)
}
