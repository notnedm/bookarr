# Bookarr architecture

Bookarr is a Sonarr/Radarr-style library manager for **ebooks and audiobooks**
with a Seerr-style request & consumption front end. It talks to **Prowlarr**
(or any Torznab/Newznab indexer) for search and to **Transmission** (or
qBittorrent) for downloads, organises completed downloads into a library on
disk, and lets Plex-authenticated users request books and download files that
are already in the library.

This document is the binding contract between packages. Shared Go types live
in `internal/model/model.go` (JSON DTOs included); the frontend mirrors them
in `web/src/api/types.ts`.

## 1. Decisions

| Topic | Decision |
|---|---|
| Backend language | Go 1.26.10+ (Rust toolchain not available on the build host; Go gives one static, low-memory binary). |
| Dependencies | stdlib + `modernc.org/sqlite` (pure Go, no cgo) and `github.com/pgaskin/kepubify/v5` (KEPUB conversion, §22). Nothing else without orchestrator approval. |
| HTTP | `net/http` ServeMux method+path patterns (`mux.HandleFunc("GET /api/v1/book/{foreignId}", ...)`). |
| Logging | `log/slog`, JSON or text per config. |
| Storage | One SQLite file `<dataDir>/bookarr.db`, WAL, `foreign_keys=ON`, `busy_timeout=5000`. Migrations are numbered `.sql` files embedded in `internal/db/migrations/`. |
| Frontend | Vite + React 19 + TypeScript + Tailwind CSS v4 (`@tailwindcss/vite`) + `react-router` v7 (library mode) + `swr` + `@heroicons/react` + `@headlessui/react`. Built into `internal/webui/static/dist` and embedded in the binary. |
| Auth | "Sign in with Plex" only (Plex PIN OAuth). Session cookie for the browser, `X-Api-Key` header for automation. |
| Media model | One **book** row per work. Each book has up to two **book_media** rows (`ebook`, `audiobook`), each independently monitored, requested, searched, downloaded and served. |
| Language filter | Global `general.languages` (ISO 639-1, default `["en"]`) filters metadata search/discover results and indexer releases; quality profiles may override for releases. Search UI can override per query. |
| Consumption | Raw file download, in-browser EPUB/PDF preview (§18.4, §19.5) and an audiobook player with offline PWA support (§19.6). Multi-file audiobooks download as a streamed zip (store, no compression). |
| Download label | Every torrent handed to a download client gets the label/tag/category **`bookarr`** (configurable per client, default `bookarr`). |
| Port | `8789` by default (`BOOKARR__SERVER__PORT`). |
| Configuration | Sonarr/Radarr-style environment variables (`BOOKARR__SECTION__KEY`, see §10) with defaults; container honours linuxserver-style `PUID`/`PGID` (1000:1000), `UMASK`, `TZ`; data lives in `/config`. |
| Prowlarr | Connect Prowlarr once; its indexers are synced into Bookarr as Torznab indexers (`internal/prowlarrsync`, §11). |

## 2. Repository layout and ownership

```
cmd/bookarr/main.go          wiring + startup/shutdown
internal/model/              shared types + API DTOs (contract, do not break)
internal/config/             env config
internal/db/                 sqlite open + migrations (embedded .sql)
internal/store/              typed repositories over the schema (only package that writes SQL)
internal/auth/               sessions, API key, permission middleware, context helpers
internal/api/                HTTP server, router, JSON helpers, handlers, DTO builders
internal/webui/              go:embed of static/ (static/dist = built SPA)
internal/jobs/               generic interval scheduler
internal/metadata/           Open Library, Google Books, Hardcover, Audible/Audnexus; merge + language filter
internal/indexer/            Prowlarr + Torznab/Newznab search clients
internal/parser/             release-title parsing + release scoring against a profile
internal/downloadclient/     Transmission + qBittorrent clients, torrent/magnet helpers
internal/irc/                IRC connections, channel search, DCC receiver (§23)
internal/notify/             outgoing notifications
internal/plex/               plex.tv PIN auth, user, servers, shared users
internal/library/            naming, import (hardlink/copy/move), scanning, file serving, add/refresh books
internal/acquisition/        search → decide → grab → track queue → hand to library import
web/                         frontend source (package.json, vite.config.ts, src/)
```

## 3. Package APIs

Signatures below are the contract. Packages may add unexported helpers and
extra exported functions, but must keep these.

### internal/config

```go
type Config struct {
    Port       int    // BOOKARR__SERVER__PORT, default 8789
    BindAddr   string // BOOKARR__SERVER__BINDADDRESS, default "*" (all interfaces)
    URLBase    string // BOOKARR__SERVER__URLBASE, default "" (e.g. "/bookarr")
    DataDir    string // BOOKARR__APP__CONFIGDIR, default "./config" (image: /config); created if missing
    LogLevel   string // BOOKARR__LOG__LEVEL debug|info|warn|error, default info
    LogFormat  string // BOOKARR__LOG__FORMAT text|json, default text
    APIKey     string // BOOKARR__AUTH__APIKEY, default "" = generated on first boot and stored
    DevMode    bool   // BOOKARR__APP__DEV=true: CORS for vite dev server on :5173
    Env        *Env   // settings overrides + provisioning parsed from BOOKARR__* (see §10)
}
func Load() (Config, error) // every variable also accepts NAME_FILE (read once, one trailing newline trimmed)
```

### internal/db

```go
func Open(path string) (*sql.DB, error) // opens, sets pragmas, runs migrations
```

### internal/store

`type Store struct{ DB *sql.DB }`, `func New(db *sql.DB) *Store`. Repository
methods grouped by table (`Users`, `Sessions`, `Settings`, `Books`, `Authors`,
`Media`, `Files`, `Requests`, `Indexers`, `DownloadClients`, `QualityProfiles`,
`RootFolders`, `Downloads`, `History`, `Blocklist`, `Jobs`). Row structs are
exported (`store.User`, `store.Book`, ...). Settings helpers:
`GetJSON(ctx, key string, dst any) (found bool, err error)` and
`SetJSON(ctx, key string, v any) error`, plus typed helpers for each settings
section in §5 that return defaults when absent.

### internal/auth

```go
const SessionCookie = "bookarr_session"
func NewSession(ctx, st *store.Store, userID int64) (token string, expires time.Time, err error)
func Middleware(st *store.Store) func(http.Handler) http.Handler // resolves cookie or X-Api-Key / ?apikey= into a user in ctx
func UserFrom(ctx) (*store.User, bool)
func Require(perm model.Permission, h http.HandlerFunc) http.HandlerFunc // 401 if anonymous, 403 if missing perm
func RequireUser(h http.HandlerFunc) http.HandlerFunc
```
API key requests act as the owner user (lowest id with PermAdmin). While there
is no owner they act as a system principal (`IsSystem`: id 0, username `api`,
PermAdmin) that has no `users` row.

### internal/jobs

```go
type Scheduler struct{...}
func New(logger *slog.Logger) *Scheduler
func (s *Scheduler) Register(name, displayName string, interval time.Duration, fn func(context.Context) error)
func (s *Scheduler) Start(ctx context.Context)          // runs until ctx done; a job never overlaps itself
func (s *Scheduler) Trigger(name string) error          // run now (async)
func (s *Scheduler) List() []Status
type Status struct { Name, DisplayName string; IntervalSeconds int64; LastRun, NextRun *time.Time; LastDurationMs int64; LastError string; Running bool }
```

Registered jobs (wired in main): `queue` "Download queue monitor" 30s,
`missing` "Search missing books" 12h, `refresh` "Refresh metadata" 24h,
`scan` "Library scan" 6h, `sessions` "Expired session cleanup" 1h.

### internal/metadata

```go
type Config struct {
    EnableOpenLibrary, EnableGoogleBooks, EnableHardcover, EnableAudible bool
    GoogleBooksAPIKey string // optional
    HardcoverAPIKey   string // required for Hardcover
    AudibleRegion     string // "us","uk","ca","au","de","fr","it","es","in","jp"; default "us"
}
type Query struct { Text, Author string; Languages []string; Page, Limit int }
type Service struct{...}
func New(cfg Config, hc *http.Client, logger *slog.Logger) *Service
func (s *Service) SetConfig(cfg Config)
func (s *Service) Search(ctx, q Query) ([]model.Work, error)                 // merged, deduped, language-filtered
func (s *Service) Get(ctx, foreignID string) (*model.Work, error)          // full detail incl. Audiobook enrichment
func (s *Service) Trending(ctx, languages []string, page, limit int) ([]model.Work, error)
func (s *Service) Subject(ctx, subject string, languages []string, page, limit int) ([]model.Work, error)
func (s *Service) Author(ctx, foreignID string, languages []string) (*model.AuthorDetail, error)
func (s *Service) Test(ctx, provider string) error                         // "openlibrary"|"googlebooks"|"hardcover"|"audible"
var ErrNotFound = errors.New("metadata: not found")
```
Merging: works from different providers are the same book when ISBN-13s
intersect or normalised title (lowercase, punctuation/subtitle stripped) and
normalised first-author surname match. Precedence: Open Library identity,
best-available description/cover (Hardcover > Google > Open Library), Audible
for audiobook fields. Bounded in-memory TTL cache (≤1000 entries, 6h).

### internal/indexer

```go
type Config struct { ID int64; Name, Kind, BaseURL, APIKey string; Categories []int } // Kind: "prowlarr"|"torznab"|"newznab"
type SearchQuery struct { Title, Author string; MediaType model.MediaType; Categories []int; Limit int }
func Search(ctx, hc *http.Client, cfg Config, q SearchQuery) ([]model.Release, error)
func Test(ctx, hc *http.Client, cfg Config) error
func DefaultCategories(mt model.MediaType) []int // ebook: 7000,7020 ; audiobook: 3030
const CatBooks, CatEbook, CatComics, CatAudiobook = 7000, 7020, 7030, 3030
```
Prowlarr: `GET {base}/api/v1/search?query=<title author>&type=search&categories=..&limit=..` with `X-Api-Key`.
Torznab/Newznab: `GET {base}?t=book&title=..&author=..&cat=..&apikey=..`, falling back to `t=search&q=..` when caps lack `book-search`.

### internal/parser

```go
type Parsed struct { Format string; MediaType model.MediaType; BitrateKbps int; Languages []string; Abridged, Retail bool }
func Parse(releaseTitle string) Parsed
func FormatFromPath(path string) (format string, mt model.MediaType, ok bool) // by extension
type Profile struct { MediaType model.MediaType; Formats []string; CutoffFormat string; MinBitrateKbps int; Languages []string; MinSizeMB, MaxSizeMB int64; RejectAbridged bool }
type BookRef struct { Title string; Authors []string }
type Decision struct { Parsed; Accepted bool; Rejections []string; Score int }
func Evaluate(p Profile, b BookRef, r model.Release) Decision
func Better(p Profile, a, b string) bool // format a ranks above format b in profile
```
Ebook formats: `epub, azw3, mobi, pdf, cbz, cbr, fb2, djvu, txt`.
Audiobook formats: `m4b, mp3, m4a, flac, ogg, opus, aac, wma`.
Releases without a detected language are assumed English (`en`).

### internal/downloadclient

```go
type Config struct { ID int64; Name, Kind, Host string; Port int; UseTLS bool; URLBase, Username, Password, Label, DownloadDir string } // Kind "transmission"|"qbittorrent"; Label default "bookarr"
type AddRequest struct { URL string /* magnet or http(s) .torrent */; TorrentFile []byte; DownloadDir string; Paused bool }
type Item struct { ID string /* lowercase info-hash */; Name string; Status string /* queued|downloading|paused|seeding|completed|error */; Progress float64; Size int64; ETASeconds int64; SavePath, ContentPath, Error string; Labels []string }
type Client interface {
    Test(ctx) error
    Add(ctx, AddRequest) (id string, err error)  // applies cfg.Label ("bookarr")
    Items(ctx) ([]Item, error)                   // only items carrying cfg.Label
    Item(ctx, id string) (*Item, error)
    Remove(ctx, id string, deleteData bool) error
}
func New(cfg Config, hc *http.Client) (Client, error)
func FetchTorrent(ctx, hc *http.Client, url string) (torrent []byte, magnet string, err error) // follows redirects; a redirect to magnet: returns magnet
func InfoHash(torrent []byte) (string, error)
func MagnetInfoHash(magnet string) (string, error)
```
Transmission: RPC with `X-Transmission-Session-Id` 409 handshake; `torrent-add`
with `labels:[label]` and `metainfo` (base64) or `filename` (magnet), then
`torrent-set {ids:[hash], labels:[...existing, label]}` so Transmission 3.x
also gets the label. qBittorrent: `/api/v2` login cookie, `torrents/add` with
`category=label` and `tags=label`; categories created on demand.

### internal/plex

```go
type Client struct { ClientID, Product, Version string; HTTP *http.Client; BaseURL string /* default https://plex.tv */ }
type Pin struct { ID int64; Code string }
type User struct { ID int64; UUID, Username, Title, Email, Thumb string }
type Server struct { Name, MachineID string; Owned bool }
type SharedUser struct { User; ServerMachineIDs []string }
func (c *Client) CreatePin(ctx) (Pin, error)                 // POST /api/v2/pins?strong=true
func (c *Client) AuthURL(p Pin, forwardURL string) string    // https://app.plex.tv/auth#?clientID=..&code=..&context[device][product]=Bookarr[&forwardUrl=..]
func (c *Client) CheckPin(ctx, id int64) (token string, err error) // "" while unclaimed
func (c *Client) User(ctx, token string) (User, error)       // GET /api/v2/user
func (c *Client) Servers(ctx, token string) ([]Server, error) // GET /api/v2/resources, provides=server
func (c *Client) HasServerAccess(ctx, token, machineID string) (bool, error)
func (c *Client) SharedUsers(ctx, ownerToken string) ([]SharedUser, error) // GET https://plex.tv/api/users (XML)
var ErrUnauthorized = errors.New("plex: unauthorized")
```

### internal/library

```go
type Service struct{...}
func New(st *store.Store, meta *metadata.Service, logger *slog.Logger) *Service
func (s *Service) AddBook(ctx, w *model.Work, media []model.MediaType, monitored bool) (bookID int64, err error) // upsert book+authors, create book_media with default profile/root folder
func (s *Service) RefreshBook(ctx, bookID int64) error
func (s *Service) DeleteBook(ctx, bookID int64, deleteFiles bool) error
func (s *Service) ImportDownload(ctx, mediaID int64, localPath string) (imported int, err error) // organise files under the root folder, record media_files, set status available, mark requests available, history
func (s *Service) ScanMedia(ctx, mediaID int64) error  // reconcile media_files with disk
func (s *Service) ScanAll(ctx) error
func (s *Service) Unmapped(ctx) ([]UnmappedFolder, error)
func (s *Service) ManualImport(ctx, path string, mediaID int64) (int, error)
func (s *Service) DeleteFile(ctx, fileID int64) error
func (s *Service) ServeFile(w http.ResponseWriter, r *http.Request, fileID int64)
func (s *Service) ServeMedia(w http.ResponseWriter, r *http.Request, mediaID int64) // 1 file → file; many → streamed zip
```

### internal/acquisition

```go
type Service struct{...}
func New(st *store.Store, lib *library.Service, hc *http.Client, logger *slog.Logger) *Service
func (s *Service) Search(ctx, mediaID int64) ([]model.ReleaseDTO, error) // all enabled indexers in parallel, evaluated, sorted
func (s *Service) AutoSearch(ctx, mediaID int64) (grabbed bool, err error)
func (s *Service) Grab(ctx, mediaID int64, r model.Release) (downloadID int64, err error)
func (s *Service) PollQueue(ctx) error      // job "queue"
func (s *Service) SearchMissing(ctx) error  // job "missing"
func (s *Service) RemoveDownload(ctx, id int64, removeFromClient, blocklist bool) error
```

## 4. Database schema (migration 0001; 0002 adds `managed_by` to indexers/download_clients/root_folders and `indexers.prowlarr_id`)

All timestamps are UTC `TEXT` in RFC 3339 (`strftime('%Y-%m-%dT%H:%M:%SZ','now')` defaults).

- `users(id PK, plex_id INTEGER UNIQUE NOT NULL, username, email, avatar, plex_token, permissions INTEGER NOT NULL, created_at, updated_at)`
- `sessions(token_hash TEXT PK, user_id → users ON DELETE CASCADE, created_at, expires_at)`
- `settings(key TEXT PK, value TEXT NOT NULL)` — JSON values
- `authors(id PK, foreign_id TEXT UNIQUE, name NOT NULL, sort_name, bio, image_url, created_at)`
- `books(id PK, foreign_id TEXT UNIQUE NOT NULL, title NOT NULL, subtitle, sort_title, description, cover_url, language, published_date, publisher, page_count, series, series_position, isbn10, isbn13, open_library_id, google_id, hardcover_id, genres TEXT /*JSON*/, rating, rating_count, audiobook TEXT /*JSON model.AudiobookInfo*/, created_at, updated_at, refreshed_at)`
- `book_authors(book_id → books CASCADE, author_id → authors CASCADE, position, PK(book_id, author_id))`
- `book_media(id PK, book_id → books CASCADE, media_type CHECK IN ('ebook','audiobook'), monitored INTEGER, status TEXT CHECK IN ('missing','downloading','available'), quality_profile_id → quality_profiles, root_folder_id → root_folders, path TEXT /*absolute folder*/, added_at, UNIQUE(book_id, media_type))`
- `media_files(id PK, media_id → book_media CASCADE, path TEXT UNIQUE NOT NULL /*absolute*/, size, format, bitrate_kbps, added_at)`
- `quality_profiles(id PK, name, media_type, formats TEXT /*JSON best-first*/, cutoff_format, min_bitrate_kbps, languages TEXT /*JSON, empty = general.languages*/, min_size_mb, max_size_mb, reject_abridged, upgrade_allowed, is_default)`
- `root_folders(id PK, path UNIQUE NOT NULL, media_type, is_default)`
- `indexers(id PK, name, kind, base_url, api_key, categories TEXT /*JSON*/, enabled, priority, created_at)`
- `download_clients(id PK, name, kind, host, port, use_tls, url_base, username, password, label DEFAULT 'bookarr', download_dir, remote_path, local_path, enabled, priority, remove_on_import, created_at)`
- `downloads(id PK, media_id → book_media ON DELETE SET NULL, download_client_id → download_clients ON DELETE SET NULL, client_item_id, release_title, indexer, guid, protocol, size, status, progress REAL, eta_seconds, error, added_at, updated_at, imported_at)`
- `history(id PK, book_id, media_id, media_type, event, source_title, data TEXT /*JSON*/, user_id, created_at)` (no FKs, survives deletes)
- `blocklist(id PK, media_id, guid, source_title, indexer, reason, created_at)`
- `requests(id PK, book_id → books CASCADE, media_type, status, note, requested_by → users CASCADE, modified_by → users SET NULL, created_at, updated_at)`
- `job_runs(name PK, last_run, last_duration_ms, last_error)`

Seeded by migration: quality profiles "Any Ebook" (`["epub","azw3","mobi","pdf"]`, cutoff `epub`, default) and
"Any Audiobook" (`["m4b","mp3","m4a","flac"]`, cutoff `m4b`, min 32 kbps, default).

Request rows are created against a `books` row (the book is upserted from
metadata on request); `book_media` rows exist only once a request is approved or
an admin adds the book.

## 5. Settings (JSON under `settings.key`)

```jsonc
// general
{ "appTitle": "Bookarr", "applicationUrl": "", "languages": ["en"],
  "defaultPermissions": 80, "newPlexUserAccess": true, "hideAvailable": false }
// apiKey          "32 hex chars", generated on first boot
// plex
{ "clientId": "<uuid generated on first boot>", "machineId": "", "serverName": "" }
// mediaManagement
{ "ebookFolder": "{Author Name}/{Book Title} ({Release Year})",
  "ebookFile": "{Book Title} - {Author Name}",
  "audiobookFolder": "{Author Name}/{Book Title} ({Release Year})",
  "audiobookFile": "{Book Title} - {Author Name}{ - Part 00}",
  "importMode": "hardlink" /* hardlink falls back to copy | copy | move */,
  "renameFiles": true, "deleteEmptyFolders": true, "fileChmod": "0644", "folderChmod": "0755" }
// metadata  (internal/metadata.Config, JSON camelCase)
{ "enableOpenLibrary": true, "enableGoogleBooks": true, "enableHardcover": false,
  "enableAudible": true, "googleBooksApiKey": "", "hardcoverApiKey": "", "audibleRegion": "us" }
// acquisition
{ "searchOnApprove": true, "searchOnAdd": true, "missingSearchHours": 12,
  "queuePollSeconds": 30, "minSeeders": 1, "retryFailed": true }
// conversion
{ "enabled": true, "ebookConvertPath": "" /* empty = auto-detect */, "kindleFormat": "azw3" /* azw3|mobi */ }
```
Naming tokens: `{Author Name}`, `{Author SortName}`, `{Book Title}`,
`{Book TitleThe}`, `{Release Year}`, `{Series}`, `{Series Position}`,
`{Narrator}`, `{Format}`, `{ - Part 00}` (multi-file index, omitted for single files).

## 6. HTTP API (`/api/v1`, JSON, camelCase; errors are `{"error":"message"}`)

Auth column: `-` public, `U` any signed-in user, otherwise the permission.
The API key works before anyone has signed in, except on `POST /requests`,
`POST /requests/{id}/approve|decline|retry`, `GET /auth/me` and
`POST /auth/me/password`, which need an account and answer 409. A user created
with `POST /users` before anyone has signed in becomes the owner.

| Method & path | Auth | Body → Response |
|---|---|---|
| GET /status | - | → `{version, initialized, appTitle, plexConfigured, languages}` |
| POST /auth/plex/pin | - | → `{id, code, authUrl}` + `Set-Cookie bookarr_pin` (HttpOnly nonce binding the PIN to this browser, 10 min) |
| POST /auth/plex/pin/{id}/check | - | → 200 `UserDTO` + `Set-Cookie` · 202 `{pending:true}` · 403 `{error}` (also when the `bookarr_pin` cookie does not match the PIN) |
| POST /auth/logout | U | → 204 |
| GET /auth/me | U | → `UserDTO` |
| GET /discover/trending?page= | U | → `Page<BookDTO>` |
| GET /discover/subject/{subject}?page= | U | → `Page<BookDTO>` |
| GET /discover/recently-added | U | → `Page<BookDTO>` (library, any media available, newest first, 20) |
| GET /search?q=&lang=&page= | U | → `Page<BookDTO>`; `lang` = comma ISO codes, `all` disables filtering; default `general.languages` |
| GET /book/{foreignId} | U | → `BookDTO` (live metadata merged with library state) |
| GET /author/{foreignId} | U | → `AuthorDetail` with `works` as `BookDTO[]` |
| GET /requests?filter=all\|pending\|approved\|available\|declined\|failed&mine=1&take=&skip= | U (non-managers see own) | → `Page<RequestDTO>` |
| GET /requests/count | U | → `{pending, approved, available, declined, failed, total}` |
| POST /requests | REQUEST | `{foreignId, mediaTypes:["ebook","audiobook"]}` → `RequestDTO[]`; auto-approved for AUTO_APPROVE/MANAGE_REQUESTS; 409 if already requested/available |
| POST /requests/{id}/approve | MANAGE_REQUESTS | → `RequestDTO` |
| POST /requests/{id}/decline | MANAGE_REQUESTS | `{reason?}` → `RequestDTO`; declining or deleting an approved request that nothing else wants unmonitors the media and, if it has no files, removes its downloads |
| POST /requests/{id}/retry | MANAGE_REQUESTS | → `RequestDTO` (re-run search) |
| DELETE /requests/{id} | owner of pending request or MANAGE_REQUESTS | → 204 |
| GET /library?mediaType=&status=all\|available\|missing\|downloading&monitored=&q=&sort=title\|added\|author&take=&skip= | U (non-managers: only books with an available media) | → `Page<BookDTO>` |
| POST /library | MANAGE_LIBRARY | `{foreignId, mediaTypes, monitored, search}` → `BookDTO` |
| GET /library/{id} | U | → `BookDTO` |
| DELETE /library/{id}?deleteFiles=1 | MANAGE_LIBRARY | → 204 |
| POST /library/{id}/refresh | MANAGE_LIBRARY | → `BookDTO` |
| PUT /library/{id}/media/{mediaType} | MANAGE_LIBRARY | `{monitored, qualityProfileId, rootFolderId}` → `BookDTO` (creates the media row if missing) |
| GET /library/{id}/media/{mediaType}/releases | MANAGE_LIBRARY | → `ReleaseDTO[]` (interactive search; `downloadUrl`/`magnetUrl` are blank). With `?stream=1`: NDJSON `ReleaseProgress {releases, done?, error?}`, a line each time an indexer answers with others still searching, holding every result so far, best first and grabbable; the last has `done` or `error`. A failure before the first line is the usual 502. Disconnecting cancels the search |
| POST /library/{id}/media/{mediaType}/search | MANAGE_LIBRARY | → 202 `{started:true}` |
| POST /library/{id}/media/{mediaType}/grab | MANAGE_LIBRARY | `{guid, indexerId}` → `DownloadDTO`; the release comes from the cached latest search results (≤2000, 30 min), else 410 `{error}` |
| GET /library/{id}/media/{mediaType}/download | DOWNLOAD | → file stream or zip |
| POST /library/{id}/media/{mediaType}/convert | DOWNLOAD | `ebook` only → 202 `{started:true}`; 409 if a Kindle USB file exists, there is no EPUB or a conversion is running; 400 if conversion is disabled or calibre is missing. Progress is in `MediaInfoDTO.kindle`; history event `converted` `{source, format}` |
| GET /library/{id}/history | MANAGE_LIBRARY | → `HistoryDTO[]` |
| GET /files/{id}/download | DOWNLOAD | → file stream (Range supported) |
| DELETE /files/{id} | MANAGE_LIBRARY | → 204 |
| GET /library/import/unmapped | MANAGE_LIBRARY | → `[{path, name, mediaType, files, size, guessTitle, guessAuthor}]` |
| POST /library/import | MANAGE_LIBRARY | `{path, foreignId, mediaType}` → `BookDTO` |
| GET /queue | MANAGE_LIBRARY | → `DownloadDTO[]` |
| DELETE /queue/{id}?removeFromClient=1&blocklist=1 | MANAGE_LIBRARY | → 204 |
| GET /history?event=&take=&skip= | MANAGE_LIBRARY | → `Page<HistoryDTO>` |
| GET /wanted/missing?take=&skip= | MANAGE_LIBRARY | → `Page<BookDTO>` |
| GET /blocklist · DELETE /blocklist/{id} | MANAGE_LIBRARY | |
| GET /users · GET /users/{id} | MANAGE_USERS | → `UserDTO[]` / `UserDTO` |
| PUT /users/{id} | MANAGE_USERS | `{permissions}` → `UserDTO` (owner immutable) |
| DELETE /users/{id} | MANAGE_USERS | → 204 (not owner) |
| POST /users/import-from-plex | MANAGE_USERS | → `{imported}` |
| GET/PUT /settings/general | MANAGE_SETTINGS | general (+ `apiKey` on GET, admins only); only admins may add `defaultPermissions` flags they lack |
| POST /settings/general/regenerate-api-key | ADMIN | → `{apiKey}` |
| GET/PUT /settings/media-management · /settings/metadata · /settings/acquisition | MANAGE_SETTINGS | section JSON |
| POST /settings/metadata/test | MANAGE_SETTINGS | `{provider}` → 204 or 400 |
| GET/PUT /settings/conversion | MANAGE_SETTINGS | section JSON; GET and PUT also return read-only `detectedPath`, `version` (empty when calibre is not found) |
| POST /settings/conversion/test | MANAGE_SETTINGS | `{ebookConvertPath}` → `{path, version}` or 400 |
| GET /settings/plex · PUT /settings/plex `{machineId}` · GET /settings/plex/servers | MANAGE_SETTINGS | |
| GET/POST /settings/indexers · PUT/DELETE /settings/indexers/{id} · POST /settings/indexers/test | MANAGE_SETTINGS | indexer JSON `{id,name,kind,baseUrl,apiKey,categories,enabled,priority,downloadClientId,irc?}` (`irc` for kind `irc` only, its secrets masked; §23.2) |
| GET/POST /settings/download-clients · PUT/DELETE /settings/download-clients/{id} · POST /settings/download-clients/test | MANAGE_SETTINGS | `{id,name,kind,host,port,useTls,urlBase,username,password,label,downloadDir,remotePath,localPath,enabled,priority,removeOnImport}` |
| GET/POST /settings/quality-profiles · PUT/DELETE /settings/quality-profiles/{id} | MANAGE_SETTINGS | `{id,name,mediaType,formats,cutoffFormat,minBitrateKbps,languages,minSizeMb,maxSizeMb,rejectAbridged,upgradeAllowed,isDefault}` |
| GET/POST /settings/root-folders · DELETE /settings/root-folders/{id} | MANAGE_SETTINGS | `{id,path,mediaType,isDefault,freeSpace,accessible}` |
| GET /settings/filesystem?path= | MANAGE_SETTINGS | → `{path, parent, directories:[{name,path}]}` |
| GET /settings/jobs · POST /settings/jobs/{name}/run | MANAGE_SETTINGS | `jobs.Status[]` (camelCase) |

Media status in `BookDTO`: files on disk → `available`; downloading, or
monitored and missing → `processing`; otherwise the latest request decides
(`pending`, `declined`, else `unknown`).

Secrets (API keys, passwords) are returned masked as `"********"`; a PUT
carrying the mask keeps the stored value.

Everything else under `/` serves the SPA (`index.html` fallback for client
routes; hashed assets with long cache headers). `URLBase` prefixes everything.

## 7. Authentication flow

1. SPA calls `POST /auth/plex/pin`, opens `authUrl` in a popup.
2. SPA polls `POST /auth/plex/pin/{id}/check` every 1.5 s (up to 5 min).
3. Backend resolves the token → plex user. Rules:
   - no users yet → create **owner** with `PermAdmin`, store their Plex token (used for server listing / user import);
   - existing user (by `plex_id`) → refresh profile + token, log in;
   - unknown user → allowed only if `general.newPlexUserAccess` and the
     configured `plex.machineId` is set and `HasServerAccess` is true; created
     with `general.defaultPermissions`;
   - otherwise 403 "Access denied: your Plex account doesn't have access to this server".
4. Session: random 32 bytes, cookie `bookarr_session` (HttpOnly, SameSite=Lax,
   Secure when request is TLS / `X-Forwarded-Proto: https`), 30 days; DB stores sha256.

The API key (`X-Api-Key` / `?apikey=`) needs no session and no prior sign-in (§3, §6).

## 8. Acquisition lifecycle

```
request (pending) ──approve──▶ library.AddBook (book_media monitored, status missing)
        │                                 │ searchOnApprove
        ▼                                 ▼
  auto-approve perms              acquisition.AutoSearch
                                          │ best accepted release (score, indexer priority, seeders)
                                          ▼
                     downloadclient.Add (label "bookarr") ─▶ downloads row (queued), media status downloading
                                          │ job "queue" every 30 s
                                          ▼
                     client says completed → map remotePath→localPath → library.ImportDownload
                                          │
                                          ▼
                     media_files rows, media status available, requests → available, history "imported"
```
Failures: client error/stalled → download `failed`, release blocklisted,
`retryFailed` triggers another AutoSearch; import failure → `importBlocked`
with error shown in the Activity queue. Upgrades: when a media is available but
its best file format is below `cutoffFormat` and `upgradeAllowed`, the missing
search also considers it.

## 9. Frontend design (Seerr look, Bookarr content)

Reproduce Seerr's visual language — do not copy Shelfarr UI.

- **Palette**: page `bg-gray-900`, surfaces `bg-gray-800`, borders `border-gray-700`, text `text-gray-100/300/400`; accent indigo (`indigo-500/600`) with `from-indigo-600 to-purple-600` gradients for active nav and primary emphasis. Font: Inter (self-hosted via `@fontsource-variable/inter`).
- **Shell**: fixed left sidebar (`w-64`, `bg-gray-800`, logo top, nav: Discover, Search, Library, Requests; admin group: Activity, Users, Settings; active item gradient pill with icon). Top bar: full-width rounded-full search input (`bg-gray-900/80 border-gray-600`, magnifier icon), user avatar menu on the right. Mobile: sidebar collapses into a slide-over plus a bottom tab bar.
- **Cards** (`BookCard`): 2:3 cover, `rounded-xl`, `ring-1 ring-gray-700`, hover `scale-105 ring-gray-500` with a dark gradient overlay showing title, author, year and a short description. Top-left pills for content types: `EBOOK` (`bg-sky-600/80`) and `AUDIO` (`bg-purple-600/80`) — each shown only when that media type exists/is relevant. Top-right status dot: green check (available), indigo clock (processing), yellow (pending). Missing covers: gradient placeholder with title text.
- **Sliders**: section header (`text-xl font-bold`, link arrow "See all"), horizontal scroll row of cards with snap; skeleton shimmer cards while loading.
- **Book page**: blurred cover backdrop (`blur-2xl opacity-30`) with `bg-gradient-to-b from-gray-900/60 to-gray-900`, cover on the left (`w-44 rounded-lg shadow-2xl`), status badges row, title `text-4xl font-bold`, author links, metadata line (year · pages · language · series). Two side-by-side **content panels** — *Ebook* and *Audiobook* — each with status badge, format/size/narrator/duration facts, and the action for that media type: **Request**, **Pending**, **Processing (n%)**, or **Download** (file list with per-file download, plus "Download all" for multi-file audiobooks). Admins additionally get Manage (monitor toggle, profile, interactive search, automatic search, files, history, delete).
- **Badges**: `rounded-full px-2.5 py-0.5 text-xs font-medium` — Available `bg-green-500/80`, Processing/Approved `bg-indigo-500/80`, Pending `bg-yellow-500/80`, Declined/Failed `bg-red-600/80`, Unknown `bg-gray-600`.
- **Request modal** (Headless UI Dialog, `bg-gray-800 rounded-xl`): book header, checkbox rows for Ebook / Audiobook (disabled with status when already requested/available), primary button "Request".
- **Requests page**: filter dropdown + sort; each request is a wide card with the cover backdrop at low opacity, title, media-type pill, status badge, requested-by avatar/date, admin Approve (green) / Decline (red) buttons.
- **Settings**: horizontal tab bar with indigo underline; forms use Seerr's two-column rows (label + description left, control right) and a sticky save button. Service cards (indexers, clients) are tiles with name, kind, enabled toggle, Test/Edit/Delete; add/edit in modals.
- **Login**: centered `bg-gray-800/50` card over a blurred collage of covers, Bookarr logo, single "Sign in with Plex" button (`bg-[#e5a00d] text-gray-900`).
- **Toasts** for success/error (top-right, auto-dismiss). Language selector on the search page (default from settings, "All languages" option).

## 10. Environment configuration (Sonarr/Radarr style)

Every variable is `BOOKARR__<SECTION>__<KEY>` (double underscores, upper case).
Every variable may instead be given as `<NAME>_FILE` pointing at a file (Docker /
Kubernetes secrets); setting both is a startup error. Unknown `BOOKARR__*`
variables log a warning at boot. Booleans accept `true/false/1/0/yes/no`; lists
are comma separated.

### 10.1 Process

| Variable | Default | Meaning |
|---|---|---|
| `BOOKARR__SERVER__PORT` | `8789` | HTTP port |
| `BOOKARR__SERVER__BINDADDRESS` | `*` | listen address (`*` = all) |
| `BOOKARR__SERVER__URLBASE` | `` | reverse-proxy sub path, e.g. `/bookarr` |
| `BOOKARR__APP__CONFIGDIR` | `./config` (image: `/config`) | database + calibre cache |
| `BOOKARR__APP__DEV` | `false` | dev CORS for the Vite server |
| `BOOKARR__APP__UPDATECHECK` | `true` | check GitHub for newer releases; `false` disables all outbound checks |
| `BOOKARR__LOG__LEVEL` | `info` | `debug/info/warn/error` |
| `BOOKARR__LOG__FORMAT` | `text` | `text/json` |
| `BOOKARR__AUTH__APIKEY` | generated | fixed API key (32+ chars); overrides the stored one, regenerate disabled |
| `PUID` / `PGID` | `1000` / `1000` | container user/group (linuxserver convention; ignored when the container is started as non-root) |
| `UMASK` | `002` | container umask |
| `TZ` | `UTC` | time zone |

### 10.2 Settings overrides

`BOOKARR__<SECTION>__<FIELD>` overrides one field of a settings section (§5)
where SECTION ∈ `GENERAL, PLEX, MEDIAMANAGEMENT, METADATA, ACQUISITION,
CONVERSION, PROWLARR` and FIELD is the JSON field name upper-cased, e.g.
`BOOKARR__METADATA__HARDCOVERAPIKEY`, `BOOKARR__GENERAL__LANGUAGES=en,de`,
`BOOKARR__PROWLARR__URL`, `BOOKARR__PROWLARR__APIKEY`. Overrides are applied
whenever the section is read (never written to the DB). Settings GET responses
add `"envManaged": ["hardcoverApiKey", ...]` (JSON field names); PUT keeps the
env value for those fields, and the UI renders them read-only with the hint
"Set by BOOKARR__METADATA__HARDCOVERAPIKEY".

### 10.3 Provisioned rows (`managed_by = 'env'`)

Reconciled at every startup; shown in the UI with an "Environment" badge and
read-only (only `enabled` may be toggled for clients).

| Variables | Effect |
|---|---|
| `BOOKARR__ROOTFOLDERS__EBOOK`, `BOOKARR__ROOTFOLDERS__AUDIOBOOK` | ensure a root folder at that absolute path (created on disk if missing); becomes the default for its media type when none is default; an env root folder whose variable was removed becomes user-managed (never deleted). |
| `BOOKARR__DOWNLOADCLIENTS__<ID>__KIND` (transmission\|qbittorrent\|sabnzbd\|nzbget\|irc; `irc` takes only the variables of §23.1; presence enables block `<ID>`, `[A-Z0-9]+`, e.g. `TRANSMISSION`, `SABNZBD`), `__NAME` (default by kind: "Transmission"/"qBittorrent"/"SABnzbd"/"NZBGet"), `__HOST`, `__PORT` (9091/8080/8080/6789), `__USETLS`, `__URLBASE`, `__USERNAME`, `__PASSWORD`, `__APIKEY` (SABnzbd), `__LABEL` (label/category, `bookarr`), `__DOWNLOADDIR`, `__REMOTEPATH`, `__LOCALPATH`, `__PRIORITY` (1), `__REMOVEONIMPORT` (false) | upsert one env-managed client per `<ID>` (keyed by `download_clients.env_key` = `<ID>`); env clients whose `<ID>` disappeared are deleted. Replaces the old single `BOOKARR__DOWNLOADCLIENT__*` block. API JSON exposes `managedBy: "env"` and `envKey`. |

## 11. Prowlarr sync (`internal/prowlarrsync`)

- Settings section `prowlarr` (§5 style): `{ "url": "", "apiKey": "", "syncEnabled": true, "syncIntervalMinutes": 60, "tags": [], "includeUsenet": true }`.
- Prowlarr API: `GET {url}/api/v1/system/status` (test, returns version), `GET {url}/api/v1/indexer` (id, name, enable, protocol, privacy, tags[ids], capabilities.categories[{id, subCategories[{id}]}]), `GET {url}/api/v1/tag` (id → label). Header `X-Api-Key`.
- Eligible = enabled in Prowlarr, protocol torrent (or usenet when `includeUsenet`, default true; synced as `newznab`), has a book category (7000–7999 or 3030 incl. subcategories), and, when `tags` is non-empty, carries one of those tag labels.
- Sync upserts each eligible indexer as `indexers{kind: torznab, name: "<Prowlarr name> (Prowlarr)", base_url: "{url}/{id}/", api_key: prowlarr apiKey, categories: the indexer's book categories, managed_by: prowlarr, prowlarr_id: id}`; preserves the Bookarr-side `enabled` and `priority` of existing rows; deletes managed rows whose Prowlarr indexer disappeared or became ineligible. History is not affected.
- Job `prowlarr` "Prowlarr indexer sync", interval `syncIntervalMinutes`, runs `Service.Job` (sync only when `syncEnabled`). Saving the section triggers a sync and updates the job interval.
- HTTP (MANAGE_SETTINGS):
  - `GET /settings/prowlarr` → section (apiKey masked) + `envManaged`, `PUT` same (mask keeps stored key).
  - `POST /settings/prowlarr/test` `{url, apiKey}` (masked key → stored) → `{version}` or 400 `{error}`.
  - `GET /settings/prowlarr/indexers` → `RemoteIndexer[]`.
  - `POST /settings/prowlarr/sync` → `Result` (`{added, updated, removed, skipped}`).
- Indexer JSON (`/settings/indexers`) gains `managedBy` ("" | "prowlarr") and `prowlarrId`; managed indexers accept PUT changes to `enabled` and `priority` only (other fields 409 "Managed by Prowlarr"), DELETE → 409. Download clients and root folders gain `managedBy` ("" | "env") with the §10.3 rules.

## 12. Authentication methods (Plex, local, OIDC SSO)

Supersedes the Plex-only parts of §7 where they conflict.

### 12.1 Configuration (process env, §10 rules incl. `_FILE`)

| Variable | Default | Meaning |
|---|---|---|
| `BOOKARR__AUTH__METHOD` | `local` | default login flow shown first: `local` \| `plex` \| `oidc` |
| `BOOKARR__AUTH__METHODS` | METHOD, plus `oidc` when OIDC is configured | comma list of enabled methods; must contain METHOD |
| `BOOKARR__OIDC__ISSUER` | `` | issuer URL; OIDC is "configured" when ISSUER and CLIENTID are set |
| `BOOKARR__OIDC__CLIENTID` / `__CLIENTSECRET` | `` | confidential client credentials (secret usually via `_FILE`) |
| `BOOKARR__OIDC__SCOPES` | `openid profile email` | space or comma separated |
| `BOOKARR__OIDC__PROVIDERNAME` | `SSO` | button label ("Sign in with Authentik") |
| `BOOKARR__OIDC__AUTOREDIRECT` | `false` | when METHOD=oidc, the login page redirects straight to the IdP |
| `BOOKARR__OIDC__REDIRECTURL` | `` | override; default `<origin><urlBase>/api/v1/auth/oidc/callback` (origin from `general.applicationUrl` when set, else the request incl. `X-Forwarded-Proto/Host`) |
| `BOOKARR__OIDC__AUTOCREATEUSERS` | `true` | create unknown users with `general.defaultPermissions`; while no users exist, the first sign-in that passes the group check creates the owner even when `false` |
| `BOOKARR__OIDC__LINKBYEMAIL` | `false` | link an unknown subject to an existing user with the same verified email |
| `BOOKARR__OIDC__GROUPSCLAIM` | `groups` | claim holding group names |
| `BOOKARR__OIDC__ADMINGROUPS` | `` | members get PermAdmin on every login |
| `BOOKARR__OIDC__ALLOWEDGROUPS` | `` | when set, only members may sign in |

Config struct additions: `Auth struct{ Method string; Methods []string }`, `OIDC struct{ Issuer, ClientID, ClientSecret, ProviderName, RedirectURL, GroupsClaim string; Scopes, AdminGroups, AllowedGroups []string; AutoRedirect, AutoCreateUsers, LinkByEmail bool }` + `func (c Config) MethodEnabled(m string) bool`. Startup error when METHOD=oidc and OIDC isn't configured, or METHODS lacks METHOD.

### 12.2 Users

`users.auth_provider` ∈ `plex|local|oidc` (store constants `ProviderPlex/Local/OIDC`); `plex_id` and `oidc_subject` are nullable unique; local users have `password_hash` and a case-insensitively unique username. Passwords: PBKDF2-HMAC-SHA256 (stdlib `crypto/pbkdf2`), 600 000 iterations, 16-byte salt, encoded `pbkdf2-sha256$<iter>$<b64 salt>$<b64 key>`, constant-time compare; minimum length 8, maximum 256. `UserDTO.authProvider` exposes the provider. The first user ever created by any method becomes the owner with PermAdmin.

### 12.3 Flows

- **Status**: `GET /status` adds `auth: {method, methods, oidcProviderName, oidcAutoRedirect, setupRequired}`; `setupRequired` = no users exist AND METHOD = `local`.
- **Onboarding (local)**: SPA shows `/setup` while `setupRequired`; `POST /auth/setup {username, email?, password}` creates the owner (only while no users exist and `local` is enabled, else 403; concurrent calls: exactly one wins, others 409) → `UserDTO` + session cookie.
- **Plex / OIDC default**: no onboarding; the first successful sign-in becomes the owner ("waiting for the administrator to sign in" message on the login page when `initialized=false`).
- **Local login**: `POST /auth/local {username, password}` → `UserDTO` + cookie; 401 "Invalid username or password" (same for unknown user, wrong password, non-local user); 5 failures per username+IP in 15 min → 429 with Retry-After. 404 when `local` is disabled.
- **OIDC**: `GET /auth/oidc/login?next=/path` → 302 to the IdP authorization endpoint (discovery `<issuer>/.well-known/openid-configuration`, cached 1 h) with `state`, `nonce`, PKCE S256; state/nonce/verifier/next kept server-side (bounded map ≤ 1000, 10 min) keyed by state and bound to an HttpOnly SameSite=Lax cookie `bookarr_oidc`. `GET /auth/oidc/callback?code&state` → code exchange (client_secret_post, falling back to basic when the provider requires it) → ID token signature verified against JWKS (RS256/RS384/RS512/ES256/ES384/PS256, keys cached, refetch on unknown kid) and claims checked (iss, aud contains client id, azp, exp/iat with 2 min skew, nonce) → user mapping (subject `<issuer>|<sub>` → link by email if enabled → auto-create if enabled, username from `preferred_username`/`name`/`email`, avatar from `picture`) → group checks → session cookie → 302 to `next` (relative paths only). Any failure → 302 `<urlBase>/login?error=<short message>`. 404 when `oidc` is disabled.
- **Plex**: existing endpoints; 404 when `plex` is disabled.
- **User management** (MANAGE_USERS): `POST /users {username, email?, password, permissions}` creates a local user (404 when local disabled); `PUT /users/{id}/password {password}` resets a local user's password (owner's only by the owner); `POST /auth/me/password {currentPassword, newPassword}` for the signed-in local user (other sessions of that user are revoked). Changing a password revokes the user's other sessions.

## 13. Usenet (SABnzbd)

- `downloadclient` kind `sabnzbd`: `Config` gains `APIKey`; `AddRequest` gains `NZB []byte` and `Name string` (job name, default release title); `func Protocol(kind string) string` returns `"torrent"` (transmission, qbittorrent) or `"usenet"` (sabnzbd); `func FetchNZB(ctx, hc, url) ([]byte, error)` (≤ 5 redirects, 20 MiB cap, must parse as NZB XML; errors show only the host).
- SABnzbd API `{scheme}://{host}:{port}{urlBase}/api?output=json&apikey=…`: test `mode=queue&limit=1` (error "API Key Incorrect" → "invalid SABnzbd API key") + `mode=version`; ensure category = `Label` (`bookarr`) exists via `mode=get_cats`, creating it with `mode=set_config&section=categories&keyword=<label>` when missing (warn and continue on failure); add via `mode=addfile` multipart (`name` file part, `cat`, `nzbname`, `priority=-100` default, `pp=3`), id = first `nzo_ids` entry; `Items` = `mode=queue` slots + `mode=history` slots with `category=<label>` (limit 200); `Lookup(id)` searches both without category filter; `Remove(id, deleteData)` deletes from queue or history (`del_files=1` when deleteData).
- Status mapping: queue `Queued/Grabbing/Fetching/Propagating` → queued, `Paused` → paused, `Downloading` → downloading (progress = percentage/100); history `Completed` → completed (`ContentPath` = `storage`, progress 1), `Failed` → error (`fail_message`), any post-processing state (`Extracting/Verifying/Repairing/Moving/Running/QuickCheck`) → downloading with progress 1 but not done.
- Acquisition: releases are sent to the enabled client of their protocol with the lowest priority value; a usenet release is rejected with "no usenet download client configured" only when no enabled sabnzbd client exists; seeders rules apply to torrents only. Usenet grab: `FetchNZB(release.DownloadURL)` then `Add{NZB, Name}`. Queue/import/remote-path mapping identical to torrents; `removeOnImport` on a usenet client removes the job from SABnzbd history after a successful import (SABnzbd keeps the completed files; clean them with SABnzbd's own settings or scripts).
- Prowlarr sync: `includeUsenet` defaults to `true`; usenet indexers are synced as `newznab` kind with base `{url}/{id}/`.
- Download client JSON gains `apiKey` (masked like `password`); kind validation accepts `sabnzbd`.

## 14. Series, collections and packs (migration 0003)

### 14.1 Metadata
- `Work.Series`/`SeriesPosition` stay the primary series; `Work.SeriesForeignID` identifies it: `hc:series:<id>` (Hardcover), `audible:series:<asin>` (Audible), else `name:<normalised series name>|<first-author surname>`.
- `metadata.Service.Series(ctx, foreignID string, languages []string) (*model.SeriesDetail, error)` returns the series' works ordered by numeric position (non-numeric last, then title), deduplicated, language-filtered, `ErrNotFound` when unknown. Hardcover series query when available; Audible series (product relationships) for `audible:series:`; `name:` falls back to searching by series name + author across providers and keeping works whose series name matches.
- Collections: a work is a collection (omnibus/box set) when its title splits on ` / `, `; `, ` & ` into ≥ 2 parts that each match another work by the same author, or contains trilogy/box set/omnibus/collection/"books 1-3"/"complete series" wording and resolves to positions of a known series. `Get` fills `Work.Collection` (ordered `WorkRef`s with foreign ids of the parts). Search results are not enriched (too slow).

### 14.2 Library
- Tables `series`, `book_series` (0003). `library.AddBook`/`RefreshBook` upsert the series from `Work.SeriesForeignID`/`Series` and link the book with its position. Collections are never added to the library themselves; their parts are.
- `BookDTO` (via `Work`) exposes `seriesForeignId` and `collection`.

### 14.3 HTTP
| Method & path | Auth | Body → Response |
|---|---|---|
| GET /series/{foreignId} | U | → `SeriesDTO` (live metadata merged with library state; `id` set when known locally) |
| GET /library/series?take=&skip= | U (non-managers: series with an available book) | → `Page<SeriesDTO>` (books trimmed to library books) |
| POST /requests/batch | REQUEST | `{foreignIds: [], mediaTypes: [], kindle?: bool}` → `RequestDTO[]` (skips media already available/requested instead of 409; used by "Request series" and collection pages) |
| GET /library/series/{id}/media/{mediaType}/releases | MANAGE_LIBRARY | → `ReleaseDTO[]` with `isPack` + `books` (series/pack search); `?stream=1` as for a book |
| POST /library/series/{id}/media/{mediaType}/search | MANAGE_LIBRARY | → 202 (automatic series search) |
| POST /library/series/{id}/media/{mediaType}/grab | MANAGE_LIBRARY | `{guid, indexerId}` → `DownloadDTO` |
| GET /queue/{id}/files | MANAGE_LIBRARY | → `ImportReview` (§14.5) |
| POST /queue/{id}/import/preview | MANAGE_LIBRARY | `{assignments}` → `{items: [{path, destination, conflict?}], errors: []}` |
| POST /queue/{id}/import | MANAGE_LIBRARY | `{assignments: [{path, mediaType, mediaId? \| foreignId?}]}` → 204; unassigned files are left untouched |

### 14.4 Packs (acquisition)
- `parser.ParsePack(title) Pack{IsPack bool; Complete bool; From, To int; Titles []string}`: detects trilogy/box set/omnibus/collection/complete series, `Books 1-3`/`#1-3`/`1-3` ranges, and multiple titles joined by `,` `&` `+` `/` ` and `.
- `acquisition.SearchSeries(ctx, seriesID, mediaType) ([]model.ReleaseDTO, error)`: queries indexers with series name + author (and each missing book title when few), evaluates each release against the series' library media of that type: a pack covers the books whose titles appear in the release title, or whose positions fall in its range, or all of them when `Complete`; single-book releases map to their book. A pack must cover ≥ 2 books with ≥ 1 of them missing to be accepted; the usual profile rules (format, language, size scaled by covered books) apply.
- `GrabSeriesCached` creates one `downloads` row (`media_id` = first covered media) plus `download_media` rows for every covered media, and sets each covered media to downloading.
- Import of a pack (`library.ImportPack(ctx, downloadID, localPath, mediaIDs)`): assign files to books by matching normalised book titles and position numbers against file and folder names (audiobooks: per-book folders or numbered files; ebooks: one file per format per book); assigned books are imported exactly like single downloads; when any covered book gets no file the download becomes `importBlocked` with "Some books could not be matched — use Manual import" and the UI offers `GET/POST /queue/{id}/files|import`.
- `SearchMissing`: for series with ≥ 2 missing monitored media of one type, run the series search first and grab the best accepted pack; remaining missing books fall back to per-book search.

## 15. Caching

- **Images**: `GET /api/v1/img?u=<absolute https URL>` (RequireUser; cookies are sent with `<img>`) proxies and caches third-party images. Host allowlist: `covers.openlibrary.org`, `books.google.com`, `books.googleusercontent.com`, `assets.hardcover.app`, `m.media-amazon.com`, `images-na.ssl-images-amazon.com`, `plex.tv`, `*.plex.tv`, plus `BOOKARR__CACHE__IMAGEHOSTS` (comma list); others → 400. Only `image/*` responses ≤ 10 MiB are stored; bytes under `<configDir>/cache/images/<hash[:2]>/<hash>`; metadata in `image_cache`. Response: `Cache-Control: private, max-age=604800`, `ETag` = hash. TTL: 30 days for non-library images (refetched after); images referenced by library books (`books.cover_url`, audiobook cover) never expire and are never evicted. LRU eviction of other images by `accessed_at` when the total exceeds `BOOKARR__CACHE__IMAGEMAXMB` (default 512). Concurrent misses for one URL share one fetch. Upstream failure with a stale copy → serve stale. The SPA routes every external image through this endpoint (`imageSrc(url)` helper).
- **Metadata**: `metadata.Service` gets a persistent second-level cache (`metadata.Store` interface `{Get(ctx, key) ([]byte, bool); Set(ctx, key, value []byte, ttl time.Duration)}` implemented on `store.Store` over `metadata_cache`) behind the in-memory LRU. TTLs: work detail 7 d, series/author 7 d, search 6 h, subject 24 h, trending 1 h, Audible enrichment 7 d. A `cache` job (daily) deletes expired rows.
- **Library first**: `GET /book/{foreignId}` for a library book whose `refreshed_at` is younger than 7 days answers from the database immediately; older ones answer from the database and refresh in the background (`runBackground`). Non-library books use metadata (cached).

## 16. Kindle conversion queue, events and notifications

- **Queue**: `POST /library/{id}/media/ebook/convert` enqueues a `conversions` row (status queued, requested_by = caller; API-key system principal stores NULL) instead of starting immediately; 409 when a job for that media is queued/running or a compatible file exists. A single worker (`BOOKARR__CONVERSION__CONCURRENCY`, default 1, max 4) runs jobs FIFO; at startup `running` jobs return to `queued`. Progress is parsed from `ebook-convert` output lines starting with `NN%` (0..1). `KindleInfo` adds `conversionId`, `queuePosition` (1-based among queued), `progress`.
- **Requests with Kindle**: `POST /requests` and `/requests/batch` accept `kindle: true` (ebook media only; stored in `requests.kindle`). When an ebook import completes and the media has no Kindle USB format, every approved/available request with `kindle` for it causes one conversion to be queued (requested_by = the requester; deduplicated per media).
- `GET /conversions?status=&mine=1` (U: own jobs; MANAGE_LIBRARY: all) → `ConversionDTO[]` (active first, then last 50 finished). `DELETE /conversions/{id}` cancels a queued job (owner or MANAGE_LIBRARY) → 204; running jobs 409.
- **Events (SSE)**: `GET /api/v1/events` (RequireUser) is a `text/event-stream`; heartbeat comment every 25 s; `event:` = type, `data:` = JSON. Delivered to the affected user, plus to every MANAGE_LIBRARY user for `conversion.*` and `download.*`. Types: `conversion.queued|progress|completed|failed` (`ConversionDTO`; progress throttled to ≥ 1 % steps or 2 s), `notification` (`NotificationDTO`), `request.updated` (`RequestDTO`), `download.updated` (`{id, status, progress, mediaIds}`, managers; sent when a download is created, changes status, moves ≥ 1 % (at most every 2 s) or is removed with status `removed`). In-process hub `internal/events` (`Hub.Publish(Event)`, `Hub.Subscribe(userID, perms) (<-chan Event, cancel)`; bounded per-subscriber buffer 64, slow subscribers drop events, never block publishers).
- **Notifications**: table `notifications`; created (and pushed as `notification` events) for: conversion completed ("Kindle copy of <title> is ready", link to the book) / failed, request approved / declined (with reason) / available ("<title> is ready to download", one per media type) — to the requester. `GET /notifications?take=&skip=` → `Page<NotificationDTO>` + header/field `unread`; `GET /notifications/unread-count` → `{count}`; `POST /notifications/read` `{ids?: [], all?: bool}` → 204. Kept 90 days (cleanup in the `cache` job).

### 14.5 Pack import review (Hunger Games trilogy case)

A completed pack (or any blocked download) is reviewed file by file and split into the right library items:

- `ImportReview = {downloadId, title, seriesId?, mediaType, files: [ReviewFile], candidates: [Candidate]}`.
  - `ReviewFile = {path (relative to the download root), name, size, format, mediaType, group?: string (top-level folder for multi-file audiobooks — all files of a group go to one book), suggestion?: {key, confidence 0..1, reason}}`.
  - `Candidate = {key ("media:<id>" or "work:<foreignId>"), bookId?, mediaId?, foreignId, title, position?, inLibrary bool, coverUrl?}` — every book of the pack's series (library books first, then the series' other works from metadata), plus the books the download already covers.
- Suggestions: same matcher as automatic pack import (normalised titles, `Book N`/`#N`/leading numbers vs positions); confidence ≥ 0.8 is pre-selected in the UI, lower is shown as "suggested".
- `POST /queue/{id}/import/preview` resolves destinations with the media-management naming templates (`<root>/<folder template>/<file template>` incl. `{ - Part 00}` numbering inside a group) and flags conflicts (destination exists and belongs to another media, two groups → one book of the same format).
- `POST /queue/{id}/import`: a `foreignId` not yet in the library is added first (`library.AddBook`, that media type monitored, default profile/root folder, metadata from `metadata.Get`), then each book's assigned files are imported exactly like a normal download (hardlink/copy/move per import mode, renamed/moved into the expected structure, `media_files` rows, book metadata refreshed, `AfterImport` hooks → notifications / Kindle queue). The download becomes `imported` when every file group is assigned or explicitly skipped (`assignments` omit skipped paths; send `skip: [path]` to mark them), otherwise stays `importBlocked` with the remaining files listed.

## 17. Reading shelf (watchlist) and Bookarr Unbound (migration 0004)

- **Shelf** (`user_books`): per user and work (`book_foreign_id`), status `want` | `reading` | `finished`, optional `mediaType` (how they read it), `rating` 1–5, timestamps. Metadata (title, first author, cover, page count, audiobook duration, genres, series, published date) is snapshotted on every upsert from the library book when present, else `metadata.Get`; `book_id` links the library row when one exists (kept in sync by `library.AddBook`, which links existing shelf rows with the same foreign id / matched work).
  - Transitions: → `reading` sets `started_at` (if unset); → `finished` sets `finished_at` (now unless given; keeps `started_at`); → `want` clears both. Users may edit `startedAt`/`finishedAt` (past dates only, finished ≥ started).
- **Downloads log** (`download_events`): `GET /files/{id}/download` and `/library/{id}/media/{t}/download` record one row per successful request by a real user (not Range continuations: only when the request has no `Range` header or `Range: bytes=0-`).
- **HTTP** (all U, own data only):
  - `GET /me/shelf?status=want|reading|finished&sort=updated|added|title&take=&skip=` → `Page<ShelfItemDTO>`; `GET /me/shelf/counts` → `{want, reading, finished}`.
  - `PUT /me/shelf/{foreignId}` `{status, mediaType?, rating?, startedAt?, finishedAt?}` → `ShelfItemDTO`; `DELETE /me/shelf/{foreignId}` → 204.
  - `BookDTO.shelf` = the caller's `ShelfEntry` (batched in `bookDTOs`/`libraryDTOs`, one query per batch).
  - `GET /me/unbound/{year}` → `UnboundDTO` (finished_at within the year in the server's time zone (`TZ`); requests/downloads/shelf adds by their timestamps); `GET /unbound/{year}` (MANAGE_USERS) → `ServerUnboundDTO` (aggregates only, no per-user names).
  - `GET /users/{id}/unbound/{year}` is NOT provided (privacy).
- **Notifications**: when a media becomes available, users with that work on their shelf as `want`/`reading` who did not request it get `watchlist.available` ("<Title> from your watchlist is now available", link to the book) — sent from `library.AfterImport`.
- **UI**: bookmark toggle on book cards and the book page ("Want to read"), status menu (Want to read / Reading / Finished + 1–5 stars + dates) on the book page; sidebar "Watchlist" page with tabs Want to read / Reading / Finished and counts; "Unbound" page `/unbound/:year` (story-style full-screen cards: total books, pages, hours listened, top authors/genres/series, monthly bar chart, first/last/longest/favourite books, percentile) linked from the Watchlist page always and promoted by a dismissible banner on Discover from 1 December to 15 January (for the year just ending); managers also see a "Server Unbound" view.

## 18. Release 0.3 additions

Each subsection names its owner slice. Workers may add detail only inside their own subsection.

### 18.1 Shell, About, version and badges (slice Shell)
- **Sidebar**: main nav at the top; the admin group (Activity, Users, Settings) is pinned to the bottom of the sidebar (above the version block), not scrolled away. Version block at the very bottom, Seerr style: `Bookarr v0.3.0` plus a status line — "Up to date" (green dot), "Update available" (amber, links to the release), "Development build" (`dev`), or nothing when the update check is off. Managers (MANAGE_SETTINGS) see the status line and it links to `/settings/about`; other users see only the version.
- **Build info**: `main.version` + new `main.commit` (`-X main.commit=<short sha>`; Makefile, Dockerfile `ARG COMMIT`, bake/workflows pass `github.sha`), `buildinfo` passed to `api.Deps`.
- `GET /status` adds `commit`.
- `GET /settings/about` (MANAGE_SETTINGS) → `{version, commit, goVersion, os, arch, startedAt, uptimeSeconds, configDir, databaseSizeBytes, timeZone, calibreVersion, authMethods, update: UpdateInfo}`.
- `GET /status/update` (MANAGE_SETTINGS) → `UpdateInfo {enabled, current, latest, updateAvailable, releaseUrl, releaseNotes (markdown, ≤ 20 KB), publishedAt, checkedAt, error?}`; GitHub `GET https://api.github.com/repos/notnedm/bookarr/releases/latest`, cached in memory 6 h (errors cached 30 min), semver compare (`dev` builds never "available"). `BOOKARR__APP__UPDATECHECK` (default `true`) disables all outbound checks.
- Settings tab **About** (`/settings/about`, last tab): version + update card (release notes rendered as plain text/markdown-lite), system table, links (GitHub, Documentation `https://notnedm.github.io/bookarr/docs/`, Releases, Report an issue).
- **Badges** `GET /badges` (U) → `{requests: {needsAction}, activity: {needsAction, importBlocked, failed, unmatched}}`; fields the caller lacks permission for are 0. `requests.needsAction` = pending requests (MANAGE_REQUESTS) + failed requests (MANAGE_REQUESTS). `activity.importBlocked` = downloads in `importBlocked`; `failed` = downloads in `failed`/client error not yet retried or removed; `unmatched` = folders listed by `/library/import/unmapped` (computed by a cached scan: refreshed by the library scan job, after imports and on `GET /library/import/unmapped`; never scanned on `/badges`). Polled every 30 s and refreshed on `download.updated`/`request.updated` SSE events. Sidebar shows a red/amber count badge on Requests and Activity; Activity tabs show their own counts (Queue: importBlocked+failed, Library Import: unmatched).
- **Requests page**: managers default to "Needs action" first: a "Needs action" section (pending, then failed, oldest first) above "Everything else" (newest first). `GET /requests?filter=needs-action` returns exactly the needs-action set; the existing filters stay.
- **API key** on Settings → General: masked (`••••••••`) with Reveal/Hide, Copy and Regenerate buttons; the plain key is fetched only on Reveal/Copy (`GET /settings/general/api-key` ADMIN → `{apiKey}`); `GET /settings/general` returns it masked.

### 18.2 Notification agents (slice Notify)
- Package `internal/notify`: `Service.Send(ctx, Event)`; agents email (SMTP), webhook, ntfy. Delivery is async (bounded queue 256, 2 workers, 15 s timeout per send, one retry after 30 s, failures logged with the agent name and never the secret).
- Event types (stable strings): `request.pending` (new request awaiting approval), `request.approved`, `request.declined`, `media.available`, `download.failed`, `import.blocked`, `conversion.completed`, `conversion.failed`, `watchlist.available`, `test`. `Event{Type, Title, Message, URL (absolute when general.applicationUrl set), Book *{foreignId, title, authors, coverUrl, mediaType}, User *{id, username, email} (the subject user), Audience: user|managers, Time}`.
- Emitted where in-app notifications are created today (§16/§17) plus `request.pending` (on create when not auto-approved), `download.failed`, `import.blocked`, sent to managers.
- Settings section `notifications` (flat so §10.2 env overrides work, e.g. `BOOKARR__NOTIFICATIONS__SMTPPASSWORD`):
  `{ emailEnabled:false, emailEvents:[...], smtpHost:"", smtpPort:587, smtpSecurity:"starttls"|"tls"|"none", smtpUsername:"", smtpPassword:"", emailFrom:"", emailFromName:"Bookarr", emailToManagers:true, emailToUsers:true, emailExtraRecipients:[],
     webhookEnabled:false, webhookUrl:"", webhookEvents:[...], webhookAuthHeader:"", webhookTemplate:"" (empty = default JSON),
     ntfyEnabled:false, ntfyUrl:"https://ntfy.sh", ntfyTopic:"", ntfyToken:"", ntfyEvents:[...], ntfyPriority:3 }`. Secrets masked like §6.
- Email: user-audience events go to the subject user's email when `emailToUsers`; manager-audience events go to users holding MANAGE_REQUESTS (request.*) or MANAGE_LIBRARY (download/import/conversion) with an email when `emailToManagers`, plus `emailExtraRecipients`. Multipart text + simple HTML (cover image link, button). net/smtp; `tls` = implicit TLS (465), `starttls` requires STARTTLS.
- Webhook: `POST webhookUrl` JSON `{event, title, message, url, book, user, timestamp}` (`Authorization` = `webhookAuthHeader` when set). `webhookTemplate` (optional) is a Go `text/template` over the same object producing the body (JSON content type); invalid templates are rejected on save.
- ntfy: `POST {ntfyUrl}/{topic}` with body = message and headers `Title`, `Priority`, `Tags` (by type, e.g. `books`, `warning`), `Click` (url when set), `Authorization: Bearer <token>` when set.
- HTTP: `GET/PUT /settings/notifications` (MANAGE_SETTINGS, section + `envManaged`), `POST /settings/notifications/test` `{agent: "email"|"webhook"|"ntfy", settings}` (masked secrets → stored) → 204 or 400 `{error}`; sends a `test` event to that agent only (email test goes to the caller's email, else first extra recipient).
- UI: Settings tab **Notifications** (`/settings/notifications`) with three cards (Email, Webhook, ntfy): enable toggle, event checkboxes, fields, Test button, env hints.
- Implementation: user-audience events are sent once per subject user (webhook and ntfy included); `request.*`/`media.available`/`watchlist.available`/`conversion.*` mirror the in-app notification of that user. Mail to several recipients is one transaction addressed to `undisclosed-recipients`. With `smtpSecurity: none`, AUTH PLAIN is sent unencrypted. Webhook and ntfy do not follow redirects. Templates have the fields `.Event .Title .Message .URL .Book .User .Timestamp` and a `json` function. Only a failed first delivery is retried.

### 18.3 NZBGet and manual downloads (slice Acquire)
- `downloadclient` kind `nzbget` (usenet): JSON-RPC `POST {scheme}://{host}:{port}{urlBase}/jsonrpc` with basic auth (`username`/`password`), default port 6789. Test = `version` (401 → "invalid NZBGet username or password"); warn in Test result if category `label` is not defined in NZBGet `config` (Category*.Name). Add = `append(NZBFilename, base64 content, Category=label, Priority=0, AddToTop=false, AddPaused=false, DupeKey="", DupeScore=0, DupeMode="SCORE", PPParameters=[])`, id = returned NZBID (> 0, else error). Items = `listgroups` + `history(false)` filtered by Category. Status mapping like §13 (`QUEUED/PAUSED/DOWNLOADING/FETCHING/PP_*/SUCCESS/FAILURE/DELETED/WARNING`). Remove = `editqueue("GroupFinalDelete"| "HistoryFinalDelete"/"HistoryDelete", "", [id])`. `Protocol("nzbget") = "usenet"`. Env kind `nzbget` (§10.3), UI form, Prowlarr `includeUsenet` wording "needs a usenet client".
- **Manual download**: `POST /library/{id}/media/{mediaType}/manual` (MANAGE_LIBRARY), multipart or JSON: `{magnet}` | `{url}` (http(s) link to a .torrent/.nzb or magnet) | file part `file` (`.torrent` ≤ 5 MiB or `.nzb` ≤ 20 MiB); optional `clientId`, `title`. Protocol detected from input; sent to the chosen (or lowest-priority enabled) client of that protocol with the usual label/category; creates a `downloads` row (`source = 'manual'`, indexer empty, title = magnet `dn` / torrent info name / NZB file name / given title), history `grabbed` with `{source:"manual"}`, media → downloading; then queue/import exactly like a grab (packs → §14.5 review). 400 for bad input, 409 when no enabled client of that protocol. Series variant `POST /library/series/{id}/media/{mediaType}/manual` covers all the series' missing media of that type (pack semantics).
- UI: "Add download" button on the media's Manage card and the series Manage card → modal: Magnet/URL field, or drop a .torrent/.nzb file; client select (filtered by protocol); title (optional).
- Details: the NZBGet missing-category warning is returned as the Test error (400). History `WARNING/SCRIPT|HEALTH` counts as completed; other `WARNING`, `FAILURE` and `DELETED` states are errors. A given `title` overrides the name found in the input; the book or series name is the fallback. The client select is shown to MANAGE_SETTINGS users only (others get the preferred client). The series variant answers 409 when no book is missing. Migration `0008_download_source.sql` adds `downloads.source`.

### 18.4 Series exclusions, Kindle chip and ebook preview (slice Book)
- **Series exclusions**: migration `0006_series_exclusions.sql`: `book_series.excluded INTEGER NOT NULL DEFAULT 0` plus `series_exclusions(series_id, foreign_id, PRIMARY KEY(series_id, foreign_id))` for works not in the library. `SeriesDTO.books[].excluded`. `PUT /series/{foreignId}/exclusions` (MANAGE_LIBRARY) `{foreignIds: [], excluded: bool}` → `SeriesDTO` (creates the `series` row from metadata when it is not in the library yet). Excluded works are skipped by series requests, series search/pack evaluation ("covers" ignores them; a pack containing them is still accepted), SearchMissing, and the series progress counts ("4/6" counts non-excluded). Request series modal lists every book with a checkbox: default checked = integer positions ≥ 1 that are not excluded/available/requested; non-integer or missing positions (novellas, prequels like "Harry Potter: The Prequel") default unchecked; available/requested rows are disabled with their status. Managers get "Remember exclusions for this series" (checked) which saves unchecked rows as exclusions; Series page shows excluded books dimmed with an "Excluded" chip and an Include/Exclude toggle for managers.
- **Kindle chip**: in the ebook file list, the best Kindle USB file (first match in `azw3, azw, mobi, kfx, prc, pdf, txt` order) gets a chip "Best for Kindle" with tooltip "Copy this file to your Kindle's documents folder over USB". The "Kindle USB ready" chip is removed; the convert button logic is unchanged.
- **Ebook preview** (DOWNLOAD): `POST /files/{id}/preview` → `{token, kind: "epub"|"pdf", title, spine?: [{href, title}], toc?: [{href, title, level}]}` (415 for other formats). Token: HMAC-SHA256 over `fileID|userID|expiry` with a per-process random key, 1 h expiry, url-safe. `GET /preview/{token}/res/{path...}` (no cookie needed; token authorises) serves a zip entry of the EPUB (path normalised, no `..`, must exist in the archive; content type by extension; XHTML/HTML/SVG served with `Content-Security-Policy: default-src 'none'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; font-src 'self' data:; sandbox` and `X-Content-Type-Options: nosniff`); `GET /preview/{token}/pdf` streams the PDF inline (Range supported) with the same CSP minus `sandbox`. Archive opened per request with `zip.OpenReader` (no full read); entries > 50 MiB refused.
- UI: "Preview" icon button on EPUB/PDF rows (and on AZW3/MOBI rows when an EPUB of the same media exists, previewing that EPUB) → full-screen modal: EPUB = chapter iframe (`sandbox=""`) with Prev/Next and a TOC select, PDF = iframe of the pdf URL; Download button in the modal header.

### 18.5 Unbound (renamed Wrapped) and Goodreads/StoryGraph import (slice Unbound)
- Rename everywhere user-visible and in code: "Wrapped" → "Unbound" ("Your 2026 Unbound", "Server Unbound"). Routes `/unbound/:year`; API `GET /me/unbound/{year}`, `GET /unbound/{year}` (MANAGE_USERS); DTOs `UnboundDTO`, `ServerUnboundDTO`. Old `/wrapped` routes are removed (no redirects). DB table names stay.
- `GET /me/unbound` → `{years: [2026, 2025]}` = years (descending) in which the caller has data: ≥ 1 finished shelf book, request, or download. The Discover banner, the Watchlist page link and year navigation only show years from that list; `/unbound/:year` for a year without data shows an empty state with a link back. Banner window unchanged (1 Dec–15 Jan).
- **Imports**: Goodreads has no public API (closed 2020), so Bookarr imports the CSV exports of Goodreads ("Export Library") and StoryGraph. `POST /me/shelf/import` (U, multipart `file` ≤ 10 MiB, `source` auto-detected from headers) → 202 `{importId}`; runs in the background (one per user at a time); progress `shelf.import.progress` SSE `{importId, done, total}` and completion `shelf.import.completed` `{importId, added, updated, unmatched, skipped}`; `GET /me/shelf/imports/{id}` → same summary + `unmatchedRows: [{title, author, isbn}]` (≤ 500).
  - Mapping: Goodreads `Exclusive Shelf` read → finished (`Date Read`, else `Date Added`), currently-reading → reading, to-read → want; `My Rating` 1–5 (0 = none); StoryGraph `Read Status` read/currently-reading/to-read, `Star Rating` rounded, `Last Date Read`, `Format` audio → audiobook else ebook.
  - Matching: ISBN13 → ISBN → title+author via `metadata` (cached; at most 2 lookups/s); unmatched rows are still stored with `book_foreign_id = "import:<source>:<source book id>"` and the CSV's title/author/pages snapshot so they count in Unbound (no book link in the UI). Existing shelf entries are updated only when the import has a later status date; ratings are filled when empty.
  - UI: Watchlist page "Import" button → modal (file drop, short instructions with links to Goodreads export and StoryGraph export pages), progress bar, summary with unmatched list. Unbound shows imported books like others.
  - Details: `GET /me/shelf/imports/latest` returns the caller's most recent import; the summary also has `source`, `status` (running|completed|failed), `done`, `total`, `error?`. Summaries live in memory (one per user, lost on restart). Each row counts once in added/updated/unmatched/skipped (unchanged rows, unsupported shelves and rows whose metadata lookup failed are skipped; importing again retries them). A Goodreads `Binding` containing "audi" sets audiobook. An `import:` entry that a later import can match moves to the matched work. `metadata.Service.Find` does the verified ISBN or title+author lookup. The modal polls the summary every second while running.

### 18.6 Demo and screenshots (slice Demo)
- `metadata.Config` gains optional endpoint overrides `openLibraryUrl`, `openLibraryCoversUrl`, `googleBooksUrl`, `hardcoverUrl`, `audibleUrl` (empty = public defaults; settable via `BOOKARR__METADATA__*`), and the image cache allowlist accepts the overridden hosts. An override replaces the whole base (`audibleUrl` replaces the regional host; `hardcoverUrl` is the GraphQL endpoint). Images from an override's own origin are proxied whatever its scheme, port or address (the public-address check is skipped for that host and port only); other hosts cannot redirect to it.
- `tools/demo` (separate `main` package, not shipped): fake OpenLibrary (search, works, editions, authors, subjects, trending, covers) over a fixed catalogue of public-domain books with public-domain covers (Project Gutenberg / Wikimedia scans, downloaded once into `tools/demo/covers/`, sources listed in `tools/demo/covers/SOURCES.md`), fake Prowlarr, Transmission, SABnzbd; `make demo` starts fakes + a Bookarr with a temp config dir and seeds users, library files (tiny generated EPUB/M4B), requests (pending/approved/failed), shelf + finished books for Unbound, notifications, an import-blocked pack. Screenshot list and viewport live in `tools/demo/README.md`.

## 19. Release 0.4 additions

Each subsection names its owner slice. Workers may add detail only inside their own subsection. Migrations: `0009_last_login.sql` (Accounts), `0010_listening.sql` (Listen).

### 19.1 Book identity (slice Identity)
Bug: `hc:58025` (The Battle of the Labyrinth) resolves to canonical `ol:OL492640W`; re-resolving that id enriches it with the graphic novel `hc:692228` (Open Library lumps graphic-novel editions into the prose work, and the first English ISBN wins), so Add/Request store the wrong book. Same cause gives Sea of Monsters 128 pages and an omnibus subtitle on The Lightning Thief.
- **Format markers**: `formatOf(title, subtitle, series) → "" | "graphic" | "omnibus"` (normalised text contains graphic novel(s), comic(s), manga, illustrated edition → graphic; box set, boxed set, omnibus, collection, "books N-M", "/"-separated title lists, trilogy/quartet box → omnibus). Two records with different markers are never the same book: `sameBook`, `findMatch`, the merger and `store.MatchWork` all reject them, ISBN sharing included.
- **Open Library editions**: editions whose title/subtitle/physical format carry a marker the work title lacks are excluded from the representative edition and from the work's ISBN list.
- **Title cleanup** (merged work): a title that equals or is a word-prefix of the series name, with a subtitle, becomes the subtitle ("Percy Jackson" / "Sea of Monsters" in series "Percy Jackson and the Olympians" → "Sea of Monsters"); a subtitle equal to or contained in the title is dropped; subtitles like "Book Three"/"Book 3" are dropped.
- **Pins**: `model.ProviderIDs {openLibraryId, hardcoverId, googleId, asin}`. `metadata.Service.GetPinned(ctx, foreignID, pins)` fetches a pinned provider's record directly (no search) and never replaces it with a search match; `Get` = `GetPinned` with no pins. `POST /library` and `POST /requests` accept optional `providerIds` (the ids of the record the user is looking at, from `BookDTO`); `POST /requests/batch` takes `providerIds: {<foreignId>: ProviderIDs}`; the UI sends them. `RefreshBook` pins the book's stored provider ids. A pinned record whose format marker differs from the primary is ignored (search instead), so Refresh repairs rows that stored a graphic-novel id. Records with the same foreign id always match.
- **Store matching**: `MatchWork` never matches two records whose ids of the same provider (open library, hardcover, google, asin) are both set and differ, and its title fallback also requires equal format markers.
- Existing bad rows are repaired by Refresh + Rename (§19.2).

### 19.2 Rename files (slice Rename)
- `GET /library/{id}/rename` (MANAGE_LIBRARY) → `{files: [{fileId, mediaType, from, to}]}` (paths relative to the root folder; only files whose naming-template path differs). `POST /library/{id}/rename` → moves them (same filesystem rename, folder created, emptied old folders removed up to the root folder, DB paths and media path updated, history event `renamed`), returns the same list of what moved; 409 while a download/import/conversion of that book is active.
- UI: Manage panel "Rename files" button → modal listing from → to with Rename/Cancel; disabled with "Nothing to rename" when empty. ManageBook's Add call sends `providerIds` (§19.1).

### 19.3 Accounts and toasts (slice Accounts)
- Migration `0009_last_login.sql`: `users.last_login_at TEXT`, `users.last_seen_at TEXT` (NULL = never). Every successful sign-in (local, Plex, OIDC) sets `last_login_at`; authenticated requests set `last_seen_at` at most every 5 minutes per user (in-memory throttle). `UserDTO.lastLoginAt?`, `lastSeenAt?`.
- Users page: "Last sign-in" column (relative time, absolute in title, "Never"), sortable; user page shows both.
- Toasts: stacked Sonner-style in one corner: newest in front, older ones scaled/offset behind (max 3 visible, rest queued), the stack expands on hover/focus; dismiss and auto-dismiss unchanged; one toast height on mobile.

### 19.4 Discover: comics, tags and series (slice Discover)
- **Comics** section on Discover: a "Comics & graphic novels" slider plus chips (Graphic novels, Manga, Superheroes, DC, Marvel) linking to `/discover/comics?tab=…`; data from Open Library subjects/search (publisher search for DC/Marvel), language-filtered like other rows. New metadata functions go in a new file `internal/metadata/discover.go` only.
- **Tags**: genre chips on the book page link to `/discover/subject/<slug>` (existing subject browse), slug normalised the Open Library way.
- **Series** section: "Series to get lost in" slider of curated long-form series (Percy Jackson & the Olympians, The Hunger Games, Harry Potter, His Dark Materials, The Chronicles of Narnia, The Lord of the Rings, Discworld, The Wheel of Time, The Stormlight Archive, Mistborn, Dune, Throne of Glass, A Song of Ice and Fire, Earthsea …) plus author collections (Jane Austen, Agatha Christie's Poirot …). `GET /discover/series` (U) → `{results: [{kind: "series"|"author", foreignId, name, authors, coverUrl, bookCount}]}`, resolved via `metadata.Series`/`Author`, cached 24 h, entries that fail to resolve are skipped. "See all" → `/discover/series`.

### 19.5 Reader formatting (slice Reader)
- EPUB preview: settings popover in the modal header: text size (75–200 %), line spacing, font (original/serif/sans), theme (system — the default, light or dark by `prefers-color-scheme` — /light/sepia/dark), width (narrow/wide/full), margins. Persisted in `localStorage` key `bookarr.reader.v2` (v1 values carry over except the theme, which v1 stored as "light" for everyone). Applied server-side: `GET /preview/{token}/res/{path}` accepts `?rs=<compact settings>` and injects a `<style>` into XHTML/HTML responses only (validated whitelist values; CSP already allows inline style). The iframe keeps `sandbox=""`. PDF: fit-to-width / fit-page via the viewer URL fragment; theme dark tints the modal chrome.

### 19.6 Audiobook player and PWA (slice Listen)
- Package `internal/audio`: chapters from M4B/MP4 (Nero `chpl` and QuickTime chapter text track), MP3 (ID3v2 `CHAP`/`CTOC`), else one chapter per file; durations from container headers; results cached per file (path+size+mtime).
- Migration `0010_listening.sql`: `listening_progress(user_id, media_id, position_seconds REAL, finished INTEGER, updated_at, PRIMARY KEY(user_id, media_id))`.
- API (DOWNLOAD): `GET /listen/{mediaId}` → `{mediaId, bookId, foreignId, title, authors, narrators, coverUrl, durationSeconds, tracks: [{index, fileId, name, mime, durationSeconds, offsetSeconds}], chapters: [{title, startSeconds, endSeconds}], progress?: {positionSeconds, finished, updatedAt}}`; `GET /listen/{mediaId}/tracks/{index}` streams inline with Range (`http.ServeContent`, no download history row); `PUT /listen/{mediaId}/progress` `{positionSeconds, finished}` (last write wins by `updatedAt`); `GET /me/listening` → in-progress list for a "Continue listening" entry point.
- UI: "Listen" button on the audiobook panel → `/listen/:mediaId` full player (cover, chapter list, scrubber, ±30 s, prev/next chapter, speed 0.75–2×, sleep timer 15/30/45/60 min/end of chapter with fade-out) and a persistent mini player in the layout while audio plays; Media Session API for lock-screen controls; progress saved every 15 s, on pause and on page hide.
- **PWA**: web app manifest + service worker (Workbox via `vite-plugin-pwa`, injectManifest) — app shell precache, network-first API; "Save for offline" on the player downloads all tracks into Cache Storage with progress, serves cached tracks with Range support, requests `navigator.storage.persist()`, lists saved audiobooks with sizes and a remove button; progress writes made offline are queued and replayed. Works under a URL base (scope/start_url relative).
- Detail: tracks also carry `size` (bytes); `PUT …/progress` accepts an optional `updatedAt` (when the position was reached, used by offline replay; future times count as now) and answers with the stored progress, which is newer than the request when the write was stale.

## 20. Release 0.5 additions

Each subsection names its owner slice; workers add detail only inside their own subsection. Pre-wired by the orchestrator (do not re-add): `internal/api/curate.go` (`surface`, `browseSurface`, `curate`), calls to `curate` in `handlers_discover.go` (search → `surfaceSearch` with the query, author works → `surfaceSearch`, trending/subject/comics → `browseSurface(r)`, recently-added → `browseSurface(r)` without omnibus filtering), `?home=1` on the Discover home rows (Recently Added, Trending, genre rows, comics slider), route registration in `routes.go` (`registerUploadRoutes`, `registerHiddenRoutes`, `registerHistoryActionRoutes`), model/TS fields `Work.sensitive`, `BookDTO.hidden`, `DownloadDTO.infoUrl`, event badges `uploaded` and `blocklisted`, and in `ManageBook.tsx` the `<UploadFilesButton bookId type />` and `<HistorySource item />` slots. Migrations: `0011_hidden_books.sql` (Sensitive), `0012_download_info_url.sql` (Grabbed).

### 20.1 Audiobook chapters (slice Chapters)
Bug (real data: *Sunrise on the Reaping*, 34 files `01. Opening Credits.m4a` … `34. End Credits.m4a`, one chapter each): every split file still carries chapter markers spilling over its boundaries, so the player lists "Opening Credits 0:48, Epigraph 0:00, Opening Credits 0:00, Epigraph 1:30, Epigraph 0:00, Part I 0:04, 1 0:00, Part I 0:00, 1 43:06, 2 24:35, 3 0:00, 3 23:51 …".
- Per file (`internal/audio`): one chapter source, the best single chapter track or `chpl`, never a union of several tracks; `tidy` drops chapters shorter than 1 s (ends recomputed) but keeps at least one when the file had any.
- Book timeline (`listenTimeline` in `handlers_listen.go`): after concatenating tracks, drop chapters shorter than 1 s and merge consecutive chapters whose normalised titles are equal (keeping the first start, ends recomputed), across track boundaries too. A track whose own chapters all vanish contributes one chapter named from its file (leading track number and punctuation stripped: `03. Part I. 'The Birthday'.m4a` → "Part I. 'The Birthday'").
- Tests: the layout above collapses to Opening Credits, Epigraph, Part I, 1, 2, 3 …; a short real chapter (4 s "Part I") survives; a single-file M4B with clean chapters is unchanged.

### 20.2 Series consolidation and multi-book records (slice Series)
Bug: the library lists "Percy Jackson & the Olympians" and "Percy Jackson and the Olympians" as two series, and omnibus records such as `hc:219252` ("The Lightning Thief / The Sea of Monsters / The Titan's Curse") clutter series, search and author lists.
- Real data: library series `name:percy jackson and the olympians|riordan` "Percy Jackson & the Olympians" (The Lightning Thief, #1) and `hc:series:5193` "Percy Jackson and the Olympians" (#2–#5) must become one series under `hc:series:5193`; `hc:series:164368` "Percy Jackson and the Olympians: The Senior Year Adventures" stays separate. `hc:219252` is title "The Lightning Thief", subtitle "Lighting Thief / Sea of Monsters / Titan's Curse", series position "1", empty `collection` — an omnibus by its subtitle.
- **Series identity**: series names compare by a key that maps `&`/`+` to "and", drops a leading article, punctuation and a trailing "series"/"saga"/"sequence", plus the first author's surname (`findSeries`). On startup an idempotent repair merges existing duplicates by that key: the best-ranked foreign id stays preferred (others become `series_aliases`), `book_series` links and series exclusions move over without duplicates, the empty row is deleted. Provider series pages (`/series/{foreignId}`) for an alias resolve to the merged series.
- **Omnibus records** (`metadata.IsOmnibus`: box set / boxed set / boxset, omnibus, trilogy or quartet box, "books N-M" ranges, " / "-separated title lists, or a non-empty `collection`; the bare word "collection" does not count, so single-volume story collections stay visible; `FormatOf`'s same-book rule is unchanged): `dropOmnibus(books, query)` in `curate_omnibus.go` removes them from search results unless the query itself asks for one (box set, boxed set, omnibus, collection, complete, trilogy, "books 1-3", or contains "/"), and from author works and discover rows. They are never series members: excluded from series book lists, series progress counts (library series list and series page), series requests and series searches. A library book that is an omnibus still appears in the library and on its own book page.
- Tests: `&`/"and" duplicates merge (links, aliases, exclusions); omnibus filtered by query rules; series counts ignore omnibus books.

### 20.3 Library import clean-up and uploads (slice Imports)
- **Delete folder**: `DELETE /api/v1/library/import/unmapped` `{path}` (MANAGE_LIBRARY) removes an unmapped folder (`os.RemoveAll`). Refused (400) unless `path` is exactly a folder the latest `Unmapped` listing reports (re-checked against a fresh listing, not trusted from the client): inside a root folder, not a root folder itself, holding no file tracked by any book. Answers `{deletedFiles, deletedBytes}`; refreshes the unmatched count. UI: Library Import rows get a "Delete folder" action with a confirm dialog naming the path, file count and size.
- **Upload** (MANAGE_LIBRARY): `POST /api/v1/library/upload` streaming multipart (`MultipartReader`, never `ParseMultipartForm`). Text fields first: `mediaType`, and either `bookId` (a library book) or `foreignId` (+ optional `providerIds` JSON), which adds the book to the library like `POST /library` does. Then one or more file parts; names reduced to safe base names (no path separators, no leading dots, unique within the upload). Allowed extensions: ebook `epub azw3 azw mobi pdf cbz cbr fb2 kepub txt`, audiobook `m4b m4a mp3 flac ogg opus aac wav` plus `jpg jpeg png cue nfo` alongside audio; anything else → 400 before writing it. Files stream to `<staging>/<random>/`, total limited by `BOOKARR__UPLOAD__MAXSIZEMB` (default `20480`; 413 past it); staging is `BOOKARR__UPLOAD__TEMPDIR` (default `<configdir>/uploads`, created 0750; put it on the media volume to make imports a rename). The staged folder imports into the media through the existing organise/import path (move mode regardless of the hardlink setting, copy+delete across filesystems, the data-directory check does not apply to the staging folder), history event `uploaded` (sourceTitle = file names, data `{files, size, user}`), notifications as for an import; the staging folder is always removed afterwards, and leftovers older than 24 h are cleaned at startup. Response: the updated `BookDTO`. 409 while a download/import/conversion for that media is active.
- UI: `UploadFilesButton` on each media card of ManageBook ("Upload files" → modal: drop zone + file picker (multiple; folder picking via `webkitdirectory` for audiobooks), file list with sizes, rejected extensions shown before sending, progress bar via `XMLHttpRequest.upload.onprogress`, cancel). Activity → Library Import gets an "Upload" button: same modal plus the existing book search picker and media type select, sending `foreignId` + `providerIds`.

### 20.4 Grab sources and blocklisting from history (slice Grabbed)
- Grabs persist where a release came from: migration `0012_download_info_url.sql` adds `downloads.info_url`; the `grabbed` history data gains `infoUrl`, `guid`, `indexer`, `indexerId`, `protocol`, `size`. `infoUrl` is the release's InfoURL, else its GUID when that is an `http(s)` URL; any URL carrying an API key (`apikey=`, `api_key=`, `/api?`, Prowlarr `/download` links) is never stored or shown — the download URL is never persisted. `DownloadDTO.infoUrl` is set for queue items. Migration 0012 also adds `blocklist.info_url` (blocklist entries answer `infoUrl`). `grabbed` data carries `downloadId` and leaves out `guid` when it is unsafe to show; `imported` data carries `fileIds`, plus `downloadId` for imports from a download (events from before 0.5 have none, so `removeFiles` deletes nothing for them). The history API sets `data.blocklisted: true` on `grabbed` events whose guid or title is blocklisted for that media; the UI then shows a disabled "Blocklisted" state. With `removeFiles`, a retry on an already blocklisted release still removes leftover files (200); 409 only when nothing is left to do.
- UI: `HistorySource` renders the source title as an external link (`target=_blank rel="noopener noreferrer"`) when `data.infoUrl` is set, and for `grabbed` events a "Blocklist" action (MANAGE_LIBRARY) with a confirm dialog. The History page uses `HistorySource` for its Source column and gets the same action; the Queue rows link their release title the same way; the Blocklist page shows the link when known.
- `POST /api/v1/history/{id}/blocklist` (MANAGE_LIBRARY) for a `grabbed` event: adds a blocklist entry for its media (guid, source title, indexer, reason "Blocklisted from history by <user>"), records history event `blocklisted`, answers the entry; 409 if that guid is already blocklisted for the media, 400 for other events. Body `{removeFiles?: bool, search?: bool}`: `removeFiles` deletes the media's files imported from that download (history `imported` events of the same download id, else none); `search` starts an automatic search afterwards.

### 20.5 Sensitive content and hidden books (slice Sensitive)
- **Sensitive**: `model.Work.Sensitive` is set by the metadata layer (new file `internal/metadata/sensitive.go`, applied where works are parsed, using the full subject list before it is cut to `maxGenres`) when the subjects or title match a curated list of hate-symbol topics (Holocaust, Nazis/Nazism, Hitler, swastika, concentration camps, neo-Nazism, Ku Klux Klan, white supremacy, genocide …) or the work is in a curated id/title list (Maus I/II, Mein Kampf, …). Library books compute it from their stored data the same way.
- **Setting**: `general.hideSensitive` (default `true`, so env override `BOOKARR__GENERAL__HIDESENSITIVE=false` disables it). When on, `surfaceHome` drops sensitive books unless an admin marked them allowed. Section, genre, comics and author pages and search keep them.
- **Hidden books**: migration `0011_hidden_books.sql`: `hidden_books(id, user_id NULL = everyone, scope TEXT 'hidden'|'sensitive'|'allowed', foreign_id, match_key, title, authors, cover_url, created_at)`, unique `(user_id, scope, foreign_id)`. `match_key` = normalised title + first author surname, so a book hidden under one provider id also hides its other records. `dropHidden(r, books, sf)`: on `surfaceHome` and `surfaceBrowse` removes books hidden by the user or by everyone (`hidden`); on `surfaceHome` also removes sensitive books (auto-detected or admin-marked `sensitive`) when the setting is on, unless admin-marked `allowed`. `surfaceSearch` removes nothing. Library and request pages are not filtered.
- API: `GET /api/v1/hidden` (U) → own list; `POST /api/v1/hidden` (U) `{foreignId, title, authors, coverUrl}` hides for me; `DELETE /api/v1/hidden/{id}` (own rows, or any with MANAGE_SETTINGS). With MANAGE_SETTINGS: `GET /api/v1/hidden/everyone`, `POST /api/v1/hidden/everyone` `{foreignId, …, scope: "hidden"|"sensitive"|"allowed"}`. `GET /book/{foreignId}` sets `BookDTO.hidden` ("me"/"everyone") and `sensitive` reflects admin marks. `GET /hidden` and `GET /hidden/everyone` take optional `?foreignId=&title=&author=` to find a hide made under another provider's record. Marking `sensitive` removes an `allowed` mark and the reverse. Library books are judged from their stored genres (first 10) and title; Hardcover single-book lookups carry no subjects, so they are judged by title.
- UI: book page menu: "Hide from Discover" / "Show on Discover" for everyone; admins also "Hide for everyone", "Mark sensitive" / "Not sensitive". Profile page "Hidden books" list with Unhide. Settings → General: "Hide sensitive content on Discover" toggle (env-locked hint when overridden) and an "Hidden for everyone" list with remove buttons.

### 20.6 Marketing, docs and guidance (slice Marketing)
- Screenshots and site/README copy reflect 0.5: listening, reader settings, comics/series discovery, uploads, hidden books; **no screenshot shows Unbound** (the banner, the watchlist card or the Unbound page) and Unbound is not in the hero or gallery — at most a one-line seasonal mention in the feature list.
- Unbound is seasonal in the app too: the Watchlist "Your {year} Unbound" card shows only in the banner's season (1 December – 15 January) and only when that year has data.
- FAQ "Where is my data?": says everything is hosted on your own drives — the database in `/config`, books in your library folders, nothing sent to a Bookarr service — plus what does leave the server (metadata lookups, update check).
- AGENTS.md gains a "Marketing" section: every `feat:` updates the README feature list, `site/index.html` feature tiles and the relevant `site/docs/` page in the same PR; UI changes regenerate the affected screenshots with the demo; screenshots and hero never feature seasonal/time-limited features (Unbound) or real user data.

## 21. Release 0.6 additions

Each subsection names its owner slice; workers add detail only inside their own subsection. Approach borrowed from abs-tract (an Audiobookshelf metadata provider): Goodreads via its retired XML API is baked in as an optional fallback provider so no second service is needed. Kindle store scraping is deliberately not adopted (needs browser impersonation; covers only).

### 21.1 Genres (slice Metadata)
- `cluster.work()` takes genres from the first member, in source order Hardcover, Goodreads, Google Books, Open Library, whose cleaned list is non-empty (Open Library subjects are the noisiest, so they are the last resort).
- `cleanGenres` applies to every provider's list: split Google's "A / B / C" categories into parts; drop `nyt:*`, `serie:*`/`series:*`, "Translations into …", "General", "Accessible book", "Protected DAISY", "In library", "Lending library", "Large type books", "OverDrive", "New York Times bestseller", "New York Times reviewed", anything mentioning "audiobook"; trim; de-duplicate case-insensitively; keep order; at most `maxGenres`.
- Sensitive detection keeps using the full raw subject list.

### 21.2 Goodreads fallback provider (slice Metadata)
- Config (`metadata.Config` and `store.MetadataSettings`, same field order so one converts to the other): `enableGoodreads` (default `false`), `goodreadsApiKey` (required; masked in settings responses like the Hardcover key), `goodreadsUrl` (endpoint override, default `https://www.goodreads.com`). Env: `BOOKARR__METADATA__ENABLEGOODREADS`, `BOOKARR__METADATA__GOODREADSAPIKEY`, `BOOKARR__METADATA__GOODREADSURL`. Enabled only when on and a key is set.
- Provider `goodreads`, id prefix `gr`, source `srcGoodreads` after `srcAudible` (lowest precedence). It is a **fallback**: never asked by `Search` (no search clusters, no `gr:` book pages; `GetPinned("gr:…")` is `ErrNotFound`), never the identity, no pins. It joins `GetPinned`'s enrichment like the other providers via `findMatch` (ISBN first, then title + author); `sameBook` rejects wrong records (Goodreads answers some unknown ISBNs with an unrelated book).
- Requests: `GET {base}/book/isbn/{isbn13}?key=`, `GET {base}/book/title.xml?key=&title=&author=` (text-only queries, as `Test` sends, use `title=`). XML (`encoding/xml`, exact paths under `GoodreadsResponse>book`; never descendant searches, the response embeds `similar_books`). 404 = no record: return no candidate (not an error) and remember the miss for a day so book pages do not re-ask. Goodreads requests are serialised to at most one per second. Responses echo the key: never log bodies; errors never contain the URL.
- Mapping: title from `work>original_title` when the edition's title contains it (otherwise a translated original such as "Alquimista" would never match), else the book title with its "(Series, #N)" suffix removed, split into title/subtitle at ": "; authors with an empty role (all when none have one); ISBN-13/10; `language_code` (ISO 639-2, e.g. `eng`) → ISO 639-1; original publication date from `work` (else the edition's); publisher; pages; rating = `ratings_sum / ratings_count` with the count; description from HTML to plain text without a leading "<i>… alternate cover …</i>" note; cover = `image_url` without size modifiers (`…/8130423._SX98_.jpg` → `…/8130423.jpg`), empty for `nophoto` images; genres from `popular_shelves` through an allow-list of genre shelves (fantasy, young-adult, science-fiction, mystery, thriller, romance, horror, historical-fiction, non-fiction, biography, memoir, classics, mythology, middle-grade, dystopia, graphic-novels, …; plurals folded, title-cased, ordered as Goodreads ranks them, at most 5: further down, readers' shelves drift); series = first `series_works>series_work` (`series>title`, `user_position`), no `SeriesForeignID`.
- Merge order: description and cover after every other provider; series after Hardcover and Audible, before Open Library and Google; genres per 21.1; other fields only fill gaps.
- `POST /settings/metadata/test {provider:"goodreads"}` reports a missing key like Hardcover does, and treats a 404 on its free-text search as a failure so a shut-down API does not pass.
- Hardcover's by-ID query also fetches genres (`cached_tags` Genre tags), so library books refreshed with a pinned Hardcover id get Hardcover genres.
- Fixtures (key redacted to `TESTKEY`): `internal/metadata/testdata/goodreads_title_labyrinth.xml` (Percy Jackson #4 and Camp Half-Blood Chronicles #4), `goodreads_title_alchemist.xml`, `goodreads_isbn_sunrise.xml` (series position 0.5), `goodreads_isbn_wrongbook.xml` (the answer to an unknown ISBN: "Visiting Egypt").

### 21.3 Settings UI and docs (slice MetadataUI)
- Settings → Metadata: a Goodreads row (toggle, API key, Test) with the description "Fallback for series and genres. Uses Goodreads' retired API, which can stop working at any time." Types in `web/src/api/types.ts`.
- Docs: the configuration table gets the three variables; the settings docs describe Goodreads as an optional fallback, the key requirement and the deprecation risk; README provider list and `site/index.html` mention Goodreads where providers are listed. No screenshots change.

## 22. Kobo sync (migration 0013)

A Kobo whose `api_endpoint` is `<base>/kobo/<token>` syncs the library with its own Sync button. Calibre is not involved. The Kobo Store is not forwarded, and reading progress is not synced.

- **Devices** (`kobo_devices`): `GET /api/v1/kobo/devices` (U) → own `KoboDevice[]`; `POST` (DOWNLOAD) `{name}` (1–64 characters, at most 20 devices; 400 for the API-key system principal) → 201 `KoboDeviceCreated`, whose `apiEndpoint` is shown once (only the token's SHA-256 is stored); `DELETE /api/v1/kobo/devices/{id}` → 204.
- **Base URL**: `general.applicationUrl`, else the address the browser used when the device was added. The device's `Host` header is not used.
- **Auth**: `/kobo/` sits outside `/api` and its middleware. The path token is the only credential (never the API key); every request also requires its user to hold DOWNLOAD. Tokens are redacted from logs; successful requests log at debug, failed ones at info.
- **Endpoints** under `/kobo/{token}`: `GET v1/initialization`, `POST v1/auth/{device,refresh}`, `GET v1/library/sync`, `GET v1/library/{uuid}/metadata`, `DELETE v1/library/{uuid}`, `GET download/{uuid}`, `GET images/{uuid}/…` (cover through the image cache, not resized). `v1/library/{uuid}/state` and every other path answer empty.
- **Initialization**: the store's full resource list (`internal/api/kobo_resources.json`, from Komga, MIT) with `library_sync` and the cover URLs pointed at Bookarr.
- **Library**: every ebook with an `epub` file; a `.kepub.epub` is preferred, then the largest. A book's UUID derives from its foreign id.
- **Sync**: `kobo_books` records what each device was told. The `x-kobo-synctoken` `bookarr.<n>` acknowledges batch `n`; anything sent in a later batch is sent again, and a request without such a token resets the device's rows. Batches hold 100 books, with `x-kobo-sync: continue` while more remain. Changed files or metadata → `ChangedEntitlement`; gone from the library → `ChangedEntitlement` with `IsRemoved`; deleted on the device → not sent again.
- **Downloads**: converted to KEPUB per request into a temporary file (at most 2 conversions at once, no cache). They are not written to `download_events`.

## 23. IRC sources (migration 0014)

An IRC indexer is one channel on one network that answers `@<bot> <query>` searches with a DCC file of `!Bot file` lines, and serves each file over DCC when its line is sent to the channel (the common IRC ebook convention). Bookarr talks IRC and DCC itself (`internal/irc`, standard library only); no external client is involved.

### 23.1 Model and storage

- `indexers.kind = 'irc'`, settings in `indexers.irc` (JSON `model.IRCSource`); `base_url` is derived on save as `ircs://server:port/#channel` (`irc://` without TLS), `api_key` is `''`. Default categories `[7000, 7020]`; an IRC indexer is searched for a media type only when its categories hold one of that type's (7000–7999 ebook, 3030 audiobook).
- `indexers.download_client_id` (any kind, NULL = any; no foreign key, so deleting the client leaves releases rejected rather than free to use any): releases of that indexer must use that client. Valid targets by indexer kind: torznab → torrent client, newznab → usenet client, irc → `irc` client, prowlarr → torrent or usenet client. Prowlarr-managed indexers may change it, like `enabled` and `priority`; Prowlarr sync keeps it.
- `download_clients.kind = 'irc'`: Bookarr's built-in DCC receiver. Only `name`, `download_dir` (absolute, required, on Bookarr's own filesystem), `priority`, `remove_on_import` (UI default on) and `enabled` apply; `host` is `''`, `port` `0`. Env: `BOOKARR__DOWNLOADCLIENTS__<ID>__KIND=irc` with `__NAME` (default "IRC"), `__DOWNLOADDIR` (required), `__PRIORITY`, `__REMOVEONIMPORT` (default true); `__HOST`/`__PORT`/`__USETLS`/`__URLBASE`/`__USERNAME`/`__PASSWORD`/`__APIKEY`/`__LABEL`/`__REMOTEPATH`/`__LOCALPATH` are rejected for it.
- Releases: `protocol: "irc"`, `title` = file name, `bot` = serving nick, `downloadUrl` = request line (server side only; stripped from API results like every download link), `guid` = `irc:` + first 32 hex of SHA-256(`<indexerId>|<bot>|<file>`), `size` from `::INFO::`, no seeders. Downloads: `downloads.protocol = 'irc'`; `downloads.message` holds what a queued one waits for (`message` in the queue DTO, never `error`).
- Each bot's copy of a file is its own release: de-duplication includes the bot, and the blocklist matches IRC releases by `guid` only.

### 23.2 HTTP API

- `Indexer` gains `downloadClientId` (0 = any) and, for kind `irc`, `irc: IRCSource`. `password`, `serverPassword` and `channelKey` are masked like `apiKey` and keep their stored value when sent back masked. `baseUrl` is ignored on write for IRC.
- Validation (400): `server` a host name or IP (no scheme, path or port); `port` 1–65535 (default 6697 with TLS, 6667 without); `tlsSkipVerify` is cleared when `tls` is off; `nick` and `searchBot` IRC nicks (`[A-Za-z[\]\\^_{|}][A-Za-z0-9[\]\\^_{|}-]{0,29}`; an empty nick on create becomes `bookarr` + 4 random digits); `channel` starts with `#` or `&`, no space, comma or control character; `auth` none|nickserv|sasl, `password` required unless none; `searchBot` default `search`; `searchDelay` 10–600, default 15; `downloadClientId` 0 or an existing client of a valid protocol (23.1).
- `POST /api/v1/settings/indexers/test` for IRC connects, authenticates and joins the channel (30 s); errors name the step ("SASL login failed", "channel needs a key", …).
- `POST /api/v1/settings/download-clients/test` for `irc` checks that `downloadDir` is absolute, exists (created if missing) and is writable.
- Manual downloads ("Add download") never use an `irc` client.

### 23.3 Acquisition

- IRC indexers are queried through `irc.Manager.Search` with `"<title> <author>"`, at most 3 minutes; a multi-query search (series) sends only its first query to IRC indexers. Other indexers are unchanged.
- Sorting: accepted first, then score (desc), then **indexer priority** (lower first), then seeders (desc).
- Extra rejections: IRC release and no enabled `irc` client → "No IRC download client configured"; the indexer requires a client that is missing, disabled or of another protocol → "Needs download client <name>, which is disabled" (or "…which downloads <protocol>"); an IRC file ending in `.rar`, `.7z`, `.tar`, `.gz` or `.bz2` → "<EXT> archives can't be unpacked". The minimum-seeders rule applies to torrents only.
- Grab: the indexer's required client when set (else `ErrNoClient` with the reason above), otherwise the first enabled client of the release's protocol by priority. IRC grabs send `AddRequest{IRC: &IRCRequest{…}}`.

### 23.4 `internal/irc`

```go
func NewManager(logger *slog.Logger, version string) *Manager
func (m *Manager) Close()                                    // disconnects; downloads resume from disk on next start
func (m *Manager) Search(ctx, src Source, query string) ([]model.Release, error)
func (m *Manager) Test(ctx, src Source) error
func (m *Manager) Client(cfg ClientConfig) downloadclient.Client
```

**Connection** (one per IRC indexer, opened on demand, closed after 10 minutes without a search, pending request or transfer; reopened when the indexer's settings change): TCP or TLS (system roots, TLS ≥ 1.2; `tlsSkipVerify` accepts any certificate, for networks with self-signed ones), `PASS` when `serverPassword` is set, `CAP LS 302`, SASL PLAIN when `auth = sasl` (`AUTHENTICATE`, 903 ok; 902/904/905/906/908 → "SASL login failed"), `CAP END`, `NICK`/`USER <nick> 0 * :Bookarr`. 433 → nick + `_`, at most 3 times. `auth = nickserv`: after 001 send `PRIVMSG NickServ :IDENTIFY <account> <password>` and wait up to 15 s for 900 or a NickServ notice containing "identified"/"recognized" (one containing "invalid"/"incorrect"/"denied" → "NickServ rejected the login"). Then `JOIN <channel> [key]`, joined on 366; 403/405/471/473/474/475/477 map to readable errors. A failed connect or join is remembered and returned to every search and download of the indexer for 30 s, or for 30 min when the server refused (SASL, NickServ, server password, nick, ban, or any join refusal but 471 full), so waiting downloads share one backoff instead of each logging in; changing the settings or a successful Test ends it. Answers `PING`, CTCP `VERSION` (`Bookarr <version>`), CTCP `PING` and `TIME`. Tracks channel members (353/366, JOIN, PART, QUIT, KICK, NICK); kicked → not joined, rejoined on next use. Sending: at most one line per second after a burst of 3; lines ≤ 510 bytes. Secrets (PASS, AUTHENTICATE, IDENTIFY) are never logged.

**Search**: serialized per connection with at least `searchDelay` seconds between searches, and not before 30 s after joining the channel (some networks' search bots silently ignore a newcomer's query; a rejoin waits again); sends `PRIVMSG <channel> :@<searchBot> <query>` (query: one line, control characters removed, ≤ 200 bytes). Answers from `searchBot` (case-insensitive): a DCC offer whose file name contains `_results_for` (≤ 16 MiB) → results; a notice containing "Sorry" → no results; nothing within 90 s → "search bot <bot> did not answer". The last 8 unanswered queries are remembered per indexer, and a late results file or notice that echoes one of them (letters and digits compared) rather than the current query is ignored; a reply echoing no query cannot be told apart and is taken. Results: `.zip` → first `.txt` inside; lines starting `!`; bot = first word without `!`; request line = text before ` ::INFO:: ` (whole line without it); file = request line after the bot; size from the `::INFO::` token (`712.3KB`, `1.2MB`, `1.1 GB`, `KiB`/`MiB`/`GiB`). Lines from bots not in the channel are dropped; at most 5000 results.

**DCC** (`\x01DCC SEND <file|"file"> <ip> <port> <size>[ <token>]\x01`, IP as a 32-bit decimal, dotted IPv4 or IPv6): accepted only from the search bot during a search (results) or from a bot with a pending request whose file name matches (case-insensitive; spaces and underscores equal); anything else is ignored. The offered address must be public unless the IRC server itself resolves to a loopback or private address. Port 0 (passive DCC) → "the bot asked for passive DCC, which Bookarr does not support". Connect timeout 30 s, read idle timeout 2 minutes, a 4-byte big-endian acknowledgement (bytes received mod 2³²) after each read, at most 8 GiB, short transfer → error. File names are reduced to a base name (no separators, control characters, `.` or `..`), written as `<name>.part` and renamed when complete.

**Download client** (`Client(cfg)`): `Add` needs `req.IRC`; the bot must be in the channel ("<bot> is offline"). It creates `<downloadDir>/<id>/` (`id`: 16 random hex) with `state.json` (`indexerId`, `bot`, `line`, `file`, `size`, `status` requested|downloading|completed|failed, `error`, `message`, `addedAt`), sends the request line to the channel, and waits up to 3 hours for the offer ("<bot> didn't send the file within 3 hours"). A request identical to a pending one (same bot and file) is held until that one is offered or dropped, since a bot sends one offer per line. Notices from the bot meanwhile become the item's message (control codes stripped, ≤ 200 characters): one naming a requested file goes to it, one naming none to the newest request. One containing "try another server" fails the item with its text, but only when it names the file or is the bot's sole pending request. The payload goes to `<id>/content/`; a `.zip` is extracted there (zip-slip safe, file list ≤ 8 MiB, ≤ 10 000 entries, ≤ 8 GiB; `Remove` interrupts it) and deleted. Item mapping: requested → `queued` with `Error` = message (e.g. queue position), downloading → `downloading` with progress, size and ETA from the transfer rate, completed → `completed`, progress 1, `ContentPath` = `<id>/content`, failed → `error`. `Items`/`Lookup` read every item directory; an item that is requested or downloading on disk but not in memory (after a restart) is requested again. `Remove` stops the item; `deleteData` deletes its directory, otherwise only `state.json` goes. `Test` checks the directory as in 23.2.

### 23.5 UI

- Indexers: type "IRC" shows Server, Port, TLS, "Skip certificate check" (shown with TLS), Nick, Authentication (None / NickServ / SASL; account, password), Server password, Channel, Channel key, Search bot, Search delay, plus Priority, "Search for" (Ebooks / Audiobooks checkboxes, at least one, stored as categories 7000+7020 and 3030; no category field) and Enabled. Every indexer, Prowlarr ones included, has "Download client: Any" or a compatible client. The list summary of an IRC indexer is `server · #channel`.
- Download clients: type "IRC (built-in)" shows Name, Download folder, Priority, Remove on import (default on) and Enabled.
- Interactive search shows results as indexers answer (`?stream=1`). Rows already shown keep their place and later ones are appended; when done, "Sort by best match" reorders them if needed.
- Interactive search and queue show an "IRC" protocol pill; IRC releases show the bot; a queued IRC download shows its `message` in grey, not as an error. A required client that is incompatible or deleted stays selected and labelled so.
