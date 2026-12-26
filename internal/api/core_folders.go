package api

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

type rootFolderDTO struct {
	ID         int64           `json:"id"`
	Path       string          `json:"path"`
	MediaType  model.MediaType `json:"mediaType"`
	IsDefault  bool            `json:"isDefault"`
	FreeSpace  int64           `json:"freeSpace"`
	Accessible bool            `json:"accessible"`
	ManagedBy  string          `json:"managedBy"` // read-only, "" or "env"
}

func toRootFolderDTO(f store.RootFolder) rootFolderDTO {
	d := rootFolderDTO{ID: f.ID, Path: f.Path, MediaType: f.MediaType, IsDefault: f.IsDefault, ManagedBy: f.ManagedBy}
	if info, err := os.Stat(f.Path); err == nil && info.IsDir() {
		d.FreeSpace = freeSpace(f.Path)
		d.Accessible = writableDir(f.Path)
	}
	return d
}

func (s *Server) handleListRootFolders(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Store.ListRootFolders(r.Context())
	out := make([]rootFolderDTO, len(rows))
	for i, row := range rows {
		out[i] = toRootFolderDTO(row)
	}
	s.respond(w, r, out, err)
}

func (s *Server) handleCreateRootFolder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path      string          `json:"path"`
		MediaType model.MediaType `json:"mediaType"`
		IsDefault bool            `json:"isDefault"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if !body.MediaType.Valid() {
		writeError(w, http.StatusBadRequest, "mediaType must be ebook or audiobook")
		return
	}
	if !filepath.IsAbs(body.Path) {
		writeError(w, http.StatusBadRequest, "path must be absolute")
		return
	}
	path := filepath.Clean(body.Path)
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		writeError(w, http.StatusBadRequest, "path is not an existing directory")
		return
	}
	rows, err := s.Store.ListRootFolders(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if slices.ContainsFunc(rows, func(f store.RootFolder) bool { return f.Path == path }) {
		writeError(w, http.StatusConflict, "this root folder already exists")
		return
	}
	first := !slices.ContainsFunc(rows, func(f store.RootFolder) bool { return f.MediaType == body.MediaType })
	f := store.RootFolder{Path: path, MediaType: body.MediaType, IsDefault: body.IsDefault || first}
	if err := s.Store.CreateRootFolder(r.Context(), &f); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toRootFolderDTO(f))
}

func (s *Server) handleDeleteRootFolder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	f, err := s.Store.GetRootFolder(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if f.ManagedBy != "" {
		writeError(w, http.StatusConflict, "Managed by environment variables")
		return
	}
	if err := s.Store.DeleteRootFolder(ctx, id); err != nil {
		s.fail(w, r, err)
		return
	}
	if f.IsDefault {
		next, err := s.Store.DefaultRootFolder(ctx, f.MediaType)
		if err == nil {
			err = s.Store.SetDefaultRootFolder(ctx, next.ID, f.MediaType)
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.fail(w, r, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

type directoryDTO struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// handleFilesystem lists the visible subdirectories of ?path= for the folder
// picker.
func (s *Server) handleFilesystem(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		path = "/"
	}
	if !filepath.IsAbs(path) {
		writeError(w, http.StatusBadRequest, "path must be absolute")
		return
	}
	path = filepath.Clean(path)
	entries, err := os.ReadDir(path) // sorted by name
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		writeError(w, http.StatusBadRequest, "cannot read directory: "+err.Error())
		return
	}
	dirs := []directoryDTO{}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		full := filepath.Join(path, e.Name())
		isDir := e.IsDir()
		if e.Type()&fs.ModeSymlink != 0 {
			info, err := os.Stat(full)
			isDir = err == nil && info.IsDir()
		}
		if isDir {
			dirs = append(dirs, directoryDTO{e.Name(), full})
		}
	}
	parent := filepath.Dir(path)
	if parent == path {
		parent = ""
	}
	writeJSON(w, http.StatusOK, struct {
		Path        string         `json:"path"`
		Parent      string         `json:"parent"`
		Directories []directoryDTO `json:"directories"`
	}{path, parent, dirs})
}
