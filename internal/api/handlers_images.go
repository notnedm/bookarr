package api

import (
	"net/http"

	"github.com/notnedm/bookarr/internal/auth"
)

func (s *Server) registerImageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/img", auth.RequireUser(s.Images.ServeHTTP))
}
