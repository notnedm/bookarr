package acquisition

import (
	"context"
	"time"

	"github.com/notnedm/bookarr/internal/events"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

const (
	progressInterval = 2 * time.Second
	progressStep     = 0.01 - 1e-9 // one percent, despite float rounding

	// downloadRemoved is the event status of a deleted download row.
	downloadRemoved model.DownloadStatus = "removed"
)

// published is what subscribers last heard about a download.
type published struct {
	status   model.DownloadStatus
	progress float64
	at       time.Time
}

// downloadEvent is the payload of download.updated: enough for clients to
// decide to reload the queue.
type downloadEvent struct {
	ID       int64                `json:"id"`
	Status   model.DownloadStatus `json:"status"`
	Progress float64              `json:"progress"`
	MediaIDs []int64              `json:"mediaIds"`
}

// forget makes the next publish of a download go out whatever it holds.
func (s *Service) forget(downloadID int64) {
	s.eventMu.Lock()
	defer s.eventMu.Unlock()
	delete(s.published, downloadID)
}

// publish announces a change of d to library managers: every new status, and
// progress in steps of one percent at most every two seconds. media is what d
// covers, nil to look it up.
func (s *Service) publish(ctx context.Context, d store.Download, media []int64) {
	if s.Events == nil {
		return
	}
	now := s.now()
	s.eventMu.Lock()
	last, seen := s.published[d.ID]
	news := !seen || last.status != d.Status ||
		(max(d.Progress-last.progress, last.progress-d.Progress) >= progressStep && now.Sub(last.at) >= progressInterval)
	if news {
		switch d.Status {
		case model.DownloadImported, model.DownloadFailed, downloadRemoved:
			delete(s.published, d.ID) // final: nothing more to compare with
		default:
			if s.published == nil {
				s.published = map[int64]published{}
			}
			s.published[d.ID] = published{d.Status, d.Progress, now}
		}
	}
	s.eventMu.Unlock()
	if !news {
		return
	}
	if media == nil {
		covered, err := s.st.DownloadMedia(ctx, []store.Download{d})
		if err != nil {
			s.logger.Warn("reading the media of a download", "download", d.ID, "error", err)
		}
		if media = covered[d.ID]; media == nil {
			media = []int64{}
		}
	}
	s.Events.Publish(events.Event{Type: "download.updated", ManagersToo: true,
		Data: downloadEvent{ID: d.ID, Status: d.Status, Progress: d.Progress, MediaIDs: media}})
}
