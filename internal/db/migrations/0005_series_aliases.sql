-- The other provider ids of a series; series.foreign_id holds the preferred one.
CREATE TABLE series_aliases (
    foreign_id TEXT PRIMARY KEY,
    series_id  INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE
);
CREATE INDEX idx_series_aliases_series ON series_aliases(series_id);
