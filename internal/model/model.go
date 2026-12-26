// Package model holds the types shared between Bookarr packages and the
// JSON shapes of the HTTP API. It has no dependencies on other Bookarr
// packages; everything else may import it.
package model

import "time"

// MediaType distinguishes the two kinds of content a book can have.
type MediaType string

const (
	MediaEbook     MediaType = "ebook"
	MediaAudiobook MediaType = "audiobook"
)

// MediaTypes lists every media type in display order.
var MediaTypes = []MediaType{MediaEbook, MediaAudiobook}

// Valid reports whether m is a known media type.
func (m MediaType) Valid() bool { return m == MediaEbook || m == MediaAudiobook }

// ---------------------------------------------------------------------------
// Metadata (produced by internal/metadata)
// ---------------------------------------------------------------------------

// AuthorRef is an author as referenced by a work.
type AuthorRef struct {
	ForeignID string `json:"foreignId,omitempty"` // e.g. "ol:OL23919A"
	Name      string `json:"name"`
}

// AudiobookInfo describes the audiobook edition of a work, when one exists.
type AudiobookInfo struct {
	ASIN            string   `json:"asin,omitempty"`
	Narrators       []string `json:"narrators"`
	DurationSeconds int      `json:"durationSeconds,omitempty"`
	CoverURL        string   `json:"coverUrl,omitempty"`
	Publisher       string   `json:"publisher,omitempty"`
	ReleaseDate     string   `json:"releaseDate,omitempty"`
	Language        string   `json:"language,omitempty"` // ISO 639-1
	Abridged        bool     `json:"abridged,omitempty"`
}

// Work is one book (a "work" in Open Library terms) merged across metadata
// providers. A single Work covers both the ebook and the audiobook.
//
// ForeignID is the canonical identity: "ol:<OpenLibraryWorkID>" when Open
// Library knows the work, otherwise "gb:<GoogleVolumeID>", "hc:<HardcoverID>"
// or "audible:<ASIN>".
type Work struct {
	ForeignID      string         `json:"foreignId"`
	Title          string         `json:"title"`
	Subtitle       string         `json:"subtitle,omitempty"`
	Description    string         `json:"description,omitempty"`
	Authors        []AuthorRef    `json:"authors"`
	CoverURL       string         `json:"coverUrl,omitempty"`
	Language       string         `json:"language,omitempty"`      // ISO 639-1, e.g. "en"
	PublishedDate  string         `json:"publishedDate,omitempty"` // "YYYY" or "YYYY-MM-DD"
	Publisher      string         `json:"publisher,omitempty"`
	PageCount      int            `json:"pageCount,omitempty"`
	Series         string         `json:"series,omitempty"`
	SeriesPosition string         `json:"seriesPosition,omitempty"`
	ISBN10         string         `json:"isbn10,omitempty"`
	ISBN13         string         `json:"isbn13,omitempty"`
	Genres         []string       `json:"genres,omitempty"`
	Rating         float64        `json:"rating,omitempty"` // 0-5
	RatingCount    int            `json:"ratingCount,omitempty"`
	OpenLibraryID  string         `json:"openLibraryId,omitempty"` // "OL45883W"
	GoogleID       string         `json:"googleId,omitempty"`
	HardcoverID    string         `json:"hardcoverId,omitempty"`
	Audiobook      *AudiobookInfo `json:"audiobook,omitempty"`
}

// AuthorDetail is an author page.
type AuthorDetail struct {
	ForeignID string `json:"foreignId"`
	Name      string `json:"name"`
	Bio       string `json:"bio,omitempty"`
	ImageURL  string `json:"imageUrl,omitempty"`
	BirthDate string `json:"birthDate,omitempty"`
	DeathDate string `json:"deathDate,omitempty"`
	Works     []Work `json:"works"`
}

// ---------------------------------------------------------------------------
// Indexers (produced by internal/indexer, consumed by internal/parser and
// internal/acquisition)
// ---------------------------------------------------------------------------

// Release is one search result from an indexer.
type Release struct {
	GUID        string    `json:"guid"`
	Title       string    `json:"title"`
	Indexer     string    `json:"indexer"`
	IndexerID   int64     `json:"indexerId"` // Bookarr indexer row id
	DownloadURL string    `json:"downloadUrl,omitempty"`
	MagnetURL   string    `json:"magnetUrl,omitempty"`
	InfoURL     string    `json:"infoUrl,omitempty"`
	Size        int64     `json:"size"`
	Seeders     int       `json:"seeders"`
	Leechers    int       `json:"leechers"`
	Protocol    string    `json:"protocol"` // "torrent" | "usenet"
	PublishDate time.Time `json:"publishDate"`
	Categories  []int     `json:"categories,omitempty"`
}

// ---------------------------------------------------------------------------
// Permissions (bit flags, Seerr style). Admin implies every other flag.
// ---------------------------------------------------------------------------

type Permission int64

const (
	PermAdmin          Permission = 1 << 0 // 1
	PermManageSettings Permission = 1 << 1 // 2
	PermManageUsers    Permission = 1 << 2 // 4
	PermManageRequests Permission = 1 << 3 // 8
	PermRequest        Permission = 1 << 4 // 16
	PermAutoApprove    Permission = 1 << 5 // 32
	PermDownload       Permission = 1 << 6 // 64
	PermManageLibrary  Permission = 1 << 7 // 128

	// DefaultUserPermissions is granted to newly created non-owner users.
	DefaultUserPermissions = PermRequest | PermDownload
)

// Has reports whether p grants want (admin grants everything).
func (p Permission) Has(want Permission) bool {
	return p&PermAdmin != 0 || p&want == want
}

// ---------------------------------------------------------------------------
// API DTOs. Field names are the JSON contract with the web frontend
// (web/src/api/types.ts mirrors these).
// ---------------------------------------------------------------------------

// MediaStatus is the user-facing state of one media type of a book.
type MediaStatus string

const (
	StatusUnknown    MediaStatus = "unknown"    // not in library, not requested
	StatusPending    MediaStatus = "pending"    // request awaiting approval
	StatusProcessing MediaStatus = "processing" // approved / monitored, not yet on disk (searching or downloading)
	StatusAvailable  MediaStatus = "available"  // at least one file on disk
	StatusDeclined   MediaStatus = "declined"   // latest request declined
)

// MediaFileDTO is one file on disk.
type MediaFileDTO struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`         // base name
	RelPath     string    `json:"relativePath"` // relative to the media folder
	Size        int64     `json:"size"`
	Format      string    `json:"format"` // "epub", "m4b", ...
	BitrateKbps int       `json:"bitrateKbps,omitempty"`
	AddedAt     time.Time `json:"addedAt"`
}

// MediaInfoDTO is the library/request state of one media type of a book.
type MediaInfoDTO struct {
	MediaID          int64          `json:"mediaId,omitempty"` // book_media.id when in library
	Status           MediaStatus    `json:"status"`
	Monitored        bool           `json:"monitored"`
	RequestID        int64          `json:"requestId,omitempty"`        // latest request for this media type
	DownloadProgress *float64       `json:"downloadProgress,omitempty"` // 0..1 while downloading
	QualityProfileID int64          `json:"qualityProfileId,omitempty"`
	RootFolderID     int64          `json:"rootFolderId,omitempty"`
	Path             string         `json:"path,omitempty"` // only for MANAGE_LIBRARY users
	SizeOnDisk       int64          `json:"sizeOnDisk,omitempty"`
	Files            []MediaFileDTO `json:"files"`
	Kindle           *KindleInfo    `json:"kindle,omitempty"` // ebook media with files only
}

// KindleUSBFormats are the ebook formats a Kindle reads when copied over USB.
var KindleUSBFormats = []string{"azw3", "azw", "mobi", "kfx", "prc", "pdf", "txt"}

// KindleInfo describes whether an ebook's files can be side-loaded onto a
// Kindle over USB, and the state of an on-demand calibre conversion.
type KindleInfo struct {
	Compatible  bool   `json:"compatible"`      // at least one file is in a KindleUSBFormats format
	Convertible bool   `json:"convertible"`     // !Compatible, an EPUB exists, conversion is enabled and calibre was found
	Converting  bool   `json:"converting"`      // a conversion is running now
	Format      string `json:"format"`          // target format of a conversion ("azw3" or "mobi")
	Error       string `json:"error,omitempty"` // last conversion failure for this media
}

// BookDTO is a Work plus local library/request state. Used by search,
// discover, book detail, library and request responses.
type BookDTO struct {
	ID int64 `json:"id,omitempty"` // books.id when in library
	Work
	Media   map[MediaType]*MediaInfoDTO `json:"media"` // always has both "ebook" and "audiobook"
	AddedAt *time.Time                  `json:"addedAt,omitempty"`
}

// UserDTO is a user as returned by the API.
type UserDTO struct {
	ID           int64      `json:"id"`
	AuthProvider string     `json:"authProvider"` // "plex" | "local" | "oidc"
	PlexID       int64      `json:"plexId,omitempty"`
	Username     string     `json:"username"`
	Email        string     `json:"email,omitempty"`
	Avatar       string     `json:"avatar,omitempty"`
	Permissions  Permission `json:"permissions"`
	IsOwner      bool       `json:"isOwner"`
	RequestCount int        `json:"requestCount"`
	CreatedAt    time.Time  `json:"createdAt"`
}

// RequestStatus is the state of a user request.
type RequestStatus string

const (
	RequestPending   RequestStatus = "pending"
	RequestApproved  RequestStatus = "approved"
	RequestDeclined  RequestStatus = "declined"
	RequestAvailable RequestStatus = "available"
	RequestFailed    RequestStatus = "failed"
)

// RequestDTO is one request for one media type of one book.
type RequestDTO struct {
	ID          int64         `json:"id"`
	MediaType   MediaType     `json:"mediaType"`
	Status      RequestStatus `json:"status"`
	Note        string        `json:"note,omitempty"` // decline reason / failure message
	Book        BookDTO       `json:"book"`
	RequestedBy UserDTO       `json:"requestedBy"`
	ModifiedBy  *UserDTO      `json:"modifiedBy,omitempty"`
	CreatedAt   time.Time     `json:"createdAt"`
	UpdatedAt   time.Time     `json:"updatedAt"`
}

// DownloadStatus is the state of a tracked download.
type DownloadStatus string

const (
	DownloadQueued        DownloadStatus = "queued"
	DownloadDownloading   DownloadStatus = "downloading"
	DownloadPaused        DownloadStatus = "paused"
	DownloadCompleted     DownloadStatus = "completed" // finished in client, awaiting import
	DownloadImporting     DownloadStatus = "importing"
	DownloadImported      DownloadStatus = "imported"
	DownloadFailed        DownloadStatus = "failed"
	DownloadImportBlocked DownloadStatus = "importBlocked" // needs manual action
)

// DownloadDTO is a queue entry.
type DownloadDTO struct {
	ID             int64          `json:"id"`
	BookID         int64          `json:"bookId"`
	MediaID        int64          `json:"mediaId"`
	MediaType      MediaType      `json:"mediaType"`
	BookTitle      string         `json:"bookTitle"`
	CoverURL       string         `json:"coverUrl,omitempty"`
	Title          string         `json:"title"` // release title
	Indexer        string         `json:"indexer"`
	DownloadClient string         `json:"downloadClient"`
	Protocol       string         `json:"protocol"`
	Size           int64          `json:"size"`
	Status         DownloadStatus `json:"status"`
	Progress       float64        `json:"progress"` // 0..1
	ETASeconds     int64          `json:"etaSeconds,omitempty"`
	Error          string         `json:"error,omitempty"`
	AddedAt        time.Time      `json:"addedAt"`
}

// ReleaseDTO is an interactive-search result with its evaluation.
type ReleaseDTO struct {
	Release
	Format      string   `json:"format,omitempty"`
	BitrateKbps int      `json:"bitrateKbps,omitempty"`
	Languages   []string `json:"languages"` // ISO 639-1 detected; empty = assumed default
	Accepted    bool     `json:"accepted"`
	Rejections  []string `json:"rejections"`
	Score       int      `json:"score"`
}

// HistoryDTO is one history event.
type HistoryDTO struct {
	ID          int64          `json:"id"`
	BookID      int64          `json:"bookId,omitempty"`
	BookTitle   string         `json:"bookTitle,omitempty"`
	MediaType   MediaType      `json:"mediaType,omitempty"`
	Event       string         `json:"event"` // grabbed|imported|downloadFailed|importFailed|fileDeleted|bookAdded|bookDeleted|requested|approved|declined
	SourceTitle string         `json:"sourceTitle,omitempty"`
	Data        map[string]any `json:"data,omitempty"`
	User        *UserDTO       `json:"user,omitempty"`
	CreatedAt   time.Time      `json:"createdAt"`
}

// Page is the envelope for paginated list endpoints.
type Page[T any] struct {
	Results []T `json:"results"`
	Total   int `json:"total"`
}
