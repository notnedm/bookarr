-- Books kept off Discover by a user (user_id) or for everyone (user_id NULL),
-- and admin marks on what counts as sensitive. match_key (title and author
-- surname) covers other providers' records of the same book.
CREATE TABLE hidden_books (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER REFERENCES users(id) ON DELETE CASCADE,
    scope      TEXT NOT NULL CHECK (scope IN ('hidden', 'sensitive', 'allowed')),
    foreign_id TEXT NOT NULL,
    match_key  TEXT NOT NULL DEFAULT '',
    title      TEXT NOT NULL,
    authors    TEXT NOT NULL DEFAULT '[]',
    cover_url  TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);
-- NULLs never collide, so "everyone" is indexed as user 0.
CREATE UNIQUE INDEX idx_hidden_books_entry ON hidden_books(COALESCE(user_id, 0), scope, foreign_id);
CREATE INDEX idx_hidden_books_foreign ON hidden_books(foreign_id);
CREATE INDEX idx_hidden_books_match ON hidden_books(match_key);
