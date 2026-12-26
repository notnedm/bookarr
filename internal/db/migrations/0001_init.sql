CREATE TABLE users (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    auth_provider TEXT NOT NULL DEFAULT 'plex' CHECK (auth_provider IN ('plex','local','oidc')),
    plex_id     INTEGER UNIQUE,            -- NULL unless auth_provider = 'plex'
    oidc_subject TEXT UNIQUE,              -- "<issuer>|<sub>", NULL unless auth_provider = 'oidc'
    password_hash TEXT NOT NULL DEFAULT '', -- local users only
    username    TEXT NOT NULL DEFAULT '',
    email       TEXT NOT NULL DEFAULT '',
    avatar      TEXT NOT NULL DEFAULT '',
    plex_token  TEXT NOT NULL DEFAULT '',
    permissions INTEGER NOT NULL,
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    updated_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE UNIQUE INDEX idx_users_local_username ON users(lower(username)) WHERE auth_provider = 'local';

CREATE TABLE sessions (
    token_hash TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    expires_at TEXT NOT NULL
);
CREATE INDEX idx_sessions_user_id ON sessions(user_id);
CREATE INDEX idx_sessions_expires_at ON sessions(expires_at);

CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE authors (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    foreign_id TEXT UNIQUE,
    name       TEXT NOT NULL,
    sort_name  TEXT NOT NULL DEFAULT '',
    bio        TEXT NOT NULL DEFAULT '',
    image_url  TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE INDEX idx_authors_name ON authors(name);

CREATE TABLE books (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    foreign_id      TEXT NOT NULL UNIQUE,
    title           TEXT NOT NULL,
    subtitle        TEXT NOT NULL DEFAULT '',
    sort_title      TEXT NOT NULL DEFAULT '',
    description     TEXT NOT NULL DEFAULT '',
    cover_url       TEXT NOT NULL DEFAULT '',
    language        TEXT NOT NULL DEFAULT '',
    published_date  TEXT NOT NULL DEFAULT '',
    publisher       TEXT NOT NULL DEFAULT '',
    page_count      INTEGER NOT NULL DEFAULT 0,
    series          TEXT NOT NULL DEFAULT '',
    series_position TEXT NOT NULL DEFAULT '',
    isbn10          TEXT NOT NULL DEFAULT '',
    isbn13          TEXT NOT NULL DEFAULT '',
    open_library_id TEXT NOT NULL DEFAULT '',
    google_id       TEXT NOT NULL DEFAULT '',
    hardcover_id    TEXT NOT NULL DEFAULT '',
    genres          TEXT NOT NULL DEFAULT '[]',
    rating          REAL NOT NULL DEFAULT 0,
    rating_count    INTEGER NOT NULL DEFAULT 0,
    audiobook       TEXT NOT NULL DEFAULT '',
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    updated_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    refreshed_at    TEXT
);
CREATE INDEX idx_books_sort_title ON books(sort_title COLLATE NOCASE);

CREATE TABLE book_authors (
    book_id   INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
    author_id INTEGER NOT NULL REFERENCES authors(id) ON DELETE CASCADE,
    position  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (book_id, author_id)
);
CREATE INDEX idx_book_authors_author_id ON book_authors(author_id);

CREATE TABLE quality_profiles (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    name             TEXT NOT NULL,
    media_type       TEXT NOT NULL CHECK (media_type IN ('ebook','audiobook')),
    formats          TEXT NOT NULL DEFAULT '[]',
    cutoff_format    TEXT NOT NULL DEFAULT '',
    min_bitrate_kbps INTEGER NOT NULL DEFAULT 0,
    languages        TEXT NOT NULL DEFAULT '[]',
    min_size_mb      INTEGER NOT NULL DEFAULT 0,
    max_size_mb      INTEGER NOT NULL DEFAULT 0,
    reject_abridged  INTEGER NOT NULL DEFAULT 0,
    upgrade_allowed  INTEGER NOT NULL DEFAULT 0,
    is_default       INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE root_folders (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    path       TEXT NOT NULL UNIQUE,
    media_type TEXT NOT NULL,
    is_default INTEGER NOT NULL DEFAULT 0
);

-- UNIQUE(book_id, media_type) doubles as the book_id index.
CREATE TABLE book_media (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    book_id            INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
    media_type         TEXT NOT NULL CHECK (media_type IN ('ebook','audiobook')),
    monitored          INTEGER NOT NULL DEFAULT 0,
    status             TEXT NOT NULL DEFAULT 'missing' CHECK (status IN ('missing','downloading','available')),
    quality_profile_id INTEGER REFERENCES quality_profiles(id) ON DELETE SET NULL,
    root_folder_id     INTEGER REFERENCES root_folders(id) ON DELETE SET NULL,
    path               TEXT NOT NULL DEFAULT '',
    added_at           TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    UNIQUE (book_id, media_type)
);
CREATE INDEX idx_book_media_status ON book_media(status, monitored);

CREATE TABLE media_files (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    media_id     INTEGER NOT NULL REFERENCES book_media(id) ON DELETE CASCADE,
    path         TEXT NOT NULL UNIQUE,
    size         INTEGER NOT NULL DEFAULT 0,
    format       TEXT NOT NULL DEFAULT '',
    bitrate_kbps INTEGER NOT NULL DEFAULT 0,
    added_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE INDEX idx_media_files_media_id ON media_files(media_id);

CREATE TABLE indexers (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT NOT NULL,
    kind       TEXT NOT NULL,
    base_url   TEXT NOT NULL,
    api_key    TEXT NOT NULL DEFAULT '',
    categories TEXT NOT NULL DEFAULT '[]',
    enabled    INTEGER NOT NULL DEFAULT 1,
    priority   INTEGER NOT NULL DEFAULT 25,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

CREATE TABLE download_clients (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    name             TEXT NOT NULL,
    kind             TEXT NOT NULL,
    host             TEXT NOT NULL,
    port             INTEGER NOT NULL,
    use_tls          INTEGER NOT NULL DEFAULT 0,
    url_base         TEXT NOT NULL DEFAULT '',
    username         TEXT NOT NULL DEFAULT '',
    password         TEXT NOT NULL DEFAULT '',
    label            TEXT NOT NULL DEFAULT 'bookarr',
    download_dir     TEXT NOT NULL DEFAULT '',
    remote_path      TEXT NOT NULL DEFAULT '',
    local_path       TEXT NOT NULL DEFAULT '',
    enabled          INTEGER NOT NULL DEFAULT 1,
    priority         INTEGER NOT NULL DEFAULT 1,
    remove_on_import INTEGER NOT NULL DEFAULT 0,
    created_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

CREATE TABLE downloads (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    media_id           INTEGER REFERENCES book_media(id) ON DELETE SET NULL,
    download_client_id INTEGER REFERENCES download_clients(id) ON DELETE SET NULL,
    client_item_id     TEXT NOT NULL DEFAULT '',
    release_title      TEXT NOT NULL DEFAULT '',
    indexer            TEXT NOT NULL DEFAULT '',
    guid               TEXT NOT NULL DEFAULT '',
    protocol           TEXT NOT NULL DEFAULT 'torrent',
    size               INTEGER NOT NULL DEFAULT 0,
    status             TEXT NOT NULL DEFAULT 'queued',
    progress           REAL NOT NULL DEFAULT 0,
    eta_seconds        INTEGER NOT NULL DEFAULT 0,
    error              TEXT NOT NULL DEFAULT '',
    added_at           TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    updated_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    imported_at        TEXT
);
CREATE INDEX idx_downloads_status ON downloads(status);
CREATE INDEX idx_downloads_media_id ON downloads(media_id);

-- No foreign keys: history outlives the books it describes.
CREATE TABLE history (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    book_id      INTEGER NOT NULL DEFAULT 0,
    media_id     INTEGER NOT NULL DEFAULT 0,
    media_type   TEXT NOT NULL DEFAULT '',
    event        TEXT NOT NULL,
    source_title TEXT NOT NULL DEFAULT '',
    data         TEXT NOT NULL DEFAULT '{}',
    user_id      INTEGER NOT NULL DEFAULT 0,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE INDEX idx_history_created_at ON history(created_at);
CREATE INDEX idx_history_book_id ON history(book_id);

CREATE TABLE blocklist (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    media_id     INTEGER NOT NULL DEFAULT 0,
    guid         TEXT NOT NULL DEFAULT '',
    source_title TEXT NOT NULL DEFAULT '',
    indexer      TEXT NOT NULL DEFAULT '',
    reason       TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE INDEX idx_blocklist_media_id ON blocklist(media_id);

CREATE TABLE requests (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    book_id      INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
    media_type   TEXT NOT NULL CHECK (media_type IN ('ebook','audiobook')),
    status       TEXT NOT NULL CHECK (status IN ('pending','approved','declined','available','failed')),
    note         TEXT NOT NULL DEFAULT '',
    requested_by INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    modified_by  INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    updated_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE INDEX idx_requests_book_id ON requests(book_id, media_type);
CREATE INDEX idx_requests_status ON requests(status);
CREATE INDEX idx_requests_requested_by ON requests(requested_by);

CREATE TABLE job_runs (
    name             TEXT PRIMARY KEY,
    last_run         TEXT NOT NULL,
    last_duration_ms INTEGER NOT NULL DEFAULT 0,
    last_error       TEXT NOT NULL DEFAULT ''
);

INSERT INTO quality_profiles (name, media_type, formats, cutoff_format, min_bitrate_kbps, is_default) VALUES
    ('Any Ebook', 'ebook', '["epub","azw3","mobi","pdf"]', 'epub', 0, 1),
    ('Any Audiobook', 'audiobook', '["m4b","mp3","m4a","flac"]', 'm4b', 32, 1);
