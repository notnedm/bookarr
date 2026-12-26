package store

import "context"

const keyProwlarr = "prowlarr"

// Prowlarr is the "prowlarr" settings section: one Prowlarr connection whose
// indexers are synced into Bookarr as Torznab (usenet: Newznab) indexers.
type Prowlarr struct {
	URL                 string   `json:"url"`    // e.g. http://prowlarr:9696
	APIKey              string   `json:"apiKey"` // Prowlarr Settings → General → API Key
	SyncEnabled         bool     `json:"syncEnabled"`
	SyncIntervalMinutes int      `json:"syncIntervalMinutes"`
	Tags                []string `json:"tags"`          // only sync indexers carrying one of these Prowlarr tag labels; empty = all
	IncludeUsenet       bool     `json:"includeUsenet"` // also sync usenet indexers (grabbing needs a SABnzbd client)
}

// Prowlarr returns the Prowlarr settings.
func (s *Store) Prowlarr(ctx context.Context) (Prowlarr, error) {
	return section(ctx, s, keyProwlarr, Prowlarr{SyncEnabled: true, SyncIntervalMinutes: 60, Tags: []string{}, IncludeUsenet: true})
}

// SetProwlarr stores the Prowlarr settings.
func (s *Store) SetProwlarr(ctx context.Context, v Prowlarr) error {
	return s.setSection(ctx, keyProwlarr, v)
}
