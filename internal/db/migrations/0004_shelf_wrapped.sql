-- Personal reading shelf ("watchlist"): what a user wants to read, is
-- reading or has finished, whether or not they requested it. Metadata is
-- snapshotted so the shelf and "Bookarr Wrapped" work without library rows.
CREATE TABLE user_books (
    user_id          INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    book_foreign_id  TEXT NOT NULL,
    book_id          INTEGER REFERENCES books(id) ON DELETE SET NULL,
    status           TEXT NOT NULL CHECK (status IN ('want','reading','finished')),
    media_type       TEXT CHECK (media_type IN ('ebook','audiobook')), -- how they read it
    rating           INTEGER CHECK (rating BETWEEN 1 AND 5),
    title            TEXT NOT NULL,
    author           TEXT NOT NULL DEFAULT '',
    cover_url        TEXT NOT NULL DEFAULT '',
    page_count       INTEGER NOT NULL DEFAULT 0,
    duration_seconds INTEGER NOT NULL DEFAULT 0,
    genres           TEXT NOT NULL DEFAULT '[]', -- JSON
    series           TEXT NOT NULL DEFAULT '',
    published_date   TEXT NOT NULL DEFAULT '',
    added_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    started_at       TEXT,
    finished_at      TEXT,
    updated_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    PRIMARY KEY (user_id, book_foreign_id)
);
CREATE INDEX idx_user_books_status ON user_books(user_id, status, updated_at);
CREATE INDEX idx_user_books_book ON user_books(book_id);
CREATE INDEX idx_user_books_finished ON user_books(finished_at);

-- Every file/media download by a user (feeds Wrapped and admin stats).
CREATE TABLE download_events (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER REFERENCES users(id) ON DELETE CASCADE,
    book_id    INTEGER REFERENCES books(id) ON DELETE SET NULL,
    media_type TEXT NOT NULL,
    file_id    INTEGER, -- NULL for "download all" zips
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE INDEX idx_download_events_user ON download_events(user_id, created_at);
