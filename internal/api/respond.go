package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/notnedm/bookarr/internal/store"
)

const (
	maxBodyBytes = 1 << 20
	defaultTake  = 20
	maxTake      = 100
)

// writeJSON streams v as the response body.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	// The status is already sent; an encode error means the client went away.
	_ = json.NewEncoder(w).Encode(v)
}

// writeError writes {"error": msg}.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// fail maps store.ErrNotFound to 404 and logs anything else as a 500.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	s.Logger.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	writeError(w, http.StatusInternalServerError, "internal server error")
}

// decodeJSON decodes a single JSON value of at most 1 MiB from the body.
// Unknown fields are ignored. The error is safe to return to the client.
func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBodyBytes))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid request body: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("invalid request body: trailing data")
	}
	return nil
}

// pageParams reads ?take= (default 20, max 100) and ?skip=.
func pageParams(r *http.Request) (take, skip int) {
	q := r.URL.Query()
	take, err := strconv.Atoi(q.Get("take"))
	if err != nil || take <= 0 {
		take = defaultTake
	}
	skip, err = strconv.Atoi(q.Get("skip"))
	if err != nil || skip < 0 {
		skip = 0
	}
	return min(take, maxTake), skip
}
