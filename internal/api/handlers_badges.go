package api

import (
	"net/http"

	"github.com/notnedm/bookarr/internal/model"
)

// badgesDTO counts what waits for the caller; see GET /badges (§18.1).
type badgesDTO struct {
	Requests struct {
		NeedsAction int `json:"needsAction"`
	} `json:"requests"`
	Activity struct {
		NeedsAction   int `json:"needsAction"`
		ImportBlocked int `json:"importBlocked"`
		Failed        int `json:"failed"`
		Unmatched     int `json:"unmatched"`
	} `json:"activity"`
}

func (s *Server) handleBadges(w http.ResponseWriter, r *http.Request) {
	var out badgesDTO
	perms := currentUser(r).Permissions
	if perms.Has(model.PermManageRequests) {
		counts, err := s.Store.CountRequests(r.Context(), 0)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		out.Requests.NeedsAction = counts.Pending + counts.Failed
	}
	if perms.Has(model.PermManageLibrary) {
		blocked, failed, err := s.Store.CountBlockedAndFailed(r.Context())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		a := &out.Activity
		a.ImportBlocked, a.Failed, a.Unmatched = blocked, failed, s.Library.UnmatchedCount()
		a.NeedsAction = a.ImportBlocked + a.Failed + a.Unmatched
	}
	writeJSON(w, http.StatusOK, out)
}
