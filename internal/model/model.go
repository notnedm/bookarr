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
	ForeignID      string      `json:"foreignId"`
	Title          string      `json:"title"`
	Subtitle       string      `json:"subtitle,omitempty"`
	Description    string      `json:"description,omitempty"`
	Authors        []AuthorRef `json:"authors"`
	CoverURL       string      `json:"coverUrl,omitempty"`
	Language       string      `json:"language,omitempty"`      // ISO 639-1, e.g. "en"
	PublishedDate  string      `json:"publishedDate,omitempty"` // "YYYY" or "YYYY-MM-DD"
	Publisher      string      `json:"publisher,omitempty"`
	PageCount      int         `json:"pageCount,omitempty"`
	Series         string      `json:"series,omitempty"`
	SeriesPosition string      `json:"seriesPosition,omitempty"`
	// SeriesForeignID identifies Series across providers: "hc:series:<id>",
	// "audible:series:<asin>" or "name:<normalised series>|<author surname>".
	SeriesForeignID string `json:"seriesForeignId,omitempty"`
	// Collection lists the works an omnibus / box set / "A / B / C" edition
	// contains, in order. Empty for ordinary books.
	Collection    []WorkRef      `json:"collection,omitempty"`
	ISBN10        string         `json:"isbn10,omitempty"`
	ISBN13        string         `json:"isbn13,omitempty"`
	Genres        []string       `json:"genres,omitempty"`
	Rating        float64        `json:"rating,omitempty"` // 0-5
	RatingCount   int            `json:"ratingCount,omitempty"`
	OpenLibraryID string         `json:"openLibraryId,omitempty"` // "OL45883W"
	GoogleID      string         `json:"googleId,omitempty"`
	HardcoverID   string         `json:"hardcoverId,omitempty"`
	Audiobook     *AudiobookInfo `json:"audiobook,omitempty"`
	// Sensitive marks content kept off the Discover home page by default
	// (hate symbols on covers and similar); see ARCHITECTURE §20.5.
	Sensitive bool `json:"sensitive,omitempty"`
}

// WorkRef points at another work (series member, collection part).
type WorkRef struct {
	ForeignID string `json:"foreignId"`
	Title     string `json:"title"`
	Position  string `json:"position,omitempty"` // series position, e.g. "1", "2.5"
	CoverURL  string `json:"coverUrl,omitempty"`
}

// SeriesDetail is a series as known by metadata providers, books in order.
type SeriesDetail struct {
	ForeignID   string      `json:"foreignId"`
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Authors     []AuthorRef `json:"authors"`
	Works       []Work      `json:"works"` // ordered by position; SeriesPosition set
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
	Protocol    string    `json:"protocol"` // "torrent" | "usenet" | "irc"
	PublishDate time.Time `json:"publishDate"`
	Categories  []int     `json:"categories,omitempty"`
	// Bot is the IRC nick that serves the file; IRC releases only. Their
	// DownloadURL holds the request line ("!Bot file name.epub").
	Bot string `json:"bot,omitempty"`
}

// IRC auth methods.
const (
	IRCAuthNone     = "none"
	IRCAuthNickServ = "nickserv"
	IRCAuthSASL     = "sasl"
)

// IRCSource is how an IRC indexer reaches its channel and searches it (§23).
// Password, ServerPassword and ChannelKey are secrets.
type IRCSource struct {
	Server         string `json:"server"` // host name, no scheme
	Port           int    `json:"port"`   // 6697 with TLS, 6667 without
	TLS            bool   `json:"tls"`
	TLSSkipVerify  bool   `json:"tlsSkipVerify"` // accept any certificate (self-signed networks); only with TLS
	Nick           string `json:"nick"`
	Auth           string `json:"auth"`           // IRCAuthNone | IRCAuthNickServ | IRCAuthSASL
	Account        string `json:"account"`        // NickServ/SASL account; "" means Nick
	Password       string `json:"password"`       // NickServ/SASL password
	ServerPassword string `json:"serverPassword"` // sent with PASS
	Channel        string `json:"channel"`        // "#books"
	ChannelKey     string `json:"channelKey"`     // +k key
	SearchBot      string `json:"searchBot"`      // searches are "@<SearchBot> <query>"; default "search"
	SearchDelay    int    `json:"searchDelay"`    // seconds between searches, 10-600; default 15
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
	Compatible    bool    `json:"compatible"`              // at least one file is in a KindleUSBFormats format
	Convertible   bool    `json:"convertible"`             // !Compatible, an EPUB exists, conversion is enabled and calibre was found
	Converting    bool    `json:"converting"`              // a conversion is queued or running
	Format        string  `json:"format"`                  // target format of a conversion ("azw3" or "mobi")
	Error         string  `json:"error,omitempty"`         // last conversion failure for this media
	ConversionID  int64   `json:"conversionId,omitempty"`  // active (queued/running) job
	QueuePosition int     `json:"queuePosition,omitempty"` // 1-based while queued
	Progress      float64 `json:"progress,omitempty"`      // 0..1 while running
}

// BookDTO is a Work plus local library/request state. Used by search,
// discover, book detail, library and request responses.
type BookDTO struct {
	ID int64 `json:"id,omitempty"` // books.id when in library
	Work
	Media   map[MediaType]*MediaInfoDTO `json:"media"`           // always has both "ebook" and "audiobook"
	Shelf   *ShelfEntry                 `json:"shelf,omitempty"` // the signed-in user's shelf state
	AddedAt *time.Time                  `json:"addedAt,omitempty"`
	// Excluded marks a book left out of its series; set in series responses only.
	Excluded bool `json:"excluded,omitempty"`
	// Hidden is "me" when the signed-in user hid the book, "everyone" when an
	// admin did; set on book pages (GET /book/{foreignId}) only (§20.5).
	Hidden string `json:"hidden,omitempty"`
}

// PreviewDTO answers POST /files/{id}/preview.
type PreviewDTO struct {
	Token string         `json:"token"`
	Kind  string         `json:"kind"` // "epub" | "pdf"
	Title string         `json:"title"`
	Spine []PreviewEntry `json:"spine,omitempty"` // EPUB chapters in reading order
	TOC   []PreviewEntry `json:"toc,omitempty"`
}

// PreviewEntry is a place in an EPUB. Href is URL-escaped, relative to
// preview/{token}/res/, and may carry a fragment.
type PreviewEntry struct {
	Href  string `json:"href"`
	Title string `json:"title"`
	Level int    `json:"level,omitempty"` // TOC nesting, 0 = top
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
	LastLoginAt  *time.Time `json:"lastLoginAt,omitempty"`
	LastSeenAt   *time.Time `json:"lastSeenAt,omitempty"`
}

// ProviderIDs pins the provider records a work was viewed as, so resolving it
// again cannot drift to another edition or format.
type ProviderIDs struct {
	OpenLibraryID string `json:"openLibraryId,omitempty"`
	HardcoverID   string `json:"hardcoverId,omitempty"`
	GoogleID      string `json:"googleId,omitempty"`
	ASIN          string `json:"asin,omitempty"`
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
	Note        string        `json:"note,omitempty"`   // decline reason / failure message
	Kindle      bool          `json:"kindle,omitempty"` // ebook: queue a Kindle conversion once imported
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

// SeriesDTO is a series with the library/request state of its books.
type SeriesDTO struct {
	ID          int64       `json:"id,omitempty"` // series.id when any book is in the library
	ForeignID   string      `json:"foreignId"`
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Authors     []AuthorRef `json:"authors"`
	CoverURL    string      `json:"coverUrl,omitempty"` // first book's cover
	Books       []BookDTO   `json:"books"`              // ordered by series position
	// Per media type: how many books are available / in the library / total.
	Stats map[MediaType]SeriesStats `json:"stats"`
}

// SeriesStats counts a series' books for one media type.
type SeriesStats struct {
	Total     int `json:"total"`
	Available int `json:"available"`
	Missing   int `json:"missing"` // monitored in library but no file
}

// PackBook is one book a multi-book release (pack) covers.
type PackBook struct {
	BookID   int64  `json:"bookId"`
	MediaID  int64  `json:"mediaId"`
	Title    string `json:"title"`
	Position string `json:"position,omitempty"`
}

// DownloadDTO is a queue entry.
type DownloadDTO struct {
	ID             int64          `json:"id"`
	BookID         int64          `json:"bookId"`
	MediaID        int64          `json:"mediaId"`
	MediaType      MediaType      `json:"mediaType"`
	BookTitle      string         `json:"bookTitle"`       // for packs: "<Series> (N books)"
	Books          []PackBook     `json:"books,omitempty"` // set for packs (>1 book)
	CoverURL       string         `json:"coverUrl,omitempty"`
	Title          string         `json:"title"` // release title
	Indexer        string         `json:"indexer"`
	InfoURL        string         `json:"infoUrl,omitempty"` // the release's page on its indexer (§20.4)
	DownloadClient string         `json:"downloadClient"`
	Protocol       string         `json:"protocol"` // "torrent" | "usenet" | "irc"
	Size           int64          `json:"size"`
	Status         DownloadStatus `json:"status"`
	Progress       float64        `json:"progress"` // 0..1
	ETASeconds     int64          `json:"etaSeconds,omitempty"`
	Error          string         `json:"error,omitempty"`
	Message        string         `json:"message,omitempty"` // what a queued download waits for
	AddedAt        time.Time      `json:"addedAt"`
}

// ReleaseDTO is an interactive-search result with its evaluation.
type ReleaseDTO struct {
	Release
	Format      string     `json:"format,omitempty"`
	BitrateKbps int        `json:"bitrateKbps,omitempty"`
	Languages   []string   `json:"languages"` // ISO 639-1 detected; empty = assumed default
	Accepted    bool       `json:"accepted"`
	Rejections  []string   `json:"rejections"`
	Score       int        `json:"score"`
	IsPack      bool       `json:"isPack,omitempty"`
	Books       []PackBook `json:"books,omitempty"` // books a pack covers (series search only)
}

// ReleaseProgress is one line of a streamed release search (?stream=1):
// every result so far, best first. The last line has Done or Error set.
type ReleaseProgress struct {
	Releases []ReleaseDTO `json:"releases"`
	Done     bool         `json:"done,omitempty"`
	Error    string       `json:"error,omitempty"`
}

// ConversionStatus is the state of a Kindle conversion job.
type ConversionStatus string

const (
	ConversionQueued    ConversionStatus = "queued"
	ConversionRunning   ConversionStatus = "running"
	ConversionCompleted ConversionStatus = "completed"
	ConversionFailed    ConversionStatus = "failed"
)

// ConversionDTO is one Kindle conversion job.
type ConversionDTO struct {
	ID            int64            `json:"id"`
	BookID        int64            `json:"bookId"`
	MediaID       int64            `json:"mediaId"`
	BookTitle     string           `json:"bookTitle"`
	CoverURL      string           `json:"coverUrl,omitempty"`
	Format        string           `json:"format"`
	Status        ConversionStatus `json:"status"`
	QueuePosition int              `json:"queuePosition,omitempty"` // 1-based while queued
	Progress      float64          `json:"progress"`                // 0..1 while running
	Error         string           `json:"error,omitempty"`
	FileID        int64            `json:"fileId,omitempty"` // produced file when completed
	RequestedBy   *UserDTO         `json:"requestedBy,omitempty"`
	CreatedAt     time.Time        `json:"createdAt"`
	FinishedAt    *time.Time       `json:"finishedAt,omitempty"`
}

// ShelfStatus is where a book sits on a user's reading shelf.
type ShelfStatus string

const (
	ShelfWant     ShelfStatus = "want"
	ShelfReading  ShelfStatus = "reading"
	ShelfFinished ShelfStatus = "finished"
)

// ShelfEntry is the signed-in user's shelf state for one book (BookDTO.shelf).
type ShelfEntry struct {
	Status     ShelfStatus `json:"status"`
	MediaType  MediaType   `json:"mediaType,omitempty"`
	Rating     int         `json:"rating,omitempty"` // 1..5, 0 = unrated
	AddedAt    time.Time   `json:"addedAt"`
	StartedAt  *time.Time  `json:"startedAt,omitempty"`
	FinishedAt *time.Time  `json:"finishedAt,omitempty"`
}

// ShelfItemDTO is one book on a user's shelf with its snapshot and live state.
type ShelfItemDTO struct {
	ShelfEntry
	Book BookDTO `json:"book"` // library state when in the library, else the snapshot
}

// UnboundDTO is one user's Bookarr Unbound for a year.
type UnboundDTO struct {
	Year             int            `json:"year"`
	User             UserDTO        `json:"user"`
	BooksFinished    int            `json:"booksFinished"`
	EbooksFinished   int            `json:"ebooksFinished"`
	AudioFinished    int            `json:"audiobooksFinished"`
	PagesRead        int            `json:"pagesRead"`       // sum of page counts of finished ebooks/unspecified
	MinutesListened  int            `json:"minutesListened"` // sum of durations of finished audiobooks
	BooksAdded       int            `json:"booksAddedToShelf"`
	Requests         int            `json:"requests"`
	Downloads        int            `json:"downloads"`
	AverageRating    float64        `json:"averageRating,omitempty"`
	TopAuthors       []UnboundCount `json:"topAuthors"` // max 5
	TopGenres        []UnboundCount `json:"topGenres"`  // max 5
	TopSeries        []UnboundCount `json:"topSeries"`  // max 3
	Monthly          [12]int        `json:"monthly"`    // books finished per month
	FirstBook        *ShelfItemDTO  `json:"firstBook,omitempty"`
	LastBook         *ShelfItemDTO  `json:"lastBook,omitempty"`
	LongestBook      *ShelfItemDTO  `json:"longestBook,omitempty"`      // most pages (or longest audiobook)
	FavouriteBooks   []ShelfItemDTO `json:"favouriteBooks"`             // 5-star finishes, max 5
	OldestBook       *ShelfItemDTO  `json:"oldestBook,omitempty"`       // earliest published
	BusiestMonth     int            `json:"busiestMonth,omitempty"`     // 1..12
	ReaderPercentile int            `json:"readerPercentile,omitempty"` // share of server users who finished fewer books (0..100), only when ≥ 3 users have data
}

// UnboundCount is a ranked name with a count.
type UnboundCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// ServerUnboundDTO is the server-wide year summary (managers).
type ServerUnboundDTO struct {
	Year           int            `json:"year"`
	ActiveReaders  int            `json:"activeReaders"`
	BooksFinished  int            `json:"booksFinished"`
	BooksAdded     int            `json:"booksAddedToLibrary"`
	Requests       int            `json:"requests"`
	Downloads      int            `json:"downloads"`
	MostRequested  []UnboundCount `json:"mostRequested"`  // titles, max 5
	MostDownloaded []UnboundCount `json:"mostDownloaded"` // titles, max 5
	TopGenres      []UnboundCount `json:"topGenres"`
	Monthly        [12]int        `json:"monthly"` // books finished per month, all users
}

// NotificationDTO is an in-app notification for one user.
type NotificationDTO struct {
	ID        int64     `json:"id"`
	Type      string    `json:"type"` // conversion.completed|conversion.failed|request.approved|request.declined|request.available
	Title     string    `json:"title"`
	Body      string    `json:"body,omitempty"`
	Link      string    `json:"link,omitempty"` // SPA path, e.g. /book/ol%3AOL27482W
	Read      bool      `json:"read"`
	CreatedAt time.Time `json:"createdAt"`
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

// KoboDeviceDTO is one Kobo e-reader of the signed-in user.
type KoboDeviceDTO struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastSyncAt *time.Time `json:"lastSyncAt,omitempty"`
}

// KoboDeviceCreatedDTO answers POST /kobo/devices. APIEndpoint carries the
// device's secret token and is not available again.
type KoboDeviceCreatedDTO struct {
	KoboDeviceDTO
	APIEndpoint string `json:"apiEndpoint"`
}
