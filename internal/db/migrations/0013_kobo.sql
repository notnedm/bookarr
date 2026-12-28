-- Kobo e-readers synced over the Kobo store protocol, and what each was sent.
CREATE TABLE kobo_devices (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    base_url     TEXT NOT NULL, -- where the device reaches Bookarr, taken when it was added
    created_at   TEXT NOT NULL,
    last_sync_at TEXT
);
CREATE INDEX idx_kobo_devices_user ON kobo_devices(user_id);

-- No reference to book_media: a row must outlive a deleted book so that the
-- device can be told to remove it.
CREATE TABLE kobo_books (
    device_id INTEGER NOT NULL REFERENCES kobo_devices(id) ON DELETE CASCADE,
    uuid      TEXT NOT NULL, -- the book's identity on the device
    media_id  INTEGER NOT NULL,
    title     TEXT NOT NULL,
    version   TEXT NOT NULL, -- fingerprint of what was sent
    state     TEXT NOT NULL CHECK (state IN ('sent','removed','declined')),
    first_rev INTEGER NOT NULL, -- sync batch that first added it
    rev       INTEGER NOT NULL, -- sync batch that last sent it
    PRIMARY KEY (device_id, uuid)
) WITHOUT ROWID;
