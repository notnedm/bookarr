package acquisition

import (
	"context"

	"github.com/notnedm/bookarr/internal/notify"
	"github.com/notnedm/bookarr/internal/store"
)

// alert tells the managers that d failed or needs them.
func (s *Service) alert(ctx context.Context, event string, d store.Download) {
	title := "Download failed: "
	if event == notify.ImportBlocked {
		title = "Import needs attention: "
	}
	notify.Emit(ctx, s.Sender, notify.Event{
		Type: event, Title: title + d.ReleaseTitle, Message: d.Error,
		MediaID: d.MediaID, Path: "/activity", Audience: notify.AudienceManagers,
	})
}
