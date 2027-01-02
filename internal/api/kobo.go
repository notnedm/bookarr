// The part of the Kobo store protocol an e-reader needs to sync a library from
// Bookarr, served under /kobo/{token}/ (docs/ARCHITECTURE.md §22). The token
// in the path is the only credential a device sends.
package api

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

const koboPath = "/kobo/"

// koboRequest is an authenticated device request.
type koboRequest struct {
	device *store.KoboDevice
	// endpoint is the device's api_endpoint: every URL handed to it starts so.
	endpoint string
}

// koboResourcesJSON is the store's own list of service settings, as shipped by
// Komga (MIT, see kobo_resources.LICENSE).
//
//go:embed kobo_resources.json
var koboResourcesJSON []byte

var koboResources = sync.OnceValue(func() map[string]any {
	var m map[string]any
	if err := json.Unmarshal(koboResourcesJSON, &m); err != nil {
		panic("kobo_resources.json: " + err.Error()) // embedded: a build defect
	}
	return m
})

type koboHandler func(w http.ResponseWriter, r *http.Request, k koboRequest)

// redactKoboToken hides the credential in a device URL from the logs.
func redactKoboToken(p string) string {
	before, rest, ok := strings.Cut(p, koboPath)
	if !ok || strings.Contains(before, "/api/v1") {
		return p
	}
	out := before + koboPath + "…"
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		out += rest[i:]
	}
	return out
}

func (s *Server) koboHandler() http.Handler {
	mux := http.NewServeMux()
	handle := func(pattern string, h koboHandler) {
		method, path, _ := strings.Cut(pattern, " ")
		if path == "" {
			method, path = "", method
		} else {
			method += " "
		}
		mux.HandleFunc(method+koboPath+"{token}"+path, s.koboAuth(h))
	}
	handle("GET /v1/initialization", s.handleKoboInit)
	handle("POST /v1/auth/device", s.handleKoboDeviceAuth)
	handle("POST /v1/auth/refresh", s.handleKoboDeviceAuth)
	handle("GET /v1/library/sync", s.handleKoboSync)
	handle("GET /v1/library/{uuid}/metadata", s.handleKoboMetadata)
	handle("DELETE /v1/library/{uuid}", s.handleKoboRemove)
	handle("GET /v1/library/{uuid}/state", func(w http.ResponseWriter, _ *http.Request, _ koboRequest) {
		writeJSON(w, http.StatusOK, []any{})
	})
	handle("PUT /v1/library/{uuid}/state", func(w http.ResponseWriter, _ *http.Request, _ koboRequest) {
		writeJSON(w, http.StatusOK, map[string]any{"RequestResult": "Success", "UpdateResults": []any{}})
	})
	handle("GET /download/{uuid}", s.handleKoboDownload)
	handle("GET /images/{uuid}/{size...}", s.handleKoboCover)
	// The device calls many store services; an empty answer satisfies them.
	handle("/{rest...}", func(w http.ResponseWriter, _ *http.Request, _ koboRequest) {
		writeJSON(w, http.StatusOK, struct{}{})
	})
	return mux
}

// koboAuth admits a known device whose user may still download.
func (s *Server) koboAuth(h koboHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		token := r.PathValue("token")
		device, err := s.Store.KoboDeviceByToken(ctx, koboTokenHash(token))
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "unknown device")
			return
		}
		if err != nil {
			s.koboFail(w, r, err)
			return
		}
		user, err := s.Store.GetUser(ctx, device.UserID)
		if err != nil {
			s.koboFail(w, r, err)
			return
		}
		if !user.Permissions.Has(model.PermDownload) {
			writeError(w, http.StatusForbidden, "download permission required")
			return
		}
		base, err := s.koboBase(ctx, device.BaseURL)
		if err != nil {
			s.koboFail(w, r, err)
			return
		}
		h(w, r, koboRequest{device: device, endpoint: base + koboPath + url.PathEscape(token)})
	}
}

// koboFail is fail with the token kept out of the log.
func (s *Server) koboFail(w http.ResponseWriter, r *http.Request, err error) {
	r2 := r.Clone(context.WithoutCancel(r.Context()))
	r2.URL.Path = redactKoboToken(r.URL.Path)
	s.fail(w, r2, err)
}

// handleKoboInit answers with every setting the store would, the ones Bookarr
// serves pointed at it: a device given only those fails its sync.
func (s *Server) handleKoboInit(w http.ResponseWriter, _ *http.Request, k koboRequest) {
	e := k.endpoint
	res := maps.Clone(koboResources())
	res["library_sync"] = e + "/v1/library/sync"
	res["image_host"] = e
	res["image_url_template"] = e + "/images/{ImageId}/{Width}/{Height}/false/image.jpg"
	res["image_url_quality_template"] = e + "/images/{ImageId}/{Width}/{Height}/{Quality}/{IsGreyscale}/image.jpg"
	// The device reads this header's presence; the value is an empty object.
	w.Header().Set("x-kobo-apitoken", "e30=")
	writeJSON(w, http.StatusOK, map[string]any{"Resources": res})
}

// handleKoboDeviceAuth answers the device's sign-in. The tokens it gets are
// never checked: the one in the path authenticates it.
func (s *Server) handleKoboDeviceAuth(w http.ResponseWriter, r *http.Request, _ koboRequest) {
	var body struct{ UserKey string }
	// The key is only echoed; a body without one is fine.
	_ = decodeJSON(r, &body)
	writeJSON(w, http.StatusOK, map[string]string{
		"AccessToken":  rand.Text(),
		"RefreshToken": rand.Text(),
		"TokenType":    "Bearer",
		"TrackingId":   koboUUID(rand.Text()),
		"UserKey":      body.UserKey,
	})
}

// koboSent returns what the device was told about the book in the path and, if
// that is still in the library and on the owner's reading list, the book. It
// answers the request otherwise.
func (s *Server) koboSent(w http.ResponseWriter, r *http.Request, k koboRequest) (*store.KoboLibraryBook, bool) {
	sent, err := s.Store.KoboBook(r.Context(), k.device.ID, r.PathValue("uuid"))
	if err != nil {
		s.koboFail(w, r, err)
		return nil, false
	}
	books, err := s.Store.KoboLibrary(r.Context(), k.device.UserID, k.device.KeepFinished, sent.MediaID)
	if err != nil {
		s.koboFail(w, r, err)
		return nil, false
	}
	// Media ids are reused after a deletion, so the identity must match too.
	if len(books) == 0 || koboBookUUID(books[0]) != sent.UUID {
		writeError(w, http.StatusNotFound, "not found")
		return nil, false
	}
	return &books[0], true
}

func (s *Server) handleKoboMetadata(w http.ResponseWriter, r *http.Request, k koboRequest) {
	if b, ok := s.koboSent(w, r, k); ok {
		writeJSON(w, http.StatusOK, []koboMetadata{koboBookMetadata(k.endpoint, *b)})
	}
}

// Device downloads are not recorded: a first sync fetches the whole library,
// which would swamp the download statistics.
func (s *Server) handleKoboDownload(w http.ResponseWriter, r *http.Request, k koboRequest) {
	if b, ok := s.koboSent(w, r, k); ok {
		s.Library.ServeKepub(w, r, b.File)
	}
}

func (s *Server) handleKoboCover(w http.ResponseWriter, r *http.Request, k koboRequest) {
	b, ok := s.koboSent(w, r, k)
	if !ok {
		return
	}
	if b.CoverURL == "" {
		writeError(w, http.StatusNotFound, "no cover")
		return
	}
	// The image cache reads the source from ?u=.
	r2 := r.Clone(r.Context())
	r2.URL.RawQuery = url.Values{"u": {b.CoverURL}}.Encode()
	s.Images.ServeHTTP(w, r2)
}

func (s *Server) handleKoboRemove(w http.ResponseWriter, r *http.Request, k koboRequest) {
	if err := s.Store.DeclineKoboBook(r.Context(), k.device.ID, r.PathValue("uuid")); err != nil {
		s.koboFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
