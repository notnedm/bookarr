-- Where each user is in each audiobook. updated_at is when the position was
-- reached, which for progress saved offline lies before it arrived.
CREATE TABLE listening_progress (
    user_id          INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    media_id         INTEGER NOT NULL REFERENCES book_media(id) ON DELETE CASCADE,
    position_seconds REAL NOT NULL DEFAULT 0,
    finished         INTEGER NOT NULL DEFAULT 0,
    updated_at       TEXT NOT NULL,
    PRIMARY KEY (user_id, media_id)
);
CREATE INDEX idx_listening_progress_media ON listening_progress(media_id);
