package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/notnedm/bookarr/internal/model"
)

// Keys of the settings table.
const (
	keyGeneral         = "general"
	keyAPIKey          = "apiKey"
	keyPlex            = "plex"
	keyMediaManagement = "mediaManagement"
	keyMetadata        = "metadata"
	keyAcquisition     = "acquisition"
	keyNotifications   = "notifications"
)

// General is the "general" settings section.
type General struct {
	AppTitle           string           `json:"appTitle"`
	ApplicationURL     string           `json:"applicationUrl"`
	Languages          []string         `json:"languages"`
	DefaultPermissions model.Permission `json:"defaultPermissions"`
	NewPlexUserAccess  bool             `json:"newPlexUserAccess"`
	HideAvailable      bool             `json:"hideAvailable"`
	// HideSensitive keeps sensitive books off the Discover home page (§20.5).
	HideSensitive bool `json:"hideSensitive"`
}

// Plex is the "plex" settings section.
type Plex struct {
	ClientID   string `json:"clientId"`
	MachineID  string `json:"machineId"`
	ServerName string `json:"serverName"`
}

// MediaManagement is the "mediaManagement" settings section.
type MediaManagement struct {
	EbookFolder        string `json:"ebookFolder"`
	EbookFile          string `json:"ebookFile"`
	AudiobookFolder    string `json:"audiobookFolder"`
	AudiobookFile      string `json:"audiobookFile"`
	ImportMode         string `json:"importMode"` // hardlink|copy|move
	RenameFiles        bool   `json:"renameFiles"`
	DeleteEmptyFolders bool   `json:"deleteEmptyFolders"`
	FileChmod          string `json:"fileChmod"`
	FolderChmod        string `json:"folderChmod"`
}

// MetadataSettings is the "metadata" settings section. Its fields mirror
// metadata.Config so that one converts to the other.
type MetadataSettings struct {
	EnableOpenLibrary bool   `json:"enableOpenLibrary"`
	EnableGoogleBooks bool   `json:"enableGoogleBooks"`
	EnableHardcover   bool   `json:"enableHardcover"`
	EnableAudible     bool   `json:"enableAudible"`
	EnableGoodreads   bool   `json:"enableGoodreads"`
	GoogleBooksAPIKey string `json:"googleBooksApiKey"`
	HardcoverAPIKey   string `json:"hardcoverApiKey"`
	GoodreadsAPIKey   string `json:"goodreadsApiKey"`
	AudibleRegion     string `json:"audibleRegion"`

	OpenLibraryURL       string `json:"openLibraryUrl"`
	OpenLibraryCoversURL string `json:"openLibraryCoversUrl"`
	GoogleBooksURL       string `json:"googleBooksUrl"`
	HardcoverURL         string `json:"hardcoverUrl"`
	AudibleURL           string `json:"audibleUrl"`
	GoodreadsURL         string `json:"goodreadsUrl"`
}

// Acquisition is the "acquisition" settings section.
type Acquisition struct {
	SearchOnApprove    bool `json:"searchOnApprove"`
	SearchOnAdd        bool `json:"searchOnAdd"`
	MissingSearchHours int  `json:"missingSearchHours"`
	QueuePollSeconds   int  `json:"queuePollSeconds"`
	MinSeeders         int  `json:"minSeeders"`
	RetryFailed        bool `json:"retryFailed"`
}

// Notification event types (ARCHITECTURE §18.2).
const (
	EventRequestPending      = "request.pending"
	EventRequestApproved     = "request.approved"
	EventRequestDeclined     = "request.declined"
	EventMediaAvailable      = "media.available"
	EventDownloadFailed      = "download.failed"
	EventImportBlocked       = "import.blocked"
	EventConversionCompleted = "conversion.completed"
	EventConversionFailed    = "conversion.failed"
	EventWatchlistAvailable  = "watchlist.available"
)

// NotificationEvents lists every event an agent can subscribe to. All of them
// are selected by default.
var NotificationEvents = []string{
	EventRequestPending, EventRequestApproved, EventRequestDeclined, EventMediaAvailable,
	EventDownloadFailed, EventImportBlocked, EventConversionCompleted, EventConversionFailed,
	EventWatchlistAvailable,
}

// Notifications is the "notifications" settings section.
type Notifications struct {
	EmailEnabled         bool     `json:"emailEnabled"`
	EmailEvents          []string `json:"emailEvents"`
	SMTPHost             string   `json:"smtpHost"`
	SMTPPort             int      `json:"smtpPort"`
	SMTPSecurity         string   `json:"smtpSecurity"` // starttls|tls|none
	SMTPUsername         string   `json:"smtpUsername"`
	SMTPPassword         string   `json:"smtpPassword"`
	EmailFrom            string   `json:"emailFrom"`
	EmailFromName        string   `json:"emailFromName"`
	EmailToManagers      bool     `json:"emailToManagers"`
	EmailToUsers         bool     `json:"emailToUsers"`
	EmailExtraRecipients []string `json:"emailExtraRecipients"`
	WebhookEnabled       bool     `json:"webhookEnabled"`
	WebhookURL           string   `json:"webhookUrl"`
	WebhookEvents        []string `json:"webhookEvents"`
	WebhookAuthHeader    string   `json:"webhookAuthHeader"`
	WebhookTemplate      string   `json:"webhookTemplate"`
	NtfyEnabled          bool     `json:"ntfyEnabled"`
	NtfyURL              string   `json:"ntfyUrl"`
	NtfyTopic            string   `json:"ntfyTopic"`
	NtfyToken            string   `json:"ntfyToken"`
	NtfyEvents           []string `json:"ntfyEvents"`
	NtfyPriority         int      `json:"ntfyPriority"`
}

// Notifications returns the notification agent settings.
func (s *Store) Notifications(ctx context.Context) (Notifications, error) {
	return section(ctx, s, keyNotifications, Notifications{
		EmailEvents:          slices.Clone(NotificationEvents),
		SMTPPort:             587,
		SMTPSecurity:         "starttls",
		EmailFromName:        "Bookarr",
		EmailToManagers:      true,
		EmailToUsers:         true,
		EmailExtraRecipients: []string{},
		WebhookEvents:        slices.Clone(NotificationEvents),
		NtfyURL:              "https://ntfy.sh",
		NtfyEvents:           slices.Clone(NotificationEvents),
		NtfyPriority:         3,
	})
}

// SetNotifications stores the notification agent settings.
func (s *Store) SetNotifications(ctx context.Context, v Notifications) error {
	return s.setSection(ctx, keyNotifications, v)
}

// GetJSON decodes the setting at key into dst. Fields absent from the stored
// JSON keep the value already in dst. found is false when key is unset.
func (s *Store) GetJSON(ctx context.Context, key string, dst any) (found bool, err error) {
	var raw []byte
	err = s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return false, fmt.Errorf("store: setting %q: %w", key, err)
	}
	return true, nil
}

// SetJSON stores v as JSON under key.
func (s *Store) SetJSON(ctx context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, string(raw))
	return err
}

func section[T any](ctx context.Context, s *Store, key string, def T) (T, error) {
	_, err := s.GetJSON(ctx, key, &def)
	s.ApplyEnv(key, &def)
	return def, err
}

// General returns the general settings.
func (s *Store) General(ctx context.Context) (General, error) {
	return section(ctx, s, keyGeneral, General{
		AppTitle:           "Bookarr",
		Languages:          []string{"en"},
		DefaultPermissions: model.DefaultUserPermissions,
		NewPlexUserAccess:  true,
		HideSensitive:      true,
	})
}

// SetGeneral stores the general settings.
func (s *Store) SetGeneral(ctx context.Context, v General) error {
	return s.setSection(ctx, keyGeneral, v)
}

// Plex returns the Plex settings.
func (s *Store) Plex(ctx context.Context) (Plex, error) {
	return section(ctx, s, keyPlex, Plex{})
}

// SetPlex stores the Plex settings.
func (s *Store) SetPlex(ctx context.Context, v Plex) error { return s.setSection(ctx, keyPlex, v) }

// MediaManagement returns the media management settings.
func (s *Store) MediaManagement(ctx context.Context) (MediaManagement, error) {
	return section(ctx, s, keyMediaManagement, MediaManagement{
		EbookFolder:        "{Author Name}/{Book Title} ({Release Year})",
		EbookFile:          "{Book Title} - {Author Name}",
		AudiobookFolder:    "{Author Name}/{Book Title} ({Release Year})",
		AudiobookFile:      "{Book Title} - {Author Name}{ - Part 00}",
		ImportMode:         "hardlink",
		RenameFiles:        true,
		DeleteEmptyFolders: true,
		FileChmod:          "0644",
		FolderChmod:        "0755",
	})
}

// SetMediaManagement stores the media management settings.
func (s *Store) SetMediaManagement(ctx context.Context, v MediaManagement) error {
	return s.setSection(ctx, keyMediaManagement, v)
}

// Metadata returns the metadata provider settings.
func (s *Store) Metadata(ctx context.Context) (MetadataSettings, error) {
	return section(ctx, s, keyMetadata, MetadataSettings{
		EnableOpenLibrary: true,
		EnableGoogleBooks: true,
		EnableAudible:     true,
		AudibleRegion:     "us",
	})
}

// SetMetadata stores the metadata provider settings.
func (s *Store) SetMetadata(ctx context.Context, v MetadataSettings) error {
	return s.setSection(ctx, keyMetadata, v)
}

// Acquisition returns the acquisition settings.
func (s *Store) Acquisition(ctx context.Context) (Acquisition, error) {
	return section(ctx, s, keyAcquisition, Acquisition{
		SearchOnApprove:    true,
		SearchOnAdd:        true,
		MissingSearchHours: 12,
		QueuePollSeconds:   30,
		MinSeeders:         1,
		RetryFailed:        true,
	})
}

// SetAcquisition stores the acquisition settings.
func (s *Store) SetAcquisition(ctx context.Context, v Acquisition) error {
	return s.setSection(ctx, keyAcquisition, v)
}

// APIKey returns the API key, "" before first boot has generated one.
func (s *Store) APIKey(ctx context.Context) (string, error) {
	if s.envAPIKey != "" {
		return s.envAPIKey, nil
	}
	return section(ctx, s, keyAPIKey, "")
}

// SetAPIKey stores the API key. It fails with ErrEnvManaged when the
// environment fixes the key.
func (s *Store) SetAPIKey(ctx context.Context, key string) error {
	if s.envAPIKey != "" {
		return ErrEnvManaged
	}
	return s.SetJSON(ctx, keyAPIKey, key)
}
