package library

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/notify"
	"github.com/notnedm/bookarr/internal/store"
)

// notificationRetention is how long notifications are kept (§16); older
// availability changes are not announced again.
const notificationRetention = 90 * 24 * time.Hour

// notify delivers n, about mediaID, to the user in the app and externally.
func (s *Service) notify(ctx context.Context, userID, mediaID int64, n model.NotificationDTO) {
	if userID == 0 {
		return
	}
	if s.Notify != nil {
		s.Notify(ctx, userID, n)
	}
	event := n.Type
	if event == "request.available" {
		event = notify.MediaAvailable
	}
	notify.Emit(ctx, s.Sender, notify.Event{
		Type: event, Title: n.Title, Message: n.Body, MediaID: mediaID,
		User: &notify.User{ID: userID}, Audience: notify.AudienceUser,
	})
}

// bookLink is the SPA path of a book, escaped like encodeURIComponent.
func bookLink(foreignID string) string {
	return "/book/" + strings.ReplaceAll(url.QueryEscape(foreignID), "+", "%20")
}

// AfterImport runs after every successful import into a media: requesters and
// users with the book on their reading shelf are told it is available, and an
// ebook without a Kindle USB format that someone requested Kindle compatible is
// queued for conversion. Failures are logged; the import itself has already
// succeeded.
func (s *Service) AfterImport(ctx context.Context, mediaID int64) {
	ctx = context.WithoutCancel(ctx)
	s.RefreshUnmapped()
	if err := s.afterImport(ctx, mediaID); err != nil {
		s.logger.Warn("library: after import", "media", mediaID, "error", err)
	}
}

func (s *Service) afterImport(ctx context.Context, mediaID int64) error {
	requesters, err := s.st.MediaRequesters(ctx, mediaID)
	if err != nil {
		return err
	}
	t, err := s.target(ctx, mediaID)
	if err != nil {
		return err
	}
	if err := s.notifyWatchlist(ctx, t, requesters); err != nil {
		return err
	}
	if len(requesters) == 0 {
		return nil
	}
	n := model.NotificationDTO{
		Type:  "request.available",
		Title: t.book.Title + " is ready to download",
		Body:  "The " + string(t.media.MediaType) + " is available.",
		Link:  bookLink(t.book.ForeignID),
	}

	// Each user once, for their most recently fulfilled request.
	since := make(map[int64]time.Time, len(requesters))
	var kindle []int64
	for _, r := range requesters {
		if r.Status == model.RequestAvailable && r.UpdatedAt.After(since[r.UserID]) {
			since[r.UserID] = r.UpdatedAt
		}
		if r.Kindle && !slices.Contains(kindle, r.UserID) {
			kindle = append(kindle, r.UserID)
		}
	}
	for userID, at := range since {
		if time.Since(at) > notificationRetention {
			continue
		}
		// An upgrade imports again; the request was announced already.
		sent, err := s.st.HasNotification(ctx, userID, n, at)
		if err != nil {
			return err
		}
		if !sent {
			s.notify(ctx, userID, mediaID, n)
		}
	}

	if t.media.MediaType != model.MediaEbook || len(kindle) == 0 {
		return nil
	}
	_, err = s.EnqueueConversion(ctx, mediaID, kindle[0])
	switch {
	case errors.Is(err, ErrKindleCompatible), errors.Is(err, ErrConversionRunning):
		return nil
	case errors.Is(err, ErrNoEPUB), errors.Is(err, ErrConversionUnavailable):
		failed := conversionNotice(t.book.Title, t.book.ForeignID, model.ConversionFailed)
		failed.Body = "No Kindle copy could be made: " + map[bool]string{
			true: "there is no EPUB to convert.", false: "conversion is not available.",
		}[errors.Is(err, ErrNoEPUB)]
		for _, userID := range kindle {
			s.notify(ctx, userID, mediaID, failed)
		}
	}
	return err
}

// notifyWatchlist tells the users who want to read or are reading the book that
// it is available. Requesters are left out: they hear about their request.
func (s *Service) notifyWatchlist(ctx context.Context, t importTarget, requesters []store.MediaRequester) error {
	watchers, err := s.st.ShelfWatchers(ctx, t.book.ID, t.book.ForeignID)
	if err != nil {
		return err
	}
	n := model.NotificationDTO{
		Type:  "watchlist.available",
		Title: t.book.Title + " from your watchlist is now available",
		Body:  "The " + string(t.media.MediaType) + " is available.",
		Link:  bookLink(t.book.ForeignID),
	}
	for _, userID := range watchers {
		if slices.ContainsFunc(requesters, func(r store.MediaRequester) bool { return r.UserID == userID }) {
			continue
		}
		// An upgrade imports again; announce each media once.
		sent, err := s.st.HasNotification(ctx, userID, n, time.Now().Add(-notificationRetention))
		if err != nil {
			return err
		}
		if !sent {
			s.notify(ctx, userID, t.media.ID, n)
		}
	}
	return nil
}

func conversionNotice(title, foreignID string, status model.ConversionStatus) model.NotificationDTO {
	n := model.NotificationDTO{
		Type:  "conversion.completed",
		Title: "Kindle copy of " + title + " is ready",
		Link:  bookLink(foreignID),
	}
	if status == model.ConversionFailed {
		n.Type, n.Title = "conversion.failed", "Kindle conversion of "+title+" failed"
		n.Body = "Open the book to see the details and try again."
	}
	return n
}

// notifyConversion tells whoever asked for a finished conversion: the job's
// requester and everyone who requested the book Kindle compatible.
func (s *Service) notifyConversion(ctx context.Context, job *store.ConversionJob) {
	requesters, err := s.st.MediaRequesters(ctx, job.MediaID)
	if err != nil {
		s.logger.Warn("library: reading requesters", "media", job.MediaID, "error", err)
	}
	users := []int64{job.RequestedBy}
	for _, r := range requesters {
		if r.Kindle && !slices.Contains(users, r.UserID) {
			users = append(users, r.UserID)
		}
	}
	n := conversionNotice(job.BookTitle, job.BookForeignID, job.Status)
	for _, userID := range users {
		s.notify(ctx, userID, job.MediaID, n)
	}
}
