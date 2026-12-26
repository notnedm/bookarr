-- Series of library books.
CREATE TABLE series (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    foreign_id   TEXT NOT NULL UNIQUE,   -- model.Work.SeriesForeignID
    name         TEXT NOT NULL,
    sort_name    TEXT NOT NULL DEFAULT '',
    author_name  TEXT NOT NULL DEFAULT '',
    description  TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    refreshed_at TEXT
);

CREATE TABLE book_series (
    book_id      INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
    series_id    INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE,
    position     TEXT NOT NULL DEFAULT '',  -- as published: "1", "2.5", "0.5"
    position_num REAL,                      -- parsed for ordering; NULL when not numeric
    PRIMARY KEY (book_id, series_id)
);
CREATE INDEX idx_book_series_series ON book_series(series_id, position_num);

-- Extra media a multi-book download (pack) covers. downloads.media_id stays the
-- first/primary media; every media of the pack, the primary included, is listed here.
CREATE TABLE download_media (
    download_id INTEGER NOT NULL REFERENCES downloads(id) ON DELETE CASCADE,
    media_id    INTEGER NOT NULL REFERENCES book_media(id) ON DELETE CASCADE,
    PRIMARY KEY (download_id, media_id)
);
CREATE INDEX idx_download_media_media ON download_media(media_id);

-- Persistent metadata cache (JSON responses of third-party providers).
CREATE TABLE metadata_cache (
    key        TEXT PRIMARY KEY,
    value      BLOB NOT NULL,
    expires_at TEXT NOT NULL
);
CREATE INDEX idx_metadata_cache_expires ON metadata_cache(expires_at);

-- Cached third-party images (bytes live under <configDir>/cache/images).
CREATE TABLE image_cache (
    hash         TEXT PRIMARY KEY,          -- sha256 hex of the source URL
    url          TEXT NOT NULL,
    content_type TEXT NOT NULL,
    size         INTEGER NOT NULL,
    fetched_at   TEXT NOT NULL,
    accessed_at  TEXT NOT NULL
);
CREATE INDEX idx_image_cache_accessed ON image_cache(accessed_at);

-- Kindle conversion jobs (persistent FIFO queue).
CREATE TABLE conversions (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    media_id       INTEGER NOT NULL REFERENCES book_media(id) ON DELETE CASCADE,
    source_file_id INTEGER REFERENCES media_files(id) ON DELETE SET NULL,
    result_file_id INTEGER REFERENCES media_files(id) ON DELETE SET NULL,
    format         TEXT NOT NULL,
    status         TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','completed','failed')),
    progress       REAL NOT NULL DEFAULT 0,
    error          TEXT NOT NULL DEFAULT '',
    requested_by   INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    started_at     TEXT,
    finished_at    TEXT
);
CREATE INDEX idx_conversions_status ON conversions(status, id);
CREATE INDEX idx_conversions_media ON conversions(media_id);

-- In-app notifications.
CREATE TABLE notifications (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    type       TEXT NOT NULL,
    title      TEXT NOT NULL,
    body       TEXT NOT NULL DEFAULT '',
    link       TEXT NOT NULL DEFAULT '',
    read       INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE INDEX idx_notifications_user ON notifications(user_id, read, id);

-- Ebook requests can ask for a Kindle-compatible copy: a conversion is queued
-- automatically when the ebook is imported without a Kindle USB format.
ALTER TABLE requests ADD COLUMN kindle INTEGER NOT NULL DEFAULT 0;
