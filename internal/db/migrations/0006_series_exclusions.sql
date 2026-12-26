-- Books a manager left out of a series (novellas, companions, ...): skipped by
-- series searches and progress counts.
ALTER TABLE book_series ADD COLUMN excluded INTEGER NOT NULL DEFAULT 0;

-- Excluded provider works, in the library or not; book_series.excluded is set
-- from here when such a work joins the library.
CREATE TABLE series_exclusions (
    series_id  INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE,
    foreign_id TEXT NOT NULL,
    PRIMARY KEY (series_id, foreign_id)
);
