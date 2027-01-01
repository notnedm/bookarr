package api

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

const (
	maxKoboDevices  = 20
	maxKoboNameRune = 64
)

func (s *Server) registerKoboDeviceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/kobo/devices", auth.RequireUser(s.handleKoboDevices))
	mux.HandleFunc("POST /api/v1/kobo/devices", auth.Require(model.PermDownload, s.handleKoboDeviceAdd))
	mux.HandleFunc("PUT /api/v1/kobo/devices/{id}", auth.RequireUser(s.handleKoboDeviceUpdate))
	mux.HandleFunc("DELETE /api/v1/kobo/devices/{id}", auth.RequireUser(s.handleKoboDeviceDelete))
}

func koboDeviceDTO(d store.KoboDevice) model.KoboDeviceDTO {
	return model.KoboDeviceDTO{ID: d.ID, Name: d.Name, CreatedAt: d.CreatedAt, LastSyncAt: d.LastSyncAt, KeepFinished: d.KeepFinished}
}

func koboTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// koboBase is where devices reach Bookarr: the application URL when set, else
// fallback. The device's own Host header is not trustworthy.
func (s *Server) koboBase(ctx context.Context, fallback string) (string, error) {
	general, err := s.Store.General(ctx)
	if err != nil {
		return "", err
	}
	return cmp.Or(strings.TrimRight(general.ApplicationURL, "/"), fallback), nil
}

func (s *Server) handleKoboDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.Store.KoboDevices(r.Context(), currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]model.KoboDeviceDTO, len(devices))
	for i, d := range devices {
		out[i] = koboDeviceDTO(d)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleKoboDeviceAdd(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := currentUser(r)
	if auth.IsSystem(u) {
		writeError(w, http.StatusBadRequest, "sign in as a user to add a device")
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || utf8.RuneCountInString(name) > maxKoboNameRune {
		writeError(w, http.StatusBadRequest, "name must be 1 to 64 characters")
		return
	}
	devices, err := s.Store.KoboDevices(ctx, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(devices) >= maxKoboDevices {
		writeError(w, http.StatusConflict, "too many devices; remove one first")
		return
	}
	base, err := s.koboBase(ctx, requestOrigin(r)+s.Config.URLBase)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	token := rand.Text()
	d := store.KoboDevice{UserID: u.ID, Name: name, TokenHash: koboTokenHash(token), BaseURL: base}
	if err := s.Store.CreateKoboDevice(ctx, &d); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, model.KoboDeviceCreatedDTO{
		KoboDeviceDTO: koboDeviceDTO(d), APIEndpoint: base + koboPath + token,
	})
}

func (s *Server) handleKoboDeviceUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := libraryPathID(w, r)
	if !ok {
		return
	}
	var body struct {
		KeepFinished bool `json:"keepFinished"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	d, err := s.Store.SetKoboKeepFinished(r.Context(), currentUser(r).ID, id, body.KeepFinished)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, koboDeviceDTO(*d))
}

func (s *Server) handleKoboDeviceDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := libraryPathID(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteKoboDevice(r.Context(), currentUser(r).ID, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
